#!/bin/sh
# Downloads the Go and Node toolchains, then fills the npm cache for both Linux
# architectures used by the development release.
set -eu

destination=${NIGHTAGENT_GO_ARCHIVES:-build/toolchains}
mkdir -p "$destination"
destination=$(CDPATH='' cd -- "$destination" && pwd)
scripts=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH='' cd -- "$scripts/.." && pwd)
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

node_version=$(node --version 2>/dev/null || :)
case "$node_version" in
  v24.*) ;;
  *)
    echo 'Node.js 24 is required to fill the release npm cache.' >&2
    exit 1
    ;;
esac

npm_cache="$destination/npm-cache"
mkdir -p "$npm_cache"
for cpu in x64 arm64; do
  package="$staging/npm-$cpu"
  mkdir "$package"
  cp "$root/web/package.json" "$root/web/package-lock.json" "$package/"
  npm --prefix "$package" ci --ignore-scripts --include=optional --os=linux --cpu="$cpu" \
    --cache "$npm_cache" --logs-max=0 --no-audit --no-fund
done
npm cache verify --cache "$npm_cache" >/dev/null
printf 'Filled %s for Linux x64 and arm64.\n' "$npm_cache"
