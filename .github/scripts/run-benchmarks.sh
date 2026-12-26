#!/usr/bin/env bash
# Run the gated benchmark set and write the raw `go test` output to $1.
# Both sides of a regression comparison must be produced by this script so the
# command, the package set and the iteration count are identical.
set -euo pipefail

out=$1
go test ./internal/indexer ./internal/store \
  -run '^$' \
  -bench '^(BenchmarkDecodeGrantCreated|BenchmarkEncodeGrantCursor|BenchmarkEncodeInstitutionCursor|BenchmarkGrantsPageFilteredBySponsor)$' \
  -benchmem -cpu=2 -count=10 > "$out"
