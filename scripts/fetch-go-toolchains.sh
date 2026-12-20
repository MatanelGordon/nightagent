#!/bin/sh
# Downloads the Go toolchains, and the Node that the installer gives to a host without one.
set -eu

destination=${NIGHTAGENT_GO_ARCHIVES:-build/toolchains}
mkdir -p "$destination"
destination=$(CDPATH='' cd -- "$destination" && pwd)
scripts=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
staging=$(mktemp -d "$destination/.fetch.XXXXXX")
trap 'rm -rf "$staging"' EXIT HUP INT TERM

check() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c "$@"
  else
    shasum -a 256 -c "$@"
  fi
}

cat "$scripts/go-toolchains.sha256" "$scripts/node.sha256" | while read -r digest archive; do
  if (cd "$destination" && printf '%s  %s\n' "$digest" "$archive" | check - >/dev/null); then
    continue
  fi
  source=https://go.dev/dl
  case "$archive" in node-*) source=https://nodejs.org/dist/$(printf '%s' "$archive" | cut -d- -f2) ;; esac
  curl --fail --silent --show-error --location --retry 2 "$source/$archive" -o "$staging/$archive"
  (cd "$staging" && printf '%s  %s\n' "$digest" "$archive" | check -)
  mv -f "$staging/$archive" "$destination/$archive"
done
