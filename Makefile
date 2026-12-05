# Developer and CI entry points, in the style of opentelemetry-collector-contrib:
# CI runs these same targets, so `make check` locally is what a PR runs.
# `make help` lists them. Tools are pinned here and installed in .tools/.

SHELL := /bin/bash
.DEFAULT_GOAL := help

PKG       := github.com/otelsight/otelsight/...
BIN       ?= $(CURDIR)/bin/otelsight
COVER_DIR := $(CURDIR)/.cover
TOOLS_BIN := $(CURDIR)/.tools

GOLANGCI_LINT_VERSION := v2.15.0
GORELEASER_VERSION    := v2.20.3
ACTIONLINT_VERSION    := v1.17.1 # actionlint.kjanat.dev, as in CI
MISSPELL_VERSION      := v0.8.0
GOVULNCHECK_VERSION   := v1.10.0

# One binary per version, so a version bump installs the new one.
GOLANGCI_LINT := $(TOOLS_BIN)/golangci-lint-$(GOLANGCI_LINT_VERSION)
GORELEASER    := $(TOOLS_BIN)/goreleaser-$(GORELEASER_VERSION)
ACTIONLINT    := $(TOOLS_BIN)/actionlint-$(strip $(ACTIONLINT_VERSION))
MISSPELL      := $(TOOLS_BIN)/misspell-$(MISSPELL_VERSION)
GOVULNCHECK   := $(TOOLS_BIN)/govulncheck-$(GOVULNCHECK_VERSION)

# What misspell reads: Go, Markdown and YAML tracked in git.
SPELL_FILES = $$(git ls-files '*.go' '*.md' '*.yml' '*.yaml')

EXAMPLES := basic connectors helm kube-stack operator

.PHONY: help all check install-tools fmt tidy tidy-check vet lint misspell misspell-correction modernize \
	govulncheck test test-race test-twice cover build examples differential docs actionlint goreleaser-check clean

help: ## list the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: check build ## everything CI checks, and the binary

check: tidy-check lint govulncheck test-race cover examples ## what CI runs on every PR

# Tools.

install-tools: $(GOLANGCI_LINT) $(GORELEASER) $(ACTIONLINT) $(MISSPELL) $(GOVULNCHECK) ## install the pinned tools in .tools/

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

$(MISSPELL): | $(TOOLS_BIN)
	$(call install,github.com/golangci/misspell/cmd/misspell@$(MISSPELL_VERSION),misspell)

$(GOVULNCHECK): | $(TOOLS_BIN)
	$(call install,golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION),govulncheck)

# Go.

fmt: $(GOLANGCI_LINT) ## format the code (gofumpt, gci: the formatters of .golangci.yml)
	$(GOLANGCI_LINT) fmt

tidy: ## go mod tidy
	go mod tidy

tidy-check: ## fail if go.mod or go.sum is not tidy
	go mod tidy -diff

vet: ## go vet
	go vet ./...

lint: vet misspell $(GOLANGCI_LINT) ## go vet, misspell (docs too) and golangci-lint
	$(GOLANGCI_LINT) run

misspell: $(MISSPELL) ## spelling in Go, Markdown and YAML (US English, like contrib)
	@$(MISSPELL) -error -locale US -i cancelled $(SPELL_FILES)

misspell-correction: $(MISSPELL) ## fix the spelling misspell finds
	@$(MISSPELL) -w -locale US -i cancelled $(SPELL_FILES)

modernize: $(GOLANGCI_LINT) ## apply the modernize fixes (newer Go idioms) in place
	$(GOLANGCI_LINT) run --enable-only modernize --fix

govulncheck: $(GOVULNCHECK) ## known vulnerabilities in the code paths otelsight calls
	$(GOVULNCHECK) ./...

test: ## unit and e2e tests
	go test ./...

test-race: ## tests with the race detector
	go test -race ./...

test-twice: ## every test twice, without the cache: catches flaky and order dependent tests
	go test -count=2 ./...

# cover merges unit test coverage with the coverage of the e2e binary and
# fails below 100% of statements.
cover: ## coverage, unit and e2e merged; fails below 100%
	rm -rf $(COVER_DIR) && mkdir -p $(COVER_DIR)/unit $(COVER_DIR)/e2e
	OTELSIGHT_E2E_COVERDIR=$(COVER_DIR)/e2e go test -cover -coverpkg=$(PKG) ./... -args -test.gocoverdir=$(COVER_DIR)/unit
	go tool covdata textfmt -i=$(COVER_DIR)/unit,$(COVER_DIR)/e2e -o $(COVER_DIR)/merged.out
	@go tool cover -func=$(COVER_DIR)/merged.out | tail -1
	@# The total rounds (99.97% prints 100.0%), so every block must be covered: list any that is not.
	@awk 'NR > 1 && $$NF == 0 {print "not covered: " $$1; n++} END {if (n) {print "coverage is below 100%"; exit 1}}' $(COVER_DIR)/merged.out >&2

build: ## the otelsight binary (BIN=path to put it elsewhere)
	go build -o $(BIN) ./cmd/otelsight
	$(BIN) version

examples: build ## run every example suite with the binary
	@set -e; for e in $(EXAMPLES); do echo "== examples/$$e"; (cd examples/$$e && $(BIN) run); done

differential: ## the example pipelines in otelcol-contrib vs otelsight's engine (downloads the release)
	scripts/differential.sh .differential

# Docs, workflows, releases.

website/node_modules/.package-lock.json: website/package-lock.json
	cd website && npm ci --no-audit --no-fund

docs: website/node_modules/.package-lock.json ## build otelsight.io (Starlight, docs/ synced in) into website/dist
	cd website && npm run build

actionlint: $(ACTIONLINT) ## lint the workflows, the example ones included (CI uses the same tool as an Action)
	$(ACTIONLINT) .github/workflows/*.yml examples/workflows/*.yml

goreleaser-check: $(GORELEASER) ## validate .goreleaser.yaml
	$(GORELEASER) check

clean: ## remove build, coverage, docs and tool output
	rm -rf bin $(COVER_DIR) dist $(TOOLS_BIN) website/dist website/node_modules website/.astro
