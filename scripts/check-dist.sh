#!/bin/sh
set -eu

version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
check_tmp=${NIGHTAGENT_CHECK_TMPDIR:-build/tmp}
mkdir -p "$check_tmp"
temp=$(mktemp -d "$check_tmp/nightagent-check.XXXXXX")
temp=$(CDPATH='' cd -- "$temp" && pwd)
server=
cleanup() {
  [ -z "$server" ] || kill "$server" 2>/dev/null || :
  [ -z "$server" ] || wait "$server" 2>/dev/null || :
  rm -rf "$temp"
}
trap cleanup EXIT HUP INT TERM
fail() {
  printf '%s\n' "$1" >&2
  exit 1
}
verify_tree() {
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$1" && sha256sum -c --quiet SHA256SUMS)
  else
    (cd "$1" && shasum -a 256 -c --quiet SHA256SUMS)
  fi
}

production="$temp/production"
development="$temp/development"
production_zip="dist/nightagent-$version.zip"
development_zip="dist/nightagent-$version-dev.zip"
limit=$((700 * 1024 * 1024))
for archive in "$production_zip" "$development_zip"; do
  [ -f "$archive" ] || fail "The release archive is missing: $archive"
  bytes=$(wc -c < "$archive" | tr -d ' ')
  [ "$bytes" -le "$limit" ] || fail "$archive is $bytes bytes; the limit is $limit."
done
mkdir "$production" "$development"
unzip -q "$production_zip" -d "$production"
unzip -q "$development_zip" -d "$development"
verify_tree "$production"
verify_tree "$development"

for path in src toolchain npm-cache dev.sh test.sh rebuild.sh install-go.sh testdata; do
  [ ! -e "$production/$path" ] || fail "The production archive contains developer-only $path."
done
for path in src/web/dist/index.html toolchain/SHA256SUMS toolchain/NODE-SHA256SUMS npm-cache/_cacache dev.sh test.sh rebuild.sh install-go.sh testdata/offline-check.sh; do
  [ -e "$development/$path" ] || fail "The development archive has no $path."
done
for path in bin/nightagent-linux-amd64 bin/nightagent-linux-arm64 bin/node-linux-amd64 bin/node-linux-arm64 install.sh remote/nightagent-ssh; do
  cmp -s "$production/$path" "$development/$path" || fail "$path differs between the production and development archives."
done
printf '%s\n' 'Production and development archive contents, checksums, common runtime, and 700 MB limit verified.'

for arch in amd64:x86-64 arm64:aarch64; do
  file "$production/bin/node-linux-${arch%:*}" | grep -q "ELF 64-bit.*${arch#*:}"
  test -x "$production/bin/node-linux-${arch%:*}"
done
for arch in amd64 arm64; do
  file "$production/bin/nightagent-linux-$arch" | grep -q 'statically linked'
  test -x "$production/bin/nightagent-linux-$arch"
done
if find "$production" \( -name 'fake-claude*' -o -name 'fake-vllm*' \) -type f | grep -q .; then
  fail 'The production archive carries a stand-in for Claude or vLLM.'
fi
for name in sqljs.txt monaco.txt monaco-third-party.txt; do
  for folder in "$production/LICENSES" "$development/src/LICENSES"; do
    test -s "$folder/$name" || fail "The release has no $folder/$name."
  done
done
production_install="$temp/production-install"
sh "$production/install.sh" --prefix "$production_install" --no-systemd
"$production_install/bin/nightagent" version | grep -qx "NightAgent $version" || fail 'The production archive did not install a working NightAgent.'
case $(uname -m) in x86_64 | amd64) installed_arch=amd64 ;; aarch64 | arm64) installed_arch=arm64 ;; *) fail "No program of the release runs on $(uname -m)." ;; esac
cmp -s "$production_install/bin/nightagent" "$production/bin/nightagent-linux-$installed_arch" || fail 'The production installer selected the wrong program.'
printf '%s\n' 'Static Linux programs, both Node programs, licences, absence of test stand-ins, and production installation verified.'

# The packaged npm cache must resolve every dependency without a network for
# both release architectures, including the three native build dependencies.
for cpu in x64 arm64; do
  package="$temp/npm-$cpu"
  mkdir "$package"
  cp "$development/src/web/package.json" "$development/src/web/package-lock.json" "$package/"
  sh "$development/dev.sh" npm --prefix "$package" ci --offline --ignore-scripts --include=optional --os=linux --cpu="$cpu" --no-audit --no-fund
  case "$cpu" in x64) binding=x64 ;; arm64) binding=arm64 ;; esac
  for native in "@rolldown/binding-linux-$binding-gnu" "@tailwindcss/oxide-linux-$binding-gnu" "lightningcss-linux-$binding-gnu"; do
    test -d "$package/node_modules/$native" || fail "The npm cache did not install $native."
  done
done
printf '%s\n' 'The packaged npm cache installed the Linux x64 and arm64 dependency trees offline.'

# The production program serves the development archive's built UI byte for
# byte under the configured base path, with the real cache and CSP headers.
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail "No program of the release runs on $(uname -m)." ;;
esac
if [ -n "${NIGHTAGENT_SMOKE_PORT:-}" ]; then
  port=$NIGHTAGENT_SMOKE_PORT
else
  port=$((18080 + $(pwd | cksum | awk '{print $1}') % 1000))
fi
mkdir "$temp/serve"
cat > "$temp/serve/nightagent.yaml" <<CFG
schedule:
  days: []
  stop_after: ''
harness:
  command: [/bin/true, '{prompt}']
server:
  bind: 127.0.0.1
  port: $port
  base_path: /night
CFG
"$production/bin/nightagent-linux-$arch" -config "$temp/serve/nightagent.yaml" serve >"$temp/serve/nightagent.log" 2>&1 &
server=$!
address="http://127.0.0.1:$port"
tries=0
until curl --noproxy '*' -fsS "$address/healthz" >/dev/null 2>&1; do
  kill -0 "$server" 2>/dev/null || { cat "$temp/serve/nightagent.log" >&2; fail "The packaged program could not listen on port $port."; }
  tries=$((tries + 1))
  [ "$tries" -lt 20 ] || { cat "$temp/serve/nightagent.log" >&2; fail 'The packaged program did not answer.'; }
  sleep 1
done
find "$development/src/web/dist" -type f | LC_ALL=C sort | while IFS= read -r source; do
  relative=${source#"$development/src/web/dist/"}
  route=/night/$relative
  [ "$relative" != index.html ] || route=/night/
  curl --noproxy '*' -fsS -D "$temp/serve/headers" -o "$temp/serve/file" "$address$route" || fail "The program does not serve $route."
  cmp -s "$source" "$temp/serve/file" || fail "The program serves different bytes for $route."
  grep -qi '^x-content-type-options: nosniff' "$temp/serve/headers" || fail "$route may be content-sniffed."
  if [ "$relative" = index.html ]; then
    grep -qi '^cache-control: no-cache' "$temp/serve/headers" || fail 'index.html is not revalidated.'
    grep -i '^content-security-policy:' "$temp/serve/headers" | grep -q "script-src 'self';" || fail 'The UI does not keep the strict script policy.'
    if grep -i '^content-security-policy:' "$temp/serve/headers" | grep -q 'wasm-unsafe-eval'; then fail 'The UI page itself may compile WebAssembly.'; fi
  elif printf '%s\n' "$relative" | grep -Eq '^assets/(.*/)?[^/]+-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$'; then
    grep -qi '^cache-control: public, max-age=31536000, immutable' "$temp/serve/headers" || fail "$relative is not cached for a year."
  fi
  if [ "$relative" = assets/logs-worker.js ]; then
    grep -i '^content-security-policy:' "$temp/serve/headers" | grep -q "script-src 'self' 'wasm-unsafe-eval'" || fail 'The SQLite worker may not compile WebAssembly.'
  fi
done
curl --noproxy '*' -fsS "$address/" >/dev/null 2>&1 && fail 'The UI is served outside its base path.'
kill "$server"
wait "$server" 2>/dev/null || :
server=
printf '%s\n' 'The production program serves the built UI under /night/ with its real CSP and cache rules.'

# The development archive can test and rebuild itself using only its bundled
# tools and caches. A changed binary can be installed, and the released binary
# remains the safe way back.
cd "$development"
sh test.sh
test -L src/build/tools/node || fail 'The tests did not use the Node of the release.'
sh test.sh TestNight
if sh test.sh TestNothingHasThisName 2>/dev/null; then fail 'test.sh passed with a name that fits no test.'; fi
sh dev.sh go vet ./...
sed -i.orig 's/^const version = "\([^"]*\)"$/const version = "\1-changed"/' src/config.go
sh rebuild.sh
changed=$temp/changed
sh install.sh --prefix "$changed" --no-systemd --program src/build/nightagent
"$changed/bin/nightagent" version | grep -qx "NightAgent $version-changed" || fail 'The changed program was not installed.'

refuse() {
  status=0
  sh install.sh --prefix "$changed" --no-systemd --program "$1" </dev/null 2>"$temp/refused" || status=$?
  { [ "$status" = 2 ] && grep -q 'is not a NightAgent program that runs here' "$temp/refused"; } || fail "The installer took $1."
  "$changed/bin/nightagent" version | grep -qx "NightAgent $version-changed" || fail "Refusing $1 replaced the installed program."
}
printf 'echo NightAgent 9.9\n' > "$temp/script"
chmod 755 "$temp/script"
refuse src/config.go
refuse "$temp/script"
refuse "bin/node-linux-$arch"
other=amd64
[ "$arch" != amd64 ] || other=arm64
"bin/nightagent-linux-$other" version >/dev/null 2>&1 || refuse "bin/nightagent-linux-$other"
cp templates/final.txt "$temp/final.txt"
echo changed >> templates/final.txt
if sh install.sh --prefix "$changed" --no-systemd >/dev/null 2>&1; then fail 'The installer took a changed runtime file.'; fi
cp "$temp/final.txt" templates/final.txt

sh install.sh --prefix "$changed" --no-systemd
cmp -s "$changed/bin/nightagent" "bin/nightagent-linux-$arch" || fail 'The installer did not put the released program back while src/ was changed.'
mv src/config.go.orig src/config.go
printf '%s\n' 'Offline UI and Go tests, a UI rebuild, a changed program, refused files, and the way back passed.'

NIGHTAGENT_SMOKE_PORT="$port" NIGHTAGENT_OFFLINE_PROGRAM="$development/src/build/nightagent" sh testdata/offline-check.sh
