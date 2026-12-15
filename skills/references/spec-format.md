# rio OpenAPI Document Format

OpenAPI (3.x and Swagger 2.0, YAML or JSON) is the only request and contract format `rio` reads, writes, and generates.

## Minimal rio-Owned Document

```yaml
openapi: "3.1.0"
info:
  title: Users API
  version: "1.0.0"
x-rio-owned: true
servers:
  - url: http://localhost:8080
paths:
  /users/{userId}:
    get:
      operationId: getUser
      summary: Fetch one user
      parameters:
        - name: userId
          in: path
          required: true
          example: "42"
          examples:
            admin:
              value: "1"
        - name: X-Request-ID
          in: header
          required: false
          example: example-request
      responses:
        "200":
          description: OK
  /users:
    post:
      operationId: createUser
      summary: Create a user
      requestBody:
        required: true
        content:
          application/json:
            example:
              name: Ada Lovelace
              email: ada@example.com
            examples:
              admin:
                value:
                  name: Grace Hopper
                  email: grace@example.com
                  role: admin
      responses:
        "201":
          description: Created
```

## Operation Selection

`rio send <document> <operation>` selects a single operation in `<document>` by:

- `operationId` — e.g. `getUser` or `createUser`
- `"METHOD /path"` — HTTP method and exact path template from the document, e.g. `"GET /users/{userId}"`

Run `rio list --json` to discover documents, `operationId` values, methods, paths, and named examples in the working directory.

## Named Examples

A named example is a key inside OpenAPI's `examples` map on a parameter or on a request body media type. All parameter and body entries sharing the same key form one named test case:

```bash
rio send api.yaml getUser --example admin --json
rio send api.yaml createUser --example admin --json
```

## Request Resolution and Overrides

When resolving an operation into an HTTP request, `rio` applies values in this order (highest precedence first):

1. **CLI overrides**:
   - `--server <url>` replaces the base server URL.
   - `--param name=value` (repeatable) sets a declared path, query, header, or cookie parameter; undeclared names are added as query parameters.
   - `--header 'Name: value'` (repeatable) sets or adds a request header.
   - `--body <json-or-text>` replaces the request body.
2. **Named example** (`--example <name>`): uses `examples.<name>.value` on any parameter or request body media type that defines it.
3. **Document defaults**: the operation's first absolute server URL, each parameter's `example` (or its first named example, or schema `default`), and the request body's `example` (or first named example).

## Document Ownership (`x-rio-owned`)

`rio` writes only to OpenAPI documents with `x-rio-owned: true` at the top level:

- `rio create`, `rio generate`, and `rio convert` mark documents they create with `x-rio-owned: true`.
- `rio` never modifies user-owned OpenAPI contracts that lack `x-rio-owned: true`.
- When `rio generate` or the TUI saves test cases for a non-owned contract, it writes them to a companion rio-owned document beside the original (for example, `api.yaml` → `api.rio.yaml`).
