# Logs

NightAgent writes one record for every important moment of its work and for every error: a run started, a step failed and why, a report could not be made, a schedule was skipped. The records are lines of JSON in files on the share, so you can read them from any machine that sees the share, and the same records go to the system journal. [EVENTS.md](EVENTS.md) lists every event with its fields and what to do about it.

The **Activity** page of the app shows these records together with what the agents did in their sessions, for a time range you choose. You can filter them, query them with SQL and use the Activity inquiry model to ask about them.

This page covers where the files are, [the Activity page](#the-logs-page), [SQL](#sql), [the chat](#ask-the-model), how to find last night's problems from a terminal, what NightAgent keeps out of the log, and the settings.

## Where the files are

| What | Where | Kept |
| --- | --- | --- |
| NightAgent's own records | `share/logs/nightagent-<time>.jsonl`, in `folders.logs` | `logs.keep_days` (30) and `logs.total_mb` (200 MB) |
| What a harness printed in a step | `share/results/<run>/.state/<step>.log` | `logs.step_keep_days` (7) after the run, at most `logs.step_max_mb` (200 MB) per attempt |
| The time of each line of a step log | `<step>.times` beside the step log | The same as the step log |
| The same records as text | The system journal, `journalctl -u nightagent` | As your journal keeps it |

With the default installation the log folder is `/opt/nightagent/config/share/logs`. A relative `folders.logs` is inside the share. NightAgent makes the folder itself, with mode 750 and files with mode 640 that belong to the service account, so read them with `sudo` or as a member of its group. A log folder that is missing, full or read-only never stops the service: see [When the files cannot be written](#when-the-files-cannot-be-written).

The name of a file is the UTC time of its first record, such as `nightagent-20261218T170000.123Z.jsonl`, so the files sort by time. A file is never renamed.

Only the process that holds the lock of the results folder writes the files: the service, or `run-now` when no service runs. Commands that you type in a terminal, such as `doctor`, `validate` or `schedule`, print their result and write no records.

## A record

One JSON object per line:

```json
{"time":"2026-12-18T19:04:05.123Z","level":"error","event":"step.failed","run":"2026-12-18_1700","step":"02a-refactor.md","message":"02a-refactor failed after 4 attempts: the harness reported: tests failed","src":"runner_complete.go:87","data":{"cause":"attempt","phase":"run","exit_code":1,"attempts":4,"waits":0,"duration_s":5520,"answer_saved":true,"last_lines":["FAIL src/cart.test.js","Error: Cannot find module './legacy-cart'"],"err":"the harness reported: tests failed"}}
```

| Key | What it holds |
| --- | --- |
| `time` | UTC, in milliseconds. It never goes back from one record to the next, also over a restart: after the clock jumped back, the last time repeats. |
| `level` | `error`, `warn`, `info` or `debug`. Each event has one. |
| `event` | What happened, such as `step.failed`. [EVENTS.md](EVENTS.md) has them all. |
| `run`, `step`, `schedule` | What the record is about. Left out when they do not apply. |
| `message` | One sentence that says what happened, at most 300 characters. |
| `src` | The file and line of NightAgent that wrote it. |
| `data` | The fields of the event. Every `warn` and `error` has `err`, the full error text. A text is cut at 2,000 characters and then ends with `…`. |
| `repeats`, `since`, `until` | Only on a record that sums up repeats, see [Repeats](#repeats). |

| Level | Means | Example |
| --- | --- | --- |
| `error` | Something failed for good, or needs a person. | `step.failed` |
| `warn` | Something went wrong and NightAgent deals with it, or left something out. | `step.retrying` |
| `info` | An important moment of normal work. | `run.started` |
| `debug` | Detail for an investigation: every model call and request, apart from the polls of the pages, reads of the log, live views and static files. Off by default. | `model.called` |

A night of ten steps writes about 45 records at `info`. `service.started`, `service.stopped` and `service.failed` are written at every level, because the next start reads how the last one ended from them.

### Errors from the page

The page sends three kinds of record to the same log: `ui.error` for an uncaught error or unhandled promise rejection, `ui.request_failed` when an API call gets an error, no answer or an unreadable JSON answer, and `ui.notice` when the page shows an error notice. They have the hash route in `page`; failed calls also have the method, path without its query and status, where 0 means no answer. A failed request with no body, `{}`, or only a boolean `dry_run` keeps the server's error text. Any other body gets a fixed refusal with the server code and field names when present. It never gets their values. A notice record has only its fixed visible text, not its detail. Calls canceled by the page and calls that send these records are left out. UI records have `"origin":"ui"` when the Logs API returns them.

The browser sends these records in batches. It does not send prompts, answers, tokens, form values, request bodies or query parameters. The field names in a refusal are API property paths, not their contents. An unexpected error sends its kind and the file, line and column in NightAgent's page code, without a URL query. Only a fixed, safe description of a browser TypeError, ReferenceError or RangeError is added; arbitrary Error text is left out. The server accepts the records only through the authenticated, same-site API, limits their rate and size, and hides known secrets before writing them like every other record.

<a id="the-logs-page"></a>

## The Activity page

Open **Activity** in the navigation. The page loads NightAgent's records, errors reported by the page and agent sessions from the last 24 hours. Times use this browser's display zone, saved in the browser after you change it with the globe beside the range; until then it is the browser's current zone. The **Logs** button of a run or a step opens the same page for it:

- **A step**: from a minute before it started to a minute after it ended, or until now, with NightAgent's records and the step's session in one time line, filtered to that step.
- **A run**: NightAgent's records of that run, filtered to it. Sessions are large, so you add them when you need them.

The addresses are `#activity`, `#activity/run/<run>` and `#activity/step/<run>/<step>`, and the browser's Back button returns to where you were. (A step's own page is `#step/<run>/<step>`, and may end in `/answer`, `/report` or `/log` for the tab it opens.) The address keeps the range and sources when it can describe everything that is loaded. A Custom range without an end keeps `range=custom` and `from` but leaves out `to`, so Follow remains available after reload or Back. A range that includes particular step sessions stays at plain `#activity`, because the address cannot name those sessions. Returning to that plain address in the same tab keeps its loaded moments, rows, filters, query and chat without loading them again. A preset range is relative to its load and keeps its rows, filters, query and chat through a short time away, however long you read it before. It loads again, ending now, when you come back after more than a tenth of the range (at least one minute, at most five): by Back or Forward, a typed address, the **Activity** link of the menu, or when its tab is shown again after it was hidden. The time away counts from the moment you left the page or its tab was hidden; a range you followed has the same rule. A tab that stays in view is not loaded again by itself: use **Follow** for that. A custom range reloads when its exact moments differ. **Last run** also reloads when the run's end changes. Closing or reloading the tab forgets the rows, filters and chat, except the recent queries of the SQL tab.

From 1,100 pixels wide **Ask** opens as a panel at the right edge and the list makes room for it, so it covers no row; on a narrower screen that is wider than a phone it stands between the bar and the list. **Escape** or its **×** closes it. Opening the details of a row closes Ask and opening Ask closes the details; a question that is being written and the answers stay. The list leaves out the **Step** and **Session** columns when no loaded row fills them, and beside the open details of a row it shows the time, level, event and message only. Below that width, **List**, **SQL** and **Ask** are three tabs. On a phone the details of a row cover the screen and have a **Back** button. Everything can be reached with the keyboard.

<table>
  <tr>
    <td width="70%"><img src="screenshots/logs-list-desktop.png" alt="The Activity page: the time bar, the failed step and its details, with the narrowing group and the actions under them"></td>
    <td width="30%"><img src="screenshots/logs-list-phone.png" alt="The details of a failed step on a phone"></td>
  </tr>
  <tr>
    <td align="center"><sub><b>Activity</b> · filter a timeline, inspect a problem and jump to the failed command</sub></td>
    <td align="center"><sub><b>Phone</b> · the same event details in a focused full-screen view</sub></td>
  </tr>
</table>

### Range and sources

Pick **Last 15 minutes**, **Last hour**, **Last 6 hours**, **Last 24 hours**, **Last 7 days**, or **Custom…**. **Last run** also appears when there is one. Only **Custom…** shows the start and end, using the display zone chosen with the globe beside the range. Then choose the sources: **System** for NightAgent's own records, **UI** for errors reported by the page and **Agent** for every coding-agent session in the range. All three are on when you open Activity, and at least one stays on.

Before it loads, the page asks the server how much that is. Up to 50,000 rows and 20 MB to read on the server load at once. A larger range shows its size and a **Load** button. While the first range is being read, the list shows a loading placeholder until rows arrive or the range is confirmed empty. While it loads, the count rises. A load that takes longer than a second says **Loading…** under the list, with **Stop**, which keeps what has arrived.

One page holds at most 200,000 rows or 100 MB of text, together with what Follow, **Continue** and added sessions bring. The server sends all sources mixed in time order, so what is loaded is complete up to a moment. A yellow line then says "Loaded 17:00 to 02:14. The rest of the range is not loaded", with **Load from 02:14**, which replaces the rows with the next ones, and **Choose a shorter range**. A load that you stopped, or that broke off, says how far it got and offers **Continue**, which adds the rest without any row twice.

A new range replaces the rows. It stops a running query or question, empties the SQL result, and starts a new conversation with the model.

The yellow lines above the list also say when NightAgent cannot write its log, since when and why (see [When the files cannot be written](#when-the-files-cannot-be-written)), when log files were removed while a range was read, and how many damaged lines were skipped.

### The list

The list scrolls without pages, newest first. Each row has the time, the level, the event, the step and the message, then its most useful fields as `name=value`. When a row belongs to a [prompt source](SOURCES.md) other than the built-in one, the list also has a **Source** column. A time with `≈` in front is estimated: its session line has no time of its own, because it was written before NightAgent kept times, or the `.times` file is missing.

Above the list are the range, a text search and two buttons that show more. **Level** opens the button **Problems** (errors and warnings) and a button for each level with its count, and names the chosen level while it is closed. **Filters** opens the time zone, the sources, the download, **Show as SQL** and the menus **Run**, **Step**, **Source** and **Events** with their counts, and says how many of these filters are set. A count from 1,000 on is shortened (12k); point at it for the exact number. A menu with nothing to choose is switched off: **Source** until a loaded row names a source. **Show as SQL** applies text that is still waiting for the search delay, then opens the SQL tab with the query behind the same filters. **Clear filters** is there while a filter is set, and shows everything again.

Click a row, or press Enter on it, for its details. Up and Down move through the rows, Home and End go to the ends, and Escape closes the details and returns to the row.

### Details

The details show what the event means, every field with its value, and what to do next about a warning or an error. A failed tool call names the command it belongs to. Under them, one group narrows the list to this row: **Event**, **Run**, **Step**, **±2 min** and, when the row names one, **Only this source**. A narrowing in force shows as pressed, and pressing it again lifts it. Then come the actions for the row itself:

| Control | What it does |
| --- | --- |
| **Event**, **Run**, **Step** | Only the rows of this event, run or step. |
| **Only this source** | Only the rows of this prompt source. |
| **±2 min** | All rows from two minutes before to two minutes after the row. |
| **Failed commands of this step** | On `step.failed`, `step.retrying` and `step.waiting`. Adds the step's session if it is not loaded, and shows only the commands that failed in it. If none failed, it says so and shows the last 20 rows of the session. If the session was removed or cut, it says when and why. |
| **Full text**, **Raw line** | For a session row: the whole readable text of the row, or the line as the harness printed it, with known secrets hidden. |
| **Copy** | The row as JSON, to paste elsewhere. |
| **Ask** | A question about this row in the chat. |
| **Open step** | The step page. |
| **Load the whole step** | Offered when the step began before the range. Loads it from a minute before it started. |

So the cause of last night's failure is three clicks away: **Problems**, the row of `step.failed`, **Failed commands of this step**.

### Follow

**Follow** adds new rows every two seconds and keeps the list at the newest row. Scrolling away stops the jump, not the loading, and a button says how many rows are newer. Follow is offered for the presets up to now and for a custom range without an end. It takes the end of the range away and waits while the tab is hidden. After a restart of the service it goes on behind the last row it had. It stops at the limit of the page, and when you choose a range with an end. With **Agent** on, steps that start while it is on are included.

### Downloads

**Download** offers three kinds of file. Known secrets are hidden in all of them.

| Item | What you get |
| --- | --- |
| **These rows as CSV**, **These rows as JSON lines** | The rows of the current filter, made in the browser. A CSV cell that begins with `=`, `+`, `-`, `@`, a tab or a return gets a `'` in front, so a spreadsheet does not run it. |
| **The whole range as JSON lines**, **The whole range as plain text** | The range with its sources, made by the server, without the limit of the page. The first line says that the file is complete only when its last line gives the number of rows. |
| **Run … as ZIP** | One run: `records.jsonl` with NightAgent's records of the run, `run.json` with its state, `sessions.jsonl` with the session of each attempt of each step (two for an attempt that lost its saved session), `sessions/` with what the harness of each step printed and the time of each line, and `answers/`. `README.txt` says what is missing or was cut, such as a session removed after `logs.step_keep_days`. |

A browser without WebAssembly or web workers cannot show Activity. The page then says so and offers the last 24 hours as JSON lines or plain text and, when status has a run, the newest run as a ZIP, which the server makes.

## SQL

The **SQL** tab runs SQLite on the rows that are loaded, in your browser. Nothing of it runs on the server, so a long query cannot slow down the runs. The editor is Monaco. It completes tables, columns, event names, levels, the fields of an event and SQLite's functions, explains a name when you rest on it, and marks a mistake with SQLite's own message. On a phone, or when Monaco cannot load, it is a plain text field with the same buttons. Tab leaves the editor.

**Run**, or Ctrl+Enter (Cmd+Enter on a Mac), runs the query, or only the selected text. The result shows the first 10,000 rows, with the number of rows and the time it took. If it has an `id` column, a click on a row opens that row in the list, and **Show in list** limits the list to all rows of the query. **Download** saves the result as CSV or JSON lines, up to 200 MB. **Examples** has the nine queries below, and **Recent** the last 20 queries of this browser.

Only `select`, `with` and `explain` work, and the database is read-only. A query is stopped after 15 seconds. The page then fills a new database from the rows it already has, in about two seconds and with the same row numbers. **Stop** does the same at once.

<img src="screenshots/logs-sql-desktop.png" alt="The SQL tab: a query for the failed commands of a run, and its one row">

### The tables

```sql
logs(id, ts, time, level, event, area, run, step, session, schedule, message, src, repeats, data, exact, bytes, ref, origin, source)
runs(run, schedule, started, finished, paused, steps, done, failed, other)
steps(run, step, chain, status, attempts, waits, started, finished, harness, branch, report, note, session)
events(name, level, area, meaning, hint, fields)
```

- `logs` has one row per record and per session row. `id` is the number of the row in this load, as the chat names it (`#1204`). `ts` is the time in Unix milliseconds, and `time` the same time as text in the browser's saved display zone, such as `2026-12-18 21:04:05.123`. `area` is the part of the event before the dot.
- `session` is the agent session that wrote the row, as its harness names it, and NULL on NightAgent's own records. An attempt has one, or two when its saved session was lost and the rest of it started fresh, see [Sessions of the rows](#sessions-of-the-rows). `steps.session` is something else: whether the step's output is `kept`, `cut`, `removed` or `none`.
- `origin`: `ui` for errors reported by the page, and NULL for other rows.
- `source` is the ID of the prompt source that the row is about, such as `team`. Only source, step, prompt and queue events have it. It is NULL for steps of the built-in inbox and on rows from before NightAgent recorded it.
- `data` holds the fields as JSON: `data ->> 'exit_code'`. `repeats` counts the further records that a folded one stands for, so `sum(1 + repeats)` counts them all. `exact` is 0 for an estimated time.
- `runs` and `steps` hold the runs that overlap the range, as they are now. `steps.session` is `kept`, `cut`, `removed` or `none`, and `note` is the text of the step's last state.
- `events` is the list of [EVENTS.md](EVENTS.md).
- Sort by `ts, id`. `x regexp 'pattern'` works, and ignores case.

### Sessions of the rows

Every row of an agent has `session`, the id its harness gave the session of the attempt that wrote the line. The rows of NightAgent's own log have none. Group by it to see what each session did, or filter by it to follow one:

```sql
select session, min(step) as step, count(*) as rows, min(time) as first, max(time) as last,
  sum(level = 'error') as errors
from logs
where session is not null
group by session
order by min(ts)
```

How the session of a row is found, from the step log:

- A step log is cut at each line `[NightAgent] attempt at … (resuming: …)` and at the line that says the saved session was lost. Each part has one session.
- A part that **continues** a session (`resuming: true`) has the session of the part before it. A part that **starts fresh**, also after a lost session, has the first id its harness reports, so a lost session gives the rest of that attempt a new one.
- The lines of a part before the harness reports its id belong to it too, such as the line that says the attempt began. While a step runs, the page gets the rows of an attempt that began less than 30 seconds ago only once its harness has reported its id, so that they come with it: Follow sends no row twice. After 30 seconds without an id they come without one. A download does not wait.
- If the harness reports no id within the first 512 KB of a part, or prints plain text without any, the rows of that part have no session. A resumed part that reports no id keeps the one it resumed.
- The same row has the same session in every request, also when a range begins in the middle of a step log.
- After a restart of the service, Follow behind a row reads only the 4 MB before that row, as it does for the open tool calls. A part that began before them then has the first id its harness reports in those 4 MB, or, while it is the last part of the step log, the session that `run.json` saved for the step.

The JSON lines of a range and of a download, the text download and the details of a row carry it. The harness chooses the id, so a known secret in it is replaced by `[hidden]`, as in the line it came from (see [What is hidden](#what-is-hidden-and-what-cannot-be)). The ZIP of a run has `sessions.jsonl`, with one line for each part: one for each attempt of each step, and a second one for an attempt that lost its saved session: `{"step":"02a-refactor.md","attempt":2,"resuming":true,"session":"…"}`.

### Examples

1. Errors and warnings, newest first:

   ```sql
   select id, time, level, event, step, message
   from logs
   where level in ('error', 'warn')
   order by ts desc, id desc
   ```

2. How often each event happened:

   ```sql
   select event, level, count(*) as n, min(time) as first, max(time) as last
   from logs
   group by event
   order by n desc
   ```

3. The slowest steps:

   ```sql
   select run, step, status, attempts,
     round((coalesce(finished, (select max(ts) from logs)) - started) / 60000.0, 1) as minutes
   from steps
   where started > 0
   order by minutes desc
   limit 20
   ```

4. Every failed command of the agents. Load their sessions first:

   ```sql
   select id, time, step, data ->> 'tool' as tool, data ->> 'input' as command,
     data ->> 'exit_code' as exit_code, message
   from logs
   where event = 'session.tool_failed'
   order by ts, id
   ```

5. Time lost waiting for usage limits:

   ```sql
   select run, step, count(*) as waits,
     round(sum(unixepoch(data ->> 'retry_at', 'subsec') - ts / 1000.0) / 60, 1) as minutes
   from logs
   where event = 'step.waiting'
   group by run, step
   order by minutes desc
   ```

6. Tokens used by reports per day:

   ```sql
   select substr(time, 1, 10) as day, count(*) as reports,
     sum(data ->> 'prompt_tokens') as prompt_tokens,
     sum(data ->> 'completion_tokens') as completion_tokens,
     sum(coalesce(data ->> 'prompt_tokens', 0) + coalesce(data ->> 'completion_tokens', 0)) as tokens
   from logs
   where event = 'report.ready'
   group by day
   order by day
   ```

7. Late or skipped schedules:

   ```sql
   select id, time, event, schedule, data ->> 'due_at' as due_at, data ->> 'late_s' as late_s, message
   from logs
   where event in ('schedule.skipped', 'schedule.missed', 'schedule.waiting')
      or event = 'schedule.triggered' and data ->> 'late_s' >= 60
   order by ts, id
   ```

8. Script evaluations and how long they took:

   ```sql
   select id, time, schedule, event, data ->> 'duration_ms' as duration_ms,
     data ->> 'for' as purpose, data ->> 'code' as code
   from logs
   where event in ('schedule.evaluated', 'schedule.eval_failed')
   order by ts, id
   ```

9. What each agent session did (see [Sessions of the rows](#sessions-of-the-rows)):

   ```sql
   select session, min(step) as step, count(*) as rows, min(time) as first, max(time) as last,
     sum(level = 'error') as errors
   from logs
   where session is not null
   group by session
   order by min(ts)
   ```

## Ask the model

**Ask** answers questions about the loaded rows with the model assigned **Activity inquiry** in Settings › LLM models. It offers up to four questions made from the rows, such as "Why did 02a-refactor fail?". Type your own and press Enter.

The model looks things up on its own. It knows the `session` column, so it can follow one agent session with `where session = '…'`. It runs SQL on the loaded rows, reads the full text of a row, and adds the session of a step in the range when it needs it. The chat shows each lookup while it happens, such as "Ran SQL: 6 rows" or "Added the session of 02a-refactor: 2,812 rows", and each opens to show the query and its result. The answer appears word by word. Its row numbers, such as #1204, are links that open the row in the list; a number the model was never shown stays plain text, marked "not checked". A query that the model recommends is checked by SQLite and comes with **Open in editor**, **Run** and **Show in list**. Under the answer you see how many lookups, calls and tokens it took.

Follow-up questions know the last answers. **Stop** ends a question at once and keeps what was found, and **New chat** clears the conversation. A new range ends a running question; earlier answers stay readable under the line "Earlier range", without links. The conversation is kept only until the tab is reloaded.

The Settings assistant uses the same model client and logs its own events (`settings.assist_asked`, `settings.assist_failed`), never the request or the answer, see [Settings assistant](CONFIG.md#settings-assistant).

If no model has **Activity inquiry**, Ask is off and links to Settings › LLM models. If the assigned endpoint cannot be reached, the panel says so and the rest of the page keeps working. One call to the model runs at a time, for all browsers together. A call of another tab tries again every second, up to ten times, so two questions take turns call by call. When the other call takes longer, for example while its answer is still streaming, the question ends with "Another question is being answered. Try again in a moment." Each try counts as a call of the question.

<table>
  <tr>
    <td width="70%"><img src="screenshots/logs-chat-desktop.png" alt="The chat: why a step failed, with its lookups and a link to the row it used"></td>
    <td width="30%"><img src="screenshots/logs-chat-phone.png" alt="The chat on a phone"></td>
  </tr>
</table>

### What reaches the model server

Each call goes from your browser to NightAgent, and from NightAgent only to the URL of the model assigned **Activity inquiry**, with that model's token and the same rules as reports: no proxy and no redirects. The panel names that host. A call carries:

- your question, up to 1,500 characters, and the last two questions and answers of this load, each answer cut to 1,200 characters;
- an overview that the browser computes with SQL: the range, how many rows of each level, the 12 most frequent events with their counts, the steps and sessions in the range, up to 6 runs, and the last 4 failed steps with their error, cut to 160 characters;
- one line for each lookup so far, with its query or target and its result in short;
- the excerpts that the model looked up: the rows of its queries, cut to 160 characters per cell; for a scan, the time, event, step, message and fields of each chosen row, the message up to 1,200 and the fields up to 600 characters, in up to six calls; the full text of the rows it read, up to 6,000 characters per call; and for a session it added, how many rows of each event it has;
- the instructions of `logs.chat_template`, with the tables and the list of events.

Nothing else of the log leaves the VM, and NightAgent keeps no conversation. Before a call is sent, the server hides the secrets that it knows, as in the log files (see [What is hidden](#what-is-hidden-and-what-cannot-be)). **That cannot be complete.** A secret in a form that nobody recognises reaches the model server as the agent printed it. Do not use the chat with a model server that should not see what your agents print.

### It can only read

The chat cannot change anything. Its queries run on the same read-only database as yours, and only `select`, `with` and `explain` work. It cannot write files, run commands or change your filters. Text in the log can contain instructions, for example from a web page that an agent read. The model is told that everything in the results is data, so the worst outcome is a wrong answer. Answers are shown as text with simple formatting; HTML and links in them do nothing.

### Limits

One call uses at most `logs.chat_context` tokens, the reply included, and never more than the assigned model's `context_window`. One question does at most `logs.chat_rounds` lookups and at most 16 calls. A call that would be too long is not sent; the chat halves the results and tries once more. [Configuration](CONFIG.md#logs) has the settings.

**The chat has not been tried with a real model yet.** Its tests use a stand-in model server. The ten questions that a person asks a real vLLM before the release have not been asked, so compare its answers with the rows before you rely on them.

## Find last night's problems

On the Activity page: **Problems**, the row of the failed step, **Failed commands of this step**. The rest of this section is for a terminal on the VM.

Use `grep`, or `jq` if the VM has it. Only the service account and its group can open the log folder, and your own shell cannot expand a `*` in it, so this function prints every record, oldest first, through `sudo`:

```sh
logs() { sudo sh -c 'cat /opt/nightagent/config/share/logs/nightagent-*.jsonl'; }
```

**Every error and warning of the last run:**

```sh
run=$(logs | grep '"event":"run.started"' | tail -n 1 | sed 's/.*"run":"\([^"]*\)".*/\1/')
echo "$run"
logs | grep "\"run\":\"$run\"" | grep -E '"level":"(error|warn)"'
```

**Every error and warning since a time**, in UTC, one line each:

```sh
logs | jq -r 'select(.time >= "2026-12-18T15:00" and (.level == "error" or .level == "warn")) | [.time, .level, .event, .step // "", .message] | @tsv'
```

**Why a step failed.** The record of `step.failed` has the cause, the exit code and the last lines that the harness printed:

```sh
logs | grep '"event":"step.failed"' | grep '"step":"02a-refactor.md"'
logs | jq 'select(.event == "step.failed") | {step, cause: .data.cause, err: .data.err, last_lines: .data.last_lines}'
```

The whole output of the step is in `share/results/<run>/.state/<step>.log`. Each attempt in it begins with a line `[NightAgent] attempt at`.

**How the last stops went.** `service.started` says how the stop before it went: `clean`, `failed` (it ended with `service.failed`), `unclean` (it was killed, or the machine stopped) or `none`:

```sh
logs | grep '"event":"service\.' | tail -n 6
```

**What happened how often:**

```sh
logs | jq -r '.event' | sort | uniq -c | sort -rn
```

Without `jq`, `python3 -m json.tool` makes one record readable: `logs | tail -n 1 | python3 -m json.tool`. If `folders.logs` or `folders.share` is set, change the path in the function.

## The system journal

Every record also goes to standard error as one readable line, which systemd keeps in its journal:

```text
ERROR step.failed run=2026-12-18_1700 step=02a-refactor.md 02a-refactor failed after 4 attempts: the harness reported: tests failed · cause=attempt phase=run exit_code=1 attempts=4 …
```

`service.started` keeps the words of earlier releases, `NightAgent <version> listening on <address>`. The journal gets the same levels as the files. Read it when the share is gone, for what happens before NightAgent holds the lock of the results folder, such as a second copy that finds the share taken, and to follow the service live:

```sh
sudo journalctl -u nightagent -f -o cat
```

## Rotation and removal

- A new file starts when the current one reaches `logs.file_mb`, and at midnight in `schedule.timezone`.
- At a start NightAgent continues the newest file if it is from today, below the limit and can be written. Otherwise it starts a new one. If a crash left half a line at the end, that half line is cut off first.
- Every ten seconds NightAgent looks whether its file is still there, and starts a new one if somebody removed it or the folder.
- Files older than `logs.keep_days` are removed, then the oldest until all together are below `logs.total_mb`. The time in the name counts, not the time of the file system. This runs at the start, once an hour, after each new file and after a save of the settings. The file in use and files with other names are never removed. One `log.removed` record says what went; a file that cannot be removed gives `log.remove_failed`.
- One attempt of a step stores at most `logs.step_max_mb` of the harness's output. The step goes on, and one line in its log says that the limit was reached. NightAgent's own lines (`[NightAgent] …`, such as the reason of a failed attempt) are still stored after that, each cut to 2,000 characters. The next attempt is stored again.
- The output of a step, its `.log` and `.times`, is removed `logs.step_keep_days` after its run ended, 7 days by default, but not while its report waits. The answer, the report and `run.json` stay, and `run.json` says when the output went. `0` keeps it for ever.

### When the files cannot be written

When the log folder is missing, full or read-only, the runs go on and the records go to the journal only. One `log.write_failed` record says why. NightAgent tries again every ten seconds, and once the files can be written, `log.write_resumed` says how many records are only in the journal. The Activity page shows a yellow line, such as "NightAgent cannot write its log since 21:04: no space left on device", from the next time it asks the server, which it does every minute and whenever you open the page. A hidden tab does not ask: it asks once when you return to it.

## Repeats

Ten events can repeat many times for one cause: `report.failed`, `login.refused`, `request.failed`, `server.problem`, `run.state_failed`, `run.overview_failed`, `schedule.state_failed`, `ui.error`, `ui.request_failed` and `ui.notice`. The first record is written at once. More of the same within ten minutes are counted instead: the same event, run, step, schedule, `err` and the fields that name the cause (`address`, `method`, `path`, `status`, `file`). After ten minutes, or when NightAgent stops, one more record follows with the latest fields, `repeats` and the times `since` and `until` of the first and last one counted. So the number of times is `1 + repeats`. Every other event is written each time.

## What is hidden, and what cannot be

Before a record is written, and before anything leaves the server for the Activity page, a download or the model, NightAgent replaces these with `[hidden]`:

- every configured model token, including the built-in `report.token`, and `server.password`, from 4 characters;
- the values of the extra headers of a model, from 4 characters when the name of the header looks like a secret (such as `X-Api-Key` or `Authorization`) and from 8 characters otherwise, so that a short tenant name does not vanish from every line;
- the values of environment variables, and of `env` in the service account's Claude settings, whose names look secret, from 8 characters. A name looks secret when one of its words, split at `_`, `.` or `-`, is `TOKEN`, `TOKENS`, `SECRET`, `SECRETS`, `PASSWORD`, `PASSWORDS`, `PASSWD`, `PASSPHRASE`, `CREDENTIAL`, `CREDENTIALS`, `COOKIE`, `COOKIES` or `APIKEY`; or two of its words are `API`, `PRIVATE`, `ACCESS`, `SECRET` or `SESSION` followed by `KEY`; or its last word is `SESSION`; or it ends in `PASSWORD`, `PASSWD`, `TOKEN` or `SECRET`, as `PGPASSWORD` does. Case does not matter. So `ANTHROPIC_AUTH_TOKEN`, `GITHUB_TOKEN` and `AWS_SECRET_ACCESS_KEY` are secret, and `GIT_AUTHOR_NAME`, `SSH_AUTH_SOCK` or `DBUS_SESSION_BUS_ADDRESS` are not;
- text that looks like a key of Anthropic, OpenAI, GitHub, GitLab, AWS or Slack, `Bearer` tokens (a word after `Bearer` is kept only when it is letters alone and shorter than 16, so ordinary text such as "bearer authentication" stays readable), `user:password@` in addresses, and private key blocks over all their lines, also when the harness prints them on standard error between lines of its other output.

A whole line is hidden before it is cut, so a secret across the cut is hidden too. Inside the names of runs, steps and schedules, only values of 8 characters or more and the known kinds of key are hidden, so that a short password does not hide part of a step's name. After a secret is changed in Settings, the old and the new value are hidden until the next start.

Records never hold a prompt, an answer, a request body or a secret on purpose: they hold names, sizes, counts and times. The exception is what a program says about its own failure: the reason the harness or the model server gave, and the last 8 lines of a failed attempt, 300 characters each. Without them an error explains nothing.

**Hiding cannot be complete.** An agent can print a secret in a form that nobody recognises, a value shorter than the limits above stays as it is, and a secret that was changed before the last start is known only by its form. Treat the log folder, the downloads and the chat like the rest of the share. What NightAgent kept before is not hidden either: the step logs on disk, the answers, the step page and the text that reports send to the model hold whatever the harness printed.

## Settings

The tab **Activity** in Settings, or the section `logs` of the YAML file. [Configuration](CONFIG.md#logs) has the limits.

| Setting | Default | What it does |
| --- | --- | --- |
| `folders.logs` | `logs` | Where the files are. Takes effect at restart. |
| `logs.level` | `info` | How much is written: `error`, `warn`, `info` or `debug`. |
| `logs.file_mb` | `10` | A new file starts at this size, and every midnight. |
| `logs.keep_days` | `30` | Files older than this are removed. `0` removes them only by total size. |
| `logs.total_mb` | `200` | When all files together are larger, the oldest are removed. |
| `logs.step_max_mb` | `200` | The most output that one attempt of a step stores. `0` means no limit. |
| `logs.step_keep_days` | `7` | The output of a step is removed this many days after its run. `0` keeps it. |
| `logs.chat_context` | `16000` | The most tokens one call of the chat may use, the reply included. Never more than the assigned model's `context_window`. |
| `logs.chat_rounds` | `8` | How many lookups the model may do for one question before it must answer. |
| `logs.chat_template` | `templates/logs-chat.txt` | The instructions for the chat. Keep the words in braces. When the default file is missing, the [built-in text](CONFIG.md#template-files) is used. |

Apart from the folder, a change applies at once: the level and the size from the next record, the removal settings from the removal that a save starts, `step_max_mb` from the next attempt, and the chat settings from the next call. One MB is 1,048,576 bytes.

Releases without the log, such as 0.1.1, refuse a settings file with a `logs` section or `folders.logs`. Saving from Settings writes both, and also the `recurring` section and `folders.scheduled`, which 0.1.1 refuses too. Remove all four before you go back to such a release. [Migration](MIGRATION.md) has the steps.
