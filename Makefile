# Developer tasks. ENGINE is the container engine (docker or podman).
ENGINE ?= docker
DIFF_REF := docker.io/dontfreakout/dev-proxy:1.2.12
# One shellcheck version for CI and local runs: newer versions report new
# warnings. "make lint" runs it from this image with ENGINE.
SHELLCHECK_IMAGE := docker.io/koalaman/shellcheck:v0.11.0
# Without a container engine: make lint SHELLCHECK=shellcheck (a local binary;
# other versions may report other warnings).
SHELLCHECK ?=
LINT_FILES := start-proxy.sh $(wildcard src/*.sh src/build/*.sh ci/*.sh) $(shell find tests -name '*.sh' -not -path 'tests/fixtures/*' | sort)

.DEFAULT_GOAL := help
.PHONY: help build lint test-unit test diff-test launcher test-go release-binaries release-checksums

# Go targets: let Go download the toolchain that go.mod names.
export GOTOOLCHAIN ?= auto
# The bootstrap that "release-checksums" updates. VERSION is its first line with
# VERSION=, parsed like ci/check-version.sh does.
BOOTSTRAP ?= start-proxy.sh
VERSION = $(shell grep -m 1 "VERSION=" $(BOOTSTRAP) | cut -d = -f 2 | tr -d '"')
# The exact toolchain of go.mod: a newer local Go would build other bytes.
RELEASE_TOOLCHAIN = $(shell awk '$$1=="toolchain"{print $$2}' go.mod)
RELEASE_LDFLAGS = -s -w -X github.com/dontfreakout/dev-proxy/internal/buildinfo.Version=$(VERSION)

help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the test image dev-proxy:test
	$(ENGINE) build -t dev-proxy:test .

lint: ## Run shellcheck 0.11.0 in a container of ENGINE (SHELLCHECK=<binary>: a local one)
ifeq ($(SHELLCHECK),)
	$(ENGINE) run --rm -v "$(CURDIR):/mnt:ro,Z" -w /mnt $(SHELLCHECK_IMAGE) $(LINT_FILES)
else
	$(SHELLCHECK) $(LINT_FILES)
endif

launcher: ## Build the Go launcher build/dev-proxy for this host
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X github.com/dontfreakout/dev-proxy/internal/buildinfo.Version=$(VERSION)" -o build/dev-proxy ./cmd/dev-proxy

release-binaries: ## Build the four release binaries into build/release (the version of BOOTSTRAP, the exact toolchain of go.mod)
	@set -e; \
	toolchain="$(RELEASE_TOOLCHAIN)"; \
	[ -n "$$toolchain" ] || { echo "release-binaries: no toolchain line in go.mod" >&2; exit 1; }; \
	[ -n "$(VERSION)" ] || { echo "release-binaries: no version in $(BOOTSTRAP)" >&2; exit 1; }; \
	mkdir -p build/release; \
	for p in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do \
		os=$${p%_*}; arch=$${p#*_}; \
		echo "build $$os/$$arch with $$toolchain"; \
		GOTOOLCHAIN=$$toolchain GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "$(RELEASE_LDFLAGS)" -o build/release/dev-proxy-$$os-$$arch ./cmd/dev-proxy; \
	done

release-checksums: release-binaries ## Build the release binaries and write their SHA-256 into BOOTSTRAP (default start-proxy.sh)
	@set -e; \
	sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$$1"; else shasum -a 256 "$$1"; fi | cut -d ' ' -f 1; }; \
	for p in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do \
		echo "$$p $$(sum build/release/dev-proxy-$${p%_*}-$${p#*_})"; \
	done >build/release/sums.txt; \
	ci/write-checksums.sh $(BOOTSTRAP) build/release/sums.txt; \
	echo "updated $(BOOTSTRAP)"

test-go: ## Run the Go unit tests
	go test ./...

test-unit: ## Run the unit tests (no engine needed)
	/bin/bash tests/unit/run.sh

test: ## Run the integration tests (needs "make build" and Go: they build the launcher; set DP_ENGINE, DP_HTTP_PORT, DP_HTTPS_PORT)
	bash tests/run.sh

diff-test: ## Compare the test image with dontfreakout/dev-proxy:1.2.12 (the ports of DP_HTTP_PORT and DP_HTTPS_PORT, else default and high ports)
	@if [ -n "$$DP_HTTP_PORT$$DP_HTTPS_PORT" ]; then \
		bash tests/diff/run.sh $(DIFF_REF) dev-proxy:test; \
	else \
		bash tests/diff/run.sh $(DIFF_REF) dev-proxy:test && \
		DP_HTTP_PORT=18080 DP_HTTPS_PORT=18443 bash tests/diff/run.sh $(DIFF_REF) dev-proxy:test; \
	fi
