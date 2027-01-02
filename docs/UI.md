# UI foundations

The Svelte UI uses the terms in `web/src/lib/words.ts`. Import `words` from
`lib/words`, for example `words.queue`, `words.answer`, `words.report`,
`words.outputLog`, `words.runSummary`, `words.activity`, `words.byPrompt`,
`words.usageLimitWait`, `words.project` and `words.projects`. Route identifiers and addresses are independent of labels.

## Tokens

Use the Tailwind utilities backed by `web/src/app.css`.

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
  A bar that is fixed at the lower edge carries `data-notice-floor`: a new box opens above it, with room for three more. A marked row that is a bar only on a phone does not count where it scrolls with its page.
  Success and info close after six seconds, but not under the pointer, during a drag or with the focus inside; warnings and
  errors stay until **OK** or Esc. A box moves by its title bar (pointer, or the arrow keys, 32 px with Shift) and never out
  of sight; the next one opens where it was left. Its look is `lib/notices/win98.css`, a small part of
  [98.css](https://github.com/jdan/98.css), the same in every theme.

## The main button of a list page

**Add a prompt** (Prompts) and **New schedule** (Schedules) are the primary link of the top bar, after the title and the active-run pill and before Settings. The address alone decides it (`pageAction` in `web/src/shell/navigation.ts`), so it is there with the first paint and never moves when the page's data arrives. Runs and Activity have none, Add a prompt has it open already, and the buttons of a Settings section (**Add model**, **Add source**, **Add hook**) stay in their section. **Run now** stays on the Prompts page, at the right of the tabs.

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
- **Waits for 1a in Web shop.** A queued step that does not start because another step works in the same project folder, or in that of a project inside or around it, and one at a time is on for one of the two projects, says this in the place of "Next", with that step and the name of its project: its number and letter, or its file name without .md when the prompt runs by its file name. The words are on the Queue, the run page, the step page, the Flow and in **Add a prompt**. It keeps the look of a step that is ahead. Its hover text starts with the words and goes on: "Another prompt works in the same folder. One prompt at a time works there (Settings, Projects)." so a Flow node that cuts the line off still shows the whole sentence. Without the step it says "Waits for another prompt in the project". A step behind another one says "After …" and a step of a paused run "Paused", whatever the project. The API says it with `waits_for: "project"` and `behind`.
- **Waiting for the folder.** A running step whose output folder does not answer says this in the place of "Running", and of "Running since …" on the Queue and in **Add a prompt**, for as long as it waits to go on with its session, also in a paused run. It keeps the colour of a running step, because it holds its lane. Its hover text is "Its output folder does not answer. It goes on by itself when the disk or the network share is back." The timeline of the report shows the time as a wait, not as work. The API says it with `waits_for: "folder"`. The words are in `web/src/lib/flow/states.ts` too.
- **Add a prompt.** Every prompt of the queue and every step of an unfinished run that has not ended can be picked. Behind a pick that already has a next step a note (`data-add-split`) says so: "1a plan.md already has a next step: 2a build.md. Both start when it ends, side by side if a lane is free." When the new prompt works in a project, it ends "side by side if a lane is free and they do not work in the same project." Behind a step of a run it says that the prompt starts in the next run, and for a join that it runs once everything it waits for has ended. It names two next steps at most and counts the others, and leaves out those that the new prompt waits for itself, because they are picked or a pick waits for them; with none left there is no note. Whether the prompt goes on with the chain of a pick or starts one of its own is what NightAgent does: behind steps of runs it goes on with the first pick without `line_goes_on`. The arrows inside a run come from `after` of its steps, and `requires_success` makes them the special ones. The list of a phone shows `next: 2a build.md` in the place of `last`.
- **A pick** is dropped only when its step is gone, not when the step gets a next step meanwhile.

## Projects in Settings

**Settings › Projects** (`#settings/projects`, `web/src/pages/projects/ProjectsSettings.svelte`) lists the projects of `GET /api/projects`. A project is made with **New project** and forgotten with **Remove**. The line under the list says: "A prompt works in a project when its front matter names the ID, such as project: shop, or when you choose the project in Add a prompt."

- **Place.** Projects is a section of Settings, after **Sources**, and is read when the section opens. It has no settings, so the save bar does not react to it. The main menu has no entry for it, and the earlier address `#projects` leads to `#settings/projects`. On a phone it is a page of its own with **All settings** above it.
- **Head.** The sentence under the heading links "prompts without one" to **Settings › Harness** (`#settings/harness`); the row of the Settings list on a phone has a short text of its own. Its panel takes keyboard focus (`tabindex="0"`), because there is no control in it while the list loads.
- **List.** The shared `Table` named **Projects** with the columns **Project** (the name, a link to [its page](#the-page-of-one-project), with the ID and the path under it in the mono font), **State** and **Actions** (**Try again**, for a project that was not made, named "Try again to make <name>", and the **Remove** button, named "Remove <name>"). The State column says "Being made" or "Not made" for a project that NightAgent is making or could not make, and otherwise the state of its folder, which can also be "Not the same folder". Below 640 px each row is a card and a long path wraps.
- **State.** A dot and a word for `status.folder`, the folder as it is now: OK, Folder missing, Cannot be opened, Not checked. The word says it, not the colour alone.
- **Empty, loading and errors.** "No projects yet" with the folder that prompts work in without a project (the harness folder of `harness.workdir`, named when it is a full path; a relative one such as the default `.` is left out); "Loading projects…"; an error from the API in a `Notice` with **Try again**, such as the 503 `projects_unavailable` message when NightAgent could not read the projects file (it stays until a restart, so trying again does not help then). The section does not ask again by itself.
- **New project.** The button **New project** stands above the list at the right, and inside "No projects yet" when there are none. It is not shown while the list loads or after a load error. It opens a sheet with the choice **The folder**: "An existing folder" ("Any folder. NightAgent never deletes it."), which is chosen first, and "A new empty folder" ("Made in <the projects folder>."). Where NightAgent cannot make projects, because prompts run through `nightagent-ssh`, the second is disabled and says "Not possible here: prompts run on another machine through nightagent-ssh." With the second chosen there is no **Folder** field and no check of a path, and once the ID is valid a line shows the folder that will be made, `<projects folder>/<id>/work`, and the help of ID says that the ID is also the name of the folder. What was typed stays when the choice is changed back, and a changed choice counts as typed. The fields are **Folder** (a full path; **Choose…** opens the folder picker, and any typed path works too), **Name**, **ID** and **Description, optional** ("It is not added to prompts."). The ID follows the name, in small letters, digits and single dashes (32 at most), until it is typed in; emptied by hand it follows again. It cannot change later.
- **Checks and errors.** Before anything is sent the sheet checks that the name is not empty, that the ID is small letters, digits and dashes starting with a letter, and that the path is full and starts with `/`. An error stands under its field, the field has `aria-invalid`, and the focus goes to the first wrong one. The service's `id_exists` says "This ID is or was in use. Old runs still name it." under ID, and `folder_taken` says "Another project already has this folder." under Folder, or, when `fields` names `id` (a folder of that name is already in the projects folder), the sentence of the service under ID; another sentence of `fields` stands under its field (`from` under Folder, or under the choice when "A new empty folder" is chosen). The answer `create_failed` closes the sheet, because the project is in the list as not made: the list is read again and an error note says "<name> was not made: <message>". An error without a field of the sheet is an alert at the top: "Not created: <message>". What was typed stays, and editing a field clears its error. The button says "Creating…" and nothing closes the sheet while the request runs.
- **Closing.** A sheet with something typed asks "Discard what you typed?" when it is closed, and when the person leaves the section or the page.
- **After creating.** The sheet closes, the list is read again, and a note says "<name> was added." followed by the warnings of the service. If that read fails, the project of the answer is shown. While the service answers that a project was not made, the sheet stays busy until the list is read again and the note is shown. The sheet stands beside the list and the empty state, not inside them, so reading the list again never drops what was typed.
- **Remove.** **Try again** reads the project for its tag, sends `POST /api/projects/{id}/retry`, reads the list again and says "<name> was made." or "<name> was not made: <message>". It sends one request at a time. The dialog "Remove <name> from NightAgent?" first reads `GET /api/projects/{id}` and shows the name and folder it finds, with the tag of that answer. **Remove** stays disabled until it is read; a read error has **Try again**. It sends `DELETE` with `If-Match` set to the tag. The folder is never touched: the note says "<name> was removed. Its folder is still there." The dialog says that the folder stays in the projects folder for a project that NightAgent made. It says that nothing was made only for a project that failed and whose folder is not on the disk (`status.folder` is `missing`); its note is then "<name> was removed.". A project that failed but has its folder gets the sentence for a project that NightAgent made, and the note "<name> was removed. Its folder is still there." If the tag is old (412), the list is read again and the note says "<name> was changed somewhere else, so it was not removed. The list is up to date now."; a project that is gone already ends with "<name> was already removed." When the list cannot be read after either, the note says what became of the removal and has **Read again**, which keeps the page as it is until the list is there. A project that is in use stays: the dialog says "Not removed: something still uses this project." and lists the runs (each step is a link), the prompts in the chain and the schedules below it, at most five of each kind, with what to do about each kind. Another error stays in the dialog as "Not removed: <message>". **Keep the project** has the focus first; nothing closes the dialog while it removes. When the row is gone the focus goes to **New project**.

### The page of one project

`#project/<id>` (`web/src/pages/projects/ProjectPage.svelte`) shows one project. It belongs to Settings, and its browser title is "<id> · Settings · NightAgent". In the list, the name of a project is a link to it. The old `#projects` still leads to `#settings/projects`. The page is a new one each time the address changes, and it reads `GET /api/projects/{id}` once.

- **Loading and errors.** "Loading the project…". An error is a `Notice` with **Try again** and **Back to projects**. A 404, or the 400 for an ID that no project can have, says "There is no project <id>." with the same link and no **Try again**.
- **Removed.** The name, "This project was removed. Its folder was left as it is." and the link back. There is no **Edit**, and nothing is said about the folder. Any other state than `active` shows no **Edit**, and a state without words of its own is shown as it is written.
- **Head.** A link **Projects**, the name, the state of the folder (a dot and a word), the path in the mono font and **Edit**.
- **A folder that is missing or cannot be opened.** A notice says "The folder is not there." or "NightAgent cannot open the folder." **Look again** reads the project again and keeps the page meanwhile. It says "NightAgent looked again just now." when nothing changed, and a failed read has a notice of its own with **Read again**. **Change the folder** opens the sheet with the focus on **Folder**; it is not there for a folder that NightAgent made, which cannot move.
- **A project that is not made or not the same.** For `failed` a notice says "NightAgent could not make the folder." with **Try again**, in place of the notice about a missing folder; for `creating` it says "NightAgent is making the folder." with **Look again**, which reads the project again. The note "<name> was not made: <message>" has a key of its own for each project: it goes when a later **Try again** worked or when the project is removed, and another project's failure does not replace it. **Try again** on the page stays disabled until the project is read again. For a folder that is `replaced` it says "This is not the folder that NightAgent made. Prompts here fail until the right folder is back." with **Look again** and no **Change the folder**.
- **Panels.** Description (line breaks kept, or "None yet."), Folder (the ID, how it was made, "On branch <name>" only when the service names a branch, and whether prompts run one at a time), Context folder, and Defaults for prompts here (each "As in Settings" when empty, the extra flags one per line, and the decisions with their sentence and "It changes nothing in a run."). From 1100 px they stand in two columns. Under them a line says that a prompt works in this folder when its front matter names the project, with `project: <id>` in the mono font, or when it is chosen in **Add a prompt**.
- **Not here yet.** No **Remove**, no runs and no temporary settings.

### Edit project

**Edit** opens a sheet named "Edit project" over the page. Its fields are **Folder** (with **Choose…**; a folder that NightAgent made is shown as text and cannot change), **Name**, the ID as text ("It cannot change."), **Description, optional**, **Decisions** (Strict, Normal or Loose, with a sentence each), **Context folder** (none, a folder you choose, or for a managed project the one NightAgent makes), the defaults **Model**, **Time limit**, **Retries** and **Extra flags** (one per line), and the switch **One prompt at a time in this folder**. **Save** is disabled while nothing differs from the stored project and while it saves.

- **What is sent.** `PUT /api/projects/{id}` with `If-Match` set to the tag. PUT replaces everything, so the body has every property that can be edited. A field that was not touched goes back exactly as it is stored, also an extra flag with a line break in it (the field says that a change of the flags splits such a flag); a field that was changed is trimmed, except the flags. `temporary` and an empty `max_retries` are left out instead of sent as `null`.
- **Checks and errors.** Before sending: "Give it a name.", "Use a full path that starts with /." (only when the path changed), "Name a folder in the project, or a full path." and "A whole number." for the retries. The `fields` of the service stand under their field, `folder_taken` says "Another project already has this folder.", and another error is an alert at the top: "Not saved: <message>". When no answer came, the alert says that the change may or may not be saved, and the page reads the project again when the sheet closes. The focus goes to the first wrong field, and editing a field clears its error. Enter in a text field saves, but not while a word is being composed. Nothing closes the sheet while it saves.
- **Closing.** "Discard what you typed?" asks on Cancel, on the close button and when the person leaves the page; the text is "Your changes have not been saved."
- **A change somewhere else (412).** What was typed stays. An alert says "This project was changed somewhere else." and "Read it again. What you typed stays here." with **Read again**, and **Save** is disabled until then. **Read again** reads the project and merges it field by field: a field that was not touched takes the new value, and a touched one keeps the typed text. The extra flags, the context folder and each default are fields of their own. A line then says "Read again. Changed somewhere else: <fields>. What you typed is kept." and, for a field changed on both sides to different values, "You both changed <fields>: Save replaces that with yours." That sentence stays until the field is put back or saved. When the sheet closes without a save after a conflict, the page reads the project again. Nothing is saved by **Read again**. If the read fails, the alert stays and says so. A project that was removed meanwhile (404, or the state `removed`) says "This project was removed somewhere else, so nothing can be saved. What you typed is still here to copy."; **Save** is disabled and the fields can still be selected.
- **After saving.** The sheet closes, the page shows the answer with its new tag, a note says "<name> was saved." with the warnings of the service, and the focus goes back to **Edit**.

## The projects folder in Folders & history

**Settings › Folders & history** has the row **Projects folder**, after **Reports**, like the other folders. It says where NightAgent makes the folders of new projects, that a project keeps its full path (so the folder is moved only while it is empty), and who writes there. A folder that is not made yet is the normal state before the first project that NightAgent makes, so the row shows a faint dot and "Not made yet", not a warning; a conflict with another folder still shows in red. Save never makes it.

Five fields follow the settings of files, in the same section: **Temporary project lives for** and **Warn before the end** and **Keep in the trash for** (days), **Least free space** (GB, 0 switches it off) and **Longest clone** (text such as `10m`). Each says in its help that it has no effect yet. The words are in `web/src/pages/settings/metadata.ts`.

## Prompts without a project

**Settings › Harness** has a part with the heading "Prompts without a project", between the plain fields and **Advanced**. It holds **Output folder** (`harness.output_dir`), which is drawn like every other field, and under it the note that names the folder (`web/src/pages/settings/OutputNote.svelte`). Between them sits the switch **A folder for each prompt** (`harness.output_per_step`), drawn like the other on/off settings. It is not under **Advanced**. The path of the note file, `harness.output_note`, stays under **Advanced**.

- **What it says.** With an empty folder: "No output folder is set, so no note is sent. Only a prompt that names its own output_dir gets it." With a folder: "A prompt without a project and without a working folder of its own starts with this note:" and the text below it, with the folder in place of every `{output_dir}`. A folder that is typed but not saved is followed, and the line then starts with "After you save". An emptied folder that is not saved says "The output folder is empty, so after you save no note is sent." With no folder the text is shown as it is. With a folder and the switch on, both previews show `<folder>/k7m2x4q5w3hn6tbd` in place of `{output_dir}`, with one slash between them, and a line says "The last part is an example. Each prompt gets its own generated name." The switch in the form is followed before you save. Without a folder nothing changes and the line is not there.

- **The line on the step page.** When a step has `output_line`, the tab **Answer** shows it in small muted type directly under the tabs and above the answer, for example "New files: 3 in /tmp/k7m2x4q5w3hn6tbd. The system may clean this folder." It is shown as text and wraps a long path. It is there also when no answer was stored or the answer could not be loaded. A step without it shows nothing.
- **Which text.** A line says "The built-in text" or "Your own text", with the path of the file. A note that cannot be edited has no button; the reason the service gives (`problem`) stands there instead. A failed read is a notice with **Try again** and does not touch the rest of Settings. The note is read again when the saved folder or the saved path of the note changes.
- **Edit the note.** The button opens the framed drawer "Output note": a text box in the mono font, the help "{output_dir} stands for the folder and must stay in the text.", a count in bytes of 4,096 that turns red when over, a live preview, and the buttons **Reset to default**, **Cancel** and **Save**. Save is off while nothing changed, while the text is over the limit, contains a NUL character or lacks `{output_dir}` (the reason stands under the box after the first key press), and while it saves.
- **Save and reset.** Save sends `PUT /api/output-note` with `If-Match`; the focus then returns to **Edit the note** and a line says "The note is saved. New sessions use it.", or "A prompt with an output folder gets it." while there is none. The button waits while the settings are being saved. **Reset to default** asks "Reset the output note?" and sends `DELETE` with the tag; the line says "The built-in text is used again." It is off while the built-in text is used.
- **Conflicts and refusals.** If the file changed elsewhere (412), the drawer stays open with the typed text and a notice offers **Use the saved version** or **Keep my text**, after which **Save** replaces the version that is saved now. When the changed file can no longer be edited, the notice gives the reason and no choice. Any other refusal (422, 409, 503) shows the message of the service in the drawer and keeps the text.
- **Leaving.** Closing, Escape, **Cancel**, a link and Back ask "Discard what you typed?" while the text is changed, and so does a reload of the page.

## The form of an SFTP source

**Settings › Sources › Add source › SFTP** shows only what the chosen sign-in needs.

- **Sign in with** chooses a private key or a password. A key shows **Private key file** and **Private key variable**; a password shows **Password**. A saved password shows as set only, with **Replace** and **Clear**, never its value.
- **Fetch host key** asks the server for its key without signing in and saves nothing. The result, the key type and the SHA256 fingerprint, is announced to screen readers. **Use this host key** puts the key into the form; **Test connection** and **Save** are still needed. A new host or port drops a fetched key that was not used.
- **Read only** is on and locked for this kind.
- **More options** holds **Read connections** (1 to 8, default 3), **Write connections** (1 to 4, default 2) and **Refresh interval** (10s to 1h, default 1m). The form refuses other values before it asks the service: "Use a whole number from 1 to 8.", "Use a time from 10s to 1h."
- The row of an SFTP source names its folder, such as "Folder sftp://sftp.example.com/prompts", and shows its connections, such as "Connections Read 1 of 3 in use, 1 idle, limited to 2 · Write 0 of 2 in use, none open · Health OK, 1 idle", then "It connects again at HH:MM" while it waits, and the last error of each kind. Other kinds show nothing there. See [the connections of an SFTP source](SOURCES.md#the-connections-of-an-sftp-source).

## Where a prompt works

`web/src/pages/prompts/project/ProjectPicker.svelte` is the one picker of a project, in **Add a prompt** and in the schedule editor. It is a native select named **Where it works** with the button **New project…** beside it, so the keyboard and the list of a phone work as always. A prompt without a project needs no click, and its requests are the same as before projects.

- **The list.** What the prompt says (only when its text names a project, or is not known), **None: plain folder**, and every project that is `active`. Two projects of one name have their ID behind it. A project that was picked and is gone stays in the select with its ID. In **Run again** the first line is "As in that run", with the project that the step had.
- **Under it** stand the folder, the defaults of the project, and in this order the problem that there is no such project, the `warnings` of NightAgent, or a folder that is missing now. They are a live region (`role="status"`).
- **`output_dir`.** With a project: "New files stay in the project. The output_dir line of this prompt has no effect with a project."
- **Add a prompt** sends `project` only when something was picked. It says that the pick is kept beside the prompt, and that Save draft and Put back do not keep it. `warnings` of the check stand under the picker, and those of the add are in the message box, which then is a warning.
- **New project…** opens the sheet of Settings › Projects, loaded when it is asked for, and picks the project that was made. The focus goes back to the button.
- **The schedule editor** keeps the choice only in the text. `web/src/lib/queue/front-matter.ts` reads and writes one key and leaves every other byte; a text that it cannot read for sure locks the select, with the reason. Under it **New files go to** does the same for `output_dir`: as in Settings, no folder, or a folder of its own.
- **Schedules** has the column **Project** between **When** and **Next due**, and a line on the cards, when at least one schedule names a project. A project with a problem is red, with the problem as its title and for a screen reader.

## The project on the Runs pages

A step that ran in a project carries the recorded `project` in the answers of `/api/runs` and `/api/history`. Runs shows it as a small label (`ProjectChip.svelte`) under the run ID in **By run**, under the title in **By prompt**, and under the step name on the run page, in the table and in the cards. It shows the recorded name of the first project and `+1`, `+2` for the others, counting each project once. It is no link, because the row already is one, and a step without a project has no label. The page asks nothing about projects, so a removed project still shows its name. The details of a prompt have a row **Project** with the name as a link to the project, or the ID as plain text when the name is unknown, and "Could not be used: ..." under it when the record has a `problem`.

## The When column of Schedules

The list at `#schedules` says when each schedule runs in the column **When** (`web/src/pages/schedules/when/`). `describeWhen` in `describe.ts` turns a rule into words and a few marks; `When.svelte` draws them in the table and on the cards. The page of one schedule has the words, the zone and the cron expression at its head, without the drawing. The server sends the rule as `schedule` in every item of `GET /api/schedules` and in `GET /api/schedules/{id}/status`. An older server does not, and the column then shows its `summary`.

- **Daily and weekly.** The seven day letters, S M T W T F S, with the days that run filled and bold, and the time in the mono font. The letters are hidden from a screen reader, which gets the sentence instead. On a card the sentence is also visible; in the table it is not.
- **Interval.** When it has the same times every day, such as every 6 hours: the sentence with the times, or with the first one when there are more than four, and a bar of 24 hours with a mark for each time and the labels 00, 06, 12, 18 and 24. The marks are those of the next due date, because a clock change moves them. In a zone whose clock changes the sentence says "now at" for the same reason. An interval shorter than 30 minutes has too many marks and gets a striped bar. One whose times differ from day to day, such as every 7 hours or every 2 days, has no bar, and the sentence says from when it counts. The bar is hidden from a screen reader.
- **Cron.** The sentence in words and the expression as stored, in the mono font, in a small box that breaks anywhere. A cron that cannot be put into words shows the expression alone.
- **Script.** The sentence and `next.js`.
- **Zone.** A schedule in another zone than the service's shows a label such as `GMT+5:30`, with the zone name as its title in the table and beside it on a card.
- **Problem.** The sentence of the problem stands under the rule in the normal text colour, in a box with a thin red border and a warning sign, and a hidden "Problem:" before it. The switch and the link of the schedule are described by it (`aria-describedby`).
- **Table and cards.** The list chooses by the width of its own room, not of the window: from 800 px the table, below it the cards. A name is cut with an ellipsis and has all of it as its title, so no name, expression or error can widen the page.
- **All schedules.** The page reads every page of the list (200 at a time), so "n of m enabled" counts all of them. When the list changes while it is read, it starts again, at most three times.
- **Next 5 dates.** The page of one schedule shows the next five dates of the saved rule, from `POST /api/schedules/preview`, with the warnings of the answer. A script runs only after **Show next 5 dates**, and after a failure **Try again** asks once more. A disabled schedule says that nothing runs on these dates until it is enabled. An invalid schedule, or one whose settings cannot be read, has no section. The dates are asked again when the saved rule changes.
