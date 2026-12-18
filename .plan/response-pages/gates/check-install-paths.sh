#!/bin/sh
# Runs install-paths.sh in a throwaway Debian container without a network.
# Needs Docker, the 0.1.1 zip (NIGHTAGENT_OLD_ZIP) and this branch's zip from `make dist`.
set -eu
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
old=${NIGHTAGENT_OLD_ZIP:-$(git worktree list --porcelain | sed -n '1s/^worktree //p')/dist/nightagent-0.1.1.zip}
work=$(mktemp -d "${TMPDIR:-/tmp}/na-paths.XXXXXX")
trap 'rm -rf "$work"' EXIT
# The bundled Go toolchains are not needed here and would double the space this takes.
unpack() { unzip -q "$1" -d "$work/$2" -x 'toolchain/*'; sed -i.all '/ [*]\{0,1\}\(\.\/\)\{0,1\}toolchain\//d' "$work/$2/SHA256SUMS"; }
unpack "$old" old; unpack "${NIGHTAGENT_NEW_ZIP:-dist/nightagent-$version.zip}" new
chmod -R a+rX "$work"
docker run --rm --network none --memory 512m -e THROWAWAY_ROOT=1 -v "$work:/pkg:ro" -v "$PWD/.plan/response-pages/gates/install-paths.sh:/check.sh:ro" \
  "${NIGHTAGENT_IMAGE:-debian:12-slim}" bash /check.sh /pkg/old /pkg/new
