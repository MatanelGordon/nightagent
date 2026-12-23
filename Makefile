GO ?= go
NODE ?= node
GOCACHE ?= $(CURDIR)/build/go-cache
export GOCACHE
export GOPROXY = off
export GOSUMDB = off
export GOTOOLCHAIN = local

.PHONY: build fixtures test test-only test-race event-docs e2e e2e-logs docker-e2e dist toolchains offline-check

build:
	mkdir -p build
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/nightagent .

fixtures:
	mkdir -p build
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-claude ./testdata/fake-claude
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-vllm ./testdata/fake-vllm

test: fixtures
	GO="$(GO)" TESTARGS="$(TESTARGS)" sh scripts/test-parallel.sh
	sh scripts/test-parallel_test.sh
	for file in web/*.js scripts/*.cjs; do $(NODE) --check "$$file" || exit 1; done

# Go tests whose names begin with these words: make test-only TESTS="TestFullNight TestLogSettings"
test-only: fixtures
	GO="$(GO)" TESTARGS="$(TESTARGS)" sh scripts/run-tests.sh $(TESTS)

# The same with the race detector, which needs a C compiler.
test-race: fixtures
	CGO_ENABLED=1 GO="$(GO)" TESTARGS="$(TESTARGS)" sh scripts/run-tests.sh -race $(TESTS)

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
