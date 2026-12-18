#!/bin/sh
# On the Lima VM, installs the release as the systemd service and switches it
# from Claude Code to Codex the way the Settings page does, then runs a prompt
# as the service account. Run check-vm.sh first: it downloads the CLIs. This
# replaces /opt/nightagent on the VM, so it refuses a VM that already has one.
set -eu
vm=${NIGHTAGENT_VM:-nightagent-harness}
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
limactl shell --workdir /tmp "$vm" bash -s -- "$PWD/dist/nightagent-$version.zip" "$PWD/.plan/harness/gates" <<'GUEST'
set -euo pipefail
tools=$HOME/harness-check
test -x "$tools/codex/node_modules/.bin/codex"
if [ -e /opt/nightagent ]; then echo 'This VM already has /opt/nightagent.' >&2; exit 1; fi
work=$(mktemp -d /tmp/nightagent-service.XXXXXX)
cleanup() {
  sudo systemctl disable --now nightagent >/dev/null 2>&1 || :
  kill $(jobs -p) 2>/dev/null || :
  sudo rm -rf /etc/systemd/system/nightagent.service /opt/nightagent /opt/harness-check "$work"
  sudo systemctl daemon-reload
  sudo userdel -r nightagent >/dev/null 2>&1 || :
}
trap cleanup EXIT
python3 - "$1" "$work/pkg" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    for entry in bundle.infolist():
        if entry.is_dir():
            continue
        bundle.extract(entry, sys.argv[2])
        os.chmod(os.path.join(sys.argv[2], entry.filename), (entry.external_attr >> 16) & 0o777)
PY
read -r web mock <<<"$(python3 -c 'import socket
s = [socket.socket() for _ in range(2)]
[x.bind(("127.0.0.1", 0)) for x in s]
print(*[x.getsockname()[1] for x in s])')"
python3 "$2/mock-provider.py" "$mock" "$work/mock.log" &
sudo "$work/pkg/install.sh" >/dev/null
sudo mkdir -p /opt/harness-check && sudo cp -a "$tools/node" "$tools/codex" /opt/harness-check/
sudo chmod -R a+rX /opt/harness-check
sudo -u nightagent mkdir -p /var/lib/nightagent/.codex
printf 'model_provider = "mock"\nmodel = "mock-model"\n[model_providers.mock]\nname = "mock"\nbase_url = "http://127.0.0.1:%s/v1"\nwire_api = "responses"\nenv_key = "MOCK_KEY"\n' "$mock" |
  sudo -u nightagent tee /var/lib/nightagent/.codex/config.toml >/dev/null
printf 'NIGHTAGENT_SERVER_PORT=%s\nMOCK_KEY=test-key-1\nPATH=/opt/harness-check/node/bin:/opt/harness-check/codex/node_modules/.bin:/usr/local/bin:/usr/bin:/bin\n' "$web" |
  sudo tee -a /opt/nightagent/config/nightagent.env >/dev/null
sudo systemctl start nightagent
python3 - "http://127.0.0.1:$web" <<'PY'
import json, sys, time, urllib.request

def call(method, path, body=None):
    data = None if method == "GET" else json.dumps(body or {}).encode()
    request = urllib.request.Request(sys.argv[1] + "/api/" + path, data, {"Content-Type": "application/json"}, method=method)
    with urllib.request.urlopen(request, timeout=50) as response:
        return json.load(response)

for attempt in range(50):
    try:
        before = call("GET", "settings")
        break
    except OSError:
        time.sleep(0.2)
assert before["values"]["harness"]["command"][0] == "claude", before["values"]["harness"]
preset = next(item for item in before["harness_presets"] if item["name"] == "Codex")
call("PUT", "settings", {"harness": {
    "command": preset["command"], "resume_command": preset["resume_command"], "resume_args": preset["resume_args"],
    "extra_args": [preset["unattended"]], "model": ""}})
tested = call("POST", "test/harness")
assert "Mock answer from mock-model" in tested["result"], tested
call("PUT", "prompts/1a-service.md", {"content": "[MOCK-TASK] Run as the service"})
run = call("POST", "runs")
for attempt in range(150):
    step = next(item for item in call("GET", "status")["runs"] if item["id"] == run["id"])["steps"][0]
    if step["status"] in ("done", "failed"):
        break
    time.sleep(0.2)
assert step["status"] == "done" and step["harness"] == "codex", step
print("PASS service: installed, switched from Claude Code to Codex through Settings, tested, ran a prompt")
PY
sudo grep -A2 'extra_args:' /opt/nightagent/config/nightagent.yaml
sudo systemctl restart nightagent
sleep 1
systemctl is-active nightagent
sudo -u nightagent env PATH=/opt/harness-check/node/bin:/opt/harness-check/codex/node_modules/.bin:/usr/bin:/bin \
  /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml doctor | grep -A2 'harness executable (codex)'
GUEST
