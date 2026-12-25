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

go 1.21
EOF
cat >"$work/sample_test.go" <<'EOF'
package main

import "testing"

const testLimit = 1
type helperType struct{ value int }
var packageValue = helper()
type client struct{}
func (*client) send() int { return 1 }
type roundTripper interface{ RoundTrip() int }
type transportFunc func() int
func (f transportFunc) RoundTrip() int { return 1 }
func helper() int { return 1 }
func middle() int { return helper() }
func eventHelper() int { return 1 }
func addEventCases(...int) bool { return true }
var _ = addEventCases(eventHelper())
var registered []string
func register(lines ...string) bool { registered = append(registered, lines...); return true }
var _ = register("one")

// TestChanged checks its original behavior.
func TestChanged(t *testing.T) { if helper() != 1 { t.Fatal("changed") } }
func TestDeleted(t *testing.T) { t.Log("deleted") }
func TestHelper(t *testing.T) { _ = middle() }
func TestConst(t *testing.T) { _ = testLimit }
func TestType(t *testing.T) { _ = helperType{} }
func TestVar(t *testing.T) { _ = packageValue }
func TestMethod(t *testing.T) { var c client; _ = c.send() }
func TestTransport(t *testing.T) { var r roundTripper = transportFunc(nil); _ = r }
func TestRegistry(t *testing.T) { _ = registered }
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
cat >"$work/fallback_test.go" <<'EOF'
package main
import "testing"
func unreachable() int { return 2 }
func TestFallback(t *testing.T) { t.Log("fallback") }
EOF
cat >"$work/renamed_test.go" <<'EOF'
package main

import "testing"

const testLimit = 2
type helperType struct{ value string }
var packageValue = helper() + 1
type client struct{}
func (*client) send() int { return 2 }
type roundTripper interface{ RoundTrip() int }
type transportFunc func() int
func (f transportFunc) RoundTrip() int { return 2 }
func helper() int { return 2 }
func middle() int { return helper() }
func eventHelper() int { return 2 }
func addEventCases(...int) bool { return true }
var _ = addEventCases(eventHelper(), 2)
var registered []string
func register(lines ...string) bool { registered = append(registered, lines...); return true }
var _ = register("two")

// TestChanged checks its changed behavior.
func TestChanged(t *testing.T) { if helper() != 2 { t.Fatal("changed") } }
func TestHelper(t *testing.T) { _ = middle() }
func TestConst(t *testing.T) { _ = testLimit }
func TestType(t *testing.T) { _ = helperType{} }
func TestVar(t *testing.T) { _ = packageValue }
func TestMethod(t *testing.T) { var c client; _ = c.send() }
func TestTransport(t *testing.T) { var r roundTripper = transportFunc(nil); _ = r }
func TestRegistry(t *testing.T) { _ = registered }
func TestEveryEventOne(t *testing.T) { t.Log("events") }
func TestEveryEventTwo(t *testing.T) { t.Log("events") }
func TestUnchanged(t *testing.T) { t.Log("same") }
func TestAdded(t *testing.T) { t.Log("added") }
EOF
(cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/got" 2>"$work/got-error"
cat >"$work/want" <<'EOF'
TestAdded
TestChanged
TestFallback
TestConst
TestEveryEventOne
TestEveryEventTwo
TestMethod
TestRegistry
TestTransport
TestType
TestVar
TestHelper
EOF
if ! diff -u "$work/want" "$work/got"; then
  echo "changed tests missed a declaration kind, transitive reference, event initializer, deletion, or rename" >&2
  exit 1
fi
grep -q 'fallback for func:unreachable in fallback_test.go' "$work/got-error"

commit_repo selector-cases
cat >"$work/orphan_test.go" <<'EOF'
package main
func orphan() int { return 1 }
EOF
commit_repo orphan-base
sed 's/return 1/return 2/' "$work/orphan_test.go" >"$work/orphan-changed"
mv "$work/orphan-changed" "$work/orphan_test.go"
if (cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/orphan-output" 2>"$work/orphan-error"; then
  echo "changed-tests accepted an unreachable declaration in a file without tests" >&2
  exit 1
fi
grep -q 'func:orphan in orphan_test.go reaches no test' "$work/orphan-error"
sed 's/return 2/return 1/' "$work/orphan_test.go" >"$work/orphan-restored"
mv "$work/orphan-restored" "$work/orphan_test.go"

cat >"$work/double_test.go" <<'EOF'
package main
var kinds []string
func newDouble() string { return "double" }
func init() { kinds = append(kinds, newDouble()) }
EOF
cat >"$work/uses_double_test.go" <<'EOF'
package main
import "testing"
func TestDouble(t *testing.T) { _ = newDouble() }
EOF
commit_repo init-base
sed 's/append(kinds, newDouble())/append(kinds, newDouble(), "two")/' "$work/double_test.go" >"$work/double-changed"
mv "$work/double-changed" "$work/double_test.go"
if [ "$(cd "$work" && sh scripts/changed-tests.sh HEAD 2>"$work/init-error")" != TestDouble ]; then
  echo "changed-tests did not follow the names in an init function" >&2
  exit 1
fi
grep -q 'fallback for func:init in double_test.go: selecting the tests of the names in it' "$work/init-error"

# The tests nearest to the init function come first, so the cap keeps them.
{
  echo 'package main'
  echo 'import "testing"'
  echo 'func far() string { return newDouble() }'
  i=1
  while [ "$i" -le 65 ]; do
    printf 'func TestAFar%02d(t *testing.T) { _ = far() }\n' "$i"
    i=$((i + 1))
  done
} >"$work/far_test.go"
commit_repo init-cap-base
sed 's/"two"/"three"/' "$work/double_test.go" >"$work/double-changed"
mv "$work/double-changed" "$work/double_test.go"
(cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/init-capped" 2>/dev/null
if [ "$(wc -l <"$work/init-capped" | tr -d ' ')" -ne 60 ] || [ "$(head -1 "$work/init-capped")" != TestDouble ]; then
  echo "changed-tests did not put the test nearest to an init function first" >&2
  exit 1
fi

# An init function may set a variable that only the product code declares.
cat >"$work/hook.go" <<'EOF'
package main
var readHook = func() int { return 0 }
EOF
cat >"$work/hook_test.go" <<'EOF'
package main
func init() { local := 1; readHook = func() int { return local } }
EOF
cat >"$work/uses_hook_test.go" <<'EOF'
package main
import "testing"
func TestHook(t *testing.T) { _ = readHook() }
func TestLocal(t *testing.T) { local := 1; _ = local }
EOF
commit_repo hook-base
sed 's/local := 1/local := 2/' "$work/hook_test.go" >"$work/hook-changed"
mv "$work/hook-changed" "$work/hook_test.go"
if [ "$(cd "$work" && sh scripts/changed-tests.sh HEAD 2>"$work/hook-error")" != TestHook ]; then
  echo "changed-tests did not follow a product variable that an init function sets" >&2
  cat "$work/hook-error" >&2
  exit 1
fi

cat >"$work/variant_race_test.go" <<'EOF'
//go:build race

package main
var raceOnly = 1
EOF
commit_repo variant-base
sed 's/raceOnly = 1/raceOnly = 2/' "$work/variant_race_test.go" >"$work/variant-changed"
mv "$work/variant-changed" "$work/variant_race_test.go"
(cd "$work" && sh scripts/changed-tests.sh HEAD) >"$work/variant-output" 2>"$work/variant-error"
if [ -s "$work/variant-output" ] || ! grep -q 'build-tagged variant has no top-level tests' "$work/variant-error"; then
  echo "changed-tests mishandled an unreachable build-tagged declaration" >&2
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
