#!/bin/sh
# Check 4 of tests.md section 6: the share fills up during a run, then gets
# room again. The share is a 16 MB tmpfs mounted as config/share before the
# service starts, so the inbox, the results and the log folder are all on it.
# While step 1a sleeps, a file fills the share. The log level is debug, so each
# GET /api/settings writes a record (request.handled) without touching the
# share otherwise; the check asks until the log fails, a few more times, then
# deletes the file, all before 1a wakes up. The run must go on, and one
# log.write_resumed must say how many records only the journal has.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
refuse_used_vm
install_release
sudo mount -t tmpfs -o "size=16m,mode=0750,uid=$(id -u nightagent),gid=$(id -g nightagent)" nightagent-vmcheck-share "$vm_share"
findmnt -n "$vm_share" | sed 's/^/    mount: /'
settings debug > "$work/settings.yaml"
put_settings < "$work/settings.yaml"
fake_state
start_model
start_service
put_prompt 1a-first.md '[SLEEP:45s] Sleeps while the share is full.'
put_prompt 2a-second.md 'Runs after step 1a, so after the share has room again.'
run=$(start_run)
wait_for 'step 1a started' 30 journal_has "^INFO step\.started run=$run step=1a-first\.md "
sleep 1
sudo dd if=/dev/zero of="$vm_share/vm-check-fill" bs=64k 2>&1 | tail -n 1 | sed 's/^/    dd: /' || :
say "full from $(date -u +%T): $(sudo df -h --output=used,avail,pcent "$vm_share" | tail -n 1)"
asked=0
until journal_has '^ERROR log\.write_failed '; do
  [ "$asked" -lt 100 ] || fail 'the log never failed on the full share'
  api GET settings >/dev/null
  asked=$((asked + 1))
done
for extra in 1 2 3 4 5; do api GET settings >/dev/null; done
say "asked GET /api/settings $asked times until log.write_failed, then 5 more"
sudo rm "$vm_share/vm-check-fill"
say "room again from $(date -u +%T): $(sudo df -h --output=used,avail,pcent "$vm_share" | tail -n 1)"
wait_for 'log.write_resumed' 25 journal_has '^WARN log\.write_resumed '
journal_has "^INFO step\.done run=$run step=1a-first\.md " && fail 'step 1a ended while the share was full, so the run state was touched'
wait_for "run $run finished" 90 run_finished "$run"
step_states "$run" | sed 's/^/    step: /'
run_json "$run" | jq -e '[.steps[].status] == ["done", "done"]' >/dev/null || fail 'check 4: the run did not go on to the end'
check_gap 'no space left on device'
say 'PASS check 4: the run went on, and one log.write_resumed counts the records that only the journal has'
GUEST
