#!/bin/bash
# check-coverage-test.sh - self-test for check-coverage.sh.
#
# Builds a throwaway module and hand-writes coverage profiles for it, so it runs no
# test suite and needs no network: `go tool cover -func` only reads the sources the
# profile names. Each case pins one verdict of the check.
set -euo pipefail

SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-coverage.sh"
FIXTURE=$(mktemp -d)
trap 'rm -rf "$FIXTURE"' EXIT
cd "$FIXTURE"

printf 'module example.com/cov\n\ngo 1.22\n' > go.mod
for dir in a b; do
    mkdir -p "$dir"
    printf 'package %s\n\nfunc F(n int) int {\n\tn++\n\tn++\n\treturn n\n}\n' "$dir" > "$dir/f.go"
done

# write_profile FILE [DIR COVERED UNCOVERED]... - one covered and one uncovered
# block per package, with the statement counts given.
write_profile() {
    local file="$1"
    shift
    echo 'mode: atomic' > "$file"
    while [ $# -gt 0 ]; do
        echo "example.com/cov/$1/f.go:3.19,5.5 $2 1" >> "$file"
        echo "example.com/cov/$1/f.go:6.2,6.10 $3 0" >> "$file"
        shift 3
    done
}

FAILED=0

# expect NAME RC NEEDLE PROFILE - run the check on PROFILE and require exit code
# RC and NEEDLE in its output.
expect() {
    local name="$1" want_rc="$2" needle="$3" profile="$4" out rc=0
    out=$(GOWORK=off GITHUB_OUTPUT="$FIXTURE/$name.output" bash "$SCRIPT" "$profile" 2>&1) || rc=$?
    if [ "$rc" -eq "$want_rc" ] && [[ "$out" == *"$needle"* ]]; then
        echo "PASS $name"
        return
    fi
    echo "FAIL $name: want rc=$want_rc and output containing '$needle', got rc=$rc"
    printf '%s\n' "$out" | sed 's/^/    /'
    FAILED=1
}

# expect_output NAME LINE - the run named NAME wrote LINE to GITHUB_OUTPUT.
expect_output() {
    if grep -qxF "$2" "$FIXTURE/$1.output"; then
        echo "PASS $1 writes $2"
        return
    fi
    echo "FAIL $1: GITHUB_OUTPUT has no line '$2'"
    FAILED=1
}

# Total exactly at the threshold.
write_profile at-threshold.out a 80 20
expect at-threshold 0 "Test coverage 80.0% meets required threshold" at-threshold.out
expect_output at-threshold 'coverage=80.0'
expect_output at-threshold 'threshold=80%'

# There is no per-package gate: an uncovered package passes while the total holds.
write_profile low-package.out a 1000 0 b 0 100
expect low-package 0 "meets required threshold" low-package.out

write_profile low-total.out a 100 0 b 0 100
expect low-total 1 "Test coverage 50.0% is below required threshold of 80%" low-total.out
expect_output low-total 'coverage=50.0'

expect missing-profile 1 "Coverage artifact not available" no-such-profile.out

echo 'not a coverage profile' > invalid.out
expect invalid-profile 1 "Coverage profile is invalid" invalid.out

: > empty.out
expect empty-profile 1 "Test coverage 0.0% is below required threshold of 80%" empty.out

# A stand-in `go` whose report ends in no number: no real profile produces one.
mkdir stub
printf '#!/bin/sh\necho "total: (statements) n/a"\n' > stub/go
chmod +x stub/go
PATH="$FIXTURE/stub:$PATH" expect unparsable-total 1 "Could not parse total coverage" at-threshold.out

exit "$FAILED"
