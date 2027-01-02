# Projects

A project is a named folder of the machine that NightAgent runs on, such as **Shop site** for `/srv/shop`. This page says what projects do in this release. The HTTP calls are in the [API](API.md#projects).

A prompt can name a project in its front matter, and then it works in the folder of that project. A prompt that names none still works in `harness.workdir`, or in the `workdir` of its front matter. See [Choosing a project](#choosing-a-project).

## Folders

Any folder that exists can be a project: a hidden one too, and one that you reach through a link (NightAgent stores where the link leads). Refused are the whole disk and a folder that NightAgent uses itself, is inside one of its own folders or contains one. Two projects cannot have the same folder; a folder inside the folder of another project is allowed with a warning.

Add a project in **Settings › Projects**, or with `POST /api/projects`. Remove it there, or with `DELETE /api/projects/{id}`. Change one with `PUT /api/projects/{id}`, or on the page of the project: open its name in the list and choose **Edit**. A change replaces the name, the path, the description and the other properties that can be edited. A folder that is gone can still be renamed, because a path that you do not change is not looked at.

Adding a project that uses a folder you name, changing a project or removing one never creates, changes or deletes a folder or a file in it. Only the folder picker of **Choose…** can make a new, empty folder, when you ask it to. A project that NightAgent makes itself is the one other case: see [Managed folders](#managed-folders). Removing a project leaves the folder as it is, also a folder that NightAgent made, and the ID of a removed project is never used again. A prompt that is already in the chain and names the project you remove is not stopped: its step fails when its turn comes. A prompt with its name that you add with `POST /api/queue` later is refused, see [Choosing a project for a queued prompt](#choosing-a-project-for-a-queued-prompt).

## Choosing a project

A prompt names a project by its ID in the front matter. **Settings › Projects** shows the ID under the name, for example `shop`.

```yaml
---
project: shop
workdir: packages/cart
---
```

| Front matter                                                                  | Where the harness works                                                       |
| ----------------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| neither key                                                                   | `harness.workdir`, as before                                                  |
| `workdir` only                                                                | As before: an absolute path, or a path relative to the configuration folder   |
| `project` only                                                                | The folder of the project                                                     |
| `project` and a relative `workdir`                                            | That folder inside the project. A link that leaves the project fails the step |
| `project` and an absolute `workdir`, or one that leaves the project with `..` | The prompt is invalid: "workdir must be a folder inside the project"          |
| `project:` empty, `null`, `~` or `""`                                         | No project                                                                    |

Any other value must be the ID of a project, such as `web-shop`. A list, a map or a text that is no ID makes the prompt invalid: "project must be the ID of a project, such as web-shop, or empty". The old key `repo` is still ignored. It does not choose a project.

A step that names a project works in that folder, or it fails with `project.unavailable` and is not tried again. It never works in another folder. The step fails, without a retry, for one of these reasons:

- The ID is unknown, the project was removed, or it is being made, has failed or is being trashed or deleted, so it is not active.
- The folder is missing, is not a folder, cannot be opened, or does not answer in a few seconds (a share that is gone, a disk that sleeps). The folder is compared with NightAgent's own folders, so one of those that does not answer gives the same reason.
- The folder is not the one that was stored: a link was put in its place or above it, so the path now leads to another folder. The reason is `moved`. For a project that NightAgent made, another folder at the same path also counts, with the reason `replaced`: see [Managed folders](#managed-folders). Also refused is a folder that is one of NightAgent's own. The projects folder (`folders.projects`) is one of them, also while NightAgent has made nothing there: a project that you added in it before this release stays in the list, but its steps fail until you remove it and add a folder outside.
- The `workdir` of the prompt leads out of the project through a link, or is missing, is not a folder or cannot be opened.
- The list of projects cannot be read, or a change of it could not be saved. Then only the steps that name a project fail, until NightAgent is restarted. Other steps run.
- The harness runs behind `nightagent-ssh`, as in the Docker image. It works in a folder of another machine, so the folder of the project would not be used. NightAgent recognises only the name `nightagent-ssh` in `harness.command` and `harness.resume_command`. Another program that sends the harness to another machine, such as `ssh` or a script of your own, starts in the folder of the project, but where its agent works is up to that program.
- The project is on another machine.

A retry takes only seconds, and a disk that was unmounted is rarely back that fast, so the step fails at once. Bring the folder back, or change the project, and press **Retry** on the step. Retry starts the prompt from the beginning, also when the step was going on with a saved session. The reason is in the error of the step and in the Activity log as `project.unavailable`.

A prompt in a project has no output note, and its `output_dir` has no effect. `{output_dir}` in the text of a prompt becomes the folder the step works in: the folder of the project, or the `workdir` inside it. See [the front matter](CONFIG.md#front-matter).

### Choosing a project for a queued prompt

**Add a prompt** has **Where it works**: **None: plain folder**, what the prompt says when its text names a project, each project, and **New project…**. Without a pick the text decides, as before. A pick is kept beside the text. It also counts for **Run now**. **Save draft** and **Put back** do not keep it, and the dialog says so. When the text has an `output_dir` and the prompt works in a project, the dialog says that the line has no effect.

In the API, `POST /api/queue`, `PUT /api/queue/{id}` and a `POST /api/runs` that starts a prompt by itself say it with `project`: `{"use":"prompt"}` (the front matter decides, the same as no choice), `{"use":"none"}` (no project) or `{"use":"project","id":"shop"}`. The choice wins over the `project:` of the front matter. The text is not changed, so its digest and its bytes stay as they are. See [the API](API.md#choose-a-project-for-a-queued-prompt).

- With `none`, a relative `workdir` in the text counts from the configuration folder, as in any prompt without a project.
- With a project, a `workdir` that is a full path makes the prompt invalid, as in the table above.
- A text that is invalid by itself stays invalid, whatever is chosen.
- A project that is unknown, removed, trashed or not ready refuses the prompt when it is added or changed, also when only the front matter names it. A folder that is missing, or a share that does not answer, may be right again by night, so the prompt is added with a warning. Importing the waiting files, starts by name, schedules and a run that starts at once do not check this: the step of such a prompt fails when it runs.
- When you edit the text of a waiting prompt so that it names another project, or none where it named one, the text decides from then on. The choice is gone, and `warnings` in the answer says so.
- **Put back** and moving the chain to the drafts write the original text. A choice that was made beside it is not in that file. After **Put back** the step in History still has it. After a move to the drafts it is nowhere, so the answer of that call names each such prompt.

### Choosing a project for a schedule

The editor of a schedule has **Where it works** too. There the choice is written into `prompt.md`, as the key `project` of its front matter, and nowhere else: `settings.json` does not change. Only that one key is written, so comments, other keys and line ends stay as they are. **None: plain folder** takes the key out; a line with a comment stays, without a value. When the key is written in a way that the editor cannot read for sure (twice, over several lines, with an anchor), it leaves the text alone and says so. **New files go to** does the same for [`output_dir`](CONFIG.md#the-output-folder-check).

The list of schedules has a column **Project** as soon as one schedule names a project. A project that is not in the list any more is shown there as a problem. The schedule still starts, and its step fails with the reason.

### What a step records

A step that works in a project, named by its text or chosen beside it, records it as `project` in `run.json`, and the API shows it on the step: `id`, `name`, `machine`, `path`, `inode`, `workdir` and `problem`. `path` and `inode` are those of the folder of the project. `workdir` is there when the prompt works in a folder inside it: the full path, with its links followed. `inode` and `workdir` are added by the first look at the folder, so a step that was not started yet has neither. NightAgent records it when the run starts, so the name stays readable after the project is removed. A project that is unknown or cannot be used does not stop the start: the record has the ID and `problem`, and only that step fails when its turn comes. A prompt without a project, or with a `project` that is no ID, has no record, and neither has one with the choice `none`. A [choice that was made beside the text](#choosing-a-project-for-a-queued-prompt) is on the step as `project_choice`, so the record can name another project than the front matter.

The folder is looked at again at each attempt, and the record is updated. When the project cannot be used, the record gets the reason as `problem`, and its `path`, `inode` and `workdir` stay, because they say where the saved session worked. `problem` is gone once an attempt can use the project again.

A harness keeps its sessions per folder. So when the project now has another path or machine, or another folder is in its place (another inode), or a link in the `workdir` leads to another folder than before, a saved session would mix two projects. NightAgent drops it and starts a new session, with a note on the step: "The folder of the project changed, so a new session starts". A step of a run from an earlier release has no record yet. It keeps its session and gets a record.

The inode is the number that the disk gives a folder, and it does not tell everything. A network share can give new numbers when it is mounted again: the steps that wait in such a project then start over, although nothing changed. And a folder that was deleted and made again can get the old number: the saved session then goes on in the new folder. A project that NightAgent made is different: another inode there is never just a new session. The step fails with `replaced`.

`last_run_at` of a project, in the API, is the time when an attempt last started or ended in it. It is left out until a step has run there. NightAgent saves it before the harness starts and again when the attempt ends. You cannot set it. If NightAgent cannot save it, the list of projects is marked as not saved: the steps that name a project fail until NightAgent is restarted, and other steps run.

### What does not work yet

- A step that goes on with a saved session waits for an [output folder](CONFIG.md#the-output-folder-check) that does not answer, but not yet for the folder of a project: it fails after 4 seconds, and Retry starts the prompt over.
- Front matter that is typed on a phone is not read yet when the keyboard turns `---` into a long dash. NightAgent does not notice it, so the prompt runs without its project, like any other text. Check the first line, or switch smart punctuation off.
- When a line `---` with a space behind it ends the front matter, NightAgent does not end it there yet, and a part of the text can be lost.
- Reports do not show the project yet.
- A prompt that is in the chain already gets another project only through the API ([Choose a project](API.md#choose-a-project-for-a-queued-prompt)) or by its text: its sheet in the Queue does not show the choice yet. Where an ID that does not exist is refused, and where it is first seen when the step runs, is in [Choosing a project for a queued prompt](#choosing-a-project-for-a-queued-prompt).
- A prompt that waits in the inbox or in another source does not hold the project, and neither does a schedule that is edited by hand after the project was removed. Their steps then fail with `project.unavailable`. See [What uses a project](#what-uses-a-project).

## What uses a project

A project cannot be removed while something uses it. Three things do:

- a step of a run that is not finished, also a step of it that ended, and a canceled step until its harness has stopped;
- a prompt in the chain that names it, by its own choice or by its front matter;
- a schedule that names it, also one that is off.

**Remove** then says "Not removed" and lists what uses the project (at most five of each kind, then "and N more"). Change or finish those, then remove the project again. The same happens when NightAgent cannot be sure, for example when the chain or the schedules cannot be read: it then refuses, and the sentence says why.

The folder of the schedules is often on a network share, and a share can go away. NightAgent then does not know which projects the schedules use, so no project can be removed:

- **The share goes away while NightAgent runs.** The folder cannot be read, or another folder stands in its place. The schedules are suspended and nothing of them is forgotten. They go on by themselves when the share is back with all of them. If one was removed from the share meanwhile, restart NightAgent.
- **The share is not there when NightAgent starts.** NightAgent finds none of the schedules that it knew. It keeps them in the list as blocked, with the reason, and they do not run. Mount the share, and they go on with the dates they had when all of them are there. This needs a start that could use the folder below the mount point: when NightAgent may not write there, the schedules are off until a restart. It is better to let the service wait for the share, see [Turn on schedules](OPERATIONS.md#turn-on-schedules).
- **You removed all schedules yourself while NightAgent was off.** NightAgent cannot tell this from a share that is away. Add a schedule, then restart NightAgent: it then forgets the others. Do this only when you are sure. While a share is away, a new schedule goes into the local folder in its place. After a restart without the share, NightAgent then forgets the schedules on the share. And when the share is mounted, NightAgent needs a restart to take it, because the new schedule is not on it.

A new folder (`path`) for the project is refused only while a run that is not finished uses it, while a canceled step still works in it, or when NightAgent cannot be sure about the runs. Prompts in the chain and schedules do not stop that, and the other properties can always be changed.

A prompt that waits in the inbox or another source does not hold the project, and nobody can stop an edit by hand of a schedule that names it after its removal. Their steps then fail when they run, with the reason. **Remove** reads the folder of the schedules again, so an edit by hand before it counts.

## Defaults

The defaults of a project (`model`, `timeout`, `max_retries` and `extra_args`) can be set with the API and on the page of the project (**Edit**). They apply to every step of a prompt that names the project.

| Default       | Order, the first one that has a value wins   | Empty                          |
| ------------- | -------------------------------------------- | ------------------------------ |
| `model`       | prompt, project, Settings                    | Settings is used               |
| `timeout`     | prompt, project, Settings                    | Settings is used               |
| `max_retries` | prompt, project, Settings                    | Settings is used; 0 is a value |
| `extra_args`  | added in the order Settings, project, prompt | Nothing is added               |

`max_retries` of 0 means no retry. It is a value, not an empty one, at each level. The values are read when an attempt starts, so a change counts from the next attempt, not for one that is going on. The prompt and its step are not changed: `run.json` keeps what the prompt says. A stored value that is not valid, such as a `timeout` that is not above zero or a negative `max_retries`, counts as empty.

## Context folder

`context` of a project names a folder of reference files for its prompts. It can be:

- empty: no project context, only the shared context folder.
- a relative path: a folder inside the project, such as `docs/agent`. A path that leaves the project, also through a link, is refused.
- an absolute path, as written.
- `managed` (**One that NightAgent makes** under **Edit** of the project): the folder `context/` beside `work/`, only for a project whose folder NightAgent made (see [Managed folders](#managed-folders)).

Every step of a prompt that names the project gets `NIGHTAGENT_PROJECT`, the ID of the project, and `{project}`, its name, in the prompt, the night note, the continue prompt and the files note. When the context folder can be given, it also gets:

- `NIGHTAGENT_PROJECT_CONTEXT_DIR`, the full path of the folder, with its links followed.
- `{project_context}`, the same path, in the same texts.
- The arguments of `harness.dir_args`, once more for this folder, after those of the shared context folder.
- A line of the files note that names it. An installation from before this release needs that line added by hand, see [Prompt files](CONFIG.md#prompt-files).

The shared context folder (`folders.context`) stays beside it. The harness reads the folder itself and not a copy, so it sees a change of a file at once. Where the folder is, and whether it can be given, is looked up at each attempt.

The folder is not given when it is:

- missing, or not a folder, or it cannot be opened, or it does not answer in a few seconds (a share that is gone);
- empty, or holds only hidden files (names that start with a dot);
- a relative path whose links lead out of the project;
- a folder whose full path has a brace, a control character or an invisible character, because the path goes into the text of the prompt;
- one of NightAgent's own folders, inside one or around one, also through a link. The folder of the settings file holds secrets, and the shared context folder is one of them too. Only the box of the project's own [managed folder](#managed-folders) may be in the projects folder.

The step then runs without it. The step log has the line "The context folder of the project is not given" with the reason, and Activity shows `prompt.context_unavailable`, except for an empty folder, which is no fault. Adding or changing a project does not check where the context leads. Each attempt does.

## One at a time

`one_at_a_time` is on by default. It can be set with the API and on the page of the project (**Edit**).

A step does not start while another step works in the same project folder, or in the folder of a project that lies inside or around it. The folders compared are those of the projects, not a `workdir` inside them: two prompts of one project with different `workdir` values still run one after the other. It stays queued and says "Waits for 1a in Web shop": the step that has the folder and the name of its project. The step is named by its number and letter, such as 1a, or by its file name without .md when the prompt runs by its file name. The rule holds when the switch is on in either of the two projects. With the switch off in both, nothing changes. A prompt without a project never waits, and nothing waits for it, also when it works in the same folder. A project that was removed, is not ready or is on another machine does not wait. Whether the folder is there is checked only when the step starts, so a step can wait and then fail with the reason.

A step has the folder while it is running, while it waits to try again, while it waits for a usage limit, and after Cancel until its process has ended. After a restart, a step that was interrupted keeps its folder until it runs again.

- A waiting step holds no lane, and no folder unless a restart interrupted it. An interrupted step waits only for a free lane or for a step at work, so this wait cannot lock a run up. Chains in other folders use the free lanes.
- The order of the run decides who is next when several steps wait for one folder.
- A change of the switch or of the path counts for the steps that have not started. A step at work is not stopped and goes on.
- Paths are compared as they are saved, with their links followed at the time. A folder that is mounted in two places counts as two folders.

## History

The Runs pages and the API show the project that a step recorded, by the name it had then, also after the project was removed. `GET /api/history?project=<id>` keeps only the steps that recorded that project, and `GET /api/projects/{id}/runs` lists them, also for runs whose prompt copies were removed ([the API](API.md#the-runs-of-a-project)). The Runs pages show the project as a label on Runs, on the run page and in By prompt. The details of a prompt link to the project and say why it could not be used.

**Run again** uses the project that the step ran in: the kept text names it, or the step has the choice that was made beside the text. Another `project` in the request, or an edited text that names another project, or none where the kept text named one, wins. The answer does not say yet that an edited text ended a choice, so send `project` with it to be sure. **Run again** shows under **Where it works** what counts before it starts. When the project was removed, a run that starts at once (`POST /api/runs`) still starts, and only that step fails, with the reason "it was removed". **Put back** gives the original text, with the project in its front matter. A project that was chosen beside the text is not in it.

## Managed folders

A managed project is one whose folder NightAgent made. Choose **A new empty folder** in **New project**, or send `{"kind": "empty"}` as `from` to `POST /api/projects` (see [the API](API.md#projects)). The ID is also the name of the folder. It can be a [temporary project](#temporary-projects). Cloning from git is not in this release.

NightAgent makes a box for the project in the projects folder (`folders.projects`, see [The projects folder](CONFIG.md#the-projects-folder)):

```text
<projects folder>/<id>/
  .nightagent-project   a random token, mode 0600
  work/                 the folder of the project, where the agent works
  context/              empty; the context folder if you choose "One that NightAgent makes" under Edit
```

The token is also stored in `projects.json`. A step in the project checks that the box holds the same token and that `work/` is the same folder as when it was made, so it notices a folder that was swapped. The token is in the box and not in `work/`, so `git status` and your own files never show it, and NightAgent never shows it in the API, the log or an error. The box is not a fence: an agent can reach it, as it can reach every folder that the service account can. When an agent deletes the token file, the next step fails with `replaced`.

### States

| State      | Meaning                                                                                          |
| ---------- | ------------------------------------------------------------------------------------------------ |
| `creating` | NightAgent is making the box. The list says "Being made".                                        |
| `active`   | The box is made. Steps can work in `work/`.                                                      |
| `failed`   | The box could not be made. The list says "Not made". Nothing is lost: the entry and its ID stay. |

A project that failed has **Try again**, in the list and on its page. It makes the box with the same token. If an earlier try that was slow finished meanwhile, Try again takes that box as it is. **Remove** also works on a failed project, and nothing on the disk is touched. When the disk was slow and the earlier try is still at work, removing the project can leave its `.staging-…` folder, or a finished `<id>` folder with an empty `work/`, in the projects folder. NightAgent does not clear them later; delete them yourself.

NightAgent saves the state before it makes anything. It works in a folder named `.staging-…` in the projects folder and renames it to `<id>` only when the box is whole, so a box is there completely or not at all. If the service stops while a project is `creating`, the next start finishes it when the box is whole, and otherwise marks it `failed`. A leftover `.staging-…` folder of that project is removed name by name, only when it holds nothing else; a file that NightAgent does not know stays, and the log says so. Nothing else in the projects folder is ever deleted. A folder named `<id>` that is already there, and is not the box of this project, is never touched: the add is refused with `folder_taken`.

Removing a managed project leaves its box and its files where they are. Delete them yourself when you no longer need them.

### When a step says `replaced`

A step in a managed project fails with `project.unavailable` and the reason `replaced` when `work/` is another folder than the one NightAgent made, or when the token file beside it is gone or holds another token. The list and the page of the project then say **Not the same folder**. It can happen after a restored backup or a copy, or on a network share that gives new inode numbers when it is mounted again. The project is not used until the right folder is back, and a saved session is not dropped.

When NightAgent may not read the box, or the disk gives an error, the reason is `denied` with the cause, and the page says **Cannot be opened**: that is a problem of access, so correct the access and leave the folder where it is.

If it cannot be put back: move the files you need elsewhere, remove the project, and add that folder as an existing folder.

### What managed folders do not have yet

- NightAgent cannot make projects where prompts run on another machine through `nightagent-ssh`, as in the Docker image. **A new empty folder** is then not offered, and the API answers 422.
- A managed project is not cloned.
- The projects folder is not checked for free space yet: `projects.min_free_gb` will refuse only clones.

## Temporary projects

A temporary project has a number of days, from 1 to 365. Only a project whose folder NightAgent made can be temporary. Choose it in **New project** or **Edit**, or send `temporary` with [the API](API.md#projects).

After the days are over and a whole warning has passed, the folder moves to [the trash](#the-trash). Once `projects.trash_days` have passed there, its files are [deleted for good](#the-trash).

**How the days count.** They begin again with each activity: the project was made or changed, a step in it started or ended, or a file, folder or link in `work/`, in `context/` or beside them changed. A rename and a deletion count too, because they change the time of the folder. NightAgent takes the latest of these times and adds the days: that is the end of the project.

**Once an hour** the service looks at its temporary projects, and for the first time as soon as the queue and the schedules have loaded. `nightagent run-now` does not look at them. The files are measured once a day, so a change of a file can take a day to show. A measurement follows no link and changes nothing. It may take 60 seconds for each project. Before a warning begins the files are measured once more, so that a change since the last measurement counts.

**The warning** begins `projects.warn_days` (2) before the end, and Activity shows `project.expiring` once for it. An activity ends it. With as many days as `projects.warn_days`, or fewer, the project is in its warning from the start, and each activity begins a new one. So give a project that is used often more days than that.

**A whole warning always comes first.** A project goes to the trash at the end of its days, but never before `projects.warn_days` have passed since the warning began. Only time in which you could see the warning counts: when NightAgent did not look for more than two hours, for example because it was off, the earliest end moves by that time. After a longer stop, and in some other cases, the warning begins again, with a new event:

- there was an activity since it began, and the project is still close to its end;
- `projects.warn_days` was made shorter;
- NightAgent did not look for more than a day, because it was off or because the queue or the schedules could not be read;
- the clock of the machine jumped ahead by more than a day, or went back by more than an hour.

**What holds a project.** The project then says why, and what to do:

- **A time more than a day ahead**, of a file or of the project itself. It proves nothing, so the days are not counted and there is no warning. Correct the clock of the machine, or the time of the file. When the clock was wrong during a change or a run, then also save a change of the project, or run a prompt in it, so that it gets the right time. A time up to a day ahead counts as now.
- **A measurement that failed.** The last size that is known stays, and no new warning begins. A warning that stands goes on. NightAgent tries again a day later, or an hour later when [the time is over](#when-the-time-is-over). The event `project.measure_failed` comes at most once a day and has the reason:
  - `time`: it took more than 60 seconds, or an earlier look at the folder still hangs. Check that the disk answers, or move files that the project does not need out of it.
  - `replaced`: the folder is gone, or it is not the one that NightAgent made. Bring the right folder back, as for [a step that says `replaced`](#when-a-step-says-replaced).
  - `unreadable`: anything else, such as a folder that NightAgent may not open. The event has the error.
- **No look for more than two days.** The service does not look at its projects while the queue or the schedules could not be loaded. No new warning begins. Look in the [service log](OPERATIONS.md) for the error, correct it, and restart NightAgent.

### When the time is over

The time of a project is over when its days have ended and a whole warning has passed. From then on, once an hour, the service looks for everything that would keep the folder where it is, and when nothing does, [moves it to the trash](#the-trash). The look changes nothing in the projects folder. It measures the files too, so an activity that it finds ends the warning.

Each reason is a sentence in `status.held`, which the page of the project shows, and has one event `project.held`. The event comes again when the reason went away and came back, and for each reason when the time of the project is over anew, for example after an activity. It has the cause that was found first: when a reason stays and only its cause changes, there is no new event. After you correct something, the next look can take an hour. When nothing keeps the project, it moves to the trash.

| `why` in `project.held` | What keeps the project                                                                                                                                                                                  | What you can do                                                                                                                           |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| `mark`                  | The projects folder cannot be used, a folder that it must be separate from (such as that of a source) does not answer, or its hidden file `.nightagent-projects` is missing or is that of another list. | Check that the disk is mounted and that `folders.projects` names the right folder. If you moved the folder, move the hidden file with it. |
| `replaced`              | The folder is gone, is not the one that NightAgent made, or is not in the projects folder of the settings.                                                                                              | Bring the right folder back, as for [a step that says `replaced`](#when-a-step-says-replaced).                                            |
| `unreadable`            | Something in the folder, or the list of mounted disks, could not be read.                                                                                                                               | Read `problem` in the event, and correct the permissions or the disk.                                                                     |
| `time`                  | The look took more than 60 seconds, or an earlier one still hangs.                                                                                                                                      | Check that the disk answers, or move files that the project does not need out of it.                                                      |
| `mounted`               | Another disk or folder is mounted in the folder.                                                                                                                                                        | Unmount it.                                                                                                                               |
| `git`                   | There is a git repository in the folder, at any depth.                                                                                                                                                  | Nothing for now, see below.                                                                                                               |
| `in_use`                | An unfinished run, a prompt in the Queue or a schedule uses the project, also a schedule that is off.                                                                                                   | Wait until the run ends. Choose another project for the prompts and schedules.                                                            |
| `unknown`               | NightAgent cannot know whether something uses the project, for example because a schedule cannot be read.                                                                                               | Read `problem` in the event and correct it.                                                                                               |
| `busy`                  | A download, a push or a clone works in the folder. No release has one yet.                                                                                                                              | Wait until it has ended.                                                                                                                  |
| `changed`               | The folder was moved to the trash and then looked different there, so it went back. Something wrote in it while it moved, or something was swapped in.                                                  | Look at what works in the folder. The next look tries the move again, unless a file is newer now: then the days start again.              |
| `not_moved`             | The move could not begin or did not happen, for example because `.trash` cannot be made.                                                                                                                | Check the permissions of the projects folder. The next look tries again.                                                                  |
| `touched`               | A file in the folder in the trash changed while the project was there, after the look at the move.                                                                                                      | Nothing is deleted by itself. Restore the project to keep the files, or remove it from the list and delete the folder yourself.          |
| `not_deleted`           | NightAgent could not delete everything in the folder in the trash. A part of the files may be gone.                                                                                                     | Activity has the error. Correct it, for example the permissions. NightAgent tries again each hour.                                        |
| `name_taken`            | The folder could not go back after a look that differed, because something has its old name. It stays in the trash and waits for your decision.                                                         | See [Needs your decision](#the-trash): the folder stays in the trash.                                                                     |

**A project with a git repository always stays for now.** NightAgent cannot check yet whether all work in it was pushed. If you do not need the project any more, save what you need, remove the project and delete the folder yourself.

When you choose that the project stays, its warning, its size and these reasons are forgotten.

## The trash

A temporary project goes to the trash when its time is over, a whole warning has passed and the look of [the last section](#when-the-time-is-over) finds nothing that keeps it. The folder `<projects folder>/<id>` moves, whole, to `<projects folder>/.trash/<id>-<random>`, and the project is `trashed`. A folder in the trash stays there for `projects.trash_days`, and is then [deleted for good](#the-deletion). `delete_at` in the status of the project is the earliest time for that.

**What is checked.** Before the move everything of [the reasons above](#when-the-time-is-over) is checked, and again at the last moment, just before the list is saved. After the move the folder is looked at again, in its new place. When anything differs from the look before, for example a file that changed while it moved, the folder goes back at once and the project says `changed`. `.trash` is never removed by NightAgent.

**Needs your decision.** When the folder must go back and something has its old name, it stays in the trash and is never deleted by itself. The project says `name_taken` with both paths. To decide, move away what has the old name and restore the project, or remove the project from the list and do with the folder what you like.

### The deletion

**When.** Once an hour the service looks at the projects in the trash. A project is deleted when it has been there for `projects.trash_days` days in which the service ran and looked. Time in which it did not look does not count when it is more than two hours, so a stop of a month moves `delete_at` by a month. A jump of the clock, or a shorter `projects.trash_days`, never makes a deletion come at once. `nightagent run-now` deletes nothing, and neither does a service that has not loaded its queue and schedules, or whose state is faulted.

**What is checked before.** The same as for [the move to the trash](#when-the-time-is-over): the projects folder and its mark, the folder itself and what is mounted in it, whether anything uses the project, and a walk over the files. The walk must find the folder as it was when it moved. At the last moment, in the same step that saves the list as `deleting`, NightAgent asks again whether the days are over, whether anything uses the project and whether you restored it. A file that is written after the look began stops the deletion.

**What holds it.** The project stays in the trash and says why in `status.held`, with the event `project.held` once for each reason. The reasons are the words of [the table above](#when-the-time-is-over) that fit a folder in the trash (`mark`, `replaced`, `unreadable`, `time`, `mounted`, `in_use`, `unknown`), and two more: `touched` (a file changed in the trash) and `not_deleted` (the deletion failed in the middle). The look comes again each hour, so after you correct something the deletion goes on by itself. A folder that needs a decision (`name_taken`, `touched`) is never deleted by itself: restore the project to keep the files, or remove it from the list and delete the folder yourself.

**How.** The list is saved as `deleting` first. From then on there is no way back, and Restore is refused. NightAgent removes the files one by one, inside the folder only. A link is removed and never followed, so what it points to stays. A folder on another disk stops the deletion, and so does a file that is newer than the start, because then someone works in it. The hidden token file and the folder `work` go last. Then the empty box is removed and the project is `removed`.

**Deleted for good.** The files cannot be brought back. What stays: the history of the project, its answers and reports, and a small record in the project (`deleted`) with the ID, the name, when it was deleted, how big it was (bytes and files), why, and its last activity. The event `project.deleted` is written once. A folder in the trash still uses its disk space until the deletion ends, so a project that is held there keeps its space until you decide.

**After a crash in the middle.** The project is `deleting`, and the next hourly look goes on with what is left, as long as the token shows that the folder is NightAgent's own. A part of the files may be gone by then, and Restore is refused with 409 `not_ready`. If an error stops it, the project says `not_deleted` and the look tries again.

**What is never deleted.** The folder `.trash` itself, and the folder of a project that you removed from the list while it was in the trash. Delete them yourself when you do not need them.

**Keep.** For an active temporary project, Keep makes it a project that stays: the end is gone and the days do not count any more. A project without an end answers at once and nothing changes.

**Restore.** Until the deletion begins, a trashed project comes back to its old place, with its old name, and is active. The days start again, from now. A restore never goes onto something: when the old name is taken, or the folder in the trash is not the one NightAgent moved, it answers 409 and nothing moves.

**Move it yourself.** `DELETE` with `{"files":"trash"}` moves a project of NightAgent's making to the trash at once, with the same checks and with the same `project.trashed` event. It is then `trashed` and not `removed`. A trashed project can be removed from the list; its folder stays in `.trash` and is never deleted by NightAgent.

**After a crash.** The list is saved as `trashing` before the folder moves, and only after a successful sync of the folders it is saved as `trashed`. The first hourly look after the next start, which waits until the queue and the schedules have loaded, sees where the folder is and ends the move, or takes it back. A restore that was cut short is ended the same way. Nothing begins before the gate of `projectsMayMove` is open, so `nightagent run-now` never moves a folder.

**Prompts that name a trashed project** are refused, as for a removed one. A prompt with a `workdir` that is a full path into the folder and does not name the project is not seen as a user of the project: the program that works there goes on in the moved folder. Nothing is lost, and the folder is compared again before anything is deleted.

**A schedule edited by hand** is read again when the move begins, so a schedule that now names the project keeps it where it is.

**The page has no Trash tab and no Keep button yet.** Keep, Restore and the list of the trash are API only for now: `GET /api/projects?state=trashed`. To restore:

```sh
tag=$(curl -s -o /dev/null -D - "$URL/api/projects/scratch" | tr -d '\r' | awk -F': ' 'tolower($1)=="etag"{print $2}')
curl -X POST "$URL/api/projects/scratch/restore" -H "If-Match: $tag" -H 'Content-Type: application/json' -d '{}'
```

## Git

A project does not need Git, and NightAgent does not run the git program for it. When the folder of a project has a `.git` folder, the `status` of the project in the API names the branch that is checked out, as `status.branch`. It is left out for a detached HEAD, and for a folder that is a worktree. The page of the project shows it as "On branch <name>". See [the API](API.md#projects).

## Download

Not in this release.

## Grill step

The grill step will ask about 5 to 12 ranked questions before a prompt is stored or sent, and put the answers on top of the prompt. Nothing asks questions or writes answers yet. This release only gives it what it will read.

The brief is `GET /api/projects/{id}/brief`: the description of the project, the texts of its context folder, the names in its folder and its README, its latest steps and its past answers, with secrets hidden. See [the brief of a project](API.md#the-brief-of-a-project) for the limits.

`decisions` says how much the step may assume. `strict` asks about everything that is not certain. `normal` asks what changes the result. `loose` asks only what cannot be undone.

### Past answers

The answers are kept in `results/.projects/answers/<id>.jsonl`, apart from the prompt copies, which go after `history.keep_days`. A line is one JSON object:

```text
{"question":"Which database?","answer":"PostgreSQL","by":"you","run":"2027-01-02_1700","at":"2027-01-02T03:04:05Z"}
```

`by` is `you` when you typed or picked the answer, `default` when the suggestion was left as it was, and `decided` for "decide for me". `run` is `""` when the prompt was only stored. A key that is not listed is ignored, because a later release may add one.

The reader takes the last 1 MiB of the file and gives the newest answers first. A bad line is skipped and counted in `answers_skipped`, and never stops the read. A line is bad when it is not one JSON object, has a value of the wrong type, has an empty or blank `question` or `answer`, has a `by` that is not one of the three, has no `at`, is not UTF-8 or is longer than 64 KiB. An empty line is passed over and not counted. The last line may lack its newline. A file that is a link or not a regular file, or that cannot be read, is an error. A missing file is no answers, and nothing makes it. The file stays when the project is removed.
