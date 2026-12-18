GO ?= go
NODE ?= node
GOCACHE ?= $(CURDIR)/build/go-cache
export GOCACHE
export GOPROXY = off
export GOSUMDB = off
export GOTOOLCHAIN = local

.PHONY: build fixtures test e2e dist toolchains offline-check

build:
	mkdir -p build
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/nightagent .

fixtures:
	mkdir -p build
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-claude ./testdata/fake-claude
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o build/fake-vllm ./testdata/fake-vllm

test: fixtures
	$(GO) test -mod=vendor -count=1 -v $(TESTARGS) ./...
	$(NODE) --check web/app.js
	$(NODE) --check web/schedules.js
	$(NODE) --check web/settings-help.js

e2e: build fixtures
	$(NODE) scripts/e2e.cjs

toolchains:
	sh scripts/fetch-go-toolchains.sh

dist:
	GO="$(GO)" sh scripts/dist.sh

offline-check: dist
	sh scripts/check-dist.sh
