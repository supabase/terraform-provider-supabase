default: help

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-15s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Maximum number of tests to run at once. Override it with, for example, make testacc PARALLEL=3.
PARALLEL ?= 8

.PHONY: build
build: ## Build the provider
	go build .

.PHONY: install
install: ## Install the provider into your Go bin directory, for Terraform dev_overrides
	go install .

# TESTARGS is left unquoted so it can hold several flags, and so an empty
# TESTARGS doesn't become an empty argument that stops go test reading the
# flags after it, such as -timeout. Quote a -run pattern containing | inside
# TESTARGS so the shell doesn't read it as a pipe, for example:
#   make testacc TESTARGS='-run="TestAccBranchResource_|TestAccApiKeyResource_"'
.PHONY: test
test: ## Run all non-integration tests verbosely (set PARALLEL to change how many run at once, default 8)
	TF_ACC= go test ./... -count=1 -v -parallel $(PARALLEL) $(TESTARGS)
.PHONY: testacc
testacc: ## Run all provider integration tests verbosely (set PARALLEL to change how many run at once, default 8)
	TF_ACC=1 go test ./internal/provider/... -v -parallel $(PARALLEL) $(TESTARGS) -timeout 120m

# Unlike the other test targets, this talks to the real Management API and
# permanently deletes projects whose names start with "acc-test". The
# -sweep flag needs a value, and "all" is a placeholder because the API is global.
.PHONY: sweep
sweep: ## Delete leftover acceptance test resources from your account (needs SUPABASE_ACCESS_TOKEN)
	@test -n "$$SUPABASE_ACCESS_TOKEN" || (echo "SUPABASE_ACCESS_TOKEN is required, for example: SUPABASE_ACCESS_TOKEN=... make sweep"; exit 1)
	@echo "WARNING: this is destructive. It permanently deletes projects named acc-test* from the account for this access token."
	go test ./internal/provider -v -sweep=all $(SWEEPARGS) -timeout 60m

.PHONY: lint
lint: ## Run golangci-lint
	golangci-lint run

.PHONY: check
check: lint test generate ## Run everything to do before opening a pull request

.PHONY: generate-docs
generate-docs: ## Run go generate: the docs in docs/, the registry and the API client in internal/gen/api
	@go generate ./...

.PHONY: register
register: ## Regenerate the registry of resources, data sources, ephemeral resources and functions (internal/provider/registry_gen.go)
	go generate -run registry .

.PHONY: generate
generate: generate-docs ## Regenerate the docs, the registry and the API client

# Where update-api-spec downloads the Management API OpenAPI document from. Override
# SUPABASE_API_URL for staging or a locally running API, or API_SPEC_V1 for a file on disk:
#   make update-api-spec SUPABASE_API_URL=https://api.supabase.green
#   make update-api-spec API_SPEC_V1=file:///path/to/v1.yaml
SUPABASE_API_URL ?= https://api.supabase.com
API_SPEC_V1 ?= $(SUPABASE_API_URL)/api/v1-yaml

.PHONY: update-api-spec
update-api-spec: ## Refresh the Management API OpenAPI snapshot and regenerate the API client (internal/gen/api)
	curl -fsSL "$(API_SPEC_V1)" -o internal/openapi/v1-openapi.yaml.tmp || { rm -f internal/openapi/v1-openapi.yaml.tmp; exit 1; }
	mv internal/openapi/v1-openapi.yaml.tmp internal/openapi/v1-openapi.yaml
	go generate ./internal/openapi/...

.PHONY: changelog
changelog: ## Add a changelog entry for the current change (interactive)
	@go tool -modfile=tools/go.mod changie new

.PHONY: changelog-release
changelog-release: ## Fold unreleased entries into CHANGELOG.md, VERSION=<x.y.z|major|minor|patch>
	@test -n "$(VERSION)" || (echo "VERSION is required, for example: make changelog-release VERSION=1.2.3"; exit 1)
	@go tool -modfile=tools/go.mod changie batch $(VERSION)
	@go tool -modfile=tools/go.mod changie merge
