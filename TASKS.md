# restcli v3 — Go rewrite

Rewrite restcli (Kotlin + GraalJS) in Go as a single static binary that is a drop-in
replacement for JetBrains `ijhttp` in CI. `ijhttp` is the **reference implementation**:
whenever behaviour is unclear, run `ijhttp` (Docker image `jetbrains/intellij-http-client`)
and match it.

The Kotlin code under `src/` was the old reference for restcli-only features such as
`setNextRequest`; it was deleted in M9.

## Design decisions (settled — do not re-litigate)

- **Language / engine**: Go (module `github.com/restcli/restcli/v3` since M9 so `go install …/v3/cmd/restcli@latest` works with v3 tags, Go ≥ 1.25) + `github.com/dop251/goja`.
  No CGO, static binary < 20 MB, cross-compile with `GOOS/GOARCH`.
- **Layout**: `cmd/restcli/` (main), `internal/parser`, `internal/env`, `internal/httpexec`,
  `internal/script`, `internal/runner`, `internal/report`, `internal/cli`, `testdata/`, `golden/`.
- **Go ↔ JS bridge**: native objects created from Go inside the VM (`client`, `response`,
  `request`); `client.test`/`client.assert` etc. are Go functions. No string-concatenated
  `eval`, no `client.js` shim. JSON bodies parsed in Go and handed to the VM as values.
- **VM lifecycle**: a fresh goja VM per script. `client.global` lives on the Go side as
  JSON-able values, shared across requests and across files within one run. Top-level JS
  variables do NOT leak between scripts.
- **Script API (scope "c")**:
  - Response handler: `client.test`, `client.assert`, `client.log`,
    `client.global.{set,get,isEmpty,clear,clearAll}`, `client.setNextRequest` (restcli
    extension, not in ijhttp), `response.body`, `response.status`,
    `response.headers.{valueOf,valuesOf}`, `response.contentType.{mimeType,charset}`.
  - Pre-request (`< {% %}`): `request.variables.{set,get}`, `request.environment.get`,
    `client.global.*`, `client.log`.
  - Out of scope: `crypto`, `jsonPath`, `request.body/url/headers.getRaw()`,
    `response.body.onEachLine`, ES `import`.
- **`response.body`**: `application/json` or `*+json` → parsed object (on parse error fall
  back to string, never throw); binary media types (image/audio/video/font/multipart,
  non-text `application/*`) → array of byte values (M7, matches ijhttp); everything else
  (text, xml, html) → string.
- **Async**: drain goja's microtask/job queue after each script so `async`/`.then` work.
  No `setTimeout`, no network/fs/process access from JS.
- **Trust model**: scripts are trusted; only a per-script timeout (default 5 s, via
  `vm.Interrupt`).
- **Script errors** (syntax error, exception thrown outside `client.test`, timeout): the
  request is marked failed and appears in the report, subsequent requests still run, exit
  code ≠ 0. Exact report shape follows ijhttp.
- **Parser**: hand-written line-based parser (do not port JFlex). Supports `###`
  separators, `# @name`, `# @no-redirect`, `# @no-cookie-jar`, `# @no-log`, `{{var}}`,
  dynamic vars (`$uuid`, `$timestamp`, `$isoTimestamp`, `$randomInt`), body from file
  `< ./file`, multipart, inline scripts `> {% %}` / `< {% %}`, external scripts
  `> ./x.js` / `< ./x.js`. Relative paths resolve against the `.http` file's directory.
- **HTTP**: `net/http`; follow redirects by default, one cookie jar per run, HTTP/2,
  directives disable per request; `--insecure`; timeouts and redirect limits follow ijhttp
  defaults.
- **Env**: `http-client.env.json`, `http-client.private.env.json`, `$shared` env, `-V`
  overrides — precedence follows ijhttp. Private-value masking (old `-D` flag) is dropped.
- **CLI**: ijhttp-compatible flags (`--env-file`, `--private-env-file`, `--env`,
  `-V/--env-variables`, `-P/--private-env-variables`, `--report`, `--log-level`,
  `--insecure`, ...). Old restcli flags are dropped.
- **Verification**: golden tests compare **semantics** with ijhttp: ordered list of executed
  requests, per-test pass/fail by name, JUnit XML structure (timings stripped), exit code,
  final `client.global` values (printed via `client.log`). Never compare stdout byte for
  byte. Mock server = Go `httptest` on a fixed port. ijhttp output is recorded once via
  Docker and committed as snapshots; normal CI compares against snapshots without Docker;
  a scheduled CI job re-records with the latest ijhttp to detect drift.
- **Release**: v3.0.0 in this repo, goreleaser → GitHub Releases + Homebrew formula in `brew/`.

## Working rules for every milestone

- Each milestone ends with `go build ./... && go vet ./... && go test ./...` green.
- Write unit tests alongside code (table-driven). Use `testdata/` for fixtures.
- Commit at the end of each milestone on the current branch with a clear message.
- If an ijhttp behaviour is needed and unknown, check it with
  `docker run --rm -v "$PWD":/workdir jetbrains/intellij-http-client ...` and note the
  finding in `docs/ijhttp-notes.md`.

---

## M0 — Scaffold

- [x] `go mod init github.com/restcli/restcli`, add goja dependency (pinned to goja 447a94b, last commit requiring Go 1.25; newer goja needs Go 1.26)
- [x] Create package layout listed above with doc.go stubs; `cmd/restcli/main.go` prints version
- [x] `Makefile` with `build`, `test`, `lint` (go vet), `golden` targets (golden may be a stub)
- [x] New GitHub Actions workflow `go.yml`: build + vet + test on ubuntu/macos/windows
- [x] `.gitignore` entries for Go build output (`/dist`, `/bin`)
- [x] `docs/ijhttp-notes.md` created (empty template)

## M1 — Parser (`internal/parser`)

- [x] Data model: `File{Path, Requests}`, `Request{Name, Method, URL, HTTPVersion, Headers (ordered, multi-value), Body (inline | file ref | multipart parts), PreScript, ResponseScript (inline | file ref), Directives, Line}` (scripts are slices `PreScripts`/`ResponseScripts`; also `File.Variables` for `@x = y`)
- [x] `###` separators (with optional title text), comments `#` / `//`, `# @name X` and `### X` naming
- [x] Request line: method optional (default GET), URL, optional `HTTP/1.1|HTTP/2`; multi-line URL continuation (indented `?a=b` / `&c=d` lines)
- [x] Headers until blank line; body until next `###`, script block or EOF
- [x] Body `< ./file` reference; multipart (`boundary` from Content-Type, parts with headers and `< file` content)
- [x] Scripts: `< {% ... %}` pre-request (before request line), `> {% ... %}` response handler, `> ./file.js` / `< ./file.js` external; paths resolved relative to the .http file
- [x] Directives `# @no-redirect`, `# @no-cookie-jar`, `# @no-log`
- [x] Port all fixtures from `src/test/resources/requests/*.http` into `testdata/` and test they parse; add fixtures for each syntax above
- [x] Parser errors carry file + line

## M2 — Environment & variable substitution (`internal/env`)

- [x] Load `http-client.env.json` and `http-client.private.env.json` (explicit paths; ijhttp does NOT auto-discover — `env.Discover` exists, CLI decides in M6), `$shared` env merge (ijhttp CLI ignores `$shared`; restcli keeps it as lowest layer — documented divergence)
- [x] Precedence (verified, see notes) — actual ijhttp order: `request.variables` > in-file `@vars` (evaluated once per file) > `client.global` > `-P` > private env > `-V` > public env > `$shared`. `-V`/`-P` override only their own file, not the whole chain
- [x] `{{var}}` substitution in URL, headers, body (inline and file content — ijhttp substitutes files), multipart parts; segments concatenated without separator
- [x] Dynamic vars: `$uuid`/`$random.uuid`, `$timestamp` (seconds), `$isoTimestamp`, `$randomInt`, plus `$random.integer/float/alphabetic/alphanumeric/hexadecimal/email` — injectable clock/random for tests
- [x] Unresolved variable behaviour matches ijhttp: left as-is (no error); inside file vars → ""

## M3 — HTTP executor (`internal/httpexec`)

- [x] Build `*http.Request` from resolved request (incl. multipart encoding, file bodies)
- [x] Client options: `--insecure`, connect/read timeouts, redirect follow (limit per ijhttp: 25, then last 3xx returned; connect 3 s / socket read 10 s), per-request `@no-redirect`
- [x] Shared cookie jar per run, per-request `@no-cookie-jar` (ijhttp: stops storing response cookies; jar cookies still sent)
- [x] HTTP/2 support (default transport with `ForceAttemptHTTP2`)
- [x] Response model: status, ordered headers, raw body bytes, content-type (mime + charset), duration
- [x] Tests with `httptest` covering redirects, cookies, multipart, TLS-insecure

## M4 — Script engine (`internal/script`) — core of the rewrite

- [x] `Engine.RunResponseHandler(src, response, globals) *Result` and `Engine.RunPreRequest(src, requestVars, env, globals) *Result`; fresh goja VM per call (`script.FromScript` builds a `Source` with .http line mapping; `script.Store` = globals / request vars, an `env.Source`)
- [x] Native `client` object: `test(name, fn)` (records pass/fail + captured `client.log` lines + error message), `assert(cond, msg)` (throws AssertionFailure), `log(...)`, `global.{set,get,isEmpty,clear,clearAll}`, `setNextRequest(name)`
- [x] Native `response` object: `body` (JSON parse for `application/json` / `*+json`, fallback string), `status`, `headers.valueOf/valuesOf` (case-insensitive), `contentType.mimeType/charset`
- [x] Native `request` object for pre-request: `variables.set/get`, `environment.get`
- [x] Globals stored Go-side as JSON-able values (`goja.Value.Export` → normalize); round-trips objects/arrays/numbers/bools/strings
- [x] Microtask queue drained after script (test: `client.test` inside `Promise.resolve().then`, `async` function)
- [x] Per-script timeout via `vm.Interrupt` (default 5 s, configurable)
- [x] Error classification: syntax error, uncaught exception, timeout → `Result.Err` with message + line
- [x] ES6+ syntax test: arrow fns, `const/let`, template strings, destructuring, classes, spread
- [x] No `require`, no fs/network/process globals exposed (test that they are undefined)
- [x] Unit tests for every API above; port cases from `src/test/java/.../JsClientTest.kt`

## M5 — Runner (`internal/runner`)

- [x] Execute files in CLI order; requests sequentially; globals shared across all files in one run
- [x] Per request: pre-request script → resolve variables → HTTP → response handler
- [x] `setNextRequest(name)`: jump to named request within the current file after the handler finishes (match old Kotlin semantics in `HttpRequestFilesExecutor.kt`; unknown name → warning + continue in order, as the Kotlin code did; `_END_` stops the file; loop guard `MaxSteps`)
- [x] Script/HTTP errors mark the request failed and continue (failed pre-request script → request not sent)
- [x] Produce a run model: per file → per request → tests (name, passed, message, logs), errors, durations
- [x] Exit code: 0 all passed, non-zero otherwise (ijhttp: 1 on any failure)

## M6 — CLI & reporting (`internal/cli`, `internal/report`)

- [x] Flag parsing compatible with ijhttp (check `ijhttp --help` output via Docker and record in notes); positional `.http` files
- [x] `--log-level` (BASIC / HEADERS / VERBOSE or ijhttp equivalents), `@no-log` respected
- [x] Console output: request line, status, test ✓/✗ lines with colours (disabled when not a TTY / `NO_COLOR`), summary
- [x] `--report [dir]` writes JUnit XML matching ijhttp's structure (verified: testsuite per file, testcases per request incl. `Response`/`Response Handler`/`Pre-request Handler` pseudo cases)
- [x] `--version`, `--help`
- [x] Binary size check < 20 MB (`make build` prints size)

## M7 — Golden tests against ijhttp (`golden/`)

- [x] Mock server (`golden/mockserver`, Go `httptest` on fixed port) replacing httpbin endpoints used by fixtures: `/status/{code}`, `/get`, `/post`, `/headers`, `/redirect/{n}`, `/cookies/set`, `/json`, `/xml`, `/html`, `/bytes/{n}`, `/delay/{s}`, plus `+json` content type
- [x] Golden cases (`golden/cases/<name>/*.http` + env files) covering: every parser syntax, env precedence, dynamic vars (assert shape only), every script API, JSON/non-JSON bodies, malformed JSON, async tests, script syntax error, exception outside test, timeout, redirects, cookies, multipart, multiple files sharing globals, failing assertions
- [x] `make golden-record`: start mock server, run ijhttp in Docker (`--network host` or host.docker.internal), normalise output (strip timings, ports, UUIDs) → `golden/snapshots/<case>.json` + JUnit XML; commit snapshots
- [x] `make golden` / `go test ./golden/...`: run restcli binary on each case, normalise identically, compare semantically (request order, test name → pass/fail, JUnit structure, exit code, final globals)
- [x] Fix every divergence found in M1–M6 code; document intentional ones in `docs/ijhttp-notes.md`
- [x] Separate non-golden tests for `setNextRequest` (restcli-only)
- [x] CI: golden comparison in normal `go.yml`; new scheduled workflow `golden-rerecord.yml` (weekly) that re-records with latest ijhttp and fails / opens an issue on drift

## M8 — Release

- [x] `.goreleaser.yaml`: linux/darwin/windows × amd64/arm64, `CGO_ENABLED=0`, `-trimpath -ldflags "-s -w -X main.version=..."`
- [x] Replace `auto_release*.yml` workflows with a goreleaser workflow on tag `v*`
- [x] Update `brew/restcli` formula and `brew/package.sh` for Go binaries
- [x] Update `Dockerfile` to a scratch/distroless image with the static binary

## M9 — Cut over

- [x] Delete Kotlin/Gradle code (`src/`, `gradle*`, `build.gradle.kts`, `settings.gradle.kts`, old `gradle.yml`/`build.yml` workflows) (also `.run/` and the old screenshots)
- [x] Rewrite README: install, usage (ijhttp-compatible flags), supported script API, differences from ijhttp (`setNextRequest`, unsupported APIs), migration notes from restcli v2 flags
- [x] Tag-ready: version set to 3.0.0, CHANGELOG entry (module path `/v3`; Makefile version from `v3*` tags, default `3.0.0-dev`; goreleaser snapshot `3.0.0-SNAPSHOT-…`; first tag to push: `v3.0.0`)
