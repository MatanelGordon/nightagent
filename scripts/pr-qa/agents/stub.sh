#!/usr/bin/env bash
# The stub adapter of the QA pass (docs/PR-QA.md), a fake agent that needs no credential:
#   scripts/pr-qa/agents/stub.sh BRIEF REPORT
# It ignores the brief, runs a fixed browser sequence and writes a report in the agents' format, so
# that the plumbing (build, serve, browser, screenshots, report, comment) is tested on every pull request.
# Its verdict: FAIL when a step of the sequence failed, UNSURE when check found problems, else PASS.
set -uo pipefail

[ $# -eq 2 ] || {
  echo "usage: $0 BRIEF REPORT" >&2
  exit 2
}
brief=$1
report=$2
browse=$(cd "$(dirname "$0")/.." && pwd)/browse.cjs
[ -s "$brief" ] || {
  echo "pr-qa stub: the brief $brief is empty" >&2
  exit 2
}

tested=()
problems=()
broken=0

# step WHAT COMMAND... runs one browser command and notes how it went.
step() {
  local what=$1 output status=0
  shift
  output=$(node "$browse" "$@" 2>&1) || status=$?
  echo "$output"
  if [ "$status" -eq 0 ]; then
    tested+=("- $what: done.")
    return 0
  fi
  if [ "$1" = check ] && [ "$status" -eq 1 ]; then
    tested+=("- $what: found problems.")
    problems+=("- $what:" "" '  ```text' "  ${output//$'\n'/$'\n'  }" '  ```')
    return 0
  fi
  broken=1
  tested+=("- $what: failed with exit status $status.")
  problems+=("- $what failed: \`$(tail -n 1 <<<"$output")\`")
}

step "Open the start page" open
step "Wait for the app's name" wait NightAgent
step "Screenshot of the start page at 1440 px" shot start-desktop
step "Screenshot of the start page at 390 px" shot start-phone --width 390
step "Objective checks of the start page" check
step "Open Settings" open '#settings'
step "Screenshot of Settings at 1440 px" shot settings-desktop
step "Screenshot of Settings at 390 px" shot settings-phone --width 390
step "Objective checks of Settings" check

if [ "$broken" -eq 1 ]; then
  verdict=FAIL summary="The QA plumbing is broken: a step of the fixed sequence failed."
elif [ ${#problems[@]} -gt 0 ]; then
  verdict=UNSURE summary="The QA plumbing works; check found problems that a real agent would judge."
else
  verdict=PASS summary="The QA plumbing works: the app was built, served, opened and photographed."
fi
[ ${#problems[@]} -gt 0 ] || problems=("None.")

{
  echo "Verdict: $verdict"
  echo "$summary The stub agent does not read the description."
  echo
  echo "### Tested"
  echo
  printf '%s\n' "${tested[@]}"
  echo
  echo "### Problems"
  echo
  printf '%s\n' "${problems[@]}"
  echo
  echo "### Screenshots"
  echo
  for name in start-desktop start-phone settings-desktop settings-phone; do
    echo "- \`$name.png\`: ${name%-*} at ${name#*-} width."
  done
} >"$report"
