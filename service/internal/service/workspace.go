// Package service contains the business logic that the HTTP handlers wrap.
package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"workspace-service/internal/models"
)

// ErrNotFound is returned when a resource lookup misses.
var ErrNotFound = errors.New("not found")

// WorkspaceService implements F001 from SPEC §5.
type WorkspaceService struct {
	db *sql.DB
}

func NewWorkspaceService(db *sql.DB) *WorkspaceService {
	return &WorkspaceService{db: db}
}

// List returns every workspace ordered by parent_id, sort_order, id.
func (s *WorkspaceService) List(ctx context.Context) ([]models.Workspace, error) {
	const q = `SELECT id, parent_id, sort_order, name, description, icon, created_at, updated_at
	           FROM workspace ORDER BY parent_id, sort_order, id`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.Workspace, 0)
	for rows.Next() {
		var w models.Workspace
		if err := rows.Scan(&w.ID, &w.ParentID, &w.SortOrder, &w.Name, &w.Description, &w.Icon, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Create inserts a new workspace and returns it with the assigned id.
// parentID = 0 creates a root-level workspace.
// If afterID > 0, the new workspace is inserted right after that workspace
// (same parent), shifting later siblings. Otherwise it appends at the end.
func (s *WorkspaceService) Create(ctx context.Context, name, description, icon string, parentID int64, afterID int64) (models.Workspace, error) {
	name = trim(name)
	if name == "" {
		return models.Workspace{}, fmt.Errorf("name is required")
	}
	// Validate parent exists if specified.
	if parentID > 0 {
		if _, err := s.Get(ctx, parentID); err != nil {
			return models.Workspace{}, fmt.Errorf("parent workspace not found")
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Workspace{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Compute sort_order.
	var nextSort int
	if afterID > 0 {
		// Insert after the specified workspace.
		var afterSort int
		if err := tx.QueryRowContext(ctx,
			`SELECT sort_order FROM workspace WHERE id = ?`, afterID,
		).Scan(&afterSort); err != nil {
			return models.Workspace{}, fmt.Errorf("after_id workspace not found")
		}
		nextSort = afterSort + 1
		// Shift later siblings down by 1.
		if _, err := tx.ExecContext(ctx,
			`UPDATE workspace SET sort_order = sort_order + 1 WHERE parent_id = ? AND sort_order > ?`,
			parentID, afterSort,
		); err != nil {
			return models.Workspace{}, err
		}
	} else {
		// Append at end.
		var maxSort sql.NullInt64
		if err := tx.QueryRowContext(ctx,
			`SELECT MAX(sort_order) FROM workspace WHERE parent_id = ?`, parentID,
		).Scan(&maxSort); err != nil {
			maxSort.Int64 = 0
		}
		nextSort = 0
		if maxSort.Valid {
			nextSort = int(maxSort.Int64) + 1
		}
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO workspace(parent_id, sort_order, name, description, icon) VALUES (?, ?, ?, ?, ?)`,
		parentID, nextSort, name, description, icon,
	)
	if err != nil {
		return models.Workspace{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return models.Workspace{}, err
	}
	// Create the default "Ungrouped" group for this workspace.
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tab_group(workspace_id, name, color, collapsed, sort_order)
		 VALUES (?, 'Ungrouped', 'gray', 0, 9999)`, id,
	); err != nil {
		return models.Workspace{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Workspace{}, err
	}
	return s.Get(ctx, id)
}

// Get fetches a single workspace by id.
func (s *WorkspaceService) Get(ctx context.Context, id int64) (models.Workspace, error) {
	const q = `SELECT id, parent_id, sort_order, name, description, icon, created_at, updated_at FROM workspace WHERE id = ?`
	var w models.Workspace
	if err := s.db.QueryRowContext(ctx, q, id).Scan(
		&w.ID, &w.ParentID, &w.SortOrder, &w.Name, &w.Description, &w.Icon, &w.CreatedAt, &w.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Workspace{}, ErrNotFound
		}
		return models.Workspace{}, err
	}
	return w, nil
}

// Rename updates name/description/icon; empty fields keep the old value.
// If parentID >= 0 it also moves the workspace under that parent.
func (s *WorkspaceService) Rename(ctx context.Context, id int64, name, description, icon string, parentID int64) (models.Workspace, error) {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return models.Workspace{}, err
	}
	if name == "" {
		name = cur.Name
	}
	if description == "" {
		description = cur.Description
	}
	if icon == "" {
		icon = cur.Icon
	}
	if parentID < 0 {
		parentID = cur.ParentID
	}
	// Prevent circular reference.
	if parentID == id {
		return models.Workspace{}, fmt.Errorf("a workspace cannot be its own parent")
	}
	// Prevent nesting under a descendant (simple check: parent must not have
	// this workspace as an ancestor).
	if parentID > 0 {
		if err := s.assertNotAncestor(ctx, id, parentID); err != nil {
			return models.Workspace{}, err
		}
	}
	const q = `UPDATE workspace SET name = ?, description = ?, icon = ?, parent_id = ?, updated_at = ?
	           WHERE id = ?`
	if _, err := s.db.ExecContext(ctx, q, name, description, icon, parentID, models.Now(), id); err != nil {
		return models.Workspace{}, err
	}
	return s.Get(ctx, id)
}

// Reorder updates sort_order and optionally parent_id for a list of workspace ids.
// This allows drag-and-drop reordering and moving between levels (Opt 27).
func (s *WorkspaceService) Reorder(ctx context.Context, items []struct {
	ID       int64 `json:"id"`
	ParentID int64 `json:"parent_id"`
	SortOrder int  `json:"sort_order"`
}) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, item := range items {
		// Prevent circular reference when moving.
		if item.ParentID > 0 && item.ParentID == item.ID {
			return fmt.Errorf("workspace cannot be its own parent")
		}
		if item.ParentID > 0 {
			var parentParent int64
			if err := tx.QueryRowContext(ctx,
				`SELECT parent_id FROM workspace WHERE id = ?`, item.ParentID,
			).Scan(&parentParent); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("parent workspace %d not found", item.ParentID)
				}
				return err
			}
			// Simple ancestry check: parent must not be a descendant.
			cur := parentParent
			for cur != 0 {
				if cur == item.ID {
					return fmt.Errorf("circular parent reference")
				}
				if err := tx.QueryRowContext(ctx,
					`SELECT parent_id FROM workspace WHERE id = ?`, cur,
				).Scan(&cur); err != nil {
					break
				}
			}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE workspace SET parent_id = ?, sort_order = ?, updated_at = ? WHERE id = ?`,
			item.ParentID, item.SortOrder, models.Now(), item.ID,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// assertNotAncestor returns an error if ancestorID is an ancestor of childID.
func (s *WorkspaceService) assertNotAncestor(ctx context.Context, childID, ancestorID int64) error {
	for ancestorID != 0 {
		w, err := s.Get(ctx, ancestorID)
		if err != nil {
			return err
		}
		ancestorID = w.ParentID
		if ancestorID == childID {
			return fmt.Errorf("circular parent reference")
		}
	}
	return nil
}

// Delete removes a workspace. Tabs/bookmarks keep their rows but lose the link.
// Child workspaces are re-parented to the deleted workspace's parent.
func (s *WorkspaceService) Delete(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Ungroup tabs that belong to groups in this workspace, then orphan all tabs.
	if _, err := tx.ExecContext(ctx, `UPDATE tab SET group_id = 0 WHERE group_id IN (SELECT id FROM tab_group WHERE workspace_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tab SET workspace_id = 0 WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE bookmark SET workspace_id = 0 WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tab_group WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tab_workspace WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	// Re-parent children to the parent of the deleted workspace.
	if _, err := tx.ExecContext(ctx, `UPDATE workspace SET parent_id = (SELECT parent_id FROM workspace WHERE id = ?) WHERE parent_id = ?`, id, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM workspace WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func trim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}
