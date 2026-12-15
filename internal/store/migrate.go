package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// migrations are applied in order; the index + 1 is the schema version (PRAGMA user_version).
// Append new versions, never edit a released one.
var migrations = []string{
	`CREATE TABLE request_overrides (
		project     TEXT NOT NULL,
		op_key      TEXT NOT NULL,
		case_name   TEXT NOT NULL,
		server      TEXT NOT NULL,
		params_json TEXT NOT NULL,
		headers_json TEXT NOT NULL,
		body_kind   TEXT NOT NULL,
		body        TEXT NOT NULL,
		has_body    INTEGER NOT NULL,
		updated_at  TEXT NOT NULL,
		PRIMARY KEY (project, op_key, case_name)
	);
	CREATE TABLE doc_servers (
		project   TEXT NOT NULL,
		doc_label TEXT NOT NULL,
		server    TEXT NOT NULL,
		PRIMARY KEY (project, doc_label)
	);`,
	`CREATE TABLE environments (
		project TEXT NOT NULL,
		name    TEXT NOT NULL,
		PRIMARY KEY (project, name)
	);
	CREATE TABLE env_vars (
		project  TEXT NOT NULL,
		env_name TEXT NOT NULL,
		key      TEXT NOT NULL,
		value    TEXT NOT NULL,
		secret   INTEGER NOT NULL,
		PRIMARY KEY (project, env_name, key),
		FOREIGN KEY (project, env_name) REFERENCES environments (project, name) ON DELETE CASCADE
	);
	CREATE TABLE settings (
		project TEXT NOT NULL,
		key     TEXT NOT NULL,
		value   TEXT NOT NULL,
		PRIMARY KEY (project, key)
	);`,
}

func migrate(ctx context.Context, db *sql.DB) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version >= len(migrations) {
		return nil
	}
	pending := strings.Join(migrations[version:], "\n")
	stamp := fmt.Sprintf("\nPRAGMA user_version = %d;", len(migrations))
	if _, err := tx.ExecContext(ctx, pending+stamp); err != nil {
		return err
	}
	return tx.Commit()
}
