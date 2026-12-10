# Makefile for Observability Migration Kit

.PHONY: collector-validate promtool-test all build test vet lint guard spec-check ci clean dashboards-lint integration-test datadog-test demo check-go ci-check

# Default target
all: ci

# Run all checks
ci: vet test lint guard spec-check

# Fail if business content has leaked into the repo (ADR 0007)
guard:
	bash scripts/no-business-guard.sh

# Fail if docs/SPEC.md was edited by hand
spec-check:
	bash scripts/check-spec-hash.sh

# Build the binary
build:
	go build -o bin/opsmk ./cmd/opsmk

# Run tests
test:
	go test ./...

# Run vet
vet:
	go vet ./...

# Run lint
lint:
	golangci-lint run ./...

# Translate the dashboard corpus and lint the Perses output with percli and
# the pinned plugin schemas (needs network on first run; not part of ci)
dashboards-lint:
	rm -rf .cache/dashboards-out
	SOURCE_DATE_EPOCH=0 go run ./cmd/opsmk translate -i testdata/datadog/dashboards-snapshot.json -o .cache/dashboards-out
	bash scripts/lint-dashboards.sh .cache/dashboards-out

# Lab stack (see lab/README.md); LAB_ENV picks the env file
lab-up:
	bash lab/lab.sh up

lab-down:
	bash lab/lab.sh down

lab-verify:
	bash lab/lab.sh verify

# Clean build artifacts
clean:
	rm -rf bin/

# Run integration tests (requires Datadog credentials)
integration-test:
	go test -v -tags=integration ./internal/source/...

# Run specific tests for datadog package
datadog-test:
	go test -v ./internal/source/datadog/...

# Print parsed IR trees for example Datadog queries
demo:
	go run ./cmd/datadogq_demo

# Check if go is available
check-go:
	@which go > /dev/null || (echo "ERROR: Go is not installed or not in PATH"; exit 1)

# Run all checks with go check
ci-check: check-go ci

# Gate for opsmk collector-config: otelcol validate on every combination (Docker).
collector-validate:
	./scripts/collector-validate.sh

# Gate for the promtool test generator: generated tests pass promtool test rules.
# PROMTOOL=/path/to/promtool make promtool-test
promtool-test:
	@test -n "$(PROMTOOL)" || (echo "set PROMTOOL to the promtool binary" && exit 1)
	PROMTOOL=$(PROMTOOL) go test -count=1 -timeout 20m -run TestCorpus ./internal/parity/promtest
