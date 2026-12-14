<!-- ALL-CONTRIBUTORS-BADGE:START - Do not remove or modify this section -->
[![All Contributors](https://img.shields.io/badge/all_contributors-9-orange.svg?style=flat-square)](#contributors-)
<!-- ALL-CONTRIBUTORS-BADGE:END -->
<h1 align="center">
  <br>
  <a href="https://github.com/restcli/restcli"><img src="images/logo.png" alt="restcli" width="200"></a>
  <br>
  restcli
  <br>
</h1>

<h4 align="center">Run <a href="https://www.jetbrains.com/help/idea/http-client-in-product-code-editor.html">JetBrains HTTP Client</a> <code>.http</code> files from the command line. A drop-in replacement for <code>ijhttp</code> in one static binary.</h4>

<p align="center">
  <a href="https://github.com/restcli/restcli/releases/"><img src="https://img.shields.io/github/v/release/restcli/restcli" alt="release"></a>
  <a href="https://github.com/restcli/restcli/blob/master/LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="license"></a>
  <a href="https://paypal.me/quangson8128"><img src="https://img.shields.io/badge/$-donate-ff69b4.svg?maxAge=2592000&amp;style=flat" alt="donate"></a>
</p>

restcli runs the `.http` / `.rest` files you write in IntelliJ IDEA (or any JetBrains IDE)
in CI. It accepts the same flags as JetBrains `ijhttp`, runs the same response handler
scripts, and writes the same JUnit XML report, but it is a single static Go binary
(about 14 MB): no Java, no JVM start-up, no Docker required.

- Same command line as `ijhttp` (`-e`, `-v`, `-p`, `-V`, `-P`, `-L`, `--report`, ...)
- JavaScript response handlers and pre-request scripts (ES2015+, `async`/`Promise`)
- `http-client.env.json` / `http-client.private.env.json` with ijhttp's precedence rules
- JUnit report with ijhttp's structure, exit code `1` on any failure
- Behaviour checked against recorded `ijhttp` runs on every commit (golden tests)
- Extras: `client.setNextRequest`, env file auto-discovery, `$shared` env, `console.*`

## Install

**GitHub releases**: download the archive for your platform (Linux, macOS, Windows;
amd64 or arm64) from the [releases page](https://github.com/restcli/restcli/releases),
unpack it and put `restcli` on your `PATH`.

```sh
VERSION=3.0.0
curl -sSL "https://github.com/restcli/restcli/releases/download/v${VERSION}/restcli_${VERSION}_linux_amd64.tar.gz" \
  | tar -xz restcli
sudo mv restcli /usr/local/bin/
```

**Homebrew** (macOS, Linux): every release has a `restcli.rb` formula attached.

```sh
curl -sSLO https://github.com/restcli/restcli/releases/latest/download/restcli.rb
brew install --formula ./restcli.rb
```

**Docker**: build the distroless image from this repository and mount your files.

```sh
docker build --build-arg VERSION=3.0.0 -t restcli .
docker run --rm -v "$PWD:/work" -w /work restcli -e dev api.http
```

**Go** (1.25 or newer):

```sh
go install github.com/restcli/restcli/v3/cmd/restcli@latest
```

## Usage

```
restcli [options] files...
```

Files run in the order given, requests run top to bottom, and `client.global` is shared by
all files of one run.

| Option | Meaning |
|---|---|
| `-e, --env=<name>` | Environment name in the env files |
| `-v, --env-file=<file>` | Public env file (`http-client.env.json`) |
| `-p, --private-env-file=<file>` | Private env file (`http-client.private.env.json`) |
| `-V, --env-variables=<key=value>` | Public variable, repeatable |
| `-P, --private-env-variables=<key=value>` | Private variable, repeatable |
| `-L, --log-level=<level>` | `BASIC` (default), `HEADERS` or `VERBOSE` |
| `-r, --report[=<dir>]` | Write a JUnit report to `<dir>/report.xml` (default dir `reports`) |
| `--insecure` | Accept any TLS certificate |
| `--proxy=<url>` | Proxy `scheme://login:password@host:port` (`http`, `https`, `socks`) |
| `--connect-timeout=<ms>` | Connect timeout, default 3000 (0 = none) |
| `-t, --socket-timeout=<ms>` | Socket read timeout, default 10000 (0 = none) |
| `-D, --docker-mode`, `--js`, `--no-progress` | Accepted for ijhttp compatibility, ignored |
| `--version`, `-h, --help` | Print version / help |

Exit code: `0` when every request and test passed, `1` on any failure, `2` on usage errors.

```sh
# Use the dev environment from env files next to api.http, write reports/report.xml
restcli -e dev --report api.http

# Explicit env files and overrides, as with ijhttp
restcli -v http-client.env.json -p http-client.private.env.json -e staging \
  -V host=https://staging.example.com -P token="$TOKEN" -L HEADERS a.http b.http
```

Example `.http` file:

```http
@base = {{host}}/api

### Log in
# @name login
POST {{base}}/login
Content-Type: application/json

{"user": "{{user}}", "password": "{{password}}"}

> {%
  client.test("logged in", () => {
    client.assert(response.status === 200, "status " + response.status);
  });
  client.global.set("token", response.body.token);
%}

### Profile
< {% request.variables.set("ts", Date.now().toString()); %}
GET {{base}}/me?ts={{ts}}
Authorization: Bearer {{token}}

> ./checks/profile.js
```

Supported syntax: `###` separators (with titles), `# @name`, `# @no-redirect`,
`# @no-cookie-jar`, `# @no-log`, in-file variables `@x = y`, `{{var}}` in URL, headers and
bodies (including body files), dynamic variables (`$uuid`, `$timestamp`, `$isoTimestamp`,
`$randomInt`, `$random.uuid|integer|float|alphabetic|alphanumeric|hexadecimal|email`),
multi-line URLs, `HTTP/1.1` / `HTTP/2`, body from file `< ./body.json`, multipart bodies,
inline scripts `> {% %}` / `< {% %}` and external scripts `> ./x.js` / `< ./x.js` (paths are
relative to the `.http` file).

## Script API

Scripts run in [goja](https://github.com/dop251/goja), an ES2015+ engine: arrow functions,
classes, destructuring, template strings, `async`/`await` and promises work. Each script
gets a fresh VM (top-level variables do not leak between scripts) and has a 5 s timeout.
There is no `require`, `import`, file system, network, process or timer access.

**Response handler** (`> {% ... %}`):

| API | Notes |
|---|---|
| `client.test(name, fn)` | Records a test; a throw or failed assert inside fails it |
| `client.assert(cond, message?)` | Throws an assertion error when `cond` is falsy |
| `client.log(...args)` | Log line (printed by restcli, objects as JSON) |
| `client.global.set/get/isEmpty/clear/clearAll` | Values shared across requests and files; objects, arrays, numbers and booleans keep their type |
| `client.setNextRequest(name)` | restcli extension, see below |
| `response.status` | Number |
| `response.body` | Parsed value for `application/json` and `*+json` (string if malformed); array of byte values for binary types (images, `application/octet-stream`, ...); string otherwise |
| `response.headers.valueOf(name)` / `valuesOf(name)` | Case-insensitive; `null` / `[]` when missing |
| `response.contentType.mimeType` / `.charset` | |

**Pre-request script** (`< {% ... %}`): `request.variables.set(name, value)` /
`get(name)`, `request.environment.get(name)`, `client.global.*`, `client.log`.

Not supported: `crypto`, `jsonPath`, `xpath` and the XML DOM, `request.body/url/headers`
(`getRaw()` etc.), `response.body.onEachLine`, ES modules.

## restcli extensions

- **`client.setNextRequest(name)`**: after the current handler, jump to the first request
  named `name` (`# @name` or `### name`) in the same file. `_END_` stops the file. An unknown
  name prints a warning and execution continues in order. A step limit stops endless loops.

  ```http
  ### poll
  GET {{host}}/job/{{id}}

  > {%
    if (response.body.state !== "done") client.setNextRequest("poll");
  %}
  ```

- **Env file auto-discovery**: with `-e` but without `-v`/`-p`, restcli uses
  `http-client.env.json` and `http-client.private.env.json` next to the first file
  (ijhttp exits with an error).
- **`$shared` environment**: values under `"$shared"` in the env files are the lowest
  layer, as in the IDE (the ijhttp CLI ignores them).
- **`console.log/info/warn/error/debug`**: same as `client.log`.
- A failing pre-request script marks the request failed, skips it, and the run continues
  (ijhttp aborts the whole run).

## Differences from ijhttp

Details are in [docs/ijhttp-notes.md](docs/ijhttp-notes.md).

| Area | ijhttp | restcli |
|---|---|---|
| JS engine | GraalJS | goja (error messages and stack lines differ; the error class matches) |
| XML responses | DOM document + `xpath()` | String |
| `application/javascript` body | Byte array | String |
| `client.global.isEmpty()` | Always `false` | Real state |
| `client.log` output | Not printed | Printed under the request |
| `$shared` env | Ignored | Lowest layer |
| `-e` without env files | Error | Auto-discovers files next to the first `.http` file |
| Exception in pre-request script | Aborts the run | Request failed, run continues |
| Array env values (request iteration) | Supported | Not supported |
| `@no-log` | Ignored by the CLI | Hides header/body details |
| `--report a.http` | Uses `a.http` as the report dir | Treats `.http`/`.rest` as a file; creates parent dirs |
| `-D`, `--js` | Docker mode / engine choice | Accepted and ignored |
| Console format | ijhttp's | Own format, same summary lines (`RUN SUCCESSFUL` / `RUN FAILED`) |
| JUnit XML | | Same structure; `<x></x>` instead of `<x/>`; extra `Parse` / `Run` cases for unparsable files and aborted runs |

## Migrating from restcli v2

restcli 3 needs no Java: replace `java -jar restcli.jar` with `restcli`. Flags changed to
match ijhttp:

| v2 | v3 |
|---|---|
| `-e, --env` | `-e, --env` (unchanged) |
| `-d, --env-dir=<dir>` | `-v <dir>/http-client.env.json -p <dir>/http-client.private.env.json`, or nothing when the files are next to the first `.http` file |
| `-G, --global-env=k=v` | `-V k=v` |
| `-P, --private-env=k=v` | `-P k=v` (same short flag, long name `--private-env-variables`) |
| `-l, --log-level=NONE\|BASIC\|HEADERS\|BODY` | `-L BASIC\|HEADERS\|VERBOSE` (`BODY` → `VERBOSE`; `NONE` dropped) |
| `-t, --timeout=<ms>` | `-t, --socket-timeout=<ms>` and `--connect-timeout=<ms>` |
| `-k, --insecure` | `--insecure` |
| `-D, --decorator` | Dropped (no private value masking); `-D` is now ijhttp's ignored `--docker-mode` |
| `-V, --version` | `--version` (`-V` now sets env variables) |
| JUnit report always written | `--report[=<dir>]` |

Scripts written for v2 keep working, including `client.setNextRequest`. A failing script
no longer stops the run; the exit code is `1` when anything failed.

## Development

Requires Go 1.25+.

```sh
make build          # bin/restcli (static, size checked < 20 MB)
make test           # go test ./... (includes the golden comparison)
make lint           # go vet ./...
make golden         # compare restcli with the recorded ijhttp snapshots
make golden-record  # re-record snapshots with ijhttp (needs Docker)
make dist           # goreleaser snapshot build of all platforms (needs goreleaser)
```

Layout: `cmd/restcli` (main), `internal/{parser,env,httpexec,script,runner,report,cli}`,
`golden/` (mock server, cases, snapshots), `testdata/`. Releases are built by goreleaser
when a `v*` tag is pushed (see [CHANGELOG.md](CHANGELOG.md)).

## Support

If you need help, please [file an issue](https://github.com/restcli/restcli/issues/new).
Small PRs are welcome; for larger ones please open an issue to discuss first.

Thanks to JetBrains for a [free open source license](https://www.jetbrains.com/community/opensource/#support).

## License

[MIT](LICENSE) © 2020 Duong Quang Son

## Contributors ✨

Thanks goes to these wonderful people ([emoji key](https://allcontributors.org/docs/en/emoji-key)):

<!-- ALL-CONTRIBUTORS-LIST:START - Do not remove or modify this section -->
<!-- prettier-ignore-start -->
<!-- markdownlint-disable -->
<table>
  <tr>
    <td align="center"><a href="https://github.com/martinqvistgard"><img src="https://avatars2.githubusercontent.com/u/703595?v=4?s=100" width="100px;" alt=""/><br /><sub><b>Martin Qvistgård</b></sub></a><br /><a href="#userTesting-martinqvistgard" title="User Testing">📓</a></td>
    <td align="center"><a href="https://medium.com/@willitheowl"><img src="https://avatars2.githubusercontent.com/u/1067460?v=4?s=100" width="100px;" alt=""/><br /><sub><b>Robert Jack Will</b></sub></a><br /><a href="#ideas-matey-jack" title="Ideas, Planning, & Feedback">🤔</a></td>
    <td align="center"><a href="https://github.com/gsobczyk"><img src="https://avatars2.githubusercontent.com/u/1021528?v=4?s=100" width="100px;" alt=""/><br /><sub><b>gsobczyk</b></sub></a><br /><a href="https://github.com/restcli/restcli/commits?author=gsobczyk" title="Code">💻</a></td>
    <td align="center"><a href="https://github.com/pil0t"><img src="https://avatars3.githubusercontent.com/u/820134?v=4?s=100" width="100px;" alt=""/><br /><sub><b>Vlad</b></sub></a><br /><a href="#userTesting-pil0t" title="User Testing">📓</a></td>
    <td align="center"><a href="https://github.com/npeters"><img src="https://avatars2.githubusercontent.com/u/935249?v=4?s=100" width="100px;" alt=""/><br /><sub><b>Nicolas Peters</b></sub></a><br /><a href="https://github.com/restcli/restcli/commits?author=npeters" title="Code">💻</a></td>
    <td align="center"><a href="https://github.com/xargon180"><img src="https://avatars2.githubusercontent.com/u/36171927?v=4?s=100" width="100px;" alt=""/><br /><sub><b>xargon180</b></sub></a><br /><a href="https://github.com/restcli/restcli/commits?author=xargon180" title="Code">💻</a></td>
    <td align="center"><a href="https://github.com/cylonid"><img src="https://avatars.githubusercontent.com/u/12037864?v=4?s=100" width="100px;" alt=""/><br /><sub><b>Hannes U.</b></sub></a><br /><a href="https://github.com/restcli/restcli/commits?author=cylonid" title="Code">💻</a></td>
  </tr>
  <tr>
    <td align="center"><a href="https://github.com/sbenoistmics"><img src="https://avatars.githubusercontent.com/u/83581282?v=4?s=100" width="100px;" alt=""/><br /><sub><b>sbenoistmics</b></sub></a><br /><a href="https://github.com/restcli/restcli/commits?author=sbenoistmics" title="Code">💻</a></td>
    <td align="center"><a href="https://github.com/karian7"><img src="https://avatars.githubusercontent.com/u/247208?v=4?s=100" width="100px;" alt=""/><br /><sub><b>Kwangsu Kim</b></sub></a><br /><a href="https://github.com/restcli/restcli/commits?author=karian7" title="Code">💻</a></td>
  </tr>
</table>

<!-- markdownlint-restore -->
<!-- prettier-ignore-end -->

<!-- ALL-CONTRIBUTORS-LIST:END -->

This project follows the [all-contributors](https://github.com/all-contributors/all-contributors) specification. Contributions of any kind welcome!
