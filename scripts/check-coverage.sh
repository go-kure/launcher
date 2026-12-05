#!/bin/bash
# check-coverage.sh [PROFILE] - the coverage gate of CI's `Coverage Check` job and
# of `mise run verify`. The threshold lives here and nowhere else.
#
# Fails when total coverage is below THRESHOLD, or when PROFILE is missing, invalid
# or holds no readable total. PROFILE (default coverage/coverage.out) is a
# `go test -coverprofile` file; run this from the module root. With GITHUB_OUTPUT
# set it also writes `coverage` and `threshold` there, for the PR comment.
#
# Self-test: scripts/check-coverage-test.sh.
set -euo pipefail

THRESHOLD=80
PROFILE="${1:-coverage/coverage.out}"

if [ ! -f "$PROFILE" ]; then
    echo "::error::Coverage artifact not available"
    exit 1
fi
if ! COVERAGE_REPORT=$(go tool cover -func="$PROFILE"); then
    echo "::error::Coverage profile is invalid"
    exit 1
fi
COVERAGE=$(printf '%s\n' "$COVERAGE_REPORT" | awk 'END { gsub(/%/, "", $3); print $3 }')
if ! [[ "$COVERAGE" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
    echo "::error::Could not parse total coverage from coverage profile"
    exit 1
fi
if [ -n "${GITHUB_OUTPUT:-}" ]; then
    {
        echo "coverage=$COVERAGE"
        echo "threshold=${THRESHOLD}%"
    } >> "$GITHUB_OUTPUT"
fi
echo "Current coverage: ${COVERAGE}%"
echo "Required threshold: ${THRESHOLD}%"

if [ "${COVERAGE%.*}" -lt "$THRESHOLD" ]; then
    echo "::error::Test coverage ${COVERAGE}% is below required threshold of ${THRESHOLD}%"
    exit 1
fi
echo "::notice::Test coverage ${COVERAGE}% meets required threshold"
