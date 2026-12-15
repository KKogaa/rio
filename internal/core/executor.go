package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"
)

type HTTPExecutor struct {
	client *http.Client
}

func NewHTTPExecutor(timeout time.Duration) *HTTPExecutor {
	return &HTTPExecutor{
		client: &http.Client{Timeout: timeout},
	}
}

func NewHTTPExecutorWithClient(client *http.Client) *HTTPExecutor {
	if client == nil {
		client = http.DefaultClient
	}
	return &HTTPExecutor{client: client}
}

func (e *HTTPExecutor) Execute(ctx context.Context, req Request) (Response, error) {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" || strings.TrimSpace(req.URL) == "" {
		return Response{}, &RequestError{
			Kind:   ErrKindInvalidRequest,
			Method: method,
			URL:    req.URL,
			Err:    errors.New("method and url are required"),
		}
	}

	bodyReader, err := buildRequestBody(method, req.Body)
	if err != nil {
		return Response{}, &RequestError{
			Kind:   ErrKindInvalidRequest,
			Method: method,
			URL:    req.URL,
			Err:    err,
		}
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, req.URL, bodyReader)
	if err != nil {
		return Response{}, &RequestError{
			Kind:   ErrKindInvalidRequest,
			Method: method,
			URL:    req.URL,
			Err:    err,
		}
	}

	for key, value := range req.Headers {
		httpReq.Header.Set(key, value)
	}

	start := time.Now()
	resp, err := e.client.Do(httpReq)
	duration := time.Since(start)
	if err != nil {
		return Response{}, classifyTransportError(ctx, method, req.URL, err)
	}
	defer resp.Body.Close()

	rawBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, classifyTransportError(ctx, method, req.URL, err)
	}

	headers := resp.Header.Clone()
	if headers == nil {
		headers = http.Header{}
	}

	contentType := resp.Header.Get("Content-Type")
	rawBody := string(rawBytes)
	decoded, err := decodeResponseBody(contentType, rawBytes)
	if err != nil {
		return Response{
				StatusCode:  resp.StatusCode,
				Status:      resp.Status,
				Headers:     headers,
				RawBody:     rawBody,
				ContentType: contentType,
				Duration:    duration,
			}, &RequestError{
				Kind:   ErrKindDecode,
				Method: method,
				URL:    req.URL,
				Err:    err,
			}
	}

	return Response{
		StatusCode:  resp.StatusCode,
		Status:      resp.Status,
		Headers:     headers,
		Body:        decoded,
		RawBody:     rawBody,
		ContentType: contentType,
		Duration:    duration,
	}, nil
}

func buildRequestBody(method string, body any) (io.Reader, error) {
	if body == nil {
		return nil, nil
	}

	if s, ok := body.(string); ok {
		if s == "" {
			return nil, nil
		}
		return strings.NewReader(s), nil
	}

	if isEmptyBodyForMethod(method, body) {
		return nil, nil
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request body: %w", err)
	}
	return bytes.NewReader(encoded), nil
}

func isEmptyBodyForMethod(method string, body any) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}

	switch v := body.(type) {
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	default:
		return false
	}
}

func decodeResponseBody(contentType string, raw []byte) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err == nil && isJSONMediaType(mediaType) {
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, fmt.Errorf("decode json response: %w", err)
		}
		return decoded, nil
	}

	return string(raw), nil
}

func isJSONMediaType(mediaType string) bool {
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

func classifyTransportError(ctx context.Context, method, url string, err error) *RequestError {
	kind := ErrKindNetwork
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		kind = ErrKindTimeout
	}

	return &RequestError{
		Kind:   kind,
		Method: method,
		URL:    url,
		Err:    err,
	}
}
