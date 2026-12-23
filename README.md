# Bellek

Shared memory for Claude Code and [Omp](docs/omp.md) sessions. Bellek keeps the tasks, decisions and notes your coding sessions share. A new session starts with a briefing of where the work stands, two sessions never work on the same task, and a session that stops leaves a handoff for the next one.

This repository holds what runs on your machine:

- `bellek`, the command the hooks and the MCP server run, plus `doctor`, `export` and `import`
- the plugin for Claude Code and Omp: the hooks, the Bellek MCP tools and a skill that tells the model when to read and write
- the hook settings, for setups without the plugin

The server is the hosted service at [bellek.si](https://bellek.si). The client talks to it over HTTPS with an API key, and you can read here exactly what it sends: see [docs/privacy.md](docs/privacy.md).

## Quick start

### 1. Install `bellek`

On macOS, with Homebrew:

```bash
brew install bellek-si/tap/bellek
```

On Linux, download the latest release for your machine, `amd64` or `arm64`, and check it:

```bash
arch=amd64
curl -fsSLO "https://github.com/bellek-si/bellek/releases/latest/download/bellek-linux-$arch.tar.gz"
curl -fsSLO "https://github.com/bellek-si/bellek/releases/latest/download/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
tar -xzf "bellek-linux-$arch.tar.gz" bellek
sudo install -m 755 bellek /usr/local/bin/bellek
```

With Go, the same binary builds from source:

```bash
go install github.com/bellek-si/bellek/cmd/bellek@latest
```

Keep the folder on your `PATH`: the hooks and the MCP server call `bellek` by name.

### 2. Log in

```bash
bellek login
```

Pick a workspace in the browser and approve. `bellek logout` undoes it.

### 3. Install the plugin

```bash
claude plugin marketplace add bellek-si/bellek
claude plugin install bellek@bellek --scope user
```

In [Omp](docs/omp.md) 18.3.2 or later:

```bash
omp plugin marketplace add bellek-si/bellek
omp plugin install bellek@bellek
```

Start the agent in a git repository: each session starts with the Bellek briefing in context. To check the setup from a shell, run:

```bash
bellek doctor
```

It names the key, its user and its workspace, and the client and server versions.

## API keys

`bellek login` stores a key for you, see [configuration.md](docs/configuration.md#login). In CI, in a script or for a repository that works in another workspace, set a key yourself. Create it on the API keys page at [bellek.si](https://bellek.si). The page shows the key once, inside a block to paste into the `env` of `~/.claude/settings.json`:

```json
{
  "env": {
    "BELLEK_TOKEN": "bk_..."
  }
}
```

The file now holds your key, so keep it readable by you alone: `chmod 600 ~/.claude/settings.json`. A key belongs to you in one workspace, and `BELLEK_TOKEN` wins over the stored login. For a repository that works in another workspace, put that workspace's key in the repository's untracked `.claude/settings.local.json`.

## Upgrade

The command and the plugin are upgraded separately. Upgrade both, the command first.

Upgrade `bellek` the way you installed it:

```bash
brew update && brew upgrade bellek-si/tap/bellek              # Homebrew
go install github.com/bellek-si/bellek/cmd/bellek@latest      # Go
```

On Linux with the release binary, run the download steps of [Install `bellek`](#1-install-bellek) again: they always fetch the latest release and replace the old binary.

Then upgrade the plugin:

```bash
claude plugin marketplace update bellek
claude plugin update bellek@bellek
```

In Omp:

```bash
omp plugin marketplace update bellek
omp plugin upgrade bellek@bellek
```

Restart the agent so running sessions pick up the new hooks. From v0.12.0 `bellek` refuses the hooks of an older plugin, which do not name the agent, and says so on stderr: upgrade the plugin too, and add `--harness claudeCode` to hooks you keep in a settings file. A v0.12.0 plugin with an older `bellek` fails with `unknown flag: --harness`: upgrade `bellek`. With either mismatch the hooks record nothing until both are v0.12.0 or later and the agent is restarted. Your API key and settings stay as they are. To check the result:

```bash
bellek version
bellek doctor
```

`bellek doctor` says so when the command is older than the oldest version the server supports.

## Commands

| Command | What it does |
|---|---|
| `bellek hook --harness <name> <event>` | The hook entry point of `claudeCode` and `omp`. Reads the event JSON on stdin. The plugin runs it, you do not |
| `bellek mcp` | Serves the Bellek MCP tools over stdio by forwarding them to the server |
| `bellek doctor` | Checks the server, the key and the versions. For a workspace admin, also prints the database counts |
| `bellek export --project K --out DIR` | Writes a project to markdown files |
| `bellek export --project K --out DIR --report KEY` | Writes the report on one task, or with `--kind session` one session |
| `bellek import --project K --from PATH` | Reads markdown files or a plan file into a project |
| `bellek config` | Prints the settings it reads, with the key masked |
| `bellek version` | Prints the version |

Commands print their output on stdout and log on stderr. [docs/markdown.md](docs/markdown.md) describes the export and import formats.

`bellek` reads its settings from the environment: [docs/configuration.md](docs/configuration.md) lists each variable and its default. [docs/hooks.md](docs/hooks.md) explains each hook, and [docs/mcp.md](docs/mcp.md) the MCP tools.

## Development

You need Go, the version in `go.mod`, and Node for the tests of the Omp extension.

```bash
make test     # Go tests with the race detector, and the Omp extension tests
make lint     # gofmt and go vet, or golangci-lint when installed
make build    # dist/bellek for this machine
make install  # copy it to /usr/local/bin
```

To try a changed plugin, run `make plugin-install` in your checkout, and `make plugin-update` after each change under `plugin/`. [CONTRIBUTING.md](CONTRIBUTING.md) has the rest.

Other Go code can import `api`, the types `/v1` and `/mcp` exchange, and `client`, the HTTP client. Their Go API may change in any v0 release, so pin a version.

## Security

Report a vulnerability to info@bellek.si, see [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE).
