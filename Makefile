SHELL := /bin/bash

BINARY  := soit
PKG     := ./cmd/soit
BIN_DIR := bin

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.date=$(DATE)

GO ?= go

.PHONY: all build install test test-race cover vet lint vuln fmt tidy clean release-snapshot tag

all: build

build:
	@mkdir -p $(BIN_DIR)
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY) $(PKG)

install:
	$(GO) install -trimpath -ldflags "$(LDFLAGS)" $(PKG)

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

cover:
	$(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -1

vet:
	$(GO) vet ./...

lint:
	@command -v golangci-lint >/dev/null || { echo "golangci-lint not installed: https://golangci-lint.run/welcome/install/"; exit 1; }
	golangci-lint run

vuln:
	@command -v govulncheck >/dev/null || { echo "govulncheck not installed: go install golang.org/x/vuln/cmd/govulncheck@latest"; exit 1; }
	govulncheck ./...

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './vendor/*')
	$(GO) mod tidy

tidy:
	$(GO) mod tidy

clean:
	rm -rf $(BIN_DIR) dist coverage.out

release-snapshot:
	@command -v goreleaser >/dev/null || { echo "goreleaser not installed: https://goreleaser.com/install/"; exit 1; }
	goreleaser release --snapshot --clean
# Usage: make tag TAG=v1.3.0 [MESSAGE="release notes"]
# Creates an annotated tag and pushes it to origin.
TAG ?=
TAG_MESSAGE ?= Release $(TAG)


tag:
	@if [ -z "$(TAG)" ]; then echo "TAG is required: make tag TAG=vX.Y.Z"; exit 1; fi
	@if git rev-parse "$(TAG)" >/dev/null 2>&1; then echo "Tag $(TAG) already exists"; exit 1; fi
	git tag -a "$(TAG)" -m "$(TAG_MESSAGE)"
	git push origin "$(TAG)"
	@echo "Tagged and pushed $(TAG)"
