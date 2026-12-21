#!/bin/sh
set -eu
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
temp=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-check.XXXXXX")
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
digest() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d ' ' -f 1
}
unzip -q "dist/nightagent-$version.zip" -d "$temp"
cd "$temp"
if command -v sha256sum >/dev/null 2>&1; then sha256sum -c --quiet SHA256SUMS; else shasum -a 256 -c --quiet SHA256SUMS; fi
for arch in amd64:x86-64 arm64:aarch64; do
  file "bin/node-linux-${arch%:*}" | grep -q "ELF 64-bit.*${arch#*:}"
  test -x "bin/node-linux-${arch%:*}"
done
for arch in amd64 arm64; do
  file "bin/nightagent-linux-$arch" | grep -q 'statically linked'
  test -x "bin/nightagent-linux-$arch"
done
# Claude and vLLM come from the operator's network: no stand-in for them is shipped as a program.
if find . -name 'fake-claude*' -type f -o -name 'fake-vllm*' -type f | grep -v '^\./src/' | grep -q .; then
  fail 'The release carries a stand-in for Claude or vLLM.'
fi
printf '%s\n' 'Archive checksums, executable bits, static Linux binaries, and the Node programs verified.'

# SQLite and Monaco come with their licences, beside the program and in its source.
for name in sqljs.txt monaco.txt monaco-third-party.txt; do
  for folder in LICENSES src/LICENSES; do
    test -s "$folder/$name" || fail "The release has no $folder/$name."
  done
done

# The program of this machine serves the files of the Logs page: every vendored
# file unchanged and cached for a year, WebAssembly with its type, and the
# SQLite worker as the one file that may compile WebAssembly.
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail "No program of the release runs on $(uname -m)." ;;
esac
port=${NIGHTAGENT_SMOKE_PORT:-18080}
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
CFG
"bin/nightagent-linux-$arch" -config "$temp/serve/nightagent.yaml" serve >"$temp/serve/nightagent.log" 2>&1 &
server=$!
address="http://127.0.0.1:$port"
tries=0
until curl --noproxy '*' -fsS "$address/healthz" >/dev/null 2>&1; do
  tries=$((tries + 1))
  [ "$tries" -lt 20 ] || { cat "$temp/serve/nightagent.log" >&2; fail 'The packaged program did not answer.'; }
  sleep 1
done
while read -r sum name; do
  curl --noproxy '*' -fsS -D "$temp/serve/headers" -o "$temp/serve/file" "$address/vendor/$name" || fail "The program does not serve vendor/$name."
  [ "$(digest "$temp/serve/file")" = "$sum" ] || fail "The program serves another vendor/$name than the release lists."
  grep -qi '^cache-control: public, max-age=31536000, immutable' "$temp/serve/headers" || fail "vendor/$name is not cached for a year."
  case $name in
    *.wasm) grep -qi '^content-type: application/wasm' "$temp/serve/headers" || fail "vendor/$name is not served as application/wasm." ;;
  esac
done < src/web/vendor/SHA256SUMS
curl --noproxy '*' -fsS -D "$temp/serve/headers" -o /dev/null "$address/logs-worker.js" || fail 'The program does not serve the SQLite worker.'
grep -i '^content-security-policy:' "$temp/serve/headers" | grep -q "script-src 'self' 'wasm-unsafe-eval'" || fail 'The SQLite worker may not compile WebAssembly.'
curl --noproxy '*' -fsS -D "$temp/serve/headers" -o /dev/null "$address/logs.js" || fail 'The program does not serve the Logs page.'
if grep -i '^content-security-policy:' "$temp/serve/headers" | grep -q 'wasm-unsafe-eval'; then fail 'The Logs page itself may compile WebAssembly.'; fi
kill "$server"
wait "$server" 2>/dev/null || :
server=
printf '%s\n' 'Licences of SQLite and Monaco, and the vendored files of the Logs page, verified.'

# The code can be changed on the machine itself: the tests of the source pass
# with the Go and the Node of the release, and a change reaches the installed
# program. The installer puts the released program back when asked without one.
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

# Only a NightAgent that runs here is installed, and a refused file changes nothing.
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
# The source is excluded from the checksums, the files that are installed are not.
cp templates/final.txt "$temp/final.txt"
echo changed >> templates/final.txt
if sh install.sh --prefix "$changed" --no-systemd >/dev/null 2>&1; then fail 'The installer took a changed file of the release.'; fi
cp "$temp/final.txt" templates/final.txt

sh install.sh --prefix "$changed" --no-systemd
cmp -s "$changed/bin/nightagent" "bin/nightagent-linux-$arch" || fail 'The installer did not put the released program back while src/ was changed.'
mv src/config.go.orig src/config.go
printf '%s\n' 'Tests of the source, a change, its rebuild and installation, refused files, and the way back passed with the tools of the release.'
sh testdata/offline-check.sh
