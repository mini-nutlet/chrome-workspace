package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"workspace-service/internal/models"
	"workspace-service/internal/service/urlutil"
)

// TabService persists tab events pushed by the extension (SPEC F002/F003/F004).
// Uses a junction table (tab_workspace) so a tab can belong to multiple workspaces.
// Each workspace has its own group_id and active status for the tab.
type TabService struct {
	db *sql.DB
}

func NewTabService(db *sql.DB) *TabService { return &TabService{db: db} }

// tabCols selects columns from the tab row (shared across all workspaces).
const tabCols = `t.id, t.window_id, t.chrome_tab_id, t.workspace_id, t.group_id,
			 t.title, t.url, t.url_hash, t.active, t.created_at, t.updated_at`

// tabColsWS selects per-workspace columns: group_id and active come from the junction table.
const tabColsWS = `t.id, t.window_id, t.chrome_tab_id, t.workspace_id, tw.group_id,
			    t.title, t.url, t.url_hash, tw.active, t.created_at, t.updated_at`

func scanTabs(rows *sql.Rows) ([]models.Tab, error) {
	out := make([]models.Tab, 0)
	for rows.Next() {
		var t models.Tab
		var active int
		if err := rows.Scan(
			&t.ID, &t.WindowID, &t.ChromeTabID, &t.WorkspaceID, &t.GroupID,
			&t.Title, &t.URL, &t.URLHash, &active, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		t.Active = active != 0
		out = append(out, t)
	}
	return out, rows.Err()
}

// Upsert records a tab and links it to the given workspace via the junction table.
// A tab can belong to multiple workspaces simultaneously.
// NOTE: syncActiveToAllWorkspaces is NOT called here — it's only called via
// the dedicated /tab/sync-active endpoint from the background worker.
// This prevents the TabPicker (which may send stale active=false) from
// overwriting the real active status in other workspaces.
func (s *TabService) Upsert(ctx context.Context, t models.Tab) (models.Tab, error) {
	if t.URLHash == "" {
		t.URLHash = urlutil.Hash(t.URL)
	}
	// Auto-assign to the workspace's "Ungrouped" group if no group specified.
	if t.GroupID == 0 && t.WorkspaceID > 0 {
		t.GroupID = s.ungroupedGroupID(ctx, t.WorkspaceID)
	}

	// Snapshot: create an independent tab row that won't be affected by
	// future live-tab syncs. Used when pinning a tab to a workspace via
	// TabPicker (not live tracking in the Current workspace).
	if t.Snapshot {
		return s.upsertSnapshot(ctx, t)
	}

	var existing int64
	switch err := s.db.QueryRowContext(ctx,
		`SELECT id FROM tab WHERE window_id = ? AND chrome_tab_id = ?`, t.WindowID, t.ChromeTabID).Scan(&existing); err {
	case nil:
		// Update the tab row (NOT group_id — that's per-workspace now).
		_, err := s.db.ExecContext(ctx,
			`UPDATE tab SET title = ?, url = ?, url_hash = ?,
					 active = ?, updated_at = datetime('now') WHERE id = ?`,
			t.Title, t.URL, t.URLHash, boolToInt(t.Active), existing)
		if err != nil {
			return models.Tab{}, err
		}
		// Link to workspace via junction table (DO NOTHING on conflict —
		// preserves existing active and group_id).
		s.linkWorkspace(ctx, existing, t.WorkspaceID, t.Active, t.GroupID)
		return s.Get(ctx, existing)
	case sql.ErrNoRows:
		// Auto-dedup by URL within the workspace's junction entries.
		var dupID int64
		dupErr := s.db.QueryRowContext(ctx,
			`SELECT tw.tab_id FROM tab_workspace tw
			 JOIN tab t ON t.id = tw.tab_id
			 WHERE t.url_hash = ? AND tw.workspace_id = ? LIMIT 1`,
			t.URLHash, t.WorkspaceID,
		).Scan(&dupID)
		if dupErr == nil && dupID > 0 {
			_, err := s.db.ExecContext(ctx,
				`UPDATE tab SET window_id = ?, chrome_tab_id = ?,
						 title = ?, active = ?, updated_at = datetime('now') WHERE id = ?`,
				t.WindowID, t.ChromeTabID, t.Title, boolToInt(t.Active), dupID)
			if err != nil {
				return models.Tab{}, err
			}
			s.linkWorkspace(ctx, dupID, t.WorkspaceID, t.Active, t.GroupID)
			return s.Get(ctx, dupID)
		}

		res, err := s.db.ExecContext(ctx,
			`INSERT INTO tab(window_id, chrome_tab_id, workspace_id, group_id, title, url, url_hash, active)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			t.WindowID, t.ChromeTabID, t.WorkspaceID, t.GroupID, t.Title, t.URL, t.URLHash, boolToInt(t.Active))
		if err != nil {
			return models.Tab{}, err
		}
		id, _ := res.LastInsertId()
		s.linkWorkspace(ctx, id, t.WorkspaceID, t.Active, t.GroupID)
		return s.Get(ctx, id)
	default:
		return models.Tab{}, err
	}
}

// linkWorkspace ensures a tab↔workspace junction row exists.
// On conflict (row already exists), does nothing — DO NOT OVERWRITE
// active or group_id. The active status is authoritative from
// /tab/sync-active and /tab/sync-active-by-url; group_id is set via
// SetGroup. This prevents racing syncTab calls from clobbering state.
func (s *TabService) linkWorkspace(ctx context.Context, tabID, workspaceID int64, active bool, groupID int64) {
	if workspaceID <= 0 {
		return
	}
	act := 0
	if active {
		act = 1
	}
	_, _ = s.db.ExecContext(ctx,
		`INSERT INTO tab_workspace(tab_id, workspace_id, active, group_id, added_at)
		 VALUES (?, ?, ?, ?, datetime('now'))
		 ON CONFLICT(tab_id, workspace_id) DO NOTHING`,
		tabID, workspaceID, act, groupID)
}

// upsertSnapshot creates an independent tab row for a pinned tab.
// It does NOT match by (window_id, chrome_tab_id) — instead it always
// inserts a new row with window_id=0 and a unique negative chrome_tab_id
// so the background worker's syncTab (which queries by real chrome IDs)
// never finds and overwrites it. The pinned tab keeps its original URL/title
// as a static snapshot, unaffected by the live tab's navigation.
func (s *TabService) upsertSnapshot(ctx context.Context, t models.Tab) (models.Tab, error) {
	// Use a temporary unique negative chrome_tab_id to satisfy the
	// UNIQUE(window_id, chrome_tab_id) constraint. After insert we
	// update to -id for permanent, predictable uniqueness.
	tempCID := -(time.Now().UnixNano())

	res, err := s.db.ExecContext(ctx,
		`INSERT INTO tab(window_id, chrome_tab_id, workspace_id, group_id, title, url, url_hash, active)
		 VALUES (0, ?, ?, ?, ?, ?, ?, ?)`,
		tempCID, t.WorkspaceID, t.GroupID, t.Title, t.URL, t.URLHash, boolToInt(t.Active))
	if err != nil {
		return models.Tab{}, err
	}
	id, _ := res.LastInsertId()

	// Set chrome_tab_id = -id so each snapshot has a permanent unique value
	// and won't collide with future snapshots (each has a different id).
	s.db.ExecContext(ctx, `UPDATE tab SET chrome_tab_id = ? WHERE id = ?`, -id, id)

	// Link to the workspace via junction table.
	s.linkWorkspace(ctx, id, t.WorkspaceID, t.Active, t.GroupID)

	return s.Get(ctx, id)
}

// SyncActiveToAllWorkspaces updates the active field in every tab_workspace
// entry for the given tab. Called ONLY from the /tab/sync-active endpoint,
// which is invoked by the background worker on tab activation changes.
func (s *TabService) SyncActiveToAllWorkspaces(ctx context.Context, tabID int64, active bool) {
	act := 0
	if active {
		act = 1
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE tab_workspace SET active = ? WHERE tab_id = ?`,
		act, tabID,
	)
}

// SyncActiveByURL deactivates ALL tabs across all workspaces, then activates
// any tab whose URL hash matches the given URL. This ensures the active status
// follows the page URL (not chrome_tab_id), so tabs in non-Current workspaces
// that point to the same page also get updated.
// Wrapped in a transaction so concurrent linkWorkspace calls can't interleave.
func (s *TabService) SyncActiveByURL(ctx context.Context, url string) error {
	urlHash := urlutil.Hash(url)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Deactivate all tabs first.
	if _, err := tx.ExecContext(ctx, `UPDATE tab_workspace SET active = 0`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tab SET active = 0`); err != nil {
		return err
	}
	// Activate tabs with matching URL hash.
	if _, err := tx.ExecContext(ctx,
		`UPDATE tab_workspace SET active = 1 WHERE tab_id IN (SELECT id FROM tab WHERE url_hash = ?)`,
		urlHash,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tab SET active = 1 WHERE url_hash = ?`, urlHash,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// FindByChromeTab returns the tab ID for a given window_id + chrome_tab_id pair.
// Returns (0, nil) if not found.
func (s *TabService) FindByChromeTab(ctx context.Context, windowID, chromeTabID int64) (int64, error) {
	var id int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM tab WHERE window_id = ? AND chrome_tab_id = ?`,
		windowID, chromeTabID,
	).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return id, nil
}

// Get returns a single tab row.
func (s *TabService) Get(ctx context.Context, id int64) (models.Tab, error) {
	var t models.Tab
	var active int
	if err := s.db.QueryRowContext(ctx,
		`SELECT `+tabCols+` FROM tab t WHERE t.id = ?`, id).Scan(
		&t.ID, &t.WindowID, &t.ChromeTabID, &t.WorkspaceID, &t.GroupID,
		&t.Title, &t.URL, &t.URLHash, &active, &t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Tab{}, ErrNotFound
		}
		return models.Tab{}, err
	}
	t.Active = active != 0
	return t, nil
}

// FindDuplicate returns the first tab whose url_hash matches (via any workspace).
func (s *TabService) FindDuplicate(ctx context.Context, urlHash string) (models.Tab, bool, error) {
	var t models.Tab
	var active int
	err := s.db.QueryRowContext(ctx,
		`SELECT `+tabCols+` FROM tab t WHERE t.url_hash = ?
				 ORDER BY t.active DESC, t.updated_at DESC LIMIT 1`, urlHash).Scan(
		&t.ID, &t.WindowID, &t.ChromeTabID, &t.WorkspaceID, &t.GroupID,
		&t.Title, &t.URL, &t.URLHash, &active, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Tab{}, false, nil
	}
	if err != nil {
		return models.Tab{}, false, err
	}
	t.Active = active != 0
	return t, true, nil
}

// ListByWindow returns all tabs known for a window.
func (s *TabService) ListByWindow(ctx context.Context, windowID int64) ([]models.Tab, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+tabCols+` FROM tab t WHERE t.window_id = ? ORDER BY t.id`, windowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTabs(rows)
}

// ListByWorkspace returns all tabs linked to a workspace via the junction table.
// Uses tw.group_id and tw.active so each workspace sees its own grouping.
func (s *TabService) ListByWorkspace(ctx context.Context, workspaceID int64) ([]models.Tab, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+tabColsWS+` FROM tab t
		 INNER JOIN tab_workspace tw ON t.id = tw.tab_id
		 WHERE tw.workspace_id = ?
		 ORDER BY t.id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTabs(rows)
}

// ListByGroup returns all tabs in a specific group within a workspace.
func (s *TabService) ListByGroup(ctx context.Context, groupID int64, workspaceID int64) ([]models.Tab, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+tabColsWS+` FROM tab t
		 INNER JOIN tab_workspace tw ON t.id = tw.tab_id
		 WHERE tw.group_id = ? AND tw.workspace_id = ?
		 ORDER BY t.id`, groupID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTabs(rows)
}

// ListUngrouped returns all tabs with group_id = 0 within a workspace.
func (s *TabService) ListUngrouped(ctx context.Context, workspaceID int64) ([]models.Tab, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+tabColsWS+` FROM tab t
		 INNER JOIN tab_workspace tw ON t.id = tw.tab_id
		 WHERE tw.group_id = 0 AND tw.workspace_id = ?
		 ORDER BY t.id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTabs(rows)
}

// Remove handles a browser tab close event. For the Current workspace it
// deletes the junction entry (closed tabs don't belong in Current). For all
// other workspaces the tab is kept but marked inactive — the user may want
// to re-open it later. The tab row is preserved as long as any workspace
// still references it; Chrome IDs are invalidated so new tabs won't collide.
func (s *TabService) Remove(ctx context.Context, windowID, chromeTabID, currentWorkspaceID int64) error {
	// Find the tab id first.
	var tabID int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM tab WHERE window_id = ? AND chrome_tab_id = ?`,
		windowID, chromeTabID,
	).Scan(&tabID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil // already gone
		}
		return err
	}

	// 1. Remove the junction entry for the Current workspace.
	if currentWorkspaceID > 0 {
		s.db.ExecContext(ctx,
			`DELETE FROM tab_workspace WHERE tab_id = ? AND workspace_id = ?`,
			tabID, currentWorkspaceID)
	}

	// 2. Mark inactive in all other workspaces (keep the tab there).
	s.db.ExecContext(ctx,
		`UPDATE tab_workspace SET active = 0 WHERE tab_id = ?`,
		tabID)

	// 3. Check if any workspace still references this tab.
	var remaining int64
	s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tab_workspace WHERE tab_id = ?`, tabID,
	).Scan(&remaining)

	if remaining == 0 {
		// No workspace references this tab anymore — safe to delete.
		s.db.ExecContext(ctx, `DELETE FROM tab WHERE id = ?`, tabID)
	} else {
		// Tab still referenced by other workspaces — keep the row but
		// invalidate Chrome IDs so a new tab won't match by accident.
		s.db.ExecContext(ctx,
			`UPDATE tab SET window_id = 0, chrome_tab_id = ?, active = 0,
				 updated_at = datetime('now') WHERE id = ?`,
			-tabID, tabID) // negative ID = sentinel, unique per tab
	}
	return nil
}

// SetGroup assigns a tab to a group within a specific workspace.
// groupID = 0 means ungrouped. Updates both the junction table and the tab row.
func (s *TabService) SetGroup(ctx context.Context, tabID, workspaceID, groupID int64) error {
	// Update the junction table (authoritative per-workspace group_id).
	if _, err := s.db.ExecContext(ctx,
		`UPDATE tab_workspace SET group_id = ? WHERE tab_id = ? AND workspace_id = ?`,
		groupID, tabID, workspaceID); err != nil {
		return err
	}
	// Also update the tab row for backward compat / Get() queries.
	_, err := s.db.ExecContext(ctx,
		`UPDATE tab SET group_id = ?, updated_at = datetime('now') WHERE id = ?`,
		groupID, tabID)
	return err
}

// AttachWorkspace links a tab to a workspace.
func (s *TabService) AttachWorkspace(ctx context.Context, tabID, workspaceID int64) error {
	s.linkWorkspace(ctx, tabID, workspaceID, true, 0)
	_, err := s.db.ExecContext(ctx,
		`UPDATE tab SET workspace_id = ?, updated_at = datetime('now') WHERE id = ?`,
		workspaceID, tabID)
	return err
}

// ungroupedGroupID returns the "Ungrouped" group ID for a workspace.
// If the group doesn't exist (e.g. it was accidentally deleted), it is
// recreated automatically so new tabs always have a default bucket.
func (s *TabService) ungroupedGroupID(ctx context.Context, workspaceID int64) int64 {
	var id int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM tab_group WHERE workspace_id = ? AND name = 'Ungrouped' LIMIT 1`,
		workspaceID,
	).Scan(&id); err == nil {
		return id
	}
	// Group doesn't exist — recreate it.
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO tab_group(workspace_id, name, color, collapsed, sort_order)
		 VALUES (?, 'Ungrouped', 'gray', 0, 9999)`,
		workspaceID)
	if err != nil {
		return 0
	}
	newID, _ := res.LastInsertId()
	return newID
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
