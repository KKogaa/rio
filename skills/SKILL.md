---
name: rio
description: Use the rio CLI to list, send, create, convert, detect, and generate OpenAPI operations and test cases with structured JSON output.
---

# rio — Scriptable OpenAPI HTTP Client

`rio` is a local single-binary HTTP client that reads OpenAPI documents (OpenAPI 3.x and Swagger 2.0, YAML or JSON) and sends their operations. OpenAPI is the only format `rio` reads, writes, and generates. Use its non-interactive subcommands with `--json` when scripting or testing APIs from an AI coding agent.

## Core Commands

- **List OpenAPI operations in the working directory**
  ```bash
  rio list --json
  ```
- **Send an operation by `operationId` or `"METHOD /path"`**
  ```bash
  rio send examples/openapi.yaml listUsers --json
  rio send examples/openapi.yaml "GET /users/{userId}" --param userId=7 --json
  rio send examples/openapi.yaml createUser --example admin --fail --json
  rio send examples/openapi.yaml createUser --server http://localhost:9090 --header 'X-Request-ID: demo' --body '{"name":"Alan Turing"}' --json
  ```
  Supported `rio send` flags: `--example <name>`, `--server <url>`, `--param name=value` (repeatable), `--header 'Name: value'` (repeatable), `--body <json-or-text>`, `--json`, `--fail`, `-v`/`--verbose`.
- **Scaffold a rio-owned OpenAPI document or add an operation**
  ```bash
  rio create --output api.yaml --requestName "Health Check" --method GET --url http://localhost:8080/health --json
  rio create api.yaml --requestName "Create Item" --method POST --url http://localhost:8080/items --json
  ```
- **Convert legacy JSON request specs into one rio-owned OpenAPI document**
  ```bash
  rio convert requests/ --output requests.yaml --json
  ```
- **Detect API contracts (OpenAPI/Swagger files, live docs URLs, or source routes)**
  ```bash
  rio detect --json
  rio detect --source files --dir . --json
  ```
- **Generate runnable test cases as named OpenAPI examples**
  ```bash
  rio generate --file api.yaml --json
  rio generate --file api.yaml --operation getUser --output api.rio.yaml --json
  ```
- **Run multi-step workflows across projects** (format: `references/workflow-format.md`)
  ```bash
  rio workflow list --json
  rio workflow run user-lifecycle --var username=demo --json
  rio workflow run ./flows/smoke.yaml --json
  rio workflow new smoke --project ./api --operation getUser
  ```
  `run` exits 1 when a step fails and still prints the full result. `--dir` picks another workflows directory.
- **Inspect configured AI agent harnesses**
  ```bash
  rio agents list --json
  rio agents check --json
  ```
- **Inspect or manage installed rio skills**
  ```bash
  rio skills status --json
  rio skills install --dry-run --json
  rio skills uninstall --dry-run --json
  ```

## Operation Selection, Examples, and Overrides

1. **Operation selection**: pass `<document>` (path to an OpenAPI file) and `<operation>` as either its `operationId` (`getUser`) or `"METHOD /path"` matching the document's path template (`"GET /users/{userId}"`).
2. **Named examples**: entries under OpenAPI's `examples` map on parameters and request body media types that share a name form one test case. Select one with `--example <name>`.
3. **Override precedence**: CLI overrides (`--server`, `--param`, `--header`, `--body`) win over the selected `--example`, which wins over document defaults (`example`, first named example, or schema `default`). Undeclared `--param` names are appended as query parameters.
4. **Document ownership**: `rio` writes only to documents marked with top-level `x-rio-owned: true` (`rio create`, `rio generate`, `rio convert`). It never modifies user-owned API contracts; when saving generated or TUI test cases for a non-owned document, `rio` writes to a companion file next to it (`api.yaml` → `api.rio.yaml`).

See `references/spec-format.md` for document structure, resolution rules, and ownership details.

## MCP tools

When the `rio` MCP server is registered (`claude mcp add rio -- rio mcp`, Codex `[mcp_servers.rio] command = "rio" args = ["mcp"]`, OpenCode `"mcp": {"rio": {"type": "local", "command": ["rio", "mcp"]}}`), prefer its tools (`mcp__rio__list_environments`, `list_operations`, `get_operation`, `send_operation`, `get_last_response`, `save_case`, `list_workflows`, `run_workflow`) over the CLI: they return structured results and keep the session alive on errors. `get_operation` and `send_operation` expand `{{var}}` from the active environment (or `environment`) and apply edits saved in the TUI (`use_saved_edits: false` to skip them). Secret values appear as `***`; if a call reports unknown variables, ask the user to add them in the TUI rather than guessing values. Sends are limited to the document's servers; if a send fails with a host error, ask the user to restart the server with `--allow-host` or set `mcp.allowed_hosts`.

`list_workflows` shows the user's workflows and `run_workflow` (`name`, optional `vars`) runs one, sending its requests in order. A failed step is reported in the result (`status: failed`, `error_kind`), and later steps are skipped unless it has `continue_on_failure`. Steps may use projects outside the served directory. Every step and redirect passes the same host check, with servers filled from the step's environment only (`vars` cannot add a host); a server override saved in the TUI is allowed when the step applies saved edits. Workflows cannot be created or edited over MCP.

## Guidelines for Agents

1. Always pass `--json` when parsing command output programmatically.
2. Never launch plain `rio` without a subcommand in a TTY unless the user asked for the interactive TUI.
3. Keep all requests and test cases in OpenAPI format (see `references/spec-format.md`), and never ask `rio` to mutate a document that does not have `x-rio-owned: true`.
4. Avoid hitting external production endpoints unless explicitly requested by the user.
