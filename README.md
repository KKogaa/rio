# RIO

`rio` is a local HTTP client for debugging and testing APIs. It reads OpenAPI documents (OpenAPI 3.x and Swagger 2.0, YAML or JSON) and sends their operations, either from an interactive terminal UI or from scriptable subcommands.

OpenAPI is the only format `rio` reads, writes, and generates.

## Installation

```bash
go install github.com/KKogaa/rio@latest
```

Run `rio --help` to see every command, and `rio <command> --help` for its flags.

- `rio` in a terminal opens the interactive TUI.
- `rio <command>` runs non-interactively; add `--json` for machine-readable output.

## Quick start

The bundled [`examples/openapi.yaml`](examples/openapi.yaml) describes a small Users API on `http://localhost:8080` with two `GET` operations and one `POST` operation, each with named examples.

```bash
cd examples
rio list
rio send openapi.yaml listUsers
rio send openapi.yaml createUser --example admin
```

## List operations

`rio list` scans the working directory (recursively) for OpenAPI documents and prints every operation with its document, `operationId`, method, path, summary, and named examples.

```bash
rio list
rio list --json
```

## Send an operation

```bash
rio send <document> <operation> [flags]
```

- `<document>` is the path to an OpenAPI document, relative to the working directory or absolute.
- `<operation>` selects one operation in that document, either by its `operationId` (`getUser`) or by `"METHOD /path"` exactly as written in the document (`"GET /users/{userId}"`).

Without flags, `rio` builds the request from the document: the operation's first absolute server URL, each parameter's `example` (or its first named example, or its `default`), and the request body's `example`.

| Flag | Effect |
|---|---|
| `--example <name>` | Use the named example `<name>` for the parameters and the body that define it |
| `--server <url>` | Send to this base URL instead of the document's server |
| `--param name=value` | Set a path, query, header, or cookie parameter; names the operation doesn't declare are added as query parameters (repeatable) |
| `--header 'Name: value'` | Set or add a request header (repeatable) |
| `--body <json-or-text>` | Replace the request body |
| `--json` | Print the request summary and the response as JSON |
| `--fail` | Exit non-zero on an HTTP 4xx or 5xx response |
| `-v`, `--verbose` | Show verbose output |

Overrides win over the selected example, and the example wins over the document defaults.

```bash
rio send openapi.yaml getUser --param userId=7
rio send openapi.yaml "GET /users/{userId}" --example admin --server http://localhost:9090
rio send openapi.yaml createUser --body '{"name":"Alan Turing"}' --header 'X-Request-ID: demo' --json --fail
```

### Edit a request in the TUI

Press `e` (or `b` for the body) on an operation, or `n` for a new one. The editor is modal, like vim, and opens in NORMAL mode.

| Mode | Keys |
| --- | --- |
| NORMAL | the cursor stays in the focused field; see the keys below. `?` help |
| INSERT | type to edit, `tab`/`shift+tab` change field, `esc` back to NORMAL |
| Command (`:`) | `enter` runs, `esc` cancels |

| Command | Effect |
| --- | --- |
| `:w` or `ctrl+s` | Save to the rio store. The spec file is not touched. |
| `:wq`, `:x`, `ZZ` | Save to the rio store and close |
| `:q` | Close; refused while there are unsaved changes |
| `:q!`, `ZQ` | Discard and close |
| `:wspec` | Save the request as a case in the spec (a companion document for contracts rio doesn't own) and close |
| `:reset` | Reset the fields to the spec; the next `:w` removes the saved edit |
| `:e` | Edit the body in `$VISUAL` / `$EDITOR` |
| `:fmt`, `==` | Pretty-print a JSON body; on invalid JSON the cursor moves to the error |

| NORMAL keys | Effect |
| --- | --- |
| `h` `l`, `w` `b` `e`, `W` `B` `E` | Move by character, word or WORD |
| `0` `^` `$`, `f`/`t` + char | Move within the line |
| `j`/`k` | Move by line in Headers and Body, continuing into the next or previous field |
| `ctrl+j`/`ctrl+k`, `tab`/`shift+tab`, `gg`/`G` | Jump between fields; first and last field |
| `ctrl+d`/`ctrl+u` | Half a page in Headers or Body |
| `i` `a` `I` `A` `o` `O`, `enter` | Insert (`o`/`O` in Headers and Body only) |
| `x` `dd` `D` | Delete |
| `C` `cc` `S` `cw` `ciw` `ci"` | Change |
| `yy`, `p` | Copy a line, put |
| `u`, `ctrl+r` | Undo, redo (per field) |

`esc` never closes the editor; use `:q`, `:q!`, `ZZ` or `ZQ`.

In a JSON body, `enter` keeps the indent and adds a level after `{` or `[`, a closing bracket on a blank line moves back one level, and the box title shows `JSON ✓` or `JSON ✗ line:col` as you type.

In New Operation, `:w` creates the operation; `:wspec`, `:reset`, `:e` and `:fmt` are not available.

A `●` on a field means it differs from the spec.

### Named examples

A named example is an entry under OpenAPI's `examples` map, on a parameter or on a request body media type. Every entry that shares a name forms one test case:

```yaml
parameters:
  - name: userId
    in: path
    required: true
    example: "42"
    examples:
      admin:
        value: "1"
```

`rio send openapi.yaml getUser --example admin` sends `GET /users/1`.

## Workflows

A workflow runs several operations in order, possibly from different projects, and passes values from one response into later requests. Each one is a YAML file in `$XDG_DATA_HOME/rio/workflows` (override with `workflows_dir` in the config or `--dir`).

```bash
rio workflow new smoke --project ./api --operation login   # one-step file to edit
rio workflow list
rio workflow run smoke --var username=demo                 # by name
rio workflow run ./flows/smoke.yaml --json                 # or from a file
```

`run` prints one line per step, or the full result with `--json`, and exits 1 when a step fails. See the [workflow format](skills/references/workflow-format.md).

In the TUI, `w` adds the selected operation and case as a step, to a new or existing workflow, and `W` opens the workflows. On a workflow's steps, `e` edits the step as YAML (`ctrl+s` saves it only if valid), `K`/`J` reorder and `d` deletes. Saving from the TUI rewrites the file, so YAML comments are lost; press `o` to edit the whole file in `$EDITOR` instead.

## Watch and drive agent sessions from the TUI

`a` starts your agent in a detached tmux window, and rio shows that window live in place of the request and response panes. `A` lists the sessions with a preview of the selected one. Sending a request closes the workbench preview; `A` still shows the session.

| Key | Where | Effect |
| --- | --- | --- |
| `i` | preview or agents list | enter input mode |
| `enter` | focused preview (`3`) | enter input mode |
| `esc` | preview | close it |
| `enter` | agents list | jump to the tmux window |

In input mode every key goes to the agent, including `ctrl+c`, until you press `esc`. To send `esc` to the agent, choose `ctrl+<letter>` as the exit key (not `ctrl+i` or `ctrl+m`, which terminals report as tab and enter), and `esc` is then forwarded like any other key:

```json
{
  "agent_input_exit_key": "ctrl+q",
  "agent_preview_interval": 500000000,
  "agent_preview_input_interval": 100000000
}
```

The intervals are how often the preview is refreshed, in nanoseconds. The preview shows "Session ended" once the window closes.

rio resizes the agent window to fit the preview, setting `window-size manual` on that window only. Jumping to the window or quitting rio removes the setting, so the window follows your terminal again. In input mode the preview shows the agent's cursor.

Outside input mode, with the preview focused (`3`) or in the agents list, `pgup`/`pgdn` page through the window's history (`ctrl+u`/`ctrl+d` too); the focused preview also scrolls by line with `j`/`k`. The view stays put while the agent writes, and `G` or `end` returns to live output. Agents that draw full screen on the terminal's alternate screen leave no history to scroll.

## Use rio from an AI agent (MCP)

`rio mcp [document]` runs a stdio [MCP](https://modelcontextprotocol.io) server named `rio`, so an agent can list, preview, send and save operations without shelling out. It serves the documents under `--dir` (default: `specs_dir` from the config), or only `[document]` and its `.rio.yaml` companion when one is given.

Register it with your agent:

```bash
# Claude Code (add --scope project to write .mcp.json)
claude mcp add rio -- rio mcp
```

```toml
# Codex: ~/.codex/config.toml
[mcp_servers.rio]
command = "rio"
args = ["mcp"]
```

```json
// OpenCode: opencode.json
{ "mcp": { "rio": { "type": "local", "command": ["rio", "mcp"] } } }
```

Tools: `list_environments` (names, active one and variables, secret values shown as `***`), `list_operations`, `get_operation` (preview, nothing is sent), `send_operation` (operationId or `METHOD /path`, with example, param, header and body overrides), `get_last_response` and `save_case` (writes to a rio-owned document, or to the `<name>.rio.yaml` companion; the contract is never edited), plus `list_workflows` and `run_workflow` (runs a saved workflow by name; the host check below applies to every step and redirect, and a saved server override also counts as an allowed host there). `document` is required in directory mode and must be inside the served directory.

`get_operation` and `send_operation` fill `{{var}}` from the environments made in the TUI for the served directory: the active one, or the one named by `environment`. Unknown variables fail the call and nothing is sent. Secret values are shown as `***` in previews, echoed requests, responses and errors (values shorter than `min_scrubbed_secret_len` are not searched for in responses). Request edits and server overrides saved in the TUI apply too; pass `use_saved_edits: false` to ignore them.

Requests are only sent to the hosts of the document's servers (templated servers are filled from the environment first), and `save_case` only accepts a `server` on those hosts. To send elsewhere, start the server with `--allow-host <host>` (repeatable; `host` or `host:port`) or set `mcp.allowed_hosts` in the rio config. Response bodies are cut at `mcp.max_body_bytes` (default 65536) and flagged with `body_truncated`. Tool failures (unknown operation, missing parameter, transport error) are returned as MCP tool errors and the server keeps running. Stdout carries only MCP frames; logs go to stderr.

## Create a document

`rio create` scaffolds a new rio-owned OpenAPI document, or adds an operation to an existing one.

```bash
rio create --output api.yaml --requestName "Health Check" --method GET --url http://localhost:8080/health
rio create api.yaml --requestName "Create Item" --method POST --url http://localhost:8080/items
```

The `--url` origin becomes the document's server; its path becomes the operation path.

### Documents rio owns

`rio` writes only to documents marked with `x-rio-owned: true` at the top level: the documents `rio create` scaffolds and the outputs of `rio generate` and `rio convert`. It never modifies your own API contracts. When `rio generate` or the TUI saves test cases for an operation in a document rio doesn't own, they go to a companion rio-owned document next to it (`api.yaml` → `api.rio.yaml`).

## Other commands

- `rio detect` finds API contracts (OpenAPI files, live docs URLs, or source routes).
- `rio generate` writes runnable test cases as named OpenAPI examples through an AI coding agent harness.
- `rio agents list` and `rio agents check` show the configured agent harnesses.
- `rio skills install`, `rio skills status`, and `rio skills uninstall` manage the bundled agent skill.

## Agent harnesses

`rio generate` and `rio detect --source code` run an AI coding agent (`claude`, `codex`, `opencode`, `copilot`, `agy`, or your own) and print one `agent: ...` progress line per event to stderr; stdout, `--json` output and exit codes are unchanged. The TUI generate banner shows the latest event.

Harnesses live under `harnesses` in `config.json`. Besides `command`, `args` and `timeout`, an entry can set:

- `stream_format`: how the harness's output is parsed into events (`claude`, `codex`, `opencode`, or `lines`). Empty means `lines`: one text event per stdout line.
- `stream_args`: the arguments used when streaming. Empty means `args`.
- `resume_args`: the arguments used to resume a session; they must contain `{{session}}`, which is replaced with the session id the harness reported. Without `resume_args`, resuming fails with `sessions not supported by <harness>`.

`{{prompt}}` and `{{workdir}}` work in all three argument lists. Built-in `claude`, `codex` and `opencode` already stream and resume. If you override `command` or `args` of a built-in without also setting a stream field, rio falls back to line streaming and no resume.

```json
{
  "harnesses": {
    "my-agent": {
      "command": "my-agent",
      "args": ["--print", "{{prompt}}"],
      "resume_args": ["--print", "--continue", "{{session}}", "{{prompt}}"]
    }
  }
}
```

## Migrating from the old JSON request specs

Earlier versions of `rio` read one JSON file per request with `name`, `method`, `url`, `headers`, and `body` fields. That format is deprecated: `rio send` and `rio list` no longer run those files. Convert them into one rio-owned OpenAPI document with `rio convert`:

```bash
rio convert requests/ --output requests.yaml
rio convert get.json post.json --output api.yaml --overwrite
```

`rio convert` accepts files and directories. Old files that share a method and URL path become one operation, each file a named example of it; run `rio list` on the output to see the operations and examples it created.
