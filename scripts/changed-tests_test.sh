#!/bin/sh
# Exercises declaration discovery, transitive references, the selection cap,
# selector failures, deletion, no change, and a renamed test file.
set -eu

root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-changed-tests.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM
git_clean() { GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git "$@"; }
mkdir "$work/scripts"
cp "$root/scripts/changed-tests.sh" "$root/scripts/changed-tests.go" "$root/scripts/test-changed.sh" "$work/scripts/"
cat >"$work/go.mod" <<'EOF'
module changedcheck

go 1.26
EOF
cat >"$work/sample_test.go" <<'EOF'
package main

import "testing"

const testLimit = 1
type helperType struct{ value int }
var packageValue = helper()
type client struct{}
func (*client) send() int { return 1 }
func helper() int { return 1 }
func middle() int { return helper() }
func eventHelper() int { return 1 }
func addEventCases(...int) bool { return true }
var _ = addEventCases(eventHelper())

// TestChanged checks its original behavior.
func TestChanged(t *testing.T) { if helper() != 1 { t.Fatal("changed") } }
func TestDeleted(t *testing.T) { t.Log("deleted") }
func TestHelper(t *testing.T) { _ = middle() }
func TestConst(t *testing.T) { _ = testLimit }
func TestType(t *testing.T) { _ = helperType{} }
func TestVar(t *testing.T) { _ = packageValue }
func TestMethod(t *testing.T) { var c client; _ = c.send() }
func TestEveryEventOne(t *testing.T) { t.Log("events") }
func TestEveryEventTwo(t *testing.T) { t.Log("events") }
func TestUnchanged(t *testing.T) { t.Log("same") }
EOF
commit_repo() {
  (
    cd "$work"
    git_clean add .
    git_clean -c user.name=Test -c user.email=test@example.com \
      -c commit.gpgSign=false -c core.hooksPath=/dev/null \
      commit --no-verify -qm "$1"
  )
}
(
  cd "$work"
  git_clean init -q -b main
)
commit_repo base
if [ -n "$(cd "$work" && sh scripts/changed-tests.sh HEAD)" ]; then
  echo "unchanged repository listed tests" >&2
  exit 1
fi
if ! (cd "$work" && sh scripts/test-changed.sh HEAD) >"$work/none" || ! grep -q '^no changed Go tests$' "$work/none"; then
  echo "test-changed rejected an unchanged repository" >&2
  exit 1
fi
if (cd "$work" && sh scripts/test-changed.sh missing-ref) >"$work/failure" 2>&1; then
  echo "test-changed accepted a selector failure" >&2
  exit 1
fi

mv "$work/sample_test.go" "$work/renamed_test.go"
cat >"$work/renamed_test.go" <<'EOF'
package main

import "testing"

const testLimit = 2
type helperType struct{ value string }
var packageValue = helper() + 1
type client struct{}
func (*client) send() int { return 2 }
func helper() int { return 2 }
func middle() int { return helper() }
func eventHelper() int { return 2 }
func addEventCases(...int) bool { return true }
var _ = addEventCases(eventHelper(), 2)

// TestChanged checks its changed behavior.
func TestChanged(t *testing.T) { if helper() != 2 { t.Fatal("changed") } }
func TestHelper(t *testing.T) { _ = middle() }
func TestConst(t *testing.T) { _ = testLimit }
func TestType(t *testing.T) { _ = helperType{} }
func TestVar(t *testing.T) { _ = packageValue }
func TestMethod(t *testing.T) { var c client; _ = c.send() }
func TestEveryEventOne(t *testing.T) { t.Log("events") }
func TestEveryEventTwo(t *testing.T) { t.Log("events") }
func TestUnchanged(t *testing.T) { t.Log("same") }
func TestAdded(t *testing.T) { t.Log("added") }
EOF
(cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/got"
cat >"$work/want" <<'EOF'
TestAdded
TestChanged
TestConst
TestEveryEventOne
TestEveryEventTwo
TestMethod
TestType
TestVar
TestHelper
EOF
if ! diff -u "$work/want" "$work/got"; then
  echo "changed tests missed a declaration kind, transitive reference, event initializer, deletion, or rename" >&2
  exit 1
fi

commit_repo cap-base
{
  echo 'package main'
  echo 'import "testing"'
  echo 'func broad() int { return 1 }'
  i=1
  while [ "$i" -le 65 ]; do
    printf 'func TestBroad%02d(t *testing.T) { if broad() != 1 { t.Fatal("broad") } }\n' "$i"
    i=$((i + 1))
  done
} >"$work/cap_test.go"
commit_repo cap-tests
sed 's/func broad() int { return 1 }/func broad() int { return 2 }/' "$work/cap_test.go" >"$work/cap_changed"
sed '/TestBroad65/s/if broad() != 1/if broad() != 2/' "$work/cap_changed" >"$work/cap_test.go"
rm "$work/cap_changed"
(cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/capped" 2>"$work/capped-error"
if [ "$(wc -l <"$work/capped" | tr -d ' ')" -ne 60 ] || ! grep -qx TestBroad65 "$work/capped"; then
  echo "changed-tests did not cap at 60 while keeping a directly changed test" >&2
  exit 1
fi
grep -q 'omitted 5 reachable tests beyond the cap of 60' "$work/capped-error"
