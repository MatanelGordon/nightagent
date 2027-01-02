# Configuration

The shipped `nightagent.example.yaml` lists and comments every option. Open Settings for the effective value and the source of any override. In the CLI use `nightagent -config PATH COMMAND`. The default is `nightagent.yaml` in the current directory.

Every YAML key can be overridden with `NIGHTAGENT_<SECTION>_<KEY>`. For example, set `NIGHTAGENT_SERVER_PORT=9080`. List environment variables accept YAML or JSON arrays such as `["Sunday","Monday"]`. Values are used in this order, highest priority first.

1. `VLLM_URL`, `VLLM_MODEL`, or `VLLM_TOKEN` for their corresponding built-in model settings.
2. `NIGHTAGENT_MODEL_<ID>_<FIELD>` for a model field, then other `NIGHTAGENT_*` variables.
3. YAML file.
4. Built-in defaults.

The Settings page groups related values and shows an "i" when a setting needs an explanation. **Save settings** saves the changes in all sections.

Settings that another tab or program saved in the meantime are kept. If the same setting changed there and here, the page shows both values and asks which one to keep: **Use the latest version** or **Keep mine**. The working hours are one question, because the days, the times and the lines of the form are one decision. When any of them changed there and you changed any of them here, also another one, the page shows the hours of both in words, such as `Sun–Thu 18:30–07:30`, and your answer takes the four settings behind them from one side. So no save mixes the days of one tab with the times of another. NightAgent checks the chain when it saves, including when it retries after a conflict. If removing the last weekday would leave prompts of the chain without working hours, the weekdays stay in place. Choose **Run now**, **Keep the weekdays** or **Move to drafts**. The same is asked when several lines of hours were saved and the one that is left has no day. The middle choice is then **Keep the saved hours**, which brings the lines back.

The page masks secrets, displays environment overrides as read-only, and writes YAML through a synced temporary file and atomic rename. The save preserves settings, while YAML comments remain in the example file. Listener address, port, base path, and folder paths other than `folders.context` take effect at restart. Other edits apply to subsequent operations. On each chosen day, working hours begin at `schedule.start` and end at `schedule.stop_after`. After that NightAgent starts no attempts, including retries. Attempts already running can finish. Times use `schedule.timezone`. If the stop time is earlier than the start time, the working hours cross midnight. With rows in `schedule.windows`, each row has its own days and times. See [When a prompt runs](#when-a-prompt-runs) and [Different hours on different days](#different-hours-on-different-days).

On the Settings page, **Working hours** is one form without a mode. At the top a strip draws the week, Sunday first, with the open hours in amber: one block from each evening to the next morning. Below it every set of hours is one line: seven day buttons, both times in one field, such as `18:30 – 07:30`, and how long that is, such as "13h, to the next day".

- Click a day to pick it, or press on one and drag over others. A day belongs to one line: picking it takes it from the line that had it. A line without a day says "Pick its days"; when it is the only line it says "No day picked: nothing starts by itself."
- A time is text on the 24-hour clock. `1830`, `18:30`, `18.30`, `7` and `6:30 pm` are all read, and the field shows `HH:MM` when you leave it. Arrow up and down change it by 30 minutes. What is not a time stays in the field with the reason and is not saved. An empty end means 24 hours. The budget **Cutoff** is the same kind of field.
- **Other days, other hours** adds a line with the days that no line has yet and the times of the line above. **×** removes a line; the last one has none. There are at most 14 lines.
- The time zone stands at the right of the add line. Click it to change it.
- One line is saved as `schedule.days`, `schedule.start` and `schedule.stop_after`, and several as rows of `schedule.windows`. A file that has one row is shown and left as it is until you change the hours.
- What Save refuses gets the reason under its line, for example "Pick at least one day."
- While an environment variable decides the hours, the form is read-only and names the variable.

To enter "Sunday to Thursday 18:30 to 07:30, Friday and Saturday 00:00 to 23:00" from the default hours: set the start to 18:30, press **Other days, other hours**, set the times of the new line to 00:00 and 23:00, then **Save**.

**Run now** on **Prompts** starts every prompt of the chain at once instead of waiting for working hours. Such a run stops at the next `schedule.stop_after` that lies ahead, or with rows when the working hours close, and uses the next occurrence of the cutoff time. A prompt that **Run now** starts by itself, from Add a prompt, Run again or the Drafts tab, has no stop time and no cutoff. Running processes keep the configuration they started with.

## Sources

The optional top-level `sources` list describes places whose Markdown prompts can be scheduled, see [Prompt sources](SOURCES.md). When the list is absent, NightAgent uses `folders.inbox` exactly as before. That implicit source has the ID `default`. You may include `default` in the list to set its display name, enabled state, priority or timeout, but its folder and scheduling behavior continue to come from `folders`.

```yaml
sources:
  - id: default
    name: Main inbox
    priority: 50
  - id: team
    kind: folder
    name: Team share
    path: /mnt/team
    inbox: waiting
    outputs: outputs
    schedule_by_name: false
    snapshot: move
    timeout: 30s
```

IDs begin with a lowercase letter, contain only lowercase letters, digits and hyphens, and are at most 32 bytes. `default` is reserved for `folders.inbox`. Other entries need a `kind`. Every source accepts these common keys:

| Key | Default | Effect |
| --- | --- | --- |
| `name` | The source ID | Display name. |
| `enabled` | `true` | Whether the source can be listed or scheduled. While it is off, copies of answers to it are held. |
| `priority` | `50` | Display order, from 0 to 100, highest first. The arrows in Settings write it. Starts follow the order of this list instead. |
| `schedule_by_name` | `false` | Whether starts collect its prompt names automatically. The default source uses `folders.schedule_by_name`. |
| `snapshot` | empty | `move`, `keep` or `copy`; empty uses `folders.snapshot`. Read-only sources always keep prompts. A source that keeps its prompts gives them to the first start of the working hours and to **Run now**, not to every later start of the chain. |
| `read_only` | `false` | Never change its prompts. Answers are still copied to `outputs` unless that is empty. |
| `timeout` | `30s` | Limit for one source operation, from 5 seconds to 5 minutes. |

The entry `default` takes only `name`, `enabled`, `priority` and `timeout`. Its name is **Inbox** unless you set another.

The `folder` kind adds:

| Key | Default | Effect |
| --- | --- | --- |
| `path` | required | Root folder. A relative path starts at the configuration folder. |
| `inbox` | `inbox` | Folder of the waiting prompts, below `path`. |
| `outputs` | `outputs` | Separate folder for copies of the answers, below `path`. Empty makes no copies. |

NightAgent makes a missing outputs folder, but never the root or the inbox, so a missing mount stays visible as an error. Source folders cannot overlap one another or NightAgent's own share folders.

The `s3` kind adds these keys. [S3 sources](SOURCES-S3.md) explains them, with the permissions a bucket needs.

| Key | Default | Effect |
| --- | --- | --- |
| `endpoint` | empty | Address of the storage, `http` or `https` without a path. Empty is AWS in `region`. |
| `region` | required | Region used to sign requests. |
| `bucket` | required | Name of the bucket. |
| `addressing` | `auto` | `path`, `virtual` or `auto`. |
| `prefix` | empty | Root of this source in the bucket. |
| `inbox` | `inbox/` | Prefix of the waiting prompts, below `prefix`. |
| `outputs` | `outputs/` | Prefix for copies of the answers, below `prefix`. Empty makes no copies. |
| `access_key_id` | empty | Access key. It and the secret may be empty only for a read-only source. |
| `secret_access_key` | empty | Secret. |
| `session_token` | empty | Secret. Only for temporary credentials. |
| `ca_file` | empty | PEM file with more certificate authorities to trust. |
| `refresh_interval` | `1m` | How long a list of waiting prompts is reused, from 10 seconds to 1 hour. The Prompts page may ask [more often](SOURCES.md#health). |

The `sftp` kind reads prompts from a folder on an SFTP server. It signs in with a private key or with a password, and a private key itself is never in this file. The source may write to the server: with `read_only: false` (the default of the settings file; a new source in Settings starts with it on) NightAgent takes a prompt by moving it into `.nightagent/claims` in the prompts folder, deletes it after its run, and can copy answers to an answers folder. Every file is written under a temporary name in `.nightagent/tmp` and renamed when it is complete. With `read_only: true` it writes nothing: it takes no claim, moves and removes no prompt and copies no answers, so a prompt stays in the folder and runs again at the next start until you remove it, and `outputs` must be empty. What is written, and what is and is not guaranteed, is in [SFTP sources](SOURCES.md#sftp).

| Key | Default | Effect |
| --- | --- | --- |
| `host` | required | Name or address of the SFTP server. |
| `port` | `22` | Port of the server. |
| `user` | required | User to sign in as: one name of at most 64 bytes, without spaces. |
| `path` | required | Folder on the server that holds the prompts. Absolute. |
| `host_key` | required | The server's public key as one line, such as `ssh-ed25519 AAAA…`. NightAgent connects only to a server that shows this key. Ed25519, ECDSA and RSA keys are accepted; a certificate and other types, such as `ssh-dss`, are refused. |
| `auth` | `key` | How NightAgent signs in: `key` for a private key, or `password` for the password of the account. |
| `key_file` | empty | Full path of a file on this machine with the private key, at most 64 KiB and outside the folders of NightAgent. NightAgent reads it when it connects and never stores its content. A key with a passphrase is not supported. |
| `key_env` | empty | Name of an environment variable that holds the private key, in upper case, such as `NIGHTAGENT_SFTP_KEY`. |
| `password` | empty | Secret. The password of the account, from 1 to 1024 bytes without control characters. Only with `auth: password`. Prefer the environment variable `NIGHTAGENT_SOURCE_<ID>_PASSWORD`, which keeps it out of this file. |
| `outputs` | empty | Answers folder: a full path on the server for copies of the answers, such as `/answers`, without `.`, `..` or a slash at the end. It must be separate from `path` (not the same, not inside it and not above it). Results and responses are made below it as `results/<run>/` and `responses/<run>/`. Empty makes no copies. It must be empty while `read_only` is true. There is no archive setting: no kind has one. |
| `claim_mode` | `auto` | How a start takes a prompt so that no other NightAgent runs it too. `auto` uses `posix-rename@openssh.com` when the server offers it and the plain rename otherwise. `atomic` refuses a server without it. See [Claims on an SFTP server](SOURCES.md#claims-on-an-sftp-server). |
| `read_connections` | `3` | How many connections read prompts at the same time, from 1 to 8. |
| `write_connections` | `2` | How many connections to the server write at the same time, from 1 to 4. Claims, writes, removes and copies of answers use them, never a read. None is opened while the source is read only. |
| `refresh_interval` | `1m` | How long a list of waiting prompts is reused, from 10 seconds to 1 hour. |

The common keys `read_only` (default `false`) and `timeout` (default `30s`) apply too. The `timeout` is the time limit of one call: the wait for a free connection, the sign-in and the operation together.

With `auth: key`, set exactly one of `key_file` and `key_env` and no `password`. With `auth: password`, set `password` and leave both key fields empty. NightAgent offers the password once per connection. A value outside its bounds is refused, never changed to the nearest allowed one. The settings are refused with one of these texts:

| Text | Cause |
| --- | --- |
| `sources.<id>.auth must be key or password` | Another value of `auth`. |
| `sources.<id>.key_file or key_env must be set` | `auth: key` without a key. |
| `sources.<id>.key_file and key_env cannot both be set` | `auth: key` with both. |
| `sources.<id>.password must be empty when auth is key` | A password beside `auth: key`. |
| `sources.<id>.password is required when auth is password` | `auth: password` without a password. |
| `sources.<id>.key_file and key_env must be empty when auth is password` | A key field beside `auth: password`. |
| `sources.<id>.password must be from 1 to 1024 bytes without control characters` | The password is too long or holds a control character. |
| `sources.<id>.read_connections must be from 1 to 8` | The number is outside its bounds. |
| `sources.<id>.write_connections must be from 1 to 4` | The number is outside its bounds. |
| `sources.<id>.refresh_interval must be from 10s to 1h` | The time is outside its bounds. |
| `sources.<id>.port must be from 1 to 65535` | The port is not a port. |
| `sources.<id>.host_key must be one public key line, …` | The text is not one public key. |
| `sources.<id>.host_key must be a plain host key of type Ed25519, ECDSA or RSA, not a certificate` | The line is a host certificate or a key of another type. |
| `sources.<id>.claim_mode must be auto or atomic` | Another value of `claim_mode`. |
| `sources.<id>.outputs must be empty while read_only is true: …` | `outputs` is set on a read-only source. |
| `sources.<id>.outputs must be an absolute folder without . or .. parts or a slash at the end` | `outputs` is not a clean full path. |
| `sources.<id>.outputs must be separate from sources.<id>.path` | The answers folder is the prompts folder, inside it or above it. |

The prompts are the regular `.md` files directly in `path`, each at most 8 MiB; links, folders and hidden files are left out, and a folder whose listing is larger than 10000 entries or 4 MiB is refused. Each list and each read has its own `timeout`, and the connections are kept and reused, see [the connections of an SFTP source](SOURCES.md#the-connections-of-an-sftp-source). An error text from the server is cut to 300 bytes. To get the host key line, use **Fetch host key** in Settings, or run `ssh-keyscan -t ed25519 sftp.example.com` and copy the part after the host name. Then compare its fingerprint with the one the server's owner gives you (`ssh-keygen -lf` on the server's own key file prints it) before you trust it: the scan alone proves nothing about who answered. When the server later shows another key, the source stops with an error until you save the new line. See [SFTP sources](../SECURITY.md#sftp-sources) for the risks.

Override a source key with `NIGHTAGENT_SOURCE_<ID>_<KEY>`, in upper case and with hyphens in the ID as underscores. For example, `NIGHTAGENT_SOURCE_TEAM_ENABLED=false` and `NIGHTAGENT_SOURCE_TEAM_TIMEOUT=45s` override the example above, and `NIGHTAGENT_SOURCE_LAB_MINIO_SECRET_ACCESS_KEY` sets the secret of the source `lab-minio`. Every key in the tables above has such a variable, but not `id` and `kind`. A variable changes a source that is in the file. It cannot add one, and `path`, `region` and `bucket` must be in the file as well. `nightagent validate` fails on source variables that match no configured source or key, which catches misspellings.

Secrets are left out of diagnostics, hidden in logs, and never returned in clear text by Settings or the API. Put them in the service environment when practical.

Settings tests a connection before it saves it. What you write into the file by hand is only checked for its form, so run `nightagent doctor` afterwards. The file is the only place that holds your sources: see [Keep your sources when the VM is rebuilt](SOURCES.md#keep-your-sources-when-the-vm-is-rebuilt).

## LLM models

The optional top-level `models` list adds OpenAI-compatible endpoints. Manage them in **Settings › LLM models**, whose app address is `#settings/models`. A section shows its everyday settings first and the others under a closed **Advanced**; a list, such as `budget.patterns` or `budget.exit_codes`, is typed there with one entry per line. Every section of Settings has its own address, such as `#settings/logs`; `#settings` is Working hours. Each model can be used for any combination of **Report generation**, **Activity inquiry**, **Settings assistant** and **MCP assistant**, or for none. One use belongs to at most one model. Assigning it to another model moves only that use, names the model it moved from and leaves every other use where it was.

Press **Show as a canvas** to see models and their uses together. Drawing or removing an arrow saves that assignment at once.

```yaml
models:
  - id: night-qwen
    kind: openai
    name: Night Qwen
    url: http://vllm:8000
    model: qwen/qwen3
    token: ''
    context_window: 64000
    reserved_output: 4096
    reasoning_effort: ''
    temperature: 0.2
    request_timeout: 2m
    chars_per_token: 3
    uses: [report, logs, settings, mcp]
```

IDs follow the same rule as source IDs: a lowercase letter, then lowercase letters, digits or hyphens, at most 32 bytes. `openai` is currently the only kind. It means **OpenAI-compatible endpoint** and accepts these fields:

| Key | Default | Effect |
| --- | --- | --- |
| `name` | The model ID | Display name. |
| `url` | required | HTTP or HTTPS server root, with or without `/v1`. Put credentials in `token`, not here. |
| `model` | required | Model ID sent in requests. |
| `token` | empty | Bearer token. Settings masks it. |
| `context_window` | `64000` | Total tokens available to one request. |
| `reserved_output` | `4096` | Maximum output tokens. Must be smaller than the context window. |
| `reasoning_effort` | empty | Empty, `none`, `minimal`, `low`, `medium`, `high` or `xhigh`. |
| `temperature` | `0.2` | Sampling temperature from 0 through 2. |
| `request_timeout` | `2m` | Positive limit for one HTTP request. |
| `chars_per_token` | `3` | Estimate used when `/tokenize` is unavailable. |
| `uses` | empty | Any of `report`, `logs`, `settings` and `mcp`. `settings` is the **Settings assistant**, `mcp` the [helper model of AI sessions](MCP.md#the-helper-model). |

Override a field with `NIGHTAGENT_MODEL_<ID>_<FIELD>`, uppercasing the ID and changing its hyphens to underscores. For example, `NIGHTAGENT_MODEL_NIGHT_QWEN_TOKEN` sets the token above, and `NIGHTAGENT_MODEL_NIGHT_QWEN_USES='[report, logs]'` sets its uses. An override locks that field in Settings. It changes a model already in the file; it does not add one. `nightagent validate` refuses variables that match no configured model or field.

The built-in model has the ID `default`. Its endpoint and limits remain under `report.url`, `report.model`, `report.token`, `report.context_window`, `report.reserved_output`, `report.reasoning_effort`, `report.temperature`, `report.request_timeout` and `report.chars_per_token`. `VLLM_URL`, `VLLM_MODEL`, `VLLM_TOKEN` and the corresponding `NIGHTAGENT_REPORT_*` variables still override them. It appears in **LLM models** only when `report.url` is set.

An optional entry for `default` may contain only `id`, `name` and `uses`. When it has no `uses`, the built-in model takes every use that no other model names. `uses: []` assigns it none. This is the compatibility rule: a settings file with the old `report.*` fields and no `models` list keeps using that endpoint for Report generation, Activity inquiry and the Settings assistant without edits. When Settings moves a use away from that implicit default, it saves the remaining uses so removing the new model does not silently assign the use back.

Settings tests a new or changed URL, model ID or token before saving it. Limits and uses can change without another connection test. Changing to a non-empty URL requires the token again or an explicit empty token; clearing the URL keeps the saved token but sends nothing. A token from the environment can go only to an unchanged or environment-set URL. Settings refuses any user information inside a URL. An older configuration with it still starts and uses it, but API answers show the fixed form `https://…@host`; startup and `doctor` tell you to move the credential to the model's token field.

## Choose a harness

The harness is the coding agent NightAgent runs. The `harness` section spells out its command, so switching means changing the command, not learning a new set of options. On the Settings page, **Fill in a harness** writes any of the recipes below into the form. Save, then press **Test harness**, or run `nightagent doctor`, which prints the exact commands for new and saved sessions. In a YAML file, replace these keys in the `harness` section you already have, and clear `model` if it names another harness's model.

| Setting | What it controls |
| --- | --- |
| `command` | Executable and arguments for a new session. |
| `extra_args` | Flags added to every run, such as `--dangerously-skip-permissions`. They go where `{extra_args}` stands, or at the end of the command. `model` and the prompt's own `model` and `extra_args` follow them. With a project, the order is Settings, project, prompt: the `extra_args` of the [defaults of the project](PROJECTS.md#defaults) come before those of the prompt. |
| `resume_args` | Arguments that continue a saved session, added after the extra flags. With neither these nor a `resume_command`, a waiting prompt starts over in a new session. |
| `resume_command` | The whole command for a saved session, for a harness that resumes differently. When set, `command` and `resume_args` are not used for saved sessions. |
| `dir_args` | Arguments repeated once for each available prompt-files, context or project context folder, in that order. A non-empty list needs `{dir}` in one argument and must omit `{extra_args}`. The default is empty, so NightAgent widens no harness access unless a configuration or preset asks it to. |
| `output_dir` | Where a prompt without a `workdir` of its own puts new files (a prompt can name its own folder with `output_dir` in its front matter, which wins; a `workdir` alone means no note): an absolute path, or a path relative to the configuration directory that stays inside it. NightAgent puts a short note before the prompt of a new session that names the folder, and the answer page and the report of the step say where the new files are (see [New files in the answer and the report](#new-files-in-the-answer-and-the-report)). With `output_per_step` on, the note names a new folder of its own inside this one. A prompt that uses `{output_dir}` gets the folder filled in and no note. A prompt with a `workdir` or a `project` has no output folder of the setting, but `{output_dir}` in its text becomes the folder it works in. The agent makes the folder; NightAgent does not. Empty, the default, adds no note. Refused: a value over 1,024 bytes; a value with `..`, a control character, a line or paragraph separator, an invisible format character, `{` or `}`; the configuration directory itself; and a folder that is one of the `folders.*` values or the folder of a template file, or lies inside one. The check follows symbolic links and ignores letter case. A path that is or passes through a symbolic link whose target does not exist cannot be checked, because nothing says where it will lead once the target is made; folders that are simply not there yet are fine. The same holds for the folders it is compared with: while a `folders.*` value or the folder of a template file is behind such a link, no output folder can be checked and the text names the setting to repair. Such a folder does not stop the start of NightAgent, which warns instead, but a save that sets it is refused, and so is a session that would use it. The check runs when the settings are loaded or saved, and again before each session, see [The output folder check](#the-output-folder-check). |
| `output_per_step` | Default `true`. Only matters while `output_dir` is set. Each prompt gets its own new folder in the output folder, with a generated name such as `/tmp/k7m2x4q5w3hn6tbd`. The name is 16 random letters and digits and never comes from the name of a prompt, a chain or a source. `false` puts the new files of every prompt in the output folder itself. A prompt that names its own `output_dir`, a prompt with a `workdir` or a `project` and a session that was told a shared folder get no folder of their own. A step keeps its folder for every new session, also for **Retry**, see [The output folder check](#the-output-folder-check). |
| `output_note` | The file with the note that names the output folder, with `{output_dir}` for the folder. Default `templates/output.txt`. A missing file gives the built-in text. See [Template files](#template-files). |
| `files_note` | A template put before the prompt when files, context or a project context are available and the prompt uses none of `{files}`, `{context}` and, when its project has a context folder to give, `{project_context}`. Empty disables it. |

Each YAML array entry is one argument, and no shell is involved. `{prompt}`, `{night_note}` and `{session_id}` are replaced inside an argument. The prompt, night note, continue prompt and files note can use `{files}`, `{context}`, `{project}` and `{project_context}`. The last two are for a prompt with a project, see [Context folder](PROJECTS.md#context-folder). `{extra_args}` must be an entry of its own. End a command with `--` and `'{prompt}'` when the harness allows it, so that a prompt starting with a dash, such as a Markdown list, is not read as a flag. Such a command needs `'{extra_args}'` before the `--`, because flags after it are read as text. `nightagent doctor` warns when it is missing.

The flags in the recipes for Claude Code, Codex and Copilot skip permission checks, so the harness can run any command as the service account. Use them on a VM where that is acceptable. Without them, set `extra_args: []`, but nobody is there at night to approve anything, so the harness usually cannot edit, test or commit, and the step can still end as done.

### Claude Code

```yaml
harness:
  command: [claude, -p, --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
  resume_command: []
  resume_args: [--resume, '{session_id}']
  dir_args: [--add-dir, '{dir}']
  extra_args: [--dangerously-skip-permissions]  # works without asking
```

`--add-dir` also allows edits. Claude Code can load skills, commands and subagents from a `.claude/` folder inside an added directory. Use only trusted folders, or set `dir_args: []` to leave access unchanged.

### Codex

```yaml
harness:
  command: [codex, exec, --json, --skip-git-repo-check, '{extra_args}', --, "{night_note}\n\n{prompt}"]
  resume_command: [codex, exec, '{extra_args}', resume, --json, --skip-git-repo-check, --, '{session_id}', '{prompt}']
  resume_args: []
  dir_args: []
  extra_args: [--dangerously-bypass-approvals-and-sandbox]  # works without asking
```

Without a flag, Codex can only read files. `extra_args: [--sandbox, workspace-write]` lets it edit the working directory with its sandbox on, but it cannot commit, because the sandbox protects `.git`. On Linux the sandbox also needs unprivileged user namespaces, which some distributions turn off. Write a flag that accepts several values with an equals sign, such as `--image=plan.png`, or it takes the next argument too.

### Copilot

```yaml
harness:
  command: [copilot, -p, "{night_note}\n\n{prompt}", --output-format, json, --stream, 'off', --no-ask-user, --no-auto-update]
  resume_command: []
  resume_args: ['--resume={session_id}']
  dir_args: [--add-dir, '{dir}']
  extra_args: [--allow-all]  # works without asking
```

### Pi

```yaml
harness:
  command: [pi, --print, --mode, json, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
  resume_command: []
  resume_args: [--session, '{session_id}']
  dir_args: []
  extra_args: []
```

Pi does not ask for permission, so it needs no extra flag.

### Anything else

Any command that takes a prompt and exits works, including your own wrapper script:

```yaml
harness:
  command: [/usr/local/bin/my-agent, --prompt, '{prompt}']
```

To run the harness on another machine over SSH, put `nightagent-ssh` in front of any of these commands. [Docker and SSH](DOCKER.md) explains it, with or without Docker.

NightAgent recognises the JSON lines of the four harnesses above, and of tools that copy Claude's `stream-json`. From them it reads the session, the final answer and failures. From any other harness it takes everything printed to standard output as the answer, and a nonzero exit code as a failure.

A failure counts as a usage limit when `budget.patterns` matches the reason the harness gives. If it gives none, the last ten lines of standard error count, without stack traces, and so does the last line of a plain-text answer, unless the attempt timed out. Without a recognised session, the wait starts the prompt again from the beginning. A run that Claude Code stops at your own `--max-budget-usd` fails at once, because another attempt would spend that amount again.

You can switch while a run is active. Attempts already running finish with the old command. A step that is waiting starts a new session in the new harness, in the same working folder, and its timeline says so. NightAgent tells harnesses apart by the name of the executable. If both commands start with the same launcher, such as `npx`, the new harness is first asked for the old session, and starts a new one when it reports that the session does not exist.

### Settings from earlier releases

Earlier releases kept these settings under `claude`. `claude.command`, `NIGHTAGENT_CLAUDE_COMMAND` and the others still work, and saving from the Settings page moves them to `harness`. If both are set in YAML, `harness` wins; the API refuses a request that sends both. `GET /api/settings` returns them under `harness` only.

### The output folder check

`harness.output_dir` is checked at three moments, by the same rules. The folder of a prompt (`output_dir` in its front matter) is checked before each session by the same rules; the reason then names `output_dir of the prompt`. They find two kinds of problem:

- **Refused:** a folder that can never be right, such as `..`, a control character, the configuration directory, or a folder of NightAgent, also when a link leads there.
- **Cannot be checked:** the folder, or one it is compared with, is behind a symbolic link whose target does not exist, or the disk or network share does not answer within 2 seconds. This often ends by itself, for example when a disk is mounted later. When a folder has both problems, it is refused.

**When NightAgent starts.** A refused folder stops the start with the reason. A folder that cannot be checked is a warning: NightAgent starts, Activity shows `settings.output_dir`, `GET /api/settings` has the text in `warnings`, and `doctor` and `validate` print it as `WARN`. Prompts with a `workdir` of their own run as always. A new session that is told the folder fails until the folder is repaired; one that goes on waits up to 15 minutes for a disk that does not answer (see below). No restart is needed after the repair, or after a change of `harness.output_dir`. A changed `folders.*` path is used from the next restart on, and until then the output folder is checked against the old one; the warning says so.

**When the settings are saved.** A refused folder is never saved: **Save** answers with the reason and keeps the earlier value. A folder that cannot be checked refuses the save only when the save changes `harness.output_dir`, or brings the problem with a new `folders.*` path or template file. Any other save goes through, so a service that started with the warning can still be configured.

**Before each session that uses the folder.** The check runs again against the file system as it is then, so a symbolic link that was made or pointed elsewhere after the settings were loaded is seen. This covers the first attempt of a step, a retry, a session that goes on, and the new session after a lost one. If the folder is refused, or is behind a link that cannot be followed, the harness is not started and the step fails at once, without a retry, because a person has to look first. Activity shows `step.failed` with `phase=prepare` and the reason, which names `harness.output_dir` and the cause, for example "the prompt was not started, because its output folder is no longer allowed: harness.output_dir must not be folders.share or a folder inside it". When `harness.output_dir` is a link, the reason also says where it leads now: "(harness.output_dir is /home/night/out, which now leads to /home/night/share/inbox)". Other steps are not held: what is behind the failed step follows [Run after a failure](#run-after-a-failure). Repair the link or change the setting, then press **Retry**. When the reason names `output_dir of the prompt`, **Retry** helps only after a repair, because it reads the archived copy of the prompt; if the path itself is wrong, correct it and add the prompt again. Nobody looked at that folder before, so the reason of a first session says "is not allowed".

A disk that sleeps can need a moment. When the folder does not answer within 2 seconds, NightAgent asks again for up to 2 seconds more. If there is still no answer, a new session, also the one after a lost session, is not started and the step fails in the same way, with the reason "the prompt was not started, because its output folder (harness.output_dir) did not answer within 2s, nor within 2s more: check that the disk or the network share is there". A session that goes on waits longer, see the next paragraphs. **Cancel** and a stop of NightAgent end the wait at once; a canceled step stays canceled and is not failed.

**A session that goes on**, after a usage-limit wait, an automatic retry or a restart, is not told the folder again and keeps writing to the one it was told. So that folder is checked, the one the step keeps in `run.json`, and not the setting, which may have changed meanwhile. The reason then begins with "the session was not continued", and names the folder when it is no longer the one of the setting. This holds for a prompt that uses `{output_dir}` too; its step keeps the folder in `run.json` too. Only a session that such a prompt started in an earlier release is checked against the setting as it is now. The failed step keeps its session ID and its folder in `run.json`. **Retry** does not continue that session: it starts the prompt over in a new one, which is told the folder of the setting, or the one that the prompt names, or, for a step with a folder of its own, that same folder.

**When the folder of a session that goes on does not answer**, the step waits for it, because a Retry would lose hours of work. NightAgent looks again every 5 seconds, for at most 15 minutes; neither is a setting. Once the folder answers, the step goes on with the same session, in the same attempt. A folder that answers with a refusal, or that is now behind a link that cannot be followed, fails the step at once, also during the wait. An error counts as an answer, not as silence: when the program behind a mount dies, and every access then fails at once, the wait ends and the session goes on, although it cannot write to the folder. After 15 minutes the step fails with "the session was not continued, because its output folder (harness.output_dir) did not answer for 15 minutes: check that the disk or the network share is there".

- The step stays **Running** and keeps its lane (`chains.max_parallel_chains`), so with one lane nothing else starts meanwhile. The Queue, the run page and the step page say **Waiting for the folder** in place of "Running", the API and `night_look` say `waits_for: "folder"`, and Activity shows `step.folder_waiting` and later `step.folder_answered`.
- **Pause** does not end the wait: NightAgent does not look at the folder while the run is paused, that time does not count, and the step goes on after **Resume**, once the folder answers.
- When the working hours close at the stop time of the run, the step fails as one does that waits for its next attempt: "Execution window closed before the next attempt". That holds for a paused run too.
- **Cancel** ends the wait, and the step is canceled.
- When NightAgent stops or restarts, the step is queued with its session. After the start it goes on, and waits again for up to 15 minutes if the folder still does not answer.

A prompt with a `workdir` of its own and no `output_dir` has no output folder, so nothing is checked. The same holds for a session that was told no folder.

**A folder of its own** is checked at its base, `harness.output_dir`, and at the folder itself. So a link that appeared at `/srv/out/k7m2x4q5w3hn6tbd` and leads into the inbox is refused, and so is a base that now leads into the configuration folder. The wait for a folder that does not answer uses the base too, so one dead disk is one wait and not one for each step. When the folder of a step in `run.json` is not one that NightAgent made (its name is not 16 characters from `a-z` and `2-7`, or it is not the folder named in the record), the step fails at once and the record is not used as a path.

**Retry** of a step with a folder of its own uses that same folder, also when `harness.output_dir` or `output_per_step` was changed or emptied meanwhile. The reason of the step says so. When the folder cannot be used any more, for example because the base is refused now, choose **Run again**: it makes a new step, which gets a new folder from the settings of that moment. A prompt that uses `{output_dir}` itself has its folder on the step too.

The harness gets the variable `NIGHTAGENT_OUTPUT_DIR` with the folder of this attempt, also for a session that goes on and for a folder from the front matter. Without a folder it is not set, and a value of the same name from the environment of NightAgent never reaches the harness. Behind `nightagent-ssh` only the wrapper has the variable: the agent on the other machine learns the folder from the note or from `{output_dir}`. When `harness.dir_args` is set, it is also repeated once for the base folder (the folder itself when it is shared or comes from the front matter), after the project context, if that folder exists on this machine. Nothing is passed through `dir_args` behind `nightagent-ssh`, because the folder is on another machine, and nothing when the folder is missing or does not answer.

### New files in the answer and the report

When a step ends, NightAgent counts the files in its own folder, if the folder is on this machine. It counts regular files in all subfolders, follows no link, and stops at 1,000 files or after 2 seconds. The answer page and the report then get one line, written by NightAgent and not by the model. It is not saved in the answer file, because that file holds the words of the model and goes on to later prompts and to the source.

| Case | The line |
|---|---|
| Own folder with files | `New files: 3 in /tmp/k7m2x4q5w3hn6tbd` |
| More than were counted | `New files: 1,000 or more in ...` (also a smaller number when the time ran out) |
| Own folder, missing or empty | no line |
| Own folder that could not be counted: it cannot be read, or the count was not done in time, also because the count of another step was still running | `New files, if any, are in ...` |
| Shared folder, or a folder from the front matter | `New files, if any, are in /srv/reports/disk`. NightAgent cannot tell whose files they are |
| The harness works on another machine | the same words with the machine, such as `... in /srv/reports/disk on night@build-host` |

A folder under `/tmp` adds "The system may clean this folder." Many systems empty `/tmp` at a restart or after some days, and other accounts of the machine can list it. On a machine with several users, choose a private folder for `harness.output_dir`. NightAgent does not copy, serve or delete these files.

A report template of your own (`report.html_template`) does not show the line until `{{.OutputLine}}` is added to it.

## Writing prompts

Markdown files in `folders.inbox` are waiting files. Adding a file to the chain copies its exact bytes under `results/.queue`; editing or deleting the waiting file afterwards does not change that copy. On **Prompts › Add a prompt**, **New prompt** opens a Markdown editor with a name. The name becomes a .md file in Drafts before the prompt is queued or run. If that name already exists, change the name to preserve both prompts. Leaving the form, including with Escape, asks before discarding a chosen or edited prompt. **Upload** adds or runs a chosen Markdown prompt directly, and **Save draft** saves it in Drafts. **Drafts** searches prompts from Drafts and enabled shares or buckets. A selected prompt is shown in one row with **Change** to select another. When no step can be picked, the form says that the prompt waits for nothing. The answer destination appears as a note under the prompt. The [chain API](API.md#the-chain) can likewise upload text, add a waiting file, add a kept history copy, or import the runnable waiting files. [When a prompt runs](#when-a-prompt-runs) explains when each one starts.

Two settings control the compatibility and join behavior:

| Setting | Default | Effect |
| --- | --- | --- |
| `folders.schedule_by_name` | `true` | The first start of the working hours, and every later start of the chain, also takes the inbox files by their names, as the earliest releases did. With `folders.snapshot: keep` or `copy` the files stay in the inbox, so only the first start of the working hours and **Run now** take them: each runs once in the hours. When false, inbox files only wait until they are added to the chain or imported. |
| `harness.join_note` | `templates/join.txt` | Text put before a join's prompt, with `{count}` and `{answers}`. An empty path adds no join note. |

In `{answers}`, each parent gets a section that names its chain and prompt, in the order of the parents. A missing answer is marked as missing. An answer longer than 16 KiB, or a note that would pass 64 KiB, is cut, and the cut answer links to its saved result.

`folders.schedule_by_name` deliberately defaults to true when an existing configuration lacks it, so an upgrade never silently stops running the inbox. The shipped example configurations set it to false for fresh installs. Turn it off once you add waiting files to the chain on the Prompts page or through the API. Its control is under Settings › Working hours, and changes apply at the next start without a restart. The environment names are `NIGHTAGENT_FOLDERS_SCHEDULE_BY_NAME` and `NIGHTAGENT_HARNESS_JOIN_NOTE`.

When running by name is on, the default name layout is `<step>[chain][-slug].md`. For example, `1a-review.md` and `2a-test.md` run sequentially, while `1b-docs.md` runs in its own chain. Files such as `notes.md` are listed as ignored. A duplicate numeric position in a chain blocks the run. Number exchanges preserve file content, slug, and chain suffix. When running by name is off, any safe name ending in `.md` may wait in the inbox. `folders.snapshot` applies only to sources that run by name. Share folders should be on a filesystem that supports advisory locking, atomic rename, hard links (for putting a prompt back), and file synchronization.

### When a prompt runs

Two things decide it: the **working hours** and the **chain**.

The working hours run from `schedule.start` on each day of `schedule.days` until the next `schedule.stop_after`. The stop time may be past midnight, on the following day; left empty, the hours last 24 hours. **Settings › Working hours** shows the three values as one line. For different hours on different days `schedule.windows` holds rows, each with its own days and times, see [Different hours on different days](#different-hours-on-different-days).

| Setting | Example | Effect |
| --- | --- | --- |
| `schedule.days` | `[Sunday, Monday]` | The days on which working hours open. `[]` means there are none. |
| `schedule.start` | `'17:00'` | When they open, in `schedule.timezone`. |
| `schedule.stop_after` | `'07:30'` | When they close. Nothing new begins after it, and an attempt that is running can finish. |
| `schedule.windows` | `[Sun-Thu 18:30-07:30, Fri-Sat 00:00-23:00]` | Rows of days with their own start and stop. While there is at least one, the rows are the working hours, and the three settings above are kept and not used. `[]`, the default, means that the three above count. |

The chain is every prompt that was added, in order. It never closes: there is no nightly run that collects it. One rule starts it. **When a prompt in the chain can run, it runs:**

- inside the working hours, with no run at work: at once;
- while a run is at work: when that run ends, if the working hours are still open;
- outside the working hours: when they open;
- a prompt that waits for another one of the chain: after it, in the same run;
- a prompt that waits for a step of a run: in the next run after that step is done.

Each start takes everything in the chain that can run at that moment into one run, so two prompts that were added before the hours opened run side by side (in one [project](PROJECTS.md#one-at-a-time) one after the other), and a prompt added during a run gets the next run.

**What it waits for.** In **Add a prompt** nothing has to be picked: a prompt without a pick waits for nothing and runs on its own, as soon as it can. Picking a step makes it wait for that one, and picking it again takes that back. A step that already has a next step can be picked too: both then start when it ends, see [Several next steps](#several-next-steps). There is no **New chain** switch any more.

**Wait for a step that already runs.** **What it waits for** also shows every step of an unfinished run that has not ended, with where it stands, such as **Running since 00:14**. Pick one or several, also together with prompts of the chain. The new prompt starts by itself when they are done, and carries on the `{branch}` of the first step it waits for, unless another prompt carries that on already. It starts in the next run, also when the step has a next step in its own run. When such a step fails, the prompt starts all the same, and is told that the step failed and why (see [Run after a failure](#run-after-a-failure)). With **Last run must succeed** on, and whenever the step is canceled or skipped, the prompt stays in the chain and says so, for example **2b-tests failed**. Open it for the ways on: **Retry 2b-tests** runs the step again in its run, and the prompt starts when it is done; **Run anyway** drops the link, so the prompt starts without that answer; after a failure, switching **Last run must succeed** off lets it start too. **Retry** is offered only while the step can be retried: not while another run is at work, and not once the copy of its prompt is gone. What waits for that prompt waits with it, and everything else goes on.

**When the hours close during a run**, a step that is running can finish. A run that the chain starts stops when the working hours close, and never while they never close. **Run now** outside the hours stops at the next `schedule.stop_after` that lies ahead. The steps that made no attempt go back to the front of the chain, in their order and with their links, and start by themselves when the hours open again. In the run such a step says **Went on in the chain**: it is no failure, it is not under **Needs attention**, and it cannot be retried there, so nothing runs twice. This holds for runs that the chain or **Run now** started. A recurring run keeps its own rule: there such steps end as **Not started**, with **Retry**. A step that a person stopped stays stopped.

**A paused run waits for you.** While a run that the chain or **Run now** started is paused, closing time does nothing to its steps that have not started: the run stays paused and unfinished, and the chain stays behind it, as during the day. The chain says so at the run: "Paused. Nothing starts until you resume it." **Resume** applies the rule of that moment: inside the hours of the run it goes on, and after them its steps that made no attempt go back to the front of the chain. A start that fails is tried again after five minutes, or earlier when the chain or the settings change. Working hours that open with only prompts that cannot run are not tried again by the clock: they start when the chain, the settings or the step they wait for changes. A prompt that cannot run, for example because of a mistake in its front matter, stays in the chain with those that wait for it and says why; the others start without it.

**Prompts** opens on **Queue**. Its count includes queued prompts and unfinished steps. The growing view shows what finished last, the run at work with its progress, Pause, Resume and Stop, what is next, what is ahead, and the next run of each schedule that is switched on. Each prompt says in words where it stands, such as **Next**, **After A1 plan.md** or **Sat 26 Dec 17:00**. Lines show actual dependencies. Scroll over a flow to move the page, or hold Ctrl while scrolling to zoom. Finished successful steps open on the Markdown Answer. Raw shows the original text, and Output log shows a readable transcript with its own Raw switch. Retry is the primary action only for failed steps. Generate or regenerate a report from the Report tab. Step details and timeline appear beside the step tabs, or below them on a phone. The Run summary tab lists all steps and links to their reports and answers. Run summaries and step reports stay under Runs in the navigation. The run breadcrumb returns to Runs, and the browser title names the run. On a step, its report and its page the browser title names the step before the run. On a step, its report and its page the breadcrumb ends in the step's name, after Runs and the run. Step details name the harness as Settings does, such as Claude Code, and link to its settings. Runs with more than four steps open as a list. The Queue opens as a List while it shows three steps or fewer and as a Flow with more; once you choose Flow or List, this browser keeps your choice. Every card of the Queue counts as a step here: the steps of the runs it shows, the queued prompts and the next run of each schedule that is switched on. Flow, List and the phone list draw each step as the same card: its status beside its name, what it waits for in words, such as **After 1-facts.md and 1-reader.md**, and the links Answer, Report and Output log for whichever of them the step has. Above the Flow canvas each chain says how far it came, or after which failed step it stopped. Flow can be panned and uses full-size text. Its legend lists the states of the steps in the run. The header counts outcomes and attempts name their maximum. Chains are named by their first step. On a phone, the Steps tab of a run shows cards with attempts, usage-limit waits, duration and report links. Each step lists its report state. A failed run shows the full failure reason above the flow and in the Steps tab. A missing report explains why and offers **Generate report** when the step made an attempt. Embedded reports use the app navigation and scroll with the page.

**Add a prompt** and **Run again** say in one sentence when the prompt starts, for example "Starts right away.", "Starts after run 2026-12-26_1700." or "Starts Sat 26 Dec 17:00, when working hours begin." Choose when it runs, then press the footer button to confirm.

| Choice | Effect |
| --- | --- |
| **When working hours open** / **Add to queue** | **Add to queue** queues it to start during working hours. While the button is off, the line above it says why: no prompt is chosen, a written prompt lacks its name ("Give the prompt a name.") or its text, or its name is refused, for example because it is already in the queue. |
| **Run now** | Starts only this prompt, in a run of its own, and leaves the chain as it is. It is offered while working hours are closed. While another run is unfinished, this one waits and starts when that run ends. |
| **Save draft** | Keeps the prompt as a waiting file. |

**Run now** on **Prompts** starts the whole chain outside the working hours. Inside them there is nothing to start by hand.

Open a draft from its list. Its address includes the folder and prompt name, so reloading returns to that draft. In the draft editor, expand **Options** to choose a configured model, set a timeout with its unit, set the maximum number of retries or change the working folder. Deleting a draft requires confirmation, with **Keep draft** selected first.

Every prompt is written in the same editor window: in a draft, in **Add a prompt**, in the Queue and in a schedule. Its title bar names the file and shows a dot while there are unsaved changes, **Write** and **Preview** are tabs, and the status bar shows the line and column of the cursor. A text of more than 5,000 lines or 200,000 characters has no line numbers.

A draft is a waiting file that no start takes. It is never in the chain, and nothing runs it until you press **Run now** or **Add to the queue…** in its editor on **Prompts › Drafts**. Where files run by their names, a draft gets a name that does not fit: `1a-plan.md` becomes `plan.md`. A file whose name fits can run by name. If a start would skip it for now, **Drafts** says so. It is still eligible once the problem clears.

Without a weekday in `schedule.days`, and without a row in `schedule.windows`, there are no working hours, and nothing starts a prompt of the chain by itself. **Add to queue** and **Add all by name** then refuse and say so: choose **Run now** or **Save draft**, or choose a weekday. If NightAgent could not save its state, restart it before starting a run. The Activity page has the details.

If the chain still holds prompts that nothing will run, for example after a change in the settings file, **Prompts** says so on every tab, with the reason and three ways out: **Run now**, **Open settings** and **Move to drafts**. Moving several prompts loses the order between them.

**Move to drafts** leaves unchanged originals in their sources under their existing names. For example, if the source runs by name, `1a-plan.md` can still run at the next start. NightAgent saves the other copies of the chain as drafts in the Inbox.

Working hours can also pass while NightAgent is not running. **Prompts** then says which ones, and the chain goes on in the next working hours. After a restart inside working hours nothing is missed: the chain just goes on.

### Different hours on different days

`schedule.windows` gives each group of days its own hours, for example Sunday to Thursday from 18:30 to 07:30, and Friday and Saturday from 00:00 to 23:00. It is a list of rows. A row is days, a space, a start, a hyphen and a stop:

```yaml
schedule:
  timezone: Asia/Jerusalem
  days: [Sunday, Monday, Tuesday, Wednesday, Thursday] # kept, not used while there are rows
  start: '17:00'
  stop_after: '07:30'
  windows: # one row for each set of hours
    - Sun-Thu 18:30-07:30
    - Fri-Sat 00:00-23:00
```

- Days are `Sun`, `Mon`, `Tue`, `Wed`, `Thu`, `Fri` and `Sat`. Write a range (`Sun-Thu`), a list (`Mon,Wed,Fri`), both together, or `Every day`. A range may run over the end of the week: `Fri-Mon`.
- Times are on the 24-hour clock, `HH:MM`, in `schedule.timezone`.
- A stop that is not later than the start is on the next day. The same time twice is 24 hours.
- The day of a row is the day on which it starts: Thursday's hours of `Sun-Thu 18:30-07:30` close on Friday at 07:30.
- There are at most 14 rows.

NightAgent reads a row kindly and stores it exactly. It reads full names, any case, `7:30`, an en dash and white space of any kind, such as the no-break space of a pasted text, and it shows and saves the one form above: `sunday-thursday 18:30–7:30` becomes `Sun-Thu 18:30-07:30`. A file that was written by hand stays as it is until Settings saves that key. A row that cannot be read is refused with its number and the reason, for example `schedule.windows: row 2: pick at least one day`. So is a row that is not text, such as a number or an empty item.

**Which settings count.** While `schedule.windows` has at least one row, the rows are the working hours, and `schedule.days`, `schedule.start` and `schedule.stop_after` are kept as they are and not used. With no row, those three are the hours, as before. The Settings page writes the three when one line of hours is left, and the rows when there are several. A settings file without `windows` is read as before, and saving Settings while there are no rows writes no `windows` key.

**Environment.** `NIGHTAGENT_SCHEDULE_WINDOWS='[Sun-Thu 18:30-07:30, Fri-Sat 00:00-23:00]'` sets the rows and goes before everything else. `NIGHTAGENT_SCHEDULE_DAYS`, `NIGHTAGENT_SCHEDULE_START` and `NIGHTAGENT_SCHEDULE_STOP_AFTER` keep their meaning: they decide the hours. While one of them is set and `NIGHTAGENT_SCHEDULE_WINDOWS` is not, the rows of the file are not used, Settings shows the hours read-only, and the Settings assistant does not propose rows.

**Rows together.** The working hours are open while any row holds. An opening is the moment a row starts on one of its days.

| Rows | What happens |
| --- | --- |
| `Sun-Thu 18:30-07:30` and `Fri-Sat 00:00-23:00` | Open without a gap from Thursday 18:30 to Friday 23:00. A run that starts on Thursday at 20:00 has one stop time, Friday 23:00. Nothing stops at 07:30 or at 00:00. |
| Two rows that touch: `Mon 08:00-12:00` and `Mon 12:00-18:00` | Open from 08:00 to 18:00. |
| A row inside another: `Mon 00:00-23:00` and `Mon 10:00-12:00` | Open from 00:00 to 23:00. The inner row closes nothing. |
| The same day in two rows: `Mon 08:00-10:00` and `Mon 14:00-16:00` | Two stretches, closed between them. |
| The whole week open | Open, with no closing time: runs of the chain have no stop time. |
| Saturday to Sunday: `Sat 22:00-06:00` | The week has no end: Saturday's hours close on Sunday at 06:00. |
| 24 hours: `Fri 09:00-09:00` | Friday 09:00 to Saturday 09:00. With Saturday chosen too, the hours run on. |
| A night in which the clocks change | A time that the clock skips opens at the first minute after it. A time that comes twice counts the first time. The night is an hour shorter or longer. |

With rows, the words of [When a prompt runs](#when-a-prompt-runs) mean this:

- **When the hours close.** Rows that overlap or touch make one stretch, and the hours close at its end. That one time is the stop time of a run of the chain. The steps that made no attempt then go back to the front of the chain and start again at the next opening.
- **The first start of the working hours** is the first start after an opening. Each row opens once on each of its days, also while other hours are open: in the example Friday 00:00 is an opening. That start takes the inbox files that run by their names, and files that a source keeps run once for each opening. So a file put in the inbox on Thursday night is taken on Friday at 00:00 and not on Saturday. An opening never stops or restarts a run.
- **Run now** outside the hours, and a recurring run, stop when the working hours close: those that are open at the start, or else the next ones. **Run now** on Saturday at 23:30 in the example runs until Monday 07:30. With the whole week open there is no stop time. Without rows both keep their rule: the next `schedule.stop_after` that lies ahead.

**Prompts** ends its line about the working hours with the hours in words, also without rows: "Queued prompts start Sun 27 Dec 18:30. Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00." An all-day week reads “Every day, all day.” A row of 24 hours reads `Fri–Sat 24 hours from 09:00`.

A release before this one refuses a settings file with `schedule.windows`. See [Go back to an earlier release](OPERATIONS.md#go-back-to-an-earlier-release).

### Folders

**Settings › Folders & history** shows every folder with its full path, what it is for, and whether NightAgent can use it. `folders.share` is the **Data folder**. A relative path starts at the folder of the configuration file.

| Setting | Name in Settings | Default | What is in it |
| --- | --- | --- | --- |
| `folders.share` | Data folder | `share` | All folders below, unless one has a full path. |
| `folders.inbox` | Inbox | `inbox` | Prompt files that are not in the queue yet. |
| `folders.scheduled` | Schedules | `scheduled` | One folder for each schedule. |
| `folders.context` | Shared context | `context` | [Files that every prompt can read](#context-folder). Empty turns it off. |
| `folders.results` | Results | `results` | Answers, output logs and the state of every run. |
| `folders.responses` | Reports | `responses` | The morning reports. |
| `folders.logs` | NightAgent’s logs | `logs` | The [log](LOGS.md) of the service. |
| `folders.archive` | History | `archive` | [The copies of the prompts that ran](#history). New installations name it `history`. |
| `folders.projects` | Projects folder | `projects` | Where NightAgent makes the folders of new projects. See [The projects folder](#the-projects-folder). |

The value of every folder but the Data folder is a name inside the Data folder, such as `inbox`, or a full path, such as `/mnt/notes/inbox`, which is used as it is. **Browse** picks a folder and can make a new one. It shows folders only, and only in the Data folder, the configuration folder, the home of the service account and top folders such as `/mnt`, `/srv` and `/home`; other full paths can be typed. A change of a folder needs a restart, except `folders.context`.

Before a save, NightAgent checks the changed folders. It refuses a path that is a file, that it may not open, that another folder uses already, or that does not exist where it cannot create it. The inbox, results, reports and history must be writable; for the Data folder, schedules and the logs a read-only folder is a warning, and the shared context is only read. History and the shared context cannot be a link. NightAgent creates missing folders. It warns when folders are inside each other and when a network share is slow. Schedules and the shared context must be apart from the folders of runs, so there it refuses the change. A folder that was already wrong does not stop other settings from being saved. `nightagent doctor` prints the same findings as `WARN` lines.

NightAgent leaves the files of a changed folder in the old one, and Settings says how many. A folder that is already there keeps what is in it, so prompts in a new inbox can run. History is the exception: at the restart its copies are copied to the new folder, and the old folder stays as it was. Once the log has `history.copied` and **Runs › By prompt** shows the prompts, you can delete the old one. If the copy fails, or a run is missing because the disk of the old folder is not mounted, the log has `history.copy_failed` and the next start tries again. A file that differs between the two folders is never overwritten: the log names it. If you deleted the copies of a run yourself, the message comes back at each start until `history.keep_days` have passed.

The copy needs two things. The results folder stays the same, because its file `.history-folder` names the earlier history folders. And this release has started once with the old `folders.archive`, which writes that file: after an upgrade, start NightAgent before you change the folder. To move the results folder, or the Data folder with everything in it, stop NightAgent, copy the folder, and start it again.

In a container, a folder outside the volumes is refused, because it is lost with the container. See [Docker](DOCKER.md#change-where-the-files-are). NightAgent knows from the image, or from the marks of Docker, Podman and Kubernetes, that it is in a container. `NIGHTAGENT_CONTAINER=no` turns this off, for a system container that is run like a machine.

`folders.snapshot` says what happens to a prompt when a run takes it by its name. `move`, the default, takes it out of the inbox, so it runs once and only History keeps it. `keep` leaves it there too, so the next night runs it again; `copy` is another name for `keep`.

### The projects folder

`folders.projects` is where NightAgent makes the folders of new projects (**A new empty folder** in **New project**, see [Managed folders](PROJECTS.md#managed-folders)). It takes effect after a restart. A project that NightAgent made keeps its full path, so move this folder only while it is empty: the steps of those projects fail when their folder is gone. The five `projects.*` settings below still have no effect. An existing folder in the projects folder, or around it, cannot be added as a project. Another value for `folders.projects` frees the old place.

- It is a name inside the Data folder, or a full path. A change needs a restart.
- It must be apart from every other folder of NightAgent, in both directions and with links resolved. It may be inside the Data folder, as the default is, but it cannot be the Data folder or hold it. It cannot be or hold the configuration folder, or overlap a folder that holds keys of NightAgent. The folder of a project that NightAgent did not make must be apart from it too; that is checked when NightAgent uses the folder. It is compared only when you set it (a value other than `projects`, or `NIGHTAGENT_FOLDERS_PROJECTS`) or when it is in use, so a settings file from an earlier release that has an inbox or another folder at `<share>/projects` still loads.
- NightAgent does not make it at the start or on a save. It is made together with the first project that NightAgent makes, and gets the hidden file `.nightagent-projects` with a random id that `.projects/projects.json` also keeps as `managed_root_id`. Inside it each project has a box, `<id>/`, with `work/` and `context/`.
- A folder that exists, has something in it and has no mark is refused, also by a save in Settings that chooses it. A folder that holds only a mark is taken over, because NightAgent may have stopped between writing the mark and saving the list. A folder with a mark and other files that the list does not know is refused.
- When the mark is missing or is another one, for example because a disk is not mounted, NightAgent makes and deletes nothing there.
- When a change of the folder waits for a restart, the first project is refused until then, so that it is not made in the old place.
- To move the folder, stop NightAgent, move it together with the hidden file `.nightagent-projects`, change the setting and start again. Move it only while it is empty, or put it back: a project that NightAgent made keeps its full path, `<projects folder>/<id>/work`, so after a move its steps fail with a missing folder.
- While prompts run through `nightagent-ssh`, NightAgent makes no projects, so nothing new comes into the folder.
- If the folder is lost for good, NightAgent does not start a new one by itself. Stop it, make an empty folder, and write the `managed_root_id` of `.projects/projects.json` and a line end into `.nightagent-projects` in it. Files that were lost stay lost; their projects stay in the list with a missing folder until you remove them. A managed project whose box is lost also shows a missing folder.
- The default is in the Data folder, so everyone who can read the share can read the code of the projects in it. Point it at a full path elsewhere if that matters.

| Setting | Default | Allowed | Effect |
| --- | --- | --- | --- |
| `projects.temporary_days` | `7` | 1 to 365 | The days without activity that are suggested for a new [temporary project](PROJECTS.md#temporary-projects). Each project has its own days, so a change counts for new projects only. |
| `projects.warn_days` | `2` | 1 to 30 | How many days before the end of a temporary project its warning begins. A warning also lasts at least this long, and after the end and a whole warning the folder moves to the trash. Made shorter, a warning that stands begins again. |
| `projects.trash_days` | `3` | 1 to 90 | The days a project stays in the trash. Only days in which the service ran count. After them NightAgent deletes the folder for good, once an hour and only when nothing holds it. `delete_at` of the project is the earliest time. A shorter value does not make a deletion come at once. See [The trash](PROJECTS.md#the-trash). |
| `projects.min_free_gb` | `5` | 0 to 10000 | The least free space, in GB, on the disk of `folders.projects`. `0` switches the rule off. No effect yet: only a clone will be refused when the disk is low. |
| `projects.clone_timeout` | `10m` | `1m` to `2h` | The longest a clone may take. No effect until NightAgent can clone. |

These apply without a restart. The variables are `NIGHTAGENT_FOLDERS_PROJECTS`, `NIGHTAGENT_PROJECTS_TEMPORARY_DAYS`, `NIGHTAGENT_PROJECTS_WARN_DAYS`, `NIGHTAGENT_PROJECTS_TRASH_DAYS`, `NIGHTAGENT_PROJECTS_MIN_FREE_GB` and `NIGHTAGENT_PROJECTS_CLONE_TIMEOUT`. Releases before this one refuse the section `projects` and the key `folders.projects`; see [Operations](OPERATIONS.md#go-back-to-an-earlier-release).

### Prompt files

A prompt owns the folder `<stem>.files` beside it. For example, `report.md` owns `report.files/`; no other neighboring folder is taken or removed. Adding the prompt to the chain copies the folder with it, a run keeps it under `archive/<run>/.files/<step>/`, and Put back restores the folder before making the waiting prompt visible. Entries of the chain, run steps and history details include a `files` manifest with its file count, byte count and content digest.

NightAgent copies regular files, including dot files. Names must be valid UTF-8 without a backslash or NUL. Relative paths can have up to 16 levels and 1024 bytes. A symbolic link anywhere, a FIFO, socket, device or invalid name causes NightAgent to refuse the whole folder. The prompt stays waiting and the log records `prompt.files_refused`. An empty folder counts as no files.

A by-name start copies the files while holding the engine lock. Large folders can delay other requests up to the time it takes to copy the allowed files. Adding to the chain copies outside the lock. With `folders.snapshot: move`, the start removes the waiting prompt and its folder together after saving the run. If either changed, both stay and the log records `prompt.kept`. History removes the archived files with the prompt after `history.keep_days`.

| Setting | Default | Allowed | Effect |
| --- | --- | --- | --- |
| `files.max_mb` | `64` | 1 to 1024 | Most MiB in one prompt's files. |
| `files.max_count` | `1000` | 1 to 10000 | Most regular files in one prompt's folder. |
| `harness.dir_args` | `[]` | A list containing `{dir}`, or empty | Folder-access arguments, repeated once per available folder, also for the base output folder. Empty passes none. |
| `harness.output_dir` | empty | A path or empty | Where a prompt without a `workdir` of its own puts new files. A prompt's own `output_dir` wins. Empty adds no note. |
| `harness.output_per_step` | `true` | `true` or `false` | Each prompt gets its own new folder in `harness.output_dir`. Without an output folder it has no effect. |
| `harness.output_note` | `templates/output.txt` | A path or empty | File with the note that names the output folder. A missing file or an empty path gives the built-in text. |
| `harness.files_note` | `templates/files.txt` | A path or empty | Note placed before a prompt that does not use the folder placeholders. |

The harness receives absolute paths as `NIGHTAGENT_FILES_DIR` and `NIGHTAGENT_CONTEXT_DIR`; `{files}` and `{context}` provide the same paths in prompts, notes and continue prompts. If a folder is absent, its placeholder stays literal, its variable and flags are omitted, and the matching line drops out of the files note. A step whose run copied files never runs without them, and never with the archived folder itself: before each attempt NightAgent copies the archived files to `results/<run>/.state/files/<step>/`, the path the harness receives, and removes that copy when the attempt ends. The path stays the same for every attempt of a step, so a resumed session finds it. When the archived files are missing or no longer match their recorded manifest, byte for byte, the attempt fails before the harness starts. The files note precedes a join note. Claude Code and Copilot presets set `dir_args: [--add-dir, '{dir}']`, which permits both reading and editing. A harness may change its copy of the files; the next attempt gets the archived files again. Protect the live context folder as operator-owned data. Codex and Pi presets leave `dir_args` empty.

The harness also gets `NIGHTAGENT_OUTPUT_DIR` when there is an output folder, see [The output folder check](#the-output-folder-check).

A prompt with a project gets two more values: `NIGHTAGENT_PROJECT`, the ID of the project, and `NIGHTAGENT_PROJECT_CONTEXT_DIR`, the [context folder of the project](PROJECTS.md#context-folder), when it can be given. `{project}` (the name) and `{project_context}` provide them in the same texts, and `harness.dir_args` is repeated for the project context too, after the shared one. The shared context folder stays beside it. Without a value a placeholder stays literal and the variable is missing. The default `templates/files.txt` has a third line for the project context: `Reference files for the project {project} are in {project_context}.` A `templates/files.txt` that is there already stays as it is, edited or not, also when `install.sh` upgrades NightAgent. Add the line to it by hand, or remove the file if you did not edit it: then the built-in text is used.

The environment overrides are `NIGHTAGENT_FILES_MAX_MB`, `NIGHTAGENT_FILES_MAX_COUNT`, `NIGHTAGENT_HARNESS_DIR_ARGS`, `NIGHTAGENT_HARNESS_OUTPUT_PER_STEP`, `NIGHTAGENT_HARNESS_OUTPUT_NOTE` and `NIGHTAGENT_HARNESS_FILES_NOTE`.

### Context folder

`folders.context` accepts an absolute path or a path relative to the share. It defaults to `context` inside the share. NightAgent creates it when possible and reads it live for every attempt. It never copies shared context into an entry of the chain or a run. The prompt file count and size limits do not apply to shared context. An empty folder, or one containing only dot names, is not exposed to a step. Set the path to an empty string to disable it.

Context can contain secrets that every prompt can read. Add content only when every unattended prompt should receive it. An explicitly configured context folder must not overlap the inbox, scheduled, archive, results or responses folders, also once symbolic links in their paths are followed: a context path whose parent links into the archive is refused like the archive itself. `NIGHTAGENT_FOLDERS_CONTEXT` overrides the setting. If the default overlaps an older layout, or the folder is unavailable, NightAgent logs `prompt.context_unavailable` and continues without it. A settings save retries creation. Schedule again uses the current contents.

### Front matter

A prompt may start with YAML front matter between two `---` lines.

| Field | Effect |
| --- | --- |
| `project` | The ID of a [project](PROJECTS.md#choosing-a-project), such as `web-shop`. The harness works in the folder of that project, or the step fails with `project.unavailable` and is not tried again; it never works in another folder. Empty, `null`, `~` or `""` means no project. A value that is not an ID makes the prompt invalid when it is read, and so does front matter with a `project` that NightAgent cannot read because a byte order mark, a space, an empty line or another block of front matter stands before its first `---`, or a space behind it. |
| `workdir` | The folder the harness works in: an absolute path or a path relative to the configuration directory. Without it, `harness.workdir` is used. The folder must exist: NightAgent does not make it, and the step fails with an error that names it. With a `project` it must be a relative path, and the folder is inside the project; an absolute path, or a `..` that leaves the project, makes the prompt invalid, and a link that leaves it fails the step. |
| `output_dir` | Where new files of this prompt go: an absolute path. It wins over `harness.output_dir`, and it also counts beside a `workdir`. With a `project` it has no effect: a prompt in a project has no output note. Empty, `null` or `""` means no note for this prompt. A value of the wrong form (not one absolute path, over 1,024 bytes, with `..`, `{`, `}` or an unsafe character) makes the prompt invalid when it is read. A folder that `harness.output_dir` may not be either, such as one of NightAgent, is found only before each session, and the step fails then. See [The output folder check](#the-output-folder-check). |
| `model` | Model to pass using `--model`. |
| `extra_args` | Additional literal argv entries, after the global extras, the model and the extras of the project. |
| `timeout` | Attempt time as a Go duration, for example `25m` or `1h15m`. |
| `max_retries` | Ordinary retry count after the first failure. Zero disables ordinary retries. |
| `skip_report` | Skip automatic report generation for the step. The operator can still request a report. |
| `requires_success` | `true`: the step runs only if every step it waits for succeeded, and is skipped otherwise. `false`, the default: it also runs after a failed step. See [Run after a failure](#run-after-a-failure). |

A `timeout` or `max_retries` that is wrong is refused when the prompt is saved, in the editor and through the API. Correct the marked field before saving.

`{output_dir}` in the text of a prompt becomes its own `output_dir` when it has one and no project. Otherwise, when the prompt has a `project` or a `workdir`, it becomes the folder the step works in: the folder of the project, with the `workdir` inside it, or the `workdir` alone. Otherwise it becomes `harness.output_dir`, and without that it stays as text. The folder of a `project` or a `workdir` is not filled in when its path has a `{`, a `}` or a control character, or when the harness runs behind `nightagent-ssh`, because the agent then works on another machine: the placeholder stays as text.

A front matter `repo` from an earlier release still loads. NightAgent ignores it and logs `settings.key_removed` once for the prompt in each run. To choose a folder, use `project`.

### Chains, joins, the machine and `{branch}`

NightAgent works for a whole machine, not for one Git repository. It never runs Git: it does not create worktrees, check out or push a branch, or read commits. What the harness does with Git is up to the harness and the prompt.

A prompt of the chain waits only for the steps named in its `after`. A new line has no parent; a normal next step has one; a join has two or more. One step can have several next steps ([Several next steps](#several-next-steps)). A prompt can name only steps that exist already, so no circle can form, and removing a step links what followed it to what it waited for. A join starts only after every parent finishes, runs once in a fresh harness session with their answers in its join note, holds one lane, and continues in one parent chain. A retry resumes the join's own session, which already has the note; when the harness has lost that session, the new one gets the note again. What a step does when a parent did not succeed is under [Run after a failure](#run-after-a-failure). Runs made before this feature and recurring one-prompt runs have no `after`; they retain the old previous-step-per-chain rule.

### Several next steps

When a step ends and two or more prompts wait for it, all of them are ready together and run side by side, as far as `chains.max_parallel_chains` (**Prompts at once**) has free lanes. The others say **Waiting for a free lane** and start in the order of the Queue as lanes get free. With one lane they run one after the other in that order, before the prompts that were added behind them later. Prompts in the folder of one project also run one after the other, unless its switch is off: see [One at a time](PROJECTS.md#one-at-a-time).

- Each of them is judged by itself. When one fails, is canceled or is skipped, only the steps behind it are concerned; the others go on. A join behind them follows [Run after a failure](#run-after-a-failure) for all its parents.
- Each starts a session of its own, and is told of a failure of the step before it. None goes on in the session of that step, or knows of the others.
- The first one that was added carries on the chain letter and the `{branch}` of the step. Every further one gets a letter and a branch of its own. When `chains.branch_pattern` has no `{chain}`, all of them get the same name, as chains that run side by side always did.
- They share the working folder unless you say otherwise, like all prompts that run at the same time. When more than one of them changes files, give each its own `workdir` in the front matter, or let each work on its `{branch}` in a worktree of its own. In a project they run one after the other anyway, also with a `workdir` of their own, unless the switch [One at a time](PROJECTS.md#one-at-a-time) is off.
- Removing one of them leaves the others. Removing the step before them links each to what that step waited for. Removing a step between a step and a join adds no link that another way to the join has already.

### Run after a failure

A step runs when the steps it waits for have ended, also when one of them failed. It is then told so: the note at the start of its session names each failed step with its error (one line, at most 500 bytes) and says where that step's answer would be, and its report names the failed step and the error too. So one failed prompt does not end the night for the prompts behind it.

A step that needs the answer before it says so with `requires_success: true`. It then runs only if every step it waits for succeeded, and is skipped otherwise, with the reason **Skipped: the previous step failed**.

| The step before it | Default (`requires_success: false`) | `requires_success: true` |
| --- | --- | --- |
| is done | runs | runs |
| failed (its retries are used up, or its time ran out) | runs, and is told what failed | skipped |
| was canceled by a person | skipped | skipped |
| was skipped | skipped | skipped |
| waits for a usage limit, retries, did not start, or went on in the chain | waits | waits |

A join follows the same rule for all its parents: it runs when every parent is done or failed, and with `requires_success` only when every parent is done. One canceled or skipped parent skips it.

Where to set it:

- On the **Queue**, in the List view: the switch **Last run must succeed** on each prompt that waits for something. In the Flow view such a prompt has a thicker arrow with a closed head and the badge **✓ must succeed**; the legend above the flow names both arrows, and hovering the arrow says "Runs only if the previous step succeeded".
- In **Add a prompt**, the same switch appears once something is picked under **What it waits for**.
- Through the API: `requires_success` of `POST /api/queue` and `PUT /api/queue/{id}` ([API](API.md#run-after-a-failure)).
- In the front matter, `requires_success: true`. A file that runs by its name has only this. For a prompt of the Queue the front matter gives the value when the prompt is added, and the switch of **Add a prompt** then shows it on; what you choose there wins. Saving a text that states the key sets the value again. The switch changes it afterwards without rewriting the text. A prompt that is moved to the drafts keeps only what its text says.

A prompt of the Queue that waits for a step of a run cannot be skipped, because it is in no run yet. With the switch on and the step failed it stays in the Queue and says **Skipped: the previous step failed**, until **Retry**, **Run anyway** or the switch off.

**After an upgrade.** Prompts that were in the Queue before this release, and the steps of runs that were made before it, keep the earlier rule: they count as `requires_success: true`, and the Queue shows their switch on. Only what you add afterwards gets the new default. Files that run by their names are read anew at every start, so they get the new default with the upgrade; write `requires_success: true` into those that need the earlier rule.

| Setting | Default | Effect |
| --- | --- | --- |
| `chains.max_parallel_chains` | `2` | How many prompts run at the same time. The steps of a chain run one after the other, and several next steps of one step side by side. A prompt that waits for a usage limit or a retry still counts, and a canceled one until its process has ended. A ready prompt without a free lane says **Waiting for a free lane**. A prompt that waits for another one in the same project folder ([One at a time](PROJECTS.md#one-at-a-time)) holds no lane. Called "Prompts at once" in Settings › Harness. |
| `chains.pattern` | `^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$` | Reads the step number, the chain letter and the slug from a file name. It needs three capture groups. |
| `chains.branch_pattern` | `night/{date}/chain-{chain}` | The name that `{branch}` becomes. `{date}` and `{run_id}` are the run ID and `{chain}` is the chain. Called "Branch name" in Settings › Harness, under Advanced. |

`{branch}` is filled in the prompt, in the night note and in the continue prompt of every step, with the `chains.branch_pattern` of its chain, for example `night/2026-12-22_1700/chain-a`. A chain that grows over several runs keeps that name: a prompt that waits for a step of an earlier run, one that stayed in the chain behind a prompt of its chain that a run took, and a step that went back to the chain when the hours closed all get the `{branch}` of the run and chain where their line began. A prompt that waits for steps of two lines goes on in the first, as a join inside a run goes on in one parent chain. Of several prompts behind the same step only the first goes on in its line; the others start a new name. A prompt that takes the chain letter of another line after a removal takes the name of that line too. A prompt that waits for nothing starts a new name with its own run. Nothing else passes from one step of a chain to the next, inside a run or over several: the working folder, the prompt files, the session and the `NIGHTAGENT_*` variables belong to each step alone, and a join reads its parents' answers from the results of their own runs. A text outside a run, such as the harness test, keeps `{branch}` as it is. The default night note asks the agent to use that branch if it commits, and not to push it.

These settings were removed: `chains.repo`, `chains.base_branch`, `chains.git_command`, `chains.never_push`, `chains.cleanup_days` and `folders.worktrees`. A configuration file, an environment variable such as `NIGHTAGENT_CHAINS_REPO`, or a prompt that still sets one loads and logs `settings.key_removed` as a warning that names it. Saving from Settings drops the keys from the file.
## Projects

A project is a named folder of this machine, such as **Shop site** for `/srv/shop`. **Settings › Projects** lists them with the state of each folder, and adds and removes them.

Projects are not settings. They are saved in `.projects/projects.json` in the results folder (`folders.results`), and `nightagent.yaml` has no key for the list. Only the folder where NightAgent makes projects, `folders.projects`, and the [limits of `projects`](#the-projects-folder) are settings. Change a project on its page, which its name in **Settings › Projects** opens, or with the [API](API.md#projects) (`PUT /api/projects/{id}`). Do not edit the file by hand while NightAgent runs. More in [Projects](PROJECTS.md).

- The folder must exist. Adding, changing or removing a project never creates, changes or deletes a folder or a file in it (only the folder picker of Settings can make a new, empty folder, when you ask it to): removing a project keeps its entry, with the state `removed`, and leaves the folder alone. An ID of a removed project is never used again, because old runs name it. The folder of a removed project can be a project again. `?state=removed` on the list shows the removed ones.
- A project chooses a folder and is not a sandbox: a prompt that works in it can still reach whatever the service account can. So any folder of the machine can be a project, a hidden one too. The path is stored with its links resolved.
- Refused are the whole disk (`/`) and a folder that is one of NightAgent's own, is inside one or contains one: the folder of the settings file (the configuration folder), the folders of Settings other than the Data folder, the folder of the projects file and a folder that holds keys of NightAgent. The default `harness.workdir` is the folder of the settings file, so that folder cannot be a project.
- A folder in the Data folder that is in none of those folders, such as `/mnt/nightagent/code/shop` beside `/mnt/nightagent/inbox`, can be a project. The Data folder itself cannot, because it contains the others. With the default `folders.share` the Data folder is inside the configuration folder, so a project in it needs a Data folder with a full path elsewhere.
- Also refused are a path with a control character, a path with `..` in it and a path through a link that leads nowhere.
- Two projects that are not removed cannot have the same folder. A folder inside the folder of another project, or around it, is allowed with a warning.
- The file holds every field of a project, also those that nothing uses yet (`description` and `decisions`), as they were sent or with their defaults. `state` in the file is the state of the project (`active`, `creating`, `failed` or `removed`), and a project that NightAgent made has a `box` with its token and the inode of `work/`; the state of the folder is looked up for each answer and is not stored.
- NightAgent reads the file once, when it starts. If it cannot be read or is not valid, NightAgent still starts, writes `project.state_failed` to the log and answers every projects request with 503 `projects_unavailable`. The file is not changed. Correct or move it, then restart NightAgent: a correction while it runs changes nothing. To edit a good file by hand, stop NightAgent first; the next change of a project would overwrite the edit. If NightAgent cannot save a change, it undoes the change, writes `project.save_failed` and answers the same way until a restart. Check the free space and permissions of the results folder.
- A prompt can name a project in its front matter and then works in its folder. See [Choosing a project](PROJECTS.md#choosing-a-project). The queue API can also choose the project beside the text, and refuses one that is unknown, removed or trashed ([Choosing a project for a queued prompt](PROJECTS.md#choosing-a-project-for-a-queued-prompt)). A prompt already waiting is not looked at when its project is removed: that step then fails with `project.unavailable`.
- An earlier release does not read the file and does not take `.projects` for a run, so the file can stay. A release with projects but without managed ones refuses the `box`: see [Go back to an earlier release](OPERATIONS.md#go-back-to-an-earlier-release). Prompts with `project:` need the steps in [Go back to an earlier release](OPERATIONS.md#go-back-to-an-earlier-release).

## Schedules

A schedule is a folder in `folders.scheduled`. The folder name is its permanent ID, so use lowercase letters, digits and dashes.

```text
share/scheduled/
└── monday-review/
    ├── prompt.md        the prompt, with the same optional front matter as above
    ├── settings.json    its name, time zone and timetable
    └── next.js          only for a JavaScript schedule
```

```json
{
  "version": 1,
  "name": "Monday review",
  "enabled": true,
  "timezone": "Asia/Jerusalem",
  "schedule": { "type": "weekly", "days": ["Monday"], "at": "09:00" }
}
```

Create folders by hand, with [`nightagent schedule`](#the-schedule-command), on the Schedules page or through the [HTTP API](API.md#schedules). All of them edit the same files. NightAgent notices a changed folder at the next `recurring.scan_interval` and waits until it has stopped changing. To retire a schedule, disable it and move its folder out of `scheduled/`. Its past runs stay available. `examples/scheduled/` has disabled samples to copy.

New schedules in the editor are enabled by default. Turn off **Enabled** to save a disabled schedule. A wrong timing, `timeout` or `max_retries` is marked in the editor and prevents saving, and the editor says beside the button what is still missing.

Nothing runs until `recurring.enabled` is true. You can write and preview schedules before that. Turning the switch off, or disabling a schedule, drops its pending date. Turning it on again starts from the next future date.

| `type` | Other fields | Runs |
| --- | --- | --- |
| `daily` | `at` | Every day at a local time, such as `"09:00"`. |
| `weekly` | `days`, `at` | On the named weekdays at a local time. |
| `cron` | `expression` | At each local minute that matches five fields: minute, hour, day of month, month, day of week. Lists, ranges, steps and names such as `MON-FRI` work. If both day fields are restricted, either may match. Macros such as `@daily` are not supported. |
| `interval` | `every`, `anchor` | At a fixed elapsed distance from `anchor`, which needs an offset: `"every": "90m", "anchor": "2026-12-18T08:00:00Z"`. Units are `s`, `m`, `h`, `d` and `w`, up to 3650 days. A day is always 24 hours. |
| `script` | none | At the date that `next.js` prints last. |

When clocks go forward over a chosen local time, the prompt runs at the next valid minute. When they go back and the time happens twice, it runs the first time only.

### The schedule command

```sh
nightagent schedule add monday-review -days Monday -at 09:00 -prompt 'Review the open changes.'
nightagent schedule add build-check -every 6h -file build.md -disabled
nightagent schedule list
nightagent schedule enable build-check
nightagent schedule disable monday-review
```

Give `add` one way to run: `-at` for every day, `-days` with `-at`, `-cron '0 9 * * 1'`, `-every` with an optional `-anchor`, or `-script next.js`. The prompt comes from `-prompt`, or from `-file`, where `-` reads standard input. `-name` and `-timezone` default to the ID and `schedule.timezone`. `nightagent schedule add -h` lists every flag.

The command edits the folders directly, so it needs no password and also works while the service is stopped. Run it as the service account, with the service's configuration and environment. [Operations](OPERATIONS.md#keep-claude-working-in-a-closed-network) shows the whole command for `doctor`: put `schedule list` in its place. The service notices the change at its next scan, and a date that passes before that is skipped. Disabling a schedule drops its waiting date only once the service has seen it, so wait a moment before you enable it again. To change a prompt or a timetable, edit its files. To remove a schedule, move its folder away.

### When runs start

- One run works at a time. A schedule that is due during another run waits. If several are waiting, the one that has waited longest goes first; the chain counts as one of them, from the moment its oldest prompt could have started. A schedule runs at its own time, also outside the working hours.
- A schedule never overlaps or queues behind itself. If its own run is still unfinished when its next date arrives, that date is skipped. A run that is paused, retrying or in a usage-limit wait is unfinished too.
- Other missed dates are combined. After downtime, or after waiting for other runs, a schedule runs once and then continues from its next future date.
- A run keeps a private copy of the prompt. Later edits apply to the next run. Editing only the prompt or the name keeps a waiting date. Editing the timetable replaces it.
- `schedule.stop_after` and `budget.cutoff` apply to recurring runs too, from the moment they start. With rows in `schedule.windows` a recurring run stops when the working hours close: those open at its start, or else the next ones. Retries, reports and the controls on the run pages work as they do for inbox prompts. A schedule holds one prompt, not a chain.

### JavaScript schedules

Set `recurring.scripts_enabled` in the configuration file or environment and restart. The Settings page shows the value but cannot change it. NightAgent runs the script with Node, and the last line that it prints is the next date. `process.env.AFTER` is the moment to count from. That is when the previous run started, or when you enabled the schedule. After a skipped date it is the moment of the skip, or the end of the long run if that was earlier:

```js
// Wait 3 hours on Fridays and 90 minutes on other days.
const after = Date.parse(process.env.AFTER)
const hours = new Date(after).getDay() === 5 ? 3 : 1.5
console.log(new Date(after + hours * 3600000).toISOString())
```

Print a date with an offset, at least one second and at most 3650 days after `AFTER`. Local `Date` methods use the schedule's time zone. To try a script and see all of its output, run it yourself:

```sh
AFTER=2026-12-18T08:00:00Z TZ=Asia/Jerusalem node next.js
```

A script gets 5 seconds, 64 MiB of JavaScript heap and 64 KiB of output. It runs on a copy in a temporary folder, so use full paths to read other files. It does not get NightAgent's passwords and tokens as variables, but it is not locked in: like a prompt, it can do whatever the service account can. If it fails, only that schedule stops. Fix it, or select **Recalculate**.

NightAgent uses the `node` on the `PATH` of the service. If none works there, the installer adds Node 24 from the release as `nightagent-node` next to NightAgent, with no network. It removes that copy when you install again on a host that has a working Node. Any recent version works, but `import` needs Node 22.7 or newer, and a syntax error in a script that uses `import` may only show when you preview or enable the schedule.

## Settings assistant

The Settings page has the button **Ask the assistant**, which opens the panel of the Settings assistant. The owner writes in plain words what the settings should do, for example "Run every weekday from 10pm to 6am and retry 3 times", and the assistant proposes values. **Apply to form** puts the chosen ones into the form as unsaved edits, and **Save** is still the owner's. The assistant never saves anything. Its API is described in [API](API.md#settings-assistant).

It calls the model that **Settings assistant** names in [LLM models](#llm-models). That use belongs to the built-in model when no other model takes it, so it works with the model of the reports and the Activity inquiry and needs no more setup. It uses that model's address, token, timeout, reasoning effort and context window, and asks for at most `min(reserved_output, 4096)` tokens. The assistant is off, and says so, while no model has the use.

The section `assistant` holds its instructions:

| Setting | Default | Allowed | Effect |
| --- | --- | --- | --- |
| `template` | `templates/settings_assistant.txt` | path | The shipped instructions. A relative path starts at the folder of the configuration file. When the default file is missing, the [built-in text](#template-files) is used. |
| `prompt` | empty | up to 20,000 characters | The owner's own instructions. When it is not empty, it is used instead of the file. Empty means the file. |

Edit them in **Settings › Assistant instructions**, where **Reset to default** empties `prompt`. The shipped instructions say that the model only proposes changes, must answer with one JSON object `{"changes":[{"key":…,"value":…,"reason":…}],"note":…}`, may use only the keys of the schema it is given, must keep each value in its stored form (the weekday names of `schedule.days`, the 24-hour `HH:MM` of `schedule.start` and `schedule.stop_after`, where an earlier `stop_after` means the next day, and the rows of `schedule.windows`), must ask in `note` when the request is ambiguous, and must never write a secret. Keep the JSON form in your own instructions, or the assistant cannot read the answer.

It may change `schedule.*`, `budget.*` apart from the patterns, `chains.max_parallel_chains` and `chains.branch_pattern`, `harness.model` and `harness.timeout`, `report.parallel` and `report.retry_interval`, `logs.*` apart from the template, `recurring.enabled` and `recurring.scan_interval`, `folders.snapshot`, `folders.run_id_format` and `folders.schedule_by_name`, `history.keep_days` and `files.*`. It does not touch secrets, the listener, the login, the base path, folder paths, commands, regular expressions, file names, the model connection, `recurring.scripts_enabled` or its own instructions, and not a setting that an environment variable holds. It lists what it was asked for and did not change, with the reason. Each proposed value passes the same check as Save.

When a request gives different hours for different days, the assistant proposes only `schedule.windows`, with one row for each group of days that share their hours. "on sunday-thursday 18:30-07:30 but on friday-saturday 00:00-23:00" becomes the rows `Sun-Thu 18:30-07:30` and `Fri-Sat 00:00-23:00`. When a request gives the same hours for all its days and there are rows, it proposes `schedule.windows` as `[]` together with `schedule.days`, `schedule.start` and `schedule.stop_after`. While the rows stay, a proposal for one of those three is listed as refused, because the setting is not in use. A proposed row comes back in the exact form, and a wrong row is listed with its reason and not proposed. See [Different hours on different days](#different-hours-on-different-days).

Saving from Settings writes the section `assistant`, which releases before the assistant refuse. Remove it before you go back to such a release.

## Appearance

`ui.theme` names the [theme](THEMES.md) of the pages: a CSS file in the folder `themes` beside the configuration file, without its `.css`. Empty, the default, is the built-in look. Choose one on **Settings › Appearance**, or set `NIGHTAGENT_UI_THEME`. It needs no restart.

NightAgent writes `ui.theme` to the file only while a theme is chosen, as it does with `schedule.windows`, so a file that never used a theme is still read by the release before. That release refuses a file with the setting (`unknown setting ui.theme`): choose **NightAgent** and save before you go back.

## Connect an AI

The section `mcp` lets Claude Code and other MCP clients connect, and tells a command or an address of events. [Connect an AI session](MCP.md) explains it, with [all its settings](MCP.md#settings). Edit it under **Settings › Connect an AI**.

Releases before it refuse the section `mcp`, which saving from Settings writes, and the use `mcp` of a model. Remove both before you go back to such a release.

## Logs

The section `logs` sets how much NightAgent records about its own work and how long it keeps it. The records are JSON lines in `folders.logs`, which is `logs` inside the share unless you give a full path. NightAgent makes that folder itself, and a missing or unusable log folder never stops the service: `doctor` reports it as `logs writable`, and `diagnostics` lists it with the other folders. A changed folder takes effect at restart. The settings below apply at once, without a restart. One MB is 1,048,576 bytes.

| Setting | Default | Allowed | Effect |
| --- | --- | --- | --- |
| `level` | `info` | `error`, `warn`, `info`, `debug` | How much is logged. `info` is right for normal use. `debug` adds every model call and request, apart from the polls of the pages, reads of the log, live views and static files. |
| `file_mb` | `10` | 1 to 100 | A new log file starts at this size, and every midnight. |
| `keep_days` | `30` | 0 to 3650 | Log files older than this many days are removed. `0` removes them only by total size. |
| `total_mb` | `200` | at least twice `file_mb`, at most 1,048,576 (1 TB) | When all log files together are larger, the oldest are removed. |
| `step_max_mb` | `200` | 0 to 10000 | The most that is kept of the output of one attempt. The step goes on after that. `0` means no limit. |
| `step_keep_days` | `7` | 0 to 3650 | Removes the output of steps this many days after their run. Answers and reports stay. `0` keeps it. |
| `chat_context` | `16000` | 8000 to 32000 | The most tokens one call to the Activity inquiry model may use, including the reply. Never more than that model's context window; below 8,000 the chat is off and says why. |
| `chat_rounds` | `8` | 1 to 12 | How many lookups the model may do for one question before it must answer. One question never makes more than 16 calls. |
| `chat_template` | `templates/logs-chat.txt` | path | The instructions for the chat. A relative path starts at the folder of the configuration file. When the default file is missing, the [built-in text](#template-files) is used. Keep the words in braces; without one of them the chat is off and says which. |

The chat setting is compared with the Activity inquiry model's context window only when the chat is used, so a settings file that was valid before stays valid.

Releases before the log, such as 0.1.1, do not know the section `logs` or the setting `folders.logs`, and refuse a settings file that has either. Saving from Settings writes both, and also the section `recurring` and `folders.scheduled`, which those releases refuse too. Remove all four before you go back to such a release.

## History

Every run copies the prompts it takes into `folders.archive`, as `<run>/<prompt>`, byte for byte: front matter, line endings, a BOM and any encoding stay as they were. With `folders.snapshot: move`, the default, that copy is the only one left, because the original leaves the inbox. The copies are the history of your prompts. The [HTTP API](API.md#history) lists them, reads or downloads one, and puts one back as a waiting file, with the same or edited text. **Put back as a draft** on **Runs › By prompt** gives it a name that no start takes. Putting a prompt back starts no run and never changes the run it came from.

| Setting | Default | Allowed | Effect |
| --- | --- | --- | --- |
| `keep_days` | `7` | 0 to 3650 | Days after a run ends that NightAgent keeps the copies of its prompts, so they can run again. `0` keeps them forever. Answers, reports and run pages stay. Applies without a restart. |

`NIGHTAGENT_HISTORY_KEEP_DAYS` overrides it. The copies of a run go at the first check after `keep_days` calendar days in `schedule.timezone` have passed since the run ended: a run that ended at 17:30 loses them at 17:30 local time, also across a change of the clock. NightAgent checks at its start, once an hour and right after you save the settings, so a lower value applies at once. It never removes the copies of a run that has not ended: one that runs, waits, is paused, or was recovered after a restart.

Once the copies of a run are gone, **Retry** and **Rerun** on its run page answer that its prompts were removed, because every attempt reads its copy. They also refuse a step whose copy is missing from the archive, is not a file or cannot be read, and keep its answer and report.

The first time this release looks at the copies, at its first start, it writes that moment to `results/.history-since`. A run that ended before it keeps its copies for `keep_days` from then, so the update removes nothing at once. To keep every copy, set `keep_days: 0`, or add `NIGHTAGENT_HISTORY_KEEP_DAYS=0` to `nightagent.env` before you update.

Releases before history do not know the section `history` and refuse a settings file that has it, and saving from Settings writes it. Remove the section before you go back to such a release; see [Operations](OPERATIONS.md#go-back-to-an-earlier-release).

## Template files

These settings name a file. A relative path starts at the folder of the configuration file, and the defaults are in `templates/` there:

- `harness.night_note`, `harness.continue_prompt`, `harness.join_note`, `harness.files_note` and `harness.output_note` (which is different, see below)
- `claude.settings_wanted` and `claude.settings_prompt`
- `report.map_template`, `report.reduce_template`, `report.final_template` and `report.html_template`
- `logs.chat_template` and `assistant.template`

The shipped files are also built into the program. While a setting keeps its default path and that file is missing, NightAgent uses the built-in text, so it works without the folder. A file that is there always wins, also over a newer built-in text. A path of your own that cannot be read is an error, so a typing mistake does not go unnoticed. To use the built-in text again, set the default path and remove the file. `nightagent doctor` checks every one of these files.

`harness.output_note` is different: a missing file, at the default path or at any other, gives the built-in text and no error. A file that cannot be used (it cannot be read, is not a regular file, is over 4 KiB, is not UTF-8, has a NUL byte, or has no `{output_dir}`) also gives the built-in text, the attempt goes on, and Activity shows `prompt.output_note_failed` with the file and the reason. The file is read at each new session that gets a note. You can edit the text in Settings, Harness, **Prompts without a project**, and reset it there to the built-in text. NightAgent overwrites or removes only a file that is a valid note (or makes one where nothing is), so a file that is not a note, a symbolic link, or a file it may not write is shown but not editable.

## Command and template inputs

`claude-setup` reuses `harness.command`, `harness.extra_args` and `harness.model` for its merge session, with a setup note in place of `{night_note}`. `claude.settings_wanted` names a JSON file holding the Claude Code settings NightAgent wants; the default asks for `env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` (no autoupdater, telemetry or error reporting on an offline VM) and denies `Bash(git push:*)`, so an unattended agent does not push. Remove the deny rule if you allow pushes. `claude.settings_prompt` is the merge instruction template; it receives `{target}`, `{current}` (your settings with secrets hidden) and `{wanted}`. See [Operations](OPERATIONS.md#merge-nightagents-claude-settings).

The harness starts with the service's environment and three more variables: `NIGHTAGENT_RUN_ID`, `NIGHTAGENT_STEP` (the prompt's file name) and `NIGHTAGENT_RESULTS_DIR`, an absolute `results/<run>/<step>` folder beside the step's answer, for files that belong to the step. NightAgent does not create that folder. **Test harness** and `claude-setup` do not set them.

A saved session gets the text of `harness.continue_prompt` as its `{prompt}`. A missing session triggers a fresh attempt. NightAgent knows the messages of the four harnesses, and `budget.lost_session_pattern` adds yours.

The summarizer JSON schema uses `title`, `tldr`, `decisions` with `what` and `why`, `needs_attention`, `left_undone`, and `notes`. Every model prompt starts with a block written by NightAgent that gives the authoritative step status, attempts and waits. The session labels stderr and output from earlier attempts as context. For a done step, NightAgent removes a title or `needs_attention` entry only when it repeats a recognized non-actionable harness diagnostic, such as a bracketed harness tag or a line beginning with `warning` or `deprecated`. Approvals and required human checks remain, including when they repeat stderr word for word.

The Go HTML template receives run metadata, step state, a timeline, the validated summary, and report links. Reports and run summaries show clock times in `schedule.timezone` with its abbreviation, and the app shows its times in the same zone, except [Activity](LOGS.md#the-logs-page), which uses the browser's display zone. The existing step timestamp fields use that zone when rendering. The report headline is the prompt name. The saved answer appears first, with **Show all** for long answers, followed by the summary. Its `duration` function formats a Go duration as the site does, such as `4.8 s` or `1 m 12 s`; cost in the report footer uses at most four significant digits. Older templates that do not call the function still work. HTML is escaped by Go's template package. Template edits influence new or regenerated reports.

Short reports go directly to the final JSON prompt. Longer transcripts use the map and reduce templates. The renderer supplies the report layout and timeline, removes fenced patches from the model input, and links GitHub PRs mentioned in the final result. The report shows provider token counts and cost when available.

For an authorized OpenRouter test, add an `openai` model with `url: https://openrouter.ai/api/v1`, or keep using `VLLM_URL` for the built-in model. Set `reasoning_effort: none` if the model supports it and you want to reserve the output budget for the summary. The example leaves it empty for internal vLLM deployments.
