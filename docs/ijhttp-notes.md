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
  - Env file auto-discovery is offered as `env.Discover` but the CLI (M6) should follow
    ijhttp (error on `-e` without files) unless a decision is made otherwise.
  - Object key order in pretty JSON is sorted (Go maps), Jackson keeps insertion order.
  - Body-file content that is not valid UTF-8 is sent verbatim (no substitution).
