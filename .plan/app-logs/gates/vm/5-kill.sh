#!/bin/sh
# Check 5 of tests.md section 6: kill -9 of the service while a step runs
# ([SLEEP:20s]). systemd starts it again (Restart=on-failure); that start must
# say previous_stop unclean, and the step must continue its session and end.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
refuse_used_vm
settings info > "$work/settings.yaml"
install_new < "$work/settings.yaml"
put_prompt 1a-sleep.md '[SLEEP:20s] Is killed in the middle.'
put_prompt 2a-after.md 'Runs after step 1a, so after the restart.'
run=$(start_run)
wait_for 'step 1a started' 30 journal_has "^INFO step\.started run=$run step=1a-sleep\.md "
sleep 3
pid=$(systemctl show -p MainPID --value nightagent)
sudo kill -9 "$pid"
say "kill -9 $pid at $(date -u +%T), during step 1a"
wait_for 'the second start' 30 journal_has '^INFO service\.started ' 2
wait_for "run $run finished" 90 run_finished "$run"
step_states "$run" | sed 's/^/    step: /'
records > "$work/file.jsonl"
say 'records of the service and of step 1a:'
jq -c 'select((.event | startswith("service.") or startswith("run.")) or .step == "1a-sleep.md") | {time, event, step, data}' "$work/file.jsonl" | sed 's/^/    /'
sudo systemctl show nightagent -p NRestarts | sed 's/^/    /'
second=$(jq -c 'select(.event == "service.started")' "$work/file.jsonl" | sed -n 2p)
printf '%s\n' "$second" | jq -e '.data.previous_stop == "unclean"' >/dev/null || fail 'the start after kill -9 does not say previous_stop unclean'
jq -e -s --arg run "$run" 'any(.[]; .event == "run.recovered" and .run == $run and (.data.steps | index("1a-sleep.md")))' "$work/file.jsonl" >/dev/null ||
  fail 'no run.recovered that queues 1a-sleep.md again'
jq -e -s 'any(.[]; .event == "step.started" and .step == "1a-sleep.md" and .data.resuming == true)' "$work/file.jsonl" >/dev/null ||
  fail 'step 1a did not continue its session after the restart'
sudo grep -h 'resuming:' "$vm_share"/results/"$run"/.state/1a-sleep.md.log | sed 's/^/    step log: /'
sudo grep -q 'resuming: true' "$vm_share/results/$run/.state/1a-sleep.md.log" || fail 'the step log has no attempt that resumes'
run_json "$run" | jq -e '[.steps[].status] == ["done", "done"]' >/dev/null || fail 'check 5: the run did not end with both steps done'
say 'PASS check 5: after kill -9 the next start said previous_stop unclean and step 1a continued its session to the end'
GUEST
