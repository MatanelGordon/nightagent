#!/usr/bin/env bash
# Runs one heavy job (build, test, compile) at a time on this machine, for all
# sessions and worktrees:
#
#   bash scripts/heavy-lock.sh [--] COMMAND [ARG...]
#
# The lock is the file heavy.lock in $NIGHTAGENT_LOCK_DIR. heavy-lock.ps1 uses
# the same file, so a change of the format or of the steps goes into both.
# NIGHTAGENT_LOCK_DISABLE=1 switches all of it off.
#
# Must run on bash 3.2 and with BSD tools. Globals start with hl_, and no
# function that is active when the job starts has locals: bash would pass a
# changed value on to the job when the caller exports a variable of that name.
set -u

usage() {
  echo 'usage: heavy-lock.sh [--] COMMAND [ARG...] | --reap | --status'
  echo 'Runs COMMAND when no other heavy job runs. --reap resets a stale lock, --status prints it.'
  echo 'Environment: NIGHTAGENT_LOCK_DISABLE=1, NIGHTAGENT_LOCK_DIR, NIGHTAGENT_LOCK_MAX_WAIT, NIGHTAGENT_JOBS'
}

hl_err=2
say() { printf 'heavy-lock: %s\n' "$*" >&"$hl_err"; }
die() {
  hl_status=$1
  shift
  say "$*"
  exit "$hl_status"
}

# --- settings ----------------------------------------------------------------

is_number() {
  case $1 in '' | *[!0123456789]*) return 1 ;; esac
  [ "${#1}" -le 12 ]
}
is_positive() { is_number "$1" && [ "$((10#$1))" -gt 0 ]; }
is_token() { [[ $1 =~ ^[0123456789abcdef]{16,64}$ ]]; }

# Half the cores. nproc would take OpenMP's limits for the number of cores.
default_jobs() {
  local n
  n=$(OMP_NUM_THREADS='' OMP_THREAD_LIMIT='' nproc 2>/dev/null) ||
    n=$(getconf _NPROCESSORS_ONLN 2>/dev/null) || n=$(sysctl -n hw.ncpu 2>/dev/null)
  is_positive "$n" || n=1
  echo $((n > 1 ? n / 2 : 1))
}

read_settings() {
  local times=${NIGHTAGENT_LOCK_TEST_TIMES:-30 120 10 20 10}
  [[ $times =~ ^[0-9]{1,6}(\ [0-9]{1,6}){4}$ ]] || die 64 'NIGHTAGENT_LOCK_TEST_TIMES needs five whole numbers'
  # shellcheck disable=SC2086 # five words
  set -- $times
  hl_beat=$1 hl_stale=$2 hl_min=$3 hl_max=$4 hl_grace=$5
  hl_confirm=$((hl_beat + 5))
  [ -z "${NIGHTAGENT_LOCK_TEST_TIMES:-}" ] || hl_confirm=$((hl_beat + 1))

  hl_begin=$SECONDS
  hl_max_wait=${NIGHTAGENT_LOCK_MAX_WAIT:-}
  if [ -n "$hl_max_wait" ]; then
    is_number "$hl_max_wait" || die 64 'NIGHTAGENT_LOCK_MAX_WAIT must be whole seconds'
    hl_max_wait=$((10#$hl_max_wait))
  fi

  hl_jobs=${NIGHTAGENT_JOBS:-$(default_jobs)}
  is_positive "$hl_jobs" || die 64 'NIGHTAGENT_JOBS must be a positive whole number'
  hl_jobs=$((10#$hl_jobs))
}

find_folder() {
  # A nested call may run in another folder and must find the same lock.
  case ${NIGHTAGENT_LOCK_DIR:-/} in
    /* | [A-Za-z]:*) ;;
    *) NIGHTAGENT_LOCK_DIR=$PWD/$NIGHTAGENT_LOCK_DIR ;;
  esac
  [ -n "${NIGHTAGENT_LOCK_DIR:-${HOME:-}}" ] || die 78 'HOME is not set; set NIGHTAGENT_LOCK_DIR'
  hl_dir=${NIGHTAGENT_LOCK_DIR:-$HOME/.tmp/nightagent}
  hl_file=$hl_dir/heavy.lock
  hl_this_host=$(one_line "$(hostname 2>/dev/null || uname -n)")
  if stat -c %Y / >/dev/null 2>&1; then hl_stat=(-c '%Y %s'); else hl_stat=(-f '%m %z'); fi
}

# --- signals and sleeping ----------------------------------------------------

hl_hold='' hl_pending='' hl_signal=TERM hl_nap=''
hl_job='' hl_strays='' hl_heart='' hl_token='' hl_mine='' hl_lost='' hl_tmp=''

# on_signal NAME EXIT_CODE. The EXIT trap does the work.
on_signal() {
  # Between a fork and the note of its pid nobody could stop the new process.
  if [ -n "$hl_hold" ]; then
    hl_pending="$*"
    return
  fi
  trap '' INT TERM HUP QUIT USR1
  [ "$1" != INT ] || hl_signal=INT
  [ "$1" != USR1 ] || lock_is_lost
  exit "$2"
}
release_signals() {
  hl_hold=''
  # shellcheck disable=SC2086 # two words
  [ -z "$hl_pending" ] || on_signal $hl_pending
}
lock_is_lost() {
  hl_lost=1
  say "lock lost: $hl_file is gone or belongs to another job; stopping this one"
}
set_traps() {
  trap cleanup EXIT
  trap 'on_signal INT 130' INT
  trap 'on_signal TERM 143' TERM
  trap 'on_signal HUP 129' HUP
  trap 'on_signal QUIT 131' QUIT
  trap 'on_signal USR1 76' USR1
  # A closed stderr must not end the wrapper before its job.
  trap : PIPE
}

# bash runs a trap only after a foreground command, but at once during wait.
nap() {
  hl_hold=1
  sleep "$1" >/dev/null 2>&1 19>&- &
  hl_nap=$!
  release_signals
  wait "$hl_nap"
  hl_nap=''
}

# --- the lock file -----------------------------------------------------------

# Puts the lock file into hl_id, hl_mtime, hl_branch and so on. Fails when there
# is none. Nothing in the file is trusted, only compared and printed.
look() {
  local state text line count=0
  hl_id='' hl_branch=unknown hl_command=unknown hl_host='' hl_pid='' hl_since='' hl_first_line=''
  state=$(stat "${hl_stat[@]}" "$hl_file" 2>/dev/null) || return 1
  hl_mtime=${state% *} hl_size=${state#* }
  hl_id=invalid-$hl_mtime-$hl_size
  [ "$hl_size" != 0 ] || return 0
  text=$(head -c 8192 "$hl_file" 2>/dev/null | LC_ALL=C tr -d '\000\r')
  [ -n "$text" ] || [ -e "$hl_file" ] || return 1
  while [ -n "$text" ] && [ "$count" -lt 40 ]; do
    line=${text%%$'\n'*}
    case $text in *$'\n'*) text=${text#*$'\n'} ;; *) text='' ;; esac
    count=$((count + 1))
    line=${line:0:220}
    line=${line//[[:cntrl:]]/}
    [ "$count" -gt 1 ] || hl_first_line=$line
    case $line in
      token=*) ! is_token "${line#*=}" || hl_id=${line#*=} ;;
      host=*) hl_host=${line#*=} ;;
      pid=*) hl_pid=${line#*=} ;;
      started_epoch=*) hl_since=${line#*=} ;;
      command=*) hl_command=${line#*=} ;;
    esac
  done
  case $hl_id in
    invalid-*) hl_command=unknown hl_host='' hl_since='' ;;
    *) hl_branch=${hl_first_line:-unknown} ;;
  esac
}

still_ours() { look && [ "$hl_id" = "$hl_token" ]; }

# Waiting does not repair a folder in this place. The last test is for a file
# that went away in between.
require_plain_file() {
  [ ! -e "$hl_file" ] || [ -f "$hl_file" ] || [ ! -e "$hl_file" ] || die 78 "$hl_file is not a plain file"
}

prepare_folder() {
  (umask 077 && mkdir -p -- "$hl_dir") 2>/dev/null
  [ -d "$hl_dir" ] || die 78 "cannot make the folder $hl_dir"
  require_plain_file
  write_file || die 78 "cannot write in $hl_dir"
  ln "$hl_tmp" "$hl_tmp.link" 2>/dev/null || die 78 "$hl_dir does not support hard links"
  rm -f "$hl_tmp" "$hl_tmp.link"
  # -mmin and not -mtime: BSD find rounds days up.
  find "$hl_dir" -maxdepth 1 -type f -name 'heavy.lock.*' -mmin +1440 -exec rm -f {} + 2>/dev/null
}

one_line() {
  local value=${1:0:200}
  printf '%s' "${value//[[:cntrl:]]/ }"
}
describe_self() {
  local branch
  branch=$(git symbolic-ref --short -q HEAD 2>/dev/null) ||
    branch=$(git rev-parse --short HEAD 2>/dev/null) || branch=${PWD##*/}
  hl_self=$(one_line "${branch:-/}")
  hl_label=$(one_line "$1")
  hl_user=$(one_line "$(id -un 2>/dev/null)")
  hl_token=$(od -An -N16 -tx1 /dev/urandom 2>/dev/null | tr -d ' \n')
  is_token "$hl_token" || die 78 'cannot read /dev/urandom'
  hl_tmp=$hl_file.tmp.$hl_token
}
write_file() {
  local started
  started=$(date -u '+%Y-%m-%dT%H:%M:%SZ %s')
  (umask 077 && printf '%s\n' "$hl_self" "token=$hl_token" "host=$hl_this_host" "user=$hl_user" \
    "pid=$$" "started=${started% *}" "started_epoch=${started#* }" "command=$hl_label" >"$hl_tmp") 2>/dev/null
}
# ln fails when the target exists, so only one caller wins and nobody can read
# half a file.
place_file() {
  [ ! -e "$hl_file" ] || return 1
  write_file || die 78 "cannot write in $hl_dir"
  ln "$hl_tmp" "$hl_file" 2>/dev/null
  hl_placed=$?
  rm -f "$hl_tmp"
  return "$hl_placed"
}

# --- removing it -------------------------------------------------------------

# remove_file ID [MTIME]: the only place that removes the lock file, and only
# while this process holds the claim for ID. So a late remover cannot hit the
# file of the next owner. Returns 0 removed, 1 someone else is at it, 2 the file
# is not the expected one any more.
remove_file() {
  local id=$1 n=1 claim made result=2
  while claim=$hl_file.claim.$id.$n && ! (set -C && : >"$claim") 2>/dev/null; do
    made=$(stat "${hl_stat[@]}" "$claim" 2>/dev/null) || return 1
    look && [ "$hl_id" = "$id" ] || return 2
    # Only a maker that crashed leaves a claim this long.
    [ $(($(date +%s) - ${made% *})) -gt "$hl_stale" ] || return 1
    n=$((n + 1))
  done
  if look && [ "$hl_id" = "$id" ] && [ "${2:-$hl_mtime}" = "$hl_mtime" ]; then
    rm -f "$hl_file" 2>/dev/null
    result=$?
  fi
  rm -f "$claim"
  return "$result"
}

owner_gone() {
  [ -n "$hl_host" ] && [ "$hl_host" = "$hl_this_host" ] || return 1
  is_positive "$hl_pid" || return 1
  # There, the .ps1 writes Windows pids, which this kill does not know.
  case $(uname -s) in MINGW* | MSYS* | CYGWIN*) return 1 ;; esac
  case $(LC_ALL=C && kill -0 "$hl_pid" 2>&1) in *'No such process'*) return 0 ;; esac
  return 1
}

# After look: removes an empty or stale file. Returns like remove_file, and 1
# when the lock is held.
reset_if_stale() {
  local id=$hl_id mtime=$hl_mtime size=$hl_size age result
  age=$(($(date +%s) - mtime))
  if [ "$size" != 0 ]; then
    # The clock went back: count the stale time from now on.
    [ "$age" -ge "-$hl_stale" ] || touch -c "$hl_file" 2>/dev/null
    [ "$age" -gt "$hl_stale" ] || return 1
    if ! owner_gone; then
      # After a sleep of the machine the file looks old until the next heartbeat.
      time_left "$hl_confirm" || return 1
      nap "$hl_confirm"
      look && [ "$hl_id" = "$id" ] || return 2
      [ "$hl_mtime" = "$mtime" ] || return 1
      age=$((age + hl_confirm))
    fi
  fi
  hl_hold=1 # a signal must not leave the claim behind
  remove_file "$id" "$mtime"
  result=$?
  [ "$result" != 0 ] || [ "$size" = 0 ] ||
    say "reset the lock of $hl_branch ($hl_command): not updated for ${age}s"
  release_signals
  return "$result"
}

# shellcheck disable=SC2317 # called from the EXIT trap
release() {
  local tries=0
  # By token and not by hl_mine: a signal can come right after the ln.
  while still_ours; do
    ! remove_file "$hl_token" || return 0
    # A reaper may hold the claim for a moment, until it sees that the file is fresh.
    tries=$((tries + 1))
    if [ "$tries" -ge 25 ]; then
      say "could not remove $hl_file; it counts as stale in ${hl_stale}s"
      return 0
    fi
    sleep 0.2
  done
  [ -z "$hl_mine" ] || [ -n "$hl_lost" ] ||
    say "lock lost: $hl_file was gone or belonged to another job when this one ended"
}

# --- waiting -----------------------------------------------------------------

# Succeeds when more than $1 seconds of MAX_WAIT are left.
time_left() { [ -z "$hl_max_wait" ] || [ $((hl_max_wait + hl_begin - SECONDS)) -gt "$1" ]; }

wait_a_while() {
  local random held
  random=$(od -An -N2 -tu2 /dev/urandom 2>/dev/null | tr -d ' \n')
  is_number "$random" || die 78 'cannot read /dev/urandom'
  random=$((hl_min + random % (hl_max - hl_min + 1)))
  if [ -n "$hl_max_wait" ]; then
    time_left 0 || die 75 "gave up after ${hl_max_wait}s; the lock belongs to $hl_branch ($hl_command)"
    time_left "$random" || random=$((hl_max_wait + hl_begin - SECONDS))
  fi
  if is_number "$hl_since"; then held=$((10#$hl_since)); else held=$hl_mtime; fi
  held=$(($(date +%s) - held))
  [ "$held" -ge 0 ] || held=0
  say "waiting for $hl_branch ($hl_command), held for ${held}s; trying again in ${random}s"
  nap "$random"
}

acquire() {
  local vanished=0
  prepare_folder
  while ! place_file; do
    require_plain_file
    if ! look; then
      vanished=$((vanished + 1))
      [ "$vanished" -lt 50 ] || die 78 "cannot put $hl_file in place"
      continue
    fi
    vanished=0
    reset_if_stale
    [ $? != 1 ] || wait_a_while
  done
  hl_mine=1
}

# --- the job -----------------------------------------------------------------

# The first $1 CPUs that this process may use, as a list for taskset.
first_cpus() {
  local wanted=$1 part cpu list found=''
  list=$(LC_ALL=C taskset -cp "$$" 2>/dev/null) || return 1
  list=${list##*: }
  case $list in '' | *[!0123456789,-]*) return 1 ;; esac
  for part in ${list//,/ }; do
    for ((cpu = ${part%-*}; cpu <= ${part#*-} && wanted > 0; cpu++)); do
      found=$found,$cpu
      wanted=$((wanted - 1))
    done
  done
  echo "${found#,}"
}
find_limits() {
  local cpus
  hl_prefix=()
  ! nice -n 10 true 2>/dev/null || hl_prefix=(nice -n 10)
  ! ionice -c3 true >/dev/null 2>&1 || hl_prefix=(${hl_prefix[@]+"${hl_prefix[@]}"} ionice -c3)
  if cpus=$(first_cpus "$hl_jobs") && taskset -c "$cpus" true >/dev/null 2>&1; then
    hl_prefix=(${hl_prefix[@]+"${hl_prefix[@]}"} taskset -c "$cpus")
  fi
}
# The smaller of the caller's value $1 and the limit.
at_most() {
  if is_positive "$1" && [ "$((10#$1))" -lt "$hl_jobs" ]; then echo "$1"; else echo "$hl_jobs"; fi
}
export_limits() {
  GOMAXPROCS=$(at_most "${GOMAXPROCS:-}")
  JOBS=$(at_most "${JOBS:-}")
  VITEST_MAX_WORKERS=$(at_most "${VITEST_MAX_WORKERS:-}")
  NIGHTAGENT_JOBS=$hl_jobs RAYON_NUM_THREADS=$hl_jobs ROLLDOWN_WORKER_THREADS=$hl_jobs
  NIGHTAGENT_LOCK_HELD=$hl_token
  export GOMAXPROCS JOBS VITEST_MAX_WORKERS NIGHTAGENT_JOBS RAYON_NUM_THREADS ROLLDOWN_WORKER_THREADS
  export NIGHTAGENT_LOCK_HELD
}

# set -m gives both their own process group, so that they can be stopped as one.
start_job() {
  hl_hold=1
  set -m
  (
    # A background group that uses the terminal would be stopped for ever.
    trap '' TTIN TTOU
    [ ! -t 0 ] || exec </dev/null
    export_limits
    exec ${hl_prefix[@]+"${hl_prefix[@]}"} "$@" 2>&19 19>&-
  ) <&0 &
  hl_job=$!
  (heartbeat) </dev/null >/dev/null 2>&1 19>&- &
  hl_heart=$!
  set +m
  release_signals
}

wait_for_job() {
  while :; do
    wait "$hl_job"
    hl_status=$?
    # wait also returns for a signal.
    [ "$hl_status" -gt 128 ] && kill -0 "$hl_job" 2>/dev/null || return "$hl_status"
  done
}

# Descendants of the job's group, and of the strays known so far, that are not
# in the group.
find_strays() {
  ps -A -o pid= -o ppid= -o pgid= 2>/dev/null | awk -v strays="$hl_strays" -v group="$hl_job" '
    { parent[$1] = $2; pgid[$1] = $3; if ($3 == group) hit[$1] = 1 }
    END {
      n = split(strays, stray, " ")
      for (i = 1; i <= n; i++) hit[stray[i]] = 1
      do {
        again = 0
        for (p in parent) if (!(p in hit) && (parent[p] in hit)) { hit[p] = 1; again = 1 }
      } while (again)
      for (p in hit) if (p in pgid && pgid[p] != group) print p
    }'
}
signal_job() {
  local pid
  kill -s "$1" -- "-$hl_job" 2>/dev/null
  for pid in $hl_strays; do kill -s "$1" "$pid" 2>/dev/null; done
}
job_runs() {
  local pid all
  if kill -0 -- "-$hl_job" 2>/dev/null; then
    # Zombies that nobody collects (a container without init) do not count.
    all=$(ps -A -o pgid= -o stat= 2>/dev/null) || return 0
    ! printf '%s\n' "$all" | awk -v g="$hl_job" '$1 == g && $2 !~ /^Z/ { n++ } END { exit !n }' || return 0
  fi
  for pid in $hl_strays; do
    ! kill -0 "$pid" 2>/dev/null || return 0
  done
  return 1
}
# Succeeds when the job is gone within $1 seconds.
job_ends_in() {
  local polls=$(($1 * 5))
  while job_runs; do
    [ "$polls" -gt 0 ] || return 1
    polls=$((polls - 1))
    sleep 0.2
  done
}
stop_job() {
  [ -n "$hl_job" ] || return 0
  kill -0 -- "-$hl_job" 2>/dev/null || return 0
  hl_strays=$(find_strays)
  if [ "$1" = INT ]; then
    signal_job INT
    ! job_ends_in $(((hl_grace + 1) / 2)) || return 0
  fi
  signal_job TERM
  ! job_ends_in "$hl_grace" || return 0
  hl_strays="$hl_strays $(find_strays)"
  signal_job KILL
  job_ends_in "$hl_grace" || say 'the job does not end, even after KILL'
}

# --- heartbeat ---------------------------------------------------------------

# A dead wrapper that nobody collected, or a reused pid, still answers kill -0;
# the parent of this process tells the truth. bash 3.2 has no BASHPID, so the
# own pid is found as the parent of a child.
wrapper_is_parent() {
  local result
  sleep 5 &
  hl_nap=$!
  ps -A -o pid= -o ppid= 2>/dev/null | awk -v child="$hl_nap" -v wrapper="$$" '
    { parent[$1] = $2 }
    END { me = parent[child]; exit !(me == "" || parent[me] == wrapper) }'
  result=$?
  kill -KILL "$hl_nap" 2>/dev/null
  wait "$hl_nap"
  return "$result"
}
heartbeat() {
  local poll=3 left
  hl_hold='' hl_pending=''
  [ "$hl_beat" -ge "$poll" ] || poll=$hl_beat
  left=$((hl_beat / poll))
  while nap "$poll" && kill -0 "$$" 2>/dev/null; do
    left=$((left - 1))
    [ "$left" -le 0 ] || continue
    left=$((hl_beat / poll))
    wrapper_is_parent || break
    # Twice, as on a full machine the tools of look may fail.
    if ! still_ours && nap 1 && ! still_ours; then
      kill -USR1 "$$"
      # The wrapper now stops the job and this process. It cannot when USR1 was
      # ignored from the start; then it learns it from the exit code.
      sleep "$hl_grace"
      stop_job TERM
      exit 76
    fi
    touch -c "$hl_file"
  done
  stop_job TERM
}

# shellcheck disable=SC2317 # the EXIT trap
cleanup() {
  hl_status=$?
  trap '' INT TERM HUP QUIT USR1
  hl_hold='' hl_pending=''
  [ -z "$hl_nap" ] || kill -KILL "$hl_nap" 2>/dev/null
  # The heartbeat goes on until the job is gone: stopping may take a while.
  stop_job "$hl_signal"
  if [ -n "$hl_heart" ]; then
    kill -KILL -- "-$hl_heart" 2>/dev/null
    wait "$hl_heart"
    if [ $? = 76 ] && [ -z "$hl_lost" ]; then
      hl_status=76
      lock_is_lost
    fi
  fi
  [ -z "$hl_tmp" ] || rm -f "$hl_tmp" "$hl_tmp.link"
  release
  exit "$hl_status"
}

# --- commands ----------------------------------------------------------------

print_status() {
  require_plain_file
  if [ -s "$hl_file" ]; then
    head -c 8192 "$hl_file" 2>/dev/null | LC_ALL=C tr -d '\000-\011\013-\037\177'
  else
    echo free
  fi
}
reap() {
  require_plain_file
  ! look || reset_if_stale
  return 0
}

main() {
  hl_mode=run
  case ${1:-} in
    -h | --help) usage && exit 0 ;;
    --reap | --status)
      hl_mode=$1
      [ $# = 1 ] || die 64 "$1 takes no arguments"
      ;;
    --) shift ;;
    -*) die 64 "unknown option $1; see --help" ;;
  esac
  [ -n "${1:-}" ] || die 64 'no command; see --help'
  if [ "$hl_mode" = run ] && [ "${NIGHTAGENT_LOCK_DISABLE:-}" = 1 ]; then exec -- "$@"; fi
  case ${NIGHTAGENT_LOCK_DISABLE:-} in '' | 1) ;; *) say 'only NIGHTAGENT_LOCK_DISABLE=1 switches the lock off; using the lock' ;; esac

  read_settings
  find_folder
  [ "$hl_mode" != --status ] || { print_status && exit 0; }

  hl_name=${NIGHTAGENT_LOCK_COMMAND:-$*}
  unset NIGHTAGENT_LOCK_COMMAND
  if [ "$hl_mode" = run ] && is_token "${NIGHTAGENT_LOCK_HELD:-}" && look && [ "$hl_id" = "$NIGHTAGENT_LOCK_HELD" ]; then
    exec -- "$@"
  fi

  # bash reports killed background jobs on its stderr. Those notices are noise,
  # so the real stderr moves to 19, away from the low numbers that make and
  # flock use.
  { : >&2; } 2>/dev/null || exec 2>/dev/null
  { : <&0; } 2>/dev/null || exec </dev/null
  exec 19>&2 2>/dev/null
  hl_err=19
  set_traps
  [ "$hl_mode" != --reap ] || { reap && exit 0; }

  describe_self "$hl_name"
  find_limits
  acquire
  start_job "$@"
  wait_for_job
  exit "$?"
}

main "$@"
