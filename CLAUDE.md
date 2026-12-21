# CLAUDE.md

Kemory CLI, a Go program. Code lives in `cmd/kemory` and `internal/`.
`CONTRIBUTING.md` is the source for the rules below; read it before a change.

## Architecture

Packages form layers and an import may only point down. The full table is in
`CONTRIBUTING.md#architecture`; in short:

- `cmd/kemory` imports `cli`. Only `cli` wires packages together, and nothing
  imports `cli`.
- `bridge` imports `api`, `auth`, `config`, `residency`, `version`.
- `api` imports `auth`, `config`, `exits`, `residency`, `version`.
- `auth` imports `config`, `exits`. `hosts` imports `jsonedit`.
- `config`, `exits`, `hook`, `jsonedit`, `releases`, `render`, `residency`,
  `ui`, `version` are leaves: pass them what they need as arguments.

To add an import the table forbids, change the table in the same PR.

## Commands

- `make test` runs `go test -race ./...`. `make check` runs hygiene, lint, test
  and vuln, which is what CI runs.
- Run one package with `go test ./internal/<pkg>`.
- When Go or its module hosts can't be reached (only GitHub is), use
  `scripts/go-restricted.sh` in place of `go`: `make test GO=scripts/go-restricted.sh`.
  Run tests with `KEMORY_URL` unset. It does not cover lint, vuln or snapshot.
  It has no `gofmt` on `PATH`: run `scripts/go-restricted.sh fmt ./internal/<pkg>`
  or `.tools/go-<version>/bin/gofmt -l`.
- For a base-commit checkout use `git worktree add --detach <dir> <sha>`;
  `git clone --local` into another filesystem fails with "Invalid cross-device link".
- Keep the patch version in `go.mod`'s `go` line (`go 1.27.5`): with `go 1.27`
  CI uses whatever 1.27.x the runner has cached, so vuln results drift.

## Tests

Tests never touch a real account or the network. Each test sets `HOME` to a
temporary directory and talks to an in-process fake API or identity provider
built on `net/http/httptest`. A test that needs the network or the real
`~/.kemory` is a bug.

- `internal/hosts`: `readJSONC` runs `decodeJSONC` first, so a malformed Zed or
  OpenCode file is refused before `jsoncScanner` runs. Reach the scanner's
  error branches by calling `jsoncObject` or the scanner directly.
- Before testing a fix, check `git log origin/main` since your merge base for
  commits to the same files: the same bug can be fixed twice in parallel.

## Traps

- **`packaging/opencode/index.js` is generated.** Don't edit it by hand. After
  changing the plugin that `kemory connect` writes, run
  `UPDATE_OPENCODE_PLUGIN=1 go test ./internal/hosts`; otherwise
  `TestOpenCodeNPMPluginIsCurrent` fails.
- **Public hygiene.** The repo is public. `scripts/check-public-hygiene.sh`
  (`make hygiene`) rejects ticket ids, links to internal trackers and internal
  hostnames in any tracked file, including this one. Run it before pushing.
- **Exit codes are a contract** (`internal/exits`): add new ones, never
  renumber or reuse.
- **The credentials file format is shared** with other Kemory clients
  (`internal/config`): add fields, never rename or remove one.
- **`internal/hook` mirrors the `kemory-plugin` repository.** The capture
  marker name in `capture.go` must match `plugin/scripts/capture.py`: change
  both or neither. `redact.go` ports `plugin/scripts/redact.py` pattern by
  pattern; its comments name the plugin commits ported, but the plugin is
  usually ahead. Before a redaction fix, read the plugin's `git log` for
  `redact.py`: the fix and its tests may be there to port. Check parity per
  pattern (for example `SUFFIXED.finditer` spans), not whole `redact()` output;
  Go spans are bytes, Python's code points. Known difference: Go keeps a quoted
  secret's closing quote outside `[REDACTED]`, the plugin redacts it.
- **Porting Python lookarounds to RE2.** A `(?:^|[^a-z])` prefix plus `FindAll`
  is not `finditer`: check the previous rune in code and resume one rune past a
  rejected match start. A negative lookahead written as a reject-in-code check
  must exempt every optional token before it (`\\?`, `>?`), since Python
  backtracks into each. See `suffixedSpans` and `authBasicSpans`.
- **`kemory mcp serve` owns stdout** for JSON-RPC. Write diagnostics to stderr.
- Commits and PR titles use Conventional Commits, for example
  `fix(login): report a stale issuer`.
