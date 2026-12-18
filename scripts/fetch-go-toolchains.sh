#!/bin/sh
set -eu

destination=${NIGHTAGENT_GO_ARCHIVES:-build/toolchains}
mkdir -p "$destination"
destination=$(CDPATH='' cd -- "$destination" && pwd)
manifest=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)/go-toolchains.sha256
staging=$(mktemp -d "$destination/.fetch.XXXXXX")
trap 'rm -rf "$staging"' EXIT HUP INT TERM

check() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c "$@"
  else
    shasum -a 256 -c "$@"
  fi
}

while read -r digest archive; do
  if (cd "$destination" && printf '%s  %s\n' "$digest" "$archive" | check - >/dev/null); then
    continue
  fi
  curl --fail --silent --show-error --location --retry 2 "https://go.dev/dl/$archive" -o "$staging/$archive"
  (cd "$staging" && printf '%s  %s\n' "$digest" "$archive" | check -)
  mv -f "$staging/$archive" "$destination/$archive"
done < "$manifest"
