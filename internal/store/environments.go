package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KKogaa/rio/internal/env"
)

const activeEnvKey = "active_env"

// Environments lists a project's environments by name, variables in saved order.
func (s *Store) Environments(ctx context.Context, project string) (out []env.Environment, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.name, v.key, v.value, v.secret
		FROM environments e LEFT JOIN env_vars v ON v.project = e.project AND v.env_name = e.name
		WHERE e.project = ? ORDER BY e.name, v.rowid`, project)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var name string
		var key, value sql.NullString
		var secret sql.NullBool
		if err := rows.Scan(&name, &key, &value, &secret); err != nil {
			return nil, fmt.Errorf("read environment: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, env.Environment{Name: name})
		}
		if key.Valid {
			last := &out[len(out)-1]
			last.Vars = append(last.Vars, env.Var{Key: key.String, Value: value.String, Secret: secret.Bool})
		}
	}
	return out, rows.Err()
}

// PutEnvironment creates an environment or replaces its variables.
func (s *Store) PutEnvironment(ctx context.Context, project string, e env.Environment) error {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO environments (project, name) VALUES (?, ?)", project, e.Name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM env_vars WHERE project = ? AND env_name = ?", project, e.Name); err != nil {
			return err
		}
		return insertVars(ctx, tx, project, e)
	})
	if err != nil {
		return fmt.Errorf("save environment: %w", err)
	}
	return nil
}

func insertVars(ctx context.Context, tx *sql.Tx, project string, e env.Environment) error {
	for _, v := range e.Vars {
		_, err := tx.ExecContext(ctx, "INSERT INTO env_vars (project, env_name, key, value, secret) VALUES (?, ?, ?, ?, ?)",
			project, e.Name, v.Key, v.Value, v.Secret)
		if err != nil {
			return err
		}
	}
	return nil
}

// DeleteEnvironment removes an environment and its variables.
func (s *Store) DeleteEnvironment(ctx context.Context, project, name string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM environments WHERE project = ? AND name = ?", project, name)
	if err != nil {
		return fmt.Errorf("delete environment: %w", err)
	}
	return nil
}

// ActiveEnvironment returns the project's active environment name, "" for none.
func (s *Store) ActiveEnvironment(ctx context.Context, project string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE project = ? AND key = ?", project, activeEnvKey).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read active environment: %w", err)
	}
	return name, nil
}

// SetActiveEnvironment saves the active environment name, "" for none.
func (s *Store) SetActiveEnvironment(ctx context.Context, project, name string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO settings (project, key, value) VALUES (?, ?, ?)",
		project, activeEnvKey, name)
	if err != nil {
		return fmt.Errorf("save active environment: %w", err)
	}
	return nil
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
