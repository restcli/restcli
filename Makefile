GO      ?= go
# Only v3+ semver tags count (older v1/v2 and master-* tags belong to the Kotlin era).
VERSION ?= $(shell git describe --tags --match 'v[3-9]*' --dirty 2>/dev/null || echo 3.0.0-dev)
BIN     := bin/restcli$(shell $(GO) env GOEXE)
LDFLAGS := -s -w -X main.version=$(VERSION)
# Binary size budget (20 MB).
MAX_SIZE := 20000000

.PHONY: build test lint golden golden-record mockserver dist docker clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/restcli
	@size=$$(wc -c < $(BIN) | tr -d ' '); \
	echo "$(BIN): $$size bytes ($$((size / 1048576)) MiB)"; \
	if [ $$size -ge $(MAX_SIZE) ]; then echo "binary exceeds $(MAX_SIZE) bytes" >&2; exit 1; fi

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...

# Golden comparison: restcli vs recorded ijhttp snapshots (mock server on 127.0.0.1:18080;
# GOLDEN_ADDR overrides). Intentional diffs: golden/cases/<case>/known-diff.json.
golden:
	$(GO) test -count=1 ./golden/...

# Re-record golden/snapshots with ijhttp in Docker (needs Docker; starts the mock
# server on :18080). GOLDEN_BASE_URL is the mock as seen from the container
# (default http://host.docker.internal:18080); RUN=<substr> limits the cases.
golden-record:
	GOTOOLCHAIN=local $(GO) run ./golden/record $(if $(RUN),-run $(RUN))

# Run the golden mock server in the foreground (for manual runs).
mockserver:
	$(GO) run ./golden/mockserver

# Local release dry-run (needs goreleaser v2): cross-builds all targets into dist/.
dist:
	goreleaser release --snapshot --clean

docker:
	docker build --build-arg VERSION=$(VERSION) -t restcli:$(VERSION) .

clean:
	rm -rf bin dist
