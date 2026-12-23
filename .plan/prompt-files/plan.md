# Plan: prompt-files

**Status:** approved (2026-12-23; Q1 and Q2 marked REVISIT for the owner)
**Created:** 2026-12-23   **Base branch:** `main` after `feat/scheduling` has merged (see [Build order](#build-order))
**Delivery:** one pull request, `feat/prompt-files`, holding the whole feature (the owner prefers one pull request per whole feature). Two work packages build it on that branch, one after the other.
**Review for the owner:** [review.md](review.md)
**Fits with:** `../scheduling/plan.md` (approved): files ride with each queue entry in `results/.queue/<id>/files/`, the slot that plan reserves. History and sources plans: see [Amendments needed in other plans](#amendments-needed-in-other-plans).

## Goal

The owner asked for "a context folder: a place to put extra files. This can be very important when you don't want a md file too big, or to bring some outside data files that are not md but still valuable."

Today a prompt is one Markdown file; folders in the inbox are ignored, and the agent is told nothing about any other file. After this plan:

- **Per-prompt files.** A folder named after the prompt's stem plus `.files`, beside it (`inbox/fix-login.md` + `inbox/fix-login.files/`), travels with the prompt: scheduling copies it byte for byte into the queue entry with the prompt, the run archives it beside the prompt, history keeps it, Schedule again and Put back reuse it, and `history.keep_days` removes it with the prompt's copy.
- **Shared context.** A folder `context/` in the share (`folders.context`) is readable by every prompt, read live, never copied.
- The agent is told where both are: `NIGHTAGENT_FILES_DIR` and `NIGHTAGENT_CONTEXT_DIR`, the placeholders `{files}` and `{context}`, and a short note before the prompt when the prompt uses neither placeholder. A harness that limits file access gets one flag per folder once `harness.dir_args` is set (such as Claude Code's `--add-dir`); unset, NightAgent passes none.
- Limits on size, file count and depth, with a clear refusal and the event `prompt.files_refused`. No path traversal and no symbolic link is ever followed.

**Success signal**
- `inbox/report.md` + `inbox/report.files/data.csv` (and a nested `img/a.png`) scheduled with `POST /api/queue` answers 201 with `files: {"count":2,…}`. The run's step has the same manifest, `archive/<run>/.files/report.md/` holds both files byte for byte (`cmp`), and the fake harness sees `NIGHTAGENT_FILES_DIR` naming that folder and `{files}` filled in its prompt (`TestPromptFilesEndToEnd`).
- Editing `inbox/report.files/data.csv` after scheduling changes nothing in the run.
- A folder with a symbolic link, or over `files.max_mb`, is refused with 422 `invalid_files` naming the path and the reason, and `prompt.files_refused` is in the log; at a by-name start the same prompt refuses the start with `run.not_started` reason `invalid_prompt`, as any invalid prompt does today.
- With `context/notes.md` in the share, every step's environment has `NIGHTAGENT_CONTEXT_DIR` naming the context folder, its note names it when the prompt uses neither placeholder, and with `harness.dir_args: ["--add-dir", "{dir}"]` the command has `--add-dir <context folder>`, and without that setting no flag (`TestPromptFilesHarness`). With an empty `context/`, no step has the variable, the note line or a flag (`TestPromptContext/empty`).
- Schedule again of a kept step and Put back of it carry the same files (`TestPromptFilesHistory`); with `history.keep_days: 1` the files go with the prompt's copy.
- `make test` passes in a Codespace after each work package, and "Unit tests" is green on the pull request's exact head before it merges.

## Out of scope

- Any UI code; the Svelte plan absorbs [UI requirements](#ui-requirements-for-the-svelte-plan).
- Copying files to the remote machine of `nightagent-ssh` (Q4). Over SSH the paths name folders on the NightAgent machine; `docs/DOCKER.md` says so.
- S3 and other sources: the sources plan implements this plan's `promptFilesStore` for its kinds (Amendments). This plan delivers the inbox (`folders.inbox`).
- Files for recurring prompts (`folders.scheduled/<id>/`).
- A size limit on the shared context folder (it is never copied).
- Uploads through `multipart/form-data` (see Approach).
- Release zips (`release/`) and `docs/MIGRATION.md`.

## Background

Read at `feat/history` `643adaf` with H1's work in progress, and against the approved scheduling plan (`../scheduling/plan.md`), which this plan builds on.

**Seams in the code today**
- `prompts.go:scanPrompts` reads the inbox with `os.ReadDir` and skips non-regular entries, so every folder in the inbox, `inbox/report.files/` too, is ignored today and costs no extra system call to notice.
- `engine_start.go:writeRun` writes each prompt's bytes into a `.snapshot-*` folder under `folders.archive`, then renames it to `archive/<run>/` and writes `run.json` (the commit point). `archive/<run>/` holds files named after steps (`safeName`, no leading dot).
- `engine_start.go:clearInbox` removes a by-name original in `move` mode only while its bytes are unchanged.
- `runner_attempt.go:attempt` runs outside `e.mu`: it reads the archived prompt (`archivedPrompt`), sets `stepEnv(s, j)` (`harnessenv.go`: `NIGHTAGENT_RUN_ID`, `NIGHTAGENT_STEP`, `NIGHTAGENT_RESULTS_DIR`), and the working folder (`stepWorkdir`).
- `harness.go:commandArgs` fills `{prompt}`, `{night_note}`, `{session_id}`, replaces the body with `harness.continue_prompt` for a saved session, and fills `{branch}` in body and note (`withBranch`: text unchanged when there is no branch). Extra flags go in at the `{extra_args}` slot (`harnessTemplate`). Presets (`harnessPresets`) are matched to `docs/CONFIG.md` by `TestHarnessPresetsMatchDocs`.
- `docs/DECISIONS.md` line 10: "The harness is a command, not a plugin … nothing in the configuration is specific to a product. … Presets only fill in the command." So any per-harness flag must be a setting that presets fill.
- History (`.plan/history/plan.md`): `archive/<run>/` is history; H2's sweep removes the whole folder after `history.keep_days` with `os.RemoveAll`, so anything inside it goes with it. H4 writes through `enqueuePrompt(ctx, sourceID, name, raw)` (binding decision X1), which never replaces a file and links a synced temporary file to its name.
- Scheduling (`../scheduling/plan.md`): `POST /api/queue` reads a waiting file outside `e.mu` and stages it in `results/.queue/.staging-*`, then commits under `e.mu`; `queuePrompts` turns entries into prompts at the start; `queueTake` removes taken entries after the run's commit; `prompt.Preamble` is put before the body of a new session by `commandArgs`.
- `server.go:route` refuses non-GET requests without `Content-Type: application/json` (415) and with `Sec-Fetch-Site: cross-site` (403). That is the cross-site defence: JSON is not a CORS-safelisted type, so another site's page cannot send it without a preflight NightAgent never answers.

**Harness flags, checked 2026-12-23**
- Claude Code: `--add-dir` "Add additional working directories for Claude to read and edit files … Validates that each path exists as a directory" (code.claude.com/docs/en/cli-reference). So it is passed only for folders that exist.
- Copilot CLI: `--add-dir` adds a directory to the allowed paths, repeatable (docs.github.com, Copilot CLI command reference).
- Codex: `--add-dir` grants **write** access (developers.openai.com/codex/cli/reference); its sandbox does not limit reads. So its preset adds nothing.

**Test baseline:** `make test` passes on `main`; in a Codespace it takes about 2 minutes. CI's "Unit tests" runs `make test` and `make test-race TESTS="TestEventLog TestStepLog"`. Not re-run on this Mac.

## Approach

1. **A prompt's files are the folder `<stem>.files` beside it.** `report.md` owns `report.files/` in the same folder. No setting, no front matter; every other folder stays ignored as today, `report/` too.
2. **Files ride with the bytes.** Wherever the scheduling plan copies a prompt's bytes, its folder is copied in the same step and under the same commit: waiting file → queue entry (`results/.queue/<id>/files/`), queue entry → archive (`archive/<run>/.files/<step name>/`), kept copy → new entry, kept copy → waiting file. The `.files` folder starts with a dot, so it can never clash with a step name, and H2's sweep removes it with the run's copies.
3. **Copies are checked once, on the way in.** One walker (`filesWalk`) enforces the limits, refuses links and special files, hashes as it copies and returns a manifest `{count, bytes, digest}`. Later steps link or copy a tree already known to be clean.
4. **The harness is told, not configured per product.** Two environment variables and two placeholders work for every harness. A note before the prompt (`templates/files.txt`) tells the agent when the prompt does not use a placeholder. `harness.dir_args` is a generic list (`["--add-dir", "{dir}"]` in the Claude Code and Copilot presets), so DECISIONS line 10 holds.
5. **Uploads stay JSON-safe.** The Add dialog saves a dropped prompt and its files as a waiting prompt (`PUT /api/prompts/{name}`, then one `PUT /api/prompts/{name}/files/{path}` per file with `Content-Type: application/octet-stream`), then schedules it from there. `application/octet-stream` is not a CORS-safelisted type either, so the cross-site defence holds. Rejected: `multipart/form-data`, which any other site's form can send.

Rejected:
- Hard links from the inbox into the archive: an editor that writes in place would change the archived copy.
- Copying the shared context into each run: it is meant for large reference data, and the owner asked for it to be read live.
- Pointing the harness at the queue store: an entry leaves the queue when the run takes it.
- Front matter `files: ./data/`: a second way to say the same thing, and a path that could point anywhere.

## Architecture

### Where files live

| Where | What | Written by | Removed by |
|---|---|---|---|
| `inbox/<stem>.files/**` | waiting files of `inbox/<stem>.md` | the operator, the share, `PUT /api/prompts/{name}/files/…`, Put back | the operator; `DELETE …/files…`; a by-name `move` start; deleting or renaming the prompt carries it |
| `results/.queue/<id>/files/**` | the entry's copy; files 0440, folders 0750 | scheduling (stage, then commit) | the start that takes the entry, or `DELETE /api/queue/{id}` |
| `archive/<run>/.files/<step name>/**` | the run's copy; files 0440, folders 0750 | `writeRun` | H2's sweep with `archive/<run>/` |
| `context/**` (`folders.context`) | shared reference files, read live | the operator | the operator |
| `queue.json` entry `files`, `run.json` step `files` | `{"count":2,"bytes":91342,"digest":"<sha256 hex>"}`; omitted without files | scheduling, `writeRun` | — |

The digest is the SHA-256 of the lines `<path>\t<size>\t<sha256 of content>\n`, sorted by path (bytes, `/` separators). Two folders with the same files have the same digest.

### Rules of the walk (`filesWalk`)

- Only regular files and folders, found with `os.Lstat` (`filepath.WalkDir` does not follow links). A symbolic link anywhere, or a FIFO, device or socket, refuses the whole folder (`why`: `link` or `special`). The prompt's folder itself must be a real folder, not a link.
- Each path below the folder: every segment non-empty, not `.` or `..`, valid UTF-8, no NUL or `\`; at most `filesMaxDepth` = 16 levels and `filesMaxPath` = 1024 bytes (`bad_name`, `too_deep`). Names starting with a dot are copied.
- At most `files.max_count` files (default 1000) and `files.max_mb` MiB in all (default 64) (`too_many`, `too_large`). The walk stops at the first file past a limit, so a huge folder costs at most the limit to find out.
- A file that changes size while it is copied refuses the folder (`unreadable`); the copy is staged, so nothing half-written is ever committed.
- An empty folder is no files (no manifest, no `.files` folder).

A refusal is `*filesError{Why, Path, Limit}`. Scheduling answers 422 `invalid_files` with `fields{"files": "<path>: <why>"}`; a by-name start makes it the prompt's issue (`"<file>: its files are 70 MiB, more than files.max_mb (64)"`), which refuses the start as any invalid prompt does today. Both record `prompt.files_refused`.

### Copies, step by step

- **Schedule a waiting file** (`POST /api/queue` with `file`, outside `e.mu`): `filesWalk(inbox/<stem>.files, limits)` copies into the same `.staging-*` folder as the prompt, as `files/`; the manifest goes on the entry. The commit is the scheduling plan's: one rename and `queue.json`.
- **Upload** (`content`): no files. The UI saves dropped files as a waiting prompt first.
- **Schedule again** (`history`, `history_steps`): copies `archive/<run>/.files/<step>/` (never links: the archive is the original record).
- **Import** (`queueFromNames`): each prompt with a folder is walked into its entry's staging folder, as scheduling a waiting file does.
- **By name** (`snapshotInbox` step 2, under `e.mu`, before `createRun`): for each by-name prompt, the folder `<stem of File>.files` (not of `Name`, which a clash may have renamed to `-2`) is walked with `filesWalk` into `archive/.files-staging-<random>/<name>/`, bounded by the limits (64 MiB by default). A `*filesError` becomes the prompt's issue, so the start is refused with `invalid_prompt` as any invalid prompt is (never through `writeRun`, whose errors are all `Reason: "error"`, `engine_start.go:211`); `FilesDir` is set to the clean copy. The staging folder is removed after `createRun`, committed or not, and a leftover (dot name, skipped by `recover`) is removed at the next start.
- **Take** (`writeRun`): for every prompt with a `FilesDir` (a queue entry's `results/.queue/<id>/files/`, or a by-name prompt's staged copy), `filesLink` makes `.snapshot-*/.files/<name>/` from it (both are NightAgent's and go away after the commit), falling back to a copy when linking fails (another file system). `writeRun` never walks a source folder. Then the archive rename and `run.json` as today; `step.Files` holds the manifest.
- **By-name `move` clear** (`clearInbox`): after the commit, for a prompt with files, the folder is walked again; if its manifest differs, prompt and folder both stay (`prompt.kept`, `why: "changed"`). Otherwise the folder is renamed to `.nightagent-removing-<stem>-<random>`, the prompt is removed as today (byte-equal check), then the renamed folder is removed. If the prompt cannot be removed, the folder is renamed back. A dot folder left by a crash is removed at the next start.
- **Put back** (H4, `enqueuePrompt`): the folder first, then the prompt (the prompt is the commit point): copy the archived files into `inbox/.nightagent-enqueue-<random>/` outside any lock, then under `e.mu` check with `Lstat` that `inbox/<stem>.files` does not exist (`fs.ErrExist` otherwise; `rename(2)` would replace an empty folder) and rename it there, then link the prompt as today; if the prompt's name is taken, remove the folder it made, under `e.mu`.
- **Who may change an inbox folder.** Every change of where a waiting prompt's folder or its files are (create, rename into place, move with the prompt, remove, `move` clear, Put back's rename) happens under `e.mu`; file bytes are written to `inbox/.nightagent-upload-<random>` temporary files outside it first. So a file upload racing a rename, a delete, a `move` clear or a Put back is ordered by `e.mu`, and the loser gets 404 or 409. `enqueueMu` keeps its role from binding decision X1 (ordering puts of prompts) and is always taken before `e.mu`, never inside it.
- **Waiting prompt rename and delete** (`server_prompts.go`): a rename moves `<old stem>.files/` to `<new stem>.files/` (refused with 409 when the target folder exists); a delete removes the folder after the prompt.

### Telling the agent

For each attempt, `attempt` (outside the lock) sets on the prompt:
- `FilesPath`: the absolute `archive/<run>/.files/<step>/` when `step.Files` is set and the folder exists;
- `ContextPath`: the absolute context folder when it is a folder (Lstat, no link) that holds at least one entry whose name does not begin with a dot (one `ReadDir`, outside the lock).

Then:
- **Environment** (`stepEnv`): `NIGHTAGENT_FILES_DIR` and `NIGHTAGENT_CONTEXT_DIR`, each only when set.
- **Placeholders**: `{files}` and `{context}` in the prompt, the night note and the continue prompt, filled like `{branch}`; without a value the text stays as it is.
- **Note** (`harness.files_note`, default `templates/files.txt`): when the step has a value for either and its prompt contains neither placeholder, the note goes into `prompt.Preamble`, before the join note. A line of the template whose placeholder has no value is left out. Empty setting: no note. Default text:

  ```text
  Files for this prompt are in {files}. Read what you need. They are a copy: do not change them.
  Shared reference files for every prompt are in {context}.
  ```
- **Flags** (`harness.dir_args`, Q2): repeated once per folder that has a value, `{dir}` replaced, and passed to `harnessTemplate` with the prompt's extra flags, so they land at `{extra_args}`, else at the end (Copilot's command has no slot). Presets: Claude Code and Copilot `["--add-dir", "{dir}"]`; Codex and Pi `[]`. `defaults()` gives `[]` for every command, so no configuration gets a flag it did not set, and `loadSettings` has no rule for it. "Fill in a harness" writes the preset's value into the form, and `nightagent.example.yaml` shows Claude Code's value as a comment, as it shows the flag that skips permission checks. `validateHarness`: a non-empty list needs `{dir}` in one item and no `{extra_args}`.

### Shared context

- `folders.context`, default `context` (relative to the share, or absolute); empty: no context folder.
- `newEngine` and every settings save create it when missing (0750). A failure, or a path that is not a folder, records `prompt.context_unavailable` once per service start and once after each settings save that changes `folders.context`, and never stops the service.
- `validate`: when `folders.context` is set in the file or the environment, it must be apart from `inbox`, `archive`, `results`, `responses` and `scheduled` (neither inside the other, as `checkScheduledFolder` does), error `folders.context must be separate from folders.<key>`. The default `context` is not validated that way, so an upgraded configuration (for example one whose inbox is the share itself) still loads: when the default would fall inside one of those folders, `contextFolder` gives `""` and `prepareContext` records `prompt.context_unavailable` naming the folder it overlaps.
- It is read live: Schedule again uses what it holds now. `docs/CONFIG.md` says so.

### Contracts (phase 1 fixes these)

```go
// prompt_files.go
type filesManifest struct {
	Count  int    `json:"count"`
	Bytes  int64  `json:"bytes"`
	Digest string `json:"digest"`
}
type filesLimits struct{ MaxCount int; MaxBytes int64 }
type filesError struct{ Why, Path string; Limit int64 } // why: too_large, too_many, too_deep, bad_name, link, special, unreadable
func (e *filesError) Error() string
const filesMaxDepth, filesMaxPath = 16, 1024
func limitsOf(s *settings) filesLimits
func promptStem(name string) string // outputName(name, "")
// filesWalk copies the tree at from into to (which must not exist), file modes 0440 and folders 0750,
// and returns its manifest. from == nothing or an empty folder: nil manifest, to not created.
func filesWalk(from, to string, lim filesLimits) (*filesManifest, error)
// filesLink makes to a tree of hard links to from, copying a file when a link fails.
func filesLink(from, to string) error
func filesList(root string, lim filesLimits) ([]fileItem, *filesManifest, error) // read only, for the API
type fileItem struct{ Path string `json:"path"`; Bytes int64 `json:"bytes"` }
// promptFilesStore is how a source keeps waiting files. The inbox implements it (folderFiles);
// the sources plan's kinds implement it too.
type promptFilesStore interface {
	HasFiles(name string) bool                                            // from the listing; no I/O beyond it
	ListFiles(ctx context.Context, name string) ([]fileItem, error)
	CopyFiles(ctx context.Context, name, to string, lim filesLimits) (*filesManifest, error)
	PutFile(ctx context.Context, name, path string, r io.Reader, max int64) error
	RemoveFiles(ctx context.Context, name, path string) error             // path "" removes the folder
	MoveFiles(ctx context.Context, from, to string) error                 // with a prompt rename
}
func inboxFiles(s *settings) promptFilesStore
// filesResolve joins rel to root, checking root and every segment with Lstat; *filesError{Why: "bad_name" or "link"} otherwise.
func filesResolve(root, rel string) (string, error)

// prompt_files_api.go (p2; p1 leaves a stub answering 501)
// filesAPI serves the files routes. kind is "prompt" (parts = [name, "files", path…]), "queue" ([id, "files", path…])
// or "history" ([run, step, "files", path…]). The caller does not hold e.mu. Only "prompt" accepts PUT and DELETE.
func (e *engine) filesAPI(w http.ResponseWriter, r *http.Request, kind string, parts []string)

// prompt_context.go
func contextFolder(s *settings) string // absolute, or "" when folders.context is empty
func filesFolder(name string) string   // promptStem(name) + ".files"
func (e *engine) prepareContext()      // newEngine and after a settings save

// prompts.go, prompt gains:
Files       *filesManifest `json:"files,omitempty"` // in a list: set from the folder; nil without
FilesDir    string         `json:"-"`               // local folder to take the files from at writeRun
FilesPath   string         `json:"-"`               // the archived folder for this attempt
ContextPath string         `json:"-"`
HasFiles    bool           `json:"has_files,omitempty"` // in /api/prompts: a folder exists, not walked

// engine.go, step gains:
Files *filesManifest `json:"files,omitempty"`

// queue.go, queueEntry gains (scheduling's type):
Files *filesManifest `json:"files,omitempty"`

// prompt_enqueue.go: the contract of binding decision X1 gains files, a local folder to copy beside
// the prompt ("" = none). Errors as before; a taken folder is fs.ErrExist.
func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte, files string) error

// harnessenv.go
func stepEnv(s *settings, j job, files, context string) []string
```

### HTTP API

| Method and path | What |
|---|---|
| GET /api/prompts | Each item gains `has_files`. Unchanged otherwise (polled, under `e.mu`, no walk). |
| GET /api/queue/waiting | Each item gains `files: {count, bytes}` from a stat-only walk (`filesList`: `Lstat`, no reading or hashing), bounded by `files.max_count` + 1 entries, outside `e.mu`; `files_issue` when the walk would refuse it. |
| GET /api/prompts/{name}/files | `{items:[{path, bytes}], count, bytes, issue}`. |
| GET /api/prompts/{name}/files/{path…} | One file, `application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`. |
| PUT /api/prompts/{name}/files/{path…} | `Content-Type: application/octet-stream`, the file's bytes, read outside `e.mu` into `inbox/.nightagent-upload-<random>` (at most `files.max_mb`); then under `e.mu` the target is resolved with `filesResolve`, missing folders are made (0750), and the temporary file is renamed into place, replacing a file of that name. 413 over `files.max_mb`; 422 `invalid_files` when the folder would pass a limit; 404 when the prompt does not exist. `prompt.files_changed`. |
| DELETE /api/prompts/{name}/files/{path…} | Send `{}`. One file; without a path, the whole folder. `prompt.files_changed`. |
| GET /api/queue/{id}/files, …/files/{path…} | The entry's files, read only, as above. |
| GET /api/history/{run}/{step}/files, …/files/{path…} | The kept files, read only; 410 after `history.keep_days`, as the prompt. |
| POST /api/queue | Unchanged body. The entry gains `files`; 422 `invalid_files`. |
| GET /api/history/{run}/{step} | Gains `files`. |

`server.go:route` accepts `application/octet-stream` only for `PUT /api/prompts/{name}/files/…`; every other non-GET request still needs JSON.

**Every files route resolves its path with `filesResolve(root, rel)`**: the root (`inbox/<stem>.files`, `results/.queue/<id>/files`, `archive/<run>/.files/<step>`) and then each segment below it are checked with `Lstat`; a symbolic link or a non-folder on the way is 400 `invalid_path`, as are `..`, `.`, empty segments, `\`, NUL and a leading `/`, after one URL decoding (so `%2e%2e` is `..`). GET, PUT and DELETE all go through it, so `DELETE …/files/lnk/x` with `lnk -> /` removes nothing outside the folder. DELETE removes with `os.Remove` per entry after resolving, never `os.RemoveAll` on a resolved link.

**Dispatch.** `server.go:api` sends `prompts/{name}/files…` to `e.filesAPI` before `e.mu` is taken (as `schedules` and `history`), so an upload body is never read under the lock; `queue_api.go`'s router sends `{id}/files…` and `history_api.go`'s router sends `{run}/{step}/files…` to the same handler. Each takes `e.mu` only to find the root and, for writes, to rename into place.

### Settings

| Key | Default | Allowed | Effect |
|---|---|---|---|
| `folders.context` | `context` | a path or empty | Shared reference files every prompt can read. Read live. |
| `files.max_mb` | `64` | 1 to 1024 | Most MiB of one prompt's files. |
| `files.max_count` | `1000` | 1 to 10000 | Most files of one prompt. |
| `harness.dir_args` | `[]` | a list with `{dir}`, or empty | Flags that let the harness read a folder, once per folder. Empty: none. Claude Code's and Copilot's `--add-dir` also lets them edit it. |
| `harness.files_note` | `templates/files.txt` | a path or empty | The note before a prompt about its folders. |

`nightagent.example.yaml` also gains `dir_args: []` with Claude Code's value in a comment. `docker/nightagent.yaml` gains no `dir_args`: the folders are not on the remote machine.

Messages: `files.max_mb must be from 1 to 1024`, `files.max_count must be from 1 to 10000`. Environment as usual (`NIGHTAGENT_FILES_MAX_MB`, …). The example files and `docker/nightagent.yaml` gain a commented `files:` block and the `context` line.

### Events

| Event | Level | Package | Fields |
|---|---|---|---|
| `prompt.files_refused` | warn | p1 | `file`, `why`, `path?`, `limit?`, `source?`; hint "Remove the link or the extra files, or raise files.max_mb or files.max_count." |
| `prompt.files_changed` | info | p2 | `file`, `path?`, `action` (`saved`, `deleted`), `bytes?` |
| `prompt.context_unavailable` | warn | p1 | `file` (the folder), `err`; hint "Check folders.context and its permissions." |
| `prompt.save_failed` (changed doc) | error | p1 | `action` adds `files` |
| `prompt.kept` (changed doc) | warn | p1 | `why: changed` also covers a changed files folder |

They belong to the existing `prompt` area. Lines and cases are registered from `prompt_files_events_test.go` (p1) and `prompt_files_api_test.go` (p2) with `registerEventLines`.

## File map

| Path | Change | Phase | Owner |
|---|---|---|---|
| `prompt_files.go` | new: walk, link, list, manifest, limits, `promptFilesStore`, `inboxFiles` | 1 | p1-files-core |
| `prompt_context.go` | new: `contextFolder`, `prepareContext` | 1 | p1-files-core |
| `templates/files.txt` | new | 1 | p1-files-core |
| `prompts.go` | prompt fields; `scanPrompts` sets `HasFiles` from the listing | 1 | p1-files-core |
| `engine.go` | step `Files`; `newEngine` calls `prepareContext`; loop removes `.nightagent-removing-*`, `.nightagent-upload-*` and `archive/.files-staging-*` leftovers older than an hour | 1 | p1-files-core |
| `engine_start.go` | `writeRun` links or copies `FilesDir`; by-name walk in `snapshotInbox`; `clearInbox` with folders | 1 | p1-files-core |
| `queue.go`, `queue_start.go`, `queue_import.go`, `queue_api.go` | entry `files`; stage files with the prompt; `FilesDir` at take; import copies; `invalid_files`; waiting list `files`; the router sends `{id}/files…` to `e.filesAPI` | 1 | p1-files-core |
| `runner_attempt.go` | `FilesPath`, `ContextPath`, note into `Preamble` | 1 | p1-files-core |
| `harnessenv.go`, `harnessenv_test.go` | `stepEnv` with the two folders; the existing test's call (`harnessenv_test.go:39`) | 1 | p1-files-core |
| `harness.go`, `harness_test.go` | `{files}`, `{context}`; `dir_args`; presets; validation; `TestHarnessPresetsMatchDocs` also compares `dir_args` (today it compares command and resume only) | 1 | p1-files-core |
| `config.go` | `folders.context`, `files` section, `harness.dir_args`, `harness.files_note`; validation | 1 | p1-files-core |
| `server.go` | octet-stream for the one PUT route; dispatch of `prompts/{name}/files…` to `e.filesAPI` before `e.mu` | 1 | p1-files-core |
| `server_prompts.go` | rename and delete carry the folder; `swapPrompts` carries folders | 1 | p1-files-core |
| `server_settings.go` | `prepareContext` after a save | 1 | p1-files-core |
| `prompt_enqueue.go`, `prompt_enqueue_test.go`, `history_enqueue.go` | `enqueuePrompt` with `files`; the 13 existing calls in the test pass `""`; H4 passes the archived folder | 1 | p1-files-core |
| `history.go`, `history_api.go` | entry `files`; the router sends `{run}/{step}/files…` to `e.filesAPI` | 1 | p1-files-core |
| `events.go`, `events_test.go` | changed docs of `prompt.save_failed`, `prompt.kept` | 1 | p1-files-core |
| `nightagent.example.yaml`, `docker/nightagent.yaml` | `files:` block, `context` | 1 | p1-files-core |
| `prompt_files_test.go`, `prompt_context_test.go`, `prompt_files_events_test.go`, `prompt_files_fixtures_test.go` | new | 1 | p1-files-core |
| `docs/CONFIG.md`, `docs/API.md`, `docs/DOCKER.md`, `docs/DECISIONS.md`, `docs/OPERATIONS.md`, `README.md`, `CHANGELOG.md` | sections "Prompt files" and "Context folder", presets, the API rows, SSH note, decisions, downgrade note, feature line | 1 | p1-files-core |
| `prompt_files_api.go`, `prompt_files_api_test.go` | stub of `e.filesAPI` (501 `not_implemented`) and `TestPromptFilesAPIStub` by p1; then the files routes for waiting prompts, entries and history | 1, 2 | p2-files-api |
| `prompt_files_e2e_test.go` | `TestPromptFilesEndToEnd`, `TestPromptFilesHistory` | 2 | p2-files-api |
| `docs/EVENTS.md` | generated, by whoever adds events, and after each merge | 1, 2 | p1-files-core, p2-files-api |

Every file another plan also edits is p1's. `prompt_files_api*.go` passes from p1 (stub) to p2.

## Shared surface (phase 1 owns all of it)

Every contract above, the settings, the walk and its errors, the events, the route exception, the changed `enqueuePrompt` and `stepEnv` signatures, the fixtures, and every doc as the feature's contract. p2 consumes them; a needed change stops it and becomes an amendment.

## Build order

1. `feat/history`, then `feat/scheduling` (`../scheduling/plan.md`), merge to `main`.
2. `feat/prompt-files` branches from `main` after that.
3. `feat/sources` (amended) follows and implements `promptFilesStore` for its kinds. If the owner wants S3 sooner, sources may branch right after scheduling; then whichever of the two merges second adapts to the other's `promptFilesStore` or source interface in its phase 1.

## Phases

Codespace only; neutral author; no attribution (the brief below). After p1 the coordinator pushes `feat/prompt-files` and opens a draft pull request.

### Phase 1: p1-files-core (one agent, on `feat/prompt-files`)

- [ ] Tests first: `TestPromptFilesWalk` (limits, links, names, property test of the manifest), `TestPromptFilesSchedule`, `TestPromptFilesTake`, `TestPromptFilesByName`, `TestPromptFilesClear`, `TestPromptFilesHarness` (env, placeholders, note, flags), `TestPromptContext`, `TestPromptFilesEnqueue`. Proof: `make test-only TESTS="TestPromptFiles TestPromptContext"`.
- [ ] `prompt_files.go`, `prompt_context.go`, settings. Proof: `make test-only TESTS="TestPromptFilesWalk TestPromptContext TestConfigurationAndEnvironment"`.
- [ ] The copies in the queue and the run. Proof: `make test-only TESTS="TestPromptFilesSchedule TestPromptFilesTake TestPromptFilesByName TestPromptFilesClear TestQueue TestFullNight"`.
- [ ] The harness. Proof: `make test-only TESTS="TestPromptFilesHarness TestHarnessCommand TestHarnessStepEnvironment TestHarnessPresetsMatchDocs TestHarnessValidation TestBranchInPromptAndNightNote"`.
- [ ] `enqueuePrompt`, H4, history, the prompt API's rename and delete. Proof: `make test-only TESTS="TestPromptFilesEnqueue TestEnqueuePrompt TestHistory TestHTTPWorkflow"`.
- [ ] Events and `make event-docs`. Proof: `make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"`.
- [ ] Docs; `make test` green; push; draft pull request.

### Phase 2: p2-files-api (one agent, `feat/prompt-files-api`, after p1)

- [ ] Every route of the HTTP table, the octet-stream rule, downloads that are never shown inline. Proof: `make test-only TESTS="TestPromptFilesAPI"` and `make test-race TESTS="TestPromptFilesAPI"`.
- [ ] `prompt_files_e2e_test.go` with the fake harness. Proof: `make test-only TESTS="TestPromptFilesEndToEnd TestPromptFilesHistory"`.
- [ ] `make test` green; report.

### Phase 3: review

- Two review rounds, as the owner asked: each a Codex reviewer at `xhigh` reasoning over the whole pull request, every problem a comment on it; CRITICAL and HIGH fixed (test first) or answered before the next round.
- One security pass: path handling of the files routes, links, the octet-stream exception, downloads, and what the harness may now read.
- Take `main` by merge, regenerate `docs/EVENTS.md`, merge only when "Unit tests" is green on the exact head (`gh pr merge --match-head-commit <sha>`).

### Brief for every worker (copy into each prompt)

- Work in a GitHub Codespace on the repository. Do not build or test on the Mac.
- Touch only the files your row names; otherwise stop and report.
- Test first: see each new test fail for the right reason before the code.
- Commit as `GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "feat: …"`; do not change git config.
- **No AI attribution in any commit, PR text or comment.** Check `git log --format=%B origin/main..` before pushing.
- No personal names, home paths or emails in files. Never push to `main`. Do not touch `release/` or `web/`.

## Test strategy

### Critical-path tests

```bash
make test                                                          # every merge; about 2 minutes in the Codespace
make test-only TESTS="TestPromptFiles TestPromptContext"           # the feature's tests (p1 adds both prefixes)
make test-only TESTS="TestQueue TestFullNight TestHTTPWorkflow TestHarnessCommand TestHarnessStepEnvironment TestHarnessPresetsMatchDocs"
make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"
make event-docs && git status --short docs/EVENTS.md
make test-race TESTS="TestPromptFiles"
make test TESTARGS="-coverprofile=build/cover.out"
awk -F'[: ]' 'NR>1 && $1 ~ /prompt_(files|context)[a-z_]*\.go$/ {n[$1]+=$3; if ($4>0) c[$1]+=$3} END {for (f in n) printf "%5.1f%% %s\n", 100*c[f]/n[f], f}' build/cover.out | sort -k2
```

### Edge cases

| Case | Axis | Status |
|---|---|---|
| No folder; empty folder; one file; 1000 files; the 1001st → `too_many` | cardinality | covered — `TestPromptFilesWalk/count` |
| 64 MiB exactly; one byte more → `too_large`; `files.max_mb` 1 and 1024; 0 and 1025 refused | boundaries | covered — `TestPromptFilesWalk/size`, `TestPromptContext/settings` |
| Depth 16 and 17; a 1024-byte path and 1025 | boundaries | covered — `TestPromptFilesWalk/depth` |
| Symbolic link to a file, to a folder, to `/etc`, the prompt's folder itself a link → `link`, nothing copied | security | covered — `TestPromptFilesWalk/links` |
| FIFO, socket → `special` | security | covered — `TestPromptFilesWalk/special` (skipped where unsupported) |
| Names with spaces, `+`, `%`, non-ASCII, a leading dot; invalid UTF-8 → `bad_name` | malformed | covered — `TestPromptFilesWalk/names` |
| Bytes survive waiting → queue → archive (property: 100 seeded trees, manifest and `cmp` equal) | malformed | covered — `TestPromptFilesWalk/property`, `TestPromptFilesTake` |
| A file changes while it is copied → `unreadable`, nothing committed | concurrency | covered — `TestPromptFilesWalk/changing` (hook) |
| Waiting files edited or removed after scheduling → the run has the scheduled copy | concurrency | covered — `TestPromptFilesSchedule/source changed` |
| Queue and archive on different file systems → copy fallback | failure | covered — `TestPromptFilesTake/no link` (hook `linkFile`) |
| A run that fails to commit leaves the entry and its files in the queue | failure | covered — `TestPromptFilesTake/commit fails` |
| By name, `move`: prompt and folder removed; folder changed → both stay with `prompt.kept`; prompt not removable → folder renamed back; crash leaves a dot folder → removed next start | failure | covered — `TestPromptFilesClear` |
| By name with files over the limit → start refused, `invalid_prompt`, `prompt.files_refused` | failure | covered — `TestPromptFilesByName` |
| A folder that is not the `<stem>.files` of a prompt, `report/` beside `report.md` too, stays ignored and is never removed | absence | covered — `TestPromptFilesByName/orphan` |
| `{files}` and `{context}` filled in prompt, note and continue prompt; no value → text unchanged | correctness | covered — `TestPromptFilesHarness/placeholders` |
| Note only when neither placeholder is used; one line dropped when its folder is absent; empty setting → none; with a join note: files note first | correctness | covered — `TestPromptFilesHarness/note` |
| `dir_args` once per existing folder, at `{extra_args}` or at the end; a missing folder is not passed; list without `{dir}` refused; `dir_args` unset → no flag, for Claude Code's command too | correctness | covered — `TestPromptFilesHarness/flags`, `TestHarnessValidation` |
| Presets and `docs/CONFIG.md` agree | correctness | covered — `TestHarnessPresetsMatchDocs` |
| Context folder empty, or holding only names that begin with a dot → no variable, no note line, no flag | absence | covered — `TestPromptContext/empty` |
| Context folder missing → created; not creatable or a file → `prompt.context_unavailable`, service runs; overlapping `results` → validation error | failure | covered — `TestPromptContext` |
| Schedule again copies the archived files; after `keep_days` → 410 | correctness | covered — `TestPromptFilesHistory` (p2) |
| Put back: folder then prompt; folder taken → `fs.ErrExist`; prompt name taken → its folder removed | concurrency | covered — `TestPromptFilesEnqueue` |
| Rename a waiting prompt with a folder; target folder exists → 409; delete removes the folder | correctness | covered — `TestPromptFilesEnqueue/prompt api` (p1), `TestPromptFilesAPI/rename` (p2) |
| `PUT`, `GET` and `DELETE` of `…/files/../x`, `%2e%2e`, an absolute path, a link on the way (`lnk -> /`), the root folder a link → 400 `invalid_path`, nothing read or removed outside; JSON or form content type on the PUT → 415; cross-site → 403 | security | covered — `TestPromptFilesAPI/paths` |
| An upload racing a rename of its prompt, a delete, a by-name `move` clear and a Put back: one wins, the other gets 404 or 409, no file lands in the wrong folder | concurrency | covered — `TestPromptFilesAPI/race` under `-race` (hook between the upload's read and its rename) |
| `GET /api/queue/waiting` with 50 prompts of 1000 files each reads no file content (read counter) | scale | covered — `TestPromptFilesAPI/waiting` |
| By name: two prompts whose names clash (`report.md` from the inbox renamed `report-2.md`) take the folder of their own file | correctness | covered — `TestPromptFilesByName/renamed` |
| Default `context` inside the inbox of an upgraded configuration → loads, no context, `prompt.context_unavailable`; the same path set explicitly → validation error | compatibility | covered — `TestPromptContext/overlap` |
| A download of an uploaded `.html` is an attachment with `nosniff` | security | covered — `TestPromptFilesAPI/download` |
| Upload over `max_mb` → 413; the folder would pass `max_count` → 422 | boundaries | covered — `TestPromptFilesAPI/limits` |
| `GET /api/prompts` with 50 prompts and folders: no walk (read counter) | scale | covered — `TestPromptFilesAPI/list` |
| A by-name start with 64 MiB of files holds `e.mu` while copying | scale | accepted — bounded by the limits; documented risk |
| `nightagent-ssh`: the folders are on the NightAgent machine | compatibility | out of scope — Q4; `docs/DOCKER.md` says so |
| Downgrade: older releases refuse the `files` section, ignore `files` in `run.json` and `.files` folders | compatibility | documented in `docs/OPERATIONS.md`, not tested |

### Coverage

- **Target: 80% of statements** in `prompt_files*.go` and `prompt_context.go` (the `awk` line), and every `why` of `filesError` triggered by a test.
- **Shape:** unit and property tests for the walk and the manifest; engine tests for the copies at scheduling, take and clear; harness tests through `commandArgs` and `stepEnv`; HTTP tests through `e.handler()`; two end-to-end tests with the fake harness.
- **Exempt:** the stub (gone in p2).

## UI requirements (for the Svelte plan to absorb)

Owner: **p2-schedule-ui** for the Add dialog and entry details, **p2-prepare** for the Waiting editor and Settings, **p2-history-ui** for history details, **p2-run-flow** for the step page.

- **F1. Drop with files** (Add a prompt, step 1, the approved sketch: "Drop its folder of files with it"). Dropping a folder that holds one `.md`, or a `.md` with other files, saves the prompt and its files as a waiting prompt (`PUT /api/prompts/{name}`, then each file with `PUT /api/prompts/{name}/files/{path}`, `application/octet-stream`), with progress, then schedules it from there.
- **F2. Waiting list:** a paperclip with "N files" from `files.count`; `files_issue` in `text-bad`.
- **F3. Waiting editor:** a Files section: list (path, size), Add files (button and drop), Remove one (in-page confirmation), Download.
- **F4. Queue entry details:** the entry's files, read-only, with Download.
- **F5. History details:** the kept files, read-only; Schedule again and Put back say "with its N files".
- **F6. Errors in place:** `invalid_files` names the path and why ("data/link.csv is a symbolic link; NightAgent copies only real files"), and the limits with their settings.
- **F7. Settings:** Folders › "Shared context folder"; a Files section with the two limits; Harness › "Folder flags" (`dir_args`) filled by the presets.
- **F8. Step page:** "Files: N, 1.2 MiB" with a link to the kept files while they exist.

## Amendments needed in other plans

- **`.plan/history/plan.md`:** binding decision X1's `enqueuePrompt` gains `files string`; H4 passes `archive/<run>/.files/<step>/`; the history entry and detail gain `files`; `GET /api/history/{run}/{step}/files…` joins the history routes; H2's sweep needs nothing (the files are inside `archive/<run>/`).
- **`../scheduling/plan.md`:** `queueEntry.Files`; the staging folder holds `files/`; `queuePrompts` sets `FilesDir`; `prompt.Preamble` holds the files note before the join note.
- **`.plan/sources/plan.md`:** each kind implements `promptFilesStore`: a folder kind as `inboxFiles` does for its inbox; S3 lists `<prefix><inbox><stem>.files/` without a delimiter, bounded by `files.max_count` + 1, reads each object into the staging folder, refuses keys with `..` or empty segments, writes the folder's objects before the prompt on Put back, and deletes them with the prompt in a by-name `move`. `GET /api/sources/{id}/prompts` items gain `has_files`.
- **Svelte plan:** F1–F8 to the owners named above.

## Definition of done

- p1 and p2 merged into `feat/prompt-files`, and it merged to `main` through its one pull request, green on its exact head, after two Codex review rounds.
- `make test-only TESTS="TestPromptFilesEndToEnd TestPromptFilesHistory"` passes in the Codespace.
- `docs/CONFIG.md` (Prompt files, Context folder, the presets), `docs/API.md`, `docs/DOCKER.md` (SSH note), `docs/EVENTS.md`, `docs/DECISIONS.md`, `docs/OPERATIONS.md`, `README.md` and `CHANGELOG.md` describe what was built.
- The amendments are in the other plans. No attribution trailer on any commit. Status `complete`.

## Risks and unknowns

- **A folder `<stem>.files` beside a prompt is taken with it**, and in a by-name `move` start removed with it. → No folder gets that name by accident, so nothing that was in an inbox before this release is taken or removed; `CHANGELOG.md` and `docs/CONFIG.md` name the folder.
- **The agent may change the archived files** if it ignores the note. → Files are 0440; the note says they are a copy; the manifest in `run.json` lets history detect a change (a later improvement may refuse it).
- **`--add-dir` lets Claude Code edit the folder too, and load skills, commands and subagents from a `.claude/` inside it.** → `harness.dir_args` is empty unless set; `docs/CONFIG.md` says both beside the recipe; files are read-only; the context folder is the operator's to protect.
- **The by-name path copies under `e.mu`.** → Bounded by the limits; scheduling through the queue copies outside the lock.
- **Uploading through a second content type widens the API.** → One route only, octet-stream (not CORS-safelisted), behind the same login and `Sec-Fetch-Site` check; reviewed in phase 3.
- **The shared context may hold secrets** that every prompt can now read. → It is opt-in by content; `docs/CONFIG.md` warns; the service account could read it anyway. `CHANGELOG.md` says in bold that a folder named `context` already in the share is told to every step once it holds a file.
- Q1 (decided 2026-12-23, answers-2.md, REVISIT): the files folder is `<stem>.files` (`report.md` + `report.files/`).
- Q2 (decided 2026-12-23, REVISIT): `harness.dir_args` is `[]` when a configuration does not set it, for every command. The Claude Code and Copilot presets and a comment in the example file carry `["--add-dir", "{dir}"]`.
- Q3 (decided 2026-12-23): 64 MiB and 1000 files per prompt.
- Q4 (decided 2026-12-23): `nightagent-ssh` copies no files in this pull request; later.
- Q5 (decided 2026-12-23): `folders.context` defaults to `context`, created at start; an empty folder is told to no step.

## Decisions

The repository keeps no `.adr/`; p1 adds to `docs/DECISIONS.md`:
- A prompt's files are the folder `<stem>.files` beside it; no other folder is ever taken or removed. They are walked once, on the way in, with limits; links and special files refuse the folder; every later copy is a link or copy of a clean tree, recorded by a manifest, and kept in `archive/<run>/.files/<step>/` with the prompt.
- The harness learns about files through two environment variables, two placeholders and a note, and reads them through a generic `harness.dir_args`, which is empty unless the operator or a preset sets it: NightAgent adds no flag that widens what the harness may do. The shared context is read live and never copied. This amends line 12's "NightAgent only tells the harness its run, step and results folder": it now also tells it where the prompt's files and the shared context are.
- Uploads use `application/octet-stream` on one route; every other change still needs JSON.

## Amendments

- 2026-12-23: written against the approved scheduling plan; files ride with queue entries instead of with inbox snapshots.
- 2026-12-23: plan-reviewer findings applied: p1 owns the three existing test files its signature changes break (`harnessenv_test.go`, `prompt_enqueue_test.go`, `harness_test.go`); a by-name start walks each folder into `archive/.files-staging-*` before `createRun`, so a refused folder is `invalid_prompt`; every files route resolves paths with `filesResolve` (links refused on GET and DELETE too); `e.filesAPI` has a signature, is dispatched before `e.mu`, and inbox folder changes are ordered by `e.mu`; the waiting list only stats files; the default context folder never fails validation of an upgraded configuration; DECISIONS line 12 is amended. Q2 now recommends Claude Code's `--add-dir` for its own preset command only.
- 2026-12-23: answers-2.md applied: the folder is `<stem>.files`; `harness.dir_args` defaults to `[]`; an empty context folder is told to no step. This replaces "Q2 now recommends Claude Code's `--add-dir` for its own preset command only" above.
