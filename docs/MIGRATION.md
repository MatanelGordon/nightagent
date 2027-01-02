# Migrate an installed NightAgent 0.1.1 to 0.2.0

This guide is for an AI model with shell access to a Linux VM that already runs NightAgent 0.1.1: the old release, the middle one that `main` shipped first, or the last one that `main` ships in `release/` now (step 3 tells them apart). It moves that VM to the new release, 0.2.0. Read all of it first, in parts if your tool cuts it off, then follow it from top to bottom. It assumes you know nothing about NightAgent.

NightAgent is a systemd service that runs Markdown prompts overnight through a coding agent (the "harness"). The old release always ran Claude Code and kept its command under `claude:` in a YAML file. The middle and the last 0.1.1 can run any harness and keep the command under `harness:`, and the last one has the installer that copies Claude's connection (step 7). The new release keeps the command under `harness:` too, and adds NightAgent's own log, the Activity page and schedules.

**The goal:** the new binary is running, every setting, prompt, run and report is still there, and the harness answers a test prompt.

**The name trap:** three zips are called `nightagent-0.1.1.zip` and their binaries print `NightAgent 0.1.1`: the old one (saves its command under `claude:`), the middle one (has `harness:`, but its installer is the old one) and the last one (has the new installer, but not the log). The new production release is `nightagent-0.2.0.zip`, and its binary prints `NightAgent 0.2.0`. `nightagent-0.2.0-dev.zip` is the larger offline development archive; do not use it for this migration. A file can be renamed, so never tell the zips apart by their name. Step 1 has a command that tells them apart by content, and step 3 tells which release is installed.

## Rules

1. **Stop if you are running inside NightAgent.** Step 1 checks this. The migration restarts the service, which would kill you halfway.
2. **Never print secrets.** `nightagent.env`, `server.password`, `report.token` and the service account's Claude `settings.json` hold them, and the backup holds copies. Do not `cat` those files. Some commands here print the harness command, so step 3 first checks that no secret is hiding in it.
3. **Never run the `nightagent` binary as root.** It can create folders that the service then cannot write to. Use the `as-service` helper from step 2.
4. **Ask the user before you** interrupt an unfinished run, add a flag that skips permission checks, switch to another harness, let the new release remove old step output (step 5), let the installer copy their Claude connection to the service (step 7), or delete the backup. Ask them to do any sign-in themselves.
5. **Stop at the first result that differs** from what a step expects. Look the message up in [Troubleshooting](#troubleshooting). If it is not there, tell the user what you saw. If step 7 already ran, [roll back](#roll-back) first. For a problem in step 8 or 9, undo only that step. Before step 7, nothing is installed, so there is nothing to roll back.
6. **Run each block as it is**, on the VM itself. Change only the marked values: the zip path, `OPTIONS` in step 7, the new command in step 8, and the installed release and any configured template paths in step 9. Shell variables do not survive between your tool calls, so every block sets its own.

## Where things are

| Path | What it is | What the installer does |
| --- | --- | --- |
| `/opt/nightagent/bin/nightagent` | The program | Replaces it |
| `/opt/nightagent/bin/nightagent-node` | Node, for JavaScript schedules | Adds it only if the service finds no working Node |
| `/opt/nightagent/config/nightagent.yaml` | Settings | Keeps it |
| `/opt/nightagent/config/nightagent.env` | Secrets and overrides for the service | Keeps it. May add a block of Claude variables (step 7) |
| `/opt/nightagent/config/templates/` | Editable prompts and the report page | Keeps existing files, adds missing ones |
| `/opt/nightagent/config/themes/` | The [themes](THEMES.md) of the pages, new in this release | Keeps existing files, adds missing ones |
| `/opt/nightagent/config/CLAUDE.md.template` | An example for the user to adapt | Overwrites it. Step 7 puts the user's copy back |
| `/opt/nightagent/config/share/` | Inbox, results, reports (unless `folders` says otherwise). An old `worktrees` folder stays and is no longer used | Keeps the contents, the group and the mode. If the folder belongs to root, the service account becomes its owner |
| `share/results/<run>/.state/<step>.log` | The full output of each step | Nothing. The new release removes it 7 days after its run as soon as it starts, unless the user keeps it (step 5). Answers and reports stay |
| `share/logs/` | NightAgent's own log, new in 0.2.0 | Nothing. The new release makes it at its first start, and its `doctor` in step 6 already does. 0.1.1 does not read it |
| `/etc/systemd/system/nightagent.service` | The service | Keeps an edited one and writes the new one to `/opt/nightagent/nightagent.service.new`. Keeps the account it names. Files in `nightagent.service.d/` survive |
| `/var/lib/nightagent` | Home of the `nightagent` user, with the harness's sign-in and sessions | Keeps the contents, sets the folder's mode to 750. Step 7 restores it |
| `settings.json` in the service account's Claude folder (`~/.claude`) | What Claude Code reads for the service | May be created or filled with the connection settings of the account that ran `sudo` (step 7). Step 5 saves it. If the installer wrote to it, rollback puts that copy back |
| `/root/nightagent-migration/` | Your work folder, created in step 2 | Not touched |

## Steps

### 1. Check where you are

```sh
grep nightagent.service /proc/self/cgroup && echo 'STOP: you are running inside NightAgent'
id -un
uname -sm
sudo -n true && echo 'sudo works'
systemctl show nightagent -p LoadState -p ActiveState -p UnitFileState -p User -p FragmentPath -p DropInPaths
```

Expect no `STOP` line, a user other than the one in `User=`, `Linux x86_64` or `Linux aarch64`, `sudo works`, `LoadState=loaded`, `ActiveState=active`, `UnitFileState=enabled` and `User=nightagent`.

- `LoadState=not-found`: NightAgent is not installed as a service. Ask the user where it is and go to [Standalone installs](#standalone-installs).
- `User` is empty or `root`: the service runs as root. The installer would keep that, but this guide was not tried with it. Stop and tell the user.
- `User` is another account, because the installer ran with `--user`: that is fine. The installer keeps the account, and so do the blocks below, which read it from the service. Read "the service account" in this guide as that account, and `/var/lib/nightagent` as its home. With a login shell, that account's own `settings.json` is the service's, so the installer does not copy it. It can still add variables from its shell profile that the service lacks (step 7).
- Not active or not enabled: ask the user whether that is on purpose. The installer turns on the start at boot, and step 7 restarts the service.
- `DropInPaths` is not empty: the user customised the service. The files survive, and the helper in step 2 picks up their variables. Do not print the files, because they may hold secrets. Look only at `sudo grep -hE '^(ExecStart|WorkingDirectory)=' FILE`, and put any change into the paths and the helper.

You also need the new zip on the VM. This tells you which zip is which by its content, because the three 0.1.1 zips share one name and any file can be renamed. Change the folder to where the user put them:

```sh
python3 - /path/to/*.zip <<'EOF'
import sys, zipfile
for path in sys.argv[1:]:
    with zipfile.ZipFile(path) as bundle:
        names = bundle.namelist()
        known = 'nightagent.example.yaml' in names and 'install.sh' in names
        text = bundle.read('nightagent.example.yaml') if known else b''
        installer = bundle.read('install.sh') if known else b''
    print('DEV' if 'src/web/package.json' in names else 'NEW' if b'\nlogs:' in text else 'last' if b'--import-claude' in installer else 'middle' if b'\nharness:' in text else 'old' if known else 'not NightAgent', path)
EOF
```

`NEW` is the 0.2.0 production release to install. Its example settings have the `logs:` section. `DEV` is the development archive; keep it for source work, not this migration. `old`, `middle` and `last` are the three 0.1.1 zips. `middle` has the `harness:` section but the old installer. `last` is the 0.1.1 that `main` ships in `release/`: it has the new installer, but not the log. Do not install any of these four. If there is no `NEW` zip, ask the user to copy `nightagent-0.2.0.zip` to the VM. On RHEL without `python3`, use `/usr/libexec/platform-python`.

### 2. Create three helpers

`as-service` runs a command as the service would: same user, folder, `PATH` and variables. It copies the variables from the running service, without printing them. `api` calls NightAgent's HTTP API and logs in without showing the password. `check-idle` stops a block while a run is unfinished.

```sh
sudo sh -eu <<'ROOT'
W=/root/nightagent-migration
mkdir -p "$W"
chmod 700 "$W"
cat > "$W/as-service" <<'EOF'
#!/bin/sh
# Copies the variables of the running service into a file that only root can read.
umask 077
vars=/run/nightagent-migration.env
account=$(systemctl show -p User nightagent | cut -d= -f2)
pid=$(systemctl show -p MainPID nightagent | cut -d= -f2)
[ "$pid" = 0 ] || tr '\0' '\n' < "/proc/$pid/environ" |
  sed -e 's/[\\"`$]/\\&/g' -e 's/=\(.*\)$/="\1"/' > "$vars"
[ -s "$vars" ] || printf 'HOME=%s\nPATH=/usr/local/bin:/usr/bin:/bin\n' "$(getent passwd "$account" | cut -d: -f6)" > "$vars"
exec systemd-run --quiet --pipe --wait --collect \
  -p User="$account" -p WorkingDirectory=/opt/nightagent/config -p UMask=0027 \
  -p EnvironmentFile="$vars" -p EnvironmentFile=-/opt/nightagent/config/nightagent.env \
  /usr/bin/env "$@" </dev/null
EOF
cat > "$W/check-idle" <<'EOF'
#!/bin/sh
set -eu
W=/root/nightagent-migration
state=$(sh "$W/as-service" /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml diagnostics)
state=$state$(sh "$W/api" GET /api/status || :)
case "$state" in
  *'"finished": "0001-01-01'*|*'"finished":"0001-01-01T00:00:00Z","stop":'*) echo 'STOP: a run is not finished'; exit 1 ;;
esac
EOF
cat > "$W/api" <<'EOF'
#!/bin/sh
# Usage: api METHOD PATH
set -eu
config=/opt/nightagent/config
setting() { # nightagent.env wins over the server section of the YAML file
  name=NIGHTAGENT_SERVER_$(printf %s "$1" | tr a-z A-Z)
  if grep -qs "^$name=" "$config/nightagent.env"; then
    sed -n "s/^$name=//p" "$config/nightagent.env" | tail -n 1
  else
    awk -v key="$1:" '/^[^ #]/ { on = ($1 == "server:") }
      on && $1 == key { sub(/^[^:]*:[ \t]*/, ""); if ($0 !~ /^["\047]/) sub(/(^|[ \t]+)#.*$/, ""); print; exit }' "$config/nightagent.yaml"
  fi | sed -e "s/^'\(.*\)'.*\$/\1/;t" -e 's/^"\(.*\)".*$/\1/'
}
host=$(setting bind); port=$(setting port); base=$(setting base_path); user=$(setting username)
case "$host" in ''|0.0.0.0|::) host=127.0.0.1 ;; esac
method=$1; path=$2
[ "$path" != /healthz ] || base=
set --
[ "$method" = GET ] || set -- -d '{}'
{ [ -z "$user" ] || printf 'user = "%s"\n' "$(printf %s "$user:$(setting password)" | sed 's/[\\"]/\\&/g')"; } |
  curl -sS --noproxy '*' -K - -X "$method" -H 'Content-Type: application/json' -w '\nHTTP %{http_code}\n' "$@" "http://$host:${port:-8080}$base$path"
EOF
ls "$W"
ROOT
```

### 3. Look at the installation

```sh
sudo sh -eu <<'ROOT'
W=/root/nightagent-migration
C=/opt/nightagent/config
A=$(systemctl show -p User nightagent | cut -d= -f2)
date
echo '--- owner and mode of the settings'
stat -c '%U %a %n' "$C/nightagent.yaml" "$C/nightagent.env"
echo '--- release that is installed (older ones print neither word)'
sh "$W/as-service" /opt/nightagent/bin/nightagent -h 2>&1 | grep -oE 'claude-import|-environment' | sort -u || :
echo '--- diagnostics (contains no secrets)'
sh "$W/as-service" /opt/nightagent/bin/nightagent -config "$C/nightagent.yaml" diagnostics
echo '--- sections in the YAML file'
grep -noE '^[a-z_]+:' "$C/nightagent.yaml" || echo 'none'
echo '--- lines in the harness settings that may hold a secret'
{ awk '/^[^ #]/ { on = /^(claude|harness):/ } on && $1 !~ /^#/' "$C/nightagent.yaml"
  sh "$W/as-service" env | grep -E '^NIGHTAGENT_(CLAUDE|HARNESS)_' || :; } | grep -ciE 'key|token|secret|passw|bearer|auth|sk-' || :
echo '--- names set in nightagent.env'
sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' "$C/nightagent.env"
echo '--- Claude settings of the service account'
sh "$W/as-service" sh -c 'ls -l "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/settings.json" 2>&1' || :
echo '--- free space'
df -h /root /opt
echo '--- health check by the installed binary'
sh "$W/as-service" /opt/nightagent/bin/nightagent -config "$C/nightagent.yaml" doctor | grep -v ' session: ' || :
echo '--- files outside the share that do not belong to nightagent'
find "$C" -path "$C/share" -prune -o ! -user "$A" -print
ROOT
```

Expect the owner of the service account and mode `600` for both settings files. If an earlier attempt left another owner, `diagnostics` fails with `permission denied`: run `sudo chown ACCOUNT: FILE` for these two files, with the account from step 1, then run the block again.

Decide from the output:

| You see | Do this |
| --- | --- |
| `"executables"` has the key `"claude":` | The old release is installed. Continue. The path behind the key does not matter. |
| `"executables"` has the key `"harness":`, and the release line is empty | The middle release is installed, or an earlier attempt put it there. Continue. The backup in step 5 then holds the middle release, and rolling back brings it back. |
| `"harness":`, the release line names `-environment`, and `"version": "0.1.1"` | The last 0.1.1 is installed, the one that `main` ships in `release/`. Continue. The backup in step 5 then holds it, and rolling back brings it back. |
| `"harness":`, the release line names `-environment`, and `"version": "0.2.0"` | The new binary is already on disk from an earlier attempt. Continue anyway: the steps can be repeated. If step 5 makes its first backup now, read the note about this case in [Roll back](#roll-back). |
| A run with `"finished": "0001-01-01T00:00:00Z"` | That run is not finished. Wait for it, or ask the user. See the note below. |
| `next_run` is less than 30 minutes after `date` | Wait until that run has started and finished. 0.1.1 skips a run whose start minute passes while the service is down. The new release starts it late instead: when it comes up inside the working hours, from `schedule.start` until `schedule.stop_after`, whatever waits in the inbox by its name starts at once. `next_run` is in the time zone of the schedule, `date` in the one of the VM. `0001-01-01` means that no run is scheduled. |
| A number above 0 for lines that may hold a secret | Do not run steps 6 and 8 yet, because they print the harness command. Ask the user to look at those lines. A secret must not be part of the command. The harness has to read it from its own variable in `nightagent.env`, such as `ANTHROPIC_AUTH_TOKEN`, or a wrapper script has to add it. |
| `NIGHTAGENT_CLAUDE_...` among the names | These still work and win over the YAML file. Remember them for step 8. |
| `No such file` for the Claude settings of the service account | Normal when the service connects through `nightagent.env`, or has no settings yet. Step 7 says what the installer does about it. |
| Less than 700 MB free on either path | Ask the user to make room. |
| `FAIL` lines in the health check | Note them. They are older than the migration, so do not blame it for them later. |

**Interrupting an unfinished run can lose work.** Before the run's stop time (`schedule.stop_after`, 07:30 by default), NightAgent queues the interrupted step again and resumes its saved session. After the stop time, it marks the step as failed, and the steps of its chain that need its success (`requires_success: true`, which every step of a run made before the upgrade counts as) are skipped. A run that is still active during the day is usually past its stop time, so wait for it. `check-idle` enforces this in steps 7 and 8. Remove that line from the blocks only if the user agreed to interrupt the run.

### 4. Test the harness before you change anything

```sh
sudo sh /root/nightagent-migration/api POST /api/test/claude
```

This sends one tiny prompt through the real service. `HTTP 200` with a `result` means the harness works today, so a failure after the migration comes from the migration. If it fails now, tell the user and ask whether to continue: the migration does not repair a harness that was already broken.

### 5. Back up

**Ask the user first:** "The new release removes the full output of every step 7 days after its run, also of old runs, as soon as it starts. Answers and reports stay. Shall I keep all of it instead?" The output is `results/<run>/.state/<step>.log`, the session that the step page shows. Nothing can bring it back after the restart in step 7. On a yes, run this before the backup, so that the backup and a rollback keep it. The old release ignores the variable:

```sh
sudo sh -eu <<'ROOT'
E=/opt/nightagent/config/nightagent.env
if ! grep -q '^NIGHTAGENT_LOGS_STEP_KEEP_DAYS=' "$E"; then
  [ ! -s "$E" ] || [ -z "$(tail -c 1 "$E")" ] || echo >> "$E"
  echo 'NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0' >> "$E"
fi
grep '^NIGHTAGENT_LOGS_STEP_KEEP_DAYS=' "$E"
ROOT
```

Expect `NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0`. Another number means somebody set it before: ask the user. Settings shows the value as locked. To change it later, remove the line from `nightagent.env`, set `logs.step_keep_days` in Settings, and restart.

Then make the backup:

```sh
sudo sh -eu <<'ROOT'
B=/root/nightagent-migration/backup
# An earlier migration can have left a backup here. Only one that this guide made just before it installed
# the new release is still right. Any other is moved aside, not deleted.
if [ -e "$B" ] && { [ ! -f "$B/settings.path" ] || ! grep -q step_keep_days /opt/nightagent/bin/nightagent; }; then
  mv "$B" "$B.$(date +%Y%m%d-%H%M%S)"
  echo 'The backup that was here is older than what is installed now, so this makes a fresh one.'
fi
if [ -e "$B" ]; then echo 'The new release is installed already, and its backup is complete. Keep it.'; exit 0; fi
rm -rf "$B.part"
mkdir -p "$B.part/config"
cp -p /opt/nightagent/bin/nightagent "$B.part/nightagent"
cp -p /etc/systemd/system/nightagent.service "$B.part/nightagent.service"
cd /opt/nightagent/config
cp -RLp nightagent.yaml nightagent.env templates "$B.part/config/"
[ ! -f CLAUDE.md.template ] || cp -p CLAUDE.md.template "$B.part/config/"
# The installer may fill this file with settings of the account that ran sudo (step 7).
settings=$(sh /root/nightagent-migration/as-service sh -c 'printf %s "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/settings.json"')
printf '%s\n' "$settings" > "$B.part/settings.path"
[ ! -f "$settings" ] || cp -p "$settings" "$B.part/settings.json"
home=$(sh /root/nightagent-migration/as-service sh -c 'printf %s "$HOME"')
stat -L -c '%a %u:%g %n' "$home" > "$B.part/folders"
cmp /opt/nightagent/bin/nightagent "$B.part/nightagent"
cmp nightagent.yaml "$B.part/config/nightagent.yaml"
mv "$B.part" "$B"
find "$B" -type f
ROOT
```

The backup holds `nightagent.env` and the service's `settings.json` (if there is one), so it holds secrets. The migration does not change the share or the harness's sessions, so they are not copied, apart from the old step output that the new release removes unless you kept it above. If the user wants copies of those too, make them now.

### 6. Unpack the new release and try it next to the old one

Set `ZIP` to the file that step 1 called `NEW`. The old service keeps running during this step.

```sh
sudo sh -eu <<'ROOT'
ZIP='/path/to/nightagent-0.2.0.zip'
W=/root/nightagent-migration
rm -rf "$W/release"
mkdir "$W/release"
if command -v unzip >/dev/null; then unzip -q "$ZIP" -d "$W/release"
else "$(command -v python3 || echo /usr/libexec/platform-python)" -m zipfile -e "$ZIP" "$W/release"; fi
cd "$W/release"
grep -q '^logs:' nightagent.example.yaml || { echo 'STOP: this is not the new zip'; exit 1; }
sha256sum -c --quiet SHA256SUMS
case "$(uname -m)" in x86_64) arch=amd64 ;; *) arch=arm64 ;; esac
diff "$W/backup/nightagent.service" systemd/nightagent.service |
  sed -E '/^[<>] (User|Group|WorkingDirectory|ExecStart|EnvironmentFile)=/!s/^([<>] *[A-Za-z]*).*/\1 ***/' > "$W/unit.diff"
if [ -s "$W/unit.diff" ]; then echo 'NOTE: the user edited the service file (< theirs, > standard):'; cat "$W/unit.diff"; fi
install -m 0755 "bin/nightagent-linux-$arch" /opt/nightagent/bin/nightagent.new
sh "$W/as-service" /opt/nightagent/bin/nightagent.new -config /opt/nightagent/config/nightagent.yaml doctor
ROOT
```

Expect `OK harness executable (claude)`, then the two commands that NightAgent will run, then only `OK` lines, and one line about Claude settings (`OK Claude settings PATH`, or `NOTE` when the service account has none yet). The name in brackets is the file name of the configured program, so a wrapper shows its own name.

- A `WARN` about flags after `--` does not block you. Step 8 fixes it.
- `No model is assigned to Report generation. Reports will remain queued.` is fine if the user does not use generated reports.
- A `FAIL` that step 3 did not show blocks you. Nothing is installed yet, so fix the cause first. `FAIL Claude settings` or a file that the service account cannot use is new: the `doctor` of the old and the middle release did not look. The message says how to fix it. `FAIL logs writable` is new in 0.2.0: the service account cannot write `share/logs`. Give that folder to it like the rest of the share.
- `NOTE: the user edited the service file`: the installer keeps that file and writes the standard one to `/opt/nightagent/nightagent.service.new`. `as-service` already uses its variables. If the edit changes `WorkingDirectory` or `ExecStart`, put the same change into `as-service` and run this block again.

### 7. Install and restart

Look at the time and `next_run` from step 3 once more. The old process keeps working until the restart, so the service is away for about a second. The installer keeps an edited service file, the account it names, and the group and mode of the share. It overwrites the user's `CLAUDE.md.template` and sets the mode of the service's home to 750, so the block puts both back. It may also copy Claude's connection settings to the service account, see below. The block shows what changed. A copy of `CLAUDE.md.template` as it was just before goes to a `replaced.DATE` folder next to the backup, in case somebody edited it after the backup.

**Ask the user first:** "If NightAgent has no Claude connection of its own, may the installer copy the one of ACCOUNT to it?" ACCOUNT is the account you are logged in with, `id -un` prints it. The copy can include its gateway, token, proxy and model, and only the service account can read it. With a no, or if this is the wrong account, set `OPTIONS` to `--no-import-claude`. Skip the question if the service runs Codex, Copilot or Pi. Do not add `--user` here, because the rollback below does not undo it. Change the account after the migration, as [Operations](OPERATIONS.md#keep-claude-working-in-a-closed-network) describes.

```sh
sudo sh -eu <<'ROOT'
OPTIONS=''
W=/root/nightagent-migration
B=$W/backup
C=/opt/nightagent/config
test -f "$B/settings.path" || { echo 'STOP: no backup of this migration. Do step 5 first'; exit 1; }
sh "$W/check-idle"
K=$W/replaced.$(date +%Y%m%d-%H%M%S)
mkdir "$K"
[ ! -f "$C/CLAUDE.md.template" ] || cp -p "$C/CLAUDE.md.template" "$K/"
S=$(cat "$B/settings.path")
before=$(cksum "$S" 2>/dev/null || :)
had=; [ ! -e "$B/settings.filled" ] || had=1
touch "$B/settings.filled" # rollback restores settings.json only with this file. It stays if the block is cut off
failed=
sh "$W/release/install.sh" $OPTIONS || failed=1
[ -n "$had" ] || [ "$before" != "$(cksum "$S" 2>/dev/null || :)" ] || rm -f "$B/settings.filled"
[ -z "$failed" ] || { echo 'STOP: the installer failed. The old process is still running'; exit 1; }
rm -f /opt/nightagent/bin/nightagent.new
[ ! -f "$B/config/CLAUDE.md.template" ] || cp -p "$B/config/CLAUDE.md.template" "$C/"
while read -r mode owner folder; do chown "$owner" "$folder"; chmod "$mode" "$folder"; done < "$B/folders"
systemctl restart nightagent
sleep 2
systemctl is-active nightagent
sh "$W/api" GET /healthz
sh "$W/api" POST /api/test/harness
if cmp -s "$C/nightagent.yaml" "$B/config/nightagent.yaml"; then echo 'settings untouched'; else echo 'settings differ from the backup'; fi
if cmp -s "$C/nightagent.env" "$B/config/nightagent.env"; then echo 'nightagent.env unchanged'
else echo 'nightagent.env gained (names only):'; sed -n '/by nightagent claude-import\.$/,$ s/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' "$C/nightagent.env"; fi
if [ -e "$B/settings.filled" ]; then echo 'Claude settings.json is new or filled'
elif [ -f "$S" ]; then echo 'Claude settings.json unchanged'
else echo 'the service account has no Claude settings.json'; fi
ROOT
```

Expect `active`, `{"status":"ok"}`, then `HTTP 200` with `"harness"` and a `result`, then `settings untouched`, then one line each for `nightagent.env` and `settings.json`. `settings differ from the backup` is right only if step 8 was already done in an earlier attempt, or you fixed the settings file after the backup. The installer may say that it found no working Node and installed one for JavaScript schedules. That is fine. It ends by telling you to configure and restart NightAgent, and mentions `claude-setup`. Ignore both: the block restarts the service, and `claude-setup` is not part of a migration.

`/api/test/harness` does not exist in the old release, so `HTTP 404` there means that the old release is still running. The middle and the last 0.1.1 answer it too; step 11 shows which version runs.

**What the installer copies for Claude.** Before it ends, the installer prints `Copying the Claude settings that work for ACCOUNT`, then lines that start with two spaces. ACCOUNT is the account that ran `sudo` (`root` after a root login). If the service runs as a person's account with a shell, it reads that account instead.

- Nothing is copied when the service already connects by itself, for example when it has its own gateway or token. The line says `Nothing was copied: the service already has its own ...`, naming a gateway, token, key helper, sign-in, a `claude` script, or a harness command that does not start `claude` (such as the stand-in of a test). It also names what the account has and the service lacks.
- Otherwise it copies from the account's `settings.json` what Claude needs to connect (`env`, `model`, `apiKeyHelper` and the like), and from its shell profile and `/etc/environment` the gateway, token, proxy and certificate variables. Settings that change what Claude does, such as `hooks` and `permissions`, are left out and named. It prints names, never values.
- The settings go to `settings.json` of the service account, with the previous file saved beside it as `settings.json.nightagent-backup-TIME`. The variables go to the end of `nightagent.env`, after the line `# Copied from the operator's shell by nightagent claude-import.`. The block above names them.
- It never writes to the account's own files, and a service that runs Codex, Copilot or Pi gets nothing.

Rolling back puts back `nightagent.env` and `settings.json` from the backup of step 5, and removes a `settings.json` that the installer created. It leaves a `settings.json` alone that the installer did not write to. If you only want to undo the copy, restore those two files the same way. [Operations](OPERATIONS.md#keep-claude-working-in-a-closed-network) has the rest. If the installer says `NightAgent may not reach Claude yet` and the test above passed, ignore it.

The program is now migrated and works with the old settings. Steps 8 and 9 are separate, so if one of them fails, undo only that one.

### 8. Move the settings to the new names

The old names keep working, so nothing is broken if you stop here. Moving them fixes one bug, though: Claude Code refuses a prompt that starts with a dash, such as a Markdown list (`error: unknown option '- fix the tests'`). The new command passes the prompt after `--`.

Compare the sections from step 3 with the `new session:` line from step 6:

| Sections in the YAML file | Do this |
| --- | --- |
| `claude:` and no `harness:` | Continue below. |
| Neither | The new defaults apply, and `new session:` ends with `-- {prompt}`. Go to step 9. |
| `harness:`, with or without `claude:` | The middle or the last 0.1.1 was installed, somebody already started, or the Settings page of one of them saved the file. The script below skips such a file, so edit a copy by hand as in step 10. The middle and the last 0.1.1 may already have the new command: if `new session:` ends with `-- {prompt}`, go to step 9. Under `claude:`, only `settings_wanted` and `settings_prompt` may stay. Move the other keys to `harness:`, unless `harness:` has the same key, which wins. If `new session:` does not end with `-- {prompt}`, also change `command` by the rules below. |

If step 3 showed `NIGHTAGENT_CLAUDE_COMMAND` in `nightagent.env`, that variable wins over the YAML file. Change its value by the rules below before you build the new file. The restart at the end of this step applies it. Do not print the value if step 3 found a possible secret.

**First, look at the current command:**

```sh
sudo awk '/^[^ #]/ { on = /^claude:/ } on' /opt/nightagent/config/nightagent.yaml
```

**Then write the new command** into a file. Start from the line below and keep everything the user changed:

- Keep the program's full path, for example `/usr/local/bin/claude`.
- Keep any flag the user added to the command. Put it before `'{extra_args}'`.
- Do not add `extra_args` or `model` to the command. The script below moves them.
- Write it on one line. Put quotes around an item that contains a space, comma, bracket, brace or `#`.
- `'{extra_args}', --, '{prompt}'` must be the last three items, in that order.
- If the program is a wrapper script, check how it passes its arguments on. This shows only the part that matters: `sudo grep -noE '("?\$[@*0-9]|shift).*' FILE`. Use this order only if the script ends its command with `"$@"` and adds nothing after it. Otherwise write the user's old command here unchanged, and tell the user.

```sh
sudo tee /root/nightagent-migration/command <<'EOF'
command: [claude, -p, --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
EOF
```

**Build the new file next to the old one and check it.** This keeps comments, handles both YAML styles that NightAgent writes, and changes nothing that is live. It also adds `hit your .*limit` to `budget.patterns` if the user kept the default list, because Claude Code words a usage limit that way.

```sh
sudo sh -eu <<'ROOT'
W=/root/nightagent-migration
C=/opt/nightagent/config
if grep -q '^harness:' "$C/nightagent.yaml"; then echo 'Already moved. Skip the rest of step 8, unless you edit a copy by hand.'; exit 0; fi
grep -q '^command: \[.*\]$' "$W/command" || { echo 'STOP: write the command file first, on one line'; exit 1; }
cat > "$W/move.awk" <<'EOF'
# Splits the old claude: section into harness: and claude:, with a new command.
function keep() {
  if (key == "command") text = indent command "\n"
  if (key ~ /^settings_/) claude = claude notes text; else harness = harness notes text
  key = notes = text = ""
}
function finish(rest) {
  if (key != "") keep()
  rest = notes
  if (harness != "") printf "harness:\n%s", harness
  if (harness != "" && claude != "") print ""
  if (claude != "") printf "claude:\n%s", claude
  printf "%s", rest
  inside = 0
}
BEGIN { getline command < commandFile; sub(/^[ \t]+/, "", command) }
/^claude:[ \t]*(#.*)?$/ { inside = 1; next }
inside && /^[^ \t#]/ { finish() }
!inside { print; next }
indent == "" && /^[ \t]+[a-z_]+:/ { match($0, /^[ \t]+/); indent = substr($0, 1, RLENGTH) }
indent != "" && index($0, indent) == 1 && substr($0, length(indent) + 1) ~ /^[a-z_]+:/ {
  if (key != "") keep()
  key = $1; sub(/:.*/, "", key); text = $0 "\n"; next
}
key != "" && (index($0, indent "#") == 1 || /^[ \t]*$/) { keep(); notes = $0 "\n"; next }
key != "" { text = text $0 "\n"; next }
{ notes = notes $0 "\n" }
END { if (inside) finish() }
EOF
awk -v commandFile="$W/command" -f "$W/move.awk" "$C/nightagent.yaml" |
  sed 's/usage limit|rate\.?limit|quota/usage limit|hit your .*limit|rate.?limit|quota/' > "$W/nightagent.yaml.new"
A=$(systemctl show -p User nightagent | cut -d= -f2)
install -m 0600 -o "$A" -g "$(id -gn "$A")" "$W/nightagent.yaml.new" "$C/nightagent.yaml.new"
sed '$a\' "$C/nightagent.yaml" | diff - "$C/nightagent.yaml.new" || :
sh "$W/as-service" /opt/nightagent/bin/nightagent -config "$C/nightagent.yaml.new" doctor
ROOT
```

Read the result before you continue:

- The diff may only touch the old `claude:` section and the `patterns:` line of `budget:`.
- In `doctor`, `new session:` shows the same program and flags as in step 6. With the standard order, its last two items are `-- {prompt}`, all other flags come before them, and there is no `WARN`.
- `saved session:` also contains `--resume {session_id}` before the `--`.
- If `claude:` did not become `harness:` in the diff, the file has an unusual layout, such as Windows line endings or `claude: {...}` on one line. Edit the copy by hand: the keys move to `harness:`, only `settings_wanted` and `settings_prompt` stay under `claude:`.

**Put it in place:**

```sh
sudo sh -eu <<'ROOT'
W=/root/nightagent-migration
C=/opt/nightagent/config
sh "$W/check-idle"
mv -f "$C/nightagent.yaml.new" "$C/nightagent.yaml"
systemctl restart nightagent
sleep 2
systemctl is-active nightagent
sh "$W/api" POST /api/test/harness
ROOT
```

Expect `active` and `HTTP 200`. To undo only this step, run the `install` line for `nightagent.yaml` from [Roll back](#roll-back) and restart. The new binary reads both forms.

Leave the `NIGHTAGENT_CLAUDE_...` names in `nightagent.env` as they are. They keep working, and the old release does not know the new names, so renaming them would break a rollback.

### 9. Update the report templates

The installer never overwrites an existing template. The backup from step 5 holds the templates in the default folder, including any edits. Step 9 separately backs up every configured template path before it changes anything there, and rollback restores those paths. These are the SHA-256 hashes of the templates in the three 0.1.1 packages, and of the one that changed since the earlier builds of 0.2.0:

| Package | `final.txt` | `map.txt` | `reduce.txt` | `report.html` |
| --- | --- | --- | --- | --- |
| old | `ead9aebdf4a4d5b87fc89a5df9373479a3b97cb4fba28bc437b61329ec1d3e3b` | `5f93b58d6884f4270c2ae92baefef4c7ab438390272cde3cb94ccb4c243fc001` | `6f4f8a68313aba72ec9380de11ff32a549f9298ce2361c40b4fb1fda69bda6bf` | `ffb3949cde918ba0c97104c4ffff75053f56fc0689c661330124ead93169b2d9` |
| middle | `ead9aebdf4a4d5b87fc89a5df9373479a3b97cb4fba28bc437b61329ec1d3e3b` | `5f93b58d6884f4270c2ae92baefef4c7ab438390272cde3cb94ccb4c243fc001` | `6f4f8a68313aba72ec9380de11ff32a549f9298ce2361c40b4fb1fda69bda6bf` | `eacf51cb76c27b07f6b1656267f479891226eb84340649045d471eca5cd824ff` |
| last | `ead9aebdf4a4d5b87fc89a5df9373479a3b97cb4fba28bc437b61329ec1d3e3b` | `5f93b58d6884f4270c2ae92baefef4c7ab438390272cde3cb94ccb4c243fc001` | `6f4f8a68313aba72ec9380de11ff32a549f9298ce2361c40b4fb1fda69bda6bf` | `eacf51cb76c27b07f6b1656267f479891226eb84340649045d471eca5cd824ff` |
| 0.2.0 build | `5271b7bb9d14383d7b3517ca8da0ef4d1ad42a1afd43b1ff9fe6126e741116f1` | as in the release | as in the release | as in the release |

Set `FROM` to `old`, `middle` or `last`, using step 3, not the zip's name; for an earlier build of 0.2.0, use `last`. Without other edits, this block uses the four default paths. It replaces only a file with a hash from this table. It leaves an edited file in place, writes `<path>.new`, and shows the difference. It records every effective path and its original file for rollback.

```sh
sudo env P=/opt/nightagent W=/root/nightagent-migration \
  FROM=REPLACE_WITH_OLD_MIDDLE_OR_LAST sh -eu <<'ROOT'
C=$P/config/templates
B=$W/backup
FD=$B/report-templates
FM=$B/report-templates.tsv
CURRENT=$B/report-templates-current.$$
case "$FROM" in
  old)
    from=old
    ;;
  middle|last)
    from=later
    ;;
  *)
    echo 'STOP: set FROM to the installed release found in step 3: old, middle or last.'
    exit 1
    ;;
esac
mkdir -p "$FD"
if [ ! -f "$FM" ]; then
  : > "$FM"
fi
: > "$CURRENT"
trap 'rm -f "$CURRENT"' 0 1 2 15
backup_report_template() {
  name=$1
  path=$2
  recorded=
  while IFS="$(printf '\t')" read -r saved_name saved_backup saved_path; do
    if [ "$saved_name" = "$name" ] && [ "$saved_path" = "$path" ]; then
      recorded=1
      break
    fi
  done < "$FM"
  if [ "$recorded" ]; then
    return
  fi
  backup=$name
  number=1
  while [ -e "$FD/$backup" ] || [ -e "$FD/$backup.missing" ]; do
    number=$((number + 1))
    backup=$name-$number
  done
  if [ -f "$path" ]; then
    cp -p -- "$path" "$FD/$backup.part"
    mv "$FD/$backup.part" "$FD/$backup"
  elif [ ! -e "$path" ]; then
    : > "$FD/$backup.missing.part"
    mv "$FD/$backup.missing.part" "$FD/$backup.missing"
  else
    echo "STOP: $path is not a regular file."
    exit 1
  fi
  printf '%s\t%s\t%s\n' "$name" "$backup" "$path" >> "$FM"
}
remember_report_template() {
  name=$1
  path=$2
  backup_report_template "$name" "$path"
  printf '%s\t%s\n' "$name" "$path" >> "$CURRENT"
}
remember_report_template final "${FINAL_TEMPLATE:-$C/final.txt}"
remember_report_template map "${MAP_TEMPLATE:-$C/map.txt}"
remember_report_template reduce "${REDUCE_TEMPLATE:-$C/reduce.txt}"
remember_report_template report "${HTML_TEMPLATE:-$C/report.html}"
put() {
  if [ -f "$T" ]; then
    mode=$(stat -c %a "$T")
    owner=$(stat -c %u "$T")
    group=$(stat -c %g "$T")
  else
    mode=0640
    owner=$(stat -c %u "$P/config/nightagent.yaml")
    group=$(stat -c %g "$P/config/nightagent.yaml")
  fi
  mkdir -p "$(dirname "$2")"
  if [ "$(id -u)" -eq 0 ]; then
    install -m "$mode" -o "$owner" -g "$group" "$1" "$2"
  else
    cp "$1" "$2"
    chmod "$mode" "$2"
  fi
}
while IFS="$(printf '\t')" read -r name path; do
  case "$name" in
    final)
      file=final.txt
      ;;
    map)
      file=map.txt
      ;;
    reduce)
      file=reduce.txt
      ;;
    report)
      file=report.html
      ;;
    *)
      echo "STOP: unknown template $name"
      exit 1
      ;;
  esac
  R=$W/release/templates/$file
  T=$path
  if [ ! -f "$R" ]; then
    echo "STOP: $R is missing. Restore the release copy, then run this block again."
    exit 1
  fi
  sum=
  if [ -f "$T" ]; then
    sum=$(sha256sum "$T")
    sum=${sum%% *}
  fi
  case "$file:$sum:$from" in
    final.txt:ead9aebdf4a4d5b87fc89a5df9373479a3b97cb4fba28bc437b61329ec1d3e3b:*|final.txt:5271b7bb9d14383d7b3517ca8da0ef4d1ad42a1afd43b1ff9fe6126e741116f1:*|map.txt:5f93b58d6884f4270c2ae92baefef4c7ab438390272cde3cb94ccb4c243fc001:*|reduce.txt:6f4f8a68313aba72ec9380de11ff32a549f9298ce2361c40b4fb1fda69bda6bf:*|report.html:ffb3949cde918ba0c97104c4ffff75053f56fc0689c661330124ead93169b2d9:old|report.html:eacf51cb76c27b07f6b1656267f479891226eb84340649045d471eca5cd824ff:later) known=1 ;;
    *) known= ;;
  esac
  if [ ! -e "$T" ]; then
    put "$R" "$T"
    echo "INSTALLED: $T"
  elif cmp -s "$R" "$T"; then
    echo "ALREADY CURRENT: $T"
  elif [ "$known" ]; then
    put "$R" "$T"
    echo "UPDATED: $T"
  else
    if ! cmp -s "$R" "$T.new"; then
      put "$R" "$T.new"
    fi
    echo "EDITED: $T was left in place. The release copy is $T.new."
    if diff -u "$T" "$T.new"; then
      :
    else
      result=$?
      if [ "$result" -ne 1 ]; then
        exit "$result"
      fi
    fi
    echo "ASK USER: merge the changes or replace the installed file, then remove $T.new."
  fi
done < "$CURRENT"
rm -f "$CURRENT"
trap - 0 1 2 15
ROOT
```

If a `report.*_template` setting names another file, use the same block with this opening instead. Supply all four effective paths; quotes make spaces safe.

```sh
sudo env P=/opt/nightagent W=/root/nightagent-migration \
  FROM=REPLACE_WITH_OLD_MIDDLE_OR_LAST \
  FINAL_TEMPLATE='/full/path/final.txt' \
  MAP_TEMPLATE='/path with spaces/map.txt' \
  REDUCE_TEMPLATE='/full/path/reduce.txt' \
  HTML_TEMPLATE='/full/path/report.html' sh -eu <<'ROOT'
```

Expect `UPDATED`, `INSTALLED` or `ALREADY CURRENT` for unchanged or absent files. For every `EDITED` file, ask the user whether to merge or replace it; do not choose. Each text template must contain `{input}`; `report.html` must parse as a Go HTML template. A later run backs up and records a configured path that is not recorded yet, without overwriting any recorded backup. New reports use accepted replacements at once. To update an old report, open its step and press **Regenerate report**. Rollback uses `report-templates.tsv`; an originally absent configured file is removed again.

### 10. Offer the new options

These are choices for the user. Do not turn them on by yourself.

- **Git settings that were removed.** NightAgent now works for a whole machine and runs no Git. `chains.repo`, `chains.base_branch`, `chains.git_command`, `chains.never_push`, `chains.cleanup_days`, `folders.worktrees` and the `repo:` front matter of a prompt are gone. A file, an environment variable (`NIGHTAGENT_CHAINS_REPO` and the like) or a prompt that still sets one loads and logs a `settings.key_removed` warning that names it, so there is nothing to change for the service to start. The next save from the Settings page drops the keys from the file. Old runs keep their branch, commits and diff. A step that worked in a worktree of `chains.repo` now works in `harness.workdir` (or its prompt's `workdir`), so ask the user whether to set it to the repository. The old worktrees stay on disk; `git worktree remove` takes them away. `chains.branch_pattern` now only names what `{branch}` becomes in a prompt and in the night note, and `chains.max_parallel_chains` is how many prompts run at once. The rollback of step 5 brings the old settings back, because the backup of `nightagent.yaml` still holds them.

- **Flags for every run.** Add them to `harness.extra_args`, for example `extra_args: [--dangerously-skip-permissions]`. That flag lets Claude Code do anything the `nightagent` user can do without asking. Without it, an overnight run cannot answer permission questions, so steps may end as done with nothing changed.
- **Another harness.** Codex, Copilot, Pi or a script. `/opt/nightagent/docs/CONFIG.md`, section [Choose a harness](CONFIG.md#choose-a-harness), has the settings for each. Replace `command`, `resume_args` and `resume_command` together, and clear `extra_args` and `model`, because they belong to the old harness. Do it only when no run is unfinished. The program must be installed where the `nightagent` user can run it, and signed in as that user.

To change the YAML file, make a copy that keeps the owner, edit the copy, and check it:

```sh
sudo cp -p /opt/nightagent/config/nightagent.yaml /opt/nightagent/config/nightagent.yaml.new
# Edit nightagent.yaml.new here, for example with sudo sed -i. Then:
sudo sh /root/nightagent-migration/as-service /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml.new doctor
```

Then put it in place with the last block of step 8. The Settings page works too, but it rewrites the file without comments.

### 11. Finish

```sh
sudo sh -eu <<'ROOT'
W=/root/nightagent-migration
A=$(systemctl show -p User nightagent | cut -d= -f2)
systemctl is-active nightagent
systemctl is-enabled nightagent
sh "$W/as-service" /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml doctor || :
sh "$W/as-service" /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml diagnostics | grep -E '"(version|harness|next_run|port|id|finished)"'
sh "$W/api" GET /api/logs | grep -o '"writable":[a-z]*' || :
journalctl -u nightagent -n 20 --no-pager -o cat
echo '--- files outside the share that do not belong to nightagent'
find /opt/nightagent/config -path /opt/nightagent/config/share -prune -o ! -user "$A" -print
rm -rf "$W/release" "$W/nightagent.yaml.new" /opt/nightagent/config/nightagent.yaml.new /run/nightagent-migration.env
ROOT
```

Expect `active`, `enabled`, no new `FAIL`, `"version": "0.2.0"`, the same runs as in step 3, `"writable":true` (the Activity page can read the log; `false` means the service cannot write `share/logs`, see Troubleshooting), the last start in the log as `INFO service.started NightAgent 0.2.0 listening on …`, which shows that 0.2.0 is the one running, no line that begins with `ERROR` in the log since the last start, and no files in the last list that step 3 did not show. The block also deletes the unpacked release and the working copies of the settings.

The new release writes the lines of the journal as `LEVEL event …`, and the same records as JSON to `share/logs/`. `INFO log.removed` says how much old step output went, unless you kept it in step 5. `WARN` lines are problems that NightAgent dealt with; read them. [Logs](LOGS.md) explains the files.

Then tell the user:

- what you changed, and the final `new session:` command;
- whether old step output is kept, and that NightAgent now keeps its own log in `share/logs/`, which the **Activity** page of the app shows;
- that **Ask** on the Activity page sends the question, an overview and excerpts of the log to the model assigned **Activity inquiry**, with known secrets hidden, that hiding cannot catch every secret, and that the chat has not been tried with a real model yet;
- when the next run starts, and that the first overnight run is the real test;
- that the backup is in `/root/nightagent-migration/`, contains secrets, and that this folder can go after a good night;
- what you skipped, and any warning you saw.

## Roll back

This brings back the 0.1.1 binary that ran before, its settings, `nightagent.env`, the Claude settings of the service account, the service file and the report page. That undoes what the installer copied for Claude in step 7. Runs, reports and prompts stay, including those made after the migration. The files that it replaces go to a `replaced.DATE` folder next to the backup, in case the user changed something since. If you changed `NIGHTAGENT_CLAUDE_COMMAND` in `nightagent.env` in step 8, the block puts it back too. Interrupting an unfinished run has the same risk as in step 3.

```sh
sudo sh -eu <<'ROOT'
B=/root/nightagent-migration/backup
C=/opt/nightagent/config
for file in nightagent nightagent.service config/nightagent.yaml config/nightagent.env; do
  test -f "$B/$file" || { echo "STOP: $B/$file is missing. Nothing was changed."; exit 1; }
done
A=$(systemctl show -p User nightagent | cut -d= -f2)
S=$(cat "$B/settings.path")
K=/root/nightagent-migration/replaced.$(date +%Y%m%d-%H%M%S)
mkdir "$K"
if [ -f "$B/report-templates.tsv" ]; then
  while IFS="$(printf '\t')" read -r name backup path; do
    if [ -f "$path" ]; then
      cp -p -- "$path" "$K/report-template-$backup"
    fi
  done < "$B/report-templates.tsv"
fi
for file in /etc/systemd/system/nightagent.service /opt/nightagent/config/nightagent.yaml \
  /opt/nightagent/config/nightagent.env /opt/nightagent/config/CLAUDE.md.template "$S" \
  /opt/nightagent/config/templates/final.txt /opt/nightagent/config/templates/map.txt \
  /opt/nightagent/config/templates/reduce.txt /opt/nightagent/config/templates/report.html; do
  [ ! -f "$file" ] || cp -p "$file" "$K/"
done
install -m 0755 "$B/nightagent" /opt/nightagent/bin/.nightagent.old
mv -f /opt/nightagent/bin/.nightagent.old /opt/nightagent/bin/nightagent
install -m 0600 -o "$A" -g "$(id -gn "$A")" "$B/config/nightagent.yaml" "$C/nightagent.yaml"
install -m 0600 -o "$A" -g "$(id -gn "$A")" "$B/config/nightagent.env" "$C/nightagent.env"
if [ -e "$B/settings.filled" ]; then # only what the installer wrote is undone
  if [ -f "$B/settings.json" ]; then
    install -m 0600 -o "$A" -g "$(id -gn "$A")" "$B/settings.json" "$S"
  else
    rm -f "$S"
  fi
fi
restore_report_templates() {
  fallback_source=$1
  fallback_target=$2
  if [ ! -f "$B/report-templates.tsv" ]; then
    for file in final.txt map.txt reduce.txt report.html; do
      cp -p "$fallback_source/$file" "$fallback_target/$file"
      rm -f "$fallback_target/$file.new"
    done
    return
  fi
  while IFS="$(printf '\t')" read -r name backup path; do
    rm -f -- "$path.new"
    if [ -f "$B/report-templates/$backup" ]; then
      mkdir -p "$(dirname "$path")"
      cp -p -- "$B/report-templates/$backup" "$path"
    elif [ -f "$B/report-templates/$backup.missing" ]; then
      rm -f -- "$path"
    else
      echo "STOP: backup for $path is missing"
      exit 1
    fi
  done < "$B/report-templates.tsv"
}
restore_report_templates "$B/config/templates" "$C/templates"
install -m 0644 "$B/nightagent.service" /etc/systemd/system/nightagent.service
rm -f /opt/nightagent/bin/nightagent.new /opt/nightagent/bin/nightagent-node "$C/nightagent.yaml.new" /run/nightagent-migration.env
[ ! -f "$B/config/CLAUDE.md.template" ] || cp -p "$B/config/CLAUDE.md.template" "$C/"
while read -r mode owner folder; do
  chown "$owner" "$folder" && chmod "$mode" "$folder" || echo "could not reset $folder"
done < "$B/folders"
systemctl daemon-reload
systemctl restart nightagent
sleep 2
systemctl is-active nightagent
sh /root/nightagent-migration/api POST /api/test/claude
ROOT
```

Expect `active` and `HTTP 200`. Always restore all of it together. Every 0.1.1 stops at a YAML file with a `logs:` or `recurring:` section, `folders.logs` or `folders.scheduled`, which saving from Settings writes. The old release also stops at a `harness:` section, and cannot build reports with the new `report.html`. The files in `share/logs/` stay; 0.1.1 does not read them. Step output that the new release removed does not come back. The installer's own copies `settings.json.nightagent-backup-TIME` may stay next to `settings.json`: they hold only what the account had before.

**If the backup was made after the new binary was already on disk**, it cannot bring back the release that ran before by itself. Ask the user for that zip (step 1 tells the three 0.1.1 zips apart), take `bin/nightagent-linux-amd64` or `-arm64` from it, and put it in the backup as `nightagent`. Then change the backup where it already has the new form, and run the block:

- Remove the `logs:` and `recurring:` sections, and `logs:` and `scheduled:` under `folders:`. Saving from Settings writes them. No 0.1.1 knows them.
- Going back to the old release only: if `nightagent.yaml` has a `harness:` section, move its keys back under `claude:` and leave out `resume_command`.
- Going back to the old release only: if the command contains `{extra_args}`, write it in the old order, because the old binary does not know that item. Keep the user's program and flags: `[claude, -p, '{prompt}', --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}']`.
- Going back to the old release only: if the live report page contains `Step.Harness`, remove the part from `{{if .Step.Harness}}` to its `{{end}}` there, or no report can be built.

**If the backup was made after the installer had copied Claude settings**, it holds them, and rolling back cannot remove them. Remove them by hand from `nightagent.env` (the block after the `claude-import` line) and from `settings.json`.

## Standalone installs

Someone who installed with `./install.sh --no-systemd --prefix PREFIX` has no service and no `nightagent` user, and the installer copies no Claude settings in this mode. Read steps 1 to 11 for the reasons, but run these blocks instead, as the user who owns `PREFIX` and without `sudo`. Use a shell with the same environment as the running copy, because `nightagent.env` counts only if the user's start script reads it.

**Check, back up and install.** Set `P` and `ZIP`. The running copy keeps working until somebody restarts it.

```sh
sh -eu <<'EOF'
P=/absolute/path/to/prefix
ZIP='/path/to/nightagent-0.2.0.zip'
W=$HOME/nightagent-migration
umask 077
[ ! -e "$W" ] || { echo "STOP: $W exists already. Look at it, then rename it"; exit 1; }
state=$("$P/bin/nightagent" -config "$P/config/nightagent.yaml" diagnostics)
case "$state" in *'"finished": "0001-01-01'*) echo 'STOP: a run is not finished'; exit 1 ;; esac
if { awk '/^[^ #]/ { on = /^(claude|harness):/ } on && $1 !~ /^#/' "$P/config/nightagent.yaml"
  env | grep -E '^NIGHTAGENT_(CLAUDE|HARNESS)_' || :; } | grep -qiE 'key|token|secret|passw|bearer|auth|sk-'; then
  echo 'STOP: the harness settings may hold a secret, and this block would print it. See step 3'; exit 1
fi
mkdir -p "$W/backup" "$W/release"
cp -RLp "$P/bin/nightagent" "$P/config/nightagent.yaml" "$P/config/nightagent.env" "$P/config/templates" "$W/backup/"
[ ! -f "$P/config/CLAUDE.md.template" ] || cp -p "$P/config/CLAUDE.md.template" "$W/backup/"
for folder in "$P" "$P/bin" "$P/config" "$P/config/templates" "$P/config/share"; do
  [ ! -d "$folder" ] || stat -L -c '%a %n' "$folder"
done > "$W/backup/folders"
python3 -m zipfile -e "$ZIP" "$W/release"
cd "$W/release"
grep -q '^logs:' nightagent.example.yaml || { echo 'STOP: this is not the new zip'; exit 1; }
sha256sum -c --quiet SHA256SUMS
sh ./install.sh --no-systemd --prefix "$P"
[ ! -f "$W/backup/CLAUDE.md.template" ] || cp -p "$W/backup/CLAUDE.md.template" "$P/config/"
while read -r mode folder; do chmod "$mode" "$folder"; done < "$W/backup/folders"
"$P/bin/nightagent" -config "$P/config/nightagent.yaml" doctor
EOF
```

Then ask the user how they start NightAgent (a terminal, `tmux`, cron, a user service). Run `diagnostics` again right before the restart, and wait if a run is unfinished or `next_run` is close. Restart it the same way, and ask the user to press the harness test button in Settings.

**Settings.** The old names keep working. To fix prompts that start with a dash, copy `nightagent.yaml`, replace only the `command` under `claude:` by the rules in step 8, run `doctor` on the copy, move it into place and restart. Then run step 9 without `sudo`, opening it with `env P=/absolute/path/to/prefix W=$HOME/nightagent-migration FROM=REPLACE_WITH_OLD_MIDDLE_OR_LAST sh -eu <<'ROOT'`. Set `FROM` from step 3 and add any configured template variables shown there. Its hashes, `.new` files and user question work the same way.

**Roll back,** then restart NightAgent:

```sh
sh -eu <<'EOF'
P=/absolute/path/to/prefix
B=$HOME/nightagent-migration/backup
test -f "$B/nightagent" && test -f "$B/nightagent.yaml"
cp -p "$P/config/nightagent.yaml" "$B/../nightagent.yaml.$(date +%Y%m%d-%H%M%S)"
cp -p "$B/nightagent" "$P/bin/.nightagent.old"
mv -f "$P/bin/.nightagent.old" "$P/bin/nightagent"
rm -f "$P/bin/nightagent-node"
cp -p "$B/nightagent.yaml" "$P/config/nightagent.yaml"
restore_report_templates() {
  fallback_source=$1
  fallback_target=$2
  if [ ! -f "$B/report-templates.tsv" ]; then
    for file in final.txt map.txt reduce.txt report.html; do
      cp -p "$fallback_source/$file" "$fallback_target/$file"
      rm -f "$fallback_target/$file.new"
    done
    return
  fi
  while IFS="$(printf '\t')" read -r name backup path; do
    rm -f -- "$path.new"
    if [ -f "$B/report-templates/$backup" ]; then
      mkdir -p "$(dirname "$path")"
      cp -p -- "$B/report-templates/$backup" "$path"
    elif [ -f "$B/report-templates/$backup.missing" ]; then
      rm -f -- "$path"
    else
      echo "STOP: backup for $path is missing"
      exit 1
    fi
  done < "$B/report-templates.tsv"
}
restore_report_templates "$B/templates" "$P/config/templates"
EOF
```

## Troubleshooting

Start with these two. The first shows why the service stopped, the second checks the settings with the service's own environment:

```sh
sudo journalctl -u nightagent -n 50 --no-pager -o cat
sudo sh /root/nightagent-migration/as-service /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml doctor
```

### Before and during the install

**`sudo: a password is required`** or **`a terminal is required to read the password`**. You cannot type the password. Ask the user to run the blocks in their own terminal and paste the output, or to start you with the rights you need.

**`STOP: this is not the new zip`**. The zip has no `logs:` section in its example settings, so it is one of the three 0.1.1 zips, whatever its name. Use the check at the end of step 1 on the others, or ask the user for `nightagent-0.2.0.zip`.

**`STOP: a run is not finished`**. Wait for it, or ask the user. See the note in step 3. A run that somebody paused also counts as unfinished.

**`unzip: command not found`**. Step 6 falls back to Python. If Python is missing too, ask the user to unpack the zip elsewhere and copy the whole folder to `/root/nightagent-migration/release`. Then run step 6 without the lines from `rm -rf` to `fi`, because the first one would delete that folder.

**`./install.sh: Permission denied`**. Python does not restore the executable bit. Use `sh install.sh`, as step 7 does.

**`templates/final.txt: FAILED`** and **`computed checksum did NOT match`** (or any other file name). The copy is damaged or incomplete. Delete the `release` folder, copy the zip to the VM again and repeat step 6. Do not edit `SHA256SUMS`, and do not edit files inside `release`.

**The installer stopped halfway.** The old process is still running, because step 7 restarts it only at the end. Read the installer's error, fix it, and run step 7 again. `Operation not permitted` from `chown` or `chmod` usually means that `config/share` is a network mount that refuses them. Ask the user how the share is mounted, and do not work around it by changing the installer.

**`unrecognized option '--pipe'`** from `systemd-run`. Its version is older than 236. Replace the `as-service` file with this. It reads `nightagent.env` as a shell script, so values with spaces, `$`, `;`, `&`, backticks or brackets must be in single quotes there. If the service file sets other variables or another `PATH`, add them. The new binary can also read the file itself, with `nightagent -environment /opt/nightagent/config/nightagent.env -config ... doctor`, run as the service account. The binaries of the old and the middle release have no such option:

```sh
sudo tee /root/nightagent-migration/as-service >/dev/null <<'EOF'
#!/bin/sh
cd /opt/nightagent/config
A=$(systemctl show -p User nightagent | cut -d= -f2)
exec sudo -u "$A" env -i HOME="$(getent passwd "$A" | cut -d: -f6)" PATH=/usr/local/bin:/usr/bin:/bin \
  sh -c 'set -a; . /opt/nightagent/config/nightagent.env; set +a; exec "$@"' sh "$@" </dev/null
EOF
```

**`ls: cannot access '/opt/nightagent/config/share/results/*'`**, although the files exist. Your own shell expands the `*` before `sudo` runs, and it cannot read that folder. Use `sudo sh -c 'ls /opt/nightagent/config/share/results/*'`.

### The service does not start, or the old one still runs

**`activating` instead of `active`**. NightAgent stops right after it starts, and systemd tries again every five seconds. `systemctl start` reports success anyway. The reason is in the log, usually one of the messages below. Once you fix it, the service recovers by itself.

**`Start request repeated too quickly`** or `start-limit-hit`. You restarted the service more than five times in ten seconds. Run `sudo systemctl reset-failed nightagent`, then start it once.

**`HTTP 404` from `/api/test/harness`**, or no Harness section in Settings. The process of the old release is still running, because the installer does not restart it. Coming from the middle or the last 0.1.1, the sign is a last `service.started` line in the log that does not name `NightAgent 0.2.0`. Run `sudo systemctl restart nightagent`. If that does not help, compare `/opt/nightagent/bin/nightagent` with the file in `release/bin` using `cmp`.

**`unknown setting harness.command`** (or another `harness.` name that is spelled correctly). The old binary is reading the new settings. Either the install did not happen, or somebody rolled back only the binary. Finish step 7, or restore the old YAML file.

**`unknown setting harness.comand`**. A spelling mistake in the YAML file.

**`unknown setting logs.level`** (or another `logs.` or `recurring.` name, `folders.logs` or `folders.scheduled`). A 0.1.1 binary is reading settings that 0.2.0 saved. Remove the `logs:` and `recurring:` sections and `logs:` and `scheduled:` under `folders:`, or finish step 7.

**`mapping key "harness" already defined`**. Two `harness:` sections. Merge them into one.

**`cannot unmarshal !!str ... into []string`**. A list setting has a plain value. Write `extra_args: [--flag]`, not `extra_args: --flag`.

**`mapping values are not allowed in this context`**. Wrong indentation near the line it names.

**`harness.command requires an executable and {prompt}`**. The command lost its `'{prompt}'` item.

**`cannot unmarshal !!map into string`**. A placeholder lost its quotes. Write `'{prompt}'`, because YAML reads a bare `{prompt}` as a map.

**`open /opt/nightagent/config/nightagent.yaml: permission denied`**. The file belongs to root, usually after an edit with `sudo`. Run `sudo chown ACCOUNT: /opt/nightagent/config/nightagent.yaml`, with the account from step 1. The last list in step 11 shows other cases. Look at them before you change them. In the share, files that belong to other people are normal.

**`results directory is already owned by another NightAgent process`**. Two copies use the same share. Find them with `pgrep -af nightagent`. Often somebody ran `nightagent serve` by hand. Ask the user before you stop a process that you did not start.

**`bind: address already in use`**. Another program has the port. `sudo ss -ltnp` shows which one. Ask the user which of the two should move. The port is `server.port`, or `NIGHTAGENT_SERVER_PORT` in `nightagent.env`.

**The settings look like the defaults**, or `validate` says `valid` for a file that does not exist. A missing YAML file is not an error: NightAgent then uses its defaults. Check the path after `-config`.

### The harness test fails

**`exec: "claude": executable file not found in $PATH`**. The service only searches `/usr/local/bin`, `/usr/bin` and `/bin`, or the `PATH` in `nightagent.env` if there is one. It does not use yours. Put the full path in `harness.command`, or link the program into `/usr/local/bin`. A Node program that cannot find `node` fails the same way.

**`stat /home/night/.local/bin/claude: permission denied`**. The program is in a person's home folder, which the `nightagent` user cannot enter. Install it somewhere shared, such as `/usr/local` or `/opt`. Do not open up the home folder.

**`Not logged in · Please run /login`**. The `nightagent` user is not signed in. Your own sign-in does not count. Either the provider variables are missing from `nightagent.env`, or the user has to sign in as that account in their own terminal: `sudo -u nightagent -H claude`, with the full path if needed. Test with `as-service` or the `api` helper, never from your own account.

**`--dangerously-skip-permissions cannot be used with root/sudo privileges`**. You ran Claude Code as root. The service does not. Run it through `as-service`.

**`error: unknown option '- ...'`**. The old command order with a prompt that starts with a dash. Do step 8.

**The harness says that it needs a newer Node.js.** The service finds an older `node` than you do. Run `node --version` through `as-service`, then install the needed version where the service looks, or use a wrapper script that sets `PATH`.

**It works in your shell but not in the service.** Compare the environment, not the program. Your shell has another user, home, `PATH` and proxy settings. Use `as-service` to see what the service sees.

**`HTTP 401` from the `api` helper**. It could not read the login, for example because of unusual quoting. Do not print the password to debug it. Ask the user to open Settings in the browser and press the harness test button there.

**`curl: (7) Failed to connect`**. Look at the log for the line `listening on`, which shows the real address and port. If a drop-in file sets them, change the `api` helper.

### Settings changes do nothing

**A value in the YAML file is ignored, or a field in Settings is locked.** An environment variable wins. `env_overrides` in `diagnostics` shows which one. Change it in `nightagent.env`, then restart the service.

**`WARN harness.command: flags follow the prompt after "--"`**. The flags land after the `--` and the harness treats them as text. Put `'{extra_args}'` before `--` in the command, as in step 8.

**Extra flags disappeared after a click in Settings.** The harness buttons fill in a whole command and clear `extra_args` and `model`. Set them again, and save.

### Runs and reports

**A step is done but changed nothing.** The harness was not allowed to edit or run commands, and nobody was there to say yes. Read the answer in `results/<run>/<step>.md`. Then offer the user the flag from step 10, or a narrower permission rule in the harness's own settings.

**A step waits again and again.** Read the last event in the run's timeline and the end of its log, `results/<run>/.state/<prompt>.log`. If it is a real usage limit, waiting is correct. If the text only looks like one, narrow `budget.patterns`. To limit the waiting, set `budget.cutoff`.

**A usage limit fails the step instead of waiting.** The message does not match `budget.patterns`. Add its wording to the list.

**A step started over instead of continuing.** The harness no longer had the session, or the harness changed in between. NightAgent then starts a new session in the same working folder. The step's log says `Previous session is unavailable`, or the timeline names the new harness. Or the folder of the project changed: the timeline then says so, and the new session works in the new folder. See [What a step records](PROJECTS.md#what-a-step-records).

**`fatal: detected dubious ownership in repository`**. The repository belongs to another user than `nightagent`. Give the service account access to it, or ask the user whether to add the folder to that account's Git `safe.directory`.

**Last night's run never started.** Look in the log since the working hours opened (`schedule.start`) for `schedule.triggered`, then `run.nothing_to_start` (the inbox was empty) or `run.not_started` (a prompt is wrong, or the start failed and is tried again after five minutes), which give the reason. `schedule.missed` means the service was down for the whole of the working hours. The user can start it with **Run now** on the Prompts page. `sudo journalctl -u nightagent --since yesterday -o cat | grep -E 'schedule\.|run\.n'` shows them.

**`ERROR log.write_failed`** in the journal. The service cannot write its log folder, usually `share/logs`, because of its owner, a full disk or a mount that refuses it. The runs go on and the records stay in the journal. Give the folder to the service account like the rest of the share. Within ten seconds `log.write_resumed` says how many records are only in the journal.

**A step failed with `Execution window closed before the next attempt`**. It was interrupted or had to wait, and the run's stop time had passed. Retry in the web page starts it from the beginning.

**`can't evaluate field Harness`** in a report error. The old binary is using the new `report.html`. Restore the template from the backup too.

**The page looks old or buttons are missing.** The browser has the old page cached. Reload it without the cache.

### Not tested

The steps and the rollback were run on Ubuntu 24.04 on arm64 with a stand-in harness: from the last 0.1.1 to 0.2.0, and, before 0.2.0 existed, from the old release and from the middle one to the last 0.1.1. The standalone commands and a real Claude Code were run on Rocky Linux 9 with SELinux enforcing, before the installer copied Claude settings. Not covered by that:

- **From the old or the middle release straight to 0.2.0.** The blocks are the same as on the way to the last 0.1.1, and 0.2.0 reads the same settings.
- **Copying Claude settings with a real Claude sign-in or key helper.** Only what `doctor` and the harness test show counts. The copy is described in step 7.
- **SELinux or `fapolicyd` blocks the new binary.** The log shows `Permission denied` or `status=203/EXEC` although the file mode is right. Check `sudo ausearch -m avc -ts recent`, and try `sudo restorecon -Rv /opt/nightagent`. With `fapolicyd`, the administrator has to trust the new file. Do not switch either of them off.
- **RHEL 8 and x86_64.** The commands were checked with the RHEL 8 versions of the shell tools, but not with its systemd.
- **A share on a network mount.** See "The installer stopped halfway" above.
- **Coming from 0.1.0.** The steps should be the same, because the installer adds the templates that 0.1.1 introduced.

## Go back to a release without sources

This is for a later step back, from a release with [prompt sources](SOURCES.md) to 0.2.0 or another release that does not know them. Such a release refuses to start with `sources` in `nightagent.yaml`. After 0.1.1, the [roll back](#roll-back) above restores the old file, but steps 1 to 3 here still apply.

Do steps 1 to 3 while the release with sources still runs:

1. Let the runs end, and wait until no copies are waiting: `copies_waiting`, `copies_failed` and `publishing` are 0 for every source in `GET /api/sources`. A copy that still waits is not made by the older release. The answers themselves are safe in `share/results`.
2. Empty the chain of prompts from sources: let them run, or remove them. An older release with a queue may refuse the new fields in `results/.queue`, and one without a queue ignores it.
3. Prompts that wait in a source stay there and do not run. Copy those you need into the inbox.
4. Stop the service. Save a private copy of the settings; it can hold keys:

   ```sh
   sudo systemctl stop nightagent
   sudo cp -p /opt/nightagent/config/nightagent.yaml /opt/nightagent/config/nightagent.yaml.with-sources
   ```

5. Remove the whole `sources` list from `nightagent.yaml`, and every `NIGHTAGENT_SOURCE_*` line from `nightagent.env`.
6. Follow [Go back to an earlier release](OPERATIONS.md#go-back-to-an-earlier-release) for the other settings the older release refuses. Then install it, run its `validate`, and start the service.

`results/.instance` and `results/.sources/` can stay: older releases ignore them. When you update again, put the `sources` list and the variables back, then delete the copy. Keep `results/.sources/` for that, or a prompt that ran but could not be removed from a source runs again.
