# AGENTS.md

Instructions for AI coding agents working in this repository. It collects what maintainers most often ask for in pull request review. If you're contributing by hand, [CONTRIBUTING.md](CONTRIBUTING.md) is the friendlier place to start.

## Repository map

- `internal/provider/`: all provider code, one file per resource, data source, ephemeral resource or function (`<name>_resource.go`, `<name>_data_source.go`, `<name>_ephemeral_resource.go`, `<name>_function.go`) with tests alongside (`<name>_resource_test.go`).
- `internal/provider/provider.go`: provider config, the API client, and the provider entry point. `Resources()`, `DataSources()`, `EphemeralResources()` and `Functions()` return the generated `registry_gen.go` lists.
- `internal/provider/utils.go`: shared helpers (`NullableToString`, `parseProjectScopedImportID`).
- `internal/errs/`: typed errors shared across resources (`NewNotFoundErr`, `NotFound`).
- `internal/framework/`: embeddable structs. `ResourceWithConfigure` and `DataSourceWithConfigure` provide `Configure`, `Metadata`, `Client()`, `SetName()` and `SetClient()`. `WithTimeouts` holds a resource's default timeouts and provides `SetDefaultCreateTimeout()` (and the Read, Update and Delete variants), `TimeoutsBlock()` and `CreateTimeout()` (and the other getters). `ResourceWithIdentity` adds a resource identity and `ImportState` to `ResourceWithConfigure`; create resources that embed it with `NewResourceWithIdentity` and its options (see "Resource identity").
- `internal/client/`: `ExtractClient`, which the embedded structs use to pull the API client out of provider data, `NewRetryableClient`, the HTTP client with retries that every API client uses, and `ClientFunc`, which gives importers the client once it's configured.
- `internal/wait/`: waits that poll the API until an object is ready: `ProjectActive`, `BranchActive`, `ServicesActive`, and `ProjectAndServicesActive`, which waits for the project and then its services within one deadline.
- `internal/validators/`: Terraform Plugin Framework validators shared across resources and functions, such as `URL` and `Host`. Check `terraform-plugin-framework-validators` first, and add a validator here only when it has no equivalent.
- `internal/planmodifiers/`: plan modifiers shared across resources, such as `RequiresReplaceIfJSONChanged`. Check the framework's built-in modifiers (`stringplanmodifier` and others) first.
- `internal/jsonvalue/`: helpers for attributes whose values are JSON strings, such as `Equal`, which compares two documents ignoring formatting.
- `internal/provider/constants_test.go`: shared test fixtures (`testProjectRef`, `testThirdPartyAuthUUID`) and the API paths the remaining gock tests use.
- `internal/provider/provider_test.go`: provider factories for tests, `testAccPreCheck` and `offlineProviderConfig`.
- `internal/acctest/`: helpers for live tests: `RandomName` for test resource names, and `Client()`, an API client for live tests and sweepers that need to call the API directly.
- `internal/testhttp/`: helpers for unit tests that answer API requests in memory: `NewClient`, `Reply` and `Sequence`.
- `internal/provider/sweep_test.go`: the sweepers that clean up leftover test projects.
- `internal/provider/resource_test_helpers_test.go`: helpers for unit tests that call resource methods directly (`testResourceSchema`, `testObjectValue`).
- `internal/provider/test-fixtures/`: Terraform configurations for the live acceptance tests.
- `examples/`: Terraform snippets used in the docs, embedded by `examples/examples.go` for tests.
- `templates/`: optional tfplugindocs templates. Guides are `templates/guides/<name>.md.tmpl`, and their snippets are files in `examples/guides/<name>/`, embedded with `tffile`.
- `docs/`: GENERATED. Never edit by hand.

Reference implementation: `internal/provider/third_party_auth_resource.go` and its test. Read both before writing a new resource or changing CRUD logic. It doesn't have a resource identity: for a resource with one, also read `internal/provider/apikey_resource.go` and its test.

## Commands

| Task                                      | Command                                                                           |
| ----------------------------------------- | --------------------------------------------------------------------------------- |
| Everything required before finishing      | `make check`                                                                      |
| Unit tests (no `TestAcc*` tests)          | `make test`                                                                       |
| Some unit tests                           | `make test TESTARGS="-run TestResolveAPIKeyImportID"`                                  |
| Acceptance tests for one resource         | `make testacc TESTARGS="-run TestAccThirdPartyAuthResource_"` (see below)         |
| Register new constructors                 | `make register`                                                                   |
| Lint                                      | `make lint`                                                                       |
| Regenerate `docs/`                        | `make generate`                                                                   |
| Find API client methods                   | `go doc github.com/supabase/cli/pkg/api ClientWithResponses \| grep -i <keyword>` |

- `make test` sets `TF_ACC=`, so it skips every test that runs through `resource.Test` or `resource.ParallelTest` (`TestAcc*`) and still prints `ok`. That includes the offline gock and example-plan `TestAcc*` tests. `make check` runs `make test`, so it does not run them either. If you run `go test` directly, set `TF_ACC=1` to include them.
- `make testacc` sets `TF_ACC=1` and runs everything in `internal/provider`, with `-v`, `-parallel $(PARALLEL)` (default 8) and a 120 minute timeout. Without `ORGANIZATION_ID`, the live tests skip themselves and only the offline `TestAcc*` tests run. With it set, every live test runs.
- Live acceptance tests run against the Management API and create and delete real projects. They are skipped unless `ORGANIZATION_ID` is set, so don't set it unless you mean to run them. Unit tests and the remaining gock-based `TestAcc*` tests need no credentials or network.
- `make check` may modify files under `docs/`. Commit those changes. CI fails when committed docs differ from generated ones.

### Running acceptance tests for your change

When you change a resource, data source or shared helper, run the acceptance tests that cover it, in addition to `make check`:

1. Offline tests only (no credentials, no network): `make testacc TESTARGS="-run TestAccSettingsResource_"`. Use this for a resource that still has gock tests.
2. Live tests for the resource you changed: set `SUPABASE_ACCESS_TOKEN` and `ORGANIZATION_ID`, then scope the run with `-run`, for example `make testacc TESTARGS="-run TestAccThirdPartyAuthResource_"`. The `_` stops the pattern from matching other resources whose names start the same way. Use `-run="TestAccBranchResource_|TestAccApiKeyResource_"` for several, quoting the pattern so the shell doesn't read `|` as a pipe.
3. Never run `make testacc` with `ORGANIZATION_ID` set and no `-run`. It runs every live test, which takes a long time and creates many real projects. If a live run is interrupted, clean up with `make sweep`.
4. If you have no credentials, say in your summary that you ran only the offline tests, and name the live tests the maintainer should run.

## Workflow

1. Read the relevant resource file, its test, and the reference implementation.
2. Confirm every endpoint you need exists in `github.com/supabase/cli/pkg/api` (command above). If one is missing, STOP and report it. Do not hand-write HTTP calls and do not bump the client version.
3. Write or update a test that fails without your change. For bug fixes, reproduce the bug in a test first.
4. Make the change.
5. Run `make check` and fix every failure. Commit generated `docs/` changes.
6. Run the acceptance tests for the resource you changed (see "Running acceptance tests for your change"). `make check` doesn't run them.

## Scope

- Change only what the task asks for. Unrelated refactors, renames, formatting sweeps and drive-by fixes get rejected in review. Mention them in your summary instead.
- Do not touch `go.mod`/`go.sum` versions, `.github/`, `.goreleaser.yml`, `GNUmakefile` or release files unless the task is about them.
- Never edit `docs/resources/` or `docs/data-sources/` directly. Change the `MarkdownDescription` in Go, the example in `examples/`, or a template in `templates/`, then run `make generate`. Add a template only when a description, example and `import.sh` cannot express what's needed.

## Resource patterns

Follow `third_party_auth_resource.go`:

- Interface assertions at the top of the file, one per interface implemented:
  ```go
  var (
      _ resource.Resource                = &thirdPartyAuthResource{}
      _ resource.ResourceWithImportState = &thirdPartyAuthResource{}
  )
  ```
- Embed a struct from `internal/framework` instead of writing `Configure` and `Metadata`, and read the client with `r.Client()`. Resources embed `framework.ResourceWithConfigure` and data sources `framework.DataSourceWithConfigure`; both call `SetName("<name>")` in the constructor, which gives the type name `supabase_<name>`. Resources with an identity embed `framework.ResourceWithIdentity` instead (see "Resource identity").
- Put API calls in helpers (`createX`, `readX`, `deleteX`) that return an `error`. The CRUD method turns it into a diagnostic with `resp.Diagnostics.AddError("Client Error", err.Error())`.
- `readX` returns `errs.NewNotFoundErr("<kind>", id)` from `internal/errs` on 404, so callers can tell "gone" from "failed".
- `Read` handles out-of-band deletion. On 404, remove the resource from state instead of erroring or keeping old state:
  ```go
  err := readThirdPartyAuth(ctx, &data, r.client)
  if errs.NotFound(err) {
      resp.State.RemoveResource(ctx)
      return
  }
  ```
- `deleteX` treats 404 as success and returns `nil`.
- After create or update, set state from the API response or read the object back. Return an error if that fails.
- Never treat unhealthy or failed statuses as success.
- `RequiresReplace` on attributes where a change means a different object (always `project_ref`). Use `UseStateForUnknown` on computed attributes that don't change. For JSON attributes, use `planmodifiers.RequiresReplaceIfJSONChanged()` so formatting-only changes don't replace the resource.
- Use sets for unique, unordered values.
- Import IDs are `<project_ref>/<id>`. Parse with `strings.SplitN(req.ID, "/", 2)`, reject empty parts with an "Invalid Import ID" error, and document the format in `examples/resources/supabase_<name>/import.sh` matching the other resources. `ImportState` only sets the IDs; Terraform calls `Read` afterwards, which fills in the rest and reports an object that doesn't exist. A resource with an identity parses the ID in `ParseImportID` instead of writing `ImportState`.
- Don't repeat checks the config validators already make in `Create` or the request builders.
- In validators, plan modifiers and `ModifyPlan`, read configuration and plan values into the framework types (`types.String`, `types.Set`, `types.Object` and so on) and check `IsUnknown()` and `IsNull()` before using them. A value that comes from another resource is unknown at plan time, and converting an unknown value into a plain Go type (`string`, or a struct of plain fields) fails with a `Value Conversion Error`. The same goes for an unknown object inside a set or list: read the elements with `ElementsAs` into `[]types.Object` and skip the unknown and null ones. The framework rejects an unknown object first when its nested attributes are `Required`, so this only comes up when they aren't.
- Offer `timeouts` only for operations that poll (the `internal/wait` helpers), and pass the timeout into those helpers. Several waits in one operation share one deadline.
- For timeouts, embed `framework.WithTimeouts` and set a default for each polling operation in the constructor, with what it waits for: `r.SetDefaultCreateTimeout(10*time.Minute, "How long to wait for the branch database to become healthy.")`. Use `r.TimeoutsBlock(ctx)` as the schema's `timeouts` block, which documents each default, and don't restate the default in the resource's `MarkdownDescription`. Read a timeout with `r.CreateTimeout(ctx, data.Timeouts)` (and the other getters): from the plan in `Create` and `Update`, and from state in `Delete`. A getter for an operation without a default returns an error diagnostic. `supabase_branch` shows the pattern. A resource with an identity sets the defaults with options of `NewResourceWithIdentity` instead: `framework.WithCreateTimeout(10*time.Minute, "...")` and the Read, Update and Delete variants.

### Resource identity

A resource identity lets users import an object with an `identity` block instead of an import ID. It's optional, for new and existing resources: add one only when the task asks for it. `apikey_resource.go` shows the pattern:

- Embed `framework.ResourceWithIdentity` and return `framework.NewResourceWithIdentity(&xResource{}, "<name>", options...)` from the constructor. It sets the name, so don't call `SetName`. Add `resource.ResourceWithIdentity` to the interface assertions.
- Add each identity attribute with `framework.WithIdentityAttribute`. Each needs an attribute with the same name in the resource's schema. Use the few stable values that locate the object, usually `project_ref` and `id`, not values users can edit. Use `framework.WithMutableIdentity()` only if an identity attribute can change without replacing the object.
- Don't set the identity in CRUD methods. `NewResourceWithIdentity` returns a wrapper that copies it from state after `Create`, `Read` and `Update`, so those methods must leave every identity attribute in state.
- Don't write `ImportState`. With more than one identity attribute, implement `framework.CustomImporter`: `ParseImportID` turns the import ID into the identity attributes. Pass it with `framework.WithImporter`, or with `framework.WithClientImporter` if it calls the API. With a single identity attribute and no importer, the import ID is used as its value.
- An import by identity doesn't call `ParseImportID`. Checks that both kinds of import need, such as rejecting an unsafe path segment, go in `Read` or `PopulateState`.
- If an import has to fill in state that `Read` can't, implement `framework.StatePopulator` too. `PopulateState` runs after both kinds of import, once the identity attributes are in state. Assert the interface (`var _ framework.StatePopulator = &xImporter{}`), because an importer that doesn't match it is used without calling `PopulateState`.
- Add `examples/resources/supabase_<name>/import-by-identity.tf` with only the `import` block. The generated docs include it, but a custom template has to print it and `.IdentitySchemaMarkdown` itself, at the end of the Import section, as `templates/resources/apikey.md.tmpl` does.

## Errors

- Every API error names the operation, and the status and body when there is a response. Error strings start lowercase (`staticcheck` ST1005):
  ```go
  if err != nil {
      return fmt.Errorf("unable to create third-party auth integration, got error: %w", err)
  }
  if httpResp.JSON201 == nil {
      return fmt.Errorf("unable to create third-party auth integration, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
  }
  ```
- Never swallow an error. Return it, or log with `tflog` if it's genuinely non-fatal.
- In `Configure`, `ConfigValidators` and validators, collect all diagnostics before returning so users see every problem in one run.

## Code style

- Reuse and extend the shared helpers (`utils.go`, `internal/wait`) instead of writing near-copies. The `dupl` linter flags duplicated blocks over 250 tokens.
- Use the API client's typed constants (`api.ApiKeyResponseTypeLegacy`, `api.V1ServiceHealthResponseNameAuth`), not string literals.
- Don't use deprecated API fields or removed enum values.
- Prefer the standard library (`slices.Contains`, `maps`, `strings`). Keep functions small and variables scoped to where they're used.
- Comments are full sentences ending with a period (`godot` linter).

## Tests

A resource has two kinds of tests. `third_party_auth_resource_test.go` shows both.

**Acceptance tests** (`resource.Test`, `resource.ParallelTest`) check the resource end to end against the live Management API:

- Name them `TestAcc<Name>Resource_<case>`, skip them unless `ORGANIZATION_ID` is set, and use `testAccProtoV6ProviderFactoriesActual`.
- Use `resource.ParallelTest` unless the resource can't be tested in parallel; say why in a comment if not. Tests on the shared project call `t.Parallel()` themselves and use `resource.Test` (see below).
- Keep configurations in `test-fixtures/<Name>/` and pass values with `ConfigVariables`. A test that only needs a project to put its objects in uses the shared project: call `t.Parallel()`, then `testAccSharedProject` (`shared_project_test.go`), then `resource.Test` instead of `resource.ParallelTest`, and pass the ref as a variable. The helper's comment explains why. Give its objects unique names. When tests of one resource still collide in the shared project, for example because the API allows one object per URL in a project, make them take turns with a package-level `sync.Mutex` held for the whole test, as the third-party auth tests do. A test that changes project-wide state, such as the project's settings or default keys, or enabling branching, creates its own project.
- Cover create, every attribute in state, import with `ImportStateVerify`, replacement on changes that require it, and deletion outside Terraform (delete the object with `acctest.Client()` in a step's `PreConfig`, then expect a plan that creates it again).
- Import steps use `ImportStateVerify`, which compares every attribute, not a subset. List an attribute in `ImportStateVerifyIgnore` only when the API can't return it, such as a write-only secret or a local file path, and say why in a comment.
- For a resource with an identity, also check the identity with `statecheck.ExpectIdentity` and import by identity with `ImportStateKind: resource.ImportBlockWithResourceIdentity`, as `TestAccApiKeyResource_identity` does. When you add an identity to an existing resource, also test upgrading from the last release without it, as `TestAccApiKeyResource_upgradeToIdentity` does. Skip both below Terraform 1.12 with `tfversion.SkipBelow(tfversion.Version1_12_0)`.
- Functions make no API calls, so the live test rules above don't apply to them. See "Adding a function".
- The one acceptance test of a resource that doesn't call the API plans the embedded example: `Config: offlineProviderConfig + examples.<Name>ResourceConfig` with `PlanOnly: true` and `ExpectNonEmptyPlan: true`. `offlineProviderConfig` points the provider at a closed local port so the test can never reach a real API. This only works when planning makes no API calls: not for data sources, or for resources whose `ModifyPlan` reads from the API. Skip it there.

**Unit tests** cover everything that isn't an integration test: validators, plan modifiers, import ID parsing, request builders, response handling, and `Update` when it makes no API call.

- Make them plain Go tests that call the code directly and use `t.Parallel()`, usually as table tests keyed by case name. Don't start their names with `TestAcc`: that prefix is for tests that run through `resource.Test` or `resource.ParallelTest`.
- To call resource methods such as `ImportState` or `Update`, build the request with `testResourceSchema` and `testObjectValue`. Pass a nil client when the method shouldn't call the API.
- If a unit test needs HTTP, use `httptest.NewServer` with a client pointed at `server.URL`. The handler checks the method, path and body of every request and fails the test on anything unexpected, so the test catches the provider sending the wrong thing. The client retries (`retryPolicy` in `internal/client/retry.go`): GETs that get a 408, a 500, 502, 503 or 504, or a recoverable transport error are retried up to 3 times, so a handler that fails a GET is called four times, while writes that fail that way aren't retried. Any request that gets a 429 is retried for up to 2 minutes, so a handler that keeps returning 429 makes the test wait; send `Retry-After: 0` to keep retries fast. Don't combine a real server with `testing/synctest`: keep-alive connections block fake time and the test hangs. A test that needs fake time, such as one that polls until a timeout, uses `testhttp.NewClient` (`internal/testhttp`) instead: it answers requests with the same kind of handler, in memory, so the test can run inside `synctest.Test`.
- To point a resource or data source at an `httptest` server, build it with `new(XResource)` and call `r.SetClient(client)`. The embedded `client` field is unexported, so struct literals like `XResource{client: c}` don't compile. A resource that embeds `framework.WithTimeouts` gets its defaults in the constructor, so build it with `NewXResource()` instead, with a checked type assertion (`forcetypeassert`), as `newTestBranchResource` does. The constructor of a resource with an identity returns a wrapper, so asserting it to `*xResource` fails. To test the resource with its identity, assert the constructor's result to `resource.ResourceWithConfigure` and pass the client as `ProviderData` to `Configure`, as `TestApiKeyResourceRead_identity` does. Test `ParseImportID` and `PopulateState` on the importer directly.

**gock** is being actively phased out. Many resources still have offline `TestAcc*` tests that mock the API with gock; they're not examples to follow. Don't add gock mocks or copy those tests. When you change a resource that's tested with gock, cover your change with a unit test or a live acceptance test. Touch an existing gock test only as much as your change requires, or replace it with the live and unit tests above. If you do edit one: gock intercepts `http.DefaultClient` for the whole process, so those tests can't call `t.Parallel()`; it matches paths as regular expressions, so register mocks for sub-paths like `/health` before the project mock; and a failing GET mock needs `Times(4)` because of the retries. `testAccPreCheck` sets environment variables with `t.Setenv`, so a test that uses it can't call `t.Parallel()`.

Also:

- One test case per edge case handled in code: empty values, invalid input, missing fields, 404 on read, 404 on delete.
- Use the embedded example (`examples.<Name>ResourceConfig`) as the config of at least one test. New examples must be added to `examples/examples.go`.
- Add shared fixture IDs to `constants_test.go`.

## Adding a resource or data source

1. `internal/provider/<name>_resource.go` (or `_data_source.go`), modeled on the reference.
2. Run `make register` to add the constructor to `registry_gen.go`. Any top-level `NewX()` that returns `resource.Resource`, `datasource.DataSource`, `ephemeral.EphemeralResource` or `function.Function` is picked up automatically; commit the result.
3. `examples/resources/supabase_<name>/resource.tf` and `import.sh`, plus `import-by-identity.tf` if the resource has an identity (data sources: `examples/data-sources/supabase_<name>/data-source.tf`).
4. Embed the example in `examples/examples.go`.
5. `internal/provider/<name>_resource_test.go` and `test-fixtures/<Name>/`, following the test rules above.
6. `make check`, then commit the generated docs.

## Adding a function

Reference implementation: `internal/provider/build_connection_url_function.go` and its test.

1. `internal/provider/<name>_function.go`, with a `NewXFunction() function.Function` constructor. Functions don't call the API: use a data source or an ephemeral resource for that.
2. Run `make register` and commit the result.
3. `examples/functions/<name>/function.tf`, embedded in `examples/examples.go`. The docs show every `function*.tf` file in the folder. Add a template in `templates/functions/` only when the page needs titles or text for several examples; a template has to list each example itself.
4. Unit tests that call `Run` directly, and offline `TestAcc<Name>Function_<case>` tests that call the function through Terraform with known values. Planning an example whose arguments are unknown doesn't call the function, so it isn't enough on its own.
5. `make check`, then run `make testacc TESTARGS="-run TestAcc<Name>Function_"`, which needs no credentials. Commit the generated docs.

Rules for functions:

- Arguments are positional, and adding a required one after release is a breaking change. The only argument callers can leave out is the variadic one, so decide what it's for before release.
- Report a problem with one argument with `function.NewArgumentFuncError` and the argument's zero-based position.
- Never put argument values that may be secret in error messages.
- Say in the description that functions require Terraform 1.8 or later.

## Docs

- `MarkdownDescription` is user-facing docs. Write for a Terraform user who doesn't know the Management API: say where values come from in the Supabase dashboard, and give units for sizes and durations.
- A snippet in a guide is a file in `examples/guides/<name>/`, embedded in `examples/examples.go` and planned by a test in `internal/provider/guide_getting_started_test.go`. Inline a snippet only when no test covers it, and say so in a template comment.

## Commits and pull requests

- Conventional Commits: `type(scope): description`, scope is the resource or area, such as `fix(settings): keep pooler settings on import`. `!` after the scope marks a breaking change. PRs are squash merged, so the PR title becomes the commit on `main`.
- PR description: link the issue, explain what changed and why, and note anything the reviewer should check by hand.
- CodeRabbit reviews every PR automatically once it's out of draft. Address each finding with a fix or a reply explaining why it doesn't apply.

## Security

Never put tokens or real project refs in code, tests or examples. Report security problems through the [security policy](https://github.com/supabase/terraform-provider-supabase/security/policy), not in public issues or PRs.
