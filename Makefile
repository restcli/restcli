GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BIN     := bin/restcli$(shell $(GO) env GOEXE)
LDFLAGS := -s -w -X main.version=$(VERSION)
# Binary size budget (20 MB).
MAX_SIZE := 20000000

.PHONY: build test lint golden clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/restcli
	@size=$$(wc -c < $(BIN) | tr -d ' '); \
	echo "$(BIN): $$size bytes ($$((size / 1048576)) MiB)"; \
	if [ $$size -ge $(MAX_SIZE) ]; then echo "binary exceeds $(MAX_SIZE) bytes" >&2; exit 1; fi

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...

# Golden comparison against recorded ijhttp snapshots (implemented in M7).
golden:
	$(GO) test ./golden/...

clean:
	rm -rf bin dist
