package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/KKogaa/rio/internal/openapi"
)

// Override is the user's overlay on one operation and case. Body is nil, a
// json.RawMessage kept byte for byte, or a string sent raw.
type Override struct {
	OpKey     string
	Case      string
	Server    string
	Params    map[string]string
	Headers   map[string]string
	Body      any
	HasBody   bool
	UpdatedAt time.Time
}

// OpKey identifies an operation in saved overlays. docLabel is the document's
// slash path relative to the specs directory.
func OpKey(docLabel, method, path string) string {
	return docLabel + "::" + method + " " + path
}

// Apply lays the overlay over the resolve options of its operation and case.
func (o Override) Apply(opts openapi.ResolveOptions) openapi.ResolveOptions {
	if o.Server != "" {
		opts.Server = o.Server
	}
	opts.Params = o.Params
	opts.Headers = o.Headers
	opts.Body = o.Body
	opts.HasBody = o.HasBody
	return opts
}

type bodyKind string

const (
	bodyNone bodyKind = ""
	bodyJSON bodyKind = "json"
	bodyText bodyKind = "text"
)

func encodeBody(body any) (bodyKind, string, error) {
	switch b := body.(type) {
	case nil:
		return bodyNone, "", nil
	case string:
		return bodyText, b, nil
	case json.RawMessage:
		return bodyJSON, string(b), nil
	default:
		raw, err := json.Marshal(b)
		return bodyJSON, string(raw), err
	}
}

func decodeBody(kind bodyKind, raw string) any {
	switch kind {
	case bodyJSON:
		return json.RawMessage(raw)
	case bodyText:
		return raw
	default:
		return nil
	}
}

// Overrides lists the overlays saved for a project.
func (s *Store) Overrides(ctx context.Context, project string) (out []Override, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT op_key, case_name, server, params_json, headers_json, body_kind, body, has_body, updated_at
		FROM request_overrides WHERE project = ? ORDER BY op_key, case_name`, project)
	if err != nil {
		return nil, fmt.Errorf("list overrides: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		o, err := scanOverride(rows)
		if err != nil {
			return nil, fmt.Errorf("read override: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func scanOverride(rows *sql.Rows) (Override, error) {
	var o Override
	var params, headers, body, updated string
	var kind bodyKind
	if err := rows.Scan(&o.OpKey, &o.Case, &o.Server, &params, &headers, &kind, &body, &o.HasBody, &updated); err != nil {
		return Override{}, err
	}
	if err := errors.Join(json.Unmarshal([]byte(params), &o.Params), json.Unmarshal([]byte(headers), &o.Headers)); err != nil {
		return Override{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return Override{}, err
	}
	o.Body = decodeBody(kind, body)
	o.UpdatedAt = at
	return o, nil
}

// PutOverride inserts or replaces the overlay for the override's operation and case.
func (s *Store) PutOverride(ctx context.Context, project string, o Override) error {
	params, paramsErr := json.Marshal(o.Params)
	headers, headersErr := json.Marshal(o.Headers)
	kind, body, bodyErr := encodeBody(o.Body)
	if err := errors.Join(paramsErr, headersErr, bodyErr); err != nil {
		return fmt.Errorf("encode override: %w", err)
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO request_overrides
		(project, op_key, case_name, server, params_json, headers_json, body_kind, body, has_body, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		project, o.OpKey, o.Case, o.Server, string(params), string(headers), kind, body, o.HasBody,
		time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("save override: %w", err)
	}
	return nil
}

// DeleteOverride removes the overlay for an operation and case, if there is one.
func (s *Store) DeleteOverride(ctx context.Context, project, opKey, caseName string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM request_overrides WHERE project = ? AND op_key = ? AND case_name = ?",
		project, opKey, caseName)
	if err != nil {
		return fmt.Errorf("delete override: %w", err)
	}
	return nil
}
