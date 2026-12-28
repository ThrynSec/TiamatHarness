package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/team"
)

const (
	sessionCookieName = "tiamat_session"
	minPasswordLength = 12
)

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

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func generateToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

type loginRateLimiter struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
}

func newLoginRateLimiter() *loginRateLimiter {
	return &loginRateLimiter{limiters: make(map[string]*rate.Limiter)}
}

func (l *loginRateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.limiters) > 4096 {
		l.limiters = make(map[string]*rate.Limiter)
	}
	lim, ok := l.limiters[key]
	if !ok {
		// 1 attempt every 6 seconds, burst of 10
		lim = rate.NewLimiter(rate.Every(6*time.Second), 10)
		l.limiters[key] = lim
	}
	return lim.Allow()
}

func (s *Server) EnableAuth(desktopToken string) {
	s.authEnabled = true
	s.desktopMu.Lock()
	s.desktopToken = desktopToken
	s.desktopTokenUsed = false
	s.desktopMu.Unlock()
	s.router = s.buildRouter()
}

// consumeDesktopToken validates and marks the one-time desktop handshake token as consumed.
func (s *Server) consumeDesktopToken(candidate string) bool {
	if candidate == "" {
		return false
	}
	s.desktopMu.Lock()
	defer s.desktopMu.Unlock()
	if s.desktopToken == "" || s.desktopTokenUsed {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(candidate), []byte(s.desktopToken)) != 1 {
		return false
	}
	s.desktopTokenUsed = true
	return true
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

	authSess, err := s.store.GetAuthSession(r.Context(), token)
	if err != nil {
		return store.User{}, false
	}
	if authSess.UserID == superadminUser.ID {
		return superadminUser, true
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

func (s *Server) requireAdminMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, ok := currentUser(r.Context())
		if !ok || !isAdminRole(caller.Role) {
			writeError(w, http.StatusForbidden, "admin privileges required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	count, _ := s.store.CountUsers(r.Context())
	u, ok := s.resolveRequestUser(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated":  false,
			"has_web_users":  count > 0,
			"office_enabled": s.isOfficeEnabled(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":  true,
		"user":           u,
		"has_web_users":  count > 0,
		"office_enabled": s.isOfficeEnabled(),
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if s.loginLimiter != nil && !s.loginLimiter.allow(ip) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts; please wait and try again")
		return
	}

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

	tok, err := generateToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate session token")
		return
	}
	if err := s.store.CreateAuthSession(r.Context(), tok, u.ID, 30*24*time.Hour); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecureRequest(r),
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
		_ = s.store.DeleteAuthSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecureRequest(r),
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
	mcpPerms := make(map[string]map[string]bool, len(users))
	for _, u := range users {
		mcpPerms[u.ID] = s.effectiveUserMCPPermissions(u.ID, u.Role)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":           users,
		"mcp_permissions": mcpPerms,
	})
}

func (s *Server) effectiveUserMCPPermissions(userID, role string) map[string]bool {
	out := make(map[string]bool)
	if s.mcp == nil {
		return out
	}
	for _, srv := range s.mcp.ListServers() {
		out[srv.Name] = s.isUserMCPAllowed(userID, role, srv.Name)
	}
	return out
}

func (s *Server) handleGetUserMCPPermissions(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var target store.User
	if id == superadminUser.ID {
		target = superadminUser
	} else {
		u, err := s.store.GetUserByID(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		target = u
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":     target.ID,
		"permissions": s.effectiveUserMCPPermissions(target.ID, target.Role),
	})
}

func (s *Server) handleUpdateUserMCPPermissions(w http.ResponseWriter, r *http.Request) {
	caller, ok := currentUser(r.Context())
	if !ok || !isAdminRole(caller.Role) {
		writeError(w, http.StatusForbidden, "admin privileges required")
		return
	}
	id := chi.URLParam(r, "id")
	var target store.User
	if id == superadminUser.ID {
		target = superadminUser
	} else {
		u, err := s.store.GetUserByID(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		target = u
	}
	var body struct {
		Permissions map[string]bool `json:"permissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.store.SetUserMCPPermissions(r.Context(), target.ID, body.Permissions); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":     target.ID,
		"permissions": s.effectiveUserMCPPermissions(target.ID, target.Role),
	})
}

func (s *Server) handleGetMyFavorites(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	favs, exists, err := s.store.GetUserFavorites(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// One-time seamless migration for local superadmin from legacy config.yaml defaults.favorite_models.
	if !exists && u.ID == superadminUser.ID && s.cfg != nil && len(s.cfg.Defaults.FavoriteModels) > 0 {
		favs = append([]string(nil), s.cfg.Defaults.FavoriteModels...)
		_ = s.store.SetUserFavorites(r.Context(), u.ID, favs)
	}
	if favs == nil {
		favs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorite_models": favs})
}

func (s *Server) handleUpdateMyFavorites(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var body struct {
		FavoriteModels []string `json:"favorite_models"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	seen := make(map[string]bool)
	clean := make([]string, 0, len(body.FavoriteModels))
	for _, raw := range body.FavoriteModels {
		m := strings.TrimSpace(raw)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		clean = append(clean, m)
	}
	if err := s.store.SetUserFavorites(r.Context(), u.ID, clean); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorite_models": clean})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	caller, ok := currentUser(r.Context())
	if !ok || !isAdminRole(caller.Role) {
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
	if len(body.Password) < minPasswordLength {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("password must be at least %d characters", minPasswordLength))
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
	caller, ok := currentUser(r.Context())
	if !ok || !isAdminRole(caller.Role) {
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

// canAccessBot grants read/chat access to a bot (owner, public, shared, or opt-in admin).
func (s *Server) canAccessBot(u store.User, snap bot.BotSnapshot) bool {
	if s.adminCanSeeAll(u) {
		return true
	}
	cfg := snap.Config
	owner := cfg.OwnerID
	if owner == "" {
		owner = superadminUser.ID
	}
	if owner == u.ID {
		return true
	}
	switch strings.ToLower(cfg.Visibility) {
	case "public":
		return true
	case "shared":
		for _, target := range cfg.SharedWith {
			if target == u.ID {
				return true
			}
		}
	}
	return false
}

// canManageBot grants write/edit/delete/Discord management rights strictly to the bot owner
// or desktop superadmin (F-07: opt-in "Admin see all" is strictly read-only).
func (s *Server) canManageBot(u store.User, snap bot.BotSnapshot) bool {
	if u.Role == superadminUser.Role {
		return true
	}
	owner := snap.Config.OwnerID
	if owner == "" {
		owner = superadminUser.ID
	}
	return owner == u.ID
}

// canAccessTeam grants read/chat access to a team (owner, public, shared, or opt-in admin).
func (s *Server) canAccessTeam(u store.User, t team.TeamConfig) bool {
	if s.adminCanSeeAll(u) {
		return true
	}
	owner := t.OwnerID
	if owner == "" {
		owner = superadminUser.ID
	}
	if owner == u.ID {
		return true
	}
	switch strings.ToLower(t.Visibility) {
	case "public":
		return true
	case "shared":
		for _, target := range t.SharedWith {
			if target == u.ID {
				return true
			}
		}
	}
	return false
}

// canManageTeam grants edit/delete rights on a team strictly to the owner or desktop superadmin (F-07).
func (s *Server) canManageTeam(u store.User, t team.TeamConfig) bool {
	if u.Role == superadminUser.Role {
		return true
	}
	owner := t.OwnerID
	if owner == "" {
		owner = superadminUser.ID
	}
	return owner == u.ID
}

// canAccessSession grants read access to the session owner (or opt-in read-only admin).
func (s *Server) canAccessSession(u store.User, sess store.Session) bool {
	if s.adminCanSeeAll(u) {
		return true
	}
	owner := sess.UserID
	if owner == "" {
		owner = superadminUser.ID
	}
	return owner == u.ID
}

// canManageSession grants write/mutate/delete rights strictly to the session owner or desktop superadmin (F-07).
func (s *Server) canManageSession(u store.User, sess store.Session) bool {
	if u.Role == superadminUser.Role {
		return true
	}
	owner := sess.UserID
	if owner == "" {
		owner = superadminUser.ID
	}
	return owner == u.ID
}
