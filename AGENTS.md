# AGENTS.md

## Overview

`rio` is a local single-binary Go HTTP client with an interactive Bubble Tea TUI and a scriptable Cobra CLI driven by JSON request spec files.

- Plain `rio` attached to a TTY opens the interactive Bubble Tea TUI (`internal/tui`).
- Plain `rio` without a TTY prints CLI usage and exits `0` without initializing terminal raw mode.
- Subcommands (`send`, `list`, `create`, and future subcommands) run non-interactively.

## Commands

```bash
go build ./...
go test ./...
go test -race ./...
go vet ./...
```

## Project Layout

- `main.go` — binary entry point calling `cmd.Execute()`.
- `cmd/root.go` — root Cobra command, TTY vs non-TTY dispatch, and one-line subcommand registration (`root.AddCommand(...)`).
- `cmd/{send,create,list}/` — CLI subcommands.
- `internal/core/` — canonical request/response/spec types (`Request`, `Response`, `Spec`), `Store` (`FileStore`), `Executor` (`HTTPExecutor`), and structured `RequestError`.
- `internal/core/{entities,services}/` — backward-compatible aliases and facades delegating to `internal/core`.
- `internal/config/` — user/project configuration (`Config`, `DefaultConfig`, `Load`).
- `internal/tui/` — Bubble Tea TUI application (`Model`, `Run`).
- `internal/contracts/` — API contract discovery types and `Detector` interface.
- `internal/agent/` — pluggable AI coding agent harness types and `Runner` interface.
- `internal/skills/` — embedded skill manager types and `Manager` interface.
- `examples/` — v0 JSON request spec examples.

## Spec Format Compatibility

Existing v0 JSON spec files (`name`, `method`, `url`, `headers`, `body`) must continue to load and execute without migration. Any new fields added to `core.Request` must be optional (`omitempty`).

## Verification & Environment

`rio` is a local-only CLI/TUI tool with no hosted deployment or deployed E2E environment. All tests must run offline against `net/http/httptest` servers and never hit external hosts.
