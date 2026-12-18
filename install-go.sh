#!/bin/sh
set -eu

release=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
destination=${1:-"$release/toolchain/installed"}
if [ "$#" -gt 1 ] || [ "$(uname -s)" != Linux ]; then
  printf 'Usage on Linux: %s [installation-directory]\n' "$0" >&2
  exit 1
fi
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) printf 'Unsupported Linux architecture: %s\n' "$(uname -m)" >&2; exit 1 ;;
esac

archives="$release/toolchain"
if [ ! -f "$archives/SHA256SUMS" ]; then
  printf 'Run this installer from the extracted NightAgent release.\n' >&2
  exit 1
fi
entry=$(awk -v suffix=".linux-$arch.tar.gz" '
  NF == 2 && substr($2, length($2) - length(suffix) + 1) == suffix { print }
' "$archives/SHA256SUMS")
if [ -z "$entry" ]; then
  printf 'No Go toolchain was bundled for %s.\n' "$arch" >&2
  exit 1
fi
archive=${entry##* }
version=${archive%%.linux-*}
mkdir -p "$destination"
destination=$(CDPATH='' cd -- "$destination" && pwd)
target="$destination/$version"
go_bin="$target/bin/go"
(
  cd "$archives"
  printf '%s\n' "$entry" | sha256sum --check --status -
) || { printf 'Go archive checksum verification failed for %s.\n' "$archive" >&2; exit 1; }

if [ ! -x "$go_bin" ]; then
  if [ -e "$target" ]; then
    printf 'Go installation target already exists and has no Go executable: %s\n' "$target" >&2
    exit 1
  fi
  staging=$(mktemp -d "$destination/.go-install.XXXXXX")
  trap 'rm -rf "$staging"' EXIT HUP INT TERM
  tar -xzf "$archives/$archive" -C "$staging"
  mv -T "$staging/go" "$target"
fi

unset GOROOT
expected="go version $version linux/$arch"
if [ "$(GOENV=off GOTOOLCHAIN=local "$go_bin" version)" != "$expected" ]; then
  printf 'The Go installation at %s did not report the expected version or architecture.\n' "$target" >&2
  exit 1
fi
printf '%s\n' "$go_bin"
