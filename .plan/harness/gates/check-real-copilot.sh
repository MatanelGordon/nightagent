#!/bin/bash
# Optional: runs NightAgent with the Copilot account signed in on this machine.
# It sends three prompts, so it uses a little of that account's quota. Nothing is
# pushed: Copilot may only write files and run git in a throwaway repository.
# The proof is in Git. Step 1 commits a file. Step 2 is told a code word, meets a
# simulated limit, and can commit that word only if its session really resumed.
# Usage, after `make build`: check-real-copilot.sh [COPILOT]
set -euo pipefail
app=$(cd "$(dirname "$0")/../../.." && pwd)
copilot=${1:-$(command -v copilot)}
work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-real.XXXXXX"); work=$(cd "$work" && pwd -P)
trap 'if [ "$?" = 0 ]; then rm -rf "$work"; else echo "Kept $work to look at." >&2; fi' EXIT
mark=done-$RANDOM$RANDOM; word=lantern-$RANDOM
mkdir -p "$work/share/inbox"
git init -q "$work/repo"
git -C "$work/repo" config user.name Check
git -C "$work/repo" config user.email check@example.invalid
git -C "$work/repo" commit -q --allow-empty -m Initial
cat > "$work/copilot" <<SH
#!/bin/sh
# The real Copilot, except that the first call of step 2 ends in a claimed limit.
printf '%s\n' "----" "\$@" >> "$work/calls"
"$copilot" "\$@"; code=\$?
case "\$*" in *"code word is"*) echo "429 simulated limit" >&2; exit 1;; esac
exit \$code
SH
chmod +x "$work/copilot"
python3 - "$app" "$work" <<'PY'
import re, sys
app, work = sys.argv[1:]
recipe = re.search(r"### Copilot\n.*?```yaml\n(.*?)```", open(app + "/docs/CONFIG.md").read(), re.S).group(1)
recipe = recipe.replace("[copilot,", f"[{work}/copilot,", 1)
recipe = re.sub(r"extra_args: .*", "extra_args: [--allow-tool=write, '--allow-tool=shell(git:*)']", recipe)
open(work + "/nightagent.yaml", "w").write(
    recipe + f"  timeout: 4m\n  night_note: {app}/templates/night-note.txt\n  continue_prompt: {app}/templates/continue.txt\n"
    "schedule: {days: [], stop_after: ''}\nbudget: {retry_minutes: 0.05, max_retries: 0}\n")
PY
front="---
repo: $work/repo
skip_report: true
---"
cat > "$work/share/inbox/1a-task.md" <<MD
$front
Create task.txt in the current folder with exactly this one line: $mark
Then run git add task.txt and git commit -m "Add task". Do nothing else.
MD
cat > "$work/share/inbox/2a-resume.md" <<MD
$front
The code word is $word. Do this in two turns.
In this first turn, only reply with the word READY. Use no tools and write no files.
When you are told to continue, create word.txt with the code word as its only line,
then run git add word.txt and git commit -m "Add word".
MD
"$app/build/nightagent" -config "$work/nightagent.yaml" run-now
python3 - "$work" "$mark" "$word" <<'PY'
import glob, json, subprocess, sys
work, mark, word = sys.argv[1:]
first, second = json.load(open(glob.glob(work + "/share/results/*/.state/run.json")[0]))["steps"]
git = lambda *args: subprocess.run(["git", "-C", work + "/repo", *args], capture_output=True, text=True, check=True).stdout.strip()
branch = first["branch"]
assert first["status"] == "done" and git("show", branch + ":task.txt") == mark, first
print("PASS the signed-in Copilot did the task and committed it:", git("log", "-1", "--format=%h %s", branch, "--", "task.txt"))
resumed = open(work + "/calls").read().split("----\n")[-1]
assert "--resume=" + second["session"] in resumed and word not in resumed, resumed
assert second["status"] == "done" and second["waits"] == 1 and git("show", branch + ":word.txt") == word, second
print("PASS its session resumed after a wait and still knew the code word:", git("log", "-1", "--format=%h %s", branch, "--", "word.txt"))
PY
