package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"workspace-service/internal/models"
)

// SessionService implements F003 from SPEC §5: save/restore a workspace's
// open tabs as a portable JSON blob. The chrome side owns the actual window
// creation; the service just remembers the URLs.
type SessionService struct {
	db *sql.DB
}

func NewSessionService(db *sql.DB) *SessionService { return &SessionService{db: db} }

// Session is the serialized form stored in the DB and returned to the caller.
type Session struct {
	WorkspaceID int64           `json:"workspace_id"`
	Tabs        []models.Tab    `json:"tabs"`
	SavedAt     models.Time     `json:"saved_at"`
	Raw         json.RawMessage `json:"raw,omitempty"`
}

// Save writes (or replaces) the saved tabs for a workspace.
func (s *SessionService) Save(ctx context.Context, workspaceID int64, tabs []models.Tab) (Session, error) {
	if workspaceID <= 0 {
		return Session{}, errors.New("workspace_id is required")
	}
	// Persist a denormalized snapshot; the extension uses this to know which
	// URLs to reopen, while the canonical tab rows continue to evolve as the
	// user keeps browsing.
	tabJSON, err := json.Marshal(tabs)
	if err != nil {
		return Session{}, err
	}
	const q = `INSERT INTO session(workspace_id, tabs_json) VALUES (?, ?)
	           ON CONFLICT(workspace_id) DO UPDATE SET tabs_json = excluded.tabs_json,
	                                                 saved_at = datetime('now')`
	if _, err := s.db.ExecContext(ctx, q, workspaceID, string(tabJSON)); err != nil {
		return Session{}, err
	}
	return Session{WorkspaceID: workspaceID, Tabs: tabs, SavedAt: models.Now()}, nil
}

// Load returns the most recent saved session for a workspace.
func (s *SessionService) Load(ctx context.Context, workspaceID int64) (Session, error) {
	const q = `SELECT workspace_id, tabs_json, saved_at FROM session WHERE workspace_id = ?`
	var (
		wsID    int64
		raw     string
		savedAt models.Time
	)
	if err := s.db.QueryRowContext(ctx, q, workspaceID).Scan(&wsID, &raw, &savedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrNotFound
		}
		return Session{}, err
	}
	var tabs []models.Tab
	if err := json.Unmarshal([]byte(raw), &tabs); err != nil {
		return Session{}, err
	}
	return Session{WorkspaceID: wsID, Tabs: tabs, SavedAt: savedAt}, nil
}

// Delete drops a saved session (used by "Archive Workspace" → reset).
func (s *SessionService) Delete(ctx context.Context, workspaceID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM session WHERE workspace_id = ?`, workspaceID)
	return err
}
