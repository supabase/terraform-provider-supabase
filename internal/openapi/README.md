# Management API client generation

This directory holds everything that produces the generated Management API
client in [`internal/gen/api`](../gen/api).

Nothing under `internal/gen` is edited by hand. Change an input here and
regenerate.

## How it works

```
v1-openapi.yaml ──► go tool oapi-codegen  (overlay.yaml, types.cfg.yaml, client.cfg.yaml)
                                │
                                ▼
             ../gen/api/types.gen.go, ../gen/api/client.gen.go
```

- **The OpenAPI document** the Management API publishes about itself at
  `https://api.supabase.com/api/v1-yaml`. It is committed here as
  `v1-openapi.yaml` so that generation needs no network and gives the same
  result from any checkout.
- **An [OpenAPI Overlay](https://github.com/OAI/Overlay-Specification)**,
  `overlay.yaml`, patches the document before generation. Most actions were
  ported from the supabase/cli repository, where they made the same document
  usable by oapi-codegen. They fix shapes the generator can't turn into usable
  Go. The last two keep the `reveal` and `enabled` query parameters boolean:
  upstream documents them as "boolean strings" (`true`, `1`, `yes`, ...), which
  would generate as `string`. A Go `bool` encodes as the same `true` or `false`
  on the wire. Every action has a `description` saying why it exists.
- **[oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) v2**
  generates `types.gen.go` (models) from `types.cfg.yaml` and `client.gen.go`
  (the client) from `client.cfg.yaml`. It is pinned in `tools/go.mod`, with
  the repository's other developer tools, and runs as
  `go tool -modfile=../../tools/go.mod oapi-codegen`, so nothing is installed
  by hand. The generated code depends on `github.com/oapi-codegen/runtime` and
  `github.com/oapi-codegen/nullable`, which are in the root `go.mod`.
- **`go generate`** runs both steps from the directives in `generate.go`, with
  this directory as the working directory. That is why the paths in the config
  files are relative to it.

| File | Role |
|---|---|
| `v1-openapi.yaml` | Committed snapshot of `https://api.supabase.com/api/v1-yaml`. |
| `overlay.yaml` | OpenAPI Overlay applied to the snapshot before generation. |
| `types.cfg.yaml`, `client.cfg.yaml` | oapi-codegen configuration for the models and the client. |
| `generate.go` | The `go:generate` directives. |

The Management API also publishes a v2 document at `/api/v2-yaml`. It isn't
generated yet: the provider doesn't use any v2 endpoint, and the current v2
document uses OpenAPI 3.1 type arrays (`type: [string, 'null']`) while
declaring `openapi: 3.0.0`, which oapi-codegen rejects.

## Using the generated client

- Import `github.com/supabase/terraform-provider-supabase/internal/gen/api`.
  The package name is `api`.
- `provider.go` builds the single `*api.ClientWithResponses` with the retrying
  HTTP client from `internal/client` and the request editors that add the
  bearer token and user agent. Resources and data sources get it from the
  embedded `framework` structs with `Client()`.
- Method names come from operation ids: `v1-list-all-projects` becomes
  `V1ListAllProjectsWithResponse`. Operations with non-JSON bodies (eszip,
  multipart) also get a `...WithBodyWithResponse` variant that takes a content
  type and an `io.Reader`.
- Each operation has companion types: `api.<Op>Params` for query parameters,
  the named body schema (for example `api.CreateBranchBody`) for the body, and
  `api.<Op>Response` for the result, with `StatusCode()`, the raw `Body`, and
  typed `JSON200`, `JSON4xx` and so on.
- Schema names become Go type names with underscores removed. Upstream names
  response schemas with an `_Output` suffix, so `SecretResponse_Output` is
  `api.SecretResponseOutput`.
- Enum constants are always `<Type><Value>`, for example
  `api.V1ProjectWithDatabaseResponseOutputStatusACTIVEHEALTHY`. This is the
  `always-prefix-enum-values` setting: a constant's name depends only on its
  own type and value, never on what other enums contain.
- Nullable fields are `nullable.Nullable[T]`. See `NullableToString` in
  `internal/provider/utils.go` for the Terraform mapping.
- To find a method, run `go doc ./internal/gen/api ClientWithResponses | grep -i <keyword>`.
  To find a type, search `types.gen.go` for the JSON field name.

## Regenerating

```sh
go generate ./internal/openapi/...
```

This reads only the committed snapshot. CI's `generate` job runs
`go generate ./...` and fails if the result differs from what is committed.
That also catches an oapi-codegen bump that wasn't followed by regeneration.

## Refreshing the snapshot

Refresh in its own pull request, not as part of a feature or fix, so the
upstream change can be reviewed on its own.

```sh
make update-api-spec                                              # production
make update-api-spec SUPABASE_API_URL=https://api.supabase.green  # staging
make update-api-spec SUPABASE_API_URL=http://127.0.0.1:8080       # a locally running API
make update-api-spec API_SPEC_V1=file:///path/to/v1.yaml          # a file on disk
```

The target downloads the document and regenerates the client. Then run
`make check`, commit the snapshot and the generated code together, and run the
live acceptance tests for every resource whose types changed.

Read the snapshot diff: it is the upstream API change, and the generated diff
follows from it. A renamed schema or a changed field type shows up as a
compile error in `internal/provider`. A field added to a request body doesn't
show up at all, so check that every new request field is a pointer or
`nullable` with `omitempty`. A field that isn't would be sent with its zero
value on every update.

## Changing the overlay

Change the overlay only when the generator can't use an upstream shape (the
package doesn't compile, or a type is unusable), or to pin a parameter type
the provider depends on. Prefer changing provider code when the upstream
change is a real API change.

An action is a `target` (a JSONPath into the document) with either `update`
(merged into every match) or `remove: true`, plus a `description`.

oapi-codegen applies the overlay in strict mode: an action whose target matches
nothing fails generation with `selector "..." did not match any targets`. So
every action in the committed file is known to match, and an action that
upstream no longer needs fails the next refresh. Delete it then.

The filter expressions (`[?(@.name=='reveal')]`) use the legacy JSONPath
dialect. Switching to RFC 9535 (`x-speakeasy-jsonpath: rfc9535`) would mean
checking every target again.

## Bumping the generator

```sh
cd tools && go get -tool github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@vX.Y.Z && cd ..
go generate ./internal/openapi/...
make check
```

A new generator version can rename generated identifiers, so review the
generated diff. Dependabot updates the tools in `tools/go.mod`, so it can open
this bump on its own. That pull request fails CI's `generate` job until someone
regenerates on its branch and commits the result.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `selector "..." did not match any targets` | An overlay action is stale. Delete it, or fix its target. |
| `unhandled Schema type: &[string null]` | The document uses an OpenAPI 3.1 type array. Report it upstream, or rewrite it in the overlay. |
| `X redeclared` in `types.gen.go` | Two JSON names map to one Go name, such as `connectionString` and `connection_string`. Remove one with an overlay action. |
| `invalid recursive type ...Params...` | A query parameter is an `anyOf` union. Replace it with a concrete schema in the overlay, as done for `services`. |
| `undefined: api.Something` in `internal/provider` after a refresh | Upstream renamed a schema. Rename the uses in provider code. |
