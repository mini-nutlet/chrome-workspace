// Package db provides the local SQLite database and sequential migration runner.
package db

import (
	"database/sql"
	"fmt"
	"log"
)

// Migration is a numbered, named DDL script that runs once.
type Migration struct {
	ID   int
	Name string
	Up   string
}

// RunMigrations ensures the migrations table exists, then executes any
// migration whose ID is greater than the current high-water mark. Each
// migration runs inside its own transaction; on success the ID is recorded.
func RunMigrations(conn *sql.DB, migrations []Migration) error {
	if err := ensureMigrationsTable(conn); err != nil {
		return fmt.Errorf("ensure migrations table: %w", err)
	}
	current, err := currentVersion(conn)
	if err != nil {
		return fmt.Errorf("read current version: %w", err)
	}
	for _, m := range migrations {
		if m.ID <= current {
			continue
		}
		log.Printf("migration %03d: %s", m.ID, m.Name)
		if err := runOne(conn, m); err != nil {
			return fmt.Errorf("migration %03d (%s): %w", m.ID, m.Name, err)
		}
	}
	return nil
}

func ensureMigrationsTable(conn *sql.DB) error {
	_, err := conn.Exec(`
		CREATE TABLE IF NOT EXISTS migrations (
			id         INTEGER PRIMARY KEY,
			name       TEXT    NOT NULL,
			applied_at TEXT    NOT NULL DEFAULT (datetime('now'))
		)`)
	return err
}

func currentVersion(conn *sql.DB) (int, error) {
	var v sql.NullInt64
	if err := conn.QueryRow(`SELECT MAX(id) FROM migrations`).Scan(&v); err != nil {
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

func runOne(conn *sql.DB, m Migration) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(m.Up); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO migrations(id, name) VALUES (?, ?)`, m.ID, m.Name); err != nil {
		return err
	}
	return tx.Commit()
}
