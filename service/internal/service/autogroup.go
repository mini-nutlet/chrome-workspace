package service

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"

	"workspace-service/internal/models"
	"workspace-service/internal/service/urlutil"
)

// AutoGroupRuleService manages domain-based auto-grouping rules.
type AutoGroupRuleService struct {
	db   *sql.DB
	tgs  *TabGroupService
	tabs *TabService
}

func NewAutoGroupRuleService(db *sql.DB, tgs *TabGroupService, tabs *TabService) *AutoGroupRuleService {
	return &AutoGroupRuleService{db: db, tgs: tgs, tabs: tabs}
}

const ruleCols = `id, domain_pattern, group_name, enabled, sort_order, created_at, updated_at`

func scanRule(scanner interface{ Scan(...any) error }) (models.AutoGroupRule, error) {
	var r models.AutoGroupRule
	var enabled int
	if err := scanner.Scan(&r.ID, &r.DomainPattern, &r.GroupName, &enabled, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return models.AutoGroupRule{}, err
	}
	r.Enabled = enabled != 0
	return r, nil
}

// List returns all rules ordered by sort_order.
func (s *AutoGroupRuleService) List(ctx context.Context) ([]models.AutoGroupRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+ruleCols+` FROM auto_group_rule ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.AutoGroupRule, 0)
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get returns a single rule by id.
func (s *AutoGroupRuleService) Get(ctx context.Context, id int64) (models.AutoGroupRule, error) {
	r, err := scanRule(s.db.QueryRowContext(ctx,
		`SELECT `+ruleCols+` FROM auto_group_rule WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.AutoGroupRule{}, ErrNotFound
		}
		return models.AutoGroupRule{}, err
	}
	return r, nil
}

// Create adds a new auto-group rule.
func (s *AutoGroupRuleService) Create(ctx context.Context, domainPattern, groupName string, enabled bool) (models.AutoGroupRule, error) {
	domainPattern = trim(domainPattern)
	groupName = trim(groupName)
	if domainPattern == "" || groupName == "" {
		return models.AutoGroupRule{}, errors.New("domain_pattern and group_name are required")
	}
	var maxOrder sql.NullInt64
	_ = s.db.QueryRowContext(ctx, `SELECT MAX(sort_order) FROM auto_group_rule`).Scan(&maxOrder)
	sortOrder := 0
	if maxOrder.Valid {
		sortOrder = int(maxOrder.Int64) + 1
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO auto_group_rule(domain_pattern, group_name, enabled, sort_order) VALUES (?, ?, ?, ?)`,
		domainPattern, groupName, boolToInt(enabled), sortOrder)
	if err != nil {
		return models.AutoGroupRule{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(ctx, id)
}

// Update modifies a rule.
func (s *AutoGroupRuleService) Update(ctx context.Context, id int64, domainPattern, groupName string, enabled *bool) (models.AutoGroupRule, error) {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return models.AutoGroupRule{}, err
	}
	if domainPattern != "" {
		cur.DomainPattern = domainPattern
	}
	if groupName != "" {
		cur.GroupName = groupName
	}
	if enabled != nil {
		cur.Enabled = *enabled
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE auto_group_rule SET domain_pattern = ?, group_name = ?, enabled = ?, updated_at = datetime('now') WHERE id = ?`,
		cur.DomainPattern, cur.GroupName, boolToInt(cur.Enabled), id)
	if err != nil {
		return models.AutoGroupRule{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes a rule.
func (s *AutoGroupRuleService) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM auto_group_rule WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MatchDomain finds the first enabled rule whose domain_pattern matches.
// Matching is suffix-based: "github.com" matches "gist.github.com" and
// "github.com"; "*.google.com" only matches subdomains of google.com.
func (s *AutoGroupRuleService) MatchDomain(ctx context.Context, domain string) (*models.AutoGroupRule, bool) {
	rules, err := s.List(ctx)
	if err != nil {
		return nil, false
	}
	domain = strings.ToLower(domain)
	for i := range rules {
		r := &rules[i]
		if !r.Enabled {
			continue
		}
		pat := strings.ToLower(r.DomainPattern)
		if matchDomain(domain, pat) {
			return r, true
		}
	}
	return nil, false
}

func matchDomain(domain, pattern string) bool {
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[2:] // e.g. "google.com"
		return domain == suffix || strings.HasSuffix(domain, "."+suffix)
	}
	return domain == pattern || strings.HasSuffix(domain, "."+pattern)
}

// AutoGroupTab extracts the domain from a tab's URL, finds a matching rule,
// looks up or creates a TabGroup in the tab's workspace, and sets group_id.
// Returns the assigned group_id (0 = no rule matched, left ungrouped).
func (s *AutoGroupRuleService) AutoGroupTab(ctx context.Context, tab models.Tab) int64 {
	if tab.WorkspaceID == 0 || tab.URL == "" {
		return 0
	}
	domain := urlutil.ExtractDomain(tab.URL)
	if domain == "" {
		return 0
	}
	rule, found := s.MatchDomain(ctx, domain)
	if !found {
		return 0
	}
	// Find existing group with this name in the workspace.
	groupID, err := s.findOrCreateGroup(ctx, tab.WorkspaceID, rule.GroupName)
	if err != nil {
		log.Printf("autogroup: find/create group: %v", err)
		return 0
	}
	if err := s.tabs.SetGroup(ctx, tab.ID, tab.WorkspaceID, groupID); err != nil {
		log.Printf("autogroup: set group: %v", err)
		return 0
	}
	return groupID
}

// AutoGroupAllUngrouped runs auto-grouping over all ungrouped tabs across
// all workspaces. Returns the count of tabs that were assigned to a group.
func (s *AutoGroupRuleService) AutoGroupAllUngrouped(ctx context.Context) (int, error) {
	// Get all workspaces and process ungrouped tabs for each.
	wsList, err := s.db.QueryContext(ctx, `SELECT DISTINCT workspace_id FROM tab_workspace`)
	if err != nil {
		return 0, err
	}
	defer wsList.Close()
	count := 0
	for wsList.Next() {
		var wsID int64
		if err := wsList.Scan(&wsID); err != nil {
			continue
		}
		tabs, err := s.tabs.ListUngrouped(ctx, wsID)
		if err != nil {
			continue
		}
		for _, t := range tabs {
			// Set workspaceID for the tab before auto-grouping.
			t.WorkspaceID = wsID
			if s.AutoGroupTab(ctx, t) > 0 {
				count++
			}
		}
	}
	return count, nil
}

func (s *AutoGroupRuleService) findOrCreateGroup(ctx context.Context, workspaceID int64, name string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM tab_group WHERE workspace_id = ? AND name = ? LIMIT 1`,
		workspaceID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	g, err := s.tgs.Create(ctx, workspaceID, name, "")
	if err != nil {
		return 0, err
	}
	return g.ID, nil
}
