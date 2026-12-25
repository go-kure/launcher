#!/bin/sh
# prune-go-cache.sh — drop old Go build cache files before ci.yml saves the cache on main.
#
# An index entry (*-a) goes when it is not newer than the mark file. An output (*-d) goes
# only when no remaining index entry names it: Go does not refresh the time of an output
# that already holds the bytes it is about to write, so a new entry can name an old file.
# Cached executables are directories and are left to Go's own trim.
#
# usage: prune-go-cache.sh <mark file>
set -eu

mark=$1
cache=$(go env GOCACHE)
used=$(mktemp)
trap 'rm -f "$used"' EXIT

count() {
	find "$cache" -mindepth 2 -maxdepth 2 -type f -name "*-$1" | wc -l
}
entries=$(count a)
outputs=$(count d)

find "$cache" -mindepth 2 -maxdepth 2 -type f -name '*-a' ! -newer "$mark" -delete
# An index entry is one line: version, action id, output id, size, time.
find "$cache" -mindepth 2 -maxdepth 2 -type f -name '*-a' -exec awk '{ print $3 "-d" }' {} + >"$used"
find "$cache" -mindepth 2 -maxdepth 2 -type f -name '*-d' |
	awk -v used="$used" 'BEGIN { while ((getline name <used) > 0) keep[name] = 1 }
		{ n = split($0, part, "/"); if (!(part[n] in keep)) print }' |
	xargs -r rm -f

echo "prune-go-cache: index entries $entries -> $(count a), outputs $outputs -> $(count d)"
