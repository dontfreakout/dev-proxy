# Developer tasks. ENGINE is the container engine (docker or podman).
ENGINE ?= docker
DIFF_REF := docker.io/dontfreakout/dev-proxy:1.2.12
SHELLCHECK_IMAGE ?= docker.io/koalaman/shellcheck:stable
LINT_FILES := start-proxy.sh $(wildcard src/*.sh src/build/*.sh ci/*.sh) $(shell find tests -name '*.sh' -not -path 'tests/fixtures/*' | sort)

.DEFAULT_GOAL := help
.PHONY: help build lint test-unit test diff-test

help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the test image dev-proxy:test
	$(ENGINE) build -t dev-proxy:test .

lint: ## Run shellcheck on the shell scripts
	@if command -v shellcheck >/dev/null 2>&1; then \
		shellcheck $(LINT_FILES); \
	else \
		$(ENGINE) run --rm -v "$$PWD:/mnt:ro,Z" -w /mnt $(SHELLCHECK_IMAGE) $(LINT_FILES); \
	fi

test-unit: ## Run the unit tests (no engine needed)
	/bin/bash tests/unit/run.sh

test: ## Run the integration tests (needs "make build"; set DP_ENGINE, DP_HTTP_PORT, DP_HTTPS_PORT)
	bash tests/run.sh

diff-test: ## Compare the test image with dontfreakout/dev-proxy:1.2.12 (the ports of DP_HTTP_PORT and DP_HTTPS_PORT, else default and high ports)
	@if [ -n "$$DP_HTTP_PORT$$DP_HTTPS_PORT" ]; then \
		bash tests/diff/run.sh $(DIFF_REF) dev-proxy:test; \
	else \
		bash tests/diff/run.sh $(DIFF_REF) dev-proxy:test && \
		DP_HTTP_PORT=18080 DP_HTTPS_PORT=18443 bash tests/diff/run.sh $(DIFF_REF) dev-proxy:test; \
	fi
