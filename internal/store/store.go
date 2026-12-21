package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// Store wraps the SQLite WAL database for sessions, messages, traces, scratchpads, and FTS5 archives.
type Store struct {
	db *sql.DB
}

type Session struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"` // 'bot_chat' | 'heartbeat' | 'discord' | 'team'
	BotID           string     `json:"bot_id,omitempty"`
	TeamID          string     `json:"team_id,omitempty"`
	UserID          string     `json:"user_id,omitempty"`
	ExternalID      string     `json:"external_id,omitempty"`
	Title           string     `json:"title"`
	WorkspaceDir    string     `json:"workspace_dir,omitempty"`
	ParentSessionID string     `json:"parent_session_id,omitempty"`
	CostResetAt     *time.Time `json:"cost_reset_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type User struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"` // 'superadmin' | 'admin' | 'user'
	CreatedAt    time.Time `json:"created_at"`
}

type AuthSession struct {
	Token     string
	UserID    string
	ExpiresAt time.Time
}

type Message struct {
	ID              string    `json:"id"`
	SessionID       string    `json:"session_id"`
	Role            string    `json:"role"` // 'user' | 'assistant' | 'tool' | 'system'
	AuthorName      string    `json:"author_name,omitempty"`
	Content         string    `json:"content"`
	Reasoning       string    `json:"reasoning,omitempty"`
	ToolCallsJSON   string    `json:"tool_calls_json,omitempty"`
	ToolCallID      string    `json:"tool_call_id,omitempty"`
	AttachmentsJSON string    `json:"attachments_json,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

type Trace struct {
	ID               string    `json:"id"`
	SessionID        string    `json:"session_id"`
	ParentTraceID    string    `json:"parent_trace_id,omitempty"`
	Kind             string    `json:"kind"` // 'llm_call' | 'mcp_tool' | 'swarm_agent' | 'discord_read'
	BotID            string    `json:"bot_id,omitempty"`
	Model            string    `json:"model,omitempty"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	CachedTokens     int       `json:"cached_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	LatencyMs        int64     `json:"latency_ms"`
	Status           string    `json:"status"` // 'ok' | 'error' | 'denied'
	PayloadJSON      string    `json:"payload_json,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

type ScratchpadEntry struct {
	TeamSessionID string    `json:"team_session_id"`
	Key           string    `json:"key"`
	Value         string    `json:"value"`
	UpdatedBy     string    `json:"updated_by,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type ArchivedFact struct {
	BotID      string `json:"bot_id"`
	Fact       string `json:"fact"`
	ArchivedAt string `json:"archived_at"`
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    bot_id TEXT,
    team_id TEXT,
    external_id TEXT,
    title TEXT,
    workspace_dir TEXT,
    parent_session_id TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_sessions_bot_id ON sessions(bot_id);
CREATE INDEX IF NOT EXISTS idx_sessions_external_id ON sessions(external_id);

CREATE TABLE IF NOT EXISTS messages (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    author_name TEXT,
    content TEXT,
    reasoning TEXT,
    tool_calls_json TEXT,
    tool_call_id TEXT,
    attachments_json TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_messages_session_id ON messages(session_id, created_at);

CREATE TABLE IF NOT EXISTS traces (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    parent_trace_id TEXT,
    kind TEXT NOT NULL,
    bot_id TEXT,
    model TEXT,
    prompt_tokens INTEGER DEFAULT 0,
    completion_tokens INTEGER DEFAULT 0,
    cached_tokens INTEGER DEFAULT 0,
    cost_usd REAL DEFAULT 0,
    latency_ms INTEGER DEFAULT 0,
    status TEXT,
    payload_json TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_traces_session_id ON traces(session_id, created_at);

CREATE TABLE IF NOT EXISTS team_scratchpad (
    team_session_id TEXT NOT NULL,
    key TEXT NOT NULL,
    value TEXT NOT NULL,
    updated_by TEXT,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (team_session_id, key)
);

CREATE VIRTUAL TABLE IF NOT EXISTS memory_archive USING fts5(
    bot_id,
    fact,
    archived_at
);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS auth_sessions (
    token TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    expires_at DATETIME NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_preferences (
    user_id TEXT PRIMARY KEY,
    favorite_models_json TEXT NOT NULL DEFAULT '[]',
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_mcp_permissions (
    user_id TEXT NOT NULL,
    server_name TEXT NOT NULL,
    allowed INTEGER NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, server_name)
);
`

// Open initializes SQLite in WAL mode with foreign keys enabled and runs schema migrations.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	// SQLite handles concurrent readers well in WAL mode, and a single writer connection avoids SQLITE_BUSY under heavy concurrency.
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema migrations: %w", err)
	}
	// Safe idempotent migrations for existing databases.
	_, _ = db.Exec(`ALTER TABLE sessions ADD COLUMN workspace_dir TEXT;`)
	_, _ = db.Exec(`ALTER TABLE sessions ADD COLUMN user_id TEXT;`)
	_, _ = db.Exec(`ALTER TABLE sessions ADD COLUMN cost_reset_at DATETIME;`)
	_, _ = db.Exec(`ALTER TABLE messages ADD COLUMN attachments_json TEXT;`)

	return &Store{db: db}, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DB exposes the underlying *sql.DB for advanced queries if needed.
func (s *Store) DB() *sql.DB {
	return s.db
}

func (s *Store) CreateSession(ctx context.Context, sess Session) (Session, error) {
	if sess.ID == "" {
		sess.ID = uuid.NewString()
	}
	if sess.Kind == "" {
		sess.Kind = "bot_chat"
	}
	now := time.Now().UTC()
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = now
	}
	if sess.UpdatedAt.IsZero() {
		sess.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (id, kind, bot_id, team_id, user_id, external_id, title, workspace_dir, parent_session_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sess.ID, sess.Kind, nullStr(sess.BotID), nullStr(sess.TeamID), nullStr(sess.UserID), nullStr(sess.ExternalID),
		sess.Title, nullStr(sess.WorkspaceDir), nullStr(sess.ParentSessionID), sess.CreatedAt, sess.UpdatedAt)
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return sess, nil
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, kind, COALESCE(bot_id,''), COALESCE(team_id,''), COALESCE(user_id,''), COALESCE(external_id,''),
		       COALESCE(title,''), COALESCE(workspace_dir,''), COALESCE(parent_session_id,''), cost_reset_at, created_at, updated_at
		FROM sessions WHERE id = ?
	`, id)
	var sess Session
	var costReset sql.NullTime
	if err := row.Scan(&sess.ID, &sess.Kind, &sess.BotID, &sess.TeamID, &sess.UserID, &sess.ExternalID,
		&sess.Title, &sess.WorkspaceDir, &sess.ParentSessionID, &costReset, &sess.CreatedAt, &sess.UpdatedAt); err != nil {
		return Session{}, err
	}
	if costReset.Valid {
		t := costReset.Time
		sess.CostResetAt = &t
	}
	return sess, nil
}

func (s *Store) GetSessionByExternalID(ctx context.Context, externalID string) (Session, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, kind, COALESCE(bot_id,''), COALESCE(team_id,''), COALESCE(user_id,''), COALESCE(external_id,''),
		       COALESCE(title,''), COALESCE(workspace_dir,''), COALESCE(parent_session_id,''), cost_reset_at, created_at, updated_at
		FROM sessions WHERE external_id = ?
		LIMIT 1
	`, externalID)
	var sess Session
	var costReset sql.NullTime
	if err := row.Scan(&sess.ID, &sess.Kind, &sess.BotID, &sess.TeamID, &sess.UserID, &sess.ExternalID,
		&sess.Title, &sess.WorkspaceDir, &sess.ParentSessionID, &costReset, &sess.CreatedAt, &sess.UpdatedAt); err != nil {
		return Session{}, err
	}
	if costReset.Valid {
		t := costReset.Time
		sess.CostResetAt = &t
	}
	return sess, nil
}

func (s *Store) ListSessions(ctx context.Context, botID, kind string) ([]Session, error) {
	query := `
		SELECT id, kind, COALESCE(bot_id,''), COALESCE(team_id,''), COALESCE(user_id,''), COALESCE(external_id,''),
		       COALESCE(title,''), COALESCE(workspace_dir,''), COALESCE(parent_session_id,''), cost_reset_at, created_at, updated_at
		FROM sessions WHERE 1=1
	`
	var args []any
	if botID != "" {
		query += " AND bot_id = ?"
		args = append(args, botID)
	}
	if kind != "" {
		query += " AND kind = ?"
		args = append(args, kind)
	}
	query += " ORDER BY updated_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	var out []Session
	for rows.Next() {
		var sess Session
		var costReset sql.NullTime
		if err := rows.Scan(&sess.ID, &sess.Kind, &sess.BotID, &sess.TeamID, &sess.UserID, &sess.ExternalID,
			&sess.Title, &sess.WorkspaceDir, &sess.ParentSessionID, &costReset, &sess.CreatedAt, &sess.UpdatedAt); err != nil {
			return nil, err
		}
		if costReset.Valid {
			t := costReset.Time
			sess.CostResetAt = &t
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) ResetSessionCost(ctx context.Context, id string) (time.Time, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE sessions SET cost_reset_at = ? WHERE id = ?
	`, now, id)
	if err != nil {
		return time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return time.Time{}, sql.ErrNoRows
	}
	return now, nil
}

func (s *Store) UpdateSessionTitle(ctx context.Context, id, title string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?
	`, title, time.Now().UTC(), id)
	return err
}

func (s *Store) UpdateSessionWorkspace(ctx context.Context, id, workspaceDir string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE sessions SET workspace_dir = ?, updated_at = ? WHERE id = ?
	`, nullStr(workspaceDir), time.Now().UTC(), id)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteMessagesAfter deletes all messages in sessionID inserted after afterMessageID.
func (s *Store) DeleteMessagesAfter(ctx context.Context, sessionID, afterMessageID string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM messages
		WHERE session_id = ?
		  AND rowid > (SELECT rowid FROM messages WHERE id = ? AND session_id = ?)
	`, sessionID, afterMessageID, sessionID)
	if err != nil {
		return 0, fmt.Errorf("delete messages after %s: %w", afterMessageID, err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ReplaceMessagesAfter atomically deletes all messages inserted after afterMessageID in sessionID
// and inserts newMsg within a single transaction, preserving prior messages if regeneration fails earlier.
func (s *Store) ReplaceMessagesAfter(ctx context.Context, sessionID, afterMessageID string, newMsg Message) (Message, error) {
	if newMsg.ID == "" {
		newMsg.ID = uuid.NewString()
	}
	if newMsg.CreatedAt.IsZero() {
		newMsg.CreatedAt = time.Now().UTC()
	}
	newMsg.SessionID = sessionID

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, fmt.Errorf("begin replace messages tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var pivotRowID int64
	if err := tx.QueryRowContext(ctx, `SELECT rowid FROM messages WHERE id = ? AND session_id = ?`, afterMessageID, sessionID).Scan(&pivotRowID); err != nil {
		return Message{}, fmt.Errorf("pivot message %s not found: %w", afterMessageID, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ? AND rowid > ?`, sessionID, pivotRowID); err != nil {
		return Message{}, fmt.Errorf("delete messages after %s: %w", afterMessageID, err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO messages (id, session_id, role, author_name, content, reasoning, tool_calls_json, tool_call_id, attachments_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, newMsg.ID, newMsg.SessionID, newMsg.Role, nullStr(newMsg.AuthorName), newMsg.Content,
		nullStr(newMsg.Reasoning), nullStr(newMsg.ToolCallsJSON), nullStr(newMsg.ToolCallID), nullStr(newMsg.AttachmentsJSON), newMsg.CreatedAt); err != nil {
		return Message{}, fmt.Errorf("insert replacement message: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE id = ?`, newMsg.CreatedAt, sessionID); err != nil {
		return Message{}, fmt.Errorf("update session timestamp: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Message{}, fmt.Errorf("commit replace messages tx: %w", err)
	}
	return newMsg, nil
}

// DeleteMessagesByIDs deletes a specific set of message IDs belonging to sessionID.
func (s *Store) DeleteMessagesByIDs(ctx context.Context, sessionID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ? AND id = ?`, sessionID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) AppendMessage(ctx context.Context, msg Message) (Message, error) {
	if msg.ID == "" {
		msg.ID = uuid.NewString()
	}
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO messages (id, session_id, role, author_name, content, reasoning, tool_calls_json, tool_call_id, attachments_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, msg.ID, msg.SessionID, msg.Role, nullStr(msg.AuthorName), msg.Content,
		nullStr(msg.Reasoning), nullStr(msg.ToolCallsJSON), nullStr(msg.ToolCallID), nullStr(msg.AttachmentsJSON), msg.CreatedAt)
	if err != nil {
		return Message{}, fmt.Errorf("insert message: %w", err)
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE id = ?`, msg.CreatedAt, msg.SessionID)
	return msg, nil
}

func (s *Store) ListMessages(ctx context.Context, sessionID string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, role, COALESCE(author_name,''), COALESCE(content,''),
		       COALESCE(reasoning,''), COALESCE(tool_calls_json,''), COALESCE(tool_call_id,''),
		       COALESCE(attachments_json,''), created_at
		FROM messages
		WHERE session_id = ?
		ORDER BY created_at ASC, rowid ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer rows.Close()

	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.AuthorName, &m.Content,
			&m.Reasoning, &m.ToolCallsJSON, &m.ToolCallID, &m.AttachmentsJSON, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) InsertTrace(ctx context.Context, t Trace) (Trace, error) {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO traces (id, session_id, parent_trace_id, kind, bot_id, model,
		                    prompt_tokens, completion_tokens, cached_tokens, cost_usd,
		                    latency_ms, status, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, t.ID, t.SessionID, nullStr(t.ParentTraceID), t.Kind, nullStr(t.BotID), nullStr(t.Model),
		t.PromptTokens, t.CompletionTokens, t.CachedTokens, t.CostUSD,
		t.LatencyMs, t.Status, nullStr(t.PayloadJSON), t.CreatedAt)
	if err != nil {
		return Trace{}, fmt.Errorf("insert trace: %w", err)
	}
	return t, nil
}

func (s *Store) ListTraces(ctx context.Context, sessionID string) ([]Trace, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, COALESCE(parent_trace_id,''), kind, COALESCE(bot_id,''), COALESCE(model,''),
		       prompt_tokens, completion_tokens, cached_tokens, cost_usd,
		       latency_ms, COALESCE(status,''), COALESCE(payload_json,''), created_at
		FROM traces
		WHERE session_id = ?
		ORDER BY created_at ASC, rowid ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list traces: %w", err)
	}
	defer rows.Close()

	var out []Trace
	for rows.Next() {
		var t Trace
		if err := rows.Scan(&t.ID, &t.SessionID, &t.ParentTraceID, &t.Kind, &t.BotID, &t.Model,
			&t.PromptTokens, &t.CompletionTokens, &t.CachedTokens, &t.CostUSD,
			&t.LatencyMs, &t.Status, &t.PayloadJSON, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpsertScratchpad(ctx context.Context, entry ScratchpadEntry) error {
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO team_scratchpad (team_session_id, key, value, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(team_session_id, key) DO UPDATE SET
			value = excluded.value,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`, entry.TeamSessionID, entry.Key, entry.Value, nullStr(entry.UpdatedBy), entry.UpdatedAt)
	return err
}

func (s *Store) ListScratchpad(ctx context.Context, teamSessionID string) ([]ScratchpadEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT team_session_id, key, value, COALESCE(updated_by,''), updated_at
		FROM team_scratchpad
		WHERE team_session_id = ?
		ORDER BY key ASC
	`, teamSessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ScratchpadEntry
	for rows.Next() {
		var e ScratchpadEntry
		if err := rows.Scan(&e.TeamSessionID, &e.Key, &e.Value, &e.UpdatedBy, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ArchiveMemoryFact(ctx context.Context, botID, fact string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memory_archive (bot_id, fact, archived_at)
		VALUES (?, ?, ?)
	`, botID, fact, time.Now().UTC().Format(time.RFC3339))
	return err
}

func (s *Store) SearchMemoryArchive(ctx context.Context, botID, query string, limit int) ([]ArchivedFact, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT bot_id, fact, archived_at
		FROM memory_archive
		WHERE bot_id = ? AND memory_archive MATCH ?
		ORDER BY rank
		LIMIT ?
	`, botID, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ArchivedFact
	for rows.Next() {
		var f ArchivedFact
		if err := rows.Scan(&f.BotID, &f.Fact, &f.ArchivedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.Role == "" {
		u.Role = "user"
	}
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, password_hash, role, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, u.ID, u.Username, u.PasswordHash, u.Role, u.CreatedAt)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, password_hash, role, created_at FROM users WHERE LOWER(username) = LOWER(?)
	`, username)
	var u User
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, password_hash, role, created_at FROM users WHERE id = ?
	`, id)
	var u User
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, password_hash, role, created_at FROM users ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id = ?`, id)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM user_preferences WHERE user_id = ?`, id)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM user_mcp_permissions WHERE user_id = ?`, id)
	res, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetUserFavorites returns the per-user favorite model keys (stored as JSON array).
// Returns (nil, false, nil) if the user has never saved preferences yet.
func (s *Store) GetUserFavorites(ctx context.Context, userID string) ([]string, bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT favorite_models_json FROM user_preferences WHERE user_id = ?`, userID).Scan(&raw)
	if err == sql.ErrNoRows {
		return []string{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}, true, nil
	}
	if out == nil {
		out = []string{}
	}
	return out, true, nil
}

// SetUserFavorites persists the per-user favorite model keys.
func (s *Store) SetUserFavorites(ctx context.Context, userID string, favorites []string) error {
	if favorites == nil {
		favorites = []string{}
	}
	raw, err := json.Marshal(favorites)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO user_preferences (user_id, favorite_models_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			favorite_models_json = excluded.favorite_models_json,
			updated_at = excluded.updated_at
	`, userID, string(raw), time.Now().UTC())
	return err
}

// ListUserMCPPermissions returns explicit per-MCP-server allow/deny decisions for userID.
func (s *Store) ListUserMCPPermissions(ctx context.Context, userID string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT server_name, allowed FROM user_mcp_permissions WHERE user_id = ?
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var name string
		var allowed int
		if err := rows.Scan(&name, &allowed); err != nil {
			return nil, err
		}
		out[name] = allowed != 0
	}
	return out, rows.Err()
}

// SetUserMCPPermissions upserts explicit allow/deny permissions per MCP server for userID.
func (s *Store) SetUserMCPPermissions(ctx context.Context, userID string, perms map[string]bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	for serverName, allowed := range perms {
		name := strings.TrimSpace(serverName)
		if name == "" {
			continue
		}
		val := 0
		if allowed {
			val = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_mcp_permissions (user_id, server_name, allowed, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(user_id, server_name) DO UPDATE SET
				allowed = excluded.allowed,
				updated_at = excluded.updated_at
		`, userID, name, val, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// IsUserMCPAllowed checks if an explicit per-user permission exists for (userID, serverName).
func (s *Store) IsUserMCPAllowed(ctx context.Context, userID, serverName string) (allowed bool, configured bool, err error) {
	var val int
	err = s.db.QueryRowContext(ctx, `
		SELECT allowed FROM user_mcp_permissions WHERE user_id = ? AND server_name = ?
	`, userID, serverName).Scan(&val)
	if err == sql.ErrNoRows {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return val != 0, true, nil
}

func hashSessionToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateAuthSession(ctx context.Context, token, userID string, ttl time.Duration) error {
	exp := time.Now().UTC().Add(ttl)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO auth_sessions (token, user_id, expires_at) VALUES (?, ?, ?)
	`, hashSessionToken(token), userID, exp)
	return err
}

func (s *Store) GetAuthSession(ctx context.Context, token string) (AuthSession, error) {
	hashed := hashSessionToken(token)
	row := s.db.QueryRowContext(ctx, `
		SELECT token, user_id, expires_at FROM auth_sessions WHERE token = ?
	`, hashed)
	var a AuthSession
	if err := row.Scan(&a.Token, &a.UserID, &a.ExpiresAt); err != nil {
		return AuthSession{}, err
	}
	if time.Now().UTC().After(a.ExpiresAt) {
		_ = s.DeleteAuthSession(ctx, token)
		return AuthSession{}, sql.ErrNoRows
	}
	return a, nil
}

func (s *Store) DeleteAuthSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE token = ?`, hashSessionToken(token))
	return err
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}
