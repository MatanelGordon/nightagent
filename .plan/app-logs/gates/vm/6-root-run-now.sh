#!/bin/sh
# Check 6 of tests.md section 6: run-now as root while the service is stopped,
# then start the service. The service must not write into a file that root
# made; it starts a new one (spec: "A log file belongs to another user").
#
# Two cases. A: the service wrote a file today, so root's run-now continues
# that file, which stays the service account's. B: the service's files are
# from yesterday (renamed here to yesterday's names, since the time in the name
# counts), so root's run-now makes a file of its own, owned by root. In both,
# the service must then write to a file of its own, and B must leave root's
# file as it was.
#
# If the service does not start after root's run-now, the check notes why,
# gives the files that root made outside the log folder back to the service
# account (what an operator would do), starts it again and still checks the
# log files; the check then ends with FAIL.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
refuse_used_vm
settings info > "$work/settings.yaml"
install_new < "$work/settings.yaml"
put_prompt 1a-service.md 'Run by the service.'
run=$(start_run)
wait_for "run $run finished" 60 run_finished "$run"
blocked=

# root_run_now NAME: a prompt in the inbox, then run-now as root, with the service stopped.
root_run_now() {
  printf 'Run by root with run-now.\n' | sudo -u nightagent tee "$vm_share/inbox/$1" >/dev/null
  mkdir -p "$work/root-claude"
  sudo sh -c "cd $vm_config && FAKE_CLAUDE_STATE=$work/root-claude /opt/nightagent/bin/nightagent -config nightagent.yaml run-now" > "$work/run-now.txt" 2>&1 ||
    { cat "$work/run-now.txt"; fail 'run-now as root failed'; }
  grep -E '^(INFO service|ERROR|WARN)' "$work/run-now.txt" | sed 's/^/    run-now: /' || :
}

# service_file: the file that has the newest service record of the service.
service_file() {
  sudo sh -c "grep -lE '\"event\":\"service\\.(started|failed)\"' $vm_logs/nightagent-*.jsonl" | tail -n 1
}

# start_after_root CASE: starts the service. If it is not up after two
# RestartSec, says why and gives root's files outside the log folder back.
start_after_root() {
  since=$(date +%s)
  sleep 1
  sudo systemctl start nightagent
  sleep 12
  if healthy; then
    say "case $1: the service started"
    return
  fi
  blocked="$blocked $1"
  say "case $1: FINDING: the service does not start after run-now as root ($(systemctl is-active nightagent), NRestarts=$(systemctl show -p NRestarts --value nightagent)):"
  journal | grep -E '^ERROR ' | sort | uniq -c | sed 's/^/    journal: /'
  sudo find "$vm_share" -path "$vm_logs" -prune -o ! -user nightagent -printf '%M %u:%g %P\n' | sed 's/^/    made by root: /'
  sudo find "$vm_share" -path "$vm_logs" -prune -o ! -user nightagent -exec chown -h nightagent:nightagent {} +
  sudo systemctl restart nightagent
  wait_for 'the service answers /healthz' 30 healthy
  say "case $1: started after those files went to nightagent; the log folder was not touched"
}

# check_files CASE: the service writes to a file of its own.
check_files() {
  sleep 2
  file=$(service_file)
  owner=$(sudo stat -c %U "$file")
  say "case $1: the service writes ${file##*/}, owned by $owner"
  log_files | sed 's/^/    /'
  journal | grep -E '^(INFO service\.started|WARN|ERROR log)' | sed 's/^/    journal: /' || :
  [ "$owner" = nightagent ] || fail "case $1: the service writes into a file of $owner"
  if journal_has '^ERROR log\.write_failed '; then fail "case $1: the service could not write its log"; fi
  [ "$(systemctl is-active nightagent)" = active ] || fail "case $1: the service is not active"
}

# --- Case A: the service wrote today
sudo systemctl stop nightagent
count=$(log_files | wc -l)
root_run_now 1a-root-today.md
say 'case A: the log folder after run-now as root:'
log_files | sed 's/^/    /'
if [ "$(log_files | wc -l)" = "$count" ] && ! log_files | grep -q ' root:'; then
  say '    run-now continued the newest file of the service, which stays nightagent:nightagent'
fi
start_after_root A
check_files A

# --- Case B: the service's files are from yesterday
sudo systemctl stop nightagent
today=$(date -u +%Y%m%d)
yesterday=$(date -u -d yesterday +%Y%m%d)
sudo sh -c "cd $vm_logs && for f in nightagent-$today*.jsonl; do mv \"\$f\" \"nightagent-$yesterday\${f#nightagent-$today}\"; done"
say 'case B: the files of the service, renamed to yesterday:'
log_files | sed 's/^/    /'
root_run_now 1a-root-new-day.md
root_file=$(newest_log)
say "case B: run-now as root wrote ${root_file##*/}, owned by $(sudo stat -c %U:%G "$root_file")"
[ "$(sudo stat -c %U "$root_file")" = root ] || fail 'case B: run-now as root did not make a file of its own'
sum=$(sudo sha256sum "$root_file")
start_after_root B
check_files B
[ "$(service_file)" != "$root_file" ] || fail 'case B: the service wrote into the file of root'
[ "$(sudo sha256sum "$root_file")" = "$sum" ] || fail 'case B: the file of root changed after the service started'
say "    root's file is unchanged"
records | jq -c 'select(.event == "service.started") | .data | {mode, previous_stop}' | sed 's/^/    service.started: /'
if [ -n "$blocked" ]; then
  fail "check 6: the service did not start after run-now as root (case$blocked) until root's run files went back to nightagent; after that it wrote to a file of its own and left root's file alone"
fi
say 'PASS check 6: after run-now as root, the service writes to a file of its own and leaves root'"'"'s file alone'
GUEST
