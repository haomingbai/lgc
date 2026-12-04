GO ?= go

# The branch-coverage tool is a development-only package; keeping it out of the
# measured set prevents the measurement harness from counting itself.
MEASURED_PACKAGES = $(shell $(GO) list ./... | grep -v '/tools/')
COVER_PACKAGES = $(shell $(GO) list ./... | grep -v '/tools/' | paste -sd, -)

.PHONY: all build test race vet fmt check coverage branch-coverage clean

all: check test build

build:
	$(GO) build -o lgc ./cmd/lgc

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	@gofmt -l $$(find . -name '*.go' -not -path './.git/*') | tee /tmp/lgc-gofmt
	@test ! -s /tmp/lgc-gofmt

check: fmt vet test

# coverage prints statement and branch coverage. The branch gate is expressed
# in the branch-coverage target so the two metrics can move independently.
coverage:
	$(GO) test ./... -coverpkg="$(COVER_PACKAGES)" -covermode=count -coverprofile=coverage.out
	@$(GO) tool cover -func=coverage.out | tail -1
	@$(GO) run ./tools/branchcover -profile coverage.out -root .

branch-coverage:
	$(GO) test ./... -coverpkg="$(COVER_PACKAGES)" -covermode=count -coverprofile=coverage.out
	@$(GO) run ./tools/branchcover -profile coverage.out -root . -list

# branch-gate enforces the minimum branch coverage used by CI.
branch-gate:
	$(GO) test ./... -coverpkg="$(COVER_PACKAGES)" -covermode=count -coverprofile=coverage.out
	@$(GO) run ./tools/branchcover -profile coverage.out -root . -min 90

clean:
	rm -f lgc coverage.out
