package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/team"
)

const sessionCookieName = "tiamat_session"

var superadminUser = store.User{
	ID:       "superadmin",
	Username: "superadmin",
	Role:     "superadmin",
}

type ctxUserKey struct{}

func currentUser(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(ctxUserKey{}).(store.User)
	return u, ok
}

func isAdminRole(role string) bool {
	return role == "superadmin" || role == "admin"
}

func generateToken(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) EnableAuth(desktopToken string) {
	s.authEnabled = true
	s.desktopToken = desktopToken
	s.router = s.buildRouter()
}

func (s *Server) resolveRequestUser(r *http.Request) (store.User, bool) {
	if !s.authEnabled {
		return superadminUser, true
	}

	var token string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		token = strings.TrimSpace(c.Value)
	}
	if token == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	if token == "" {
		return store.User{}, false
	}

	// Native desktop passwordless superadmin token
	if s.desktopToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.desktopToken)) == 1 {
		return superadminUser, true
	}

	authSess, err := s.store.GetAuthSession(r.Context(), token)
	if err != nil {
		return store.User{}, false
	}
	u, err := s.store.GetUserByID(r.Context(), authSess.UserID)
	if err != nil {
		return store.User{}, false
	}
	return u, true
}

func (s *Server) requireAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.resolveRequestUser(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserKey{}, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	count, _ := s.store.CountUsers(r.Context())
	u, ok := s.resolveRequestUser(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"has_web_users": count > 0,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user":          u,
		"has_web_users": count > 0,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" || body.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password are required")
		return
	}

	u, err := s.store.GetUserByUsername(r.Context(), username)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(body.Password)); err != nil {
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	tok := generateToken(32)
	if err := s.store.CreateAuthSession(r.Context(), tok, u.ID, 30*24*time.Hour); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user":          u,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if c.Value != s.desktopToken {
			_ = s.store.DeleteAuthSession(r.Context(), c.Value)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if users == nil {
		users = []store.User{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	caller, _ := currentUser(r.Context())
	if !isAdminRole(caller.Role) {
		writeError(w, http.StatusForbidden, "admin privileges required to create users")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" || strings.EqualFold(username, "superadmin") {
		writeError(w, http.StatusBadRequest, "invalid or reserved username")
		return
	}
	if len(body.Password) < 4 {
		writeError(w, http.StatusBadRequest, "password must be at least 4 characters")
		return
	}
	role := body.Role
	if role != "admin" {
		role = "user"
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}
	created, err := s.store.CreateUser(r.Context(), store.User{
		Username:     username,
		PasswordHash: string(hash),
		Role:         role,
	})
	if err != nil {
		writeError(w, http.StatusConflict, "username already exists")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	caller, _ := currentUser(r.Context())
	if !isAdminRole(caller.Role) {
		writeError(w, http.StatusForbidden, "admin privileges required to delete users")
		return
	}
	id := chi.URLParam(r, "id")
	if id == caller.ID || id == "superadmin" {
		writeError(w, http.StatusBadRequest, "cannot delete this account")
		return
	}
	if err := s.store.DeleteUser(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adminCanSeeAll(u store.User) bool {
	return isAdminRole(u.Role) && s.cfg.Defaults.AdminSeeAll
}

func (s *Server) canAccessBot(u store.User, snap bot.BotSnapshot) bool {
	if s.adminCanSeeAll(u) {
		return true
	}
	cfg := snap.Config
	owner := cfg.OwnerID
	if owner == "" {
		owner = "superadmin"
	}
	if owner == u.ID || owner == u.Username {
		return true
	}
	switch strings.ToLower(cfg.Visibility) {
	case "public":
		return true
	case "shared":
		for _, target := range cfg.SharedWith {
			if target == u.ID || strings.EqualFold(target, u.Username) {
				return true
			}
		}
	}
	return false
}

func (s *Server) canAccessTeam(u store.User, t team.TeamConfig) bool {
	if s.adminCanSeeAll(u) {
		return true
	}
	owner := t.OwnerID
	if owner == "" {
		owner = "superadmin"
	}
	if owner == u.ID || owner == u.Username {
		return true
	}
	switch strings.ToLower(t.Visibility) {
	case "public":
		return true
	case "shared":
		for _, target := range t.SharedWith {
			if target == u.ID || strings.EqualFold(target, u.Username) {
				return true
			}
		}
	}
	return false
}

func (s *Server) canAccessSession(u store.User, sess store.Session) bool {
	if s.adminCanSeeAll(u) {
		return true
	}
	owner := sess.UserID
	if owner == "" {
		owner = "superadmin"
	}
	return owner == u.ID || owner == u.Username
}
