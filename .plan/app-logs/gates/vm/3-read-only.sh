#!/bin/sh
# Check 3 of tests.md section 6: the log folder becomes read-only during a run,
# then writable again. "Read-only" is chattr +i on the folder and its files,
# because that stops root too, also through a file that is already open (a
# read-only bind mount would not stop the open file, and the service may run as
# root). The run must go on, and one log.write_resumed must say how many
# records only the journal has, which is checked against the journal.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
refuse_used_vm
settings info > "$work/settings.yaml"
install_new < "$work/settings.yaml"
put_prompt 1a-first.md '[SLEEP:10s] Runs while the log folder becomes read-only.'
put_prompt 2a-second.md '[SLEEP:20s] Starts while the log folder is read-only, ends after it is writable.'
put_prompt 3a-third.md 'Runs after the log folder is writable again.'
run=$(start_run)
wait_for 'step 1a started' 30 journal_has "^INFO step\.started run=$run step=1a-first\.md "
sudo sh -c "chattr +i $vm_logs $vm_logs/nightagent-*.jsonl"
say "read-only from $(date -u +%T):"
sudo sh -c "lsattr -d $vm_logs; lsattr $vm_logs" | sed 's/^/    /'
if sudo sh -c ": >> $(newest_log)" 2>/dev/null; then fail 'root can still open the log file for writing'; fi
if sudo touch "$vm_logs/probe" 2>/dev/null; then fail 'root can still make a file in the log folder'; fi
say '    root can neither open the log file for writing nor make a file in the folder'
wait_for 'step 2a started' 40 journal_has "^INFO step\.started run=$run step=2a-second\.md "
wait_for 'log.write_failed in the journal' 15 journal_has '^ERROR log\.write_failed '
sleep 2
sudo sh -c "chattr -i $vm_logs $vm_logs/nightagent-*.jsonl"
say "writable again from $(date -u +%T)"
wait_for 'log.write_resumed' 25 journal_has '^WARN log\.write_resumed '
journal_has "^INFO step\.done run=$run step=2a-second\.md " && fail 'step 2a ended before the log was writable again'
wait_for "run $run finished" 90 run_finished "$run"
step_states "$run" | sed 's/^/    step: /'
run_json "$run" | jq -e '[.steps[].status] == ["done", "done", "done"]' >/dev/null || fail 'check 3: the run did not go on to the end'
check_gap 'operation not permitted'
say 'PASS check 3: the run went on, and one log.write_resumed counts the records that only the journal has'
GUEST
