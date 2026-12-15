---
name: rio
description: Use the rio CLI to list, create, send, detect, and generate HTTP request specs with structured JSON output.
---

# rio — Scriptable HTTP Client

`rio` is a local single-binary HTTP client driven by JSON request spec files. Use its non-interactive subcommands with `--json` when scripting or testing APIs from an AI coding agent.

## Core Commands

- **List specs in the working directory**
  ```bash
  rio list --json
  ```
- **Send a request by file path or spec name**
  ```bash
  rio send ./examples/send_get_request.json --json
  rio send --name "Example Request 1" --json
  ```
- **Create a new request spec file**
  ```bash
  rio create --output req.json --requestName "Health Check" --method GET --url http://localhost:8080/health
  ```
- **Detect API contracts (OpenAPI/Swagger, live docs, or source routes)**
  ```bash
  rio detect --json
  ```
- **Generate runnable rio specs from detected contracts**
  ```bash
  rio generate --json
  ```
- **Inspect or manage installed rio skills**
  ```bash
  rio skills status --json
  rio skills install --dry-run --json
  rio skills uninstall --dry-run --json
  ```

## Guidelines for Agents

1. Always pass `--json` when parsing command output programmatically.
2. Never launch plain `rio` without a subcommand in a TTY unless the user asked for the interactive TUI.
3. Keep request specs in v0-compatible JSON format (see `references/spec-format.md`).
4. Avoid hitting external production endpoints unless explicitly requested by the user.
