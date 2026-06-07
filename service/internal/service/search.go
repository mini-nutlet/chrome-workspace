package service

import (
	"context"
	"database/sql"
	"strings"

	"workspace-service/internal/models"
)

// SearchService implements SPEC F002: unified search across tabs and bookmarks.
type SearchService struct {
	db *sql.DB
}

func NewSearchService(db *sql.DB) *SearchService { return &SearchService{db: db} }

// Search returns a merged, ranked list.
func (s *SearchService) Search(ctx context.Context, q string, workspaceID int64, limit int) ([]models.SearchResult, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return s.recent(ctx, workspaceID, limit)
	}
	return s.fullText(ctx, q, workspaceID, limit)
}

func (s *SearchService) recent(ctx context.Context, workspaceID int64, limit int) ([]models.SearchResult, error) {
	out := make([]models.SearchResult, 0, limit)
	tabQ := `SELECT id, title, url, workspace_id, group_id, active FROM tab
	         WHERE (? = 0 OR workspace_id = ?)
	         ORDER BY active DESC, updated_at DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, tabQ, workspaceID, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r models.SearchResult
		if err := rows.Scan(&r.ID, &r.Title, &r.URL, &r.WorkspaceID, &r.GroupID, &r.Active); err != nil {
			rows.Close()
			return nil, err
		}
		r.Kind = "tab"
		out = append(out, r)
	}
	rows.Close()
	bkQ := `SELECT id, title, url, workspace_id FROM bookmark
	        WHERE (? = 0 OR workspace_id = ?)
	        ORDER BY updated_at DESC LIMIT ?`
	rows, err = s.db.QueryContext(ctx, bkQ, workspaceID, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r models.SearchResult
		if err := rows.Scan(&r.ID, &r.Title, &r.URL, &r.WorkspaceID); err != nil {
			return nil, err
		}
		r.Kind = "bookmark"
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SearchService) fullText(ctx context.Context, query string, workspaceID int64, limit int) ([]models.SearchResult, error) {
	term := buildFTSQuery(query)
	out := make([]models.SearchResult, 0, limit)
	const tabQ = `SELECT t.id, t.title, t.url, t.workspace_id, t.group_id, t.active
	              FROM tab_fts f
	              JOIN tab t ON t.id = f.rowid
	              WHERE tab_fts MATCH ?
	                AND (? = 0 OR t.workspace_id = ?)
	              ORDER BY t.active DESC, rank LIMIT ?`
	rows, err := s.db.QueryContext(ctx, tabQ, term, workspaceID, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r models.SearchResult
		if err := rows.Scan(&r.ID, &r.Title, &r.URL, &r.WorkspaceID, &r.GroupID, &r.Active); err != nil {
			rows.Close()
			return nil, err
		}
		r.Kind = "tab"
		r.Rank = 1
		out = append(out, r)
	}
	rows.Close()
	const bkQ = `SELECT b.id, b.title, b.url, b.workspace_id
	             FROM bookmark_fts f
	             JOIN bookmark b ON b.id = f.rowid
	             WHERE bookmark_fts MATCH ?
	               AND (? = 0 OR b.workspace_id = ?)
	             ORDER BY rank LIMIT ?`
	rows, err = s.db.QueryContext(ctx, bkQ, term, workspaceID, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r models.SearchResult
		if err := rows.Scan(&r.ID, &r.Title, &r.URL, &r.WorkspaceID); err != nil {
			return nil, err
		}
		r.Kind = "bookmark"
		r.Rank = 2
		out = append(out, r)
	}
	return out, rows.Err()
}

func buildFTSQuery(q string) string {
	parts := strings.Fields(q)
	if len(parts) == 0 {
		return `""`
	}
	var b strings.Builder
	for i, p := range parts {
		clean := strings.Map(func(r rune) rune {
			switch r {
			case '"', '*', '(', ')', ':':
				return -1
			}
			return r
		}, p)
		if clean == "" {
			continue
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('"')
		b.WriteString(clean)
		b.WriteString(`"*`)
	}
	return b.String()
}
