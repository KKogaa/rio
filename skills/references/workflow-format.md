# rio workflow file format

A workflow is an ordered list of steps, each calling one OpenAPI operation of any rio project (a specs directory). One file holds one workflow: `<name>.yaml`, in `$XDG_DATA_HOME/rio/workflows` (default `~/.local/share/rio/workflows`). The `workflows_dir` config key or `--dir` picks another directory, and `rio workflow run <path.yaml>` runs a file from anywhere. Unknown keys are rejected.

```yaml
name: user-lifecycle            # must equal the file name; [a-z0-9][a-z0-9_-]*
description: log in, create a user, read it
vars:                           # non-secret defaults
  username: demo
steps:
  - name: login                 # unique in the workflow
    project: ~/code/auth-api    # specs dir; relative paths start at the workflow file's dir
    document: auth.yaml         # optional when only one document has the operation
    operation: login            # operationId or "METHOD /path"
    case: valid                 # optional named example
    env: dev                    # optional; default: the project's active env; "none" = no env
    saved_edits: true           # optional; apply edits saved in the TUI (default true)
    body: {username: "{{username}}", password: "{{password}}"}
    extract:
      token: $.access_token
      session: {from: "header:Set-Cookie", secret: true}
    expect:
      status: 200               # 200, [200, 201] or "2xx" (default "2xx")
  - name: create
    project: ~/code/users-api
    operation: createUser
    headers: {Authorization: "Bearer {{token}}"}
    extract: {user_id: $.id}
    expect:
      status: 201
      body:
        - {path: $.name, equals: "{{username}}"}
        - {path: $.id, exists: true}
  - name: read
    project: ~/code/users-api
    operation: "GET /users/{id}"
    params: {id: "{{user_id}}"}
    headers: {Authorization: "Bearer {{token}}"}
    continue_on_failure: true
```

## Variables

`{{var}}` expands in the server URL, path, query, headers, body and expected values. When a name is defined more than once, the first of these wins:

1. values extracted by earlier steps
2. `--var key=value`
3. the workflow's `vars`
4. the step's project environment

A workflow `vars` value may reference environment variables. A literal value under a secret-looking key (`token`, `secret`, `key`, `password`, `auth`, `cookie`) is rejected: put secrets in a project environment.

## Overlays

`params`, `headers` and `body` are applied over the case and the saved edit. A YAML mapping or list body is sent as JSON; a string body is sent as written. **Limit:** `{{var}}` in a JSON body expands only inside strings, so an extracted number is sent as a string.

## Extract

Each entry sets a variable from the response: a body path, `header:<Name>` or `status`. Paths support `$`, `.key`, `['key']` and `[n]`. A value is treated as secret when its name looks secret or it has `secret: true`.

## Expect

`status` is a code, a list of codes or a class. Each `body` check has a `path` and exactly one of `equals` or `exists`. Values compare as JSON, so `"42"` does not equal `42`.

## Results

A step fails on a transport error, an unknown variable, a failed check or a failed extraction. The run then stops: later steps are `skipped` and send nothing. `continue_on_failure: true` lets the run go on. `rio workflow run` exits 1 when any step did not pass, after printing the full result.

Secret environment values of the projects used and secret extracted values are shown as `***`. A token in a response is masked only when an environment holds it or a step extracts it as a secret. Values shorter than `min_scrubbed_secret_len` are not searched for.

`--json` prints `workflow`, `path`, `status` (`passed` or `failed`), `passed`, `failed`, `skipped`, `duration_ms` and `steps`. Each step has `index`, `name`, `project`, `env`, `operation`, `status`, `sent`, `request`, `response`, `checks`, `extracted`, `error`, `error_kind` (`load`, `unknown_vars`, `host`, `transport`, `assertion`, `extract`) and `duration_ms`.

Like `rio send`, `rio workflow run` sends to whatever host the step resolves to. Read a workflow file you did not write before running it: it sends your environment values to the servers of the projects it names.
