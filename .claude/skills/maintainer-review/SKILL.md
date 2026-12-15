---
name: maintainer-review
description: Review a pull request or the current branch of this Terraform provider as a maintainer would, against REVIEW.md and AGENTS.md. Use when asked to review a diff, branch or PR in this repo.
---

# Maintainer review

Review the change against `REVIEW.md` (the checklist) and `AGENTS.md` (the rules). Read both first. Don't restate them from memory.

## Steps

1. Check out the change. For a PR number, run `gh pr checkout <n>`. The checks below run against the checked-out branch, not against a diff alone.
2. Run `git fetch origin main`, then get the diff with `git diff origin/main...HEAD --stat` and the full diff.
3. Run the mechanical checks and report each result:
   - Forbidden paths changed: `git diff origin/main...HEAD --name-only | grep -E '^(go\.(mod|sum)|\.github/|\.goreleaser\.yml|GNUmakefile)'`
   - New gock use: `git diff origin/main...HEAD -- '*_test.go' | grep -n '^+.*gock'`
   - Changelog entry: `git diff origin/main...HEAD --name-only | grep '^\.changes/unreleased/'`. If there is none, check for the `skip-changelog` label with `gh pr view <n> --json labels`.
   - API methods exist: for each new client call, `go doc github.com/supabase/cli/pkg/api ClientWithResponses | grep -i <keyword>`.
   - Generated files in step: only if `git status --porcelain` is empty, run `make generate` (it regenerates `docs/` and `registry_gen.go`), record `git status --short`, then put the tree back with `git restore docs/ internal/provider/registry_gen.go`. Any difference means the committed generated files are stale. If the tree wasn't clean, skip this check and say so.
4. For a changed resource or data source, read the resource file and its test next to `internal/provider/third_party_auth_resource.go` and its test. Go through sections 1 and 2 of `REVIEW.md`.
5. Report findings in the format at the end of `REVIEW.md`.

## Do not

- Edit, commit or push anything. The only files this skill may change are the generated ones in step 3, and it restores them. If the user wants the findings fixed, that is a separate step.
- Run `make testacc` with `ORGANIZATION_ID` set and no `-run`. It creates many real projects. If `ORGANIZATION_ID` is set in the shell, live tests will run, so unset it for offline runs, and always pass `-timeout`.
- Treat a green `make check` as evidence about acceptance tests. It skips them.
- State that acceptance tests passed unless you ran them. Otherwise say they were not run, and name the live tests the maintainer should run.
