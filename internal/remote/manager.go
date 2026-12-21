package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"tiamat-harness/internal/secrets"
)

const sessionCookieName = "tiamat_session"

// Server represents a saved connection to a remote Tiamat Harness instance.
// Plaintext passwords are never stored — only the authenticated session cookie token.
type Server struct {
	ID            string `json:"id"`
	OwnerID       string `json:"owner_id,omitempty"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	Username      string `json:"username"`
	SessionCookie string `json:"session_cookie,omitempty"`
	Status        string `json:"status"` // "connected" | "auth_expired" | "unreachable"
	LastError     string `json:"last_error,omitempty"`
	LastCheckedAt string `json:"last_checked_at,omitempty"`
}

// PublicServer is the safe view returned to the frontend (omits SessionCookie).
type PublicServer struct {
	ID            string `json:"id"`
	OwnerID       string `json:"owner_id,omitempty"`
	Name          string `json:"name"`
	BaseURL       string `json:"base_url"`
	Username      string `json:"username"`
	Status        string `json:"status"`
	LastError     string `json:"last_error,omitempty"`
	LastCheckedAt string `json:"last_checked_at,omitempty"`
}

func (s Server) effectiveOwner() string {
	if strings.TrimSpace(s.OwnerID) == "" {
		return "superadmin"
	}
	return s.OwnerID
}

func (s Server) Public() PublicServer {
	return PublicServer{
		ID:            s.ID,
		OwnerID:       s.effectiveOwner(),
		Name:          s.Name,
		BaseURL:       s.BaseURL,
		Username:      s.Username,
		Status:        s.Status,
		LastError:     s.LastError,
		LastCheckedAt: s.LastCheckedAt,
	}
}

// Manager persists remote Tiamat server connections and proxies authenticated requests.
type Manager struct {
	mu           sync.RWMutex
	filePath     string
	servers      map[string]Server
	order        []string
	client       *http.Client
	streamClient *http.Client
}

func NewManager(homeDir string) (*Manager, error) {
	secrets.Init(homeDir)
	noRedirect := func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	m := &Manager{
		filePath: filepath.Join(homeDir, "remotes.json"),
		servers:  make(map[string]Server),
		client: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: noRedirect,
		},
		streamClient: &http.Client{
			Timeout:       0, // SSE streams stay open until ctx is cancelled
			CheckRedirect: noRedirect,
		},
	}
	if err := m.load(); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return m, nil
}

func (m *Manager) load() error {
	data, err := os.ReadFile(m.filePath)
	if err != nil {
		return err
	}
	var list []Server
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.servers = make(map[string]Server, len(list))
	m.order = make([]string, 0, len(list))
	hadPlaintext := false
	for _, s := range list {
		if s.ID == "" {
			continue
		}
		if s.SessionCookie != "" {
			if !secrets.IsEncrypted(s.SessionCookie) {
				hadPlaintext = true
			} else if dec, decErr := secrets.Decrypt(s.SessionCookie); decErr == nil {
				s.SessionCookie = dec
			}
		}
		m.servers[s.ID] = s
		m.order = append(m.order, s.ID)
	}
	if hadPlaintext {
		_ = m.saveLocked()
	}
	return nil
}

func (m *Manager) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(m.filePath), 0o700); err != nil {
		return err
	}
	list := make([]Server, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.servers[id]; ok {
			if s.SessionCookie != "" {
				enc, err := secrets.Encrypt(s.SessionCookie)
				if err != nil {
					return fmt.Errorf("encrypt remote session cookie for %s: %w", s.ID, err)
				}
				s.SessionCookie = enc
			}
			list = append(list, s)
		}
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.filePath)
}

func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("server URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("server URL must be a valid http:// or https:// URL")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func (m *Manager) authenticate(ctx context.Context, baseURL, username, password string) (string, error) {
	payload, _ := json.Marshal(map[string]string{
		"username": username,
		"password": password,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/auth/login", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", baseURL)

	resp, err := m.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach remote server: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&errBody)
		if errBody.Error != "" {
			return "", fmt.Errorf("remote login failed: %s", errBody.Error)
		}
		return "", fmt.Errorf("remote login failed with HTTP %d", resp.StatusCode)
	}

	var cookieVal string
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName && c.Value != "" {
			cookieVal = c.Value
			break
		}
	}
	if cookieVal == "" {
		return "", fmt.Errorf("remote server did not return a %s session cookie", sessionCookieName)
	}

	// Verify the session cookie with GET /api/auth/me
	meReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/auth/me", nil)
	if err != nil {
		return "", err
	}
	meReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieVal})
	meResp, err := m.client.Do(meReq)
	if err != nil {
		return "", fmt.Errorf("failed to verify remote session: %w", err)
	}
	defer meResp.Body.Close()
	if meResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("remote session verification failed (HTTP %d)", meResp.StatusCode)
	}
	return cookieVal, nil
}

// Connect authenticates against a remote Tiamat server and saves the connection scoped to ownerID.
func (m *Manager) Connect(ctx context.Context, ownerID, name, rawURL, username, password string) (PublicServer, error) {
	baseURL, err := normalizeBaseURL(rawURL)
	if err != nil {
		return PublicServer{}, err
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return PublicServer{}, fmt.Errorf("username and password are required")
	}
	if strings.TrimSpace(ownerID) == "" {
		ownerID = "superadmin"
	}
	name = strings.TrimSpace(name)
	if name == "" {
		if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
			name = u.Host
		} else {
			name = "Remote Tiamat"
		}
	}

	cookieVal, err := m.authenticate(ctx, baseURL, username, password)
	if err != nil {
		return PublicServer{}, err
	}

	srv := Server{
		ID:            uuid.NewString(),
		OwnerID:       ownerID,
		Name:          name,
		BaseURL:       baseURL,
		Username:      username,
		SessionCookie: cookieVal,
		Status:        "connected",
		LastCheckedAt: time.Now().UTC().Format(time.RFC3339),
	}

	m.mu.Lock()
	m.servers[srv.ID] = srv
	m.order = append(m.order, srv.ID)
	err = m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return PublicServer{}, err
	}
	return srv.Public(), nil
}

// Reauth refreshes the session cookie for an existing remote server.
func (m *Manager) Reauth(ctx context.Context, id, username, password string) (PublicServer, error) {
	m.mu.RLock()
	existing, ok := m.servers[id]
	m.mu.RUnlock()
	if !ok {
		return PublicServer{}, fmt.Errorf("remote server not found")
	}
	if strings.TrimSpace(username) == "" {
		username = existing.Username
	}
	cookieVal, err := m.authenticate(ctx, existing.BaseURL, username, password)
	if err != nil {
		return PublicServer{}, err
	}

	m.mu.Lock()
	existing.Username = username
	existing.SessionCookie = cookieVal
	existing.Status = "connected"
	existing.LastError = ""
	existing.LastCheckedAt = time.Now().UTC().Format(time.RFC3339)
	m.servers[id] = existing
	err = m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return PublicServer{}, err
	}
	return existing.Public(), nil
}

// Delete removes a saved remote server connection.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.servers[id]; !ok {
		return fmt.Errorf("remote server not found")
	}
	delete(m.servers, id)
	nextOrder := make([]string, 0, len(m.order))
	for _, oid := range m.order {
		if oid != id {
			nextOrder = append(nextOrder, oid)
		}
	}
	m.order = nextOrder
	return m.saveLocked()
}

// List returns all saved remote servers (without session tokens).
func (m *Manager) List() []PublicServer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PublicServer, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.servers[id]; ok {
			out = append(out, s.Public())
		}
	}
	return out
}

// ListForOwner returns only remote servers owned by ownerID (F-03 per-user isolation).
func (m *Manager) ListForOwner(ownerID string) []PublicServer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PublicServer, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.servers[id]; ok && s.effectiveOwner() == ownerID {
			out = append(out, s.Public())
		}
	}
	return out
}

// CanAccess returns true strictly when remoteID exists and is owned by userID (F-03).
func (m *Manager) CanAccess(remoteID, userID string) bool {
	if userID == "" {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.servers[remoteID]
	if !ok {
		return false
	}
	return s.effectiveOwner() == userID
}

// Get returns a remote server by ID.
func (m *Manager) Get(id string) (Server, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.servers[id]
	return s, ok
}

func (m *Manager) updateStatus(id, status, lastErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.servers[id]
	if !ok {
		return
	}
	if s.Status == status && s.LastError == lastErr {
		return
	}
	s.Status = status
	s.LastError = lastErr
	s.LastCheckedAt = time.Now().UTC().Format(time.RFC3339)
	m.servers[id] = s
	_ = m.saveLocked()
}

// DoRequest proxies an authenticated request to a saved remote Tiamat server.
func (m *Manager) DoRequest(ctx context.Context, id, method, apiPath, rawQuery string, body io.Reader, contentType string, streaming bool) (*http.Response, error) {
	srv, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("remote server not found")
	}
	if !strings.HasPrefix(apiPath, "/api/") {
		return nil, fmt.Errorf("invalid remote API path")
	}
	targetURL := srv.BaseURL + apiPath
	if rawQuery != "" {
		targetURL += "?" + rawQuery
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Origin", srv.BaseURL)
	if streaming {
		req.Header.Set("Accept", "text/event-stream")
	}
	if srv.SessionCookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: srv.SessionCookie})
	}

	httpClient := m.client
	if streaming {
		httpClient = m.streamClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			m.updateStatus(id, "unreachable", err.Error())
		}
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		m.updateStatus(id, "auth_expired", "remote session expired — please sign in again")
	} else if resp.StatusCode < 500 && srv.Status != "connected" {
		m.updateStatus(id, "connected", "")
	}
	return resp, nil
}
