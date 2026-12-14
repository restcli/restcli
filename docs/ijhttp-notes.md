# ijhttp behaviour notes

Findings about JetBrains `ijhttp` (the reference implementation) that restcli must match.
Verify with:

```sh
docker run --rm -v "$PWD":/workdir jetbrains/intellij-http-client <args>
```

Record each finding with the ijhttp version it was checked against.

## Template

### <Topic>

- **ijhttp version**:
- **Command / fixture**:
- **Observed behaviour**:
- **restcli decision**: match / intentional divergence (why)

## Findings

### Parser: naming, body comments, URL continuation

- **ijhttp version**: 2026.3 (Docker `jetbrains/intellij-http-client`)
- **Command / fixture**: echo server + `--log-level VERBOSE` on a file with `### Title`,
  `# @name=eqname`, `# @name spacename`, body containing `# ...` and `// ...` lines,
  and an indented `?x=1` / `&y=2` continuation.
- **Observed behaviour**:
  - `### Title one` with no `@name` → request name `Title one` (JUnit classname `http.Title_one`).
  - `# @name=eqname` and `# @name spacename` both set the name.
  - Lines starting with `#` / `//` inside the body are sent as body text (not comments).
  - Trailing blank lines before `> {% %}` are dropped; body has no trailing newline
    (`line1\n# hash comment\n// slash comment\nline4`, Content-Length 43).
  - Indented `?x=1` / `&y=2` lines are joined to the URL without whitespace (`/c?x=1&y=2`).
- **restcli decision**: match.

### Environment files, precedence, substitution (M2)

- **ijhttp version**: 2026.3 (Docker `jetbrains/intellij-http-client`)
- **Command / fixture**: Go echo server on the host (`host.docker.internal:18089`) logging
  method/URL/headers/body; `.http` files setting `client.global` in a handler, `request.variables`
  in a pre-script, `@x = y` file variables, env files with `$shared`, `-V`/`-P` flags.
- **Observed behaviour**:
  - **No auto-discovery**: `-e dev` without `-v`/`-p` fails with "Environment files are not set
    while environment name passed", even when `http-client.env.json` is in the working dir.
    An env name missing from the files is silently ignored (placeholders stay unresolved).
    Without `-e`, `-V`/`-P` alone still work.
  - **`$shared` is ignored by the CLI** (public or private file): `{{s}}` defined only in
    `$shared` stays `{{s}}`.
  - **Precedence** (highest first): `request.variables` (pre-script) > in-file `@vars` >
    `client.global` > `-P` > private env file > `-V` > public env file. I.e. `-V` only
    overrides the public file and `-P` the private file; a private-file value beats `-V`;
    file vars beat `-V`/`-P`/globals.
  - **In-file variables** are evaluated once at the start of each file: `@g = {{gg}}` does
    not see a global set by an earlier request of the same file (but does see globals from
    earlier files); `@id = {{$uuid}}` is the same in every request of the file. Forward
    references between file vars work; unresolved refs (and self-references) inside a file
    var become `""` (`@u = U-{{undef}}` → `U-`).
  - **No recursive expansion**: env value `"R-{{pub}}"` and `request.variables.set("rv",
    "{{pub}}")` are inserted literally.
  - **Unresolved** `{{x}}` (and unknown dynamic vars like `{{$foo}}`) are left as-is — no
    error — in URL, headers and body (URL is then percent-encoded on the wire:
    `%7B%7Bx%7D%7D`). An unresolved var in the URL authority (`http://{{host}}/`) is a
    request error "Invalid URL".
  - `{{ v }}` (spaces inside braces) is resolved.
  - **Body files are substituted**: `< ./body.txt` content has `{{var}}` replaced, in plain
    and multipart bodies. `<@ ./file` is NOT special in the CLI (sent literally as body text).
  - **Body segments are concatenated without separator**: `line1\n< ./f\nline3\n< ./f` →
    `line1` + f + `line3` + f (no newlines added; the file's own trailing newline is kept).
  - Non-string env values: numbers/bools as literals; a `client.global` object is rendered as
    Jackson pretty JSON (`{\n  "x" : 1\n}`). An **array env value makes the request iterate**
    (`main_iteration_1`, `_2` …) — out of scope for restcli.
  - Dynamic vars: every occurrence is fresh. `$timestamp` = Unix **seconds**,
    `$isoTimestamp` = Java `Instant.toString()` UTC (`2026-12-14T04:05:08.496305959Z`),
    `$randomInt` 0..999, `$random.integer(10)` → 0..9, `$random.float(1,2)` → `1.5115032`
    (Java float), `$random.alphabetic(5)`, `$random.alphanumeric(5)`,
    `$random.hexadecimal(4)` (upper-case), `$random.email`, `$random.uuid`.
    `$exampleServer`, `$randomString` are unknown (left as-is).
  - Multipart is re-encoded: ijhttp generates its own boundary and adds per-part
    `content-length`, `content-type: */*; charset=UTF-8` (text) or `*/*` +
    `content-transfer-encoding: binary` (file parts). (For M3.)
  - Parser aside: `> {%` directly on the line after the request line (no blank line) is
    treated as a header by the CLI (request fails: invalid header name `> {%`).
- **restcli decision**: match everything above, except:
  - `$shared` **is** supported as the lowest layer (IDE behaviour; intentional divergence —
    it only resolves placeholders ijhttp would leave unresolved; keep it out of golden cases).
  - Env file auto-discovery: the CLI (M6) uses `env.Discover` next to the first file when
    `-e` is given without `-v`/`-p` (superset; see the M6 section).
  - Object key order in pretty JSON is sorted (Go maps), Jackson keeps insertion order.
  - Body-file content that is not valid UTF-8 is sent verbatim (no substitution).

### HTTP executor: defaults, redirects, cookies, multipart, timeouts (M3)

- **ijhttp version**: 2026.3 (Docker `jetbrains/intellij-http-client`)
- **Command / fixture**: Go server on `host.docker.internal:18089` with `/redir/N?code=C`
  chains, `/setcookie`, `/sleep/N`; `ijhttp --help`; `-L VERBOSE`; results read back via
  `client.test("<status>", …)` names in the JUnit report (`client.log` is not printed by the CLI).
- **Observed behaviour**:
  - CLI defaults: `--connect-timeout` 3000 ms, `-t/--socket-timeout` 10000 ms (per socket
    read). A read timeout is a request error ("Unable to get response … ReadTimeoutException"):
    no response handler runs, run fails, later requests still run.
  - **Redirects**: followed by default, max **25**. `/redir/30` sends 26 requests and the last
    `302` is returned as the response (no error, empty body). `@no-redirect` returns the 3xx.
    307 keeps method + body. 302 after POST switches to GET but (Apache client quirk) still
    sends the original body + Content-Type.
  - **Cookies**: one jar per run, shared across files. `@no-cookie-jar` only stops **storing**
    cookies from that response; cookies already in the jar are still sent.
  - **Default request headers**: `User-Agent: IntelliJ HTTP Client/CLI 2026.3`, `Accept: */*`,
    `Accept-Encoding: br, deflate, gzip, x-gzip`. A user header replaces the default (a user
    `Accept-Encoding: gzip` was sent as `gzip,gzip`).
  - Request target forms: `GET /path` + `Host: h:p` → `http://h:p/path`; `GET h:p/path` →
    `http://h:p/path`.
  - File body (`< ./f`) gets no Content-Type.
  - **Multipart** is re-encoded with a generated boundary (Content-Type rewritten, sent
    chunked). Part header names lower-case, user headers first, then `content-length`,
    `content-type` (user value, else `*/*; charset=UTF-8` for text / `*/*` for file parts),
    then `content-transfer-encoding: binary` for file parts.
  - `HTTP/2` on `http://` sends an h2c `Upgrade` and falls back to HTTP/1.1; plain requests
    are HTTP/1.1 on cleartext.
- **restcli decision**: match, except (intentional, documented):
  - User-Agent default is `restcli` (configurable via `httpexec.Options.UserAgent`);
    Accept-Encoding is left to net/http (`gzip`, transparently decoded; gzip/deflate also
    decoded when the user sets the header). No brotli.
  - 302/303 after POST drops the body (net/http); ijhttp keeps it.
  - Multipart keeps the user's boundary (header stays valid; servers don't care) and is
    sent with Content-Length.
  - No h2c upgrade: cleartext is always HTTP/1.1; HTTP/2 is negotiated via ALPN over TLS
    (default); `HTTP/1.1` on the request line forces HTTP/1.1.
  - Response headers are exposed ordered by canonical name (net/http loses wire order);
    repeated fields keep their order. Lookups are case-insensitive.

### Script engine: response handler, pre-request, globals (M4)

- **ijhttp version**: 2026.3 (Docker `jetbrains/intellij-http-client`)
- **Command / fixture**: Go server on `host.docker.internal:18090` returning a chosen
  Content-Type/body; observations encoded in `client.test` names and read back from the
  JUnit report (`--report`).
- **Observed behaviour**:
  - **`response.body`**: `application/json` and `*/*+json` (e.g. `application/vnd.api+json`,
    `application/problem+json`) → parsed (`42` → number); malformed JSON → the raw string
    (no error); empty JSON body → `null`; `text/json`, text, xml → string.
  - **`response.contentType`**: `mimeType` without params; `charset` is the Java canonical
    name (`charset=utf-8` → `UTF-8`), `""` when absent. `response.status` is a number.
  - **Headers**: `valueOf`/`valuesOf` are case-insensitive; `valueOf(missing)` → `null`,
    `valuesOf(missing)` → `[]`, `valuesOf` keeps repeated values in order.
  - **`client.global`**: `get(missing)` → `undefined`. Objects/arrays/numbers/bools
    round-trip as their JS types into later requests (not strings). `set(k, null)` /
    `set(k, undefined)` leaves `k` unset (`isEmpty()` stays true). An object obtained via
    `get` (or passed to `set`) is live: mutating it after `set` changes the stored value.
  - **Pre-request**: `request.variables.get(missing)` → `undefined`;
    `request.environment.get(missing)` → `null`. `request` is also defined in handlers.
  - **Failed `client.test`** → JUnit `<failure type="Error" message="…">` where message is
    `AssertionError: <msg>` (`client.assert(false)` without message → `AssertionError: Assert
    failed`), `Error: <msg>` for thrown errors, the bare value for `throw "str"`, followed by
    a stack (`:anonymous (at /workdir/a.http:<line>)`, real .http line numbers).
    Later tests still run. `client.test("name")` without a function passes. Two tests with
    the same name in one handler appear once in the report.
  - **Exception outside `client.test`** (throw, `client.assert(false)`, ReferenceError):
    the script stops; the report shows only `Response Handler` as failed
    (`Error: outside boom\n  :module:eval (at /workdir/a.http:64)`) and **drops all
    `client.test` results of that handler**, even passed ones before the throw. Later
    requests still run.
  - **Syntax error** → `Response Handler` failure `SyntaxError: … expected BindingIdentifier
    …`, later requests run.
  - Each request in the report gets `Response` and `Response Handler` (and
    `Pre-request Handler` when a pre-script exists) pseudo-testcases, classname
    `http.<request name>`. Exit code 1 when any test or handler failed.
  - **Async**: tests inside `Promise.then` / `async` functions run after the synchronous
    part, in microtask order (`sync-last`, `in-then`, `in-async`).
  - **Exception in a pre-request script** crashes the whole ijhttp run (stack trace, exit 1,
    no report).
  - Globals in the GraalVM context: `require`/`process` undefined, but `console` (object)
    and `setTimeout` (function) exist. `client.log` output is not printed by the CLI (also
    not in failures), so its formatting could not be observed.
- **restcli decision**: match, except:
  - `Result` keeps tests recorded before an outside exception; the reporter (M6) must drop
    them to match ijhttp.
  - A pre-request exception is a normal script error (request failed, run continues),
    not a crash.
  - No `setTimeout`/timers (design decision); `console.log/info/warn/error/debug` exist
    and write to `client.log`. `client.log(a, b)` joins args with a space; objects/arrays are
    printed as JSON.
  - `request` is only exposed to pre-request scripts (design scope).
  - Unhandled promise rejections are reported as an exception (`Uncaught (in promise) …`);
    ijhttp behaviour not checked.
  - Charset canonicalisation is approximate (upper-case; `utf8`→`UTF-8`, `latin1`→
    `ISO-8859-1`, `windows-*` lower-case).
  - Stored global objects are re-created from JSON, so key order in a later script is
    sorted (Go maps); `response.body` keeps wire key order (parsed with the VM's
    `JSON.parse` after Go-side validation).

### Runner (M5)

- **restcli decision** (restcli-only / divergences):
  - `client.setNextRequest(name)` jumps to the first request named `name` in the current
    file after the handlers finish; `_END_` stops the file; an unknown name is a warning
    and execution continues in order (Kotlin behaviour). A per-file step limit
    (`runner.DefaultMaxSteps`) stops setNextRequest cycles and fails the file.
  - A failed pre-request script (or missing external script) marks the request failed and
    the request is **not sent**; ijhttp crashes the whole run instead.
  - Exit code 1 when any file fails to parse, any request fails (resolve/transport error,
    script error, failed test); 0 otherwise.

### CLI flags, console output, JUnit report (M6)

- **ijhttp version**: 2026.3 (Docker `jetbrains/intellij-http-client`)
- **Command / fixture**: `ijhttp --help`; Go echo server on `host.docker.internal:18091`;
  files with passing/failing tests, an outside exception, a pre-request script, an
  unreachable host, `@no-log`, odd request names; `--report`, `-L HEADERS|VERBOSE`.
- **Observed behaviour**:
  - **Flags** (picocli): `files...` (required; missing → "Missing required parameter:
    'files'", usage, exit 2; unknown option → "Unknown option", exit 2; `-h` is unknown),
    `--connect-timeout=<ms>` (3000), `-D/--docker-mode` (localhost → host.docker.internal),
    `-e/--env`, `--insecure`, `--js=graalvm|rhino`, `-L/--log-level=BASIC|HEADERS|VERBOSE`,
    `--no-progress`, `-p/--private-env-file`, `-P/--private-env-variables=k=v` (repeatable),
    `--proxy=scheme://login:password@host:port` (`socks` or `http`), `-r/--report[=dir]`,
    `-t/--socket-timeout=<ms>` (10000), `-v/--env-file`, `-V/--env-variables=k=v`
    (repeatable), `--version` (prints JVM/OS info). Options and files may be interleaved.
  - **`--report`** takes an optional value and picocli consumes the next non-option
    argument: `--report a.http b.http` uses `a.http` as the report dir. Without a value the
    dir is `reports`. The file is `<dir>/report.xml`. The dir is created with
    `createDirectory` (parent must exist).
  - **JUnit shape**: `<testsuites tests="N" name="IntelliJ IDEA HTTP Client">` (no
    failures/time attributes) → one `<testsuite tests failures errors="0" skip="0"
    name="<file base name without .http>">` per file (`sub/d.e.http` → `d.e`) → per request,
    in order: `Pre-request Handler` (only if a pre-script exists), `Response`, each
    `client.test` (duplicate names once), `Response Handler` (always, even without a
    handler, `time="0.0"`). A transport error → only `Response` with
    `<failure type="Error" message="<exception>"/>`, no handler case. Classname
    `http.<name>`, unnamed requests `#<1-based index>`; every char outside `[A-Za-z0-9_-]`
    becomes `_` (`get-user.v2 (x)/ü` → `get-user_v2__x___`, `#3` → `_3`). `time` is
    seconds as a Java double (`0.389`, `0.0`). Failure messages are multi-line (`&#10;`).
  - **Console**: `Request '<name>' METHOD url` per request, `Failed <file>#<idx> <test>` +
    message on failed tests, `Failed Response Handler for <file>#<idx>`, `Unable to get
    response for <file>#<idx>:` on transport errors, then
    `N requests completed, M have failed tests` (M = requests with any failure) and
    `RUN SUCCESSFUL` / `RUN FAILED`. Passing tests are not printed. `-L HEADERS` adds
    `= request =>` / `<= response =` header blocks, `-L VERBOSE` adds the request line,
    bodies and `Response code: 200 (OK); Time: …`. **`@no-log` is ignored by the CLI**
    (details still printed).
- **restcli decision**: match flags and JUnit structure, except (intentional):
  - `--report <x>` does not consume `<x>` when it ends with `.http`/`.rest` (ijhttp would
    use it as a directory and fail); the report dir is created with parents.
  - `-e` without `-v`/`-p` auto-discovers `http-client.env.json` /
    `http-client.private.env.json` next to the first file (env.Discover) instead of
    erroring; if none exist the ijhttp error is kept (exit 1).
  - `-D/--docker-mode` and `--js` are accepted with a warning and ignored; `--no-progress`
    is a no-op (no progress bar). `-h/--help` added. `--version` prints `restcli <version>`.
    `-L` is case-insensitive. Timeouts of 0 mean "no timeout". `--proxy` supports
    `http`, `https`, `socks`/`socks5` (Go's transport).
  - Console is restcli's own format (not compared byte-for-byte): request line, details
    per `-L`, status line, `✓`/`✗` per test, failing pseudo cases, `client.log` lines
    (`│ …`, ijhttp does not print them), same two summary lines. Colours only on a TTY
    without `NO_COLOR` / `TERM=dumb`. `@no-log` suppresses the header/body details.
  - JUnit: `encoding/xml` writes `<x></x>` instead of `<x/>` and `&#xA;` instead of
    `&#10;`; testcase times other than `Response` are `0.0`. Stack lines in failure
    messages are approximations (`  :anonymous (at <abs file>:<line>)` for tests,
    `  :module:eval (at …)` for handler exceptions); ijhttp adds engine-internal frames.
    restcli-only cases: an unparsable file → testcase `Parse` (failed), an aborted file
    (setNextRequest step limit, Ctrl-C) → testcase `Run` (failed); a failed pre-request
    script → only `Pre-request Handler` (failed), the request is not sent.

### Golden recording (M7)

- **ijhttp version**: 2026.3 (Docker `jetbrains/intellij-http-client`)
- **Command / fixture**: `make golden-record` (cases in `golden/cases/`, snapshots in
  `golden/snapshots/`).
- **Observed behaviour** (new findings, not yet matched by restcli):
  - `response.body` for `application/xml` and `application/octet-stream` is an **object**
    (`typeof` → `"object"`), not a string; `text/plain` / `text/html` are strings.
  - `@no-cookie-jar`: cookies set by a 3xx response **are** sent on the followed redirect
    hop (`/cookies/set?c=3` → `/cookies` sees `c`), but are not kept in the jar afterwards.
  - `client.global.isEmpty()` returned `false` both before any `set` and right after
    `clearAll()` (the stored keys are gone: `get` → `undefined`).
  - Read timeout → only a `Response` testcase failed with
    `io.netty.handler.timeout.ReadTimeoutException`; script syntax errors carry a GraalJS
    message (`SyntaxError: <file>:13:0 Expected } but found eof`).
  - Probe (2026.3, `typeof`/`Array.isArray` per `Content-Type`): XML (`application/xml`,
    `text/xml`, `*+xml`) → a GraalJS DOM document (`XmlDomDocument`: `documentElement`,
    `getElementsByTagName(..).item(i)`, `xpath(doc, expr)` global; `JSON.stringify` → `{}`).
    Binary → a JS array of unsigned byte values (`[64,22,147,56]`): `image/*`, `audio/*`,
    `font/*`, `multipart/*`, `application/octet-stream|pdf|zip|grpc|protobuf|x-unknown`
    **and `application/javascript`**. Strings: no content type, `text/*` (incl. `text/csv`,
    `text/html`), `application/x-www-form-urlencoded|x-yaml|graphql`, malformed `*+json`.
    Odd: `application/x-ndjson` and `text/event-stream` also gave a (non-array) object.
- **restcli decision** (`go test ./golden/...` compares restcli with the snapshots;
  intentional differences are listed per case in `golden/cases/<case>/known-diff.json`):
  - **Matched**: binary bodies are an array of byte values 0–255 (`isBinaryMime`:
    image/audio/video/font/multipart and `application/*` except JSON/XML/`+json`/`+xml`
    and known text formats). `@no-cookie-jar` now sends cookies set during the request's
    own redirect chain (per-request overlay jar), still never stores them.
  - **Intentional** (allowlisted):
    - XML stays a **string** (no DOM / `xpath()`): out of scope for now (spec decision),
      `bodies` → `http.xml/xml string` ignored. Candidate for a later milestone.
    - `application/javascript` (and other text-like `application/*` subtypes) stay a
      string; ijhttp's byte array for JS looks accidental. Not in a golden case.
    - `client.global.isEmpty()` returns the real state; ijhttp always returns `false`
      (bug, not copied): `script-api` → `isEmpty initially`, `isEmpty after clearAll`.
    - Error message text is engine-specific: only the error class is compared for
      `script-errors` → `type error` (GraalJS `of null` vs goja `of undefined`) and the
      syntax-error `Response Handler`; transport errors only pass/fail (`timeout` →
      `http.slow/Response`: Netty `ReadTimeoutException` vs Go `i/o timeout`).
