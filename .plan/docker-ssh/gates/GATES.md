# Gates: Docker image and SSH harness wrapper

Request: "so there is an option to run it with docker if people wanted, and a way to optionally
run the prompts through ssh server on ANOTHER MACHINE. docker should receive in volume mounts of
prompts and send them to claude/codex via ssh on the right time. and extract the report and files
and bring them back to the volume. … on this configuration, I assume people will dockerize it ONLY
TO WORK VIA SSH so dont install claude or harnesses on the docker image itself and keep it slim
enough to have the right tools and not too bloated." And: "after working on the docker, delete the
images themselves because i need this space".

Design: `remote/nightagent-ssh` is the start of `harness.command`. It sends a small script over
the SSH connection's standard input, so the remote login shell never parses a prompt, runs the
harness in `<base>/<run>/<step>` on the remote machine, streams its output and keeps its exit code.
Then it copies the step folder back with `tar` into a new hidden folder, makes it safe, and swaps it
in as `results/<run>/<step>/`. NightAgent tells the harness its run, step and results folder in
`NIGHTAGENT_RUN_ID`, `NIGHTAGENT_STEP` and `NIGHTAGENT_RESULTS_DIR`. The image holds NightAgent,
the wrapper, `openssh-client` and GNU `tar`, and no harness.

The e2e gate needs Docker and network access for the first build. The cleanup gate takes the
image IDs listed before the work, in a file named by `IMAGES_BEFORE`.

- [x] The harness gets its run, step and an absolute results folder in its environment
      CHECK: go test -mod=vendor -count=1 -run 'TestHarnessStepEnvironment' . 2>&1 | grep -q '^ok'
      EVIDENCE: 2026-12-22, exit 0; failed first against a stub (empty values), then passed
- [x] Every shell script parses
      CHECK: for f in remote/nightagent-ssh remote/test-e2e.sh remote/testdata/fake-claude docker/nightagent-entrypoint .plan/docker-ssh/gates/check-cleanup.sh; do sh -n "$f" || exit 1; done
      EVIDENCE: 2026-12-22, exit 0; shellcheck -s sh clean on the same files
- [x] A prompt with quotes, $HOME, backticks and a newline reaches the remote harness byte for byte; its output reaches the step log; its files come back beside the report, symlinks do not, also from a read-only folder; a nonzero remote exit fails the step and still brings files back; a canceled step stops the remote harness; the image has no harness or Node, runs as non-root and is under 100 MB; the compose file is valid
      CHECK: sh remote/test-e2e.sh
      EVIDENCE: 2026-12-22, exit 0, "e2e passed: 17 checks", image 24 MB; failed first with no Dockerfile, and again with a CDPATH remote before the fix
- [x] go vet and the full Go suite pass
      CHECK: make fixtures >/dev/null && go vet ./... && go test -mod=vendor -count=1 ./... 2>&1 | tail -1 | grep -q '^ok'
      EVIDENCE: 2026-12-22, exit 0; make test also passed. The suite needs the fake harness that make fixtures builds
- [x] DOCKER.md exists, README links it, CHANGELOG has an Unreleased entry for it
      CHECK: test -f docs/DOCKER.md && grep -q 'docs/DOCKER.md' README.md && sed -n '/^## Unreleased/,/^## 0/p' CHANGELOG.md | grep -q 'DOCKER.md'
      EVIDENCE: 2026-12-22, exit 0
- [x] No attribution or home paths in the new files, and every commit is by NightAgent with no attribution
      CHECK: ! git grep -nIiE 'co-authored|generated with|/Users/|@gmail' -- Dockerfile .dockerignore docker-compose.yml docker remote docs/DOCKER.md harnessenv.go harnessenv_test.go .plan/docker-ssh/gates/check-cleanup.sh && test "$(git log --format='%an <%ae> %cn <%ce>' main..HEAD | sort -u)" = 'NightAgent <noreply@nightagent.invalid> NightAgent <noreply@nightagent.invalid>' && ! git log --format=%B main..HEAD | grep -Eiq 'co-authored|generated with|anthropic'
      EVIDENCE: 2026-12-22, exit 0
- [x] Only the images that existed before the work remain, and the build cache is empty
      CHECK: sh .plan/docker-ssh/gates/check-cleanup.sh "$IMAGES_BEFORE"
      EVIDENCE: 2026-12-22, exit 0 after deleting the built images and `docker builder prune -af`
