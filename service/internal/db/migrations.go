package db

// AllMigrations is the ordered list of database migrations. Append new
// entries at the bottom; never modify or reorder existing IDs.
var AllMigrations = []Migration{
	{ID: 1, Name: "initial_schema", Up: migration001},
	{ID: 2, Name: "tab_groups_and_auto_rules", Up: migration002},
	{ID: 3, Name: "seed_auto_group_rules", Up: migration003},
	{ID: 4, Name: "workspace_parent_id", Up: migration004},
	{ID: 5, Name: "workspace_sort_order", Up: migration005},
	{ID: 6, Name: "tab_workspace_junction", Up: migration006},
	{ID: 7, Name: "tab_workspace_group_id", Up: migration007},
	{ID: 8, Name: "default_ungrouped_group", Up: migration008},
}

// ── Migration 001: initial schema ─────────────────────────────────────

const migration001 = `
CREATE TABLE IF NOT EXISTS workspace (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL,
    description TEXT    NOT NULL DEFAULT '',
    icon        TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at  TEXT    NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS tab (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    window_id     INTEGER NOT NULL DEFAULT 0,
    chrome_tab_id INTEGER NOT NULL DEFAULT 0,
    workspace_id  INTEGER NOT NULL DEFAULT 0,
    title         TEXT    NOT NULL DEFAULT '',
    url           TEXT    NOT NULL DEFAULT '',
    url_hash      TEXT    NOT NULL DEFAULT '',
    active        INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at    TEXT    NOT NULL DEFAULT (datetime('now')),
    UNIQUE(window_id, chrome_tab_id)
);
CREATE INDEX IF NOT EXISTS idx_tab_url_hash ON tab(url_hash);
CREATE INDEX IF NOT EXISTS idx_tab_workspace ON tab(workspace_id);

CREATE TABLE IF NOT EXISTS bookmark (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    workspace_id INTEGER NOT NULL DEFAULT 0,
    title        TEXT    NOT NULL DEFAULT '',
    url          TEXT    NOT NULL DEFAULT '',
    url_hash     TEXT    NOT NULL DEFAULT '',
    tags         TEXT    NOT NULL DEFAULT '',
    created_at   TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at   TEXT    NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_bookmark_url_hash ON bookmark(url_hash);
CREATE INDEX IF NOT EXISTS idx_bookmark_workspace ON bookmark(workspace_id);

CREATE VIRTUAL TABLE IF NOT EXISTS tab_fts USING fts5(
    title, url, content='tab', content_rowid='id', tokenize='unicode61'
);
CREATE VIRTUAL TABLE IF NOT EXISTS bookmark_fts USING fts5(
    title, url, content='bookmark', content_rowid='id', tokenize='unicode61'
);

CREATE TABLE IF NOT EXISTS session (
    workspace_id INTEGER PRIMARY KEY,
    tabs_json    TEXT    NOT NULL,
    saved_at     TEXT    NOT NULL DEFAULT (datetime('now'))
);

-- FTS sync triggers
CREATE TRIGGER IF NOT EXISTS tab_ai AFTER INSERT ON tab BEGIN
    INSERT INTO tab_fts(rowid, title, url) VALUES (new.id, new.title, new.url);
END;
CREATE TRIGGER IF NOT EXISTS tab_ad AFTER DELETE ON tab BEGIN
    INSERT INTO tab_fts(tab_fts, rowid, title, url) VALUES('delete', old.id, old.title, old.url);
END;
CREATE TRIGGER IF NOT EXISTS tab_au AFTER UPDATE ON tab BEGIN
    INSERT INTO tab_fts(tab_fts, rowid, title, url) VALUES('delete', old.id, old.title, old.url);
    INSERT INTO tab_fts(rowid, title, url) VALUES (new.id, new.title, new.url);
END;
CREATE TRIGGER IF NOT EXISTS bookmark_ai AFTER INSERT ON bookmark BEGIN
    INSERT INTO bookmark_fts(rowid, title, url) VALUES (new.id, new.title, new.url);
END;
CREATE TRIGGER IF NOT EXISTS bookmark_ad AFTER DELETE ON bookmark BEGIN
    INSERT INTO bookmark_fts(bookmark_fts, rowid, title, url) VALUES('delete', old.id, old.title, old.url);
END;
CREATE TRIGGER IF NOT EXISTS bookmark_au AFTER UPDATE ON bookmark BEGIN
    INSERT INTO bookmark_fts(bookmark_fts, rowid, title, url) VALUES('delete', old.id, old.title, old.url);
    INSERT INTO bookmark_fts(rowid, title, url) VALUES (new.id, new.title, new.url);
END;
`

// ── Migration 002: tab groups + auto-group rules ──────────────────────

const migration002 = `
CREATE TABLE IF NOT EXISTS tab_group (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    workspace_id INTEGER NOT NULL,
    name         TEXT    NOT NULL DEFAULT '',
    color        TEXT    NOT NULL DEFAULT '',
    collapsed    INTEGER NOT NULL DEFAULT 0,
    sort_order   INTEGER NOT NULL DEFAULT 0,
    created_at   TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at   TEXT    NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_tab_group_workspace ON tab_group(workspace_id);

ALTER TABLE tab ADD COLUMN group_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_tab_group_id ON tab(group_id);

CREATE TABLE IF NOT EXISTS auto_group_rule (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    domain_pattern TEXT    NOT NULL,
    group_name     TEXT    NOT NULL,
    enabled        INTEGER NOT NULL DEFAULT 1,
    sort_order     INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT    NOT NULL DEFAULT (datetime('now')),
    updated_at     TEXT    NOT NULL DEFAULT (datetime('now'))
);
`

// ── Migration 003: seed default auto-group rules ──────────────────────

const migration003 = `
INSERT INTO auto_group_rule(domain_pattern, group_name, sort_order) VALUES
    ('github.com',        'GitHub',         1),
    ('stackoverflow.com', 'Stack Overflow',  2),
    ('google.com',        'Google',          3),
    ('youtube.com',       'YouTube',          4),
    ('docs.microsoft.com','Microsoft Docs',  5),
    ('medium.com',        'Medium',          6),
    ('npmjs.com',         'npm',             7),
    ('docs.rs',           'Rust Docs',       8);
`

// ── Migration 004: add parent_id to workspace ────────────────────────────

const migration004 = `
ALTER TABLE workspace ADD COLUMN parent_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_workspace_parent ON workspace(parent_id);
`

// ── Migration 005: add sort_order to workspace ──────────────────────────

const migration005 = `
ALTER TABLE workspace ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_workspace_sort ON workspace(parent_id, sort_order);
`

// ── Migration 006: tab ↔ workspace many-to-many junction ───────────────

const migration006 = `
CREATE TABLE IF NOT EXISTS tab_workspace (
    tab_id       INTEGER NOT NULL,
    workspace_id INTEGER NOT NULL,
    active       INTEGER NOT NULL DEFAULT 1,
    added_at     TEXT    NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (tab_id, workspace_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_tw_workspace ON tab_workspace(workspace_id);

-- Migrate existing tabs: each tab's workspace_id → one junction row.
INSERT OR IGNORE INTO tab_workspace(tab_id, workspace_id, active)
    SELECT id, workspace_id, active FROM tab WHERE workspace_id > 0;
`

// ── Migration 007: per-workspace group_id in junction table ────────────
//
// A tab can belong to multiple workspaces, and each workspace may assign
// the tab to a different group. Moving group_id into tab_workspace fixes
// the bug where a tab grouped in the Current workspace becomes invisible
// in other workspaces (neither in a valid group nor in the ungrouped list).

const migration007 = `
ALTER TABLE tab_workspace ADD COLUMN group_id INTEGER NOT NULL DEFAULT 0;

-- Migrate: copy each tab's current group_id into its junction rows.
-- COALESCE prevents NULL assignment for orphan rows whose tab was deleted.
UPDATE tab_workspace SET group_id = COALESCE((
    SELECT t.group_id FROM tab t WHERE t.id = tab_workspace.tab_id
), 0);

CREATE INDEX IF NOT EXISTS idx_tw_group ON tab_workspace(workspace_id, group_id);
`

// ── Migration 008: default "Ungrouped" group for every workspace ──────
//
// Every workspace gets a built-in "Ungrouped" group. Existing ungrouped
// tabs (group_id = 0) are moved into it so the frontend can treat the
// ungrouped section as a real group with full actions (rename, close-all).

const migration008 = `
-- Create an "Ungrouped" group for every workspace that doesn't have one yet.
INSERT INTO tab_group(workspace_id, name, color, collapsed, sort_order)
SELECT DISTINCT w.id, 'Ungrouped', 'gray', 0, 9999
FROM workspace w
WHERE NOT EXISTS (
    SELECT 1 FROM tab_group tg
    WHERE tg.workspace_id = w.id AND tg.name = 'Ungrouped'
);

-- Move ungrouped tabs (group_id = 0) into the new "Ungrouped" groups.
-- COALESCE keeps group_id = 0 for orphan junction rows whose workspace
-- was deleted (no matching "Ungrouped" group exists).
UPDATE tab_workspace SET group_id = COALESCE((
    SELECT tg.id FROM tab_group tg
    WHERE tg.workspace_id = tab_workspace.workspace_id AND tg.name = 'Ungrouped'
), 0) WHERE group_id = 0;
`
