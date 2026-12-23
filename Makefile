GO ?= go
NODE ?= node
BASE_REF ?= origin/main
GOCACHE ?= $(CURDIR)/build/go-cache
export GOCACHE
export GOPROXY = off
export GOSUMDB = off
export GOTOOLCHAIN = local

.PHONY: build fixtures test test-scripts test-only test-race test-changed event-docs e2e e2e-logs docker-e2e dist toolchains offline-check lint lint-all lint-test fmt hooks

build:
	mkdir -p build
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/nightagent .

fixtures:
	mkdir -p build
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-claude ./testdata/fake-claude
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-vllm ./testdata/fake-vllm

test: fixtures
	GO="$(GO)" TESTARGS="$(TESTARGS)" sh scripts/test-parallel.sh
	for file in web/*.js scripts/*.cjs; do $(NODE) --check "$$file" || exit 1; done

test-scripts:
	GO="$(GO)" sh scripts/test-parallel_test.sh
	GO="$(GO)" sh scripts/changed-tests_test.sh

# Go tests whose names begin with these words: make test-only TESTS="TestFullNight TestLogSettings"
test-only: fixtures
	GO="$(GO)" sh scripts/run-tests.sh $(TESTS)

# The same with the race detector, which needs a C compiler.
test-race: fixtures
	CGO_ENABLED=1 GO="$(GO)" sh scripts/run-tests.sh -race $(TESTS)

test-changed: fixtures
	@tests="$$(GO="$(GO)" sh scripts/changed-tests.sh "$(BASE_REF)")"; \
	if [ -z "$$tests" ]; then echo "no changed Go tests"; exit 0; fi; \
	if printf '%s\n' "$$tests" | grep -Ev '^[A-Za-z0-9_]+$$'; then echo "changed-tests returned an unsafe name" >&2; exit 2; fi; \
	pattern="$$(printf '%s\n' "$$tests" | paste -sd '|' -)"; \
	echo "running changed Go tests 20 times with the race detector: $$(printf '%s' "$$tests" | tr '\n' ' ')"; \
	CGO_ENABLED=1 GO="$(GO)" TEST_COMPILE_FLAGS=-race TEST_COUNT=20 TEST_FILTER="^($$pattern)$$" sh scripts/test-parallel.sh

# Writes docs/EVENTS.md again from the registry in events.go and eventslogs.go.
event-docs:
	$(GO) test -mod=vendor -count=1 -run '^TestEventDocs$$' . -args -update

e2e: build fixtures
	$(NODE) scripts/e2e.cjs
	$(NODE) scripts/e2e-logs.cjs

# The browser parts of the Logs feature, all at once or one: make e2e-logs PART=settings
e2e-logs: build fixtures
	$(NODE) scripts/e2e-logs.cjs $(PART)

toolchains:
	sh scripts/fetch-go-toolchains.sh

dist:
	GO="$(GO)" sh scripts/dist.sh

offline-check: dist
	sh scripts/check-dist.sh

docker-e2e:
	sh remote/test-e2e.sh

# Linters and formatters for every language here (scripts/lint/*.sh, pinned tools
# in build/lint-tools). lint checks the files changed against origin/main,
# lint-all checks every file, fmt rewrites what a formatter can fix.
# One tool alone: make lint TOOLS=go
lint:
	scripts/lint/run.sh $(TOOLS)

lint-all:
	scripts/lint/run.sh --all $(TOOLS)

# Tests of the lint scripts themselves, in throwaway git repositories.
lint-test:
	scripts/lint/test.sh

fmt:
	scripts/lint/run.sh --fix $(TOOLS)

# Runs make fmt's checks before every commit in this clone (opt in).
hooks:
	git config core.hooksPath scripts/git-hooks
