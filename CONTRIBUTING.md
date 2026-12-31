# Contributing to the Supabase Terraform provider

Thanks for your interest in contributing! This guide takes you from your first clone to a merged pull request, whether you're fixing a typo, chasing down a bug or adding support for a new resource.

If anything here is unclear or out of date, please let the maintainers know. A fix to this guide is just as welcome as a fix to the code.

## Table of contents

- [Contributing to the Supabase Terraform provider](#contributing-to-the-supabase-terraform-provider)
  - [Table of contents](#table-of-contents)
  - [Your first contribution](#your-first-contribution)
  - [Setting up](#setting-up)
    - [Go version policy](#go-version-policy)
  - [Working on the provider](#working-on-the-provider)
    - [Building and testing](#building-and-testing)
    - [Trying your build with Terraform](#trying-your-build-with-terraform)
    - [Cleaning up test resources with sweepers](#cleaning-up-test-resources-with-sweepers)
  - [Adding a resource or data source](#adding-a-resource-or-data-source)
  - [Updating the docs](#updating-the-docs)
  - [Review](#review)
    - [Working through review](#working-through-review)
  - [Commit guidelines](#commit-guidelines)
  - [Where to ask](#where-to-ask)
  - [License](#license)
  - [Changelog](#changelog)

## Your first contribution

Most contributions start with an issue. Search the [existing issues](https://github.com/supabase/terraform-provider-supabase/issues) first, since someone may already be working on the same thing, and if nothing matches, open a new one that describes the bug or the feature. Mention that you'd like to work on it, so a maintainer can help you agree on an approach before you put time in. Small fixes like typos don't need an issue, and you can go straight to a pull request.

Once you know what you're building, fork the repository and clone your fork:

```shell
git clone https://github.com/<your-github-username>/terraform-provider-supabase.git
cd terraform-provider-supabase
```

Create a branch, make your change, and add or update tests that show it works. Before you push, run the same checks that CI runs:

```shell
make check
```

This lints the code, runs every test and regenerates the docs. If it changes anything in `docs/`, commit those changes along with your own.

Then push your branch and open a pull request. Give it a title in the [commit format](#commit-guidelines), link the issue in the description, and explain what changed and why. From there, a maintainer reviews it, and [Review](#review) explains what to expect.

Everyone taking part in this project follows the [Supabase code of conduct](https://github.com/supabase/.github/blob/main/CODE_OF_CONDUCT.md).

## Setting up

To work on the provider, you need the [Go](https://go.dev/doc/install) version pinned in [`.go-version`](.go-version). [Go version policy](#go-version-policy) explains how that version is chosen.

You also need a few other tools:

- [make](https://www.gnu.org/software/make/) runs the common tasks. It comes with the Xcode command line tools on macOS, and with `build-essential` or your distribution's equivalent on Linux.
- [Terraform](https://developer.hashicorp.com/terraform/install) generates the docs and lets you try your build by hand.
- [golangci-lint](https://golangci-lint.run/welcome/install/) v2 lints the code.

Use the latest releases of Terraform and golangci-lint, because CI uses them too, and older versions can produce slightly different results.

To see every task the Makefile offers, run `make` without any arguments.

### Go version policy

This provider is built with the Go version pinned in `.go-version`, which trails the latest Go release by one major version (the `y` in Go's `x.y.z`).
When a new Go major release ships, we move to the previous one; for example, when 1.28 is released we move to 1.27.
Within the pinned series we adopt patch releases as they are released.

Currently, this means that Go **1.26** is the supported version for developing and building this project.

The `go` directive in `go.mod` is only the minimum language version and may be lower than the pinned version.

## Working on the provider

The provider is built on the [Terraform Plugin Framework](https://developer.hashicorp.com/terraform/plugin/framework). Each resource calls the [Supabase Management API](https://supabase.com/docs/reference/api/introduction) through the generated Go client in [`github.com/supabase/cli/pkg/api`](https://pkg.go.dev/github.com/supabase/cli/pkg/api), so a resource can only use the endpoints that client exposes. If you're planning a feature, check that the endpoint you need is there before you start, and mention it in your issue if it isn't.

Most of your work happens in `internal/provider/`, where each resource lives in its own file, such as `apikey_resource.go`, with its tests next to it in `apikey_resource_test.go`. The Terraform snippets in `examples/` appear in the docs, and many tests use them as their configuration too. The [examples README](examples/README.md) explains how that works.

### Building and testing

Four commands cover most of what a change needs. `make build` builds the provider, `make test` runs the unit test suite, `make testacc` runs the live integration tests, and `make lint` checks the code against the rules in [`.golangci.yml`](.golangci.yml):

```shell
make build
make test
make testacc
make lint
```

There are two kinds of tests. _Unit tests_ check the code directly (run with `make test`), so they need no Supabase account or network. _Acceptance tests_ run Terraform against the live Management API (run with `make testacc`), and they create and delete real projects in a Supabase organization. To run them, set `SUPABASE_ACCESS_TOKEN` to an access token and `ORGANIZATION_ID` to the organization's slug, which is in your dashboard URL. Without `ORGANIZATION_ID`, they're skipped, so `make testacc` on its own never changes anything real. `make testacc` runs the tests verbosely and several at a time. Some older acceptance tests still run offline against [gock](https://github.com/h2non/gock) mocks; we're phasing those out.

The Terraform testing framework also skips acceptance tests unless the `TF_ACC` environment variable is set, so if you run `go test` yourself, set `TF_ACC=1` too, because otherwise `go test` still reports success while skipping those tests.

While you work, you can run only the tests you care about by passing extra flags through `TESTARGS`. For example, to run the API key resource tests with verbose output, run the following command:

```shell
make testacc TESTARGS="-run TestAccApiKeyResource"
```

### Trying your build with Terraform

Tests cover most changes, but sometimes you want to see your build handle a real configuration. Terraform's _development overrides_ point Terraform at the binary you built, instead of the release in the Terraform Registry.

To install your build into your Go bin directory, run the following command:

```shell
make install
```

Go puts the binary in `$(go env GOPATH)/bin`, or in `$(go env GOBIN)` if you've set it.

Next, create a file named `dev.tfrc` outside the repository with the following content:

```hcl
provider_installation {
  dev_overrides {
    "supabase/supabase" = "<go-bin-directory>"
  }
  direct {}
}
```

Replace the following:

- `<go-bin-directory>`: the absolute path of your Go bin directory, such as `/home/you/go/bin`.

To run Terraform with your build, run the following command from a directory with your configuration:

```shell
TF_CLI_CONFIG_FILE=/path/to/dev.tfrc terraform plan
```

Setting `TF_CLI_CONFIG_FILE` on the command itself, rather than exporting it, means the override applies only to that run, and your other Terraform work keeps using the published provider.

You can skip `terraform init` while the override is active. Terraform prints a warning that provider development overrides are in effect, which tells you it's using your build. After each code change, run `make install` again.

Your build talks to the real Management API with your access token, so `terraform apply` changes real projects. A dedicated test project is the safest place to experiment.

### Cleaning up test resources with sweepers

If you try your build against the real Management API, a failed run can leave projects behind. A _sweeper_ deletes them. It lists the resources in your account and deletes the ones that match a naming rule, by running the same `Delete` method that `terraform destroy` uses.

Sweepers are the one thing in this repository that talks to the real API. They're destructive and can't be undone, so check which account your access token belongs to before you run one.

Name the projects you create for testing so that they start with `acc-test-`, such as `acc-test-my-change`. The project sweeper deletes only projects with that prefix, so it leaves your other projects alone. It also skips projects that are already removed.

To run the sweepers, run the following command:

```shell
SUPABASE_ACCESS_TOKEN=<access-token> make sweep
```

To delete only the projects from one test run, set `ACC_TEST_RUN_ID`. Tests then name their projects `acc-test-<run ID>-<random>`, and the sweeper deletes only projects that start with `acc-test-<run ID>-`. CI sets it to the GitHub run ID and attempt number, so each run cleans up after itself without touching other runs' projects.

```shell
ACC_TEST_RUN_ID=my-run SUPABASE_ACCESS_TOKEN=<access-token> make sweep
```

The sweeper prints the name and ID of each project as it deletes it. If a delete fails, the sweeper reports the failure and carries on with the remaining projects. To run a single sweeper, pass `-sweep-run` through `SWEEPARGS`:

```shell
SUPABASE_ACCESS_TOKEN=<access-token> SWEEPARGS="-sweep-run=supabase_project" make sweep
```

By default, sweepers use `https://api.supabase.com`. To use a different API endpoint, set `SUPABASE_API_ENDPOINT`.

## Adding a resource or data source

A new resource touches a handful of places, and the easiest way to start is to copy an existing one. [`third_party_auth_resource.go`](internal/provider/third_party_auth_resource.go) is a good model, because it follows the patterns reviewers look for.

Start with the resource itself in `internal/provider/<name>_resource.go`, or `<name>_data_source.go` for a data source. It holds the schema, the CRUD methods and, for resources, `ImportState`. Give the resource and each attribute a `MarkdownDescription`, because that's the text users read in the docs.

Then run `make register`. It finds every top-level `NewX()` constructor that returns a `resource.Resource`, `datasource.DataSource`, `ephemeral.EphemeralResource` or `function.Function` and adds it to the generated `internal/provider/registry_gen.go`, so Terraform knows it exists. Commit the result. `make generate` runs it for you too.

Add an example in `examples/resources/supabase_<name>/resource.tf`, with an `import.sh` next to it that shows the import ID in the same style as the other resources. A data source gets `examples/data-sources/supabase_<name>/data-source.tf` instead. Embed the example in [`examples/examples.go`](examples/examples.go) and use it as the configuration in at least one test, so a broken example fails the tests before it reaches the docs.

Write the tests in `<name>_resource_test.go`, with their Terraform configurations in `internal/provider/test-fixtures/`. Acceptance tests run against the live Management API. Anything that isn't an integration test, such as a validator, import ID parsing or how the resource handles an API response, gets a plain Go unit test that calls the code directly. [`third_party_auth_resource_test.go`](internal/provider/third_party_auth_resource_test.go) shows both kinds. We're actively phasing out gock, so don't add new gock mocks or copy the remaining gock tests. If you change a resource that's still tested with gock, cover your change with a unit test or a live acceptance test instead. Shared fixture IDs live in [`constants_test.go`](internal/provider/constants_test.go). Finally, regenerate the docs as described in the next section.

## Updating the docs

The pages in `docs/resources/`, `docs/data-sources/` and `docs/guides/` are generated by [tfplugindocs](https://github.com/hashicorp/terraform-plugin-docs) from the `MarkdownDescription` fields in the code and the files in `examples/`, except the guides, which come from templates in `templates/guides/`. To change what a page says, change the description or the example, then regenerate the docs. To regenerate them, run the following command:

```shell
make generate
```

This rewrites the docs pages, and you commit the results with your change. CI checks that the committed docs match the code, so an edit made by hand to a generated page will fail a check.

When a page needs a section the generator can't produce, such as notes on how a resource behaves, add a template to `templates/`, the way [`edge_function_secrets.md.tmpl`](templates/resources/edge_function_secrets.md.tmpl) does. Use a template only when the description, the example and `import.sh` can't express what you need.

## Review

Every pull request is reviewed by the project maintainers or the wider Supabase SDK group, and needs an approval from one of them before it merges. You don't need to tag anyone, because GitHub requests reviewers automatically from [`CODEOWNERS`](.github/CODEOWNERS).

CodeRabbit also reviews each pull request automatically once it's out of draft. Its findings are often useful but not always right, so reply to each one, either with a fix or with a short note on why it doesn't apply. Maintainers read those threads during review.

If this is your first contribution to the repository, GitHub may wait for a maintainer to approve your CI run before it starts. That's a standard GitHub safeguard for new contributors.

If your pull request comes from a fork, the live acceptance tests don't run when you push, because they need credentials that forks can't use. They run once a maintainer has approved the pull request and added it to the merge queue, and it merges only if they pass. The other checks, including the unit tests, run on each push.

If you'd like feedback on an approach before you finish, open a draft pull request and say what you're unsure about.

Most review comments come back to the same few patterns, such as how a resource handles a 404 or formats its import ID. [AGENTS.md](AGENTS.md) collects them for coding agents, and its [resource patterns](AGENTS.md#resource-patterns), [errors](AGENTS.md#errors) and [tests](AGENTS.md#tests) sections are just as useful to skim before you ask for review.

If you spot something else worth improving along the way, it's very welcome as its own pull request. Smaller pull requests are quicker to review.

### Working through review

Nobody expects a pull request to be perfect on the first pass. Most review comments are questions or suggestions, and reviewers mark the optional ones as a nit, so you're free to take those or leave them.

If you disagree with a comment or aren't sure what it means, reply and say so. Maintainers are happy to talk it through, and sometimes they're the ones who missed something.

When you push changes, add them as new commits rather than force-pushing, so reviewers can see what changed. Pull requests are squash merged, so the extra commits don't end up on `main`.

Please leave **Allow edits by maintainers** checked. It lets a maintainer tidy up the last few details when a release is close, and the work stays credited to you.

If you haven't heard back for a while, a comment on the pull request is a welcome nudge. A quiet review usually means maintainers are busy, never that your contribution isn't wanted.

## Commit guidelines

This repository uses [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/), in the format `type(scope): description`. The scope is usually the resource or area you changed, and a `!` after the scope marks a breaking change.

Pull requests are squash merged, so the pull request title becomes the commit on `main`. For a pull request with a single commit, GitHub uses that commit's message instead, so it's easiest to make both follow the format.

| Good                                                       | Avoid                  |
| ---------------------------------------------------------- | ---------------------- |
| `fix(apikey): include description when creating keys`      | `Fixed the apikey bug` |
| `feat(branch): support declaration of persistent branches` | `updates`              |
| `feat(project)!: replace instance_size values`             | `fix stuff`            |

## Where to ask

If you're stuck or unsure about an approach, ask in your issue or pull request. Maintainers are happy to help at any stage.

If you've found a bug in Supabase itself rather than in the provider, please report it in the [Supabase repository](https://github.com/supabase/supabase/issues). For a security issue, follow the [security policy](https://github.com/supabase/terraform-provider-supabase/security/policy) instead of opening a public issue.

## License

See [LICENSE](LICENSE).

If you're ready to start, browse the [open issues](https://github.com/supabase/terraform-provider-supabase/issues) or open one for the change you have in mind. Maintainers cutting a release can follow [RELEASING.md](RELEASING.md).

## Changelog

Changelog entries are managed with [changie](https://changie.dev). Do not edit `CHANGELOG.md` directly; each pull request adds its own entry file under `.changes/unreleased/`.

After opening your pull request (you need its number), run:

```shell
make changelog
```

and choose a kind (`NOTES`, `FEATURES`, `ENHANCEMENTS` or `BUG FIXES`), write a short description, and enter the PR number. Prefix the description with the affected object where relevant, for example `resource/supabase_settings: Keep read-only storage keys out of state`. Commit the generated file with your PR.

Pull requests that need no entry (dependency bumps, CI, test-only or docs-only changes) can carry the `skip-changelog` label. A docs-only change touches only docs, examples, templates and description strings in Go, not how the provider behaves.

Maintainers fold the entries into `CHANGELOG.md` when they cut a release, as described in [RELEASING.md](RELEASING.md).
