# REVIEW.md

How to review a pull request in this repository. It is written for human maintainers and for review tools (Claude Code, CodeRabbit, Copilot).

[AGENTS.md](AGENTS.md) holds the rules. This file doesn't repeat them: it lists what to check them against, and adds only the review checks AGENTS.md doesn't cover. If anything here duplicates or contradicts AGENTS.md, AGENTS.md wins, and the duplicate should be removed from this file.

## 1. Check the diff against AGENTS.md

Go through these sections of AGENTS.md for every changed file they apply to:

- **Scope**: unrelated changes, protected files, hand-edited `docs/`, templates.
- **Workflow**, step 2: every API method exists in `github.com/supabase/cli/pkg/api`, with no hand-written HTTP calls and no client version bump. Step 3: a test that fails without the change.
- **Resource patterns** and **Errors**: for changed resources and data sources, compared with `internal/provider/third_party_auth_resource.go`.
- **Code style**.
- **Tests**, including the gock rules.
- **Adding a resource or data source**: for new ones, every step.
- **Docs**.
- **Commits and pull requests**: title and description.
- **Security**.

Name the AGENTS.md section when you report a violation.

## 2. Checks AGENTS.md doesn't cover

- Every changed file under `docs/` matches what `make generate` produces from the PR's code. That is the test for a hand edit, not whether a source file changed in the same PR. Docs can change with no description, example or template change: after a schema change (an attribute added or removed, `Required`, `Optional`, `Computed`, `Sensitive`, `DeprecationMessage`), after a tfplugindocs upgrade, or in a PR that only commits a regeneration to fix stale docs.
- `go.sum` changes only together with `go.mod`.
- For a PR from a fork, check every change under `.github/`, as well as the code, before approving it or adding it to the merge queue. The queued run uses the PR's copy of the workflows and has access to the repository's secrets, so review is the only safeguard (#580).
- For a PR with a single commit, GitHub uses the commit message on squash merge, so it must follow the Conventional Commits format too.
- The PR adds a changie entry under `.changes/unreleased/` and does not edit `CHANGELOG.md`. The entry's kind (`NOTES`, `FEATURES`, `ENHANCEMENTS` or `BUG FIXES`) fits the change, it has the PR number, and its description says what changed for users, prefixed with the affected object where relevant (`resource/supabase_settings: ...`). Dependency bumps and CI-only, test-only or docs-only PRs may carry the `skip-changelog` label instead (see CONTRIBUTING.md, "Changelog"). A docs-only PR changes only docs, examples, templates and description strings in Go, not provider behavior. Release PRs are the exception: they fold the entries into `.changes/<version>.md` and regenerate `CHANGELOG.md`, and a follow-up PR may edit both to keep them in step with reworded release notes (see RELEASING.md).
- The resource and each of its attributes have a `MarkdownDescription`.
- Every claim about behavior in a `MarkdownDescription` or template matches the code, including after import and on update: what Terraform sends, deletes, keeps or resets, and what a flag covers. Trace each claim to the code path, and to the API or pricing page for claims about the API or plans. Descriptions that promised more than the code did, or the opposite of what it did, are the most common docs finding in review (#459, #501, #502).
- A resource's timeouts come from `framework.WithTimeouts`: each default is set with `SetDefault*Timeout`, or with the `With*Timeout` options for a resource with an identity, and the block is `TimeoutsBlock`, which starts each description with the default (``Defaults to `5m`.``). The description passed with the default says what the wait covers and what happens when it runs out. The resource's `MarkdownDescription` doesn't restate the default by hand, where it would go stale (#473, #508, #526).
- `project_ref` uses the shared description: "Reference ID of the project, for example `abcdefghijklmnopqrst`. Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`.", followed by what a change does (#508).
- A feature that needs a paid plan has a `-> **Note:**` callout in its own paragraph that names the plan and links to [Supabase pricing](https://supabase.com/pricing), without describing billing. Features that are only subject to quotas don't get one (#464).
- A change to shared code (`internal/framework/`, `internal/client/`, `internal/wait/`, `utils.go`) either keeps the existing behavior or explains the change in a comment. A new convention, such as unexported resource types, is applied to every resource or none (#462). Resource identity is the exception: it's optional, so don't report a resource for not having one (#563).
- Projects and other named objects that live tests create get their names from `acctest.RandomName`, so they start with `acc-test-` and `make sweep` can clean them up after a failed run.
- The PR description or the author's summary says whether `make check` ran, and whether the acceptance tests for the changed resource ran live or offline only. A green `make check` says nothing about acceptance tests (see AGENTS.md, "Commands").

## Reporting

Group findings as:

1. **Bugs**: wrong behavior in the change.
2. **Rule violations**: breaks AGENTS.md or section 2, with the rule named.
3. **Missing tests or docs**.
4. **Nits**: optional suggestions. Prefix each with `nit:`, as maintainers do (CONTRIBUTING.md, "Working through review"), so the author knows they can leave it.

Cite `file:line` for each finding. Don't report problems that exist in code the diff doesn't touch, except to mention them once as out of scope.
