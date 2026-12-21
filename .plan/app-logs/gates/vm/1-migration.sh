#!/bin/sh
# Check 1 of tests.md section 6: installs release 0.1.1 (lib.sh, need_old_zip) as the
# systemd service with a settings file of its own and makes one run, then runs
# the blocks of docs/MIGRATION.md as they are written (taken from the file, with
# only the values the guide marks changed) to install 0.2.0 over it, then its
# Roll back block. The service must start both times, and 0.2.0 must write
# service.started with previous_stop to its log.
#
# The guide asks the operator three things. The answers here: keep the old
# step output (step 5, yes), let the installer look for Claude settings
# (step 7, OPTIONS stays empty; the harness is a stand-in, so nothing is
# copied), and no new options (step 10).
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
need_old_zip
guest <<'GUEST'
refuse_used_vm
say "0.1.1 zip: $old_zip"
say "0.2.0 zip: $new_zip"

# --- 0.1.1 as a service, with its own settings file and one finished run
unpack "$old_zip" "$work/old"
sudo sh "$work/old/install.sh" --no-import-claude > "$work/install-old.txt" 2>&1 || { cat "$work/install-old.txt"; fail '0.1.1 install.sh failed'; }
put_settings <<YAML
# The settings of the VM check, written for release 0.1.1.
schedule:
  timezone: UTC
  days: []
  start: '17:00'
  stop_after: ''
budget:
  retry_minutes: 0.005
  backoff: 30ms
  max_retries: 1
harness:
  command: [/opt/nightagent/bin/fake-claude, -p, '{prompt}']
  timeout: 2m
server:
  bind: 127.0.0.1
  port: $vm_port
YAML
fake_state
since=$(date +%s)
sudo systemctl restart nightagent
wait_for 'the 0.1.1 service answers /healthz' 30 healthy
say "installed: $(sudo -u nightagent /opt/nightagent/bin/nightagent version)"
put_prompt 1a-before.md 'Made by 0.1.1 before the migration.'
before=$(start_run)
wait_for "run $before finished" 60 run_finished "$before"
say "run of 0.1.1: $before $(step_states "$before")"

# --- The guide, block by block
migration_blocks "$repo/docs/MIGRATION.md" "$work/blocks" >/dev/null
chmod -R a+rX "$work"
edit_block "$work/blocks/1-1.sh" '/path/to/*.zip' "$old_zip $new_zip"
edit_block "$work/blocks/6-0.sh" "ZIP='/path/to/nightagent-0.2.0.zip'" "ZIP='$new_zip'"

run_block 1-0
expect_not 1-0 STOP
for line in 'sudo works' '^LoadState=loaded' '^ActiveState=active' '^UnitFileState=enabled' '^User=nightagent' '^Linux aarch64'; do expect 1-0 "$line"; done
run_block 1-1
expect 1-1 "^NEW $new_zip"
run_block 2-0
expect 2-0 '^api$'
run_block 3-0
expect 3-0 '"harness":'
run_block 4-0
expect 4-0 '^HTTP 200'
run_block 5-0
expect 5-0 '^NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0$'
run_block 5-1
expect 5-1 'backup/settings.path$'
run_block 6-0
expect 6-0 '^OK harness executable \(fake-claude\)'
expect_not 6-0 '^FAIL'
run_block 7-0
for line in '^active$' '"status":"ok"' '^HTTP 200' '"harness"' '^settings untouched$'; do expect 7-0 "$line"; done
say "installed: $(sudo -u nightagent /opt/nightagent/bin/nightagent version)"
started=$(records | grep '"event":"service.started"' || :)
say "service.started of 0.2.0: $started"
printf '%s\n' "$started" | grep -q '"version":"0.2.0"' || fail 'no service.started of 0.2.0 in the log'
printf '%s\n' "$started" | grep -q '"previous_stop":"none"' || fail 'service.started has no previous_stop none'
run_block 8-0
run_block 8-2
expect 8-2 '^Already moved'
run_block 9-0
expect_not 9-0 'NOT ADDED'
run_block 11-0
for line in '^active$' '^enabled$' '"writable":true'; do expect 11-0 "$line"; done
# The block prints the last 20 lines of the journal, which can reach back
# before this installation; the guide asks for no ERROR since the last start.
awk '/Started nightagent.service/ { n = NR } { line[NR] = $0 } END { for (i = n + 1; i <= NR; i++) print line[i] }' "$work/11-0.out" > "$work/11-0-since.out"
expect_not 11-0-since '^ERROR '
run_json "$before" | jq -e '.steps[0].status == "done"' >/dev/null || fail "0.2.0 lost run $before"
say "0.2.0 still has run $before"
sudo systemctl show nightagent -p NRestarts -p ActiveState

# --- Back to 0.1.1
run_block rollback-0
expect rollback-0 '^active$'
expect rollback-0 '^HTTP 200'
sudo cmp /opt/nightagent/bin/nightagent /root/nightagent-migration/backup/nightagent
say "installed after the rollback: $(sudo -u nightagent /opt/nightagent/bin/nightagent version)"
sleep 6 # one RestartSec: a service that stopped again would show it now
[ "$(systemctl is-active nightagent)" = active ] || fail '0.1.1 does not stay up after the rollback'
sudo systemctl show nightagent -p NRestarts -p ActiveState -p ExecMainStartTimestamp
healthy || fail '0.1.1 does not answer /healthz after the rollback'
run_json "$before" | jq -e '.steps[0].status == "done"' >/dev/null || fail "0.1.1 lost run $before after the rollback"
say "0.1.1 still has run $before"
sudo journalctl -u nightagent --since "@$since" -o cat --no-pager | grep -E 'listening on|^(ERROR|WARN) ' | sed 's/^/    journal: /'
say 'PASS check 1: 0.1.1 -> 0.2.0 by MIGRATION.md, service.started with previous_stop, and back to 0.1.1; the service started each time'
GUEST
