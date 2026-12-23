#!/bin/sh
set -eu

base_ref=origin/feat/sources
base_dir=build/.s3-size-base

cleanup() {
  if test -d "${base_dir}"; then
    find "${base_dir}" -depth -delete
  fi
}
trap cleanup EXIT HUP INT TERM
cleanup
mkdir -p "${base_dir}"
git archive "${base_ref}" | tar -x -C "${base_dir}"
make -C "${base_dir}" build
base_size=$(wc -c <"${base_dir}/build/nightagent" | tr -d ' ')

make build
branch_size=$(wc -c <build/nightagent | tr -d ' ')
growth=$((branch_size - base_size))
printf 'origin/feat/sources build/nightagent: %s bytes\n' "${base_size}"
printf 'p2-s3 build/nightagent: %s bytes (%+d bytes)\n' "${branch_size}" "${growth}"
test "${growth}" -le 1048576
git diff --exit-code "${base_ref}" -- go.mod go.sum vendor LICENSES
