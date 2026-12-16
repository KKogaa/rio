package mcp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Options struct {
	Root         string
	Document     string
	AllowedHosts []string
	MaxBodyBytes int
	Timeout      time.Duration
	Transport    http.RoundTripper
	Version      string
	ConfigPath   string
	Logger       *slog.Logger
	// Store holds environments and saved edits; nil means there are none.
	Store        *store.Store
	MinSecretLen int
	WorkflowsDir string
}

type service struct {
	opts Options
	mu   sync.Mutex
	last *SendResult
	sent []env.Var
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

type eofReader struct {
	io.Reader
	sawEOF atomic.Bool
}

func (r *eofReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		r.sawEOF.Store(true)
	}
	return n, err
}

func Serve(ctx context.Context, opts Options, in io.Reader, out io.Writer) error {
	reader := &eofReader{Reader: in}
	transport := &sdk.IOTransport{Reader: io.NopCloser(reader), Writer: nopWriteCloser{out}}
	err := newServer(opts).Run(ctx, transport)
	if err != nil && reader.sawEOF.Load() && ctx.Err() == nil {
		return nil
	}
	return err
}

func newServer(opts Options) *sdk.Server {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	server := sdk.NewServer(
		&sdk.Implementation{Name: "rio", Version: opts.Version},
		&sdk.ServerOptions{Logger: opts.Logger},
	)
	(&service{opts: opts}).register(server)
	return server
}
