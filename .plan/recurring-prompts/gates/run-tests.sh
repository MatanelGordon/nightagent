#!/bin/sh
# Passes only when the pattern selects at least one test and every selected test passes.
# An optional second pattern leaves tests out.
set -eu
output=$(CGO_ENABLED=0 GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local "${GO:-go}" test -mod=vendor -count=1 -v -run "$1" -skip "${2:-}" . 2>&1) || { printf '%s\n' "$output" | tail -40; exit 1; }
printf '%s\n' "$output" | grep -q '^--- PASS'
