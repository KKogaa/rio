# Fleet project config: rio

## Verification

- Fast checks (while iterating):
  ```bash
  go test ./internal/core/... ./internal/config/... ./internal/tui/... ./cmd/...
  ```
- Full checks (before push gate):
  ```bash
  go vet ./...
  go test -race ./...
  go build ./...
  ```

## Deployment & E2E

`rio` is a local single-binary CLI/TUI tool. Pushing branches does not deploy anything, and there is no deployed E2E environment (intentionally no `## E2E` section).

## Safety Limits

- Never hit external hosts in tests; use `net/http/httptest` servers only.
- OpenAPI is the only request format `rio` reads, writes, and generates; the legacy v0 JSON spec format (`name`, `method`, `url`, `headers`, `body`) is deprecated and removed by #41 (do not extend it).
- Keep `cmd/root.go` subcommand registration clean (one `root.AddCommand(...)` line per subcommand) so parallel workers can add subcommands cleanly.

## Review Checklist

- `go vet ./...`, `go test -race ./...`, and `go build ./...` pass locally.
- Every I/O and HTTP call accepts `context.Context` as its first parameter and respects timeouts/cancellation.
- Unrelated or malformed `.json` files in a directory do not crash spec listing.
- Non-TTY invocations never initialize terminal raw mode.
