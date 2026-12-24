# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-modbus Authors.
# go-modbus — developer Makefile
#
# Tabs are required by GNU make. The whitespace rules below pin sane
# shell behaviour so a failing recipe step actually aborts the target
# instead of silently moving on.

SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

GO            ?= go
GOFUMPT       ?= gofumpt
GOIMPORTS     ?= goimports
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= govulncheck

MODULE := sukramj.dev/go-modbus

.PHONY: help
help: ## show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Tool versions, pinned to match .github/workflows/ci.yml. A local gate is
# only usable if it reports what CI reports, so the two lists must be bumped
# together — raise both, run `make check`, and fix or justify whatever the
# new release finds in the same change.
#
# gofumpt is the sharpest case: it is a formatter, so an upstream release
# rewraps untouched code. On @latest that turns CI red on a diff that did
# not cause it, and leaves a developer's clean local run meaningless.
#
# govulncheck is pinned for the same reason; CI runs it (job vuln). Pinning
# the binary does not freeze the answer it gives — the vulnerability
# database is resolved at run time, so a new advisory still turns the gate
# red without a commit here.
#
# goimports has no gate of its own (gofumpt is the formatting authority),
# but it is installed on developer machines, so it is pinned like the rest
# rather than fetched at whatever @latest is on the day.
GOFUMPT_VERSION       ?= v0.12.0
GOLANGCI_LINT_VERSION ?= v2.14.0
GOVULNCHECK_VERSION   ?= v1.8.0
GOIMPORTS_VERSION     ?= v0.39.0

.PHONY: setup
setup: hooks ## install developer tooling (gofumpt, goimports, golangci-lint, govulncheck) + git hooks
	$(GO) install mvdan.cc/gofumpt@$(GOFUMPT_VERSION)
	$(GO) install golang.org/x/tools/cmd/goimports@$(GOIMPORTS_VERSION)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

.PHONY: hooks
hooks: ## point git at the tracked hooks in .githooks/ (blocks direct commits on main)
	@git config core.hooksPath .githooks
	@echo "git core.hooksPath -> .githooks (direct commits on main/master are now blocked)"

# One test timeout for every gate; ci.yml's test job passes the same value.
TEST_TIMEOUT ?= 120s

.PHONY: test
test: ## run the full test suite with race detector
	CGO_ENABLED=1 $(GO) test -race -count=1 -timeout=$(TEST_TIMEOUT) ./...

.PHONY: test-cover
test-cover: ## run tests + coverage report
	CGO_ENABLED=1 $(GO) test -race -count=1 -timeout=$(TEST_TIMEOUT) -covermode=atomic -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -20

.PHONY: vet
vet: ## run go vet
	$(GO) vet ./...

.PHONY: fmt
fmt: ## format with gofumpt + goimports (writes in place)
	$(GOFUMPT) -w .
	$(GOIMPORTS) -w -local $(MODULE) .

.PHONY: fmt-check
fmt-check: ## fail when sources are not gofumpt-clean
	@diff=$$($(GOFUMPT) -l .); \
	if [ -n "$$diff" ]; then \
	  echo "gofumpt would rewrite:"; echo "$$diff"; exit 1; \
	fi

.PHONY: lint
lint: ## run golangci-lint
	$(GOLANGCI_LINT) run ./...

.PHONY: vuln
vuln: ## scan dependencies + reachable code for known vulnerabilities (govulncheck)
	$(GOVULNCHECK) ./...

.PHONY: tidy
tidy: ## sync go.mod / go.sum
	$(GO) mod tidy

.PHONY: check
check: vet fmt-check lint notes-check test ## the local gate (run it before you push)

# A held row is published by committing its notes/**/*-held.md file and
# replacing the "(held) ID" placeholder (a table row or heading) in the
# report it was held from. notes-check fails when the held text is
# published but a placeholder for the same ID is still there.
HELD_PLACEHOLDER := ^(\| |\#+ )\(held\)
.PHONY: notes-check
notes-check: ## fail when a published held row still has its "(held) ID" placeholder in notes/
	@fail=0; \
	for id in $$(grep -rhoE --exclude='*-held.md' '$(HELD_PLACEHOLDER) [A-Z]+-P[0-9]+-[a-z]+-[0-9]+' notes | awk '{print $$NF}' | sort -u); do \
	  if grep -rlqF --include='*-held.md' -- "$$id" notes; then \
	    echo "notes-check: $$id is published in a *-held.md file, but its placeholder remains:"; \
	    grep -rnE --exclude='*-held.md' '$(HELD_PLACEHOLDER) '"$$id" notes; \
	    fail=1; \
	  fi; \
	done; \
	exit $$fail

FUZZTIME ?= 5m
COVER_MIN ?= 90

# Packages whose Fuzz* targets the two fuzz recipes run: the codec in
# ./protocol and the client against a hostile device in the module root.
FUZZ_PKGS ?= ./protocol .

# run-fuzz runs every Fuzz target of each package in FUZZ_PKGS for $(1).
# The target list is collected as its own command, so a package that does
# not build stops the recipe (-e), and a package without targets fails
# it: the gate is never green with nothing fuzzed.
define run-fuzz
	@for pkg in $(FUZZ_PKGS); do \
	  list=$$($(GO) test "$$pkg" -list '^Fuzz'); \
	  fns=$$(grep '^Fuzz' <<<"$$list" || true); \
	  if [ -z "$$fns" ]; then echo "no Fuzz targets in $$pkg"; exit 1; fi; \
	  echo "== $$pkg: $$(wc -l <<<"$$fns") Fuzz targets, $(1) each =="; \
	  for fn in $$fns; do \
	    echo "== fuzz: $$pkg $$fn ($(1)) =="; \
	    $(GO) test "$$pkg" -run '^$$' -fuzz "^$$fn$$" -fuzztime=$(1); \
	  done; \
	done
endef

.PHONY: fuzz-smoke
fuzz-smoke: ## run every Fuzz target in FUZZ_PKGS for 10s each (CI smoke gate)
	$(call run-fuzz,10s)

.PHONY: fuzz
fuzz: ## run every Fuzz target in FUZZ_PKGS for FUZZTIME (default 5m)
	$(call run-fuzz,$(FUZZTIME))

.PHONY: cover-check
cover-check: ## per-package coverage gate (COVER_MIN percent, default 90); NOT part of `check`, CI job cover
	@pkgs=$$($(GO) list ./...); \
	if [ -z "$$pkgs" ]; then echo "no packages"; exit 1; fi; \
	status=0; \
	for pkg in $$pkgs; do \
	  profile=$$(mktemp); \
	  log=$$(mktemp); \
	  if ! CGO_ENABLED=1 $(GO) test -race -timeout=$(TEST_TIMEOUT) -covermode=atomic -coverprofile="$$profile" "$$pkg" >"$$log" 2>&1; then \
	    echo "FAIL $$pkg (test failure)"; cat "$$log"; status=1; rm -f "$$profile" "$$log"; continue; \
	  fi; \
	  total=$$($(GO) tool cover -func="$$profile" | awk '/^total:/ {gsub("%","",$$3); print $$3}'); \
	  rm -f "$$profile" "$$log"; \
	  if awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN{exit !(t+0>=m+0)}'; then \
	    echo "ok   $$pkg ($$total% >= $(COVER_MIN)%)"; \
	  else \
	    echo "FAIL $$pkg ($$total% < $(COVER_MIN)%)"; status=1; \
	  fi; \
	done; \
	exit $$status

PYTHON     ?= python3
CROSS_VENV ?= .venv-cross-check

.PHONY: cross-check
cross-check: ## regenerate the golden frames (must not drift), then check them byte for byte against pymodbus (pinned in protocol/testdata/requirements.txt)
	@# The generator writes in place: a syntax error, a changed frame or a
	@# frame that is not committed fails the gate.
	$(PYTHON) -I protocol/testdata/generate_vectors.py >/dev/null
	git diff --exit-code -- 'protocol/testdata/*.bin'
	@test -z "$$(git status --porcelain -- 'protocol/testdata/*.bin')" || { echo "uncommitted golden frames:"; git status --porcelain -- 'protocol/testdata/*.bin'; exit 1; }
	$(PYTHON) -m venv $(CROSS_VENV)
	$(CROSS_VENV)/bin/pip install --quiet --disable-pip-version-check --require-hashes -r protocol/testdata/requirements.txt
	$(CROSS_VENV)/bin/python -I protocol/testdata/cross_check.py

.PHONY: clean
clean: ## remove coverage artefacts
	rm -f coverage.out coverage.* *.coverprofile profile.cov
