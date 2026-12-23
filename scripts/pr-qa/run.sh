#!/usr/bin/env bash
# The QA pass on a pull request (docs/PR-QA.md): a coding agent reads the pull request, tests NightAgent
# in a real browser and writes a report, which becomes one comment on the pull request.
#   scripts/pr-qa/run.sh --pr N [--agent claude|codex|stub] [--repo OWNER/NAME] [--dry-run] [--only STEP]
# The steps, in order:
#   setup  install the browser helper and its Chrome
#   fetch  read the pull request's title, description, files and diff with gh, or with PR_QA_EVENT
#          set, its title and description from that pull_request event, with no gh and no token
#   build  build this checkout into build/pr-qa/app
#   start  serve build/pr-qa/app (PR_QA_SANDBOX=docker: in containers), launch the browser
#   agent  write the brief, run agents/AGENT.sh, scrub the report
#   stop   stop the app and the browser
#   post   write the comment and post it, or print it with --dry-run
# Without --only it runs them all and stops the app and the browser whatever happens. It tests the
# checkout it runs in, so check out the pull request first (gh pr checkout N).
# CI runs the steps one by one, and splits them: the pull request's own workflow builds the app with no
# credential and no token, and a workflow from main tests that build with these scripts and posts the
# comment (.github/workflows/pr-qa*.yml).
# There, --only check prints go=true when the pull request gets a pass, and limited=true when the
# environment that holds the credential serves main only.
# Exit status: 0 for PASS, UNSURE or skipped; 1 for FAIL or a pass that did not finish; 2 for wrong use.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
state=$root/build/pr-qa
source_dir=${PR_QA_SOURCE:-$root}
STEPS=(setup check fetch build start agent stop post)
ENVIRONMENT='pr-qa'
APP_ARTIFACT='pr-qa-app'
MARKER='<!-- nightagent-pr-qa -->'
TIMEOUT_MINUTES=${PR_QA_TIMEOUT_MINUTES:-20}
MAX_DIFF_BYTES=2000000

pr=""
agent=claude
repo=${PR_QA_REPO:-${GITHUB_REPOSITORY:-}}
dry_run=0
only=""

usage() {
  sed -n '2,/^# Exit status/s/^# \{0,1\}//p' "$0" >&2
  exit 2
}

die() {
  echo "pr-qa: $*" >&2
  exit 2
}

while [ $# -gt 0 ]; do
  case $1 in
    --pr | --agent | --repo | --only)
      [ $# -ge 2 ] || die "$1 needs a value"
      case $1 in
        --pr) pr=$2 ;;
        --agent) agent=$2 ;;
        --repo) repo=$2 ;;
        --only) only=$2 ;;
      esac
      shift 2
      ;;
    --dry-run)
      dry_run=1
      shift
      ;;
    -h | --help) usage ;;
    *) die "unknown option $1 (see --help)" ;;
  esac
done
[[ $pr =~ ^[0-9]+$ ]] || die "--pr needs the number of a pull request"
if [[ ! $agent =~ ^[a-z0-9-]+$ ]] || [ ! -f "$here/agents/$agent.sh" ]; then die "no agent called $agent in scripts/pr-qa/agents"; fi
if [ -n "$only" ] && [[ ! " ${STEPS[*]} " == *" $only "* ]]; then die "--only takes one of: ${STEPS[*]}"; fi
mkdir -p "$state"

need() {
  command -v "$1" >/dev/null || die "$1 is not installed"
}

step_setup() {
  need node
  need npm
  local modules=$here/node_modules
  if [ ! -d "$modules" ] || [ "$here/package-lock.json" -nt "$modules/.package-lock.json" ]; then
    # No install scripts: Chrome comes next, from Puppeteer's own installer.
    npm ci --prefix "$here" --ignore-scripts --no-audit --no-fund --loglevel=error
  fi
  PUPPETEER_CACHE_DIR=$root/build/pr-qa-chrome PUPPETEER_CHROME_HEADLESS_SHELL_SKIP_DOWNLOAD=true \
    node "$modules/puppeteer/install.mjs"
}

repository() {
  if [ -z "$repo" ]; then repo=$(cd "$root" && gh repo view --json nameWithOwner --jq .nameWithOwner); fi
  printf '%s\n' "$repo"
}

fetch_github() {
  need gh
  local name
  name=$(repository)
  gh pr view "$pr" --repo "$name" --json number,title,body,url,headRefOid,baseRefName,files >"$state/pr.json.tmp"
  mv "$state/pr.json.tmp" "$state/pr.json"
  if gh pr diff "$pr" --repo "$name" >"$state/pr.diff.tmp" 2>/dev/null; then
    head -c "$MAX_DIFF_BYTES" "$state/pr.diff.tmp" >"$state/pr.diff"
  else
    echo "GitHub did not send the diff, which happens when it is very large. Read the changed files instead." >"$state/pr.diff"
  fi
  rm -f "$state/pr.diff.tmp"
  echo "pr-qa: read pull request #$pr of $name"
}

# fetch_event reads the pull request from the pull_request event in PR_QA_EVENT, for a workflow that
# holds no token (pr-qa.yml): the title, the description and the commits, but not the files or the diff.
fetch_event() {
  need node
  node -e '
    const {pull_request: pr} = JSON.parse(require("node:fs").readFileSync(process.argv[1], "utf8"));
    if (!pr?.head?.sha) throw new Error("the event holds no pull request");
    const fields = {number: pr.number, title: pr.title, body: pr.body || "", url: pr.html_url,
      headRefOid: pr.head.sha, baseRefName: pr.base.ref, files: []};
    process.stdout.write(JSON.stringify(fields, null, 2) + "\n");
  ' "$PR_QA_EVENT" >"$state/pr.json.tmp"
  mv "$state/pr.json.tmp" "$state/pr.json"
  echo "The diff is not here: this run read the pull request from its event, with no token to ask GitHub for it. Read the changed files instead." >"$state/pr.diff"
  echo "pr-qa: read pull request #$pr from its event"
}

step_fetch() {
  if [ -n "${PR_QA_EVENT:-}" ]; then fetch_event; else fetch_github; fi
  local head tested
  head=$(node -p 'require(process.argv[1]).headRefOid' "$state/pr.json")
  tested=${PR_QA_HEAD_SHA:-$(git -C "$source_dir" rev-parse HEAD 2>/dev/null || echo unknown)}
  if [ "$tested" != unknown ] && [ "$tested" != "$head" ]; then
    echo "pr-qa: warning: this tests ${tested:0:7}, the pull request's head is ${head:0:7} (gh pr checkout $pr)" >&2
  fi
}

# step_check decides in CI whether the pull request gets a QA pass, and prints the answers for
# GITHUB_OUTPUT. A pass needs an open pull request from this repository, not a draft, still at the
# commit that its workflow built (PR_QA_HEAD_SHA), and the app that the build left (PR_QA_RUN_ID).
step_check() {
  need gh
  local name why count
  name=$(repository)
  [[ ${PR_QA_HEAD_SHA:-} =~ ^[0-9a-f]{40}$ ]] || die "PR_QA_HEAD_SHA needs the commit that was built"
  [[ ${PR_QA_RUN_ID:-} =~ ^[0-9]+$ ]] || die "PR_QA_RUN_ID needs the run that built it"
  if [ "$pr" = 0 ]; then
    why="no pull request of this repository belongs to the run"
  else
    why=$(gh pr view "$pr" --repo "$name" --json state,isDraft,isCrossRepository,headRefOid --jq "
      if .state != \"OPEN\" then \"the pull request is not open\"
      elif .isDraft then \"the pull request is a draft\"
      elif .isCrossRepository then \"the pull request comes from a fork\"
      elif .headRefOid != \"$PR_QA_HEAD_SHA\" then \"the pull request has newer commits, which their own run tests\"
      else \"\" end")
  fi
  if [ -z "$why" ]; then
    count=$(gh api "repos/$name/actions/runs/$PR_QA_RUN_ID/artifacts" \
      --jq "[.artifacts[] | select(.name == \"$APP_ARTIFACT\" and (.expired | not))] | length")
    [ "$count" != 0 ] || why="the run of the pull request left no app; its build failed"
  fi
  if [ -n "$why" ]; then
    echo "pr-qa: no QA pass for #$pr: $why" >&2
    echo "go=false"
    return 0
  fi
  echo "go=true"
  echo "limited=$(environment_limited "$name")"
}

# environment_limited prints true when only main can use the environment that holds the credential:
# a custom branch policy whose one entry is the branch main. Otherwise any pull request could change its
# own workflow to use the environment and read it. "Protected branches" is not enough: it admits every
# protected branch, and every branch while none is protected.
environment_limited() {
  local name=$1 policy
  policy=$(gh api "repos/$name/environments/$ENVIRONMENT" --jq '
    .deployment_branch_policy |
    if . == null then "none"
    elif .custom_branch_policies == true and .protected_branches != true then "custom"
    else "protected" end' 2>/dev/null) || policy=unknown
  case $policy in
    custom)
      gh api "repos/$name/environments/$ENVIRONMENT/deployment-branch-policies" \
        --jq '[.branch_policies[] | "\(.type // "branch"):\(.name)"] == ["branch:main"]' 2>/dev/null || echo false
      ;;
    *) echo false ;;
  esac
}

step_build() {
  "$here/serve.sh" build
}

step_start() {
  "$here/serve.sh" start
  node "$here/browse.cjs" start
}

# bounded runs a command for at most TIMEOUT_MINUTES where timeout(1) exists.
bounded() {
  if command -v timeout >/dev/null; then
    timeout --kill-after=30 "${TIMEOUT_MINUTES}m" "$@"
  else
    "$@"
  fi
}

step_agent() {
  [ -f "$state/pr.json" ] || die "run the fetch step first"
  [ -f "$state/server.json" ] || die "run the start step first"
  rm -f "$state/report.md" "$state/agent.json" "$state/usage.json"
  PR_QA_SOURCE=$source_dir node "$here/report.cjs" brief "$agent" >"$state/brief.md"
  echo "pr-qa: the $agent agent is testing pull request #$pr"
  local status=0 began=$SECONDS
  PR_QA_SOURCE=$source_dir bounded "$here/agents/$agent.sh" "$state/brief.md" "$state/report.md" || status=$?
  local seconds=$((SECONDS - began))
  printf '{"agent": "%s", "status": %d, "seconds": %d}\n' "$agent" "$status" "$seconds" >"$state/agent.json"
  # Before anything leaves this step: no credential in the report or the agent's own log.
  node "$here/report.cjs" scrub "$state/report.md" "$state/agent.log" "$state/agent.jsonl"
  echo "pr-qa: the $agent agent finished with status $status after $seconds s"
  if [ -s "$state/report.md" ]; then
    echo "----- report"
    cat "$state/report.md"
    echo "-----"
  elif [ -s "$state/agent.log" ]; then
    echo "pr-qa: the agent wrote no report; the end of its log:" >&2
    tail -n 30 "$state/agent.log" >&2
  fi
}

step_stop() {
  node "$here/browse.cjs" stop || echo "pr-qa: the browser did not stop cleanly" >&2
  "$here/serve.sh" stop || echo "pr-qa: NightAgent did not stop cleanly" >&2
}

# post_comment updates the comment that an earlier pass left, or writes a new one.
post_comment() {
  need gh
  local name author id
  name=$(repository)
  if [ "${GITHUB_ACTIONS:-}" = true ]; then
    author='github-actions[bot]'
  else
    author=$(gh api user --jq .login)
  fi
  id=$(gh api "repos/$name/issues/$pr/comments" --paginate \
    --jq ".[] | select(.user.login == \"$author\" and (.body | startswith(\"$MARKER\"))) | .id" | tail -n 1)
  if [ -n "$id" ]; then
    gh api --method PATCH "repos/$name/issues/comments/$id" -F "body=@$state/comment.md" >/dev/null
    echo "pr-qa: updated the QA comment on pull request #$pr"
  else
    gh api --method POST "repos/$name/issues/$pr/comments" -F "body=@$state/comment.md" >/dev/null
    echo "pr-qa: posted the QA comment on pull request #$pr"
  fi
}

step_post() {
  local verdict
  verdict=$(node "$here/report.cjs" comment "$agent")
  echo "$verdict" >"$state/verdict"
  if [ "$dry_run" = 1 ]; then
    echo "pr-qa: --dry-run, so this comment is not posted:"
    cat "$state/comment.md"
  else
    post_comment
  fi
  echo "pr-qa: verdict $verdict"
  case $verdict in
    FAIL | ERROR) return 1 ;;
  esac
}

if [ -n "$only" ]; then
  "step_$only"
  exit
fi

trap step_stop EXIT
step_setup
step_fetch
step_build
step_start
step_agent
trap - EXIT
step_stop
step_post
