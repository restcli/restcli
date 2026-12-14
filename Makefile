GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BIN     := bin/restcli$(shell $(GO) env GOEXE)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test lint golden clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/restcli

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...

# Golden comparison against recorded ijhttp snapshots (implemented in M7).
golden:
	$(GO) test ./golden/...

clean:
	rm -rf bin dist
