GO ?= go
NODE ?= node
BASE_REF ?= origin/main
GOCACHE ?= $(CURDIR)/build/go-cache
export GOCACHE
export GOPROXY = off
export GOSUMDB = off
export GOTOOLCHAIN = local

# One heavy job at a time on a machine: $(HEAVY) before a command takes the lock that
# all sessions and worktrees share, and keeps the command to half of the CPUs. Every
# recipe that builds, tests, installs or lints starts with it; make test-heavy-lock
# fails on one that does not. See CONTRIBUTING.md, "One heavy job at a time".
HEAVY = NIGHTAGENT_LOCK_COMMAND="make $@" bash scripts/heavy-lock.sh --

.PHONY: build heavy web-deps test-heavy-lock s3-e2e node-check ui ui-check ui-test test-node-version-message test-e2e-target fixtures test test-scripts test-only test-race test-changed event-docs chromium e2e e2e-history e2e-schedule e2e-sources e2e-chain e2e-logs docker-e2e dist toolchains offline-check lint lint-all lint-test fmt prepush hooks

node-check:
	@version="$$( $(NODE) --version 2>/dev/null || true )"; \
	case "$$version" in \
		v24.*) ;; \
		*) echo "NightAgent's UI requires Node.js 24 (recommended: 24.24). Install it from https://nodejs.org/ or with your version manager." >&2; exit 1 ;; \
	esac

# Any other heavy command, under the same lock: make heavy CMD="go vet -mod=vendor ./..."
heavy:
	@test -n '$(subst ','\'',$(value CMD))' || { echo 'Name the command: make heavy CMD="go vet -mod=vendor ./..."' >&2; exit 2; }
	@$(HEAVY) sh -c '$(subst ','\'',$(value CMD))'

# The locked packages of the UI.
web-deps: node-check
	$(HEAVY) npm --prefix web ci

ui: node-check
	$(HEAVY) npm --prefix web run build

# webassets.go embeds web/dist, which is build output and not in git, so nothing
# of the root package compiles without it. Every target that compiles the package
# names this file and builds it when it is missing. After a change in web/, run
# make ui.
web/dist/index.html:
	@$(MAKE) --no-print-directory ui

# All UI tests with coverage, or some files: make ui-test FILES=src/pages/settings/SettingsPage.test.ts
ui-test: node-check
	$(HEAVY) $(if $(FILES),sh -c 'cd web && npx --no-install vitest run $(FILES)',npm --prefix web test)

ui-check: ui
	$(HEAVY) npm --prefix web run check
	@set -eu; \
	total=0; count=0; \
	for file in $$(cat build/ui-first-load.txt); do \
		test -f "web/dist/$$file"; \
		bytes="$$(gzip -c "web/dist/$$file" | wc -c)"; \
		total="$$((total + bytes))"; count="$$((count + 1))"; \
	done; \
	test "$$count" -ge 2; \
	if test "$$total" -gt 204800; then echo "The first visit downloads $$total bytes compressed in $$count files; the limit is 204800." >&2; exit 1; fi; \
	echo "The first visit downloads $$total bytes compressed in $$count files (limit: 204800)."

test-node-version-message:
	@set -eu; \
	output="$$( $(MAKE) --no-print-directory node-check NODE=false 2>&1 || true )"; \
	echo "$$output" | grep -q "requires Node.js 24"; \
	echo "$$output" | grep -q "nodejs.org"

build: ui
	mkdir -p build
	$(HEAVY) env CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/nightagent .

fixtures:
	mkdir -p build
	$(HEAVY) env CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-claude ./testdata/fake-claude
	$(HEAVY) env CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-vllm ./testdata/fake-vllm

# The tests of the browser tests themselves: every one is in a shard and in CI, and
# the time limits and Playwright come from one place.
test-e2e-target: node-check
	$(HEAVY) $(NODE) --test scripts/*.test.cjs

test: web/dist/index.html fixtures test-e2e-target
	$(HEAVY) env GO="$(GO)" TESTARGS="$(TESTARGS)" sh scripts/test-parallel.sh
	$(HEAVY) sh -c 'for file in scripts/*.cjs; do $(NODE) --check "$$file" || exit 1; done'

test-scripts: test-heavy-lock
	$(HEAVY) env GO="$(GO)" sh scripts/test-parallel_test.sh
	$(HEAVY) env GO="$(GO)" sh scripts/changed-tests_test.sh
	$(HEAVY) sh scripts/prepush_test.sh

# The tests of the lock itself. They use a lock folder of their own, also where the
# lock is off, and mostly sleep, so they do not take the real lock.
test-heavy-lock:
	bash scripts/heavy-lock_test.sh
	bash scripts/heavy-lock-makefile_test.sh

# Go tests whose names begin with these words: make test-only TESTS="TestFullNight TestLogSettings"
test-only: web/dist/index.html fixtures
	$(HEAVY) env GO="$(GO)" sh scripts/run-tests.sh $(TESTS)

# The same with the race detector, which needs a C compiler.
test-race: web/dist/index.html fixtures
	$(HEAVY) env CGO_ENABLED=1 GO="$(GO)" sh scripts/run-tests.sh -race $(TESTS)

test-changed: web/dist/index.html fixtures
	$(HEAVY) env GO="$(GO)" sh scripts/test-changed.sh "$(BASE_REF)"

# Writes docs/EVENTS.md again from the registry in events.go and eventslogs.go.
event-docs: web/dist/index.html
	$(HEAVY) $(GO) test -mod=vendor -count=1 -run '^TestEventDocs$$' . -args -update

# Playwright and its headless Chromium for the browser tests, pinned in tools/e2e.
chromium: node-check
	$(HEAVY) env NODE="$(NODE)" sh scripts/install-chromium.sh

# Every browser test, or one shard of scripts/e2e-shards.cjs: make e2e SHARD=2/5
# A failed test does not stop the others; the end lists all results.
e2e: build fixtures
	$(HEAVY) $(NODE) scripts/e2e-run.cjs $(SHARD)

e2e-history: build fixtures
	$(HEAVY) $(NODE) scripts/e2e-history.cjs

e2e-schedule: build fixtures
	$(HEAVY) $(NODE) scripts/e2e-schedule.cjs

e2e-sources: build fixtures
	$(HEAVY) $(NODE) scripts/e2e-sources.cjs

e2e-chain: build fixtures
	$(HEAVY) $(NODE) scripts/e2e-chain.cjs

# The browser parts of the Logs feature, all at once or some: make e2e-logs PART="settings sql"
e2e-logs: build fixtures
	$(HEAVY) $(NODE) scripts/e2e-logs.cjs $(PART)

toolchains:
	$(HEAVY) sh scripts/fetch-go-toolchains.sh

dist:
	$(HEAVY) env GO="$(GO)" sh scripts/dist.sh

offline-check: dist
	$(HEAVY) sh scripts/check-dist.sh

docker-e2e:
	$(HEAVY) sh remote/test-e2e.sh

# The S3 source against a real MinIO in Docker.
s3-e2e: web/dist/index.html
	$(HEAVY) sh testdata/s3/e2e.sh

# Linters and formatters for every language here (scripts/lint/*.sh, pinned tools
# in build/lint-tools). lint checks the files changed against origin/main,
# lint-all checks every file, fmt rewrites what a formatter can fix.
# One tool alone: make lint TOOLS=go
lint:
	$(HEAVY) scripts/lint/run.sh $(TOOLS)

lint-all:
	$(HEAVY) scripts/lint/run.sh --all $(TOOLS)

# Tests of the lint scripts themselves, in throwaway git repositories.
lint-test:
	$(HEAVY) scripts/lint/test.sh

fmt:
	$(HEAVY) scripts/lint/run.sh --fix $(TOOLS)

# The fast checks before a push, for the files that are not pushed yet.
prepush:
	$(HEAVY) env GO="$(GO)" scripts/prepush.sh

# Runs the linters before every commit and make prepush before every push, in this
# clone and all its worktrees (opt in).
hooks:
	git config core.hooksPath scripts/git-hooks
