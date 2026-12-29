// Package openapi holds the Management API OpenAPI snapshot, the overlay and
// the oapi-codegen configuration that produce internal/gen/api.
//
// Run `go generate ./internal/openapi/...` after changing any of them. The
// snapshot is refreshed with `make update-api-spec`; see README.md.
package openapi

//go:generate go tool -modfile=../../tools/go.mod oapi-codegen -config types.cfg.yaml v1-openapi.yaml
//go:generate go tool -modfile=../../tools/go.mod oapi-codegen -config client.cfg.yaml v1-openapi.yaml
