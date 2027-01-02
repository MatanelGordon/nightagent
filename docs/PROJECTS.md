# Projects

A project is a named folder of the machine that NightAgent runs on, such as **Shop site** for `/srv/shop`. This page says what projects do in this release. The HTTP calls are in the [API](API.md#projects).

No prompt can name a project yet. A prompt still works in `harness.workdir`, or in the `workdir` of its front matter. So for now a project is a list of folders that NightAgent knows and shows.

## Folders

Any folder that exists can be a project: a hidden one too, and one that you reach through a link (NightAgent stores where the link leads). Refused are the whole disk and a folder that NightAgent uses itself, is inside one of its own folders or contains one. Two projects cannot have the same folder; a folder inside the folder of another project is allowed with a warning.

Add a project in **Settings › Projects**, or with `POST /api/projects`. Remove it there, or with `DELETE /api/projects/{id}`. Change one with `PUT /api/projects/{id}`, or on the page of the project: open its name in the list and choose **Edit**. A change replaces the name, the path, the description and the other properties that can be edited. A folder that is gone can still be renamed, because a path that you do not change is not looked at.

Adding, changing or removing a project never creates, changes or deletes a folder or a file in it. Only the folder picker of **Choose…** can make a new, empty folder, when you ask it to. Removing a project leaves the folder as it is, and the ID of a removed project is never used again.

## Choosing a project

Not in this release.

## Defaults

The defaults of a project (`model`, `timeout`, `max_retries` and `extra_args`) can be set with the API and on the page of the project (**Edit**), and are stored. They change nothing yet.

## One at a time

`one_at_a_time` can be set with the API and on the page of the project (**Edit**), and is stored. It changes nothing yet.

## History

Not in this release.

## Managed folders

NightAgent does not make a project folder yet. This release has the settings and the rules only: `folders.projects` and the five `projects.*` limits, none of which has an effect yet. The rules of the folder, its mark `.nightagent-projects` and how to move it are in [The projects folder](CONFIG.md#the-projects-folder). `projects.json` may hold a `managed_root_id` once a managed project exists; no release writes it yet.

## Temporary projects

Not in this release.

## Trash

Not in this release.

## Git

A project does not need Git, and NightAgent does not run the git program for it. When the folder of a project has a `.git` folder, the `status` of the project in the API names the branch that is checked out, as `status.branch`. It is left out for a detached HEAD, and for a folder that is a worktree. The page of the project shows it as "On branch <name>". See [the API](API.md#projects).

## Download

Not in this release.

## Grill step

Not in this release.
