#!/usr/bin/env bash
# Tests scripts/heavy-lock.sh with short times in a temp folder. Runs the
# script with the same bash as this file, so `bash-3.2 scripts/heavy-lock_test.sh`
# tests it on 3.2. Optional argument: a part of the test names, or 2/3 for the
# second of three shards.
# The tests are called by a name put together at run time (SC2317), jobs are
# scripts for a shell of their own (SC2016), and in "a && b || bad" bad is meant
# for both (SC2015).
# shellcheck disable=SC2317,SC2016,SC2015
set -u

# CI switches the lock off and a caller may hold the real one; neither may leak in.
unset NIGHTAGENT_LOCK_DISABLE NIGHTAGENT_LOCK_HELD NIGHTAGENT_LOCK_COMMAND
unset NIGHTAGENT_LOCK_MAX_WAIT NIGHTAGENT_JOBS GOMAXPROCS JOBS VITEST_MAX_WORKERS
unset MAKEFLAGS MFLAGS MAKELEVEL GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

lock=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)/heavy-lock.sh
tmp=$(mktemp -d "${TMPDIR:-/tmp}/heavy-lock-test.XXXXXX") || exit 1
tmp=$(CDPATH='' cd -- "$tmp" && pwd -P)
only=${1:-}
failed=0
pids=
times='1 3 1 2 2'
old=202001010000
token_a=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
token_b=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export GIT_CEILING_DIRECTORIES=$tmp

finish() {
  local code=$? p
  trap '' INT TERM HUP
  for p in $pids; do kill -TERM "$p" 2>/dev/null; done
  # shellcheck disable=SC2086 # one pid per word
  await 5 none_alive $pids
  for p in $pids; do kill -KILL "$p" 2>/dev/null; done
  rm -rf "$tmp"
  exit "$code"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# --- helpers -----------------------------------------------------------------

# Polls a condition for at most $1 seconds.
await() {
  local left=$(($1 * 10))
  shift
  while ! "$@"; do
    left=$((left - 1))
    [ "$left" -gt 0 ] || return 1
    sleep 0.1
  done
}

none_alive() {
  local p
  for p in "$@"; do
    if kill -0 "$p" 2>/dev/null; then return 1; fi
  done
}
files_gone() {
  local p
  for p in "$@"; do [ ! -e "$p" ] || return 1; done
}
lines_at_least() { [ -f "$1" ] && [ "$(wc -l <"$1")" -ge "$2" ]; }
mtime() { stat -c %Y -- "$1" 2>/dev/null || stat -f %m -- "$1"; }
mtime_recent() { [ "$(mtime "$1")" -gt "$(($(date +%s) - 100))" ]; }
have() { command -v "$1" >/dev/null 2>&1; }

# bad MESSAGE: records why the test fails; the caller returns 1.
bad() {
  why="$*"
  return 1
}

# Starts a wrapper in the background with its own group, so that INT is not
# ignored in it. Output goes to $d/$1, the pid to $pid.
start() {
  local out=$1
  shift
  set -m
  "$BASH" "$lock" "$@" >"$d/$out" 2>&1 </dev/null &
  pid=$!
  set +m
  pids="$pids $pid"
}

# Waits for a wrapper and leaves its exit code in $code: 137 when it hangs.
finish_of() {
  {
    await 45 none_alive "$1" || kill -KILL "$1"
    wait "$1"
    code=$?
  } 2>/dev/null
}

# lock_file TOKEN HOST PID: a lock file as another owner would write it.
lock_file() {
  mkdir -p "$NIGHTAGENT_LOCK_DIR"
  printf '%s\n' other/branch "token=$1" "host=$2" user=someone "pid=$3" \
    started=2027-01-02T16:00:00Z "started_epoch=$(date +%s)" \
    'command=make other' >"$file"
}

# A pid that no longer exists.
dead_pid() {
  sh -c 'exit 0' &
  dead=$!
  wait "$dead"
}

# The job of the overlap tests: a folder is the critical section.
cat >"$tmp/enter.sh" <<'EOF'
if mkdir "$1/inside" 2>/dev/null; then
  sleep 0.3
  rmdir "$1/inside"
else
  echo overlap >>"$1/overlap"
fi
echo done >>"$1/finished"
EOF

# A job with a child, a grandchild and a child in a group of its own.
cat >"$tmp/family.sh" <<'EOF'
sleep 300 &
echo $! >>"$1/family"
sh -c 'sleep 300 & echo $! >>"$1/family"; wait' sh "$1" &
echo $! >>"$1/family"
set -m
sleep 300 &
echo $! >>"$1/family"
set +m
echo $$ >>"$1/family"
wait
EOF

run() {
  local name=$1
  d=$tmp/$name
  mkdir "$d"
  cd "$d" || exit 1
  unset NIGHTAGENT_LOCK_MAX_WAIT
  export NIGHTAGENT_LOCK_DIR=$d/lock NIGHTAGENT_LOCK_TEST_TIMES=$times
  file=$NIGHTAGENT_LOCK_DIR/heavy.lock
  why='' skip=''
  if "t_$name"; then
    if [ -n "$skip" ]; then echo "skip $name ($skip)"; else echo "ok $name"; fi
  else
    failed=1
    echo "FAIL $name: $why"
    for out in "$d"/out*; do
      [ ! -f "$out" ] || { echo "--- ${out##*/}" && LC_ALL=C tr -d '\000-\010\013-\037' <"$out" | head -c 3000; }
    done
  fi
  cd "$tmp" || exit 1
}

# --- one at a time -----------------------------------------------------------

crowd() {
  local n=$1 i mine=''
  for ((i = 0; i < n; i++)); do
    start "out$i" "$BASH" "$tmp/enter.sh" "$d"
    mine="$mine $pid"
  done
  for i in $mine; do
    finish_of "$i"
    [ "$code" = 0 ] || bad "a wrapper ended with $code" || return
  done
  [ ! -e overlap ] || bad 'two jobs ran at once' || return
  [ "$(wc -l <finished)" -eq "$n" ] || bad 'not all jobs ran' || return
  files_gone "$file" || bad 'the lock file is still there'
}
t_two_wrappers() { crowd 2; }
t_five_wrappers() {
  export NIGHTAGENT_LOCK_TEST_TIMES='1 3 1 1 2'
  crowd 5
}
t_waiters_on_a_stale_lock() {
  dead_pid
  lock_file "$token_a" "$(hostname)" "$dead"
  touch -t "$old" "$file"
  export NIGHTAGENT_LOCK_TEST_TIMES='1 3 1 1 2'
  crowd 4 || return
  [ "$(cat out* | grep -c 'reset the lock of other/branch (make other): not updated for')" = 1 ] ||
    bad 'not exactly one reset'
}

# --- file, exit code, output -------------------------------------------------

t_file_and_branch() {
  have git || { skip='no git' && return; }
  git init -q . && git symbolic-ref HEAD refs/heads/feat/some-branch
  start out sh -c 'touch "$1/started"; while [ ! -e "$1/go" ]; do sleep 0.1; done' sh "$d"
  await 10 test -e started || bad 'the job did not start' || return
  cp "$file" out-file
  touch go
  finish_of "$pid"
  [ "$code" = 0 ] || bad "exit $code" || return
  [ "$(sed -n 1p out-file)" = feat/some-branch ] || bad 'line 1 is not the branch' || return
  grep -Eq '^token=[0-9a-f]{32}$' out-file || bad 'no token' || return
  grep -q "^pid=$pid\$" out-file || bad 'wrong pid' || return
  grep -q '^command=sh -c' out-file || bad 'wrong command' || return
  grep -Eq '^started=20[0-9-]{8}T[0-9:]{8}Z$' out-file || bad 'wrong start time' || return
  [ "$(wc -l <out-file)" -eq 8 ] || bad 'not 8 lines' || return
  files_gone "$file" || bad 'the lock file is still there' || return
  [ -z "$(ls -A "$NIGHTAGENT_LOCK_DIR")" ] || bad 'files were left in the folder'
}
t_detached_head() {
  have git || { skip='no git' && return; }
  git init -q . &&
    git -c user.name=test -c user.email=test@example.com commit -q --allow-empty -m one &&
    git checkout -q --detach
  "$BASH" "$lock" cp "$file" out-file
  [ "$(sed -n 1p out-file)" = "$(git rev-parse --short HEAD)" ] || bad 'line 1 is not the commit'
}
t_no_git_repository() {
  mkdir 'some folder' && cd 'some folder' || return
  "$BASH" "$lock" cp "$file" "$d/out-file"
  [ "$(sed -n 1p "$d/out-file")" = 'some folder' ] || bad 'line 1 is not the folder'
}
t_exit_code() {
  "$BASH" "$lock" sh -c 'exit 7' 2>out
  code=$?
  [ "$code" = 7 ] || bad "exit $code" || return
  files_gone "$file" || bad 'the lock file is still there' || return
  "$BASH" "$lock" -- no-such-command-here 2>out
  code=$?
  [ "$code" = 127 ] || bad "exit $code of a missing command" || return
  files_gone "$file" || bad 'the lock file is still there'
}
t_stdin_args_and_umask() {
  (umask 027 && printf 'a b\n' | "$BASH" "$lock" sh -c 'cat; umask; printf "<%s>" "$@"' sh 'x  y' '' '*') >out 2>out2
  [ "$(cat out)" = "a b
$(umask 027 && umask)
<x  y><><*>" ] || bad 'stdin, umask or arguments changed' || return
  [ ! -s out2 ] || bad 'unexpected output'
}
t_usage() {
  "$BASH" "$lock" 2>out
  [ $? = 64 ] || bad 'no command' || return
  "$BASH" "$lock" --wrong true 2>out
  [ $? = 64 ] || bad 'unknown option' || return
  "$BASH" "$lock" --help >out || bad '--help' || return
  NIGHTAGENT_LOCK_MAX_WAIT=soon "$BASH" "$lock" true 2>out
  [ $? = 64 ] || bad 'bad MAX_WAIT' || return
  NIGHTAGENT_JOBS=0 "$BASH" "$lock" true 2>out
  [ $? = 64 ] || bad 'bad JOBS' || return
  (unset HOME NIGHTAGENT_LOCK_DIR && "$BASH" "$lock" true) 2>out
  [ $? = 78 ] || bad 'no HOME' || return
  files_gone "$NIGHTAGENT_LOCK_DIR" || bad 'a folder was made'
}
t_status() {
  [ "$("$BASH" "$lock" --status)" = free ] || bad 'not free' || return
  files_gone "$NIGHTAGENT_LOCK_DIR" || bad '--status made the folder' || return
  lock_file "$token_a" elsewhere 1
  printf 'x=\033[31mred\n' >>"$file"
  "$BASH" "$lock" --status >out || bad "exit $?" || return
  grep -q '^other/branch$' out && grep -q "^token=$token_a\$" out || bad 'file not printed' || return
  grep -q '^x=\[31mred$' out || bad 'control characters printed'
}
t_unusable_folder() {
  mkdir -p "$file"
  NIGHTAGENT_LOCK_MAX_WAIT=3 "$BASH" "$lock" true 2>out
  [ $? = 78 ] || bad 'heavy.lock is a folder' || return
  [ -z "$(ls -A "$file")" ] || bad 'something was put into the folder' || return
  echo x >plain
  NIGHTAGENT_LOCK_DIR=$d/plain/lock "$BASH" "$lock" true 2>out
  [ $? = 78 ] || bad 'the folder cannot be made'
}
t_folder_mode() {
  case $(uname -s) in MINGW* | MSYS* | CYGWIN*) skip='no modes' && return ;; esac
  (umask 022 && "$BASH" "$lock" true)
  # shellcheck disable=SC2012 # stat differs between systems
  [ "$(ls -ld "$NIGHTAGENT_LOCK_DIR" | cut -c1-10)" = drwx------ ] || bad 'not 0700'
}
t_spaces_in_paths() {
  mkdir 'work tree' && cd 'work tree' || return
  if have git; then git init -q . && git symbolic-ref HEAD refs/heads/spaced; fi
  export NIGHTAGENT_LOCK_DIR="$d/lock folder/a b"
  "$BASH" "$lock" cp "$NIGHTAGENT_LOCK_DIR/heavy.lock" "$d/out-file" 2>"$d/out"
  code=$?
  [ "$code" = 0 ] || bad "exit $code" || return
  case $(sed -n 1p "$d/out-file") in spaced | 'work tree') ;; *) bad 'wrong line 1' || return ;; esac
  files_gone "$NIGHTAGENT_LOCK_DIR/heavy.lock" || bad 'the lock file is still there'
}

# --- signals -----------------------------------------------------------------

signal_stops() {
  local sig=$1 want=$2
  start out "$BASH" "$tmp/family.sh" "$d"
  await 10 lines_at_least family 5 || bad 'the job did not start' || return
  kill -s "$sig" "$pid"
  finish_of "$pid"
  [ "$code" = "$want" ] || bad "exit $code" || return
  files_gone "$file" || bad 'the lock file is still there' || return
  # shellcheck disable=SC2046 # one pid per word
  await 1 none_alive $(cat family) || bad 'processes of the job are left' || return
  [ ! -s out ] || bad 'unexpected output'
}
t_int() {
  # A shell started with & ignores INT, and so does all that it starts.
  [ -z "$("$BASH" -c 'kill -INT $$; echo ignored' 2>/dev/null)" ] || { skip='INT is ignored here' && return; }
  signal_stops INT 130
}
t_term() { signal_stops TERM 143; }
t_hup() { signal_stops HUP 129; }
t_stubborn_job() {
  start out sh -c 'trap "" TERM INT; touch "$1/started"; echo $$ >"$1/job"; while :; do sleep 0.2; done' sh "$d"
  await 10 test -s job || bad 'the job did not start' || return
  kill -TERM "$pid"
  finish_of "$pid"
  [ "$code" = 143 ] || bad "exit $code" || return
  none_alive "$(cat job)" || bad 'the job outlived the lock' || return
  files_gone "$file" || bad 'the lock file is still there'
}
t_signal_at_any_moment() {
  local wait_for
  for wait_for in 0 0.02 0.04 0.06 0.08 0.1 0.13 0.16 0.2 0.25 0.3; do
    rm -f job
    start out sh -c 'echo $$ >"$1/job"; exec sleep 300' sh "$d"
    sleep "$wait_for"
    kill -TERM "$pid"
    finish_of "$pid"
    [ "$code" = 143 ] || bad "exit $code after $wait_for s" || return
    files_gone "$file" || bad "lock file left after $wait_for s" || return
    [ ! -s job ] || none_alive "$(cat job)" || bad "job left after $wait_for s" || return
  done
}
t_term_while_waiting() {
  lock_file "$token_a" elsewhere 1
  cp "$file" before
  export NIGHTAGENT_LOCK_TEST_TIMES='30 120 20 20 2'
  start out touch ran
  await 10 grep -q 'waiting for other/branch (make other), held for' out || bad 'no waiting line' || return
  local begin=$SECONDS
  kill -TERM "$pid"
  finish_of "$pid"
  [ "$code" = 143 ] || bad "exit $code" || return
  [ $((SECONDS - begin)) -le 3 ] || bad 'it took too long' || return
  cmp -s before "$file" || bad "the owner's file changed" || return
  files_gone ran || bad 'the job ran'
}
t_kill_9() {
  start out "$BASH" "$tmp/family.sh" "$d"
  await 10 lines_at_least family 5 || bad 'the job did not start' || return
  kill -KILL "$pid"
  finish_of "$pid"
  [ -s "$file" ] || bad 'the file is gone' || return
  # shellcheck disable=SC2046 # one pid per word
  await 15 none_alive $(cat family) || bad 'the heartbeat did not stop the job' || return
  [ -s "$file" ] || bad 'the heartbeat removed the file' || return
  NIGHTAGENT_LOCK_MAX_WAIT=30 "$BASH" "$lock" touch ran 2>out2
  code=$?
  [ "$code" = 0 ] && [ -e ran ] || bad "the later caller ended with $code" || return
  grep -q 'reset the lock of' out2 || bad 'no reset line'
}

# --- stale locks -------------------------------------------------------------

t_two_reaps() {
  dead_pid
  lock_file "$token_a" "$(hostname)" "$dead"
  touch -t "$old" "$file"
  start out1 --reap
  local first=$pid
  start out2 --reap
  finish_of "$first"
  [ "$code" = 0 ] || bad "exit $code" || return
  finish_of "$pid"
  [ "$code" = 0 ] || bad "exit $code" || return
  [ "$(cat out1 out2 | grep -c 'reset the lock')" = 1 ] || bad 'not exactly one reset line' || return
  files_gone "$file" || bad 'the file is still there'
}
t_reap_leaves_a_fresh_lock() {
  "$BASH" "$lock" --reap 2>out || bad 'nothing to do is not an error' || return
  dead_pid
  lock_file "$token_a" "$(hostname)" "$dead"
  cp "$file" before
  "$BASH" "$lock" --reap 2>out || bad "exit $?" || return
  cmp -s before "$file" && [ ! -s out ] || bad 'the fresh lock was touched'
}
# The reaper has judged T stale and holds the claim; then U replaces T. The fake
# head makes the swap at the second look, the one under the claim.
t_late_reset_keeps_the_next_owner() {
  local real
  real=$(command -v head)
  dead_pid
  lock_file "$token_b" "$(hostname)" "$dead"
  touch -t "$old" "$file"
  mv "$file" next
  cp -p next before
  lock_file "$token_a" "$(hostname)" "$dead"
  touch -t "$old" "$file"
  mkdir bin
  cat >bin/head <<EOF
#!/bin/sh
echo x >>"$d/looks"
if [ "\$(wc -l <"$d/looks")" -eq 2 ]; then mv -f "$d/next" "$file"; fi
exec "$real" "\$@"
EOF
  chmod +x bin/head
  PATH=$d/bin:$PATH "$BASH" "$lock" --reap 2>out || bad "exit $?" || return
  files_gone next || bad 'the swap did not happen' || return
  cmp -s before "$file" || bad 'the file of the next owner was removed' || return
  [ ! -s out ] || bad 'it said that it reset something'
}
t_reset_needs_an_unchanged_token() {
  lock_file "$token_a" elsewhere 1
  touch -t "$old" "$file"
  start out --reap
  sleep 0.7
  lock_file "$token_b" elsewhere 1
  touch -t "$old" "$file"
  cp "$file" before
  kill -0 "$pid" 2>/dev/null || bad 'it did not wait for a sign of life' || return
  finish_of "$pid"
  [ "$code" = 0 ] || bad "exit $code" || return
  cmp -s before "$file" || bad 'the file of the next owner was removed'
}
t_heartbeat() {
  start out sh -c 'touch "$1/started"; while [ ! -e "$1/go" ]; do sleep 0.1; done' sh "$d"
  await 10 test -e started || bad 'the job did not start' || return
  touch -t "$old" "$file"
  await 10 mtime_recent "$file" || bad 'the time did not move' || return
  touch go
  finish_of "$pid"
  [ "$code" = 0 ] || bad "exit $code"
}
t_long_job_is_never_reset() {
  start out1 sh -c 'touch "$1/started"; sleep 7; touch "$1/ended"' sh "$d"
  local owner=$pid
  await 10 test -e started || bad 'the job did not start' || return
  start out2 test -e ended
  while [ ! -e ended ] && kill -0 "$owner" 2>/dev/null; do
    "$BASH" "$lock" --reap 2>>out3
    sleep 0.5
  done
  finish_of "$owner"
  [ "$code" = 0 ] || bad "the owner ended with $code" || return
  finish_of "$pid"
  [ "$code" = 0 ] || bad 'the waiter did not wait for the end' || return
  ! cat out2 out3 | grep -q 'reset the lock' || bad 'a living owner was reset'
}
loses_the_lock() {
  start out "$BASH" "$tmp/family.sh" "$d"
  await 10 lines_at_least family 5 || bad 'the job did not start' || return
  "$1"
  finish_of "$pid"
  [ "$code" = 76 ] || bad "exit $code" || return
  grep -q 'heavy-lock: lock lost: ' out || bad 'no message' || return
  # shellcheck disable=SC2046 # one pid per word
  await 1 none_alive $(cat family) || bad 'processes of the job are left'
}
replace_file() {
  rm -f "$file"
  lock_file "$token_b" elsewhere 1
  cp "$file" before
}
delete_file() { rm -f "$file"; }
t_token_replaced() {
  loses_the_lock replace_file || return
  cmp -s before "$file" || bad "the new owner's file changed"
}
t_file_deleted() {
  loses_the_lock delete_file || return
  files_gone "$file" || bad 'the file came back'
}
t_file_deleted_while_usr1_is_ignored() {
  trap '' USR1
  loses_the_lock delete_file
  local result=$?
  trap - USR1
  return "$result"
}
t_empty_file_is_free() {
  mkdir -p "$NIGHTAGENT_LOCK_DIR"
  : >"$file"
  NIGHTAGENT_LOCK_MAX_WAIT=0 "$BASH" "$lock" touch ran 2>out
  code=$?
  [ "$code" = 0 ] && [ -e ran ] || bad "exit $code" || return
  [ ! -s out ] || bad 'unexpected output'
}

# Each kind in a folder of its own and side by side, as every one has to wait.
t_garbage_and_foreign_files() {
  local kind base=$NIGHTAGENT_LOCK_DIR waiting=''
  for kind in binary script huge foreign; do
    NIGHTAGENT_LOCK_DIR=$base/$kind file=$base/$kind/heavy.lock
    mkdir -p "$base/$kind"
    case $kind in
      binary) head -c 3000 /dev/urandom >"$file" ;;
      script) printf '%s\n' '$(touch pwned)' 'token=$(touch pwned)' '`touch pwned`' 'pid=$(touch pwned)' \
        'started_epoch=a[$(touch pwned)]' 'command=$(touch pwned)' >"$file" ;;
      huge) head -c 300000 /dev/zero | tr '\000' x >"$file" ;;
      foreign) lock_file "$token_a" elsewhere 1 ;;
    esac
    cp "$file" "before-$kind"
    NIGHTAGENT_LOCK_MAX_WAIT=1 start "out1-$kind" touch "early-$kind"
    waiting="$waiting $pid"
  done
  for kind in $waiting; do
    finish_of "$kind"
    [ "$code" = 75 ] || bad "a fresh file ended with $code" || return
  done
  waiting=''
  for kind in binary script huge foreign; do
    NIGHTAGENT_LOCK_DIR=$base/$kind file=$base/$kind/heavy.lock
    files_gone "early-$kind" && cmp -s "$file" "before-$kind" || bad "fresh $kind file not respected" || return
    touch -t "$old" "$file"
    NIGHTAGENT_LOCK_MAX_WAIT=30 start "out2-$kind" touch "late-$kind"
    waiting="$waiting $pid"
  done
  for kind in $waiting; do
    finish_of "$kind"
    [ "$code" = 0 ] || bad "an old file ended with $code" || return
  done
  [ "$(cat out2-* | grep -c 'reset the lock of')" = 4 ] || bad 'not four reset lines' || return
  files_gone pwned || bad 'the file was run'
}
t_time_in_the_future() {
  lock_file "$token_a" elsewhere 1
  touch -t 203712312359 "$file"
  NIGHTAGENT_LOCK_MAX_WAIT=40 "$BASH" "$lock" touch ran 2>out
  code=$?
  [ "$code" = 0 ] && [ -e ran ] || bad "exit $code"
}
t_claim_of_a_crashed_reaper() {
  dead_pid
  lock_file "$token_a" "$(hostname)" "$dead"
  touch -t "$old" "$file"
  : >"$file.claim.$token_a.1"
  "$BASH" "$lock" --reap 2>out
  [ -s "$file" ] || bad 'a fresh claim was ignored' || return
  NIGHTAGENT_LOCK_MAX_WAIT=30 "$BASH" "$lock" touch ran 2>out
  code=$?
  [ "$code" = 0 ] && [ -e ran ] || bad "exit $code"
}
t_sweep_of_old_leftovers() {
  mkdir -p "$NIGHTAGENT_LOCK_DIR"
  : >"$file.claim.$token_a.1"
  : >"$file.claim.$token_b.1"
  touch -t "$old" "$file.claim.$token_a.1"
  "$BASH" "$lock" true 2>out || bad "exit $?" || return
  files_gone "$file.claim.$token_a.1" || bad 'an old claim stays' || return
  [ -e "$file.claim.$token_b.1" ] || bad 'a young claim was swept'
}

# --- waiting -----------------------------------------------------------------

t_random_wait() {
  local real
  real=$(command -v sleep)
  lock_file "$token_a" elsewhere 1
  mkdir bin
  printf '#!/bin/sh\necho "$1" >>"%s/waits"\nexec "%s" 0.01\n' "$d" "$real" >bin/sleep
  chmod +x bin/sleep
  unset NIGHTAGENT_LOCK_TEST_TIMES
  PATH=$d/bin:$PATH start out touch ran
  await 40 lines_at_least waits 40 || bad 'not enough waits' || return
  kill -TERM "$pid"
  finish_of "$pid"
  files_gone ran || bad 'the job ran' || return
  awk '!/^[0-9]+$/ || $1 < 10 || $1 > 20 { exit 1 }' waits || bad "outside 10..20: $(tr '\n' ' ' <waits)" || return
  [ "$(sort -u waits | wc -l)" -ge 4 ] || bad 'hardly any different waits'
}
t_max_wait() {
  lock_file "$token_a" elsewhere 1
  export NIGHTAGENT_LOCK_TEST_TIMES='30 120 20 20 2'
  local begin=$SECONDS
  NIGHTAGENT_LOCK_MAX_WAIT=2 "$BASH" "$lock" touch ran 2>out
  code=$?
  [ "$code" = 75 ] || bad "exit $code" || return
  [ $((SECONDS - begin)) -le 6 ] || bad 'the last wait was not cut' || return
  files_gone ran || bad 'the job ran' || return
  [ -s "$file" ] || bad "the owner's file is gone"
}

# --- off switch --------------------------------------------------------------

# Exported variables without those that a shell changes by itself.
vars='env | LC_ALL=C sort | grep -v -e "^_=" -e "^SHLVL=" -e "^OLDPWD=" -e "^NIGHTAGENT_LOCK_DISABLE=" | cksum'
t_disabled() {
  printf 'line\n' | NIGHTAGENT_LOCK_DISABLE=1 "$BASH" "$lock" sh -c 'cat; printf "<%s>" "$@"; exit 9' sh 'x  y' '' >out 2>out2
  code=$?
  [ "$code" = 9 ] || bad "exit $code" || return
  [ "$(cat out)" = 'line
<x  y><>' ] && [ ! -s out2 ] || bad 'wrong output' || return
  [ "$(NIGHTAGENT_LOCK_DISABLE=1 "$BASH" "$lock" nice)" = "$(nice)" ] || bad 'nice changed' || return
  [ "$(NIGHTAGENT_LOCK_DISABLE=1 "$BASH" "$lock" sh -c "$vars")" = "$(sh -c "$vars")" ] || bad 'environment changed' || return
  files_gone "$NIGHTAGENT_LOCK_DIR" || bad 'the folder was made'
}
t_only_1_disables() {
  local value
  for value in 0 true ''; do
    rm -f seen
    NIGHTAGENT_LOCK_DISABLE=$value "$BASH" "$lock" cp "$file" seen 2>out || bad "exit $? with '$value'" || return
    [ -s seen ] || bad "no lock with '$value'" || return
    if [ -n "$value" ]; then
      [ "$(grep -c '^heavy-lock: .*NIGHTAGENT_LOCK_DISABLE' out)" = 1 ] || bad "no warning with '$value'" || return
    else
      [ ! -s out ] || bad 'a warning without a value' || return
    fi
  done
}

# --- nested calls ------------------------------------------------------------

t_nested() {
  export NIGHTAGENT_LOCK_MAX_WAIT=3
  NIGHTAGENT_LOCK_COMMAND='the label' "$BASH" "$lock" "$BASH" "$lock" sh -c \
    'nice >nice; echo "${NIGHTAGENT_LOCK_COMMAND-unset}" >label; cp "$1" seen; exit 5' sh "$file" 2>out
  code=$?
  [ "$code" = 5 ] || bad "exit $code" || return
  [ "$(cat nice)" = "$("$BASH" "$lock" nice)" ] || bad 'nice was applied twice' || return
  [ "$(cat label)" = unset ] || bad 'the label was passed on' || return
  grep -q '^command=the label$' seen || bad 'the label is not in the file'
}
t_nested_make() {
  have make || { skip='no make' && return; }
  export NIGHTAGENT_LOCK_MAX_WAIT=3
  printf 'all: one two\none two:\n\t"%s" "%s" sh -c "sleep 0.2; echo $@ >>ran"\nouter:\n\t"%s" "%s" $(MAKE) all\n' \
    "$BASH" "$lock" "$BASH" "$lock" >Makefile
  grep -q '\$@' Makefile || sed 's/echo  >>ran/echo $@ >>ran/' Makefile >m2
  [ ! -e m2 ] || mv m2 Makefile
  make outer >out 2>&1 || bad "make ended with $?" || return
  make -j2 outer >out 2>&1 || bad "make -j2 ended with $?" || return
  "$BASH" "$lock" make -j2 all >out 2>&1 || bad "the lock around make -j2 ended with $?" || return
  [ "$(wc -l <ran)" -eq 6 ] || bad 'not all targets ran' || return
  files_gone "$file" || bad 'the lock file is still there'
}
t_wrong_held_token() {
  lock_file "$token_a" elsewhere 1
  local held
  for held in "$token_b" 'x' '.*'; do
    NIGHTAGENT_LOCK_HELD=$held NIGHTAGENT_LOCK_MAX_WAIT=0 "$BASH" "$lock" touch ran 2>out
    code=$?
    [ "$code" = 75 ] && files_gone ran || bad "exit $code with a wrong token" || return
  done
}

# --- the job -----------------------------------------------------------------

t_job_limits() {
  local cores half got
  cores=$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu)
  half=$((cores / 2))
  [ "$half" -ge 1 ] || half=1
  local show='echo $GOMAXPROCS $JOBS $NIGHTAGENT_JOBS $VITEST_MAX_WORKERS $RAYON_NUM_THREADS $ROLLDOWN_WORKER_THREADS'
  got=$("$BASH" "$lock" sh -c "$show")
  [ "$got" = "$half $half $half $half $half $half" ] || bad "default: $got" || return
  got=$(NIGHTAGENT_JOBS=3 "$BASH" "$lock" sh -c "$show")
  [ "$got" = '3 3 3 3 3 3' ] || bad "NIGHTAGENT_JOBS=3: $got" || return
  got=$(NIGHTAGENT_JOBS=3 GOMAXPROCS=2 JOBS=9 VITEST_MAX_WORKERS=1 "$BASH" "$lock" sh -c "$show")
  [ "$got" = '2 3 3 1 3 3' ] || bad "smaller values of the caller: $got" || return
  got=$(TOKEN=mine token=mine code=mine "$BASH" "$lock" sh -c 'echo $TOKEN $token $code')
  [ "$got" = 'mine mine mine' ] || bad "variables of the caller changed: $got" || return
  # nice prints no value on macOS, and the ps of BusyBox knows no -p.
  local value='nice 2>/dev/null | grep . || ps -o nice= -p $$' own
  got=$("$BASH" "$lock" sh -c "$value")
  own=$(sh -c "$value")
  [ "$((got))" -gt "$((own))" ] || [ "$((own))" -ge 19 ] || bad "not nice: $got, and $own outside"
}
t_pipe_ends_with_the_job() {
  local begin=$SECONDS
  export NIGHTAGENT_LOCK_TEST_TIMES='30 120 1 2 2'
  "$BASH" "$lock" sh -c 'sleep 300 & echo hello' 2>&1 | cat >out
  [ $((SECONDS - begin)) -le 8 ] || bad 'the pipe stayed open' || return
  [ "$(cat out)" = hello ] || bad 'wrong output'
}
t_no_helper_survives() {
  local real
  real=$(command -v sleep)
  mkdir bin
  printf '#!/bin/sh\necho $$ >>"%s/pids"\nexec "%s" "$@"\n' "$d" "$real" >bin/sleep
  chmod +x bin/sleep
  export NIGHTAGENT_LOCK_TEST_TIMES='30 120 20 20 2'
  PATH=$d/bin:$PATH start out1 "$real" 1
  local owner=$pid
  await 10 test -s "$file" || bad 'no lock' || return
  PATH=$d/bin:$PATH start out2 true
  await 10 grep -q waiting out2 || bad 'it does not wait' || return
  kill -TERM "$pid"
  finish_of "$pid"
  finish_of "$owner"
  [ "$code" = 0 ] || bad "exit $code" || return
  lines_at_least pids 2 || bad 'the fake sleep was not used' || return
  # shellcheck disable=SC2046 # one pid per word
  none_alive $(cat pids) || bad 'a sleep was left'
}
t_closed_streams() {
  [ "$("$BASH" "$lock" echo hello 2>&-)" = hello ] || bad 'stderr closed' || return
  [ "$("$BASH" "$lock" echo hello <&- 2>out)" = hello ] || bad 'stdin closed' || return
  files_gone "$file" || bad 'the lock file is still there'
}
t_relative_folder() {
  mkdir sub
  NIGHTAGENT_LOCK_DIR=lock NIGHTAGENT_LOCK_MAX_WAIT=1 "$BASH" "$lock" \
    sh -c 'cd sub && "$@"' sh "$BASH" "$lock" touch ran 2>out || bad "exit $?" || return
  [ -e sub/ran ] && files_gone sub/lock || bad 'the nested call used another folder'
}
t_child_left_behind() {
  start out1 sh -c 'sh -c "trap \"\" TERM; while :; do sleep 0.2; done" & echo $! >"$1/child"; sleep 0.3' sh "$d"
  local owner=$pid
  await 10 test -s child || bad 'the job did not start' || return
  start out2 sh -c '! kill -0 "$(cat "$1/child")" 2>/dev/null' sh "$d"
  finish_of "$owner"
  [ "$code" = 0 ] || bad "exit $code" || return
  finish_of "$pid"
  [ "$code" = 0 ] || bad 'the child lived on under the next lock'
}

# --- running them ------------------------------------------------------------

# Without an argument, four shards run side by side: the tests mostly sleep. Each has a
# process group of its own (set -m), because a plain background job ignores INT.
shards=4
if [ -z "$only" ]; then
  set -m
  for ((i = 1; i <= shards; i++)); do
    "$BASH" "$0" "$i/$shards" >"$tmp/shard$i" 2>&1 </dev/null &
    pids="$pids $!"
  done
  set +m
  i=0
  for pid in $pids; do
    i=$((i + 1))
    wait "$pid" || failed=1
    cat "$tmp/shard$i"
  done
  exit "$failed"
fi

count=0
# shellcheck disable=SC2013 # function names have no spaces
for name in $(sed -n 's/^t_\([a-z0-9_]*\)().*/\1/p' "$0"); do
  count=$((count + 1))
  case $only in
    [1-9]/[1-9]) [ $((count % ${only#*/})) -ne $((${only%/*} % ${only#*/})) ] || run "$name" ;;
    *) case $name in *"$only"*) run "$name" ;; esac ;;
  esac
done
exit "$failed"
