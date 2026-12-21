package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/store"
	"time"
	"unicode/utf8"
)

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	botID := r.URL.Query().Get("bot_id")
	kind := r.URL.Query().Get("kind")
	sessions, err := s.store.ListSessions(r.Context(), botID, kind)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, hasUser := currentUser(r.Context())
	out := make([]store.Session, 0, len(sessions))
	for _, sess := range sessions {
		if !hasUser || s.canAccessSession(u, sess) {
			out = append(out, sess)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

type createSessionRequest struct {
	Kind         string `json:"kind"`
	BotID        string `json:"bot_id"`
	TeamID       string `json:"team_id"`
	ExternalID   string `json:"external_id"`
	Title        string `json:"title"`
	WorkspaceDir string `json:"workspace_dir"`
}

func (s *Server) validateSessionWorkspace(u store.User, dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", nil
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("workspace folder does not exist")
	}
	// V-05: Non-superadmin users are jailed strictly under ~/.tiamat/workspaces/.
	if u.Role != superadminUser.Role {
		wsRoot, err := filepath.Abs(s.cfg.WorkspacesDir())
		if err != nil {
			return "", fmt.Errorf("invalid workspaces root")
		}
		realTarget, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", fmt.Errorf("invalid workspace folder")
		}
		absTarget, err := filepath.Abs(realTarget)
		if err != nil {
			return "", fmt.Errorf("invalid workspace folder")
		}
		rel, err := filepath.Rel(wsRoot, absTarget)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("external workspace folders require desktop superadmin privileges")
		}
		return absTarget, nil
	}
	return filepath.Clean(dir), nil
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req createSessionRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	if req.Kind == "" {
		req.Kind = "bot_chat"
	}
	if req.Title == "" {
		req.Title = "New Session"
	}
	if req.BotID != "" && s.bots != nil {
		if rt, exists := s.bots.Get(req.BotID); exists && !s.canAccessBot(u, rt.Snapshot()) {
			writeError(w, http.StatusForbidden, "access denied to private bot")
			return
		}
	}
	if req.TeamID != "" && s.teams != nil {
		if t, exists := s.teams.Get(req.TeamID); exists && !s.canAccessTeam(u, t) {
			writeError(w, http.StatusForbidden, "access denied to private team")
			return
		}
	}
	wsDir, err := s.validateSessionWorkspace(u, req.WorkspaceDir)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	sess, err := s.store.CreateSession(r.Context(), store.Session{
		Kind:         req.Kind,
		BotID:        req.BotID,
		TeamID:       req.TeamID,
		UserID:       u.ID,
		ExternalID:   req.ExternalID,
		Title:        req.Title,
		WorkspaceDir: wsDir,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleUpdateSessionWorkspace(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok || !s.canManageSession(u, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can modify this session's workspace")
		return
	}
	var body struct {
		WorkspaceDir string `json:"workspace_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	dir, err := s.validateSessionWorkspace(u, body.WorkspaceDir)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.store.UpdateSessionWorkspace(r.Context(), id, dir); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleResetSessionCost(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canManageSession(u, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can reset this session's cost counter")
		return
	}
	if _, err := s.store.ResetSessionCost(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "windows" {
		writeError(w, http.StatusNotImplemented, "native folder picker is currently supported on Windows")
		return
	}
	// Use a hidden TopMost owner Form so FolderBrowserDialog always opens in front of the
	// frameless desktop window and disposes cleanly on Cancel (never hanging behind the app).
	ps := strings.Join([]string{
		`Add-Type -AssemblyName System.Windows.Forms`,
		`$owner = New-Object System.Windows.Forms.Form`,
		`$owner.TopMost = $true`,
		`$owner.ShowInTaskbar = $false`,
		`$owner.WindowState = [System.Windows.Forms.FormWindowState]::Minimized`,
		`$f = New-Object System.Windows.Forms.FolderBrowserDialog`,
		`$f.Description = 'Select Workspace Folder for Session'`,
		`$f.ShowNewFolderButton = $true`,
		`try {`,
		`  $res = $f.ShowDialog($owner)`,
		`  if ($res -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Out.Write($f.SelectedPath) }`,
		`} finally {`,
		`  $f.Dispose()`,
		`  $owner.Dispose()`,
		`}`,
	}, "; ")
	pickCtx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(pickCtx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-WindowStyle", "Hidden", "-Command", ps)
	out, err := cmd.Output()
	if err != nil {
		// Treat user cancel / context cancel gracefully instead of leaving the UI stuck.
		if pickCtx.Err() != nil {
			writeJSON(w, http.StatusOK, map[string]any{"path": "", "canceled": true})
			return
		}
		writeError(w, http.StatusInternalServerError, "folder dialog failed: "+err.Error())
		return
	}
	selected := strings.TrimSpace(string(out))
	writeJSON(w, http.StatusOK, map[string]any{
		"path":     selected,
		"canceled": selected == "",
	})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":  sess,
		"messages": msgs,
	})
}

const maxWorkspacePreviewBytes = 2 << 20 // 2 MiB

func (s *Server) handleGetSessionWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	if s.harness == nil {
		writeError(w, http.StatusServiceUnavailable, "workspace harness unavailable")
		return
	}
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		writeError(w, http.StatusBadRequest, "path query parameter is required")
		return
	}
	relPath, err := s.harness.NormalizeSessionRelPath(r.Context(), sess.BotID, sess.ID, rawPath)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	data, err := s.harness.ReadSessionFile(r.Context(), sess.BotID, sess.ID, relPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		if strings.Contains(err.Error(), "escapes workspace sandbox") {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ext := strings.ToLower(filepath.Ext(relPath))
	if len(data) > maxWorkspacePreviewBytes {
		writeJSON(w, http.StatusOK, map[string]any{
			"path":      relPath,
			"content":   "",
			"size":      len(data),
			"ext":       ext,
			"is_binary": false,
			"truncated": true,
		})
		return
	}

	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	isBinary := false
	for _, b := range sample {
		if b == 0 {
			isBinary = true
			break
		}
	}
	if !isBinary && !utf8.Valid(data) {
		isBinary = true
	}
	if isBinary {
		writeJSON(w, http.StatusOK, map[string]any{
			"path":      relPath,
			"content":   "",
			"size":      len(data),
			"ext":       ext,
			"is_binary": true,
			"truncated": false,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":      relPath,
		"content":   string(data),
		"size":      len(data),
		"ext":       ext,
		"is_binary": false,
		"truncated": false,
	})
}

func extractEditedFilePath(toolName, argsJSON string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	isEditTool := lower == "workspace_write" ||
		lower == "write_file" ||
		lower == "edit_file" ||
		lower == "create_file" ||
		lower == "save_file" ||
		lower == "patch_file" ||
		lower == "write_to_file" ||
		lower == "replace_file_content" ||
		lower == "multi_replace_file_content" ||
		strings.HasSuffix(lower, "_write_file") ||
		strings.HasSuffix(lower, "_edit_file") ||
		strings.HasSuffix(lower, ":write_file") ||
		strings.HasSuffix(lower, ":edit_file")
	if !isEditTool {
		return "", false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
		return "", false
	}
	for _, key := range []string{"path", "file_path", "filepath", "target_file", "TargetFile", "Path"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canManageSession(u, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can delete this session")
		return
	}
	if err := s.store.DeleteSession(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTraces(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	// F-08: Fail closed on missing session or lookup error — never query traces without authorization.
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	traces, err := s.store.ListTraces(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if traces == nil {
		traces = []store.Trace{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": traces})
}

type postMessageRequest struct {
	Content              string       `json:"content"`
	AuthorName           string       `json:"author_name,omitempty"`
	Provider             string       `json:"provider,omitempty"`
	Model                string       `json:"model,omitempty"`
	System               string       `json:"system,omitempty"`
	ReasoningEffort      string       `json:"reasoning_effort,omitempty"`
	ExecutionMode        string       `json:"execution_mode,omitempty"`
	Attachments          []Attachment `json:"attachments,omitempty"`
	CallerUserID         string       `json:"-"`
	CallerRole           string       `json:"-"`
	RegenerateAfterMsgID string       `json:"-"`
	RegenerateOldIDs     []string     `json:"-"`
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	caller, hasUser := currentUser(r.Context())
	if !hasUser || !s.canManageSession(caller, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can post messages to this session")
		return
	}
	var req postMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Content) == "" && len(req.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "content or attachments required")
		return
	}
	// V-01: Reject per-request yolo escalation from non-admins.
	if req.ExecutionMode == mcp.ExecModeYOLO {
		if !isAdminRole(caller.Role) {
			writeError(w, http.StatusForbidden, "admin privileges required for yolo execution mode")
			return
		}
	}
	req.CallerUserID = caller.ID
	req.CallerRole = caller.Role

	var attJSON string
	if len(req.Attachments) > 0 {
		if len(req.Attachments) > 5 {
			req.Attachments = req.Attachments[:5]
		}
		if b, err := json.Marshal(req.Attachments); err == nil {
			attJSON = string(b)
		}
	}

	userMsg, err := s.store.AppendMessage(r.Context(), store.Message{
		SessionID:       sessionID,
		Role:            "user",
		AuthorName:      req.AuthorName,
		Content:         req.Content,
		AttachmentsJSON: attJSON,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if (sess.Title == "" || sess.Title == "New Session") && sess.Kind != "meta_bot" && sess.Kind != "meta_team" {
		title := strings.TrimSpace(req.Content)
		if title == "" && len(req.Attachments) > 0 {
			title = req.Attachments[0].Name
		}
		if len(title) > 60 {
			title = title[:60] + "..."
		}
		_ = s.store.UpdateSessionTitle(r.Context(), sessionID, title)
	}

	wantsStream := r.URL.Query().Get("stream") == "true" || strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	if wantsStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ := w.(http.Flusher)

		events, cancel := s.hub.Subscribe(sessionID)
		defer cancel()

		done := make(chan struct{})
		go func() {
			defer close(done)
			s.runLLMTurn(r.Context(), sess, req)
		}()

		for {
			select {
			case <-r.Context().Done():
				return
			case evt, ok := <-events:
				if !ok {
					return
				}
				_ = writeSSEEvent(w, flusher, evt)
				if evt.Type == "message_saved" || evt.Type == "error" {
					return
				}
			case <-done:
				for {
					select {
					case evt, ok := <-events:
						if !ok {
							return
						}
						_ = writeSSEEvent(w, flusher, evt)
					default:
						return
					}
				}
			}
		}
	}

	go s.runLLMTurn(context.Background(), sess, req)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"message": userMsg,
	})
}

func (s *Server) handleCancelSessionTurn(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canManageSession(u, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can cancel a turn")
		return
	}
	cancelled := s.cancelSessionTurn(sessionID)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": cancelled})
}

func (s *Server) handleRegenerateMessage(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	caller, hasUser := currentUser(r.Context())
	if !hasUser || !s.canManageSession(caller, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can regenerate answers")
		return
	}
	var req postMessageRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	// V-01: Reject per-request yolo escalation from non-admins.
	if req.ExecutionMode == mcp.ExecModeYOLO {
		if !isAdminRole(caller.Role) {
			writeError(w, http.StatusForbidden, "admin privileges required for yolo execution mode")
			return
		}
	}

	s.cancelSessionTurn(sessionID)

	msgs, err := s.store.ListMessages(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lastUserIdx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		writeError(w, http.StatusBadRequest, "no user message to regenerate from")
		return
	}
	lastUser := msgs[lastUserIdx]
	var oldIDs []string
	for i := lastUserIdx + 1; i < len(msgs); i++ {
		oldIDs = append(oldIDs, msgs[i].ID)
	}

	// D04: Do not delete the previous assistant reply yet; keep it in SQLite until the
	// regenerated response succeeds so provider errors or cancellations never destroy history.
	req.Content = lastUser.Content
	req.AuthorName = lastUser.AuthorName
	req.CallerUserID = caller.ID
	req.CallerRole = caller.Role
	req.RegenerateAfterMsgID = lastUser.ID
	req.RegenerateOldIDs = oldIDs
	go s.runLLMTurn(context.Background(), sess, req)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"regenerating":         true,
		"last_user_message_id": lastUser.ID,
	})
}

func (s *Server) handleSessionStream(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	events, cancel := s.hub.Subscribe(sessionID)
	defer cancel()

	_, _ = fmt.Fprintf(w, ": connected session=%s\n\n", sessionID)
	if flusher != nil {
		flusher.Flush()
	}

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case evt, ok := <-events:
			if !ok {
				return
			}
			if err := writeSSEEvent(w, flusher, evt); err != nil {
				return
			}
		}
	}
}
