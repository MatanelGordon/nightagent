# Prompt sources

NightAgent can read waiting Markdown prompts from its own inbox, from shared
folders, from S3-compatible storage and from a folder on an SFTP server. Each such place is a source: a library
of files that wait until you schedule them. The local `archive`, `results` and
`responses` folders keep the originals of every run. Answers are copied back to
a source only when that source has an outputs location.

- [Add, test and order sources](#add-test-and-order-sources)
- [Health](#health)
- [Starts and scheduling](#starts-and-scheduling)
- [Claims and shared folders](#claims-and-shared-folders)
- [Published outputs](#published-outputs)
- [Turn a source off or remove it](#turn-a-source-off-or-remove-it)
- [Keep your sources when the VM is rebuilt](#keep-your-sources-when-the-vm-is-rebuilt)
- [Operations](#operations)

The built-in source has the ID `default` and uses `folders.inbox`. It is named
**Inbox** unless its entry in `nightagent.yaml` has a `name`. A configuration
without a top-level `sources` list behaves as before. Additional sources are
declared in `nightagent.yaml`, by **Settings › Sources** or by hand:

```yaml
sources:
  - id: team
    kind: folder
    name: Team share
    path: /mnt/team/nightagent
    inbox: inbox
    outputs: outputs
    schedule_by_name: true
    snapshot: move
    timeout: 30s
```

[Configuration](CONFIG.md#sources) has every key, the environment overrides and
how secrets are handled. [S3 sources](SOURCES-S3.md) has the permissions and
settings of a bucket.

**Whoever can write to a source's inbox can run commands on this machine.** The
front matter of a prompt sets `workdir`, `model` and `extra_args`, and the
prompt itself tells an unattended harness what to do. Give inbox write access
only to people you would give the service account to.

## Add, test and order sources

**Settings › Sources** lists the sources, the built-in one first. The page also
names the settings file that holds them. Changes apply without a restart.

**Add source** asks for the kind first: a shared folder, S3-compatible
storage or SFTP. Settings that rarely change, such as the inbox and outputs locations
and the time limit, are under **More options**.

A connection is tested before it is saved. A new source, or a change to where
or how NightAgent connects, needs a successful test of exactly those values. A
test counts for ten minutes and one save. The name, the on/off switch,
scheduling by name, what happens to a taken prompt, and the order need no test.
A file you edit by hand is trusted: `nightagent validate` checks its form, and
`nightagent doctor` tests the connections.

The test runs these checks, and leaves out those that an earlier failure makes
impossible:

| Check     | Meaning                                                                                                     |
| --------- | ----------------------------------------------------------------------------------------------------------- |
| `reach`   | The folder exists, or the storage answers.                                                                  |
| `sign_in` | The storage accepts the key. Not for folders.                                                               |
| `list`    | The inbox can be listed.                                                                                    |
| `write`   | A test file can be written to the source and deleted. Not for a read-only source.                           |
| `outputs` | A test file can be written to the outputs and deleted. Not when outputs are off, or for a read-only source. |

The test files have random names that begin with a dot, and are deleted at once.
A warning, such as plain HTTP to another machine, does not stop you from saving.

A stored key is never sent somewhere new. If you change the endpoint or the CA
file of a source, enter its key again. A key from the environment goes only to
the endpoint it was used with, to AWS when `endpoint` is empty, or to an
endpoint that the environment sets as well.

The arrows change the order in which sources are shown. A new source goes last.
The order is only for display: it writes `priority` and leaves the list in the
file as it is. If the environment sets a `priority` that would have to change,
the order cannot be saved.

On **Prompts › Add a prompt**, **New prompt** saves a named Markdown prompt in
Drafts before it is queued or run. **Upload** uses a Markdown prompt directly
or saves it with **Save draft**. **Drafts** searches Drafts and
enabled shares and buckets, grouped by source.
For a prompt already in Drafts or a share, **Save draft** is available only
after the list confirms that no copy is queued and no start takes the prompt
by name.

## SFTP

An SFTP source reads the `.md` files of one folder on a server you reach over
SSH, and it can write there too: take a prompt so that one start runs it,
remove it, and copy answers to an answers folder. It works like a folder
source, with the limits that an SFTP server sets (see
[What is written](#what-is-written)).

A new SFTP source in Settings starts with **Read only** on. While it is on,
NightAgent writes nothing to the server: it takes no claim, moves and removes
no prompt, and copies no answers, so a prompt stays in the folder and runs
again at the next start until you remove it on the server. A read-only source
is the safe way to try a server first. Turn **Read only** off when the server
is ready for writing (see [Before you turn Read only off](#before-you-turn-read-only-off)).
In the settings file the default is `read_only: false`, so set `read_only: true`
to keep a source read only. **Answers folder** (`outputs`) must be empty while
the source is read only, and Settings says so at that field.

NightAgent signs in with a private key or with a password (**Sign in with**).
For a key, the settings hold only where the key is: the full path of a key file
on the NightAgent machine, or the name of an environment variable. A password
typed in Settings is stored in the settings file, as the secret key of an S3
source is; the API and Settings show it only as saved. The environment variable
`NIGHTAGENT_SOURCE_<ID>_PASSWORD` keeps it out of the file. A saved password is
never sent to another host, port or host key: change one of them and you type
the password again. A server gets the password when NightAgent signs in. If
the text of a failure from the server holds the password, also in other letter
case or in a usual encoding, NightAgent leaves that whole text out and says so.
The host key of the server is saved with the source, and NightAgent connects only
to a server that shows it.
The test of the connection reports four checks: connect, host key, sign in and
folder. For a source that may write it adds **write** and, with an answers
folder, **outputs**. See the fields in [CONFIG.md](CONFIG.md) and the risks in
[SFTP sources](../SECURITY.md#sftp-sources).

**Fetch host key** in the form asks the server for its key without signing in
and saves nothing. It shows the key type and the SHA256 fingerprint. Compare
the fingerprint with the one the server's administrator gives you, by another
way than this connection, and only then press **Use this host key**. The test
of the connection and **Save** are still needed after that. The button asks
for a plain host key only (Ed25519, ECDSA, or RSA with SHA-2), which is what
`ssh-keygen -lf` prints a fingerprint for. A server that shows only a host
certificate, or only an RSA key with SHA-1, gets the answer that it showed no
host key: ask its administrator for the public host key line and paste it
into **Host key**. That field takes the same types and refuses a certificate
and an older type such as `ssh-dss`.

### What is read

- The prompts are the regular `.md` files directly in the folder. Subfolders,
  hidden files and names with a control character are left out.
- A symbolic link is left out of the list, and a read of a name that is a
  link is refused. NightAgent looks at the name before and after the read, and
  the opened file must have the size and time it saw before.
- This check has a limit. SFTP (protocol version 3) has no way to open a file
  without following a link. Someone who can write in the folder at the same
  moment can swap a file for a link between the checks, and NightAgent then
  reads another file that the SFTP account may read. So give the source an
  account that can read only its folder (on OpenSSH, `ChrootDirectory` with
  `ForceCommand internal-sftp`), and let nobody you do not trust write in that
  folder.
- A name never leaves the folder: a name with a slash or `..` is refused
  before anything is sent to the server.
- A prompt is at most 8 MiB. A folder whose listing is larger than 10000
  entries or 4 MiB is refused. An error text from the server is cut to 300
  bytes.
- The list of waiting prompts is reused for the `refresh_interval` of the
  source (default `1m`, from `10s` to `1h`). A prompt added on the server
  shows at the latest after that time.

### Before you turn Read only off

- Use an account that may create, rename and delete files in the prompts
  folder and in the answers folder, and nothing beyond them. On OpenSSH,
  `ChrootDirectory` with `ForceCommand internal-sftp` does this.
- Use one folder for one purpose. Do not point a folder source and an SFTP
  source at the same folder, and do not let two SFTP sources share one
  folder: a folder source leaves claim files of its own there, and an SFTP
  source moves prompts into `.nightagent`, so they cannot see each other's
  claims.
- Give the source **Time limit** enough for a slow link (see
  [Claims on an SFTP server](#claims-on-an-sftp-server)).
- A prompt that is uploaded directly under its final name can be taken while
  it is still half written, as in the other kinds. Upload it under another
  name (one that is not `.md`, or one that starts with a dot), then rename it.
- **Test connection** of a writable source also makes a small temporary file
  in `.nightagent/tmp` below the prompts folder (and the answers folder, when
  there is one), sets its mode, renames it inside that folder and deletes it.
  It is the check **write** (and **outputs**). It shows that NightAgent can
  make its folders, write, rename and delete there. It does not show that a
  rename out of `.nightagent/tmp` to a prompt or answer name, or into the
  claims folder, is allowed: a refusal there shows at the first real write or
  claim.

### What is written

NightAgent writes only below two folders: the prompts folder (`path`) and the
answers folder (`outputs`). It makes a folder named `.nightagent` in each of
them. A name that starts with a dot is never listed as a prompt, so
`.nightagent` is never taken for one.

```text
<path>/.nightagent/claims/<instance>/<token>.<source ID>/<name>   a prompt that a start has taken
<path>/.nightagent/replaced/<token>/<name>                        see below
<path or outputs>/.nightagent/tmp/<32 hex digits>                 a write in progress
<path or outputs>/.nightagent/tmp/<32 hex digits>.kept            the only copy of a replacement that failed
<outputs>/results/<run>/...   <outputs>/responses/<run>/...       the answers, as in the other kinds
```

- **A file is written in two steps.** The content goes to a temporary file in
  `.nightagent/tmp` first, with mode `0640`. When the server offers
  `fsync@openssh.com` it is synced to disk. NightAgent then checks that the
  server holds as many bytes as it wrote, and only then renames the file to
  its final name. The final name never holds a half-written file, whatever
  happens to the connection. Folders get the default mode of the server (its
  umask and ACLs), so two accounts can share `.nightagent`.
- **A name that is taken is not overwritten** when the write says it must not
  be (a new prompt, a renamed prompt, a prompt given back). OpenSSH refuses
  without a race. A server that breaks the SFTP standard can overwrite a file
  that appeared in the moment after NightAgent looked.
- **A write that may replace** (answers, a saved prompt) uses
  `posix-rename@openssh.com`, one step that replaces the old file, when the
  server offers it. Without it, NightAgent removes the old file and then
  renames: for a moment there is no file under that name. When the rename
  fails, the complete new file is kept in `.nightagent/tmp` with `.kept` at
  the end of its name, and the error names it. When it cannot be renamed, or
  the server did not say whether it did, the error names the file that exists,
  or both names when that cannot be told. NightAgent never deletes such a
  file.
- **On a server that cannot set file modes**, files get the server's default
  mode; set the account's umask there. A server that refuses the mode for
  another reason fails the write and the check **write**, with the same text.
- **A large file** is written in segments of 4 MiB, each in its own call with
  its own **Time limit**, so a large answer does not hold a connection for
  minutes.
- **Leftover temporary files** of a lost connection are swept at a start (in
  the prompts folder) and after a copy of answers (in the answers folder):
  regular files in `.nightagent/tmp` with a 32-digit hexadecimal name that are
  more than 24 hours older than the folder `.nightagent/tmp` itself, so only
  the server's clock counts, at most 100 at a time. An ordinary server moves
  the time of a folder when a file in it is made, renamed or removed, so a
  leftover goes after another write in that folder more than a day later. A
  server that does not change the time of a folder when a file in it changes
  keeps its leftovers, and so does a folder whose time is more than a day
  ahead of the clock of NightAgent. Nothing is swept on a server without
  `posix-rename@openssh.com`, where a temporary file may be the only copy. A
  name that ends in `.kept` is never swept. NightAgent never deletes anything
  else in `.nightagent`.
- **Limits.** A prompt is at most 8 MiB. An answer file is at most 1 GiB, and a
  copy has at most 10000 files per step. A name is at most 255 bytes, a path at
  most 4096. A name with a slash, a backslash, `..`, or a control character is
  refused before anything is sent. Calls that wait for a write connection
  are limited as for reads (at most 64, then the next fails at once).
- **Links.** Before a write, a move or a delete, NightAgent looks at every
  folder below the configured folder and refuses a link or a file where a
  folder is expected. The configured folder itself may be a link, since you set
  it. A link that has the name of a file is replaced or deleted itself and is
  never followed. As for reads, SFTP (protocol version 3) cannot close the moment between
  the look and the use: give the source an account that is chrooted to its
  folders, and let nobody you do not trust write there.
- **Answers.** With an answers folder, a step's files are copied as in the
  other kinds (see [Published outputs](#published-outputs)): results below
  `results/<run>/`, responses below `responses/<run>/`. Files removed from the
  local step folder are removed from the copy, below that step's folder only.
  A link is never followed, and a bad file does not stop the others; the error
  of a copy names the first 20 problems and counts the rest. The
  answers folder must be apart from the prompts folder. Settings refuse the
  same, a folder inside the other, and **Test connection** fails when the two
  are one folder under different names (a link).
- **Old files of a step.** A copy removes files that an earlier copy of the
  step left. A file with a name that NightAgent never writes (a control
  character or a backslash) stays. When the server does not list a file that
  was just copied, such as a server that stores names differently, nothing is
  removed in that folder and the copy reports it.
- **A repeated copy** sends every file of the step again, also those that
  arrived before. The 15-minute limit of a copy (see
  [Published outputs](#published-outputs)) is fixed, so a very large step on a
  slow link, which needs longer than that, is never copied completely.
- **Deleting or renaming a prompt from the app** checks the prompt first; a new
  version that another program writes in the very instant between that check
  and the change can be lost or moved. Upload new versions under another name
  and rename them.
- **No archive folder.** No kind of source has an archive setting. The only
  answers setting is `outputs`, and the folders for results and responses are
  made below it.
- **No prompt files.** An SFTP source has no folder for the files of a prompt
  (for the other kinds, `HasFiles`). Adding a prompt with files to it is
  refused as a wrong input, not as an unreachable source (as read only, when
  the source is read only). Use a folder source or an S3 source for prompts
  with files.
- **Nothing secret is written or logged.** A password or a key is never put on the
  server, in a log record, an event, an error or a report. What the server says in an
  error is cut to 300 bytes, and it is left out when it holds the password. A file
  name that the server gives and that holds the password is written as "an entry" in
  the errors of a copy, a delete and a rename, and in the log of an invalid prompt.

### Claims on an SFTP server

A start that takes a prompt by name, in `snapshot: move`, must be sure that
no other NightAgent runs the same prompt. An SFTP source does it by
**moving the prompt**: it renames `<path>/<name>` to
`<path>/.nightagent/claims/<instance>/<token>.<source ID>/<name>`. The
destination is new for every start, so a rename never overwrites anything, and
the name in the prompts folder exists once, so only one atomic rename can take
it away. The other one is told that the prompt is gone and leaves it. The moved
file is then read again and must have the version that was listed (its size,
its time and its content digest); if it does not, it is given back and counts as
lost. A prompt that the server refuses to read goes back too, and the log names
it; if nothing else could be taken, the start fails with an error that names it.
The original of a chain copy stays claimed then, and the next start decides by its
text. A prompt that another start or another NightAgent holds is still listed,
marked as **held**, so a chain such as `1a`, `2a` does not run its second step
before the first. This needs all the claims: when those of other NightAgents
cannot be read completely (the account has no permission, or there are more than
200 claim folders, 10000 claimed files or 4 MiB in one listing), the list fails
with "the claims of other NightAgents on this server cannot be read completely",
and nothing is started from the source until that is solved.
This holds for a read-only source too.

**Only a prompt that is quiet is taken.** SFTP cannot say whether an upload is
still open, but every write changes the time of the file. So a start takes a prompt
at once only when nobody wrote to it for 10 seconds, by the clock of the server.
When one is younger, the start waits 10 seconds, once for all of them, and looks
again, so a start can take up to 10 seconds longer. If the prompt is unchanged, it
runs; if it changed, it is still being uploaded and waits in the folder for the next
start with the rest of its chain. The same happens when less than 15 seconds of the
**Time limit** are left (with a limit below about 20 seconds a fresh prompt always
waits), when the prompt changes while the start reads it, and when the connection or
the time ends in the claim after the wait. The prompts that were claimed before run
all the same, and `prompt.kept` names those that stayed (`why` `being_written`). When
a start could take nothing else from the source, it skips the source with an error
that names the prompt. If nothing else runs, the chain tries again after 5
minutes. A removal needs 10 minutes (see **After a start**).

The original of a prompt that you **added to the chain** does not wait: its copy
runs, so the start takes the original away at once, also when it is from just now,
and no other prompt waits for it. It is removed by the rule of **After a start**
below: only when it has the text that ran, and nobody wrote to it for 10 minutes.
When it changes while the start reads the folder, or only its time does, the start
reads it once more. If it still changes, it is claimed unread and its name chain
waits for the next start; `prompt.kept` names it (`why` `claim_kept`). The next
start compares it with the run: the text that ran is removed, another complete text
goes back and runs. If it is gone when the start reads it, the claim loses it
without a word and its chain does not wait; if it is back, it is taken.

The copy runs in any case. When the start cannot take the original away (a prompt beside
it is invalid, refused or unreadable, the connection is lost, the claim fails, or another
prompt of its name chain is held), the original stays in the folder and the run remembers
it: its step has `original_left`, for SFTP, folder and S3 sources. A mark
belongs to the folder it was made in: a source that points to another folder or server
(also under a new host name or account) does not use it, so after a move the original runs once
more. A source that keeps its files or is read only ignores marks; one that is switched
off or not scheduled by name while the copy runs is remembered until it is again. A later start takes a file of that name with the
same text and a time at least a second before the run started as the original that was
left: it is removed by the rule of **After a start** (`prompt.deleted` names
it), is not listed as one that will run, and never runs. Another text, a newer time or
none, a change while it is read, or new or changed files beside a folder or S3 prompt
make a new prompt, and it runs. A limit for files that was lowered below those of the
copy does not make them new; an S3 source reads them once more, up to the size that the
copy has, and a folder source keeps them until the limit allows them. The mark ends when a complete list lacks the original,
the file there is not it, or a start removed it, so the same file uploaded again runs. Do
not touch a prompt that is in the chain.

A prompt that gets another text between the moment a start reads it and the claim
is treated like one that is still being uploaded.

**What the server must do.** OpenSSH offers a rename that is one step,
`posix-rename@openssh.com`, and a claim uses it. How safe a claim is depends on
how the server renames:

| Server                                                          | What is guaranteed                                                                                                                                                                                                                                                             |
| --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Offers `posix-rename@openssh.com` (OpenSSH)                     | One atomic rename. Exactly one NightAgent wins.                                                                                                                                                                                                                                |
| Plain SFTP rename only, done as a link and an unlink            | **Not guaranteed.** In a rare interleaving two NightAgents can both take the prompt, and a new prompt uploaded under that name in the same instant can be removed. **Test connection** warns, and `claim_mode: atomic` refuses the server. Use one NightAgent for that folder. |
| A rename done as copy and delete (some gateways and appliances) | **Not guaranteed**, as in the row above, and the moment is longer.                                                                                                                                                                                                             |
| A server process that dies in the middle of a plain rename      | The prompt can have both names, in the folder and in the claim. **Every** server uses a plain rename to give a prompt back, because that must never replace a new one. If another NightAgent takes the prompt from the folder before this one starts again, it can run twice.  |
| A server that loses power                                       | SFTP cannot sync a folder, so a rename can be undone, and the prompt can run again.                                                                                                                                                                                            |

The mark `.ran` of a claimed file is a rename too, atomic only in the first row. On
the other servers a cut in it can leave both names in the claim folder, and the
text, or a part of it, can then run once more.

The server must also **refuse a plain rename onto a name that is taken**, as
OpenSSH does. A prompt that goes back to the folder is moved with a plain
rename, after a look that the name is free. On a server whose plain rename
replaces a file, a new prompt that is uploaded under that name between the look
and the rename is overwritten by the old one, without an error. NightAgent does
not test for this.

`claim_mode` (**Claiming prompts**) is `auto` by default: it uses
`posix-rename@openssh.com` when the server offers it and plain rename
otherwise, and **Test connection** warns that the server has no atomic rename.
With `atomic`, a server without `posix-rename@openssh.com` is refused: claims
and the write check fail with "claim_mode is atomic, and the server does not
offer posix-rename@openssh.com". Use `atomic` when more than one NightAgent
shares the folder. Each connection that claims is checked, also the one after the
wait for a fresh prompt.

**After a start.** When the runs are created, NightAgent settles the claimed
files of the prompts that the run took. It reads each file again and compares its
text with the digest that the run recorded for that name (`source_digest` of the
step). A name, a size or a time never decides.

- The file has the text that ran, and nobody wrote to it for 10 minutes: it is
  removed.
- The file has the text that ran, and somebody wrote to it less than 10 minutes ago:
  it is renamed inside its claim folder (`1a-plan.md` becomes `1a-plan.md.ran`),
  without a report or an error, and a later start removes it. It is out of the
  prompts folder, so it cannot run twice, and it is no claim for anybody: another
  NightAgent, another source ID, the list of held prompts and an import do not see
  it, so neither it nor a new prompt of its name holds a chain back. If the rename
  fails, the file keeps its name and stays held, which is safe, and nothing is
  reported. The next start treats `<name>.ran` as the file of `<name>`: it decides
  as for any claimed file, and a give-back or a move to `replaced` uses the name
  `<name>`. Only when no run of it is known does the file go to `replaced` and not
  back: its text ran and the history is gone, or it is the original of a chain copy
  that stayed in the chain and runs from there. The 10 minutes are counted on the
  clock of the server: the time of the file against the time the server shows (at
  the end of a start, that of its claim; at the next start, the time the server gave
  when the start began, counted on from there, so a start that runs long does not
  change it). When the time of the file is missing, or more than a minute ahead
  of that time, the time since the run started, on the clock of NightAgent, counts
  instead, and a file is not removed at the end of the start that took it. If the
  server's time cannot be read, the file stays claimed.
- The file has another text, such as the rest of an upload that was still open:
  it goes back under its own name and can run. It never replaces a file that has
  appeared there since, but only on a server whose plain rename refuses a taken
  name (see above).
- The file changes while it is read, or the server sends only a part: it stays
  claimed, and `prompt.kept` names it (`why` `claim_kept`).

Removing has 5 seconds at the end of a start, and half a second more for each
prompt that the start took from an SFTP source, at most 30 seconds, so a slow
link settles its prompts at the start that took them. When the service stops
meanwhile, at most 5 seconds of that are left. What is not removed by
then is settled at the next start, and it cannot run twice meanwhile, since it is
out of the prompts folder.

**After a crash.** At every start, a NightAgent settles its own claims only,
those in `claims/<its instance>/`:

- the claim of another source ID of the same instance is left alone, and held;
- a prompt whose name is in the run of that start is read again, and its text is
  compared with the text that the run has, as after a start. The same text ran,
  and the file is deleted when nobody wrote to it for 10 minutes; a younger one
  is marked `<name>.ran` as above and a later start deletes it. Another text never ran, such as the
  rest of a late upload or a newer version of a prompt that the run has from the
  chain: it is given back and can run;
- when that cannot be compared, the file is moved to
  `.nightagent/replaced/<token>/`. That is so for a run from before NightAgent
  recorded the texts (`source_digest` of a step), and for a file that cannot be
  read or is too large;
- any other prompt without the mark `.ran` is given back under its name. If a new prompt has that name
  meanwhile, the **new one wins**, and the old one is moved to
  `.nightagent/replaced/<token>/` (or `<token>-2` and so on, when that has the
  name already). It never runs by itself and NightAgent never deletes it; look at
  it and remove it by hand. When the time of a start was not enough to end an
  earlier claim, a new prompt of that name can run first, and the older text can
  then come back and run **after the newer one**.

When a run starts, the log names each file that this start moved to `replaced`
(`prompt.kept` with `why` `set_aside`; its `err` has the folder). Only a start that
saves a run writes it: when nothing runs, the start fails, the connection is lost
while earlier claims are settled, the source does not answer in time, or the start
could not give back a file it had claimed, no event names the file. So look into
`.nightagent/replaced` after a crash even when the log says nothing.

A claimed file that changes while it is read, or between the comparison and its
removal, is not removed, and neither is one of which the server sends only a part.
It stays claimed, `prompt.kept` names it (`why` `claim_kept`), and the next start
compares it again. A file that only waits for its 10 minutes is not named: it is
no fault.

A source that is switched off, read only or removed leaves its `.ran` files in
their claim folders. They hold nothing back and nothing reads them, so a person
may delete them once no upload is open. Compare each one with the prompt in the
run first: the rest of a late upload can be in it, and then its whole text never
ran.

Settling has half of the **Time limit**, and compares small files first. When that
is not enough, such as for a large file on a slow link, the start goes on with the
prompts of the folder. What is not settled stays claimed, so it is held and cannot
run, and `prompt.kept` names it. Raise `timeout` when the same file is named at
every start. A start that finds over 200 claim folders or 10000 claimed files
settles that many; the rest waits for the next start.

When a claim stays for one of these two reasons and the start can take nothing else
from the source, it skips the source with an error that names the claim.

**What this does not prevent.** SFTP cannot show that a file is open, and
NightAgent decides by the text of a file, not by how it looks. These cases
remain:

- **The last moment before a delete.** NightAgent reads the file, compares its
  digest and deletes it. A write in between is caught by a last look at the size
  and the second of the time, but not when both stay as they were, and not a write
  after that look. The same holds for a text that changes to another one and back
  within one start.
- **A stall of more than 10 minutes.** An upload that writes nothing for more than
  10 minutes is taken as it is, and what arrives later goes into a file that has no
  name any more, so it is lost. An upload that stalls for less arrives in the
  claimed file, which is kept until nobody wrote to it for 10 minutes; its
  text then differs from the run's and the whole text goes back to the folder. Our
  clock jumping forward by 10 minutes, together with a stalled upload, does the
  same.
- **A marked file whose upload goes on.** The rest of an upload can arrive in a
  file that is marked `.ran`. The next start gives the whole text back under its
  name, and the later steps of its chain, which nothing held back, may have run
  before it. When it is the original of a chain copy that stayed in the chain, the
  whole text goes to `.nightagent/replaced` instead, and only the text of the copy
  runs.
- **A part that runs once.** An upload that stalls for more than 10 seconds just
  when a start looks is taken with the part of the text that is there, and that
  part runs. The whole text runs later: an extra run, not a lost prompt.
- **A server without usable times.** A file time that is missing or more than a
  minute ahead of the server decides nothing: the age of the run counts, so a file
  goes 10 minutes after the run, not at the start that took it.
- **The clock of the server against ours.** The time of the file is the server's, the
  start of the run is ours. A server clock ahead by more than the age of the upload
  makes the original look new, and it runs twice. One behind can make the same text,
  uploaded again soon after the run, count as the original.
  The same double run is possible on a server that gives a file a new time when it is
  renamed (some object stores behind SFTP do; OpenSSH does not), when a start claims
  the original and gives it back.
- **The mark goes with its run** when the history removes it, and runs of earlier
  releases have none. A file put back by hand with its old time, before a start has
  seen the folder without it, counts as the original once. A folder that is empty
  for a moment (a share not mounted) ends the mark. Another NightAgent on the folder
  does not know the mark and can take the original by its name and run it.
- **An S3 original that lost all its files.** When its copy had files and every one of
  them was deleted from the bucket, the next start still takes the prompt for the
  original and removes it. When only some are gone or changed, it is a new prompt. A
  folder source takes it for a new prompt in both cases.
- **A slow link.** Removing needs about 9 round trips per prompt: half a second each
  is enough at 50 ms, and on a slower link the next start settles the rest. A later
  step of the same chain waits for it.
- **The same name and the same text uploaded again**, also put back after a start
  took the file, counts as a new prompt and runs again.
- **The first start after an update from a release without digests**, after a
  crash: the run has no text to compare. An SFTP source moves the file to
  `.nightagent/replaced`; a folder and an S3 source decide as before, by the
  digest or ETag of their own claim.

One rule avoids the cases of an upload that is not finished (the first four above):
**upload under another name that does not end
in `.md`, or into another folder on the same file system, and rename the file to
its final name when the upload is complete.**

**Claims of another machine are never touched.** Nothing ends one by time: a
clock cannot tell a slow night from a lost machine. The source lists
those prompts as held and names the holder and the claim folder
(`NightAgent <instance>, claim <folder>`). If that NightAgent is really gone,
move the file back by hand, see
[Operations](OPERATIONS.md#sftp-claims-and-leftovers).

**A read-only instance does not claim**, but it still lists held prompts, so
it does not break a chain that a writable instance holds.

**The cost.** A start lists the folder and the claims, reads each prompt (about 7
round trips) and then claims it, which reads it again after the move (about 8).
All of this, and the wait for a fresh prompt, shares one **Time limit**. On a link
with 50 ms round trips about 35 prompts fit into the default of 30 seconds, and
about 20 when one of them is fresh, so raise `timeout` for a long link or
a big folder. Removing reads the file again (about 7 round trips) and deletes it
(about 2), so about 450 ms per prompt at 50 ms, which the half second per prompt
at the end of a start covers. The next start settles what is left, one prompt
after the other, with half of its **Time limit**, so a start that runs out of time
there has still settled some, and the next one goes on.

### When a connection is lost during a write

- **Before the final rename was sent**, the final name is as it was. The
  segment that was running is tried once more on a new connection. If that
  fails too, the call fails, and you can repeat it.
- **After it was sent**, NightAgent looks on a new connection. If the temporary
  file is still there, it is removed, so that the rename cannot happen later,
  and the error is returned. For a write that must not replace, the final name
  can hold the new file at that moment too: OpenSSH gives the second name first
  and then removes the first one. It can still take the final name away again,
  so that is not known either (the text below). If the temporary file is gone
  and the final name has the size and time that were written, and for a file of
  at most 4 MiB also the same text, the write **succeeded**. The same look follows when the server
  answers the rename with an error. Anything else gives
  "the connection was lost before the server confirmed the write, so it is not
  known whether the file is there". After that text, look at the folder and at
  the runs before you add the prompt again. The text says that the connection
  was lost, but it also follows a refusal of the server when the look
  afterwards cannot tell whose file has the final name. The look reads a file
  of at most 4 MiB back, so an account that may write and not read gets this
  text there.
- **On a server without `posix-rename@openssh.com`**, a write that replaces a
  file removes the old one first. A connection lost after that can leave no
  file under the final name. The complete new file is then in
  `.nightagent/tmp`, and the error names it, with `.kept` at the end when
  NightAgent could rename it. When the server did not say whether it did that,
  the error gives both names, and the file has one of them. Rename it to the
  final name, or repeat the write and then delete it.
- Repeating a write that may replace (answers, a copy of answers) is always
  safe. Repeating a write that must not replace, after that uncertain answer,
  can say "already exists" for the file that NightAgent itself wrote.
- The host key is checked on every reconnect, and a changed key sends nothing.
  A call ends at the **Time limit** with its connection closed, and stopping
  NightAgent or saving a change of the connection ends running calls without
  leaving a goroutine behind.

### The connections of an SFTP source

Each SFTP source keeps its own small set of connections and reuses them:

| Connections | Number                          | Used for                                                                          |
| ----------- | ------------------------------- | --------------------------------------------------------------------------------- |
| Read        | 3 (`read_connections`, 1 to 8)  | Listing and reading prompts.                                                      |
| Write       | 2 (`write_connections`, 1 to 4) | Claims, writes, removes and copies. None is opened while the source is read only. |
| Health      | 1, fixed                        | The health check and the keep-alive, every 30 seconds.                            |

- The kinds never lend to each other. A read never uses a write connection,
  and the health connection is never given to a read or a write, so a busy
  source still reports its health on time.
- The connections open at the first list or read, not when NightAgent starts.
  **Test connection** uses one connection of its own and leaves none open.
- Calls are served first come, first served. At most 64 calls wait per kind;
  the next one fails at once.
- The **Time limit** (`timeout`) of the source is the limit of one call: the
  wait for a free connection, the sign-in and the operation. A call that runs
  out of time has its connection closed.
- A read connection that was idle for 2 minutes is closed.
- A connection that ended is found when it is next used and opened again. The
  host key is checked on every connect, also on a reconnect.
- After a failed connect NightAgent waits 1 second, then twice as long each
  time, up to 1 minute. After a refused sign-in or a changed host key it waits
  30 seconds, then twice as long each time, up to 10 minutes. Until the wait
  ends, calls fail at once. One success ends the waiting.
- So a wrong password or key gives the most sign-ins in the first hour: up to
  12 with 3 read connections and up to 17 with 8, about half of them in the
  first ten minutes. After that it is at most 6 per hour. When connections
  are still open while the password changes on the server, a refused sign-in
  looks like a limit of the server, and Read and Health each wait on their own:
  about 20 (25 with 8 read connections) in the first hour, then 12 per hour,
  and up to 4 more in the hour in which the last old connection ends.
  A server that locks an account after a few failures can lock this one.
- A server that allows fewer connections than the source asks for is used
  with what it allows. The source then says **limited to n**, and tries one
  more connection after 1 minute, then less often, up to every 10 minutes.
- Saving settings keeps the connections of an SFTP source when nothing of
  its connection changed (host, port, user, sign-in, key or password, host
  key, path, the two numbers of connections, time limit); a wait after a
  refused sign-in or a changed host key goes on. A change to one of them
  closes the connections of that source, and they open again at the next use.
  They also close when the source is switched off and when NightAgent stops.

The row of the source in **Settings › Sources** shows the state, for example
"Connections Read 1 of 3 in use, 1 idle, limited to 2 · Write 1 of 2 in use,
1 idle, 2 waiting · Health OK, 1 idle", when it connects again, and the last
error of each kind. A read-only source says **Write not used (read only)**
instead of counting its write connections. For each kind it says how many connections are in use and how many
are open and idle; **none open** means that the kind has no connection now,
and **reconnecting** and **waiting** are added when they are not zero. It
never shows a secret. See [SFTP troubleshooting](#sftp-troubleshooting).

## Health

NightAgent judges a source only by real use: listing its prompts, reading one,
or collecting at a start. While the Prompts page is open and visible, it lists
every source that is not on screen about once a minute, whatever its
`refresh_interval` says, so that the counts of waiting files stay true. Opening **Add a prompt** shares
any listing already in progress. Polling stops while the page is hidden.

| Health  | Meaning                                                               |
| ------- | --------------------------------------------------------------------- |
| Off     | The source is turned off.                                             |
| Unknown | It was not read since NightAgent started or its connection changed.   |
| OK      | The last read worked.                                                 |
| Slow    | The last read worked, but took more than half of `timeout`.           |
| Down    | The last read failed: no connection, sign-in refused, or out of time. |

A prompt with invalid content, a cached list, a connection test and a copy of
answers do not change the health.

## Starts and scheduling

Only sources with `schedule_by_name: true` are collected automatically at a
start. The default source follows `folders.schedule_by_name`. Scheduled queue
entries run first, followed by the default inbox and then other sources in the
order of the list in `nightagent.yaml`, whatever their display order.

A source that takes its prompts away (`snapshot: move`, not read-only) is
collected at every start. One that leaves them where they are is collected only
at the first start of the working hours and at **Run now**, so each of its
prompts runs once in the hours and not again with every later start.

Every runnable prompt is collected; there is no per-start limit. A prompt from
another source is named `<source>.<file>` in the run, while its original source
and filename remain recorded. A waiting file whose copy is already in the chain is not
collected a second time. If a name fits but a start would skip the file for
now, **Drafts** explains that it is blocked. It can still run by name later.

A source that is unavailable, too slow, or contains an invalid prompt is
skipped until the next start. Other sources still run. The event log records
`source.collected` or `source.skipped` with the source ID and outcome.

On the [Activity page](LOGS.md#the-list), **Source** shows only the rows of one
source, and the SQL table `logs` has a `source` column.

## Claims and shared folders

For a folder source in `move` mode that is scheduled by name, NightAgent takes
an advisory lock named `.nightagent-claim.lock` in the inbox from collection
through run creation and prompt removal. This prevents two NightAgent processes
from taking the same waiting prompt concurrently. When the same start also
waits for a [fresh prompt of an SFTP source](#claims-on-an-sftp-server), it keeps
the lock up to 10 seconds longer, and another NightAgent that starts then skips
the shared folder for that start. The lock pathname is removed
after the operation; a file left by a crash is safe to reuse. S3 sources use
[claim objects](SOURCES-S3.md#claims) instead, and SFTP sources
[move the prompt](#claims-on-an-sftp-server).

Before a run starts, NightAgent writes the prompts it takes to
`.nightagent-claims-<instance>.json` in the inbox. Another NightAgent on the
same folder holds those prompts, also after a crash. The owner settles them at
its next start: a prompt that ran is removed, and one that did not is free
again. If a prompt that ran cannot be removed, its claim stays, so it does not
run again. A claim is for one exact prompt with its files: if you change
either, it can run again. The original of a prompt in the chain is an exception
that is not fixed yet: when the copy has no files, files that you put beside the
original later are removed with it, and no run has them.
A claimed prompt is removed only when its text is one that the run recorded
(`source_digest` of the step). If the run has another text of that name, such as
an older one from the chain, the claim ends and the prompt stays in the inbox and
runs later. A run from an older release has no digest: then the digest of the
claim decides, as before. Two limits remain: a program that still has the file
open can write into it after it was removed, and a prompt that is touched after a
crash counts as a new one.
This rule does not apply to `keep`, `copy`, read-only, or non-by-name sources.

Claims never expire. If the NightAgent that owns them never comes back,
`held_by` on the source and the `source.collected` record name its claim file
and machine. Make sure that it is really gone, remove the prompts that already
ran, and then delete that file: every prompt still in the inbox can run after
that. Do the same if you change the ID of a source, turn it off or switch it to
`keep` while claims are open. A damaged claim file stops the whole source until
you repair or delete it.

A prompt that ran is moved to a hidden folder `.nightagent-taken-<instance>-…`
in the inbox, checked, and then deleted. If NightAgent stops in between, its
next start settles it. If that NightAgent never comes back, look into the
folder: move back a prompt that did not run, and delete the rest.

Two prompts that change places wait for a moment in a hidden folder
`.nightagent-swap-<instance>-…`. If NightAgent stops in between, its next
listing or start puts them back or finishes the change. If that NightAgent
never comes back, move the prompts out by hand: `plan.json` in the folder has
their names, in the order of `0.md` and `1.md`.

Update every NightAgent that shares a folder: an older one does not see these
claims. If they run under different accounts, a lock file left by a crash can
be closed to the others, which then skip the source until its owner starts
again or you delete `.nightagent-claim.lock`.

Do not copy `results/.instance` between machines that both run. It identifies
one NightAgent for source claims. A copied identity can make two installations
look like the same claimant.

The inbox filesystem must support advisory locks, atomic rename, hard links
and file synchronization. The inbox and outputs must be apart from each other,
from NightAgent's own folders, including `context`, and from those of other
sources, also through links.

"Does not respond" means that an earlier operation still waits for this folder.
Check the mount; the next test works once it answers.

NightAgent makes a missing outputs folder, but never the root or the inbox of a
folder source, so a share that is not mounted shows up as an error. Create them
yourself.

## Published outputs

When a source other than the default has an outputs location, NightAgent copies
a step's available files after the step ends and again after its report is
ready:

```text
results/<run>/<step>.md
results/<run>/<step>.diff
results/<run>/<step>/**
responses/<run>/<step>.html
```

The answer, diff and report overwrite earlier copies but are never remotely
deleted. When the local step output folder exists, files removed from that
folder are also removed from its published copy. The run overview is not
published because it may contain steps from several sources.

Only regular files are copied. Symbolic links are neither followed nor
published. This prevents a link in a harness output folder from exposing files
elsewhere on the machine.

At most two copies run at once and at most one runs per source. A copy has a
15-minute limit. Failures retry after 1, 2, 4 and then progressively longer
delays in minutes, capped at one hour. `source.publish_failed` records a retry;
`source.published` is available at debug log level. A restart safely makes an
interrupted copy wait again.

A copy gives up after 100 failed tries or 4 days of trying, whichever comes
first. It is then `failed`, shows `Copy failed · stopped after N tries` with the
last error, and `source.gave_up` (error) is written. The check is made only
right after a try that failed. Time in which nothing is tried (the source is off
or the service is stopped) does not count, and a try cut short by a stop counts
nothing. The time of the first failure is moved on by that time (also by **Copy now**), so
it is not the time the failure happened. A copy that was running when the
service ended without a stop loses that time, because how long it was off is not
known, and that try counts as a failed one. A restart gives a copy that gave up one more try (one more try
at each start of the service), which is the way to use a password that was put
right in the environment; one more failure ends it again.

**Copy now** on a step tries a waiting copy at once instead of at its next
turn. Pressing it twice still makes one copy. On a copy that gave up it starts
a new row of tries, and so does a change to the source's connection, for every copy of the source, also one that still waits. While the source is off, switch it on first: **Copy now** is refused until then.
Removing the source skips it.

A read-only folder or S3 source keeps its prompts untouched, but still
receives answers when it has an outputs location. Set `outputs: ''` to write
nothing there at all. A read-only SFTP source is stricter: it copies no answers
and must have no answers folder. Its answers folder is `outputs` too, a full
path on the server, and the files go below `results/` and `responses/` there
as listed above; see [What is written](#what-is-written).

## Turn a source off or remove it

A source that is **off** is not listed and not collected. Copies of answers
that still have to go there are held, including those of prompts that finish
while it is off. A copy already under way finishes. Turn the source on again,
and the held copies go on.

**Removing** a source deletes its settings and nothing in the source itself:
waiting prompts, published answers and claims stay. If NightAgent stops
during a removal, its next start finishes it with your choice. If prompts of that source
are in the chain, you choose:

- **Keep them:** they still run from the copy in the chain. Their answers stay
  on this machine, also when you later add a source with the same ID.
  An old prompt that you run again from **Runs › By prompt** after that goes by the ID:
  its answer is copied to the new source.
- **Drop them:** they leave the chain. The waiting originals stay in the source.

Copies that were still waiting, and copies that gave up, are skipped for good.
So is a copy that is running. To let them finish, wait until `publishing`,
`copies_waiting` and `copies_failed` are 0 (or use **Copy now** on the failed ones)
before you remove the source. Emptying **Answers folder**, which **Read only** asks
for on SFTP, skips the copies that wait or gave up in the same way.

## Keep your sources when the VM is rebuilt

Sources and their keys are in one place: `nightagent.yaml` in the configuration
folder, readable only by the service account. NightAgent keeps no second copy
and does not look for one.

| What happens                                                     | Are the sources still there?                                                                                  |
| ---------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| NightAgent or the VM restarts                                    | Yes.                                                                                                          |
| `install.sh` runs again, or `uninstall.sh` and then `install.sh` | Yes. Both keep the configuration folder.                                                                      |
| A container is recreated or its image rebuilt                    | Yes, while the `/config` volume stays. `docker compose down -v` deletes it.                                   |
| The VM is rebuilt with an empty disk                             | Only if the configuration **folder** is on private storage that survives, or something writes the file again. |

Private means that only the service account and administrators can read it. The
folder holds `nightagent.yaml` and `nightagent.env`, with keys and passwords.
Do not put it in a source, in the share, or in a network folder that others can
open.

One configuration folder belongs to one running NightAgent. Nothing stops two
of them from using the same folder and overwriting each other's settings, so
stop the old VM before the new one starts.

Mount the folder, not the single file. NightAgent saves by writing a new file
beside `nightagent.yaml` and renaming it, which a mounted file does not allow.

By default the share is inside the configuration folder, so it survives as
well. If `folders.share` is elsewhere, put it on storage that survives too: it
holds the chain, the history and `results/.instance`. Without that identity,
the claims of the old VM in a bucket look like those of another NightAgent, and
the prompts they hold stay held until you
[delete the claims](SOURCES-S3.md#claims).

### The systemd service

These steps use a disk or network folder that holds only NightAgent's
configuration. Do steps 1 to 5 on every new VM: `/etc` and the accounts are on
the disk that was lost.

1. Mount the storage at `/opt/nightagent/config` **before** you run
   `install.sh`. Put it in `/etc/fstab`, so that it returns after a restart.
   Replace the device and type with your own:

   ```text
   /dev/disk/by-label/nightagent  /opt/nightagent/config  xfs  defaults,nofail  0 0
   ```

   ```sh
   sudo mkdir -p /opt/nightagent/config
   sudo systemctl daemon-reload
   sudo mount /opt/nightagent/config
   findmnt --mountpoint /opt/nightagent/config
   ```

   Go on only when `findmnt` prints the mount. To move an installation that
   already runs, stop the service, copy the old folder to the new storage with
   `sudo cp -a`, and mount the storage over it.

2. A new VM can give the service account another number than the old one had.
   The installer in step 4 handles that: when the settings belong to a number
   that has no account on this VM, it gives that number's files in the folder
   to the service account and prints a line that says so. Files of other owners
   stay as they are. Two cases need you:

   - If `stat -c %U /opt/nightagent/config` prints an account that is not the
     service's, the old number is taken on this VM. The first installation
     moves its files too, without a line about it. Check that nothing in the
     folder is really that account's.
   - On a network folder that does not let root change owners, change them on
     the file server, or give the account a fixed number.

3. Stop the service from ever starting on an empty folder. NightAgent treats a
   missing `nightagent.yaml` as "use the defaults", so without the mount it
   would run with no sources, and only the warning `settings.file_missing` in
   the log would say so. Write
   `/etc/systemd/system/nightagent.service.d/config-mount.conf`:

   ```ini
   [Unit]
   RequiresMountsFor=/opt/nightagent/config
   AssertPathIsMountPoint=/opt/nightagent/config
   ```

   ```sh
   sudo mkdir -p /etc/systemd/system/nightagent.service.d
   sudoedit /etc/systemd/system/nightagent.service.d/config-mount.conf
   sudo systemctl daemon-reload
   ```

   The first line mounts the folder before the service starts and stops the
   service when it goes. The second refuses the start when nothing is mounted
   there. Add the path of `folders.share` to the first line if it is on another
   mount.

4. Install from the extracted release, with the same `--user` as before if you
   used it. The installer keeps an existing `nightagent.yaml`, with its
   `sources`, and `nightagent.env`, the templates and the share. It does not
   replace your drop-in.

   ```sh
   sudo ./install.sh
   ```

5. Check, then start. The harness's sign-in is in the home of the service
   account, not in this folder, so set it up again as for a
   [first installation](README.md#install-on-the-linux-vm).

   ```sh
   sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml doctor
   sudo systemctl start nightagent
   ```

   **Settings › Sources** shows your sources again.

### Docker

Keep `/config` in a folder on private storage that survives, instead of the
named volume, which is on the disk of the Docker host. Use a subfolder of the
mounted storage, not its top folder:

```sh
sudo install -d -m 0700 -o 10001 -g 10001 /srv/private/nightagent/config
```

In `docker-compose.yml`, replace `- config:/config` with:

```yaml
- type: bind
  source: /srv/private/nightagent/config
  target: /config
  bind:
    create_host_path: false
```

With `create_host_path: false`, the container refuses to start when the storage
is not mounted, because the subfolder is missing. The short form
`./config:/config` would create an empty folder, and the container would write
the default configuration there. Run the `install` command once, while the
storage is mounted, and not again on a machine where it is missing.

Do the same for `/share` if the chain, history and answers should survive. A
container started with `docker run` takes
`--mount type=bind,source=/srv/private/nightagent/config,target=/config`, which
also refuses a missing folder.

### Without storage that survives

Let the tool that builds the VM write the configuration, and keep the keys in
its secret store:

1. Write `/opt/nightagent/config/nightagent.yaml` with the complete `sources`
   list but no keys. An environment variable can fill in a source, but it
   cannot add one.
2. Write the keys to `/opt/nightagent/config/nightagent.env` as
   `NIGHTAGENT_SOURCE_<ID>_<FIELD>`, with hyphens in the ID as underscores. For
   a source with the ID `lab-minio`:

   ```sh
   NIGHTAGENT_SOURCE_LAB_MINIO_ACCESS_KEY_ID=replace-me
   NIGHTAGENT_SOURCE_LAB_MINIO_SECRET_ACCESS_KEY=replace-me
   ```

3. Set mode 0750 on the folder and 0600 on both files, then run `install.sh` as
   root. It keeps them, and gives files of root to the service account.

In Docker, NightAgent does not read `nightagent.env`. Set the same variables
under `environment:` in `docker-compose.yml`, with the values in `.env`.

A source changed in Settings is then lost at the next rebuild, unless you bring
the change back to that tool. The chain, history and answers are lost too.

### Why no copy is kept on the share

Everyone who can read the share would get the keys. Everyone who can write to
it could send a key to another server, bring back a source you removed, or add
one whose prompts then run here. And with two copies, NightAgent would have to
guess which one is right.

## Operations

- Use `nightagent validate` after editing source configuration.
- Use `nightagent doctor` to check source reachability and permissions.
- Check `source.skipped` when one source contributes no prompts to a start.
- Check `prompt.kept` when a taken prompt remains in its source.
- Check `source.publish_failed` for output permissions, capacity or network
  failures. For an SFTP source also read the write checks of **Test connection**. Retrying is automatic for 100 tries or 4 days of trying, and **Copy now** retries at once. After that `source.gave_up` says that NightAgent stopped: switch the source on if it is off, then use **Copy now** when it works again.
- Use lifecycle rules at the destination to expire published copies.
  NightAgent never removes a complete published run on its own.
- Before you go back to a release without sources, see
  [Migration](MIGRATION.md#go-back-to-a-release-without-sources).

## SFTP troubleshooting

Read the state on the row of the source in **Settings › Sources**, or
`status.pool` of `GET /api/sources`:

| State     | Meaning                                                                                       |
| --------- | --------------------------------------------------------------------------------------------- |
| `idle`    | Nothing is open yet: the source was not used since the start or the last save.                |
| `ok`      | The connections work.                                                                         |
| `limited` | The server allows fewer connections than asked (`limited_to`). The source works, more slowly. |
| `down`    | The last connect failed. NightAgent waits until `retry_at` before it tries again.             |

| What you see                                                             | Cause and what to do                                                                                                                                                                                                                                                                                                                                                                         |
| ------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| The **host key** check fails, the source is down                         | The server shows another key than the saved one. NightAgent does not sign in. Do not just accept the new key: ask the server's administrator for the new fingerprint by another way (`ssh-keygen -lf` on the server's own key file prints it). Then open the source, press **Fetch host key**, compare, **Use this host key**, type the password again if the source has one, test and save. |
| The **sign in** check fails                                              | The server refused the key or the password, or the connection dropped during the sign-in. NightAgent waits 30 seconds, then longer, up to 10 minutes. That is up to 12 sign-ins in the first hour with 3 read connections, which can lock the account on a strict server. Switch the source off until you have the right key or password, then save it: saving starts afresh.                |
| "limited to n"                                                           | The server or its limits refuse more connections. On OpenSSH, look at `MaxSessions` and `MaxStartups` in `sshd_config` and at per-user limits. Raise them, or lower `read_connections` to what the server allows.                                                                                                                                                                            |
| `the server did not answer in time: no connection became free`           | Every read connection was busy for the whole `timeout`. The link is slow or the prompts are large: raise `timeout`, or raise `read_connections` if the server allows more.                                                                                                                                                                                                                   |
| `too many calls are waiting for a connection`                            | More than 64 calls waited. The server is very slow or does not answer; look at the last error on the row.                                                                                                                                                                                                                                                                                    |
| `the last connection failed, and the next one is tried later`            | The source is down and waits. The row says when it connects again.                                                                                                                                                                                                                                                                                                                           |
| `the source is closed, because the settings changed or NightAgent stops` | A call was running while a change to the connection of the source was saved. It works again at the next use.                                                                                                                                                                                                                                                                                 |
| Health **Slow**                                                          | A read took more than half of `timeout`. On a slow link raise `timeout`; it covers the wait, the sign-in and the read.                                                                                                                                                                                                                                                                       |

**A server that limits connections.** Reads and writes come first. When the
server allows fewer connections than the source wants, the health connection
gives way: it is closed, never lent to a read or a write. The row then shows
the kind as **limited to n** (Health as **limited to 0**), and the source
tries by itself to open more: after 60 seconds, then twice as long each time,
up to every 10 minutes. To end the limit, set `MaxSessions`, `MaxStartups` and
the limits per account on the server to at least `read_connections` +
`write_connections` + 1, or lower `read_connections` and `write_connections`.

**A source that may write.** A claim that is left by a NightAgent of another
machine, leftovers and `.kept` files in `.nightagent/tmp`, a file in
`.nightagent/replaced`, a server without atomic rename, `claim_mode` refusing a server, a write whose
answer is not known, and a full queue of writes are explained, with what to do,
in [SFTP claims and leftovers](OPERATIONS.md#sftp-claims-and-leftovers).
