package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

var (
	ErrSpecNotFound = errors.New("spec not found")
	ErrInvalidSpec  = errors.New("invalid rio spec")
)

type ErrorKind string

const (
	ErrKindInvalidRequest ErrorKind = "invalid_request"
	ErrKindTimeout        ErrorKind = "timeout"
	ErrKindNetwork        ErrorKind = "network"
	ErrKindDecode         ErrorKind = "decode"
)

type RequestError struct {
	Kind   ErrorKind
	Method string
	URL    string
	Err    error
}

func (e *RequestError) Error() string {
	return fmt.Sprintf("%s %s (%s): %v", e.Method, e.URL, e.Kind, e.Err)
}

func (e *RequestError) Unwrap() error {
	return e.Err
}

type Request struct {
	Name    string            `json:"name"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

type Response struct {
	StatusCode  int           `json:"status_code"`
	Status      string        `json:"status"`
	Headers     http.Header   `json:"headers"`
	Body        any           `json:"body,omitempty"`
	RawBody     string        `json:"raw_body"`
	ContentType string        `json:"content_type"`
	Duration    time.Duration `json:"duration"`
}

type Spec struct {
	Filename string   `json:"filename"`
	SpecName string   `json:"spec_name"`
	Hash     [32]byte `json:"hash"`
	Request  Request  `json:"request"`
}

func CreateSpec(request Request, filename string) (Spec, error) {
	jsonData, err := json.Marshal(request)
	if err != nil {
		return Spec{}, fmt.Errorf("marshal spec %s: %w", filename, err)
	}

	return Spec{
		Filename: filename,
		SpecName: request.Name,
		Hash:     sha256.Sum256(jsonData),
		Request:  request,
	}, nil
}

type Store interface {
	Load(path string) (Request, error)
	Save(path string, req Request) (string, error)
	List(dir string) ([]Spec, error)
	FindByName(dir, name string) (Spec, error)
}

type Executor interface {
	Execute(ctx context.Context, req Request) (Response, error)
}
