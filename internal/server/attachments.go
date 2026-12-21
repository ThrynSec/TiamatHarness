package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

const (
	maxAttachmentBytes     = 10 << 20 // 10 MiB per uploaded file
	maxInlineTextFileBytes = 64 << 10 // 64 KiB injected per text attachment
)

// Attachment represents a file attached to a user message in a session.
type Attachment struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`
	Kind     string `json:"kind"` // "image" | "text" | "binary"
	URL      string `json:"url"`
}

func (s *Server) attachmentsDir(sessionID string) string {
	return filepath.Join(s.cfg.HomeDir, "attachments", sessionID)
}

func isSafeAttachmentID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return false
	}
	return true
}

func classifyAttachment(filename, detectedMime string, sample []byte) (kind string, mimeType string) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".png":
		return "image", "image/png"
	case ".jpg", ".jpeg":
		return "image", "image/jpeg"
	case ".webp":
		return "image", "image/webp"
	case ".gif":
		return "image", "image/gif"
	}
	if strings.HasPrefix(detectedMime, "image/png") ||
		strings.HasPrefix(detectedMime, "image/jpeg") ||
		strings.HasPrefix(detectedMime, "image/webp") ||
		strings.HasPrefix(detectedMime, "image/gif") {
		return "image", strings.Split(detectedMime, ";")[0]
	}

	textExts := map[string]string{
		".txt": "text/plain", ".md": "text/markdown", ".json": "application/json",
		".yaml": "text/yaml", ".yml": "text/yaml", ".csv": "text/csv",
		".xml": "application/xml", ".html": "text/html", ".css": "text/css",
		".js": "text/javascript", ".ts": "text/typescript", ".tsx": "text/typescript",
		".jsx": "text/javascript", ".go": "text/plain", ".py": "text/x-python",
		".rs": "text/plain", ".java": "text/plain", ".c": "text/plain",
		".cpp": "text/plain", ".h": "text/plain", ".sh": "text/plain",
		".ps1": "text/plain", ".sql": "text/plain", ".toml": "text/plain",
		".ini": "text/plain", ".log": "text/plain", ".env": "text/plain",
	}
	if m, ok := textExts[ext]; ok && utf8.Valid(sample) {
		return "text", m
	}
	if strings.HasPrefix(detectedMime, "text/") && utf8.Valid(sample) {
		return "text", strings.Split(detectedMime, ";")[0]
	}
	return "binary", strings.Split(detectedMime, ";")[0]
}

func sanitizeExt(filename string) string {
	ext := strings.ToLower(filepath.Ext(filepath.Base(filename)))
	if len(ext) > 12 {
		return ""
	}
	for _, r := range ext {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.') {
			return ""
		}
	}
	return ext
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canManageSession(u, sess) {
		writeError(w, http.StatusForbidden, "only the session owner can upload attachments to this session")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentBytes+(1<<20))
	if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
		writeError(w, http.StatusBadRequest, "file too large (max 10 MiB) or invalid multipart form")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing 'file' form field")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxAttachmentBytes+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read uploaded file")
		return
	}
	if int64(len(data)) > maxAttachmentBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file exceeds 10 MiB limit")
		return
	}

	origName := filepath.Base(strings.TrimSpace(header.Filename))
	if origName == "" || origName == "." {
		origName = "attachment"
	}
	detectedMime := http.DetectContentType(data)
	kind, mimeType := classifyAttachment(origName, detectedMime, data)

	attID := uuid.NewString() + sanitizeExt(origName)
	dir := s.attachmentsDir(sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create attachments directory")
		return
	}
	dest := filepath.Join(dir, attID)
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store attachment")
		return
	}

	att := Attachment{
		ID:       attID,
		Name:     origName,
		MimeType: mimeType,
		Size:     int64(len(data)),
		Kind:     kind,
		URL:      fmt.Sprintf("/api/sessions/%s/attachments/%s", sessionID, attID),
	}
	writeJSON(w, http.StatusCreated, att)
}

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	attID := chi.URLParam(r, "attID")
	if !isSafeAttachmentID(attID) {
		writeError(w, http.StatusBadRequest, "invalid attachment id")
		return
	}
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}

	fullPath := filepath.Join(s.attachmentsDir(sessionID), attID)
	data, err := os.ReadFile(fullPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}

	detectedMime := http.DetectContentType(data)
	kind, mimeType := classifyAttachment(attID, detectedMime, data)

	w.Header().Set("X-Content-Type-Options", "nosniff")
	if kind == "image" {
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Content-Disposition", "inline")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(attID)))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) buildProviderMessage(sessionID string, m store.Message) provider.Message {
	pm := provider.Message{
		Role:       m.Role,
		Content:    m.Content,
		ToolCallID: m.ToolCallID,
		Name:       m.AuthorName,
	}
	if m.ToolCallsJSON != "" {
		_ = json.Unmarshal([]byte(m.ToolCallsJSON), &pm.ToolCalls)
	}
	if m.AttachmentsJSON == "" {
		return pm
	}

	var atts []Attachment
	if err := json.Unmarshal([]byte(m.AttachmentsJSON), &atts); err != nil || len(atts) == 0 {
		return pm
	}

	var textBuf strings.Builder
	if strings.TrimSpace(m.Content) != "" {
		textBuf.WriteString(m.Content)
	}
	var imageParts []provider.ContentPart

	for _, att := range atts {
		if !isSafeAttachmentID(att.ID) {
			continue
		}
		fullPath := filepath.Join(s.attachmentsDir(sessionID), att.ID)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		switch att.Kind {
		case "image":
			dataURI := fmt.Sprintf("data:%s;base64,%s", att.MimeType, base64.StdEncoding.EncodeToString(data))
			imageParts = append(imageParts, provider.ContentPart{
				Type:     "image_url",
				ImageURL: dataURI,
				MimeType: att.MimeType,
			})
		case "text":
			body := string(data)
			truncated := ""
			if len(body) > maxInlineTextFileBytes {
				body = body[:maxInlineTextFileBytes]
				truncated = "\n... [truncated]"
			}
			if textBuf.Len() > 0 {
				textBuf.WriteString("\n\n")
			}
			textBuf.WriteString(fmt.Sprintf("<attached_file name=%q>\n%s%s\n</attached_file>", att.Name, body, truncated))
		default:
			if textBuf.Len() > 0 {
				textBuf.WriteString("\n\n")
			}
			textBuf.WriteString(fmt.Sprintf("[Attached file: %s (%s, %d bytes)]", att.Name, att.MimeType, att.Size))
		}
	}

	finalText := textBuf.String()
	if len(imageParts) > 0 {
		parts := make([]provider.ContentPart, 0, len(imageParts)+1)
		if finalText != "" {
			parts = append(parts, provider.ContentPart{Type: "text", Text: finalText})
		}
		parts = append(parts, imageParts...)
		pm.Parts = parts
		pm.Content = finalText
	} else {
		pm.Content = finalText
	}
	return pm
}
