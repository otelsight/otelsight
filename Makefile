# Developer and CI entry points. `make check` is what CI runs.
COVER_DIR := $(CURDIR)/.cover
PKG := github.com/paulojmdias/pipetest/...

.PHONY: check build test race cover lint examples

check: lint race cover examples

build:
	go build -o bin/pipetest ./cmd/pipetest

test:
	go test ./...

race:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run

# cover merges unit test coverage with the coverage of the e2e binary and
# fails below 100% of statements.
cover:
	rm -rf $(COVER_DIR) && mkdir -p $(COVER_DIR)/unit $(COVER_DIR)/e2e
	PIPETEST_E2E_COVERDIR=$(COVER_DIR)/e2e go test -cover -coverpkg=$(PKG) ./... -args -test.gocoverdir=$(COVER_DIR)/unit
	go tool covdata textfmt -i=$(COVER_DIR)/unit,$(COVER_DIR)/e2e -o $(COVER_DIR)/merged.out
	@go tool cover -func=$(COVER_DIR)/merged.out | awk '/100.0%/ {next} {print} END {}' | grep -v '^total' || true
	@go tool cover -func=$(COVER_DIR)/merged.out | tail -1 | tee /dev/stderr | grep -q '100.0%' || (echo "coverage is below 100%" >&2; exit 1)

examples: build
	cd examples/basic && ../../bin/pipetest run
	cd examples/connectors && ../../bin/pipetest run
	cd examples/helm && ../../bin/pipetest run
	cd examples/kube-stack && ../../bin/pipetest run
	cd examples/operator && ../../bin/pipetest run
