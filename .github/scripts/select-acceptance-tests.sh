#!/usr/bin/env bash
# Chooses which acceptance tests CI should run for a change.
#
# Inputs (environment):
#   BASE        Commit to diff against. Empty or unknown means "run everything".
#   EVENT_NAME  The GitHub event name, such as pull_request or push.
#
# Outputs (appended to $GITHUB_OUTPUT, or printed when it is unset):
#   acceptance  "true" when any acceptance tests should run, otherwise "false".
#   run         The regular expression to pass to "go test -run".
#
# Rules:
#   - Changes only under tools/, docs/, assets/ or templates/, or to README.md,
#     run nothing.
#   - On a pull request or merge queue entry (testacc.yml passes EVENT_NAME=pull_request
#     for both), only .go files (including _test.go files), go.mod, go.sum,
#     .go-version, files under internal/provider/test-fixtures/ and .tf files under
#     examples/ count. If none changed, run nothing.
#   - On a pull request, when every counted file is one of the following, run
#     only the acceptance tests in the matching test files:
#       - a resource, data source or function (or its test) in internal/provider
#       - a test fixture, which maps to the test files that mention its
#         test-fixtures/<Name>/<case> directory
#       - an example embedded in examples/examples.go, which maps to the test
#         files that use its examples.<Var>. An example that no acceptance
#         test uses runs nothing.
#   - Anything else runs every acceptance test. This includes shared helpers,
#     the provider itself, go.mod, go.sum, .go-version and every push.
set -euo pipefail

output="${GITHUB_OUTPUT:-/dev/stdout}"
ignored='^((tools|docs|assets|templates)/|README\.md$)'
counted='(\.go$|^(go\.mod|go\.sum|\.go-version)$|^internal/provider/test-fixtures/|^examples/.*\.tf$)'
fixture_file='^internal/provider/(test-fixtures/[^/]+/[^/]+)/'
example_file='^examples/(.+\.tf)$'
resource_file='^internal/provider/([a-z0-9_]+_(resource|data_source|function))(_test)?\.go$'

emit() {
  printf 'acceptance=%s\nrun=%s\n' "$1" "$2" >> "$output"
}

run_all() {
  emit true TestAcc
  exit 0
}

if [ -z "${BASE:-}" ] || ! git cat-file -e "${BASE}^{commit}" 2>/dev/null; then
  run_all
fi

# --no-renames lists both sides of a rename, so a moved resource selects both.
relevant=$(git diff --no-renames --name-only "$BASE" HEAD | grep -Ev "$ignored" || true)
# On a pull request, only Go files, the Go module and version, fixtures and examples can
# change test results.
if [ "${EVENT_NAME:-}" = pull_request ]; then
  relevant=$(printf '%s\n' "$relevant" | grep -E "$counted" || true)
fi
if [ -z "$relevant" ]; then
  emit false TestAcc
  exit 0
fi

if [ "${EVENT_NAME:-}" != pull_request ]; then
  run_all
fi

names=()
# Stays true while every file seen so far is an example that no acceptance test uses.
only_unused=true

# Adds the acceptance tests defined in each test file given as an argument.
add_tests() {
  local test_file name
  for test_file in "$@"; do
    while IFS= read -r name; do
      names+=("$name")
    done < <(sed -nE 's/^func (TestAcc[A-Za-z0-9_]*)\(.*/\1/p' "$test_file")
  done
}

# Adds the acceptance tests of every test file that contains the given extended
# regular expression. Fails when no test file does.
add_tests_matching() {
  local found=false test_file
  while IFS= read -r test_file; do
    found=true
    add_tests "$test_file"
  done < <(grep -lE -e "$1" internal/provider/*_test.go || true)
  $found
}

while IFS= read -r file; do
  if [[ $file =~ $resource_file ]]; then
    only_unused=false
    # A deleted file has nothing left to test.
    [ -f "$file" ] || continue
    test_file="internal/provider/${BASH_REMATCH[1]}_test.go"
    # A resource that cannot be mapped to acceptance tests runs everything, not nothing.
    [ -f "$test_file" ] || run_all
    add_tests "$test_file"
  elif [[ $file =~ $fixture_file ]]; then
    only_unused=false
    # The directory is the unit a test loads, so a deleted fixture still maps to its tests.
    add_tests_matching "${BASH_REMATCH[1]}" || run_all
  elif [[ $file =~ $example_file ]]; then
    # Only examples embedded in examples.go and used by an acceptance test have anything to
    # run. Other tests, such as the TestGuide* tests, are outside this workflow's TestAcc runs.
    var=$(grep -A1 -F "go:embed ${BASH_REMATCH[1]}" examples/examples.go | sed -nE 's/^[[:space:]]*([A-Za-z0-9_]+) string.*/\1/p' | head -n1 || true)
    [ -n "$var" ] || continue
    before=${#names[@]}
    add_tests_matching "examples\\.${var}\\b" || true
    if [ ${#names[@]} -gt "$before" ]; then
      only_unused=false
    fi
  else
    run_all
  fi
done <<< "$relevant"

# Nothing could be mapped to a test, for example because only deleted files changed.
# Examples that no acceptance test uses are the exception: they have nothing to run.
if [ ${#names[@]} -eq 0 ]; then
  if $only_unused; then
    emit false TestAcc
    exit 0
  fi
  run_all
fi

unique=$(printf '%s\n' "${names[@]}" | sort -u | paste -sd'|' -)
emit true "^(${unique})\$"
