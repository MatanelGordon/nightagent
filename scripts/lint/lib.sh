# Shared helpers for scripts/lint/<tool>.sh. Source it from a tool script; do not run it.
#
# A tool script is called as `scripts/lint/<tool>.sh [--fix] [--all]` and exits
#   0 when its files are clean, 1 when it found problems, 2 when it could not run.
# By default it checks only the files changed against the merge base with
# LINT_BASE (origin/main unless set) and the untracked ones, so old code is
# fixed when it is touched. --all checks every tracked file. --fix rewrites
# files where the tool can (formatters), then reports what is left.
# LINT_FIX and LINT_ALL are set here and read by the tool scripts that source this file.
# shellcheck disable=SC2034
set -euo pipefail

LINT_ROOT=$(git rev-parse --show-toplevel)
LINT_TOOLS="$LINT_ROOT/build/lint-tools"
LINT_FIX=0
LINT_ALL=0
for lint_arg in "$@"; do
  case "$lint_arg" in
    --fix) LINT_FIX=1 ;;
    --all) LINT_ALL=1 ;;
    *)
      echo "lint: unknown option $lint_arg (use --fix and --all)" >&2
      exit 2
      ;;
  esac
done
cd "$LINT_ROOT"

# The commit the changed files are measured from. It is found here, while the
# tool script itself runs, because tools call lint_files in a subshell
# ($(…), <(…) or a pipeline), where an exit would be lost and the tool would
# report clean without checking anything.
LINT_MERGE_BASE=""
if [ "$LINT_ALL" != 1 ] && ! LINT_MERGE_BASE=$(git merge-base HEAD "${LINT_BASE:-origin/main}" 2>/dev/null); then
  echo "lint: no merge base with ${LINT_BASE:-origin/main}; run git fetch, set LINT_BASE, or pass --all" >&2
  exit 2
fi

# Paths no linter reads: vendored and generated code, fonts, build output.
LINT_SKIP='^(vendor|web/vendor|web/fonts|web/dist|build)/|(^|/)node_modules/'

# lint_files REGEX prints, one per line, the files of this run whose path
# matches the extended regular expression REGEX.
lint_files() {
  local pattern=$1
  {
    if [ "$LINT_ALL" = 1 ]; then
      git ls-files
    else
      git diff --name-only --diff-filter=ACMR "$LINT_MERGE_BASE"
      git ls-files --others --exclude-standard
    fi
  } | { grep -E -- "$pattern" || true; } | { grep -vE -- "$LINT_SKIP" || true; } | sort -u | while IFS= read -r file; do
    if [ -f "$file" ]; then printf '%s\n' "$file"; fi
  done
}

# lint_platform prints linux_amd64, linux_arm64, darwin_amd64 or darwin_arm64.
lint_platform() {
  local os arch
  os=$(uname -s | tr '[:upper:]' '[:lower:]')
  arch=$(uname -m)
  case "$arch" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; esac
  printf '%s_%s\n' "$os" "$arch"
}

# lint_fetch NAME VERSION URL SHA256 [MEMBER] downloads a pinned tool once into
# build/lint-tools, checks its SHA-256, and prints the path of its binary.
# URL may be a bare binary, a .tar.gz or a .zip; MEMBER is the binary's path
# inside the archive (default NAME). LINT_USE_PATH=1 uses NAME from PATH
# instead, for machines with no network.
lint_fetch() {
  local name=$1 version=$2 url=$3 sum=$4 member=${5:-$1}
  if [ "${LINT_USE_PATH:-0}" = 1 ]; then
    command -v "$name" || {
      echo "lint: $name is not on PATH" >&2
      exit 2
    }
    return
  fi
  local dir="$LINT_TOOLS/$name-$version" bin
  bin="$dir/$(basename "$member")"
  if [ -x "$bin" ]; then
    printf '%s\n' "$bin"
    return
  fi
  mkdir -p "$dir"
  local tmp
  tmp=$(mktemp -d)
  if ! curl -fsSL --retry 3 -o "$tmp/download" "$url"; then
    rm -rf "$tmp"
    echo "lint: could not download $name $version from $url" >&2
    exit 2
  fi
  local got
  got=$( (sha256sum "$tmp/download" 2>/dev/null || shasum -a 256 "$tmp/download") | cut -d' ' -f1)
  if [ "$got" != "$sum" ]; then
    rm -rf "$tmp"
    echo "lint: $name $version has SHA-256 $got, expected $sum" >&2
    exit 2
  fi
  case "$url" in
    *.tar.gz | *.tgz) tar -xzf "$tmp/download" -C "$tmp" && cp "$tmp/$member" "$bin" ;;
    *.tar.xz) tar -xJf "$tmp/download" -C "$tmp" && cp "$tmp/$member" "$bin" ;;
    *.zip) (cd "$tmp" && unzip -q download) && cp "$tmp/$member" "$bin" ;;
    *) cp "$tmp/download" "$bin" ;;
  esac
  chmod +x "$bin"
  rm -rf "$tmp"
  printf '%s\n' "$bin"
}

# lint_report NAME STATUS prints one summary line and returns STATUS, or 1 when
# this change raises the baseline of NAME (lint_baseline_raised). Every tool
# calls it, also when it has no files to check, so a change that touches only
# the baseline is caught too.
lint_report() {
  local status=$2
  if ! lint_baseline_raised "$1"; then status=1; fi
  if [ "$status" = 0 ]; then echo "lint $1: clean"; else echo "lint $1: problems found" >&2; fi
  return "$status"
}

# lint_run TOOL PARSE FOUND [FAIL] -- COMMAND... runs COMMAND, with its stderr
# in its stdout, and prints what the sed -E script PARSE reads from that output:
# the findings, one per line as "path<TAB>rule<TAB>message". FOUND is the exit
# status that the command's documentation gives for "found problems". COMMAND
# checked the files when it exits 0, or FOUND with at least one finding read.
# Any other status, FOUND with no finding read, or a line of output matching the
# extended regex FAIL means that it did not: lint_run then prints the command's
# output on stderr and returns 2, so the tool script exits 2 rather than clean.
lint_run() {
  local tool=$1 parse=$2 found=$3 fail='' status=0 out findings
  shift 3
  if [ "$1" != -- ]; then
    fail=$1
    shift
  fi
  shift
  out=$("$@" 2>&1) || status=$?
  findings=$(printf '%s\n' "$out" | sed -nE "$parse")
  if [ -n "$fail" ] && printf '%s\n' "$out" | grep -Eq -- "$fail"; then
    status="$status, with an error in its output"
  elif [ "$status" = 0 ] || { [ "$status" = "$found" ] && [ -n "$findings" ]; }; then
    if [ -n "$findings" ]; then printf '%s\n' "$findings"; fi
    return 0
  fi
  printf '%s\n' "$out" >&2
  echo "lint $tool: ${1##*/} exited $status and reported no finding, so it did not check the files" >&2
  return 2
}

# The ratchet. Old code has problems that no one should have to fix just to
# touch a file, so each tool keeps a baseline of the problems main already has,
# in scripts/lint/baseline/<tool>.tsv, as lines "count<TAB>path<TAB>rule".
#
# lint_baseline TOOL prints the baseline that this run counts. By default it is
# the one at the merge base, so a change cannot add or raise its own allowance,
# and lint_baseline_raised fails a change that tries; lowering one never fails.
# With --all, and in the change that adds the lint scripts (its merge base has
# none), it is the file in the working tree.
lint_baseline() {
  local path="scripts/lint/baseline/$1.tsv"
  if [ -n "$LINT_MERGE_BASE" ] && git cat-file -e "$LINT_MERGE_BASE:scripts/lint/lib.sh" 2>/dev/null; then
    # A tool that the merge base has no baseline for has no allowance.
    git show "$LINT_MERGE_BASE:$path" 2>/dev/null || true
  elif [ -f "$LINT_ROOT/$path" ]; then
    cat "$LINT_ROOT/$path"
  fi
}

# lint_baseline_note TOOL says on stderr which baseline counts, when that is not
# simply the file in the working tree.
lint_baseline_note() {
  local path="scripts/lint/baseline/$1.tsv"
  [ -n "$LINT_MERGE_BASE" ] || return 0
  if ! git cat-file -e "$LINT_MERGE_BASE:scripts/lint/lib.sh" 2>/dev/null; then
    echo "lint $1: the merge base has no lint scripts, so the baseline of this checkout counts" >&2
  elif [ "$(lint_baseline "$1")" != "$(cat "$LINT_ROOT/$path" 2>/dev/null)" ]; then
    echo "lint $1: the baseline of the merge base counts; what $path lowers counts once it is merged" >&2
  fi
}

# lint_baseline_raised TOOL compares the baseline of TOOL in the working tree
# with the one of the merge base, and returns 1 after it names on stderr each
# path and rule that the change adds, or allows more often, even with no
# problem behind it: else a change that raises only the baseline would pass,
# and once it is merged a later change could use the allowance. Lowering or
# removing an entry, or the whole file, passes. It compares nothing with --all,
# under LINT_BASELINE=update, or when the merge base has no lint scripts.
lint_baseline_raised() {
  local path="scripts/lint/baseline/$1.tsv" base raised
  if [ -z "$LINT_MERGE_BASE" ] || [ "${LINT_BASELINE:-}" = update ] || [ ! -f "$LINT_ROOT/$path" ] ||
    ! git cat-file -e "$LINT_MERGE_BASE:scripts/lint/lib.sh" 2>/dev/null; then
    return 0
  fi
  base=$(mktemp)
  lint_baseline "$1" >"$base"
  # Read as lint_ratchet reads them: the last line of a path and rule counts.
  raised=$(awk -F'\t' -v base="$base" '
    BEGIN { while ((getline line < base) > 0) { split(line, f, "\t"); was[f[2] "\t" f[3]] = f[1] + 0 } }
    NF { now[$2 "\t" $3] = $1 + 0 }
    END {
      for (key in now) {
        split(key, k, "\t")
        if (!(key in was)) print k[1] ": " k[2] ": added with " now[key]
        else if (now[key] > was[key]) print k[1] ": " k[2] ": raised from " was[key] " to " now[key]
      }
    }' "$LINT_ROOT/$path" | LC_ALL=C sort)
  rm -f "$base"
  [ -z "$raised" ] && return 0
  printf '%s\n' "$raised" >&2
  echo "lint $1: $path adds or raises these entries; a baseline only goes down (CONTRIBUTING.md)" >&2
  return 1
}

# lint_ratchet TOOL reads findings on stdin, one per line as
# "path<TAB>rule<TAB>message", and prints the findings beyond what the baseline
# allows for each path and rule. It returns 1 when it printed any.
# A formatter reports an unformatted file as "path<TAB>format<TAB>…".
# LINT_BASELINE=update writes the baseline from the findings instead (run it
# with --all, on main, when a change is meant to accept the current state).
lint_ratchet() {
  local tool=$1 file="$LINT_ROOT/scripts/lint/baseline/$1.tsv" findings
  findings=$(cat)
  if [ "${LINT_BASELINE:-}" = update ]; then
    mkdir -p "$(dirname "$file")"
    if [ -n "$findings" ]; then
      printf '%s\n' "$findings" | awk -F'\t' '{n[$1 "\t" $2]++} END {for (k in n) print n[k] "\t" k}' | LC_ALL=C sort -k2 >"$file"
    else
      : >"$file"
    fi
    echo "lint $tool: baseline written ($(wc -l <"$file" | tr -d ' ') entries)"
    return 0
  fi
  lint_baseline_note "$tool"
  [ -n "$findings" ] || return 0
  local new base
  base=$(mktemp)
  lint_baseline "$tool" >"$base"
  new=$(printf '%s\n' "$findings" | awk -F'\t' -v base="$base" '
    BEGIN { while ((getline line < base) > 0) { split(line, f, "\t"); allow[f[2] "\t" f[3]] = f[1] } }
    { key = $1 "\t" $2; seen[key]++; if (seen[key] > allow[key]) print $1 ": " $2 ": " $3 }')
  rm -f "$base"
  [ -z "$new" ] && return 0
  printf '%s\n' "$new"
  return 1
}

# lint_baselined TOOL PATH [RULE] succeeds when the baseline that counts allows
# RULE, or any rule, in PATH, so a formatter can leave an old file alone under --fix.
lint_baselined() {
  lint_baseline "$1" | awk -F'\t' -v p="$2" -v r="${3:-}" '$2 == p && (r == "" || $3 == r) {found = 1} END {exit !found}'
}
