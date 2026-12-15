package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/KKogaa/rio/internal/core"
	"github.com/fatih/color"
	"github.com/mattn/go-isatty"
	"github.com/tidwall/pretty"
)

const (
	ErrKindInvalidArgument   = "invalid_argument"
	ErrKindSpecNotFound      = "spec_not_found"
	ErrKindInvalidSpec       = "invalid_spec"
	ErrKindLegacySpecFormat  = "legacy_spec_format"
	ErrKindOperationNotFound = "operation_not_found"
	ErrKindExampleNotFound   = "example_not_found"
	ErrKindMissingParameter  = "missing_parameter"
	ErrKindMissingServerURL  = "missing_server_url"
	ErrKindHTTPStatus        = "http_status"
	ErrKindIO                = "io_error"
)

type ErrorPayload struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Kind       string   `json:"kind"`
	Message    string   `json:"message"`
	Target     string   `json:"target,omitempty"`
	Method     string   `json:"method,omitempty"`
	URL        string   `json:"url,omitempty"`
	StatusCode int      `json:"status_code,omitempty"`
	Parameter  string   `json:"parameter,omitempty"`
	Location   string   `json:"location,omitempty"`
	Available  []string `json:"available,omitempty"`
}

type CommandError struct {
	JSONMode bool
	Detail   ErrorDetail
	Err      error
}

func (e *CommandError) Error() string {
	if !e.JSONMode {
		return e.Detail.Message
	}
	data, err := json.Marshal(ErrorPayload{Error: e.Detail})
	if err != nil {
		return fmt.Sprintf(`{"error":{"kind":%q,"message":%q}}`, e.Detail.Kind, e.Detail.Message)
	}
	return string(data)
}

func (e *CommandError) Unwrap() error {
	return e.Err
}

func NewCommandError(jsonMode bool, kind, message string, err error) *CommandError {
	return &CommandError{
		JSONMode: jsonMode,
		Detail: ErrorDetail{
			Kind:    kind,
			Message: message,
		},
		Err: err,
	}
}

func FromRequestError(jsonMode bool, err error) *CommandError {
	var reqErr *core.RequestError
	if errors.As(err, &reqErr) {
		return &CommandError{
			JSONMode: jsonMode,
			Detail: ErrorDetail{
				Kind:    string(reqErr.Kind),
				Message: reqErr.Error(),
				Method:  reqErr.Method,
				URL:     reqErr.URL,
			},
			Err: err,
		}
	}
	return NewCommandError(jsonMode, ErrKindIO, err.Error(), err)
}

func IsTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

func NewColor(useColor bool, attrs ...color.Attribute) *color.Color {
	c := color.New(attrs...)
	if useColor {
		c.EnableColor()
	} else {
		c.DisableColor()
	}
	return c
}

func WriteJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("encode json output: %w", err)
	}
	return nil
}

func WritePrettyJSON(w io.Writer, value any, useColor bool) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal output: %w", err)
	}
	formatted := pretty.Pretty(raw)
	if useColor {
		formatted = pretty.Color(formatted, nil)
	}
	_, err = fmt.Fprint(w, string(formatted))
	if err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}
