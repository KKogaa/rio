package contracts

import "context"

type SourceKind string

const (
	SourceOpenAPI SourceKind = "openapi"
	SourceLiveDoc SourceKind = "live_doc"
	SourceAgent   SourceKind = "agent"
)

type Endpoint struct {
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	BaseURL     string            `json:"base_url,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	OperationID string            `json:"operation_id,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	BodySample  any               `json:"body_sample,omitempty"`
	Source      SourceKind        `json:"source"`
	SourceRef   string            `json:"source_ref,omitempty"`
}

type Detector interface {
	Detect(ctx context.Context, target string) ([]Endpoint, error)
}
