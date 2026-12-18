'use strict';

// The Settings page: one tab per section, and the text behind the "i" of every setting, in the order shown.
const settingTabs = {schedule:'Schedule',budget:'Budget & retries',chains:'Chains & Git',harness:'Harness',claude:'Claude setup',report:'Report model',folders:'Folders',server:'Server'};
const settingHelp = {
  schedule: {
    days: 'The days a run starts on its own, as a JSON array of English weekday names. With [] runs start only when you press Run now.',
    start: 'When the scheduled run starts, as 24-hour HH:MM. It takes the prompts that are in the inbox at that moment.',
    stop_after: 'After this time, as 24-hour HH:MM, no new attempt starts. Work that is already running can finish. Leave empty for no limit.',
    timezone: 'The timezone of every time on this page, such as Asia/Jerusalem or UTC.'
  },
  budget: {
    patterns: 'How NightAgent recognizes a usage limit: regular expressions, as a JSON array, matched against the reason the harness gives for a failure. A match waits and tries again instead of failing the step.',
    exit_codes: 'Exit codes of the harness that also mean a usage limit, as a JSON array such as [75].',
    retry_minutes: 'Minutes to wait before trying again after a usage limit. Fractions such as 0.5 work.',
    cutoff: 'When to give up on steps that still wait for a usage limit, as 24-hour HH:MM. Leave empty to wait as long as it takes.',
    max_retries: 'How many more times a step is tried after an ordinary failure. 0 fails it at once. Usage limits do not count.',
    backoff: 'The wait before the first retry of an ordinary failure, such as 15s or 2m. It doubles with each further failure, up to 64 times this value.',
    lost_session_pattern: 'A regular expression for the error that says a saved session is gone. The step then starts over in a new session. The messages of Claude Code, Codex, Copilot and Pi are always recognized.'
  },
  chains: {
    max_parallel_chains: 'How many chains work at the same time. A chain that waits for a limit or a retry also counts.',
    cleanup_days: 'Removes the Git worktrees of a finished run after this many days, if they have no uncommitted changes. 0 keeps them all.',
    repo: 'The Git repository for prompts that do not name one. Each chain gets its own worktree and branch of it. Leave empty to work in the Workdir on the Harness tab.',
    base_branch: 'The branch or commit that new chain branches start from. HEAD is whatever the repository has checked out.',
    git_command: 'The Git program to use. Give a full path if the service does not find git.',
    never_push: 'Stops an ordinary git push from the worktrees with a Git hook, so the work waits here for you to check.',
    pattern: 'A regular expression that reads the step number, the chain letter and the name from a prompt file name. It needs three capture groups. Files that do not match are ignored.',
    branch_pattern: 'The name of each chain branch. {date} and {run_id} become the run ID, and {chain} becomes the chain.'
  },
  harness: {
    command: 'The command that starts a session. Type words, with quotes around spaces, or a JSON array. No shell runs, so $VARIABLES stay text. {prompt}, {night_note} and {extra_args} are filled in for you.',
    extra_args: 'Flags added to every run, such as --dangerously-skip-permissions. They replace {extra_args} in the command, or go at its end.',
    resume_command: 'The whole command that continues a saved session, with {session_id} and {prompt}. Leave empty to use the command above with the resume args.',
    resume_args: 'What to add to the command to continue a saved session, after the extra args. Not used when there is a resume command.',
    model: 'The model to ask for, passed as --model. Leave empty for the default of the harness.',
    timeout: 'The longest one attempt may take, such as 45m or 2h. After that it is stopped and counts as a failure.',
    workdir: 'The folder the harness works in when there is no Git repository.',
    night_note: 'A file with the standing instructions for every session. Its text replaces {night_note} in the command.',
    continue_prompt: 'A file with the message a saved session gets when it continues, in place of your prompt.'
  },
  claude: {
    settings_wanted: 'A JSON file with the Claude Code settings NightAgent wants. The command nightagent claude-setup adds them to the settings.json of Claude and keeps your own values.',
    settings_prompt: 'A file with the instructions Claude gets for that merge. {target}, {current} and {wanted} are filled in.'
  },
  report: {
    url: 'The address of the vLLM server that writes the summaries, such as http://host:8000 or http://host:8000/v1. Leave empty for no summaries.',
    model: 'The model name as the server knows it.',
    token: 'The bearer token, if the server asks for one. Leave the dots alone to keep the saved token.',
    reasoning_effort: 'How much the model thinks first: none, minimal, low, medium, high or xhigh. Leave empty if the server does not know this option, as with most vLLM servers.',
    context_window: 'The tokens the model can handle at once, for text and answer together. Use the value the server was started with. Longer sessions are summarized in parts.',
    reserved_output: 'The part of the context window, in tokens, that is kept for the answer. It must be smaller than the context window.',
    temperature: 'How freely the model words things, from 0 to 2. Low values stay closer to the facts.',
    chars_per_token: 'Used to estimate length when the server cannot count tokens. A lower number sends smaller parts, which is safer.',
    parallel: 'How many reports are written at the same time.',
    request_timeout: 'The longest wait for one answer of the model, such as 2m.',
    retry_interval: 'The wait before a failed report is tried again, such as 5m.',
    map_template: 'A file with the prompt that summarizes one part of a long session.',
    reduce_template: 'A file with the prompt that joins the summaries of the parts.',
    final_template: 'A file with the prompt that writes the final summary.',
    html_template: 'The page layout of a report, as a Go HTML template.'
  },
  folders: {
    share: 'The folder that holds the folders below. A relative path starts at the folder of the configuration file. Restart NightAgent to apply.',
    inbox: 'Where you drop prompts. A name inside the share, or a full path. Restart NightAgent to apply.',
    results: 'Where the answers, logs and the state of each run are kept. A name inside the share, or a full path. Restart NightAgent to apply.',
    responses: 'Where the finished reports go. A name inside the share, or a full path. Restart NightAgent to apply.',
    archive: 'Where each run keeps a copy of its prompts. A name inside the share, or a full path. Restart NightAgent to apply.',
    worktrees: 'Where the Git worktrees of the chains are made. A name inside the share, or a full path. Restart NightAgent to apply.',
    snapshot: 'What happens to prompts in the inbox when a run starts: move takes them out, keep and copy leave them there for the next run.',
    run_id_format: 'How runs are named, written as the example moment 2006-01-02 15:04 (year, month, day, hour, minute).'
  },
  server: {
    bind: 'The network address to listen on. 0.0.0.0 lets other computers connect, and 127.0.0.1 allows only this one. Restart NightAgent to apply.',
    port: 'The TCP port of this page and the API. Restart NightAgent to apply.',
    username: 'The user name the browser asks for. Set it together with the password, or leave both empty for no login.',
    password: 'The password that goes with the user name. Leave the dots alone to keep the saved one.',
    base_path: 'The path in front of the address when a reverse proxy serves NightAgent, such as /nightagent. Restart NightAgent to apply.'
  }
};
