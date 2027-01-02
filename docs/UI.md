# UI foundations

The Svelte UI uses the terms in `web/src/lib/words.ts`. Import `words` from
`lib/words`, for example `words.queue`, `words.answer`, `words.report`,
`words.outputLog`, `words.runSummary`, `words.activity`, `words.byPrompt`,
`words.usageLimitWait`, `words.project` and `words.projects`. Route identifiers and addresses are independent of labels.

NightAgent has a second interface, Moon mode, beside this one. It reuses these words, tokens and pages, and is chosen in Settings, Appearance, **Interface**, or with `?ui=moon` for one visit. See [Moon mode](MOON.md).

## Tokens

Use the Tailwind utilities backed by `web/src/app.css` (fonts and corners) and `web/src/tokens.css` (colours and the shadow).

| Purpose                           | Utility or token                                                      |
| --------------------------------- | --------------------------------------------------------------------- |
| Small text                        | `text-xs` (12 px)                                                     |
| Body, controls                    | `text-sm` (14 px)                                                     |
| Section heading                   | `text-base` (16 px)                                                   |
| Detail heading                    | `text-xl` (20 px)                                                     |
| Largest heading                   | `text-2xl` (24 px)                                                    |
| Main, secondary and faint text    | `text-fg`, `text-muted`, `text-faint`                                 |
| Page, raised and overlay surfaces | `bg-ink-900`, `bg-ink-800`, `bg-ink-850`                              |
| Primary action or selection       | `accent`, with `accent-ink` on a filled button                        |
| Links                             | `link`                                                                |
| Success, danger, running, warning | `ok`, `bad`, `running`, `warn`                                        |
| Keyboard focus                    | `focus`                                                               |
| Controls                          | `h-control` (36 px), `h-control-compact` (28 px), 44 px touch targets |
| Corners                           | `rounded-ctl`; chips and status pills use `rounded-full`              |
| UI and names, IDs, code           | `font-sans`, `font-mono`                                              |

The shell's `page-container` provides the gutter, top spacing and maximum
width for every route. Page sections begin at its content edge.

## Components

Import components from `web/src/lib/ui/<Name>.svelte`.

- `Button`: `label`, `variant="primary|secondary|quiet|danger"`, `size="default|compact"`, `disabled`, `onclick`.
- `IconButton`: `label`, `icon`, the same sizes, `disabled`, `onclick`.
- `Field`: `id`, `label`, `value`, `type`, `onchange`, `unit`, `help`, `error` (also named slots), `size`, `required`, `readonly` and `mono`; `on:blur` is passed on.
- `Pick`: labelled native select with `options`, `value`, `onchange`.
- `Segmented`, `Tabs`: `label`, `value`, `options` or `tabs`, `onchange`.
- `Chip`: `label`, `pressed`, `removable`, `onremove`.
- `Status`: `state` (a `FlowState`), optional `detail`, `live` and `label` (words in place of the state's own).
- `Table`: `label`, `columns`, `rows`; optional `keys` (what each row is, such as its ID), `selected` (keys),
  `onselect` (keys), `onrowclick` (index); cell slot receives `row`, `cell`, `column`, `index`.
  It has sticky headers, cards below 640 px, and `loading`, `error`, `empty` slots.
- `Drawer`: `open`, `title`, `onclose`; `Sheet` uses the wider drawer.
- `Dialog`: `title`, `cancel`, `confirm`, `danger`, `onclose`, `onconfirm`,
  `busy`, `disabled`, `error` (why the answer failed, shown above the buttons). A custom actions slot can mark its safe button with `data-autofocus`.
- `Empty`: `title`, `description`, `state="empty|loading|error"`, optional action slot.
- `Breadcrumb`: `items` of `{ label, href }`, plus `current`.
- `TimeZone`: `mode="rule|display"`, `id`, `value`, `zones`, `onchange`.
- Messages use `notify` from `lib/notices` with a `tone`: `success`, `info`, `warning` or `error`. The app's `NoticeHost`
  shows each as a Windows 98 message box (`MessageBox`) at the end of the body, over drawers and dialogs, and blocks nothing.
  A bar that is fixed at the lower edge carries `data-notice-floor`: a new box opens above it, with room for three more.
  Success and info close after six seconds, but not under the pointer, during a drag or with the focus inside; warnings and
  errors stay until **OK** or Esc. A box moves by its title bar (pointer, or the arrow keys, 32 px with Shift) and never out
  of sight; the next one opens where it was left. Its look is `lib/notices/win98.css`, a small part of
  [98.css](https://github.com/jdan/98.css), the same in every theme.

## Formatters

Import from `web/src/lib/format`.

- `duration(ms)`: 40 ms, 7 s, 7.2 s, 1 m 24 s, 2 h 05 m. `elapsed(start, finish)` uses it.
- `instant(value, { timeZone })`: 24 Dec 16:02 UTC. `clock` gives the time,
  `nightly` adds the weekday, and `near` uses the clock for today.
  The shell sets `displayZone` from the service. In a component, pass
  `{ timeZone: $displayZone }` so a zone change updates rendered values.
- `relative(value, now)`: 3 days ago or in 5 hours.
- `cost(usd)`: 0.0004826, at most four significant digits.
- `bytes(value)`: 512 B, 1.5 KB, 1.0 MB.

Go uses `humanDuration` and `humanCost` for generated reports. Both languages
test the same examples in `testdata/display-format.json`.

The Queue progress bar fills as steps finish and pulses over part of the track while a step is running.

Finished Queue steps show the first line of the saved answer and the state of their report. A newly finished step offers **View answer** in a message box.

## Run after a failure in the Queue

The words are in `web/src/lib/flow/requires.ts`. Every control reads the one saved value, `requires_success` of the entry or the step, and the page reads the queue again after each change, so the arrow, the switch and the chip cannot disagree.

- **Arrows** (Flow view of the Queue, the run page and the picker of **Add a prompt**). An arrow into a step that runs anyway is a thin line with an open head and no words. An arrow into a step that needs a success is a thicker line (2.5 px) with a closed head and a badge, `✓ must succeed` on two lines (`RoutedEdge.svelte`). Its hover text is "Runs only if the previous step succeeded", and its accessible name ends with it, as [below](#several-next-steps). The two differ by shape and text; the colour of a line still says only the state, for both alike. No dashes were added: a dashed line already means running or blocked.
- **Why a step was skipped.** An arrow into a skipped step of a run, or into a queued prompt that a step holds, carries the reason in place of the badge: "Skipped: the previous step failed", "Skipped: the previous step was canceled" or "Skipped: the previous step was skipped". The details of a held prompt show the same line above **Retry** and **Run anyway**.
- **Legend.** The list named **Arrows** above the canvas, whenever it has an arrow: "Thin arrow: runs when the previous step ends, also after a failure" and "Thick arrow with ✓: runs only if the previous step succeeded", each with a small drawing. It wraps. Below the tablet width there is no canvas and no legend.
- **Switch.** The shared `Switch` (`role="switch"`) with the name **Last run must succeed** and the helper "On: skipped if the step before it fails. Off: it runs anyway." It is on the card of every queued prompt that waits for something, in the List view and the phone list, and in **Add a prompt** under **What it waits for** once something is picked. While it is on, the card also shows the chip `✓ must succeed`. A Flow node shows neither: the arrow says it.
- **A step of a run** cannot be changed any more. Its card says "Runs only if the previous step succeeded" when that holds. A run from before this release has no value and reads as must succeed, so all its arrows are the thick ones.
- **A change that comes too late** (412 `queue_changed`) shows "The queue changed meanwhile. The switch shows what is stored; try again.", and the switch shows the stored value again. Nothing is drawn before the server answers.
- **Add a prompt** shows in its switch what will be stored: on for a prompt whose front matter says `requires_success: true` and for a step of an older run that History adds again. Only a value that the person chose is sent, on or off; the preview arrow follows the switch.
- **A chain that went on.** A lane says "stopped after X failed" only when a later step of it was skipped, or nothing after X ran or can still run; otherwise "n of m done". A step that runs after a failed one does not stand as "After X".

## Several next steps

One step can have several next steps. They start together when it ends, as far as lanes are free.

- **Places.** A step stands in the column after the last step it waits for (`web/src/lib/flow/depth.ts`), and each chain has its row. So the steps behind a split stand under each other, and a join stands right of all its parents.
- **Arrows** take the way that `web/src/lib/flow/routes.ts` gives them, a pure function with its own tests. The arrows of one step leave at different heights and each has its own upright track, so they do not lie on each other and do not cross. An arrow that passes a column runs between two rows and never behind a step. So does one that points back, as on the Queue when **Retry** opens a run again whose next step already ran in a later run: it leaves to the right, runs back between two rows and comes in from the left, and only such an arrow may cross others of its step. The gap between two columns grows with its tracks and the space between two rows with its arrows; a drawing without a split keeps its sizes, except a join of three or more rows with badges, whose gap makes room for them.
- **Badges** (`✓ must succeed`, or the reason of a skipped step) stand where their arrow is alone: beside the target in a split, beside the source in a join. A badge covers neither a step nor another badge.
- **Names.** Each arrow has an accessible name: "From 1a plan.md to 2b docs.md", and after it ". Runs only if the previous step succeeded" where that holds.
- **Waiting for a free lane.** A step that is ready while **Prompts at once** (Settings › Harness) steps already work says this in the place of "Next", on the Queue, the run page and in **Add a prompt**. It keeps the clock and the look of a step that is ahead, because nothing is wrong with it. Its hover text is "It is ready. Prompts at once (Settings, Harness) are all in use." The API says it with `waits_for: "lane"`. A step behind another one says "After …" and a step of a paused run "Paused", whatever the lanes. The words are in `web/src/lib/flow/states.ts`.
- **Add a prompt.** Every prompt of the queue and every step of an unfinished run that has not ended can be picked. Behind a pick that already has a next step a note (`data-add-split`) says so: "1a plan.md already has a next step: 2a build.md. Both start when it ends, side by side if a lane is free." Behind a step of a run it says that the prompt starts in the next run, and for a join that it runs once everything it waits for has ended. It names two next steps at most and counts the others, and leaves out those that the new prompt waits for itself, because they are picked or a pick waits for them; with none left there is no note. Whether the prompt goes on with the chain of a pick or starts one of its own is what NightAgent does: behind steps of runs it goes on with the first pick without `line_goes_on`. The arrows inside a run come from `after` of its steps, and `requires_success` makes them the special ones. The list of a phone shows `next: 2a build.md` in the place of `last`.
- **A pick** is dropped only when its step is gone, not when the step gets a next step meanwhile.

## The hidden page

A click on the NightAgent logo, or Enter on it, goes to the main page (Prompts in the classic interface, the home in Moon mode). A double-click, a long press of about 600 ms (with a finger or the mouse) or Shift+Enter opens an overlay, not a route, with sheep that jump a fence; each press on a sheep makes it angrier and it calms down by one level every 8 seconds, and **Back to work**, Esc or the browser's Back closes it. It is loaded only on that press (`web/src/sheep/`), draws with three.js where WebGL 2 works and motion is allowed, and otherwise as a flat SVG picture in which the sheep stand still when motion is reduced.

## Projects in Settings

**Settings › Projects** (`#settings/projects`, `web/src/pages/projects/ProjectsSettings.svelte`) lists the projects of `GET /api/projects`. It only reads: a project is added and removed with the [API](API.md#projects), and the line under the list says so ("Add one with the API: POST /api/projects. A project does not yet change where a prompt runs.").

- **Place.** Projects is a section of Settings, after **Sources**, and is read when the section opens. It has no settings, so the save bar does not react to it. The main menu has no entry for it, and the earlier address `#projects` leads to `#settings/projects`. On a phone it is a page of its own with **All settings** above it.
- **Head.** The sentence under the heading links "prompts without one" to **Settings › Harness** (`#settings/harness`); the row of the Settings list on a phone has a short text of its own. While the section has no control, its panel takes keyboard focus (`tabindex="0"`).
- **List.** The shared `Table` named **Projects** with the columns **Project** (the name, with the ID and the path under it in the mono font) and **State**. Below 640 px each row is a card and a long path wraps.
- **State.** A dot and a word for `status.folder`, the folder as it is now: OK, Folder missing, Cannot be opened, Not checked. The word says it, not the colour alone.
- **Empty, loading and errors.** "No projects yet" with the folder that prompts work in without a project (the harness folder of `harness.workdir`, named when it is a full path; a relative one such as the default `.` is left out); "Loading projects…"; an error from the API in a `Notice` with **Try again**, such as the 503 `projects_unavailable` message when NightAgent could not read the projects file (it stays until a restart, so trying again does not help then). The section does not ask again by itself.

## The form of an SFTP source

**Settings › Sources › Add source › SFTP** shows only what the chosen sign-in needs.

- **Sign in with** chooses a private key or a password. A key shows **Private key file** and **Private key variable**; a password shows **Password**. A saved password shows as set only, with **Replace** and **Clear**, never its value.
- **Fetch host key** asks the server for its key without signing in and saves nothing. The result, the key type and the SHA256 fingerprint, is announced to screen readers. **Use this host key** puts the key into the form; **Test connection** and **Save** are still needed. A new host or port drops a fetched key that was not used.
- **Read only** is on for a new SFTP source, and you can turn it off. Turning it off also selects "Remove it from the source" for a file that a start takes by name; that choice is shown while the source may write, also with **Run by name** off. The help under the switch says that a start moves the prompts it takes into a `.nightagent` folder on the server. Turning it on again goes back to "Keep it there". A source that is read only writes nothing to the server.
- **More options** holds **Answers folder** (a full path on the server such as `/answers`; empty copies nothing), **Claiming prompts** (`auto`, or `atomic` to refuse a server without atomic rename), **Read connections** (1 to 8, default 3), **Write connections** (1 to 4, default 2) and **Refresh interval** (10s to 1h, default 1m). The form refuses other values before it asks the service: "Use a whole number from 1 to 8.", "Use a time from 10s to 1h." With **Read only** on and an **Answers folder** typed, the field says "Leave it empty while the source is read only." The sheet and its fields work at 390 px wide, where they stand one below the other.
- The row of an SFTP source names its folder, such as "Folder sftp://sftp.example.com/prompts", and shows its connections, such as "Connections Read 1 of 3 in use, 1 idle, limited to 2 · Write 1 of 2 in use, 1 idle, 2 waiting · Health OK, 1 idle", then "It connects again at HH:MM" while it waits, and the last error of each kind. For the write connections it says how many are in use, idle, reconnecting, waiting and limited to n, with the last error; a source that is read only says "Write not used (read only)". The health connection is never lent to a write. Other kinds show nothing there. See [the connections of an SFTP source](SOURCES.md#the-connections-of-an-sftp-source).
