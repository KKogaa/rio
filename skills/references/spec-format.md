# rio Request Spec Format

Each `rio` request spec is a JSON file with the following v0 fields:

```json
{
  "name": "Create User",
  "method": "POST",
  "url": "http://localhost:8080/users",
  "headers": {
    "Content-Type": "application/json"
  },
  "body": {
    "name": "Ada Lovelace"
  }
}
```

## Fields

| Field | Required | Type | Description |
|---|---|---|---|
| `name` | Yes | string | Unique human-readable spec name used by `rio send --name` |
| `method` | Yes | string | HTTP method (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, etc.) |
| `url` | Yes | string | Target request URL |
| `headers` | No | object | Map of HTTP header names to string values |
| `body` | No | any | JSON object, array, or string request payload (omitted on `GET`) |
