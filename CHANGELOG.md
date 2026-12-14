# Changelog

All notable changes to restcli are documented here. Versions follow
[Semantic Versioning](https://semver.org/).

## [3.0.0] - unreleased

restcli 3 is a complete rewrite in Go. It is a drop-in replacement for JetBrains
`ijhttp` (the HTTP Client CLI) and ships as a single static binary: no Java, no JVM.

### Added

- Single static binary (Linux, macOS, Windows; amd64 and arm64), distroless Docker image,
  Homebrew formula attached to each GitHub release, `go install` support.
- ijhttp-compatible command line: `-e/--env`, `-v/--env-file`, `-p/--private-env-file`,
  `-V/--env-variables`, `-P/--private-env-variables`, `-L/--log-level`, `-r/--report`,
  `--insecure`, `--proxy`, `--connect-timeout`, `-t/--socket-timeout`; `-D/--docker-mode`,
  `--js` and `--no-progress` are accepted and ignored.
- JUnit XML report (`--report`) with the same structure as ijhttp's.
- JavaScript engine [goja](https://github.com/dop251/goja) (ES2015+, `async`/`Promise`)
  with the ijhttp script API: `client.test/assert/log/global`, `response.body/status/headers/
  contentType`, pre-request scripts with `request.variables` and `request.environment`.
- `.http` syntax: `###` separators, `# @name`, `# @no-redirect`, `# @no-cookie-jar`,
  `# @no-log`, in-file `@var = value`, dynamic variables (`$uuid`, `$timestamp`,
  `$isoTimestamp`, `$randomInt`, `$random.*`), body from file, multipart, inline and external
  pre-request/response scripts.
- Environment precedence identical to ijhttp; restcli extras: `$shared` environment,
  auto-discovery of `http-client.env.json` / `http-client.private.env.json` next to the
  first file when only `-e` is given, `console.*` in scripts.
- `client.setNextRequest(name)` (restcli extension, kept from v2).
- Golden tests that compare restcli with recorded ijhttp runs, re-recorded weekly in CI.

### Changed

- Exit code: `0` when everything passed, `1` on any failure, `2` on usage errors.
- A failing script no longer aborts the run: the request is marked failed and the next
  requests still run.
- Console output follows ijhttp's structure (request line, failed tests, summary).

### Removed

- Kotlin/GraalJS implementation and the Java requirement.
- restcli v2 flags: `-G/--global-env` (use `-V`), `-P/--private-env` (now ijhttp's
  `-P/--private-env-variables`), `-d/--env-dir` (use `-v`/`-p`, or rely on
  auto-discovery), `-D/--decorator` (private value masking dropped), `-l/--log-level`
  (use `-L` with `BASIC|HEADERS|VERBOSE`), `-t/--timeout` (now `-t/--socket-timeout`, plus
  `--connect-timeout`), `-k` (use `--insecure`), `-V/--version` (use `--version`).

## [2.0.1] and earlier

Kotlin implementation; see the [GitHub releases](https://github.com/restcli/restcli/releases).
