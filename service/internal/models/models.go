// Package models defines the data structures stored in the local database.
package models

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// Time wraps time.Time so it can scan the SQLite text timestamps the
// modernc.org/sqlite driver returns (datetime('now') yields a string, not a
// driver-native time). It marshals to RFC3339 for JSON consumers.
type Time struct {
	time.Time
}

// Now returns a Time initialized to the current UTC moment.
func Now() Time { return Time{Time: time.Now().UTC()} }

// Scan implements sql.Scanner. SQLite stores timestamps as ISO8601 strings;
// we accept both that and the driver-default time.Time.
func (t *Time) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		t.Time = time.Time{}
		return nil
	case time.Time:
		t.Time = v.UTC()
		return nil
	case string:
		parsed, err := parseDBTime(v)
		if err != nil {
			return err
		}
		t.Time = parsed
		return nil
	case []byte:
		parsed, err := parseDBTime(string(v))
		if err != nil {
			return err
		}
		t.Time = parsed
		return nil
	default:
		return fmt.Errorf("models.Time: cannot scan %T", src)
	}
}

// Value implements driver.Valuer; emit RFC3339 so the database round-trips.
func (t Time) Value() (driver.Value, error) {
	if t.Time.IsZero() {
		return nil, nil
	}
	return t.Time.UTC().Format(time.RFC3339), nil
}

// MarshalJSON returns the RFC3339 string form so the wire format matches
// what callers expect when they read t.Time directly.
func (t Time) MarshalJSON() ([]byte, error) {
	if t.Time.IsZero() {
		return []byte(`null`), nil
	}
	return []byte(`"` + t.Time.UTC().Format(time.RFC3339Nano) + `"`), nil
}

// UnmarshalJSON lets the same struct come back from disk unchanged.
func (t *Time) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		t.Time = time.Time{}
		return nil
	}
	parsed, err := time.Parse(`"`+time.RFC3339Nano+`"`, string(data))
	if err != nil {
		return err
	}
	t.Time = parsed
	return nil
}

func parseDBTime(s string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	} {
		if parsed, err := time.Parse(layout, s); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", s)
}

// Workspace is a task space that groups tabs, bookmarks, and notes.
// ParentID allows nesting (0 = root-level workspace).
type Workspace struct {
	ID          int64  `json:"id"`
	ParentID    int64  `json:"parent_id"`
	SortOrder   int    `json:"sort_order"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	CreatedAt   Time   `json:"created_at"`
	UpdatedAt   Time   `json:"updated_at"`
}

// Tab represents a browser tab that has been observed by the extension.
type Tab struct {
	ID          int64  `json:"id"`
	WindowID    int64  `json:"window_id"`
	ChromeTabID int64  `json:"chrome_tab_id"`
	WorkspaceID int64  `json:"workspace_id"`
	GroupID     int64  `json:"group_id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	URLHash     string `json:"url_hash"`
	Active      bool   `json:"active"`
	Snapshot    bool   `json:"snapshot,omitempty"` // true = create independent copy; don't link to live tab
	CreatedAt   Time   `json:"created_at"`
	UpdatedAt   Time   `json:"updated_at"`
}

// Bookmark is a saved resource scoped to a workspace.
type Bookmark struct {
	ID          int64  `json:"id"`
	WorkspaceID int64  `json:"workspace_id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	URLHash     string `json:"url_hash"`
	Tags        string `json:"tags"`
	CreatedAt   Time   `json:"created_at"`
	UpdatedAt   Time   `json:"updated_at"`
}

// TabGroup is a named collection of tabs within a workspace.
type TabGroup struct {
	ID          int64  `json:"id"`
	WorkspaceID int64  `json:"workspace_id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Collapsed   bool   `json:"collapsed"`
	SortOrder   int    `json:"sort_order"`
	CreatedAt   Time   `json:"created_at"`
	UpdatedAt   Time   `json:"updated_at"`
}

// TabGroupWithTabs is a TabGroup with its member tabs populated.
type TabGroupWithTabs struct {
	TabGroup
	Tabs []Tab `json:"tabs"`
}

// AutoGroupRule maps a domain pattern to a group name for automatic grouping.
type AutoGroupRule struct {
	ID            int64  `json:"id"`
	DomainPattern string `json:"domain_pattern"`
	GroupName     string `json:"group_name"`
	Enabled       bool   `json:"enabled"`
	SortOrder     int    `json:"sort_order"`
	CreatedAt     Time   `json:"created_at"`
	UpdatedAt     Time   `json:"updated_at"`
}

// SearchResult is a unified item returned from the search endpoint.
type SearchResult struct {
	Kind        string `json:"kind"` // "tab" | "bookmark" | "history"
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	WorkspaceID int64  `json:"workspace_id"`
	GroupID     int64  `json:"group_id,omitempty"`
	Active      bool   `json:"active,omitempty"`
	Rank        int    `json:"rank"`
}
