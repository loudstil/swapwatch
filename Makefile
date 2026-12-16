VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# RPM version: the latest vX.Y.Z tag on this commit, or a pre-release of the
# next one ("0.1.0~dev.abc1234") that RPM sorts below the real release.
TAG            := $(shell git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null)
PKG_VERSION    ?= $(if $(TAG),$(patsubst v%,%,$(TAG)),0.1.0)
PKG_PRERELEASE ?= $(if $(TAG),,dev.$(shell git rev-parse --short HEAD 2>/dev/null || echo 0))
# nfpm builds the RPMs. It is built once for the machine running make:
# GOOS and GOARCH are cleared, as they name the package's target, not ours.
NFPM_VERSION   := v2.48.0 # the newest that builds with Go 1.26
NFPM            = $(DIST)/tools/nfpm
GO      ?= go
DIST    := dist

.PHONY: all build linux rpm test vet lint fixtures clean

all: vet test linux

# Host build, for running tests and --version locally.
build:
	$(GO) build -ldflags '$(LDFLAGS)' -o $(DIST)/swapwatch ./cmd/swapwatch

# Static Linux binaries: the only platform swapwatch runs on.
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(DIST)/swapwatch-linux-amd64 ./cmd/swapwatch
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(DIST)/swapwatch-linux-arm64 ./cmd/swapwatch
	cd $(DIST) && shasum -a 256 swapwatch-linux-* > SHA256SUMS

# RPMs for RHEL 8 and 9, from the binaries above.
$(NFPM):
	env -u GOOS -u GOARCH GOBIN=$(abspath $(DIST)/tools) $(GO) install github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION)

rpm: linux $(NFPM)
	mkdir -p $(DIST)/pkg
	for arch in amd64 arm64; do \
		cp $(DIST)/swapwatch-linux-$$arch $(DIST)/pkg/swapwatch && \
		PKG_ARCH=$$arch PKG_VERSION=$(PKG_VERSION) PKG_PRERELEASE=$(PKG_PRERELEASE) \
			$(NFPM) package --config packaging/nfpm.yaml --packager rpm --target $(DIST)/ || exit 1; \
	done
	rm -r $(DIST)/pkg
	cd $(DIST) && shasum -a 256 swapwatch-linux-* *.rpm > SHA256SUMS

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
