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
- Lint without the Go module proxy: use the golangci-lint release binary at
  the Makefile's `GOLANGCI_LINT_VERSION` (`make lint` needs proxy.golang.org).
  Run `scripts/go-restricted.sh version` once, export the `GOROOT`,
  `GOTOOLCHAIN`, `GOPROXY`, `GOSUMDB`, `GOFLAGS`, `GOMODCACHE`, `GOCACHE` and
  `GOPATH` that `scripts/go-restricted.sh env -json` prints, put
  `$GOROOT/bin` first on `PATH`, then `golangci-lint run`. Without `go` on
  `PATH` even `golangci-lint fmt` fails.
- For a scratch clone on another filesystem (a base-commit check in `/tmp`),
  use `git clone --no-hardlinks`; `--local` fails with "Invalid cross-device
  link".

## Tests

Tests never touch a real account or the network. Each test sets `HOME` to a
temporary directory and talks to an in-process fake API or identity provider
built on `net/http/httptest`. A test that needs the network or the real
`~/.kemory` is a bug.

- CLI test helpers: `run`, `setHome` and `saveCreds` in
  `internal/cli/cli_test.go`; `newFakeVault` and `jsonReply` in
  `internal/cli/memory_test.go` (a fake vault keeps only the last request
  body per path).
- `internal/cli/main_test.go`'s `TestMain` puts a loopback-only transport on
  every HTTP client; any other host panics, real cell hosts included, and the
  panic aborts the whole `cli` test binary.
- Residency code only acts on the https cell hosts in
  `residency.KnownCellAPIHosts` (no port), so a loopback `httptest` server
  can't stand in for one: `api.retarget` only moves away from a listed host,
  and `DiscoverHomeCell` and `ParseRefusal` reject ports. Start the test from
  `https://api.kemory.s9n.ai` and serve cells in-process with `routeHost`
  (`login_test.go`, a nil handler makes the host unreachable) or `routeCells`
  (`doctor_residency_test.go`); outside `cli`, see `route` in
  `internal/api/api_test.go` or `routeHosts` in `internal/bridge/bridge_test.go`.
  These swap `api.HTTPClient` and `residency.HTTPClient` transports and
  restore them in `t.Cleanup`. `CandidateHosts`' fallback uses
  `KnownCellAPIHosts` as is, so that path can be tested by swapping the map
  for loopback URLs (restore it in `t.Cleanup`).
- `kemory login`'s identity check (`GET /api/v1/me`) goes through the API
  layer, so the wrong-cell 403 recovery can rewrite and save `kemory_url`
  during login.
- `cli` tests can't make `render.Styled()` true. To test a command's styled
  report, call its report function directly; it renders through plain
  `render.Check`, which pads labels to 26 columns.
- A test that runs `go build` as a subprocess must not point `HOME` at a temp
  dir: the module cache lands there and its read-only files break cleanup.

### Proving a test with a mutation

- `main` takes merge and rebase merges only, so every commit on a PR branch,
  mutation and revert commits included, lands on `main`. Prove mutations
  locally with `scripts/go-restricted.sh` when you can. If CI must prove one,
  push one mutation commit, wait for its run, then revert: GitHub skips runs
  for commits pushed in quick succession.
- In `internal/cli/login.go`, deleting `errors.As(err, &flow) ||` leaves
  `flow` unused and the package stops compiling; use `false &&` instead.
- A mutation that makes a request leave loopback (login saving an empty
  `kemory_url`, for example) panics the guard and stops later test files.
- `removeTOMLEntries`' decode-after-cut check in `internal/hosts/tomlconfig.go`
  can't be reached by valid input; the `DeepEqual` check after it catches the
  same files, so mutating it is not detectable.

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
- **`kemory mcp serve` owns stdout** for JSON-RPC. Write diagnostics to stderr.
- Every host config write in `internal/hosts` goes through `writeFile` in
  `hosts.go`; change how configs are written there, not in the per-format
  files.
- Commits and PR titles use Conventional Commits, for example
  `fix(login): report a stale issuer`.
