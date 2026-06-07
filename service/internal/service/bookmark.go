package service

import (
	"context"
	"database/sql"
	"errors"

	"workspace-service/internal/models"
	"workspace-service/internal/service/urlutil"
)

// BookmarkService implements F005 from SPEC §5.
type BookmarkService struct {
	db *sql.DB
}

func NewBookmarkService(db *sql.DB) *BookmarkService { return &BookmarkService{db: db} }

// Create adds a new bookmark and returns it.
func (s *BookmarkService) Create(ctx context.Context, b models.Bookmark) (models.Bookmark, error) {
	if b.URL == "" {
		return models.Bookmark{}, errors.New("url is required")
	}
	if b.URLHash == "" {
		b.URLHash = urlutil.Hash(b.URL)
	}
	const ins = `INSERT INTO bookmark(workspace_id, title, url, url_hash, tags)
	             VALUES (?, ?, ?, ?, ?)`
	res, err := s.db.ExecContext(ctx, ins, b.WorkspaceID, b.Title, b.URL, b.URLHash, b.Tags)
	if err != nil {
		return models.Bookmark{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return models.Bookmark{}, err
	}
	return s.Get(ctx, id)
}

// Get returns a bookmark by id.
func (s *BookmarkService) Get(ctx context.Context, id int64) (models.Bookmark, error) {
	const q = `SELECT id, workspace_id, title, url, url_hash, tags, created_at, updated_at
	           FROM bookmark WHERE id = ?`
	var b models.Bookmark
	if err := s.db.QueryRowContext(ctx, q, id).Scan(
		&b.ID, &b.WorkspaceID, &b.Title, &b.URL, &b.URLHash, &b.Tags, &b.CreatedAt, &b.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Bookmark{}, ErrNotFound
		}
		return models.Bookmark{}, err
	}
	return b, nil
}

// List returns bookmarks, optionally filtered by workspace (0 = all).
func (s *BookmarkService) List(ctx context.Context, workspaceID int64) ([]models.Bookmark, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if workspaceID > 0 {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, workspace_id, title, url, url_hash, tags, created_at, updated_at
			 FROM bookmark WHERE workspace_id = ? ORDER BY id DESC`, workspaceID)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, workspace_id, title, url, url_hash, tags, created_at, updated_at
			 FROM bookmark ORDER BY id DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.Bookmark, 0)
	for rows.Next() {
		var b models.Bookmark
		if err := rows.Scan(
			&b.ID, &b.WorkspaceID, &b.Title, &b.URL, &b.URLHash, &b.Tags, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Delete removes a bookmark by id.
func (s *BookmarkService) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM bookmark WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
