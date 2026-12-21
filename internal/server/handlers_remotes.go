package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"tiamat-harness/internal/remote"
)

func (s *Server) SetRemotes(rm *remote.Manager) {
	s.remotes = rm
}

func (s *Server) handleListRemotes(w http.ResponseWriter, r *http.Request) {
	if s.remotes == nil {
		writeJSON(w, http.StatusOK, map[string]any{"remotes": []any{}})
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"remotes": s.remotes.ListForOwner(u.ID)})
}

func (s *Server) handleConnectRemote(w http.ResponseWriter, r *http.Request) {
	if s.remotes == nil {
		writeError(w, http.StatusServiceUnavailable, "remote manager unavailable")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var body struct {
		Name     string `json:"name"`
		BaseURL  string `json:"base_url"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	srv, err := s.remotes.Connect(r.Context(), u.ID, body.Name, body.BaseURL, body.Username, body.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, srv)
}

func (s *Server) handleReauthRemote(w http.ResponseWriter, r *http.Request) {
	if s.remotes == nil {
		writeError(w, http.StatusServiceUnavailable, "remote manager unavailable")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	id := chi.URLParam(r, "remoteID")
	if !s.remotes.CanAccess(id, u.ID) {
		writeError(w, http.StatusForbidden, "access denied to remote server")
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
	srv, err := s.remotes.Reauth(r.Context(), id, body.Username, body.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, srv)
}

func (s *Server) handleDeleteRemote(w http.ResponseWriter, r *http.Request) {
	if s.remotes == nil {
		writeError(w, http.StatusServiceUnavailable, "remote manager unavailable")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	id := chi.URLParam(r, "remoteID")
	if !s.remotes.CanAccess(id, u.ID) {
		writeError(w, http.StatusForbidden, "access denied to remote server")
		return
	}
	if err := s.remotes.Delete(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) proxyRemote(w http.ResponseWriter, r *http.Request, apiPath string) {
	if s.remotes == nil {
		writeError(w, http.StatusServiceUnavailable, "remote manager unavailable")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	remoteID := chi.URLParam(r, "remoteID")
	if !s.remotes.CanAccess(remoteID, u.ID) {
		writeError(w, http.StatusForbidden, "access denied to remote server")
		return
	}
	resp, err := s.remotes.DoRequest(
		r.Context(),
		remoteID,
		r.Method,
		apiPath,
		r.URL.RawQuery,
		r.Body,
		r.Header.Get("Content-Type"),
		false,
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handleRemoteStream(w http.ResponseWriter, r *http.Request) {
	if s.remotes == nil {
		writeError(w, http.StatusServiceUnavailable, "remote manager unavailable")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	remoteID := chi.URLParam(r, "remoteID")
	if !s.remotes.CanAccess(remoteID, u.ID) {
		writeError(w, http.StatusForbidden, "access denied to remote server")
		return
	}
	sid := chi.URLParam(r, "sid")
	resp, err := s.remotes.DoRequest(
		r.Context(),
		remoteID,
		http.MethodGet,
		"/api/sessions/"+url.PathEscape(sid)+"/stream",
		"",
		nil,
		"",
		true,
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	buf := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			flusher.Flush()
		}
		if readErr != nil {
			return
		}
	}
}

func (s *Server) registerRemoteRoutes(r chi.Router) {
	// Management routes (admin/superadmin)
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdminMiddleware)
		r.Post("/remotes", s.handleConnectRemote)
		r.Post("/remotes/{remoteID}/reauth", s.handleReauthRemote)
		r.Delete("/remotes/{remoteID}", s.handleDeleteRemote)
	})

	// Read & strictly allowlisted proxy routes (authenticated users)
	r.Get("/remotes", s.handleListRemotes)
	r.Get("/remotes/{remoteID}/bots", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/bots")
	})
	r.Get("/remotes/{remoteID}/providers", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/providers")
	})
	r.Post("/remotes/{remoteID}/bots/{botID}/meta-session", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/bots/"+url.PathEscape(chi.URLParam(req, "botID"))+"/meta-session")
	})
	r.Get("/remotes/{remoteID}/sessions", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions")
	})
	r.Post("/remotes/{remoteID}/sessions", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions")
	})
	r.Get("/remotes/{remoteID}/sessions/{sid}", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid")))
	})
	r.Delete("/remotes/{remoteID}/sessions/{sid}", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid")))
	})
	r.Post("/remotes/{remoteID}/sessions/{sid}/messages", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/messages")
	})
	r.Post("/remotes/{remoteID}/sessions/{sid}/cancel", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/cancel")
	})
	r.Post("/remotes/{remoteID}/sessions/{sid}/regenerate", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/regenerate")
	})
	r.Post("/remotes/{remoteID}/sessions/{sid}/fork", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/fork")
	})
	r.Post("/remotes/{remoteID}/sessions/{sid}/cost-reset", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/cost-reset")
	})
	r.Get("/remotes/{remoteID}/sessions/{sid}/stream", s.handleRemoteStream)
	r.Get("/remotes/{remoteID}/sessions/{sid}/traces", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/traces")
	})
	r.Get("/remotes/{remoteID}/sessions/{sid}/workspace-file", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/workspace-file")
	})
	r.Post("/remotes/{remoteID}/sessions/{sid}/attachments", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/attachments")
	})
	r.Get("/remotes/{remoteID}/sessions/{sid}/attachments/{attID}", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/sessions/"+url.PathEscape(chi.URLParam(req, "sid"))+"/attachments/"+url.PathEscape(chi.URLParam(req, "attID")))
	})
	r.Post("/remotes/{remoteID}/approvals/{aid}", func(w http.ResponseWriter, req *http.Request) {
		s.proxyRemote(w, req, "/api/approvals/"+url.PathEscape(chi.URLParam(req, "aid")))
	})
}
