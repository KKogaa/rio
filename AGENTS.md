# AGENTS.md

## Overview

`rio` is a local single-binary Go HTTP client with an interactive Bubble Tea TUI and a scriptable Cobra CLI driven by OpenAPI documents (OpenAPI 3.x and Swagger 2.0).

- Plain `rio` attached to a TTY opens the interactive Bubble Tea TUI (`internal/tui`).
- Plain `rio` without a TTY prints CLI usage and exits `0` without initializing terminal raw mode.
- Subcommands (`send`, `list`, `create`, `convert`, `detect`, `generate`, `agents`, `skills`, `completion`, `mcp`, `workflow`) run non-interactively.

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
- `cmd/{send,list,create,convert,detect,generate,agents,skills,completion,mcp,workflow}/` — CLI subcommands.
- `internal/core/` — canonical HTTP types (`Request`, `Response`, `RequestError`) and `Executor` (`HTTPExecutor`).
- `internal/openapi/` — OpenAPI 3.x and Swagger 2.0 document loading, operation listing, case editing, ownership checks (`x-rio-owned`), and request resolution into `core.Request`.
- `internal/convert/` — legacy JSON request-spec migration into rio-owned OpenAPI documents (`rio convert`).
- `internal/contracts/` — API contract discovery types and `Detector` interface.
- `internal/generator/` — runnable OpenAPI test-case generation via AI agent harnesses (`rio generate`).
- `internal/cli/` — shared CLI operation listing, send pipeline (`PrepareSend`) and output formatting helpers.
- `internal/mcp/` — stdio MCP server (`rio mcp`) exposing list/get/send/save operations as tools.
- `internal/tui/` — Bubble Tea TUI workbench (`Model`, `Run`) for browsing, editing, and running OpenAPI operations.
- `internal/agent/` — pluggable AI coding agent harness types and `Runner` interface.
- `internal/skills/` — embedded skill manager types and `Manager` interface.
- `internal/env/` — named environments and pure `{{var}}` expansion of requests (values are stored in plain text in the local store; masking is display-only).
- `internal/store/` — local SQLite store (`$XDG_DATA_HOME/rio/rio.db`) for TUI request edits and server overrides; an overlay, never written back to spec files.
- `internal/config/` — user/project configuration (`Config`, `DefaultConfig`, `Load`).
- `skills/` — embedded agent skill (`SKILL.md` and `references/spec-format.md`).
- `examples/` — bundled OpenAPI 3.1 example document (`openapi.yaml`) and resolution tests.

## Spec Format

OpenAPI (3.x and Swagger 2.0) is the only request and contract format `rio` reads, writes, and generates. The legacy JSON request-spec format has been removed; only `internal/convert/` retains a read-only importer for `rio convert`.

## Verification & Environment

`rio` is a local-only CLI/TUI tool with no hosted deployment or deployed E2E environment. All tests must run offline against `net/http/httptest` servers and never hit external hosts.
