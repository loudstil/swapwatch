VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
GO      ?= go
DIST    := dist

.PHONY: all build linux test vet lint fixtures clean

all: vet test linux

# Host build, for running tests and --version locally.
build:
	$(GO) build -ldflags '$(LDFLAGS)' -o $(DIST)/swapwatch ./cmd/swapwatch

# Static Linux binaries: the only platform swapwatch runs on.
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(DIST)/swapwatch-linux-amd64 ./cmd/swapwatch
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(DIST)/swapwatch-linux-arm64 ./cmd/swapwatch
	cd $(DIST) && shasum -a 256 swapwatch-linux-* > SHA256SUMS

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...
	GOOS=linux $(GO) vet ./...

# Uses golangci-lint if installed; CI always runs it.
lint: vet
	@command -v golangci-lint >/dev/null && golangci-lint run || echo "golangci-lint not installed; ran go vet only"

fixtures:
	scripts/gen-fixtures.sh

clean:
	rm -rf $(DIST)
