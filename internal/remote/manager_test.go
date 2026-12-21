package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteManagerConnectProxyAndExpiry(t *testing.T) {
	validToken := "tok-secret-123"
	expireNext := false

	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Username != "alice" || body.Password != "s3cret-pass!" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid credentials"}`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: validToken, Path: "/"})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"authenticated":true}`))

		case "/api/auth/me":
			c, err := r.Cookie(sessionCookieName)
			if err != nil || c.Value != validToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"authenticated":true}`))

		case "/api/bots":
			if expireNext {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			c, err := r.Cookie(sessionCookieName)
			if err != nil || c.Value != validToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"bots":[{"id":"remote-bot","config":{"id":"remote-bot","name":"Remote Bot"}}]}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer remoteSrv.Close()

	homeDir := t.TempDir()
	mgr, err := NewManager(homeDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	ctx := context.Background()
	// 1. Bad password fails cleanly
	if _, err := mgr.Connect(ctx, "user-a", "Home", remoteSrv.URL, "alice", "wrong"); err == nil {
		t.Fatal("expected bad password to fail")
	}

	// 2. Valid login succeeds and persists scoped to owner user-a
	pub, err := mgr.Connect(ctx, "user-a", "Home Server", remoteSrv.URL, "alice", "s3cret-pass!")
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	if pub.Status != "connected" || pub.Name != "Home Server" || pub.Username != "alice" || pub.OwnerID != "user-a" {
		t.Fatalf("unexpected public server: %+v", pub)
	}
	// F-03: Another local user must not see or access user-a's remote connection
	if len(mgr.ListForOwner("user-b")) != 0 || mgr.CanAccess(pub.ID, "user-b") {
		t.Fatalf("F-03 breach: user-b should not see or access user-a's remote")
	}
	if len(mgr.ListForOwner("user-a")) != 1 || !mgr.CanAccess(pub.ID, "user-a") {
		t.Fatalf("expected user-a to own remote")
	}

	// 3. Reloading from disk preserves connection
	mgr2, err := NewManager(homeDir)
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	if len(mgr2.List()) != 1 {
		t.Fatalf("expected 1 persisted remote server, got %d", len(mgr2.List()))
	}

	// 4. Proxied authenticated request succeeds
	resp, err := mgr2.DoRequest(ctx, pub.ID, http.MethodGet, "/api/bots", "", nil, "", false)
	if err != nil {
		t.Fatalf("DoRequest /api/bots: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "Remote Bot") {
		t.Fatalf("unexpected proxied /api/bots: status=%d body=%s", resp.StatusCode, string(bodyBytes))
	}

	// 5. 401 from remote automatically marks status as auth_expired
	expireNext = true
	resp2, err := mgr2.DoRequest(ctx, pub.ID, http.MethodGet, "/api/bots", "", nil, "", false)
	if err != nil {
		t.Fatalf("DoRequest expired: %v", err)
	}
	resp2.Body.Close()
	if got := mgr2.List()[0].Status; got != "auth_expired" {
		t.Fatalf("expected status auth_expired after 401, got %q", got)
	}

	// 6. Delete removes remote server
	if err := mgr2.Delete(pub.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(mgr2.List()) != 0 {
		t.Fatalf("expected 0 remotes after delete")
	}
}
