'use strict';

// The Settings page: one tab per section, and the text behind the "i" of every setting, in the order shown.
const settingTabs = {schedule:'Schedule',budget:'Budget & retries',chains:'Chains & Git',harness:'Harness',claude:'Claude setup',report:'Report model',logs:'Logs',recurring:'Recurring prompts',folders:'Folders',server:'Server'};
const settingHelp = {
  schedule: {
    days: 'The days a run starts on its own, as a JSON array of English weekday names. With [] runs start only when you press Run now.',
    start: 'When the scheduled run starts, as 24-hour HH:MM. It takes the prompts that are in the inbox at that moment.',
    stop_after: 'After this time, as 24-hour HH:MM, no new attempt starts, and steps that wait for another try fail. Running work can finish. Leave empty for no limit. Do not use the same time as Start: then nothing runs.',
    timezone: 'The timezone of every time on this page, such as Asia/Jerusalem. Empty means UTC.'
  },
  budget: {
    patterns: 'How NightAgent recognizes a usage limit: regular expressions, as a JSON array, matched against the reason or the last output of a failed attempt. A match waits and tries again. Write each backslash twice, as in \\\\b429\\\\b.',
    exit_codes: 'Exit codes of the harness that always mean a usage limit, as a JSON array such as [75]. Do not add a code that ordinary errors use too, such as 1: those steps would try again without end.',
    retry_minutes: 'Minutes to wait before trying again after a usage limit. Fractions such as 0.5 work.',
    cutoff: 'When to give up on steps that still wait for a usage limit, as 24-hour HH:MM. Leave empty to wait until Stop after on the Schedule tab, if that is set.',
    max_retries: 'How many more times a step is tried after an ordinary failure. 0 fails it at once. Usage limits do not count.',
    backoff: 'The wait before the first retry of an ordinary failure, such as 15s or 2m. It doubles with each further failure, up to 64 times this value.',
    lost_session_pattern: 'A regular expression for the error that says a saved session is gone, so the step starts over in a new one. The messages of Claude Code, Codex, Copilot and Pi always count. Do not leave it empty: that matches every error.'
  },
  chains: {
    max_parallel_chains: 'How many chains work at the same time. A chain that waits for a limit or a retry also counts.',
    cleanup_days: 'Removes the Git worktrees of runs that finished more than this many days ago, if they have no uncommitted changes. Branches stay. It happens when a scheduled run starts. 0 keeps them all.',
    repo: 'Optional. Leave it empty if your prompts or CLAUDE.md say where to work: steps then start in the Workdir on the Harness tab. With the folder of a Git repository here, each chain gets its own worktree and branch of it.',
    base_branch: 'The branch or commit that new chain branches start from. HEAD is whatever the repository has checked out. Do not leave it empty.',
    git_command: 'The Git program to use. Give a full path if the service does not find git.',
    never_push: 'Stops an ordinary git push by the harness with a Git hook, so the work waits here for you to check. While the harness works, the other Git hooks of the repository, such as pre-commit, do not run.',
    pattern: 'A regular expression that reads the step number, the chain letter and the name from a prompt file name. It needs three capture groups. Files that do not match are ignored.',
    branch_pattern: 'The name of each chain branch. {date} and {run_id} both become the run ID, and {chain} becomes the chain. Keep {chain} and one of the other two, or names repeat and steps fail.'
  },
  harness: {
    command: 'The command that starts a session. Type words, with quotes around spaces, or a JSON array. No shell runs, so $VARIABLES stay text. {prompt}, {night_note} and {extra_args} are filled in for you.',
    extra_args: 'Flags added to every run. For Claude Code, --dangerously-skip-permissions lets it run any command without asking. Flags replace {extra_args} in the command, or go at its end.',
    resume_command: 'The whole command that continues a saved session, with {session_id} and {prompt}. Leave empty to use the command above with the resume args.',
    resume_args: 'What to add to the command to continue a saved session, after the extra args, such as --resume {session_id}. Not used when there is a resume command. If both are empty, the step starts over.',
    model: 'The model to ask for, passed as --model. Leave empty for the default of the harness.',
    timeout: 'The longest one attempt may take, such as 45m or 2h. After that it is stopped and counts as a failure.',
    workdir: 'The folder the harness works in when there is no Git repository. It must exist. A relative path starts at the folder of the configuration file.',
    night_note: 'A file with the standing instructions for every session. Its text replaces {night_note} in the command.',
    continue_prompt: 'A file with the message a saved session gets when it continues, in place of your prompt.'
  },
  claude: {
    settings_wanted: 'A JSON file with the Claude Code settings NightAgent wants. The command nightagent claude-setup adds them to the settings.json of Claude and keeps your own values.',
    settings_prompt: 'A file with the instructions Claude gets for that merge. {target}, {current} and {wanted} are filled in.'
  },
  report: {
    url: 'The address of the vLLM server that writes the reports, such as http://host:8000 or http://host:8000/v1. Without it, reports stay queued until you set one.',
    model: 'The model name as the server knows it.',
    token: 'The bearer token, if the server asks for one. Leave the dots alone to keep the saved token.',
    reasoning_effort: 'How much the model thinks first: none, minimal, low, medium, high or xhigh. Leave empty if the server does not know this option, as with most vLLM servers.',
    context_window: 'The tokens the model can handle at once, for text and answer together. Use the value the server was started with. Longer sessions are summarized in parts.',
    reserved_output: 'The most tokens one answer may have. They are taken from the context window, so keep this far below it: the rest must hold the instructions and the text.',
    temperature: 'How freely the model words things, from 0 to 2. Low values stay closer to the facts.',
    chars_per_token: 'Used to estimate length when the server cannot count tokens. A lower number sends smaller parts, which is safer.',
    parallel: 'How many reports are written at the same time.',
    request_timeout: 'The longest wait for one answer of the model, such as 2m.',
    retry_interval: 'The wait before a failed report is tried again, such as 5m.',
    map_template: 'A file with the prompt that summarizes one part of a long session. It must contain {input}, or no report is written.',
    reduce_template: 'A file with the prompt that shortens the summaries of the parts when they are still too long together. It must contain {input}, or no report is written.',
    final_template: 'A file with the prompt that writes the final summary. It must contain {input} and ask for the same JSON fields as the file that comes with NightAgent.',
    html_template: 'A file with the page layout of a report, as a Go HTML template.'
  },
  logs: {
    level: 'How much is logged. info is right for normal use. debug adds every model call, Git command and request.',
    file_mb: 'A new log file starts at this size, and every midnight.',
    keep_days: 'Log files older than this many days are removed. 0 removes them only by total size.',
    total_mb: 'When all log files together are larger, the oldest are removed.',
    step_max_mb: 'The most that is kept of the output of one attempt. The step goes on after that. 0 means no limit.',
    step_keep_days: 'Removes the output of steps this many days after their run. Answers and reports stay. 0 keeps it.',
    chat_context: 'The most tokens one call to the model may use in the chat, including the reply, from 8000 to 32000. Never more than the Context window of the report model.',
    chat_rounds: 'How many lookups the model may do for one question before it must answer, from 1 to 12.',
    chat_template: 'The instructions for the chat, a file like the report templates. Keep the words in braces, or the chat is off and says which one is missing.'
  },
  recurring: {
    enabled: 'Runs the prompts in the scheduled folder on their own timetables. Turning it off drops the dates that are waiting.',
    scripts_enabled: 'Allows schedules that calculate their next date with a Node script. A script can do whatever the service account can. This page only shows it. Change it in nightagent.yaml or with NIGHTAGENT_RECURRING_SCRIPTS_ENABLED, then restart NightAgent.',
    scan_interval: 'How often NightAgent looks for changes in the scheduled folder, from 1s to 5m.'
  },
  folders: {
    share: 'The folder that holds the folders below. A relative path starts at the folder of the configuration file. Existing files are not moved. Restart NightAgent to apply.',
    inbox: 'Where you drop prompts. A name inside the share, or a full path. Restart NightAgent to apply.',
    scheduled: 'Where recurring prompts are, with one folder for each. A name inside the share, or a full path. Restart NightAgent to apply.',
    results: 'Where the answers, logs and the state of each run are kept. A name inside the share, or a full path. Restart NightAgent to apply.',
    responses: 'Where the finished reports go. A name inside the share, or a full path. Restart NightAgent to apply.',
    archive: 'Where each run keeps a copy of its prompts. A name inside the share, or a full path. Restart NightAgent to apply.',
    worktrees: 'Where NightAgent puts the Git worktrees it makes itself. You can ignore this when Repo on the Chains & Git tab is empty and no prompt names a repository. A name inside the share, or a full path. Restart NightAgent to apply.',
    logs: 'Where NightAgent keeps its own log files. A relative path is inside the share. Restart NightAgent to apply.',
    snapshot: 'What happens to prompts in the inbox when a run starts: move takes them out, keep and copy leave them there for the next run.',
    run_id_format: 'How runs are named, built from 2006 (year), 01 (month), 02 (day), 15 (hour) and 04 (minute), such as 2006-01-02_1504. Folders and branches use it too, so no spaces, colons or slashes.'
  },
  server: {
    bind: 'The network address to listen on. 0.0.0.0 lets other computers connect. 127.0.0.1 allows only the computer NightAgent runs on. Restart NightAgent to apply.',
    port: 'The TCP port of this page and the API. Use a free port above 1023, or the service may not start. Restart NightAgent to apply.',
    username: 'The user name the browser asks for. Set it together with the password. If both are empty there is no login, and everybody who can reach this page can run commands on this computer.',
    password: 'The password that goes with the user name. Leave the dots alone to keep the saved one.',
    base_path: 'The path NightAgent is served under behind a reverse proxy, such as /nightagent, without a slash at the end. The page then opens only there, so the proxy must pass the path on. Restart NightAgent to apply.'
  }
};
