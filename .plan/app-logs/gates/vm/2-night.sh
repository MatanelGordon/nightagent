#!/bin/sh
# Check 2 of tests.md section 6: a night with the stand-in harness and model of
# the release. The service is installed with a schedule two minutes ahead and
# the sample night of the release in its inbox, runs it and its reports, and
# stops. Then `journalctl -u nightagent` and the newest file of the log folder
# must tell the same story: the same records in the same order, with the same
# level, event, run, step, message and field names.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
refuse_used_vm
start=$(date -u -d '+2 minutes' +%H:%M)
settings info '[Sunday, Monday, Tuesday, Wednesday, Thursday, Friday, Saturday]' "$start" > "$work/settings.yaml"
install_new < "$work/settings.yaml"
say "installed: $(sudo -u nightagent /opt/nightagent/bin/nightagent version); the night starts at $start UTC"
for prompt in "$work"/pkg/testdata/sample-night/*.md; do
  put_prompt "${prompt##*/}" "$(cat "$prompt")"
done
wait_for 'the schedule starts the night' 200 journal_has '^INFO run\.started '
run=$(journal | sed -n 's/^INFO run\.started run=\([^ ]*\) .*/\1/p' | head -n 1)
wait_for "run $run finished" 120 run_finished "$run"
step_states "$run" | sed 's/^/    step: /'
reported() { [ "$(journal | grep -cE '^(INFO report\.ready|ERROR report\.failed) ' || :)" -ge 4 ]; }
wait_for 'the reports of the 4 steps that ran' 120 reported
sleep 2
sudo systemctl stop nightagent
journal > "$work/journal.txt"
newest=$(newest_log)
sudo cat "$newest" > "$work/file.jsonl"
say "journal: journalctl -u nightagent since the start, $(wc -l < "$work/journal.txt") lines"
say "log folder:"
log_files | sed 's/^/    /'
say "events of the night, from the file:"
jq -r '.event' "$work/file.jsonl" | uniq -c | sed 's/^/    /'
story "$work/journal.txt" "$work/file.jsonl" > "$work/story.txt"
grep -v '^same ' "$work/story.txt" | sed 's/^/    /' || :
summary=$(tail -n 1 "$work/story.txt")
say "story: $summary"
head -n 2 "$work/journal.txt" | sed 's/^/    journal first: /'
tail -n 2 "$work/journal.txt" | sed 's/^/    journal last:  /'
case "$summary" in
  matched=0\ *) fail 'check 2: nothing to compare' ;;
  *\ journal_only=0\ file_only=0\ *) ;;
  *) fail "check 2: the journal and $newest differ" ;;
esac
grep -q '"event":"run.finished"' "$work/file.jsonl" || fail 'check 2: the file has no run.finished'
grep -q '"event":"service.stopped"' "$work/file.jsonl" || fail 'check 2: the file has no service.stopped'
say "PASS check 2: the journal and the newest log file tell the same story ($summary)"
GUEST
