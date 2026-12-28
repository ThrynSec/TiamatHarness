package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/team"
	"time"
)

func (s *Server) runLLMTurn(ctx context.Context, sess store.Session, req postMessageRequest) {
	ctx, finishTurn := s.startSessionTurn(ctx, sess)
	defer finishTurn()

	if req.ExecutionMode != "" {
		ctx = mcp.WithExecutionMode(ctx, req.ExecutionMode)
	}
	actorUserID, actorRole := req.CallerUserID, req.CallerRole
	if actorUserID == "" {
		if sess.UserID != "" && sess.UserID != superadminUser.ID && s.store != nil {
			if u, err := s.store.GetUserByID(ctx, sess.UserID); err == nil {
				actorUserID = u.ID
				actorRole = u.Role
			} else {
				actorUserID = sess.UserID
				actorRole = "user"
			}
		} else {
			actorUserID = superadminUser.ID
			actorRole = superadminUser.Role
		}
	}
	ctx = mcp.WithUserContext(ctx, actorUserID, actorRole)
	if sess.Kind == "discord" {
		ctx = mcp.WithChannelActor(ctx, "discord", req.AuthorName)
	}
	if (sess.Kind == "team" || sess.Kind == "meta_team") && sess.TeamID != "" && s.teams != nil {
		prompt := req.Content
		var userParts []provider.ContentPart
		var attNames []string
		// Hydrate the latest user message so text attachments (<attached_file>) and images
		// are propagated to the Team Leader and all delegated teammates.
		if history, hErr := s.store.ListMessages(ctx, sess.ID); hErr == nil {
			for i := len(history) - 1; i >= 0; i-- {
				if history[i].Role == "user" {
					pm := s.buildProviderMessage(sess.ID, history[i])
					if strings.TrimSpace(pm.Content) != "" {
						prompt = pm.Content
					}
					userParts = pm.Parts
					if history[i].AttachmentsJSON != "" {
						var atts []Attachment
						if json.Unmarshal([]byte(history[i].AttachmentsJSON), &atts) == nil {
							for _, a := range atts {
								if a.Name != "" {
									attNames = append(attNames, a.Name)
								}
							}
						}
					}
					break
				}
			}
		}
		if sess.Kind == "meta_team" && s.harness != nil {
			if digest := s.harness.BuildCrossSessionDigest(ctx, sess); digest != "" {
				prompt = prompt + "\n\n" + digest
			}
		}
		if _, err := s.teams.RunTurnWithInput(ctx, sess, team.TurnInput{
			Prompt:          prompt,
			Parts:           userParts,
			WorkspaceDir:    sess.WorkspaceDir,
			AttachmentNames: attNames,
		}); err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				s.hub.Publish(sess.ID, Event{Type: "avatar_state", Data: map[string]any{"bot_id": sess.BotID, "state": "idle"}})
				s.hub.Publish(sess.ID, Event{Type: "turn_cancelled", Data: map[string]any{"stopped": true}})
				return
			}
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}
		if len(req.RegenerateOldIDs) > 0 {
			_ = s.store.DeleteMessagesByIDs(context.Background(), sess.ID, req.RegenerateOldIDs)
		}
		return
	}

	botID := sess.BotID
	pendingRegenerateAfter := req.RegenerateAfterMsgID
	emitAvatar := func(state string) {
		s.hub.Publish(sess.ID, Event{
			Type: "avatar_state",
			Data: map[string]any{"bot_id": botID, "state": state},
		})
		if state == "thinking" || state == "answering" {
			s.recordTurnPhase(sess.ID, state, "")
		}
	}
	emitCancelled := func(partialContent, partialReasoning string) {
		// D04: If regenerating and we haven't committed a new reply yet, preserve the old reply untouched.
		if pendingRegenerateAfter == "" && (strings.TrimSpace(partialContent) != "" || strings.TrimSpace(partialReasoning) != "") {
			_, _ = s.store.AppendMessage(context.Background(), store.Message{
				SessionID:  sess.ID,
				Role:       "assistant",
				AuthorName: botID,
				Content:    partialContent,
				Reasoning:  partialReasoning,
			})
		}
		emitAvatar("idle")
		s.hub.Publish(sess.ID, Event{
			Type: "turn_cancelled",
			Data: map[string]any{"stopped": true},
		})
	}

	provReq := req.Provider
	modelReq := req.Model
	systemPrompt := req.System

	var tools []provider.ToolDefinition
	if s.mcp != nil {
		rawTools := s.mcp.ListToolsForContext(ctx, botID)
		if sess.Kind == "heartbeat" {
			// V-10: Headless cron heartbeats cannot invoke run_python or self-modify HEARTBEAT.md.
			for _, t := range rawTools {
				if t.Name == "run_python" || t.Name == "upgrade_heartbeat" {
					continue
				}
				tools = append(tools, t)
			}
		} else {
			tools = rawTools
		}
	}

	var activeBotRT *bot.BotRuntime
	if s.bots != nil && botID != "" {
		if rt, ok := s.bots.Get(botID); ok {
			activeBotRT = rt
			snap := rt.Snapshot()
			if provReq == "" {
				provReq = snap.Config.Provider
			}
			if modelReq == "" {
				modelReq = snap.Config.Model
			}
			toolNames := make([]string, 0, len(tools))
			for _, t := range tools {
				toolNames = append(toolNames, t.Name)
			}
			// Cache-aligned static system prompt (no live timestamps or volatile memory).
			compiled := rt.CompileSystemPrompt(bot.PromptOptions{
				Channel:           sess.Kind,
				ActiveTools:       toolNames,
				ExtraInstructions: systemPrompt,
			})
			systemPrompt = compiled
		}
	}

	client, provName, modelID, err := s.providers.Resolve(provReq, modelReq)
	if err != nil {
		emitAvatar("error")
		s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
		return
	}

	limitEnabled := s.cfg.Defaults.ToolLimitEnabled
	maxToolIterations := s.cfg.Defaults.MaxToolIterations
	if maxToolIterations <= 0 {
		maxToolIterations = 30
	}
	// When tool limit is deactivated (default), run until the agent finishes or the user stops it.
	// When enabled, run up to maxToolIterations tool rounds plus one final tool-free wrap-up turn.
	for iter := 0; !limitEnabled || iter <= maxToolIterations; iter++ {
		isWrapUp := limitEnabled && iter == maxToolIterations
		history, err := s.store.ListMessages(ctx, sess.ID)
		if err != nil {
			emitAvatar("error")
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}
		// While regenerating before the first replacement message is committed, exclude old trailing messages from LLM input.
		if pendingRegenerateAfter != "" {
			for idx, m := range history {
				if m.ID == pendingRegenerateAfter {
					history = history[:idx+1]
					break
				}
			}
		}

		chatMsgs := make([]provider.Message, 0, len(history))
		for _, m := range history {
			chatMsgs = append(chatMsgs, s.buildProviderMessage(sess.ID, m))
		}

		if s.harness != nil {
			// 1. Batched rolling tool-output pruning (keeps last 2 tool outputs intact, prunes in batches of 6).
			chatMsgs, _ = s.harness.PruneToolOutputs(chatMsgs, 2, 6)

			// 2. Context compaction when usage exceeds 75% of model context window.
			ctxWindow := 128000
			if mc, ok := s.cfg.FindModel(provName, modelID); ok && mc.ContextWindow > 0 {
				ctxWindow = mc.ContextWindow
			}
			chatMsgs, _ = s.harness.CompactMessages(chatMsgs, ctxWindow, 8)
		}

		// 3. Cache-aligned dynamic context: attach volatile timestamp, active workspace, Meta Session digest & live MEMORY.md to the latest user turn.
		var dynParts []string
		if activeBotRT != nil {
			dynParts = append(dynParts, activeBotRT.CompileDynamicContext(bot.PromptOptions{Channel: sess.Kind}))
		}
		if sess.WorkspaceDir != "" {
			dynParts = append(dynParts, "Active Session Workspace: "+sess.WorkspaceDir)
		}
		var allowedSwarm []string
		if activeBotRT != nil && len(activeBotRT.Snapshot().Config.SwarmAllowedModels) > 0 {
			allowedSwarm = activeBotRT.Snapshot().Config.SwarmAllowedModels
		} else if len(s.cfg.Defaults.SwarmAllowedModels) > 0 {
			allowedSwarm = s.cfg.Defaults.SwarmAllowedModels
		}
		if len(allowedSwarm) > 0 {
			dynParts = append(dynParts, "<swarm_allowed_models>\nWhen calling `spawn_swarm_agent`, you MUST choose a model from this user-approved list (set `provider_override` and `model_override`, or pass `provider/model` in `model_override`):\n- "+strings.Join(allowedSwarm, "\n- ")+"\n</swarm_allowed_models>")
		}
		if sess.Kind == "meta_bot" && s.harness != nil {
			if digest := s.harness.BuildCrossSessionDigest(ctx, sess); digest != "" {
				dynParts = append(dynParts, digest)
			}
		}
		if isWrapUp {
			dynParts = append(dynParts, fmt.Sprintf("Note: You have reached the configured limit of %d tool iterations. Do not call any more tools; provide a clear summary of your progress and findings to the user.", maxToolIterations))
		}
		if len(dynParts) > 0 {
			chatMsgs = harness.AttachDynamicContext(chatMsgs, strings.Join(dynParts, "\n\n"))
		}

		turnTools := tools
		if isWrapUp {
			turnTools = nil
		}

		emitAvatar("thinking")
		start := time.Now()

		if ctx.Err() != nil {
			emitCancelled("", "")
			return
		}
		stream, err := client.StreamChat(ctx, provider.ChatRequest{
			Model:           modelID,
			System:          systemPrompt,
			Messages:        chatMsgs,
			Tools:           turnTools,
			ReasoningEffort: req.ReasoningEffort,
		})
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				emitCancelled("", "")
				return
			}
			emitAvatar("error")
			_, _ = s.store.InsertTrace(ctx, store.Trace{
				SessionID:   sess.ID,
				Kind:        "llm_call",
				BotID:       botID,
				Model:       modelID,
				LatencyMs:   time.Since(start).Milliseconds(),
				Status:      "error",
				PayloadJSON: fmt.Sprintf(`{"error":%q}`, err.Error()),
			})
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}

		var contentBuf strings.Builder
		var reasoningBuf strings.Builder
		var toolCalls []provider.ToolCall
		var usage *provider.Usage
		answering := false

		for chunk := range stream {
			if ctx.Err() != nil {
				emitCancelled(contentBuf.String(), reasoningBuf.String())
				return
			}
			if chunk.Err != nil {
				if errors.Is(chunk.Err, context.Canceled) || ctx.Err() != nil {
					emitCancelled(contentBuf.String(), reasoningBuf.String())
					return
				}
				emitAvatar("error")
				_, _ = s.store.InsertTrace(ctx, store.Trace{
					SessionID:   sess.ID,
					Kind:        "llm_call",
					BotID:       botID,
					Model:       modelID,
					LatencyMs:   time.Since(start).Milliseconds(),
					Status:      "error",
					PayloadJSON: fmt.Sprintf(`{"error":%q}`, chunk.Err.Error()),
				})
				s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": chunk.Err.Error()}})
				return
			}
			if chunk.ReasoningDelta != "" {
				reasoningBuf.WriteString(chunk.ReasoningDelta)
				s.hub.Publish(sess.ID, Event{
					Type: "reasoning_delta",
					Data: map[string]any{"text": chunk.ReasoningDelta},
				})
			}
			if chunk.ContentDelta != "" {
				if !answering {
					answering = true
					emitAvatar("answering")
				}
				contentBuf.WriteString(chunk.ContentDelta)
				s.hub.Publish(sess.ID, Event{
					Type: "content_delta",
					Data: map[string]any{"text": chunk.ContentDelta},
				})
			}
			if len(chunk.ToolCalls) > 0 {
				toolCalls = append(toolCalls, chunk.ToolCalls...)
			}
			if chunk.Usage != nil {
				usage = chunk.Usage
			}
		}

		if ctx.Err() != nil {
			emitCancelled(contentBuf.String(), reasoningBuf.String())
			return
		}

		var tcJSON string
		if len(toolCalls) > 0 {
			if b, err := json.Marshal(toolCalls); err == nil {
				tcJSON = string(b)
			}
		}

		newAssistantMsg := store.Message{
			SessionID:     sess.ID,
			Role:          "assistant",
			AuthorName:    botID,
			Content:       contentBuf.String(),
			Reasoning:     reasoningBuf.String(),
			ToolCallsJSON: tcJSON,
		}
		var saved store.Message
		if pendingRegenerateAfter != "" {
			saved, err = s.store.ReplaceMessagesAfter(ctx, sess.ID, pendingRegenerateAfter, newAssistantMsg)
			if err == nil {
				pendingRegenerateAfter = ""
			}
		} else {
			saved, err = s.store.AppendMessage(ctx, newAssistantMsg)
		}
		if err != nil {
			emitAvatar("error")
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}

		trace := store.Trace{
			SessionID: sess.ID,
			Kind:      "llm_call",
			BotID:     botID,
			Model:     modelID,
			LatencyMs: time.Since(start).Milliseconds(),
			Status:    "ok",
		}
		if usage != nil {
			trace.PromptTokens = usage.PromptTokens
			trace.CompletionTokens = usage.CompletionTokens
			trace.CachedTokens = usage.CachedTokens
			trace.CostUSD = s.providers.EstimateCost(provName, modelID, usage)
		}
		_, _ = s.store.InsertTrace(ctx, trace)

		if len(toolCalls) == 0 || s.mcp == nil {
			emitAvatar("idle")
			s.hub.Publish(sess.ID, Event{
				Type: "message_saved",
				Data: map[string]any{"message": saved},
			})
			return
		}

		// Execute requested tool calls and continue the loop.
		emitAvatar("thinking")
		for _, tc := range toolCalls {
			if ctx.Err() != nil {
				emitCancelled("", "")
				return
			}
			s.hub.Publish(sess.ID, Event{
				Type: "tool_start",
				Data: map[string]any{
					"call_id": tc.ID,
					"name":    tc.Name,
					"args":    tc.Arguments,
				},
			})

			s.recordTurnPhase(sess.ID, "tool", tc.Name)
			tStart := time.Now()
			result, toolErr := s.mcp.Execute(ctx, botID, sess.ID, tc.Name, json.RawMessage(tc.Arguments))
			if ctx.Err() != nil || errors.Is(toolErr, context.Canceled) {
				s.hub.Publish(sess.ID, Event{
					Type: "tool_end",
					Data: map[string]any{
						"call_id": tc.ID,
						"name":    tc.Name,
						"args":    tc.Arguments,
						"result":  "Stopped by user.",
						"status":  "denied",
					},
				})
				emitCancelled("", "")
				return
			}
			status := "ok"
			if errors.Is(toolErr, mcp.ErrApprovalDenied) {
				status = "denied"
				result = "Tool execution was denied by the user."
			} else if toolErr != nil {
				status = "error"
				result = "Tool execution error: " + toolErr.Error()
			}

			payloadBytes, _ := json.Marshal(map[string]any{
				"call_id": tc.ID,
				"name":    tc.Name,
				"args":    tc.Arguments,
				"result":  result,
			})
			_, _ = s.store.InsertTrace(ctx, store.Trace{
				SessionID:   sess.ID,
				Kind:        "mcp_tool",
				BotID:       botID,
				LatencyMs:   time.Since(tStart).Milliseconds(),
				Status:      status,
				PayloadJSON: string(payloadBytes),
			})

			_, _ = s.store.AppendMessage(ctx, store.Message{
				SessionID:  sess.ID,
				Role:       "tool",
				AuthorName: tc.Name,
				Content:    result,
				ToolCallID: tc.ID,
			})

			s.hub.Publish(sess.ID, Event{
				Type: "tool_end",
				Data: map[string]any{
					"call_id": tc.ID,
					"name":    tc.Name,
					"args":    tc.Arguments,
					"result":  result,
					"status":  status,
				},
			})

			if status == "ok" && s.harness != nil {
				if rawPath, ok := extractEditedFilePath(tc.Name, tc.Arguments); ok {
					if relPath, err := s.harness.NormalizeSessionRelPath(ctx, botID, sess.ID, rawPath); err == nil {
						s.hub.Publish(sess.ID, Event{
							Type: "file_edited",
							Data: map[string]any{
								"path":      relPath,
								"tool":      tc.Name,
								"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
							},
						})
					}
				}
			}
		}
	}

	emitAvatar("idle")
	s.hub.Publish(sess.ID, Event{
		Type: "error",
		Data: map[string]any{"error": "max tool iterations reached"},
	})
}
