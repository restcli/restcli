GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BIN     := bin/restcli$(shell $(GO) env GOEXE)
LDFLAGS := -s -w -X main.version=$(VERSION)
# Binary size budget (20 MB).
MAX_SIZE := 20000000

.PHONY: build test lint golden golden-record mockserver clean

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

# Re-record golden/snapshots with ijhttp in Docker (needs Docker; starts the mock
# server on :18080). GOLDEN_BASE_URL is the mock as seen from the container
# (default http://host.docker.internal:18080); RUN=<substr> limits the cases.
golden-record:
	GOTOOLCHAIN=local $(GO) run ./golden/record $(if $(RUN),-run $(RUN))

# Run the golden mock server in the foreground (for manual runs).
mockserver:
	$(GO) run ./golden/mockserver

clean:
	rm -rf bin dist
