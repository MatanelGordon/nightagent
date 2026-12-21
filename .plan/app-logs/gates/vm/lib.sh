# Shared by the VM checks of tests.md section 6. Each check sources this file on
# the Mac from the repository root, then calls guest with its VM part on stdin.
# guest sends this file and that part to the Lima VM, so the functions below
# exist on both sides; the VM part runs in bash as the Lima user, with sudo.
#
# NIGHTAGENT_VM names the VM (nightagent-logs). NIGHTAGENT_VM_KEEP=1 leaves the
# installation in place after a check, for a look by hand; the next check then
# refuses to start until vm_cleanup ran.

vm_name=${NIGHTAGENT_VM:-nightagent-logs}
vm_port=18471      # the service
vm_model_port=18491 # fake-vllm
vm_config=/opt/nightagent/config
vm_share=$vm_config/share
vm_logs=$vm_share/logs

say() { printf '%s\n' "$*"; }
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# --- On the Mac

host_setup() {
  [ -f config.go ] || fail 'Run this from the repository root.'
  repo=$(pwd -P)
  lib=$repo/.plan/app-logs/gates/vm/lib.sh
  new_zip=$(python3 .plan/harness/gates/release-zip.py) || fail 'Build the release first: make dist with Go 1.26.11.'
  # This branch replaced release/nightagent-0.1.1.zip with 0.2.0. The main
  # branch still has it, and NIGHTAGENT_OLD_ZIP can name it.
  old_zip=${NIGHTAGENT_OLD_ZIP:-$repo/release/nightagent-0.1.1.zip}
}

# need_old_zip: only the migration check installs 0.1.1.
need_old_zip() {
  python3 -c 'import sys, zipfile; zipfile.ZipFile(sys.argv[1]).close()' "$old_zip" 2>/dev/null ||
    fail "$old_zip is not a zip. Set NIGHTAGENT_OLD_ZIP to release 0.1.1, such as the one of the main branch after git lfs pull."
}

# guest ARGS... < VM-PART: runs lib.sh and the VM part in the VM. The script is
# copied first, so that commands in it cannot read the rest of it from stdin.
guest() {
  { printf 'NIGHTAGENT_VM_KEEP=%s\n' "${NIGHTAGENT_VM_KEEP:-}"; cat "$lib"; printf '\nguest_setup "$@"\nshift 3\n'; cat; } |
    limactl shell --workdir /tmp "$vm_name" bash -c '
      script=$(mktemp /tmp/nightagent-vm-check.XXXXXX.sh)
      cat > "$script"
      bash -euo pipefail "$script" "$@" </dev/null
      status=$?
      rm -f "$script"
      exit "$status"' bash "$repo" "$new_zip" "$old_zip" "$@"
}

# --- In the VM

guest_setup() {
  repo=$1 new_zip=$2 old_zip=$3
  work=$(mktemp -d /tmp/nightagent-vm-check.XXXXXX)
  chmod 755 "$work"
}

# The VM must not have NightAgent already: the checks remove it at the end.
refuse_used_vm() {
  if [ -e /opt/nightagent ] || id nightagent >/dev/null 2>&1 || [ -e /etc/systemd/system/nightagent.service ]; then
    fail 'The VM already has NightAgent. Remove it first (vm_cleanup), or use a fresh VM.'
  fi
  trap 'vm_cleanup' EXIT
}

# Removes every service, user, mount and file that a check made.
vm_cleanup() {
  status=$?
  set +e
  if [ "${NIGHTAGENT_VM_KEEP:-}" = 1 ]; then
    say "KEEP: left the installation in place ($work)"
    exit "$status"
  fi
  sudo systemctl disable --now nightagent >/dev/null 2>&1
  sudo systemctl stop nightagent-vmcheck-vllm >/dev/null 2>&1
  [ ! -d "$vm_logs" ] || sudo chattr -R -i "$vm_logs" 2>/dev/null
  findmnt -rn -o TARGET | grep '^/opt/nightagent' | sort -r | while read -r target; do sudo umount "$target"; done
  sudo rm -rf /etc/systemd/system/nightagent.service /etc/systemd/system/nightagent.service.d \
    /opt/nightagent /root/nightagent-migration /run/nightagent-migration.env
  sudo systemctl daemon-reload
  sudo systemctl reset-failed nightagent nightagent-vmcheck-vllm >/dev/null 2>&1
  if id nightagent >/dev/null 2>&1; then sudo userdel -r nightagent >/dev/null 2>&1; fi
  if getent group nightagent >/dev/null; then sudo groupdel nightagent; fi
  # Also the work folders that an earlier check with NIGHTAGENT_VM_KEEP=1 left.
  sudo rm -rf /var/lib/nightagent "$work" /tmp/nightagent-vm-check.*
  left=$( { ls -d /opt/nightagent /var/lib/nightagent /etc/systemd/system/nightagent.service /tmp/nightagent-vm-check.*/ 2>/dev/null; id -un nightagent 2>/dev/null; findmnt -rn -o TARGET | grep '^/opt/nightagent'; } || :)
  if [ -n "$left" ]; then say "CLEANUP left: $left"; else say 'CLEANUP: no service, user, mount or file of the check is left'; fi
  exit "$status"
}

# unpack ZIP FOLDER: extracts with the modes of the zip, as unzip does. The VM has no unzip.
unpack() {
  python3 - "$1" "$2" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    for entry in bundle.infolist():
        path = bundle.extract(entry, sys.argv[2])
        mode = (entry.external_attr >> 16) & 0o777
        if mode and not entry.is_dir():
            os.chmod(path, mode)
PY
}

# settings LEVEL [DAYS START]: the settings file of a check, with the stand-in harness.
settings() {
  cat <<YAML
schedule:
  timezone: UTC
  days: ${2:-[]}
  start: '${3:-17:00}'
  stop_after: ''
budget:
  retry_minutes: 0.005
  backoff: 30ms
  max_retries: 1
chains:
  max_parallel_chains: 2
harness:
  command: [/opt/nightagent/bin/fake-claude, -p, '{prompt}']
  timeout: 2m
report:
  url: http://127.0.0.1:$vm_model_port
  model: vm-check
logs:
  level: $1
server:
  bind: 127.0.0.1
  port: $vm_port
YAML
}

# put_settings < YAML: the settings file, owned by the service account as the installer makes it.
put_settings() {
  cat > "$work/nightagent.yaml"
  sudo install -m 0600 -o nightagent -g nightagent "$work/nightagent.yaml" "$vm_config/nightagent.yaml"
}

# install_new < YAML: installs the release as the service with these settings and starts it.
install_new() {
  install_release
  put_settings
  fake_state
  start_model
  start_service
}

# install_release: installs the 0.2.0 release as the service, without starting it.
install_release() {
  unpack "$new_zip" "$work/pkg"
  sudo sh "$work/pkg/install.sh" --no-import-claude > "$work/install.txt" 2>&1 || { cat "$work/install.txt"; fail 'install.sh failed'; }
  # The release carries no stand-ins for Claude and vLLM. The checks build them from its source.
  sh "$work/pkg/dev.sh" sh -eu -c 'for fake in fake-claude fake-vllm; do go build -mod=vendor -trimpath -o "build/$fake" "./testdata/$fake"; done'
  sudo install -m 0755 "$work/pkg/src/build/fake-claude" "$work/pkg/src/build/fake-vllm" /opt/nightagent/bin/
}

# fake_state: a folder for the sessions of fake-claude, named in nightagent.env.
fake_state() {
  sudo install -d -m 0750 -o nightagent -g nightagent /var/lib/nightagent/fake-claude
  printf 'FAKE_CLAUDE_STATE=/var/lib/nightagent/fake-claude\n' | sudo tee -a "$vm_config/nightagent.env" >/dev/null
}

# start_model: fake-vllm of the release as a transient unit, for the reports.
start_model() {
  sudo systemd-run --quiet --unit nightagent-vmcheck-vllm -p User=nobody \
    /opt/nightagent/bin/fake-vllm -address "127.0.0.1:$vm_model_port"
}

# start_service: starts it and waits for /healthz. since is the second before
# the start, for the journal.
start_service() {
  since=$(date +%s)
  sleep 1
  sudo systemctl start nightagent
  wait_for 'the service answers /healthz' 30 healthy
}

healthy() { curl -fsS --noproxy '*' "http://127.0.0.1:$vm_port/healthz" 2>/dev/null | grep -q '"ok"'; }

# wait_for WHAT SECONDS COMMAND...: runs the command every half second until it succeeds.
wait_for() {
  what=$1 seconds=$2
  shift 2
  end=$(( $(date +%s) + seconds ))
  until "$@"; do
    [ "$(date +%s)" -lt "$end" ] || fail "waited ${seconds}s, but not: $what"
    sleep 0.5
  done
}

# api METHOD PATH [BODY]: one call of the HTTP API; prints the answer.
api() {
  if [ "$1" = GET ]; then
    curl -fsS --noproxy '*' "http://127.0.0.1:$vm_port/api/$2"
  else
    body=${3-}
    [ -n "$body" ] || body='{}'
    curl -fsS --noproxy '*' -X "$1" -H 'Content-Type: application/json' -d "$body" "http://127.0.0.1:$vm_port/api/$2"
  fi
}

# put_prompt NAME TEXT: saves a prompt in the inbox through the API.
put_prompt() {
  api PUT "prompts/$1" "$(jq -cn --arg content "$2" '{content: $content, original: ""}')" >/dev/null
}

# start_run: starts the inbox as a run and prints its id.
start_run() { api POST runs | jq -r .id; }

# run_json RUN: the run as /api/status has it. 0.1.1 has no /api/runs/RUN.
run_json() { api GET status | jq -e --arg id "$1" '.runs[] | select(.id == $id)'; }

run_finished() { run_json "$1" 2>/dev/null | jq -e '.finished | startswith("0001") | not' >/dev/null; }

# step_states RUN: one line per step, "name status attempts waits".
step_states() { run_json "$1" | jq -r '.steps[] | "\(.name) \(.status) attempts=\(.attempts) waits=\(.waits)"'; }

# journal: the readable lines that NightAgent wrote to the journal since $since,
# without the lines of systemd itself.
journal() {
  sudo journalctl -u nightagent --since "@$since" -o json --no-pager |
    jq -r 'select(._PID != "1") | .MESSAGE | if type == "array" then implode else . end'
}

# journal_has REGEX [COUNT]: the journal since $since has COUNT (1) lines like this.
journal_has() { [ "$(journal | grep -cE "$1" || :)" -ge "${2:-1}" ]; }

# records: every record of the log files, oldest first.
records() { sudo sh -c "cat $vm_logs/nightagent-*.jsonl"; }

# log_files: the files of the log folder with owner, mode and size, oldest first.
log_files() { sudo sh -c "cd $vm_logs && stat -c '%n %U:%G %a %s' nightagent-*.jsonl"; }

newest_log() { sudo sh -c "ls -1 $vm_logs/nightagent-*.jsonl" | tail -n 1; }

# story JOURNAL FILE: lines up the journal with the records of the file, in order.
# Prints "same N" for each record that is in both, "journal-only LINE" and
# "file-only RECORD", then a summary line "matched=N journal_only=N file_only=N".
# A record matches a journal line when level, event, run, step, schedule and
# message are the same and the fields have the same names in the same order.
story() {
  python3 - "$1" "$2" <<'PY'
import json, re, sys

def plain(value):
    text = value if isinstance(value, str) else json.dumps(value)
    return text if re.fullmatch(r'[^\s"=]+', text) else json.dumps(text, ensure_ascii=False)

def head(record):
    words = [record["level"].upper(), record["event"]]
    for key in ("run", "step", "schedule"):
        if record.get(key):
            words.append(key + "=" + plain(record[key]))
    words.append(record["message"])
    return " ".join(words)

field = re.compile(r'([a-z_]+)=("(?:[^"\\]|\\.)*"|\S+)')
def same(line, record):
    start = head(record)
    if line == start:
        return not record.get("data") and "repeats" not in record
    if not line.startswith(start + " · "):
        return False
    names = [name for name, _ in field.findall(line[len(start) + 3:])]
    wanted = list(record.get("data", {}))
    if "repeats" in record:
        wanted += ["repeats", "since", "until"]
    return names == wanted

kind = re.compile(r'^(ERROR|WARN|INFO|DEBUG) [a-z_]+\.[a-z_]+ ')
journal = [line.rstrip("\n") for line in open(sys.argv[1], encoding="utf-8")]
other = [line for line in journal if not kind.match(line)]
journal = [line for line in journal if kind.match(line)]
records = [json.loads(line) for line in open(sys.argv[2], encoding="utf-8") if line.strip()]
i = matched = journal_only = file_only = 0
for line in journal:
    if i < len(records) and same(line, records[i]):
        print("same", head(records[i])[:160])
        i += 1
        matched += 1
    else:
        print("journal-only", line[:300])
        journal_only += 1
for record in records[i:]:
    print("file-only", json.dumps(record)[:300])
    file_only += 1
for line in other:
    print("not-a-record", line[:300])
print(f"matched={matched} journal_only={journal_only} file_only={file_only} not_records={len(other)}")
PY
}

# check_gap ERROR: after a time in which the log could not be written, the
# journal has one log.write_failed and one log.write_resumed, the files one
# log.write_resumed, and its missed is the number of records that only the
# journal has. log.write_failed is about the log itself and is never counted.
check_gap() {
  journal > "$work/journal.txt"
  records > "$work/file.jsonl"
  story "$work/journal.txt" "$work/file.jsonl" > "$work/story.txt"
  grep -v '^same ' "$work/story.txt" | sed 's/^/    /' || :
  failed=$(grep -c '^ERROR log\.write_failed ' "$work/journal.txt" || :)
  resumed=$(grep -c '^WARN log\.write_resumed ' "$work/journal.txt" || :)
  in_file=$(grep -c '"event":"log.write_resumed"' "$work/file.jsonl" || :)
  missed=$(jq -r 'select(.event == "log.write_resumed") | .data.missed' "$work/file.jsonl" | tr '\n' ' ' | sed 's/ $//')
  only=$(grep '^journal-only ' "$work/story.txt" | grep -vc '^journal-only ERROR log\.write_failed ' || :)
  file_only=$(grep -c '^file-only ' "$work/story.txt" || :)
  say "journal: log.write_failed x$failed, log.write_resumed x$resumed; files: log.write_resumed x$in_file with missed=$missed; records only in the journal: $only; only in the files: $file_only"
  grep -E '^(ERROR log\.write_failed|WARN log\.write_resumed) ' "$work/journal.txt" | sed 's/^/    journal: /'
  [ "$failed" = 1 ] && [ "$resumed" = 1 ] && [ "$in_file" = 1 ] || fail 'expected one log.write_failed and one log.write_resumed'
  [ "$missed" = "$only" ] || fail "log.write_resumed says missed=$missed, but the journal has $only records that the files lack"
  [ "$file_only" = 0 ] || fail 'the files have records that the journal lacks'
  [ "$only" -gt 0 ] || fail 'no record fell into the gap, so the check proves nothing'
  grep '^WARN log\.write_resumed ' "$work/journal.txt" | grep -qi "$1" || fail "log.write_resumed does not name the error: $1"
  after=$(sed -n '/"event":"log.write_resumed"/,$p' "$work/file.jsonl" | jq -r '.event' | tail -n +2 | tr '\n' ' ')
  say "in the files after log.write_resumed: $after"
  case "$after" in *run.finished*) ;; *) fail 'the run did not go on into the files after log.write_resumed' ;; esac
}

# migration_blocks GUIDE FOLDER: writes each sh block of docs/MIGRATION.md to
# FOLDER as STEP-N.sh, numbered from 0 within its step: 6-0.sh is the first
# block of step 6, rollback-0.sh the one of Roll back.
migration_blocks() {
  python3 - "$1" "$2" <<'PY'
import os, re, sys
os.makedirs(sys.argv[2], exist_ok=True)
key, counts, block = None, {}, None
for line in open(sys.argv[1], encoding="utf-8"):
    if block is not None:
        if line.startswith("```"):
            n = counts.get(key, 0)
            counts[key] = n + 1
            with open(os.path.join(sys.argv[2], f"{key}-{n}.sh"), "w", encoding="utf-8") as out:
                out.write("".join(block))
            block = None
        else:
            block.append(line)
        continue
    step = re.match(r"### (\d+)\. ", line)
    if step:
        key = step.group(1)
    elif line.startswith("## "):
        key = {"## Roll back": "rollback"}.get(line.strip(), re.sub(r"\W+", "-", line[3:].strip().lower()))
    elif line.startswith("```sh") and key:
        block = []
print(" ".join(f"{k}:{v}" for k, v in counts.items()))
PY
}

# edit_block FILE OLD NEW: changes a value that the guide marks as one to change.
# Fails unless OLD is in the block exactly once.
edit_block() {
  python3 - "$@" <<'PY'
import sys
path, old, new = sys.argv[1:]
text = open(path, encoding="utf-8").read()
if text.count(old) != 1:
    sys.exit(f"{path}: expected {old!r} once, found it {text.count(old)} times")
open(path, "w", encoding="utf-8").write(text.replace(old, new))
PY
}

# run_block NAME: runs that block of the guide as it is, as the operator, and
# prints its output. The output stays in $work/NAME.out for expect.
run_block() {
  say "--- MIGRATION.md block $1"
  block_status=0
  sh "$work/blocks/$1.sh" > "$work/$1.out" 2>&1 || block_status=$?
  sed 's/^/    /' "$work/$1.out"
  say "    (exit $block_status)"
}

# expect NAME REGEX: the output of that block has a line like this.
expect() { grep -qE -- "$2" "$work/$1.out" || fail "block $1: no line like /$2/"; }
expect_not() { if grep -qE -- "$2" "$work/$1.out"; then fail "block $1: a line like /$2/"; fi; }
