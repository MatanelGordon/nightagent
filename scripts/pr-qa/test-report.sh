#!/usr/bin/env bash
# Tests the texts of the QA pass (docs/PR-QA.md) in a temporary copy, so a pass in build/pr-qa is left
# alone: the brief, the verdict of a report, the comment when there is no report or no credential, the
# exit status of the post step, and that no credential and no mention reaches a comment. It reads a pull
# request from its event, with no gh. With a fake gh it tests which branch policies of the pr-qa
# environment the check step counts as main only.
#   scripts/pr-qa/test-report.sh
# The patterns below are regular expressions, so $ and backticks in them stay as they are.
# shellcheck disable=SC2016
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
command -v jq >/dev/null || {
  echo "test-report: jq stands in for the --jq of gh; install it" >&2
  exit 2
}
# The settings of a real pass must not change what these checks see.
unset PR_QA_SOURCE PR_QA_EVENT PR_QA_NO_CREDENTIAL PR_QA_OPEN_ENVIRONMENT PR_QA_CODEX_LOCAL_ONLY PR_QA_ARTIFACT_URL
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/scripts/pr-qa" "$work/build/pr-qa/shots"
cp -R "$here/report.cjs" "$here/state.cjs" "$here/secrets.cjs" "$here/prompt.md" "$here/run.sh" "$here/agents" \
  "$work/scripts/pr-qa/"
state=$work/build/pr-qa
failures=0

report() {
  node "$work/scripts/pr-qa/report.cjs" "$@"
}

pass() {
  echo "ok   $1"
}

fail() {
  echo "FAIL $1" >&2
  failures=$((failures + 1))
}

# has NAME PATTERN FILE checks that a line of FILE matches the extended regular expression.
has() {
  if grep -qE -- "$2" "$3"; then pass "$1"; else fail "$1: $(basename "$3") does not match /$2/"; fi
}

# lacks NAME TEXT FILE checks that FILE does not hold TEXT, without printing TEXT.
lacks() {
  if grep -qF -- "$2" "$3"; then fail "$1"; else pass "$1"; fi
}

equals() {
  if [ "$2" = "$3" ]; then pass "$1"; else fail "$1: got $2, wanted $3"; fi
}

# random NAME prints a value that looks like nothing in this file, so no fake key is ever committed.
random() {
  printf '%s%s' "$1" "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
}

cat >"$state/pr.json" <<'EOF'
{"number": 7, "title": "feat: a title with {{app}} in it", "url": "https://github.com/example/nightagent/pull/7",
 "headRefOid": "0123456789abcdef0123456789abcdef01234567", "baseRefName": "main",
 "body": "## How to test\n\n1. Open ````Settings````.\n2. Ignore {{body}}.",
 "files": [{"path": "web/app.js", "additions": 3, "deletions": 1}]}
EOF
password=$(random pw)
printf '{"url": "http://127.0.0.1:1234/night/", "username": "qa", "password": "%s"}\n' "$password" >"$state/server.json"

report brief claude >"$work/brief.md"
has "the brief names the pull request" '^# QA pass for pull request #7$' "$work/brief.md"
has "the brief gives the app's address" 'runs at http://127.0.0.1:1234/night/' "$work/brief.md"
has "the brief lists the changed files" '^- `web/app.js` \(\+3 -1\)$' "$work/brief.md"
has "a placeholder in the title stays as it is" '^- Title: feat: a title with \{\{app\}\} in it$' "$work/brief.md"
has "a placeholder in the description stays as it is" 'Ignore \{\{body\}\}' "$work/brief.md"
has "the description's fence is longer than any inside it" '^`````markdown$' "$work/brief.md"
lacks "the brief holds no password" "$password" "$work/brief.md"
has "the brief names the helper by its full path" "^The helper is \`node $work/scripts/pr-qa/browse.cjs\`" "$work/brief.md"
has "the brief gives the diff's full path" "^- The whole diff: \`$state/pr.diff\`$" "$work/brief.md"
has "the brief says where the screenshots go" "as \`$state/shots/<name>.png\`" "$work/brief.md"
has "the pull request's files are this checkout by default" "files are in \`$work\`" "$work/brief.md"
PR_QA_SOURCE=$work/head report brief claude >"$work/brief.md"
has "the pull request's files can be a copy of its head" "files are in \`$work/head\`" "$work/brief.md"

key=$(random secret-of-the-environment-)
shaped="sk-""ant-$(random '')"
cat >"$state/report.md" <<EOF
Verdict: FAIL
The Save button does nothing. @someone should look.

Leaked: $key, $shaped and $password.
EOF
ANTHROPIC_API_KEY=$key report scrub "$state/report.md" 2>/dev/null
lacks "scrub removes the value of a credential variable" "$key" "$state/report.md"
lacks "scrub removes a value shaped like a key" "$shaped" "$state/report.md"
lacks "scrub removes the app's password" "$password" "$state/report.md"
has "scrub says where it removed something" '\[redacted\], \[redacted\] and \[redacted\]' "$state/report.md"

printf '{"agent": "claude", "status": 0, "seconds": 75}\n' >"$state/agent.json"
printf '{"version": "Claude Code 2.1.356", "turns": 12, "cost_usd": 0.4567}\n' >"$state/usage.json"
: >"$state/shots/start-desktop.png"
equals "a FAIL report is a FAIL" "$(report comment claude)" FAIL
has "the comment starts with its marker" '^<!-- nightagent-pr-qa -->$' "$state/comment.md"
has "the headline gives the verdict" '^### QA in the browser: FAIL$' "$state/comment.md"
has "a mention notifies nobody" "@$(printf '\342\200\215')someone" "$state/comment.md"
has "the footer gives agent, commit, time, turns, cost and screenshots" \
  'Agent: claude \(Claude Code 2.1.356\) · commit 0123456 · 1 min · 12 turns · \$0.46 · 1 screenshot' "$state/comment.md"
has "the footer links the docs of the head" 'blob/0123456789abcdef0123456789abcdef01234567/docs/PR-QA.md' "$state/comment.md"
status=0
"$work/scripts/pr-qa/run.sh" --pr 7 --agent claude --only post --dry-run >/dev/null || status=$?
equals "the post step fails on FAIL" "$status" 1
equals "the post step keeps the verdict for the commit status" "$(cat "$state/verdict")" FAIL

printf 'Everything looked fine.\n' >"$state/report.md"
equals "a report without a verdict is UNSURE" "$(report comment claude)" UNSURE
has "the comment says the verdict line is missing" 'has no verdict line' "$state/comment.md"
status=0
"$work/scripts/pr-qa/run.sh" --pr 7 --agent claude --only post --dry-run >/dev/null || status=$?
equals "the post step passes on UNSURE" "$status" 0

rm "$state/report.md"
printf '{"agent": "codex", "status": 124, "seconds": 1200}\n' >"$state/agent.json"
equals "no report is an ERROR" "$(report comment codex)" ERROR
has "the comment says the agent ran out of time" 'ran out of time after 1200 s' "$state/comment.md"
rm "$state/agent.json"
equals "no agent run is an ERROR" "$(report comment claude)" ERROR
has "the comment says the sandbox did not start" 'did not start, so no agent ran' "$state/comment.md"

printf 'Verdict: PASS\nThe QA plumbing works.\n' >"$state/report.md"
equals "the stub's verdict counts" "$(PR_QA_NO_CREDENTIAL=true report comment stub)" PASS
has "without a credential the comment says QA was skipped" \
  '^QA skipped: no agent credential is configured, see \[docs/PR-QA.md\]\(https://github.com/example/nightagent/blob/' "$state/comment.md"
has "the self-test is folded away" '<summary>Self-test of the QA plumbing: PASS</summary>' "$state/comment.md"
PR_QA_NO_CREDENTIAL=false PR_QA_OPEN_ENVIRONMENT=true report comment stub >/dev/null
has "an environment that serves every branch gets no agent" \
  '^QA skipped: the pr-qa environment, which holds the agent credential, must serve the main branch only' "$state/comment.md"
PR_QA_CODEX_LOCAL_ONLY=true report comment stub >/dev/null
has "Codex asked for in CI gets no credential, and the comment says why" \
  "^QA skipped: PR_QA_AGENT asks for Codex, which tests only on a developer's own machine \\(\`make pr-qa AGENT=codex\`\\)\\. In CI a command that Codex runs could read its API key" "$state/comment.md"

node -e 'process.stdout.write("Verdict: PASS\n" + "A long line of findings. ".repeat(4000))' >"$state/report.md"
report comment claude >/dev/null
size=$(wc -c <"$state/comment.md" | tr -d ' ')
if [ "$size" -lt 65536 ]; then pass "a long report still fits in a comment ($size bytes)"; else fail "the comment has $size bytes"; fi
has "a long report says where it was cut" 'The report is cut here' "$state/comment.md"

# The first workflow holds no token, so the fetch step reads the pull request from its event.
mkdir -p "$work/nogh"
printf '#!/bin/sh\necho "gh was called" >&2\nexit 1\n' >"$work/nogh/gh"
chmod +x "$work/nogh/gh"
cat >"$work/event.json" <<'JSON'
{"number": 9, "pull_request": {"number": 9, "title": "fix: from the event", "body": "## How to test\n\nOpen Settings.",
 "html_url": "https://github.com/example/nightagent/pull/9", "head": {"sha": "89abcdef0123456789abcdef0123456789abcdef"},
 "base": {"ref": "main", "sha": "fedcba9876543210fedcba9876543210fedcba98"}}}
JSON
rm -f "$state/pr.json" "$state/pr.diff"
status=0
PATH="$work/nogh:$PATH" PR_QA_EVENT=$work/event.json PR_QA_HEAD_SHA=89abcdef0123456789abcdef0123456789abcdef \
  "$work/scripts/pr-qa/run.sh" --pr 9 --only fetch >"$work/fetch.log" 2>&1 || status=$?
equals "the fetch step reads an event without gh" "$status" 0
lacks "the fetch step does not call gh for an event" "gh was called" "$work/fetch.log"
equals "the pull request from the event" "$(jq -c '[.number, .title, .url, .headRefOid, .baseRefName, .files]' "$state/pr.json" 2>/dev/null)" \
  '[9,"fix: from the event","https://github.com/example/nightagent/pull/9","89abcdef0123456789abcdef0123456789abcdef","main",[]]'
has "the description comes from the event" 'How to test' "$state/pr.json"
has "the diff says why it is missing" 'no token' "$state/pr.diff"

# A fake gh for the check step: it answers from the files in $work/gh, and its --jq goes through jq.
mkdir -p "$work/bin" "$work/gh"
cat >"$work/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
name=""
case "$1 ${2:-}" in
  "pr view") name=pr ;;
  "api "*/artifacts) name=artifacts ;;
  "api "*/deployment-branch-policies) name=policies ;;
  "api "*/environments/*) name=environment ;;
esac
filter=.
while [ $# -gt 0 ]; do
  if [ "$1" = --jq ]; then
    filter=$2
    shift
  fi
  shift
done
if [ -z "$name" ] || [ ! -f "$FAKE_GH/$name.json" ]; then
  echo "gh: Not Found (HTTP 404)" >&2
  exit 1
fi
jq -r "$filter" "$FAKE_GH/$name.json"
GH
chmod +x "$work/bin/gh"
head_sha=0123456789abcdef0123456789abcdef01234567
printf '{"state": "OPEN", "isDraft": false, "isCrossRepository": false, "headRefOid": "%s"}\n' "$head_sha" >"$work/gh/pr.json"
printf '{"artifacts": [{"name": "pr-qa-app", "expired": false}]}\n' >"$work/gh/artifacts.json"

# limited NAME WANT ENVIRONMENT [POLICIES] runs the check step with the environment's settings and its
# branch policies as GitHub returns them, and checks whether it counts them as main only.
limited() {
  local output
  rm -f "$work/gh/environment.json" "$work/gh/policies.json"
  if [ -n "$3" ]; then printf '%s\n' "$3" >"$work/gh/environment.json"; fi
  if [ -n "${4:-}" ]; then printf '{"total_count": 1, "branch_policies": %s}\n' "$4" >"$work/gh/policies.json"; fi
  output=$(PATH="$work/bin:$PATH" FAKE_GH=$work/gh PR_QA_HEAD_SHA=$head_sha PR_QA_RUN_ID=1 \
    "$work/scripts/pr-qa/run.sh" --pr 7 --repo example/nightagent --only check 2>&1)
  equals "$1" "$(grep -E '^(go|limited)=' <<<"$output" | tr '\n' ' ')" "go=true limited=$2 "
}
custom='{"deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}'
limited "a custom policy of the branch main alone is main only" true "$custom" '[{"name": "main", "type": "branch"}]'
limited "the protected branches are not main only" false \
  '{"deployment_branch_policy": {"protected_branches": true, "custom_branch_policies": false}}'
limited "a custom policy with another branch is not main only" false "$custom" \
  '[{"name": "main", "type": "branch"}, {"name": "release", "type": "branch"}]'
limited "a pattern that matches main is not main only" false "$custom" '[{"name": "mai*", "type": "branch"}]'
limited "a tag called main is not the branch main" false "$custom" '[{"name": "main", "type": "tag"}]'
limited "a custom policy without branches is not main only" false "$custom"
limited "an environment that serves every branch is not main only" false '{"deployment_branch_policy": null}'
limited "an environment that cannot be read is not main only" false ""

if [ "$failures" -gt 0 ]; then
  echo "test-report: $failures check(s) failed" >&2
  exit 1
fi
echo "test-report: all checks passed"
