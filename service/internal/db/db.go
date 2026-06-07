// Package db opens the local SQLite database and applies the schema.
package db

import (
	"database/sql"
	"fmt"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no cgo required
)

// Open returns a ready-to-use *sql.DB and the resolved on-disk path.
func Open(dataDir string) (*sql.DB, string, error) {
	if err := ensureDir(dataDir); err != nil {
		return nil, "", err
	}
	dbPath := filepath.Join(dataDir, "workspace.db")
	// _pragma options are applied to every new connection; the journal mode
	// and foreign keys are configured here so the rest of the code can stay
	// driver-agnostic.
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)", dbPath)
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, "", err
	}
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	conn.SetMaxOpenConns(1) // SQLite is single-writer; keep things simple.
	if err := RunMigrations(conn, AllMigrations); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	return conn, dbPath, nil
}

func ensureDir(path string) error {
	if path == "" {
		return fmt.Errorf("data dir is empty")
	}
	return mkdirAll(path)
}
