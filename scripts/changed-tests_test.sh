#!/bin/sh
# Tests changed-tests in a throwaway repository: nothing, additions, body and
# helper changes, deletion, and a renamed file.
set -eu

root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-changed-tests.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM
mkdir "$work/scripts"
cp "$root/scripts/changed-tests.sh" "$root/scripts/changed-tests.go" "$work/scripts/"
cat >"$work/go.mod" <<'EOF'
module changedcheck

go 1.26
EOF
cat >"$work/sample_test.go" <<'EOF'
package main

import "testing"

func helper() int { return 1 }

// TestChanged checks its original behavior.
func TestChanged(t *testing.T) { if helper() != 1 { t.Fatal("changed") } }
func TestDeleted(t *testing.T) { t.Log("deleted") }
func TestHelper(t *testing.T) { if helper() != 1 { t.Fatal("helper") } }
func TestUnchanged(t *testing.T) { t.Log("same") }
EOF
(
  cd "$work"
  export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
  git init -q -b main
  git add .
  git -c user.name=Test -c user.email=test@example.com \
    -c commit.gpgSign=false -c core.hooksPath=/dev/null \
    commit --no-verify -qm base
)
if [ -n "$(cd "$work" && sh scripts/changed-tests.sh HEAD)" ]; then
  echo "unchanged repository listed tests" >&2
  exit 1
fi
mv "$work/sample_test.go" "$work/renamed_test.go"
cat >"$work/renamed_test.go" <<'EOF'
package main

import "testing"

func helper() int { return 2 }

// TestChanged checks its changed behavior.
func TestChanged(t *testing.T) { if helper() != 2 { t.Fatal("changed") } }
func TestHelper(t *testing.T) { if helper() != 2 { t.Fatal("helper") } }
func TestUnchanged(t *testing.T) { t.Log("same") }
func TestAdded(t *testing.T) { t.Log("added") }
EOF
(cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/got"
cat >"$work/want" <<'EOF'
TestAdded
TestChanged
TestHelper
EOF
if ! diff -u "$work/want" "$work/got"; then
  echo "changed tests did not cover added, changed, helper, deleted, renamed, and nothing cases" >&2
  exit 1
fi
