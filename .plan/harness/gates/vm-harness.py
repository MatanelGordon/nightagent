#!/usr/bin/env python3
"""Runs one real harness through an installed NightAgent. See check-vm.sh.

Usage: vm-harness.py {claude|codex|copilot|pi} WORK_DIR TOOLS_DIR [no-flags]
The harness is refused by its provider, NightAgent waits, the limit is lifted,
and the same session must finish the task, a Git commit, with its history intact.
With no-flags the recipe's extra_args are left out, and no commit may appear.
"""
import json
import os
import re
import socket
import subprocess
import sys
import time
from pathlib import Path

NAME, WORK, TOOLS = sys.argv[1], Path(sys.argv[2]), Path(sys.argv[3])
HAS_FLAGS = "no-flags" not in sys.argv[4:]
TITLES = {"claude": "Claude Code", "codex": "Codex", "copilot": "Copilot", "pi": "Pi"}


def free_ports(count):
    """Picks ports nobody uses, so parallel checks never meet."""
    sockets = [socket.socket() for _ in range(count)]
    for item in sockets:
        item.bind(("127.0.0.1", 0))
    ports = [item.getsockname()[1] for item in sockets]
    for item in sockets:
        item.close()
    return ports


MOCK_PORT, MODEL_PORT, WEB_PORT = free_ports(3)
# Copilot retries a 429 by itself for a minute, so it gets its quota status.
LIMIT_STATUS = {"copilot": "402"}.get(NAME, "429")
MODEL = {"pi": "mock/mock-model"}.get(NAME, "mock-model")
APP, ROOT = WORK / "app", WORK / (NAME if HAS_FLAGS else NAME + "-no-flags")
HOME, SHIM, CONFIG = ROOT / "home", ROOT / "bin", ROOT / "nightagent.yaml"
LOG, ARGV = ROOT / "mock.log", ROOT / "argv.log"
URL = f"http://127.0.0.1:{MOCK_PORT}"


def recipe():
    text = (APP / "docs" / "CONFIG.md").read_text()
    text = re.search(r"### %s\n.*?```yaml\n(.*?)```" % TITLES[NAME], text, re.S).group(1)
    if not HAS_FLAGS:
        return re.sub(r"extra_args: \[.*\].*", "extra_args: []", text)
    # Pi needs no permission flag, so this one only shows that flags arrive.
    return text.replace("extra_args: []", "extra_args: [--no-skills]")


def prepare():
    for folder in (HOME / ".codex", HOME / ".pi/agent", SHIM, ROOT / "share/inbox"):
        folder.mkdir(parents=True)
    # The shim records every argument, then runs the real CLI.
    real = TOOLS / NAME / "node_modules/.bin" / NAME
    shim = SHIM / NAME
    shim.write_text(f'#!/bin/sh\nfor a in "$@"; do printf "%s\\037" "$a"; done >> {ARGV}\nprintf "\\036" >> {ARGV}\nexec {real} "$@"\n')
    shim.chmod(0o755)
    (HOME / ".codex/config.toml").write_text(
        f'model_provider = "mock"\n[model_providers.mock]\nname = "mock"\nbase_url = "{URL}/v1"\n'
        'wire_api = "responses"\nenv_key = "MOCK_KEY"\nrequest_max_retries = 0\nstream_max_retries = 0\n')
    (HOME / ".pi/agent/models.json").write_text(json.dumps({"providers": {"mock": {
        "baseUrl": URL + "/v1", "api": "openai-completions", "apiKey": "test-key-1", "models": [{"id": "mock-model"}]}}}))
    CONFIG.write_text(
        recipe() + f"  model: {MODEL}\n  timeout: 90s\n  night_note: {APP}/config/templates/night-note.txt\n"
        f"  continue_prompt: {APP}/config/templates/continue.txt\n"
        "schedule: {days: [], stop_after: ''}\nbudget: {retry_minutes: 0.05, max_retries: 0}\n"
        f"server: {{bind: 127.0.0.1, port: {WEB_PORT}}}\nreport:\n  url: http://127.0.0.1:{MODEL_PORT}\n  model: mock\n"
        + "".join(f"  {key}_template: {APP}/config/templates/{file}\n" for key, file in
                  (("map", "map.txt"), ("reduce", "reduce.txt"), ("final", "final.txt"), ("html", "report.html")))
        + f"claude:\n  settings_wanted: {APP}/config/templates/claude-settings.json\n"
        f"  settings_prompt: {APP}/config/templates/claude-settings-merge.txt\n")
    repo = ROOT / "repo"
    (HOME / ".gitconfig").write_text("[user]\n\tname = Check\n\temail = check@example.invalid\n")
    subprocess.run(["git", "init", "-q", str(repo)], check=True)
    subprocess.run(["git", "-C", str(repo), "commit", "-q", "--allow-empty", "-m", "Initial"], check=True, env=environment())
    (ROOT / "share/inbox/1a-task.md").write_text(
        f"---\nrepo: {repo}\n---\n- [MOCK-TASK] Say what you did.\n"
        "- [RUN: echo done > result.txt && git add result.txt && git commit -q -m 'Mock work']\n")


def environment():
    keep = {key: os.environ[key] for key in ("LANG", "TERM") if key in os.environ}
    return {**keep, "HOME": str(HOME), "PATH": f"{SHIM}:{TOOLS}/node/bin:/usr/local/bin:/usr/bin:/bin",
            "MOCK_KEY": "test-key-1", "CODEX_HOME": str(HOME / ".codex"),
            "ANTHROPIC_BASE_URL": URL, "CLAUDE_CODE_OAUTH_TOKEN": "test-key-1", "CLAUDE_CODE_MAX_RETRIES": "0",
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "PI_OFFLINE": "1", "COPILOT_OFFLINE": "true",
            "COPILOT_PROVIDER_BASE_URL": URL + "/v1", "COPILOT_PROVIDER_API_KEY": "test-key-1"}


def wait_for(what, check, seconds=75):
    end = time.time() + seconds
    while time.time() < end:
        value = check()
        if value:
            return value
        if state().get("status") == "failed":
            raise AssertionError(f"the step failed before {what}")
        time.sleep(0.2)
    raise AssertionError(f"timed out waiting for {what}")


def state():
    for file in ROOT.glob("share/results/*/.state/run.json"):
        return json.loads(file.read_text())["steps"][0]
    return {}


def main():
    prepare()
    limit = Path(str(LOG) + ".limit")
    if HAS_FLAGS:
        limit.write_text(LIMIT_STATUS)
    env, agent = environment(), [str(APP / "bin/nightagent"), "-config", str(CONFIG)]
    children = [subprocess.Popen([sys.executable, str(WORK / "mock-provider.py"), str(MOCK_PORT), str(LOG)]),
                subprocess.Popen([str(APP / "bin/fake-vllm"), "-address", f"127.0.0.1:{MODEL_PORT}"], stdout=subprocess.DEVNULL)]
    try:
        time.sleep(1)
        doctor = subprocess.run([*agent, "doctor"], env=env, capture_output=True, text=True)
        assert doctor.returncode == 0, doctor.stdout + doctor.stderr
        assert f"OK harness executable ({NAME})" in doctor.stdout, doctor.stdout
        run = subprocess.Popen([*agent, "run-now"], env=env, stdout=subprocess.DEVNULL)
        children.append(run)
        if not HAS_FLAGS:
            run.wait(75)
            step = state()
            assert step["status"] in ("done", "failed") and "commits" not in step, step
            assert "Mock answer" in next(ROOT.glob("share/results/*/.state/*.log")).read_text()
            print(f"PASS {TITLES[NAME]} without its flag: {step['status']}, and nothing was committed")
            return
        limited = wait_for("a budget wait", lambda: state() if state().get("waits") else None)
        assert limited.get("session"), limited
        limit.unlink()
        assert run.wait(75) == 0, state()
        verify(limited["session"], doctor.stdout)
    except Exception:
        for file in ROOT.glob("share/results/*/.state/*.log"):
            print(file.read_text()[-3000:])
        print(json.dumps(state(), indent=1))
        raise
    finally:
        for child in children:
            child.kill()


def verify(session, doctor):
    step = state()
    assert step["status"] == "done" and step["harness"] == NAME and step["failures"] == 0, step
    assert step["session"] == session, f"the session changed from {session} to {step['session']}"
    log = next(ROOT.glob("share/results/*/.state/*.log")).read_text()
    assert "resuming: true" in log
    assert "Mock work" in step.get("commits", "") and "result.txt" in step.get("diff", ""), step
    answer = next(ROOT.glob("share/results/*/1a-task.md")).read_text()
    assert answer.startswith("## Summary") and "with 2 task turns" in answer, answer
    report = next(ROOT.glob("share/responses/*/1a-task.html")).read_text()
    assert f"<dt>Harness</dt><dd>{NAME}</dd>" in report
    calls = [call.split("\x1f")[:-1] for call in ARGV.read_text().split("\x1e")[:-1]]
    flags = [flag for flag in re.search(r"extra_args: \[(.*)\]", recipe()).group(1).split(", ") if flag]
    for call in (calls[0], calls[-1]):
        assert MODEL in call and all(flag in call for flag in flags), call
    assert any("[MOCK-TASK]" in part for part in calls[0]) and any(session in part for part in calls[-1])
    models = {json.loads(line)["model"] for line in LOG.read_text().splitlines()}
    assert models == {"mock-model"}, models
    effect = ""
    if NAME == "claude":
        assert "You've hit your 5-hour limit" in log, "this was not a subscription limit"
        assert log.count('"permissionMode":"bypassPermissions"') >= 2, "the flag had no effect"
        effect = ", permissionMode=bypassPermissions"
    if NAME == "codex":
        saved = "".join(file.read_text() for file in (HOME / ".codex/sessions").rglob("*.jsonl"))
        assert "danger-full-access" in saved, "the flag had no effect"
        effect = ", sandbox=danger-full-access"
    print(f"PASS {TITLES[NAME]}: limit, {step['waits']} wait(s), resumed {session}, history kept, work committed, report written; "
          f"flags {flags}{effect}")
    print("".join("  " + line + "\n" for line in doctor.splitlines() if "session: " in line), end="")


main()
