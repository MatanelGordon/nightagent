# NightAgent UI: design brief for the sketch

This brief governs every page of the sketch. The sketch becomes the reference for the Svelte 5 + Tailwind v4 rewrite, so its classes should be the ones the real components will use.

## The product in one paragraph

NightAgent runs a queue of coding prompts overnight on an air-gapped Linux machine. It drives a coding agent (the harness, usually Claude Code) through chains of steps, waits out usage limits, retries, keeps every step's log, and has a local model write a report per step. In the morning the operator reads what happened. The UI is used two ways: at night, glanced at to see that it runs, and in the morning, read closely to find what failed and why. Operators are engineers. Pages: Tonight, Runs, Run, Step (live log), Reports (Responses), Prompts (the inbox), Schedules (recurring prompts), Logs (search, SQL, Ask a model), Settings.

## Direction

**Mode: Operate.** People scan, compare and act; they rarely read top to bottom.

**Visual thesis: a calm night console.** A deep ink ground, one warm amber that means "now" or "act", and state carried by small coloured dots and plain words. Content lives in tables, the chain flow and timelines, not in card grids. Density is high but quiet, as in a good terminal or flight-ops tool. No decoration that carries no information.

**Hierarchy on every page:** what is happening now or needs attention, then the list of things, then details on demand (drawer, sheet or a second column).

## What to avoid (the current UI does all of these)

- Giant page titles (49 px) and a subtitle line. The page title lives in the top bar at 15 px semibold.
- Rows of equal stat tiles ("Complete 0 · Working 2 · Budget waits 0"). Put counts in context: a segmented progress bar, a lane, a column.
- Cards inside cards, and a bordered box around every region. Use one surface per region; separate with space and hairlines.
- A filled button for every action. One primary action per screen at most. Everything else is quiet (text + icon) or outline.
- Pills for every state. State is a 6 px dot plus a word; a pill only where the state is the main fact of the row.
- Emoji or letters as icons. Use the shared stroke icon set in the template (`<svg class="i"><use href="#i-name"/></svg>`).
- Centered layouts, gradient text, glow, glass.

## Tokens (already in the template's `@theme`; use these utilities, never raw hex)

| Role | Utility | Value |
|---|---|---|
| Deepest (logs, code, inputs) | `bg-ink-950` | #090b18 |
| Ground | `bg-ink-900` | #0e1022 |
| Rail / bars | `bg-ink-850` | #11142b |
| Surface (panels) | `bg-ink-800` | #161936 |
| Raised / hover | `bg-ink-700` | #1d2143 |
| Selected | `bg-ink-600` | #262b52 |
| Hairline | `border-line` | #2b3055 |
| Strong line (inputs, floating) | `border-line-strong` | #3a416c |
| Text | `text-fg` | #ecedf6 |
| Secondary text | `text-muted` | #a3a7c7 |
| Tertiary (labels, meta) | `text-faint` | #6f74a0 |
| Accent: now, act, selected | `bg-accent` `text-accent` | #f2b84b |
| Accent hover | `bg-accent-hi` | #ffcd70 |
| Text on accent | `text-accent-ink` | #1a1722 |
| Running, links, info | `text-info` | #9b9fff |
| Done, healthy | `text-ok` | #4fd18b |
| Failed, danger | `text-bad` | #ffa1a9 |
| Waiting (usage limit), warning | `text-warn` | #ffd37d |

Fonts: `font-sans` Inter for UI; `font-mono` JetBrains Mono for ids, file names, times in tables, paths, logs and SQL; `font-display` Space Grotesk only for the wordmark and the report's title.

Type scale (px): 11 (table header, caps, tracking-wide), 12 (meta), 13 (UI default), 14 (reading text), 15 (page title in the top bar, semibold), 18 (section title inside a page, rare), 24 (the report's title only).

Spacing: a 4 px grid. Page gutter 24 px on desktop, 16 px on a phone. Dense table rows 36 px; touch targets 44 px on a phone.

Radii: `rounded-ctl` 6 px (controls), `rounded-panel` 10 px (panels), `rounded-float` 14 px (floating layers). Elevation: borders, not shadows; only floating layers (menus, Ask, sheets, palette) take `shadow-float`.

Breakpoints (custom in the template): phone below 620 px; `tab:` from 620 px (rail shows icons only); `desk:` from 1100 px (full rail with labels).

## Status vocabulary (use exactly these)

| State | Dot | Word |
|---|---|---|
| Running | `bg-info` with `animate-pulse` | Running |
| Queued | hollow: `border border-faint` | Queued |
| Waiting for a usage limit | `bg-warn` | Waiting · retries 04:12 |
| Done | `bg-ok` | Done |
| Failed | `bg-bad` | Failed |
| Skipped (a step before it failed) | `bg-faint` | Skipped |
| Canceled | `bg-muted` | Canceled |

Markup: `<span class="st"><i class="dot bg-ok"></i>Done</span>` (classes defined in the template).

## Component recipes (template defines these classes in `@layer components`; prefer them)

- `btn-primary`: amber, h-8, the one action of the page (Start run, Save, Ask).
- `btn`: outline, h-8 (secondary actions).
- `btn-quiet`: text + icon, no border, h-8; hover raises (most actions).
- `btn-icon`: square 32 px quiet icon button with `aria-label`.
- `seg` + `seg-item[aria-pressed=true]`: segmented control (filters, views).
- `tabs` + `tab[aria-selected=true]`: underline tabs inside a page.
- `chip`: filter chip, h-7, rounded-full outline; `chip-x` removes it.
- `st` + `dot`: status.
- `field`, `label`, `input`, `select`, `help`: forms; inputs are `bg-ink-950 border-line-strong`.
- `kv`: two-column key/value grid (`dt` faint, `dd` fg).
- `tbl`: dense table: header 11 px caps faint, rows 36 px, hairline between rows, hover `bg-ink-800`, selected row `bg-ink-700` with an inset 2 px amber left edge.
- `panel`: one surface (`bg-ink-800 border border-line rounded-panel`). Use sparingly.
- `float`: floating layer (menus, Ask, palette).
- `kbd`: keyboard hint.

## Time zones stay out of sight (the owner's rule, 2026-12-22)

NightAgent stores every instant in UTC. The UI shows every time in the viewer's device time zone and **never prints a zone name** beside it: not in the top bar, not as a table column, not as a form field, not in summaries ("Jerusalem time"), not in captions ("times in …").

- **The only control is a clock popover**, placed right after the time it governs. Markup (use exactly this, with a unique `id` per page):
  ```html
  <details class="relative inline-block align-middle" data-tz>
    <summary class="grid size-7 cursor-pointer list-none place-items-center rounded-ctl text-faint hover:bg-ink-700 hover:text-fg [&::-webkit-details-marker]:hidden" aria-label="Time zone" title="Time zone"><svg class="i size-3.5"><use href="#i-clock"/></svg></summary>
    <div class="float absolute right-0 top-8 z-30 w-[264px] p-3 text-[12.5px] leading-relaxed text-muted">
      <p>…one sentence saying which zone these times use…</p>
      <label class="label mt-2.5 block" for="tz-x">Time zone</label>
      <select id="tz-x" class="input mt-1">…</select>
    </div>
  </details>
  ```
- **Where it governs a rule** (a schedule's "At" time, the nightly start in Settings), the popover sets that rule's zone. The sentence says: "Runs at 08:30 in Asia/Jerusalem, the same as your device." A new rule takes NightAgent's zone, as today (normally the same as the device's); it is kept with the rule so 08:30 stays 08:30 across daylight saving time.
- **Where it governs display** (the Logs time bar), the popover sets a per-browser display zone. The sentence says: "Times show in your device's zone, Asia/Jerusalem."
- **A zone appears in text only when it differs from the viewer's**, as a short faint suffix on that one time, wrapped in `data-tz-diff` (e.g. `<span data-tz-diff class="font-mono text-[11px] text-faint">UTC</span>` after "03:00").

## NightAgent works for a whole machine (the owner's rule, 2026-12-22)

NightAgent is not tied to one repository. There is no Repository, worktree, base branch, push blocking, worktree cleanup or Git program setting, and no "Chains & Git" settings section. Each prompt works wherever it says (or in the harness's working folder). What stays:
- **Branch name** (`night/{date}/chain-{chain}`), now in Schedule: NightAgent only fills `{branch}` into the prompt and the night note; it never creates or checks out a branch.
- **Prompts at once** (formerly "Chains at once"), now in Schedule: how many prompts run at the same time.
- Chains stay as the order of steps (`1a`, `2a` run one after the other); only their coupling to Git goes.

## Save bars float (the owner's rule, 2026-12-22)

A save bar for unsaved changes is `fixed` at the bottom centre of the content area, the same place on every section and tab, above the phone tab bar. It never moves as panels switch, and the page keeps enough bottom padding that it covers no field.

## The shell (in `_template.html`; do not redesign it per page)

- Desktop: a 232 px rail with the wordmark, nav as one list with no group labels (Tonight, Runs, Logs, Prompts, Schedules, Reports; the owner ruled out categories), then Settings and the service status at the bottom. A 52 px top bar: breadcrumb and page title on the left; a search field that opens the command palette (`⌘K`) in the middle; the live run chip (dot, run id, 3/5, pause) on the right. No time zone.
- From 620 to 1099 px: the rail shows icons only (64 px).
- Phone: a top bar with the title and two icon buttons (search, more), and a bottom tab bar with Tonight, Runs, Logs, Prompts and More. Details open as full-screen sheets with a Back button.
- Mark the current page: set `aria-current="page"` on its rail link and its tab.

## Pages: content and layout

Use realistic NightAgent data: run ids like `2026-12-21_2239`; steps `1a-budget.md`, `2a-follow-up.md`, `1b-refactor.md`, `2b-docs.md`, `1c-tests.md`; chains a, b, c; harness `claude`; model `qwen3.8-27b`; schedules `build-check`, `monday-review`, `release-watch`; time zone `Asia/Jerusalem`; events such as `step.failed`, `session.tool_failed`, `model.called`, `git.worktree_failed`. Never real people's names, emails or home folders.

1. **Tonight** (`tonight.html`): a status strip (Running since 22:39, window until 06:00, 3 of 5 steps done, a segmented progress bar coloured by state, actions Pause and a quiet Stop). Then, across the full width, **chains as a left-to-right flow** (the owner's choice, 2026-12-21; Svelte Flow in the build): a Run start pill fans out to one lane per chain and back in to a Night report node. Steps are medium blocks (232 × 108) with name, state, one line of what happened, attempts, duration, waits, Log and Report links; the running one shows a subtle moving stripe; a waiting one shows when it retries. Edges carry state: solid after Done, a flowing dash into Running, a rose "blocked" dash after Failed. A Flow · List switch keeps the plain list. Below it: "Needs attention" (failed or waiting steps with the reason in one line and a link) and "Next" (the next inbox run, the next two recurring prompts). Phone: the same flow runs top to bottom, one section per chain.
2. **Runs** (`runs.html`): a dense table: run, started, duration, a mini stacked bar of step states with counts, trigger (nightly, run now, schedule name), status. Filter chips above (All, Failed, This week). Row opens the run.
3. **Run** (`run.html`): header with run id (mono), state, started/finished, duration, trigger; actions: Retry failed (primary only if something failed), Open report, quiet Cancel. The flow as on Tonight, across the full width, with one planned dependency edge between chains ("needs 1a's output") and a legend. Below, full width, two tabs (the owner's call: not side by side): **Steps**, the table (step, chain, state, attempts, waits, duration, report link), shown first; and **Events**, the run's timeline. Each tab shows its count.
4. **Step** (`step.html`): header: step name (`1b-refactor.md`), state with reason, attempt 2 of 3, actions (Retry, Cancel, Open in Logs). Tabs: Log · Answer · Report · Details. Log tab: a virtualised-looking log viewer (`bg-ink-950`, mono 12 px, line numbers, stderr lines tinted, a toolbar with search, Follow toggle, wrap toggle, download). Desktop side column: key/value details and a vertical timeline (queued, running, waiting for budget with reason, retrying, failed).
5. **Report** (`report.html`): the HTML report the model writes for one step, opened full page or inside the viewer. It must look **futuristic yet solid and very readable, dark**: a document, not the app shell. A header band with the step name in the display face, the run id and state as a precise mono meta line (`RUN 2026-12-21_2239 · STEP 1b-refactor · ATTEMPT 2/3 · 4m 12s · qwen3.8-27b`), a thin amber rule, a summary callout ("What happened" in two or three sentences), then sections: Changes (file list with +/− counts), Tests (pass/fail lines), Problems (each with severity), Next steps. Reading measure about 68 characters; code blocks on `bg-ink-950`; generous line height. Futuristic through precision (mono meta, a fine grid, exact alignment, one subtle scan-line or grid texture in the header band), not through glow or gradients.
6. **Reports** (`responses.html`): two panes: nights on the left (date, run id, counts), that night's reports as a list in the middle on desktop, the selected report rendered on the right (or full screen on a phone).
7. **Prompts** (`prompts.html`): the inbox for tonight: a reorderable list grouped by chain (drag handle, file name, first line, chain letter), and an editor pane (markdown with a Preview toggle, front matter fields: chain, model, max retries). Primary action Save; quiet Delete. Empty state for an empty chain.
8. **Schedules** (`schedules.html`): a table: name (and id in mono), rule in words ("Mon, Thu at 08:30"), next due (relative and absolute), last run state, enabled toggle. An invalid schedule shows its error inline in the row in `text-bad`. Primary action New schedule.
9. **Schedule editor** (`schedule-edit.html`): a side sheet on desktop (full screen on a phone) over the Schedules page: name, rule type as a segmented control (Daily, Weekly, Cron, Interval, Script), the rule's fields (the "At" time carries the clock popover), prompt (editor), and a live preview of the next five occurrences as a small timeline. Save and Cancel.
10. **Logs** (`logs.html`): the time bar (one bar: calendar + quick range, start → end with the clock popover, then two toggles, **System** and **Agent**, both on by default; the owner ruled out picking single sessions), a filter strip that is ONE quiet line: a level segmented control (All · Problems · error · warn · info · debug, each with a coloured dot and its count), then chips for run, step and events, each opening a menu, then a search field. The list: dense mono rows (time, level dot, event, step, **session**, message). Session is the agent session a row came from, as its first 8 characters in mono; system rows show "—". It is a column of the SQL table (`session`, the full id) that Ask can query too, and the details drawer's narrowing group gains "Session" (Only this session). One row selected, its details in a right drawer on desktop (what the event means, fields as key/value, the hint "What to do", then the narrowing group Event · Run · Step · ±2 min and quiet actions Copy, Ask, Open step, Failed commands). View switch List · SQL as a segmented control; Follow and Download as quiet buttons in the header. Ask opens from a quiet "Ask" button with the amber ask icon in the Logs header, beside Follow and Download; nothing floats over the list. Open, the Ask panel floats at the bottom right (`logs-ask.html`).
11. **Logs, SQL** (`logs-sql.html`): the same header; an editor area that looks like Monaco (line numbers, SQL colouring with the tokens), a toolbar (Run with ⌘↵, Examples, Recent), and a result table with row count and time.
12. **Logs, Ask open** (`logs-ask.html`): the list with the floating Ask panel open: header (Ask, New chat, close), a short note where the questions go, suggestion chips, one question and an answer with collapsed lookups (Looked over 446 rows, Ran SQL: 1 row) and one expanded with its SQL and a small table, links to rows as `#16`, the usage line ("3 lookups, 5 calls, 8,381 tokens"), the question box with a compact Ask button.
13. **Settings** (`settings.html`): a section list on the left (Schedule, Budget & retries, Harness, Report model, Logs, Recurring prompts, Folders, Server; no Chains & Git, see "NightAgent works for a whole machine") and the form on the right; the Report model section shown: URL, model, token (masked), context window, reasoning effort, with an inline "Test connection" result line (latency, model). Help appears as a small info button opening a popover. A floating save bar appears when something changed ("2 changes · Discard · Save"), as "Save bars float" says.

## Technical rules for every page file

- Start from `_template.html`: copy it whole, set the `<title>`, mark the current nav item, and replace only the `<!-- PAGE -->` part (and the top bar's title). Keep the `@theme` and component layer identical in every page.
- Plain HTML with Tailwind classes. A few lines of inline script are fine for toggles (tabs, a drawer), nothing more. No other libraries, no images, no external requests except the two already in the template (Tailwind's browser build and Google Fonts).
- Responsive: it must look right at 1440 px and at 390 px, and the page must never scroll sideways at 390 px; wide tables scroll inside an `overflow-x-auto` box.
- Accessibility: real buttons and links, labels on every input, `aria-label` on icon buttons, visible focus.
- Use the icon sprite from the template; add an icon to the sprite only in your own page if you must, drawn in the same 24 px stroke style.
