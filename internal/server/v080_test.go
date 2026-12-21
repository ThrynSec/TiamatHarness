package server

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"tiamat-harness/internal/config"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func TestV080ModelPricingUpdateAndSessionCostReset(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig(dir)
	cfg.Providers[0].Enabled = true
	cfg.Providers[0].Models = []config.ModelConfig{{ID: "gpt-4o", Name: "GPT-4o"}}

	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	reg, err := provider.NewRegistry(cfg)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	s := New(cfg, st, reg)
	s.EnableAuth("desktop-secret")

	_, adminCookie := createTestUserCookie(t, st, "pricing-admin", "admin")
	userA, cookieA := createTestUserCookie(t, st, "pricing-user-a", "user")
	_, cookieB := createTestUserCookie(t, st, "pricing-user-b", "user")

	doJSON := func(method, target string, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		s.Router().ServeHTTP(rec, req)
		return rec
	}

	// 1. Non-admin cannot update pricing (403)
	if rec := doJSON(http.MethodPut, "/api/providers/openai/pricing", cookieA, map[string]any{
		"model_id":           "gpt-4o",
		"input_cost_per_1m":  9.0,
		"output_cost_per_1m": 18.0,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin PUT pricing expected 403, got %d", rec.Code)
	}

	// 2. Admin updates custom model pricing -> EstimateCost reflects it immediately
	if rec := doJSON(http.MethodPut, "/api/providers/openai/pricing", adminCookie, map[string]any{
		"model_id":                 "gpt-4o",
		"input_cost_per_1m":        4.0,
		"cached_input_cost_per_1m": 1.0,
		"output_cost_per_1m":       12.0,
	}); rec.Code != http.StatusOK {
		t.Fatalf("admin PUT pricing expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	gotCost := reg.EstimateCost("openai", "gpt-4o", &provider.Usage{
		PromptTokens:     500_000,
		CachedTokens:     250_000,
		CompletionTokens: 250_000,
	})
	// 0.25*4 + 0.25*1 + 0.25*12 = 1.0 + 0.25 + 3.0 = 4.25
	if math.Abs(gotCost-4.25) > 1e-9 {
		t.Fatalf("expected EstimateCost 4.25 after custom override, got %.6f", gotCost)
	}

	// 3. Session cost reset: only owner can reset, persists cost_reset_at
	sess, err := st.CreateSession(context.Background(), store.Session{
		Kind:   "bot_chat",
		UserID: userA.ID,
		Title:  "Cost Test",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if rec := doJSON(http.MethodPost, "/api/sessions/"+sess.ID+"/cost-reset", cookieB, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("other user cost-reset expected 403, got %d", rec.Code)
	}
	rec := doJSON(http.MethodPost, "/api/sessions/"+sess.ID+"/cost-reset", cookieA, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner cost-reset expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated store.Session
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if updated.CostResetAt == nil || updated.CostResetAt.IsZero() {
		t.Fatalf("expected non-empty cost_reset_at after reset, got %+v", updated)
	}

	persisted, err := st.GetSession(context.Background(), sess.ID)
	if err != nil || persisted.CostResetAt == nil {
		t.Fatalf("expected cost_reset_at persisted in SQLite, got %+v err=%v", persisted, err)
	}
}
