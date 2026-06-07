package service

import (
	"context"
	"database/sql"
	"errors"

	"workspace-service/internal/models"
)

// TabGroupService manages tab groups within workspaces.
type TabGroupService struct {
	db *sql.DB
}

func NewTabGroupService(db *sql.DB) *TabGroupService { return &TabGroupService{db: db} }

const tabGroupCols = `id, workspace_id, name, color, collapsed, sort_order, created_at, updated_at`

func scanTabGroup(scanner interface{ Scan(...any) error }) (models.TabGroup, error) {
	var g models.TabGroup
	var collapsed int
	if err := scanner.Scan(&g.ID, &g.WorkspaceID, &g.Name, &g.Color, &collapsed, &g.SortOrder, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return models.TabGroup{}, err
	}
	g.Collapsed = collapsed != 0
	return g, nil
}

// List returns all groups in a workspace ordered by sort_order.
func (s *TabGroupService) List(ctx context.Context, workspaceID int64) ([]models.TabGroup, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+tabGroupCols+` FROM tab_group WHERE workspace_id = ? ORDER BY sort_order, id`,
		workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.TabGroup, 0)
	for rows.Next() {
		g, err := scanTabGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Get returns a single group by id.
func (s *TabGroupService) Get(ctx context.Context, id int64) (models.TabGroup, error) {
	g, err := scanTabGroup(s.db.QueryRowContext(ctx,
		`SELECT `+tabGroupCols+` FROM tab_group WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TabGroup{}, ErrNotFound
		}
		return models.TabGroup{}, err
	}
	return g, nil
}

// Create adds a new tab group.
func (s *TabGroupService) Create(ctx context.Context, workspaceID int64, name, color string) (models.TabGroup, error) {
	name = trim(name)
	if name == "" {
		return models.TabGroup{}, errors.New("name is required")
	}
	// Auto-assign sort_order = MAX+1
	var maxOrder sql.NullInt64
	_ = s.db.QueryRowContext(ctx,
		`SELECT MAX(sort_order) FROM tab_group WHERE workspace_id = ?`, workspaceID).Scan(&maxOrder)
	sortOrder := 0
	if maxOrder.Valid {
		sortOrder = int(maxOrder.Int64) + 1
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO tab_group(workspace_id, name, color, sort_order) VALUES (?, ?, ?, ?)`,
		workspaceID, name, color, sortOrder)
	if err != nil {
		return models.TabGroup{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(ctx, id)
}

// Update modifies a group's name, color, and collapsed state.
func (s *TabGroupService) Update(ctx context.Context, id int64, name, color string, collapsed *bool, sortOrder *int) (models.TabGroup, error) {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return models.TabGroup{}, err
	}
	if name != "" {
		cur.Name = name
	}
	if color != "" {
		cur.Color = color
	}
	if collapsed != nil {
		cur.Collapsed = *collapsed
	}
	if sortOrder != nil {
		cur.SortOrder = *sortOrder
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE tab_group SET name = ?, color = ?, collapsed = ?, sort_order = ?, updated_at = datetime('now') WHERE id = ?`,
		cur.Name, cur.Color, boolToInt(cur.Collapsed), cur.SortOrder, id)
	if err != nil {
		return models.TabGroup{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes a group and ungroups its tabs in both junction table and tab row.
// The built-in "Ungrouped" group cannot be deleted — it is the default bucket for
// new tabs and must always exist for each workspace.
func (s *TabGroupService) Delete(ctx context.Context, id int64) error {
	g, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if g.Name == "Ungrouped" {
		return errors.New("cannot delete the built-in Ungrouped group")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Ungroup tabs in the junction table (authoritative per-workspace).
	if _, err := tx.ExecContext(ctx, `UPDATE tab_workspace SET group_id = 0 WHERE group_id = ?`, id); err != nil {
		return err
	}
	// Also ungroup on tab row for backward compat.
	if _, err := tx.ExecContext(ctx, `UPDATE tab SET group_id = 0 WHERE group_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM tab_group WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// Reorder batch-updates sort_order for a list of group IDs.
func (s *TabGroupService) Reorder(ctx context.Context, workspaceID int64, orderedIDs []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range orderedIDs {
		if _, err := tx.ExecContext(ctx,
			`UPDATE tab_group SET sort_order = ? WHERE id = ? AND workspace_id = ?`,
			i, id, workspaceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListWithTabs returns groups with their member tabs, for the sidebar tree.
// Uses per-workspace grouping from the junction table.
func (s *TabGroupService) ListWithTabs(ctx context.Context, workspaceID int64) ([]models.TabGroupWithTabs, error) {
	groups, err := s.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]models.TabGroupWithTabs, 0, len(groups))
	for _, g := range groups {
		tabs, err := s.tabsByGroup(ctx, g.ID, workspaceID)
		if err != nil {
			return nil, err
		}
		out = append(out, models.TabGroupWithTabs{TabGroup: g, Tabs: tabs})
	}
	return out, nil
}

// tabsByGroup returns all tabs assigned to a group within a specific workspace.
// Joins on tab_workspace so each workspace sees its own group assignments.
func (s *TabGroupService) tabsByGroup(ctx context.Context, groupID int64, workspaceID int64) ([]models.Tab, error) {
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
