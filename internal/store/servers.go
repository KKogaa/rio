package store

import (
	"context"
	"errors"
	"fmt"
)

// DocServers returns the server override of each document in a project, by document label.
func (s *Store) DocServers(ctx context.Context, project string) (out map[string]string, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT doc_label, server FROM doc_servers WHERE project = ?", project)
	if err != nil {
		return nil, fmt.Errorf("list server overrides: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	out = map[string]string{}
	for rows.Next() {
		var label, server string
		if err := rows.Scan(&label, &server); err != nil {
			return nil, fmt.Errorf("read server override: %w", err)
		}
		out[label] = server
	}
	return out, rows.Err()
}

// DeleteDocServer removes a document's server override, if there is one.
func (s *Store) DeleteDocServer(ctx context.Context, project, docLabel string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM doc_servers WHERE project = ? AND doc_label = ?", project, docLabel)
	if err != nil {
		return fmt.Errorf("delete server override: %w", err)
	}
	return nil
}

// PutDocServer inserts or replaces a document's server override.
func (s *Store) PutDocServer(ctx context.Context, project, docLabel, server string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO doc_servers (project, doc_label, server) VALUES (?, ?, ?)",
		project, docLabel, server)
	if err != nil {
		return fmt.Errorf("save server override: %w", err)
	}
	return nil
}
