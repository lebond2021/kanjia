GO ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
LDFLAGS := -s -w -X kanjia/internal/version.Version=$(VERSION) -X kanjia/internal/version.Commit=$(COMMIT)

.PHONY: all build test vet run tidy clean

all: build

build:
	CGO_ENABLED=1 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/kanjiad ./cmd/kanjiad

linux-amd64:
	CGO_ENABLED=1 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/kanjiad-linux-amd64 ./cmd/kanjiad

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

run:
	$(GO) run ./cmd/kanjiad -config ./config.dev.yaml

tidy:
	$(GO) mod tidy

clean:
	rm -rf dist
