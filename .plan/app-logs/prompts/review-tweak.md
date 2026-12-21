# Review: changing the code of a release offline (commit 4978bee)

You review one commit of NightAgent, a Go service shipped as an offline zip for
Linux VMs (x86-64 and ARM64, systemd, no network). Review it; do not change any
file except your review output.

## What the commit is for

The release zip already carried the full source (`src/`, vendored modules), Go
1.26.11 archives and Node 24 binaries, but only `rebuild.sh` used them. The
operator wants to make small code changes on the machine itself, with no
network: run the tests, rebuild, install the rebuilt program, and go back.

The commit adds `dev.sh` and `test.sh`, moves `rebuild.sh` onto `dev.sh`, adds
`install.sh --program FILE`, ships the two scripts in the zip (`scripts/dist.sh`),
proves the workflow in `scripts/check-dist.sh`, and documents it in
`docs/README.md` ("Change the code and rebuild") and `CHANGELOG.md`.

See the change with `git show 4978bee` and read the whole of each changed
script, not only the diff: `dev.sh`, `test.sh`, `rebuild.sh`, `install.sh`,
`install-go.sh`, `scripts/dist.sh`, `scripts/check-dist.sh`,
`scripts/run-tests.sh`, `Makefile`, `testdata/offline-check.sh`.

## Facts you can rely on

- The scripts run with `/bin/sh`, which is dash on Debian and Ubuntu. They must
  be POSIX sh. The layout of an extracted release: `install.sh`, `dev.sh`,
  `test.sh`, `rebuild.sh`, `install-go.sh` at the root; `bin/nightagent-linux-<arch>`,
  `bin/node-linux-<arch>`, `toolchain/*.tar.gz` and `toolchain/SHA256SUMS`;
  `src/` holds the repository's source, including copies of the root scripts.
- `install.sh` runs as root for the systemd installation, and as any user with
  `--prefix DIR --no-systemd`. The service runs as the `nightagent` account.
- `nightagent version` prints `NightAgent <version>` and needs no settings.
- The Go tests need `build/fake-claude` and `build/fake-vllm` (built from
  `testdata/`), Git and Node on the PATH.
- A Linux VM run of `check-dist.sh` on this zip is under way separately; you
  cannot run the Linux parts yourself on this Mac. Read and reason instead.

## What to look for

1. Correctness on dash and on both architectures: quoting, `set -eu` with
   `exec`, `sh -c` argument passing (`$0`, `$1`, `"$@"`), relative paths, the
   working directory each command runs in.
2. `install.sh --program`: does a refused file leave the installation
   untouched? Is a relative path resolved the same for the check and the copy?
   Running the given file as root to read its version: acceptable or not, and
   what would be better?
3. The offline check in `check-dist.sh`: does each step prove what its message
   claims? Can it pass while the feature is broken?
4. The docs: are the commands exactly right, in the right order, and complete
   for an operator or an AI model working on the machine with no network?
5. Anything the operator still cannot do offline that a small code change
   needs, and whether it should be in this commit.

## Output

Write your findings to the file named in your task, as a table:

| id | severity | file:line | finding | failure scenario | suggested fix |

Severity is CRITICAL, HIGH, MEDIUM or LOW. Only report what you can support
from the code; say "none" if a section has no finding. End with one line:
`VERDICT: ship` or `VERDICT: fix first`.
