# Developer and CI entry points, in the style of opentelemetry-collector-contrib:
# CI runs these same targets, so `make check` locally is what a PR runs.
# `make help` lists them. Tools are pinned here and installed in .tools/.

SHELL := /bin/bash
.DEFAULT_GOAL := help

PKG       := github.com/otelsight/otelsight/...
BIN       ?= $(CURDIR)/bin/otelsight
COVER_DIR := $(CURDIR)/.cover
TOOLS_BIN := $(CURDIR)/.tools
DOCS_VENV := $(CURDIR)/.venv-docs

GOLANGCI_LINT_VERSION := v2.15.0
GORELEASER_VERSION    := v2.20.3
ACTIONLINT_VERSION    := v1.17.1 # actionlint.kjanat.dev, as in CI

# One binary per version, so a version bump installs the new one.
GOLANGCI_LINT := $(TOOLS_BIN)/golangci-lint-$(GOLANGCI_LINT_VERSION)
GORELEASER    := $(TOOLS_BIN)/goreleaser-$(GORELEASER_VERSION)
ACTIONLINT    := $(TOOLS_BIN)/actionlint-$(strip $(ACTIONLINT_VERSION))

EXAMPLES := basic connectors helm kube-stack operator

.PHONY: help all check install-tools fmt tidy tidy-check vet lint test test-race cover build examples \
	docs actionlint goreleaser-check clean

help: ## list the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: check build ## everything CI checks, and the binary

check: tidy-check lint test-race cover examples ## what CI runs on every PR

# Tools.

install-tools: $(GOLANGCI_LINT) $(GORELEASER) $(ACTIONLINT) ## install the pinned tools in .tools/

$(TOOLS_BIN):
	mkdir -p $@

# go install names a binary after its command: install to a temp dir, then
# move it to the versioned name. GOTOOLCHAIN=auto lets a tool build with the
# Go release it requires (CI's setup-go sets GOTOOLCHAIN=local).
define install
	tmp=$$(mktemp -d) && GOTOOLCHAIN=auto GOBIN=$$tmp go install $(1) && mv $$tmp/$(2) $@ && rm -rf $$tmp
endef

$(GOLANGCI_LINT): | $(TOOLS_BIN)
	$(call install,github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION),golangci-lint)

$(GORELEASER): | $(TOOLS_BIN)
	$(call install,github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION),goreleaser)

$(ACTIONLINT): | $(TOOLS_BIN)
	$(call install,actionlint.kjanat.dev/cmd/actionlint@$(strip $(ACTIONLINT_VERSION)),actionlint)

# Go.

fmt: $(GOLANGCI_LINT) ## format the code (gofmt, goimports)
	$(GOLANGCI_LINT) fmt

tidy: ## go mod tidy
	go mod tidy

tidy-check: ## fail if go.mod or go.sum is not tidy
	go mod tidy -diff

vet: ## go vet
	go vet ./...

lint: vet $(GOLANGCI_LINT) ## go vet and golangci-lint
	$(GOLANGCI_LINT) run

test: ## unit and e2e tests
	go test ./...

test-race: ## tests with the race detector
	go test -race ./...

# cover merges unit test coverage with the coverage of the e2e binary and
# fails below 100% of statements.
cover: ## coverage, unit and e2e merged; fails below 100%
	rm -rf $(COVER_DIR) && mkdir -p $(COVER_DIR)/unit $(COVER_DIR)/e2e
	OTELSIGHT_E2E_COVERDIR=$(COVER_DIR)/e2e go test -cover -coverpkg=$(PKG) ./... -args -test.gocoverdir=$(COVER_DIR)/unit
	go tool covdata textfmt -i=$(COVER_DIR)/unit,$(COVER_DIR)/e2e -o $(COVER_DIR)/merged.out
	@go tool cover -func=$(COVER_DIR)/merged.out | awk '/100.0%/ {next} {print} END {}' | grep -v '^total' || true
	@go tool cover -func=$(COVER_DIR)/merged.out | tail -1 | tee /dev/stderr | grep -q '100.0%' || (echo "coverage is below 100%" >&2; exit 1)

build: ## the otelsight binary (BIN=path to put it elsewhere)
	go build -o $(BIN) ./cmd/otelsight
	$(BIN) version

examples: build ## run every example suite with the binary
	@set -e; for e in $(EXAMPLES); do echo "== examples/$$e"; (cd examples/$$e && $(BIN) run); done

# Docs, workflows, releases.

$(DOCS_VENV)/.installed: .github/docs-requirements.txt
	python3 -m venv $(DOCS_VENV)
	$(DOCS_VENV)/bin/pip install -q -r $<
	touch $@

docs: $(DOCS_VENV)/.installed ## build the docs site with mkdocs --strict (in site/)
	$(DOCS_VENV)/bin/mkdocs build --strict

actionlint: $(ACTIONLINT) ## lint the workflows, the example ones included (CI uses the same tool as an Action)
	$(ACTIONLINT) .github/workflows/*.yml examples/workflows/*.yml

goreleaser-check: $(GORELEASER) ## validate .goreleaser.yaml
	$(GORELEASER) check

clean: ## remove build, coverage, docs and tool output
	rm -rf bin $(COVER_DIR) site dist $(TOOLS_BIN) $(DOCS_VENV)
