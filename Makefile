GO ?= go
VERSION ?= 0.2.0-dev
LDFLAGS = -X github.com/haomingbai/lgc/cmd/internal/executor.Version=$(VERSION)

# The tools package is development-only; keeping it out of the measured set
# prevents tooling code from counting toward product coverage.
COVER_PACKAGES = $(shell $(GO) list ./... | grep -Ev '/tools(/|$$)' | paste -sd, -)

.PHONY: all build test race vet fmt check statement-coverage coverage coverage-summary branch-coverage branch-gate clean

all: check test build

build:
	$(GO) build -ldflags "$(LDFLAGS)" -o lgc ./cmd/lgc

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	@unformatted=$$(gofmt -l $$(find . -name '*.go' -not -path './.git/*')); \
	if [ -n "$$unformatted" ]; then \
		printf '%s\n' "$$unformatted" >&2; \
		exit 1; \
	fi

check: fmt vet test

# Statement coverage comes from Go's own instrumentation. gobco branch
# coverage is a separate measurement because Go's coverprofile has no branch
# outcomes.
statement-coverage:
	$(GO) test ./... -coverpkg="$(COVER_PACKAGES)" -covermode=count -coverprofile=coverage.out
	@$(GO) tool cover -func=coverage.out | tail -1

coverage: statement-coverage
	@./tools/gobco-coverage.sh

# coverage-summary writes the combined Markdown report used by CI and applies
# the same branch gate.
coverage-summary:
	@./tools/coverage-summary.sh -min 90

branch-coverage:
	@./tools/gobco-coverage.sh -list

# branch-gate enforces the minimum branch coverage used by CI.
branch-gate:
	@./tools/gobco-coverage.sh -min 90

clean:
	rm -f lgc coverage.out
	rm -rf coverage
