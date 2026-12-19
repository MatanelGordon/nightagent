#!/usr/bin/env python3
"""Records the four real harness CLIs making one tool call that works and one that fails.

Usage:
  record-tools.py record TOOLS_DIR REPO_DIR OUT_DIR    inside the VM, see record-tools.sh
  record-tools.py clean IN_DIR OUT_DIR                 on the host

record starts .plan/harness/gates/mock-provider.py on a free port and runs each CLI
with its recipe from docs/CONFIG.md, not through NightAgent, twice in a fresh HOME
and work folder: once with [RUN: echo tools-ok] and once with [RUN: ls /no-such-folder].
Standard output goes to OUT_DIR/<program>-<ok|fail>.jsonl, the rest beside it.

clean writes OUT_DIR/<program>-tools.jsonl: the lines of the working run, then those
of the failing run. It only replaces values (paths, names, ids) and empties the
lists that describe the installation; it never adds or rewrites a line.
"""
import json
import os
import pwd
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

PROGRAMS = ("claude", "codex", "copilot", "pi")
TITLES = {"claude": "Claude Code", "codex": "Codex", "copilot": "Copilot", "pi": "Pi"}
PROMPTS = {"ok": "[RUN: echo tools-ok]", "fail": "[RUN: ls /no-such-folder]"}
MODELS = {"pi": "mock/mock-model"}
DEFAULT_MODEL = "mock-model"
# Not a real key: the mock accepts anything. clean still refuses to keep it.
FAKE_KEY = "test-key-1"
RUN_SECONDS = 180
NEUTRAL_WORK = "/home/night/work"
NEUTRAL_NAME = "night"
# The mock gives the same ids to every call; each run gets its own in the file.
MOCK_CALL_IDS = ("toolu_mock", "call_mock")
# Lists that only describe the installation, as testdata/harness/claude.jsonl empties them:
# the line's type, its subtype or None, the object that holds the lists or None, their keys.
INSTALL_LISTS = {
    "claude": ("system", "init", None, ("tools", "slash_commands", "agents", "skills", "plugins")),
    "copilot": ("session.skills_loaded", None, "data", ("skills",)),
}


# ---------------------------------------------------------------- record (VM)

def free_port():
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


def wait_for_port(port, seconds=10):
    end = time.time() + seconds
    while time.time() < end:
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=1):
                return
        except OSError:
            time.sleep(0.1)
    raise RuntimeError(f"the mock provider did not listen on port {port}")


def flow_list(text):
    """Reads a YAML flow sequence of the recipes: [a, 'b c', "d\\n"]."""
    inner = text.strip()[1:-1]
    items = re.findall(r"""\s*('([^']*)'|"((?:[^"\\]|\\.)*)"|([^,]+?))\s*(?:,|$)""", inner)
    return [single if quoted.startswith("'") else json.loads(f'"{double}"') if quoted.startswith('"') else bare
            for quoted, single, double, bare in items if quoted]


def recipe(repo, name):
    """The command and extra_args of a program's recipe in docs/CONFIG.md."""
    text = (repo / "docs" / "CONFIG.md").read_text()
    block = re.search(r"### %s\n.*?```yaml\n(.*?)```" % TITLES[name], text, re.S).group(1)
    command = re.search(r"^\s*command: (\[.*\])\s*$", block, re.M).group(1)
    extra = re.search(r"^\s*extra_args: (\[.*?\])", block, re.M).group(1)
    return flow_list(command), flow_list(extra)


def command_line(repo, name, note, prompt):
    """Fills the recipe the way NightAgent does: flags and --model where {extra_args} stands, or at the end."""
    command, extra = recipe(repo, name)
    flags = [*extra, "--model", MODELS.get(name, DEFAULT_MODEL)]
    filled = [part.replace("{night_note}", note).replace("{prompt}", prompt) for part in command]
    if "{extra_args}" not in filled:
        return [*filled, *flags]
    slot = filled.index("{extra_args}")
    return [*filled[:slot], *flags, *filled[slot + 1:]]


def prepare_home(home, url):
    """The same provider settings as vm-harness.py prepare()."""
    for folder in (home / ".codex", home / ".pi/agent"):
        folder.mkdir(parents=True)
    (home / ".codex/config.toml").write_text(
        f'model_provider = "mock"\n[model_providers.mock]\nname = "mock"\nbase_url = "{url}/v1"\n'
        'wire_api = "responses"\nenv_key = "MOCK_KEY"\nrequest_max_retries = 0\nstream_max_retries = 0\n')
    (home / ".pi/agent/models.json").write_text(json.dumps({"providers": {"mock": {
        "baseUrl": url + "/v1", "api": "openai-completions", "apiKey": FAKE_KEY, "models": [{"id": "mock-model"}]}}}))


def environment(home, tools, url):
    """The same variables as vm-harness.py environment(), without NightAgent's shim, and TZ."""
    keep = {key: os.environ[key] for key in ("LANG", "TERM") if key in os.environ}
    # UTC, so no line tells where the machine is (Copilot writes the local time with its offset).
    return {**keep, "TZ": "UTC", "HOME": str(home), "PATH": f"{tools}/node/bin:/usr/local/bin:/usr/bin:/bin",
            "MOCK_KEY": FAKE_KEY, "CODEX_HOME": str(home / ".codex"),
            "ANTHROPIC_BASE_URL": url, "CLAUDE_CODE_OAUTH_TOKEN": FAKE_KEY, "CLAUDE_CODE_MAX_RETRIES": "0",
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "PI_OFFLINE": "1", "COPILOT_OFFLINE": "true",
            "COPILOT_PROVIDER_BASE_URL": url + "/v1", "COPILOT_PROVIDER_API_KEY": FAKE_KEY}


def record_one(name, kind, setup):
    root = setup["root"] / f"{name}-{kind}"
    home, work = root / "home", root / "work"
    work.mkdir(parents=True)
    prepare_home(home, setup["url"])
    argv = command_line(setup["repo"], name, setup["note"], PROMPTS[kind])
    executable = setup["tools"] / name / "node_modules/.bin" / name
    out = setup["out"] / f"{name}-{kind}"
    with open(f"{out}.jsonl", "w") as stdout, open(f"{out}.stderr", "w") as stderr:
        try:
            code = subprocess.run([str(executable), *argv[1:]], cwd=work, stdin=subprocess.DEVNULL, stdout=stdout,
                                  stderr=stderr, env=environment(home, setup["tools"], setup["url"]),
                                  timeout=RUN_SECONDS).returncode
        except subprocess.TimeoutExpired:
            code = "timeout"
    meta = {"program": name, "kind": kind, "exit": code, "argv": argv, "root": str(root), "home": str(home),
            "work": str(work), "tools": str(setup["tools"]), "vm_home": os.environ.get("HOME", ""),
            "user": pwd.getpwuid(os.getuid()).pw_name, "host": socket.gethostname()}
    Path(f"{out}.meta.json").write_text(json.dumps(meta, indent=1) + "\n")
    print(f"recorded {name}-{kind}: exit {code}, {sum(1 for _ in open(f'{out}.jsonl'))} lines", flush=True)


def versions(tools):
    found = {}
    for name in PROGRAMS:
        package = next((tools / name / "node_modules").glob("*/" + {"claude": "claude-code", "codex": "codex",
                       "copilot": "copilot", "pi": "pi-coding-agent"}[name] + "/package.json"))
        manifest = json.loads(package.read_text())
        found[name] = f"{manifest['name']}@{manifest['version']}"
    found["node"] = subprocess.run([str(tools / "node/bin/node"), "--version"], capture_output=True,
                                   text=True).stdout.strip()
    return found


def record(tools, repo, out):
    out.mkdir(parents=True, exist_ok=True)
    # The folder is the recordings' own: what an earlier run left goes.
    for old in out.iterdir():
        if old.is_file():
            old.unlink()
    root = Path(tempfile.mkdtemp(prefix="record-tools."))
    port = free_port()
    mock = subprocess.Popen([sys.executable, str(repo / ".plan/harness/gates/mock-provider.py"), str(port),
                             str(out / "mock.log")])
    try:
        wait_for_port(port)
        setup = {"root": root, "url": f"http://127.0.0.1:{port}", "repo": repo, "tools": tools, "out": out,
                 "note": (repo / "templates/night-note.txt").read_text().strip()}
        workers = [threading.Thread(target=lambda name=name: [record_one(name, kind, setup) for kind in PROMPTS])
                   for name in PROGRAMS]
        for worker in workers:
            worker.start()
        for worker in workers:
            worker.join()
        (out / "versions.json").write_text(json.dumps(versions(tools), indent=1) + "\n")
    finally:
        mock.kill()
        shutil.rmtree(root, ignore_errors=True)


# ---------------------------------------------------------------- clean (host)

def dashed(path):
    """How Claude Code names a folder after a path: every other character becomes a dash."""
    return re.sub(r"[^A-Za-z0-9]", "-", path)


def path_replacements(meta):
    """Longest first, so a folder inside another is replaced as a whole."""
    paths = [meta["work"], meta["home"], meta["root"], str(Path(meta["root"]).parent), meta["tools"], meta["vm_home"]]
    paths = sorted({path for path in paths if path not in ("", "/", "/tmp")}, key=len, reverse=True)
    pairs = [(path, NEUTRAL_WORK) for path in paths]
    pairs += [(dashed(path), dashed(NEUTRAL_WORK)) for path in paths]
    return pairs


def session_id(name, lines):
    first = json.loads(lines[0])
    found = {"claude": lambda: first["session_id"], "codex": lambda: first["thread_id"],
             "copilot": lambda: first["data"]["sessionId"], "pi": lambda: first["id"]}[name]()
    if not found:
        raise SystemExit(f"{name}: no session id in its first line")
    return found


def compact(data):
    return json.dumps(data, separators=(",", ":"), ensure_ascii=False)


def empty_install_lists(name, line):
    if name not in INSTALL_LISTS:
        return line
    kind, subtype, holder, keys = INSTALL_LISTS[name]
    data = json.loads(line)
    if data.get("type") != kind or (subtype and data.get("subtype") != subtype):
        return line
    # Written again by Python: only safe while that gives the program's own text back.
    if compact(data) != line:
        raise SystemExit(f"{name}: a {kind} line does not survive being written again, empty its lists by hand")
    target = data[holder] if holder else data
    emptied = {key: [] if key in keys and isinstance(value, list) else value for key, value in target.items()}
    return compact({**data, holder: emptied} if holder else emptied)


def neutral_run(name, kind, number, folder):
    lines = (folder / f"{name}-{kind}.jsonl").read_text().splitlines()
    meta = json.loads((folder / f"{name}-{kind}.meta.json").read_text())
    if not lines:
        raise SystemExit(f"{name}-{kind}: the recording is empty, see {folder}/{name}-{kind}.stderr")
    pairs = [*path_replacements(meta), (session_id(name, lines), f"session-{kind}")]
    pairs += [(mock_id, f"call-{number}") for mock_id in MOCK_CALL_IDS]
    pairs += [(meta["user"], NEUTRAL_NAME), (meta["host"], NEUTRAL_NAME)]
    cleaned = []
    for line in lines:
        line = empty_install_lists(name, line)
        for old, new in pairs:
            line = line.replace(old, new)
        cleaned.append(line)
    return cleaned


FORBIDDEN = re.compile(r"/Users/|/home/[a-z]+/(?!work)|@gmail|lima|" + re.escape(FAKE_KEY), re.I)


def check_tool_call(name, kind, lines):
    """The command must be there, and its output too: more often than the command alone."""
    text = "\n".join(lines)
    command = PROMPTS[kind][len("[RUN: "):-1]
    output = {"ok": "tools-ok", "fail": "No such file or directory"}[kind]
    if command not in text or text.count(output) <= text.count(command) * (kind == "ok"):
        raise SystemExit(f"{name}-{kind}: no tool call of {command!r} with its output in the recording")


def clean(folder, out):
    for name in PROGRAMS:
        runs = {kind: neutral_run(name, kind, number, folder) for number, kind in enumerate(PROMPTS, 1)}
        for kind, lines in runs.items():
            check_tool_call(name, kind, lines)
        lines = [*runs["ok"], *runs["fail"]]
        for number, line in enumerate(lines, 1):
            json.loads(line)
            if FORBIDDEN.search(line):
                raise SystemExit(f"{name} line {number} still holds {FORBIDDEN.search(line).group(0)!r}")
        (out / f"{name}-tools.jsonl").write_text("\n".join(lines) + "\n")
        print(f"wrote {out}/{name}-tools.jsonl: {len(lines)} lines")


def main():
    if len(sys.argv) == 5 and sys.argv[1] == "record":
        return record(Path(sys.argv[2]), Path(sys.argv[3]), Path(sys.argv[4]))
    if len(sys.argv) == 4 and sys.argv[1] == "clean":
        return clean(Path(sys.argv[2]), Path(sys.argv[3]))
    raise SystemExit(__doc__)


main()
