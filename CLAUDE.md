# Bellek client

This repository holds the `bellek` command, the plugin for Claude Code and Omp, and the hook settings. They talk to the Bellek service at https://bellek.si only through the `/v1` HTTP API and `/mcp`.

## Commands

- `make test` runs the Go tests with the race detector and the tests of the Omp extension, which need Node. `make extension-test` runs only the second.
- `make lint` checks gofmt, then runs golangci-lint when installed, else `go vet`.
- `make ci` runs what `.github/workflows/ci.yaml` runs, and `make release` what `release.yaml` runs after `make github-release`.
- `make build` writes `dist/bellek-<os>-<arch>` and links `dist/bellek` to it. `make install` copies it to `INSTALL_DIR`, default `/usr/local/bin`, with sudo only when that directory is not writable.
- `make plugin-install` registers this checkout as the `bellek` marketplace in `CLAUDE_CONFIG_DIR` and installs the plugin; `make plugin-update` after each change under `plugin/`.
- `make help` lists the rest.

## Rules

- This repository is public. Never put anything confidential in the code, the docs, a commit, a pull request, an issue or a release note: no secrets, internal hostnames, account ids, customer names, or details of private repositories.
- Tests run against fakes: `httptest` handlers for `client`, a recording fake of `hookAPI` for the hooks, a small go-sdk server for the MCP bridge.
- Only `api` and `client` are importable by other modules. Their Go API may change in any v0 release; the JSON they send and read may not, see the next rule.
- `api` defines the wire: the `/v1` and MCP shapes, the enums, limits and error codes, the MCP tools and `Instructions`, and the rules both ends apply, such as `OneLine`. Define each once there and never copy it. The client must work with a server that does not know a new field yet, and ignore fields it does not know.
- The MCP tools in `api/tools.go` stay at twelve: adding one means removing one. `api/tools_test.go` checks the count.
- The `mcp` command speaks the protocol on stdout, and `hook` prints nothing there, except `hook session-start`, `hook prompt` and `hook tool-use`, which answer the agent with one JSON object each and only when there is context to add, and `hook pre-tool-use` and `hook stop`, which answer with one only to refuse while the gate is closed. Every command logs to stderr through `stderrLogger` in `cmd/bellek/app.go`.
- `bellek hook` takes `--harness <name>` and has no default, so a session is never recorded under the wrong agent. What differs between agents, such as tool names, edited paths and texts, goes in one `harness` value in `cmd/bellek/harness.go`, not in the rest of the hook code. Memory sync is the exception: `memorydirs.go` and `memorysync.go` are Claude Code's, `ompmemory.go` is Omp's.
- A hook exits zero whatever happens at runtime, so a missing server never blocks the agent. The gate in `cmd/bellek/gate.go` refuses through its answer, never through the exit code, makes no server call, and stays open in a session that is not recorded. A malformed invocation still fails loudly, so a typo in `hooks.json` or an event a future agent version sends is not swallowed.
- Capture text, the session name, the reason a session ended and the location a hook or the MCP bridge sends go through `internal/redact` before they leave the machine. The server does not scan again. [docs/privacy.md](docs/privacy.md) lists what each hook sends; keep it true when a hook changes.
- `plugin/omp/bellek.js` is the Omp extension, which `plugin/package.json` names. It turns Omp's events into `bellek hook --harness omp <event>` calls and decides nothing itself, except that it records nothing on an Omp older than its `OLDEST_OMP`. An error in an Omp `tool_call` handler blocks the tool, so every handler goes through its `on` wrapper. `hooks/omp/bellek.test.mjs` tests it.
- `plugin/hooks/hooks.json` stays identical to `hooks/claude-code/settings.example.json`, which `cmd/bellek/plugin_test.go` checks.
- The client reads its settings from the environment. The one file it takes a setting from is the key `bellek login` stores, through `internal/credentials`, and only when `BELLEK_TOKEN` is unset. It also looks there for a login before it accepts another server, and it refuses a setting that a project's `.env` names, see [docs/configuration.md](docs/configuration.md#which-server-gets-your-key). A test that loads the settings first moves to a temporary folder and points `HOME` and `XDG_CONFIG_HOME` at another, as `isolateHome` in `cmd/bellek` and `clearEnv` in `internal/config` do, so it never reads the login or the `.env` of the machine it runs on.
- Every `run` step in `.github/workflows` is a single make target, so CI runs the same on a laptop. `cmd/bellek/workflows_test.go` checks it.
- Release asset names carry no version, so `releases/latest/download/<name>` always works. The tag, the GitHub release, both plugin manifests and the Homebrew formula use the same `vX.Y.Z`.
- JSON field names are camelCase.
- Write a comment only when the code cannot say it.
