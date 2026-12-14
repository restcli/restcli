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
