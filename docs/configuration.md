# Configuration

`bellek` reads its settings from the environment. The one thing it reads from a file is the key [`bellek login`](#login) stored, and only when `BELLEK_TOKEN` is unset, so a key Claude Code passes always decides the workspace. Set the variables in the `env` of `~/.claude/settings.json`, or in a repository's untracked `.claude/settings.local.json`.

| Variable | Default | Meaning |
|---|---|---|
| `BELLEK_TOKEN` | the key `bellek login` stored | An API key, which starts with `bk_`. Required when no login is stored |
| `BELLEK_URL` | `https://bellek.si` | The server |
| `BELLEK_CAPTURE` | `prompts,files,progress,memory` | What the hooks record. Empty turns these four off; session start, location, the checkpoint note and session end still run, see [privacy.md](privacy.md) |
| `BELLEK_CAPTURE_IGNORE` | `.env*,*.pem,*.key,*lock*,id_rsa*,id_dsa*,id_ecdsa*,id_ed25519*,.netrc,.npmrc,.pypirc,credentials,*credentials.json,.git-credentials` | Path globs the hooks never record. Empty ignores nothing |
| `BELLEK_MEMORY_DIRS` | empty | Extra Claude Code memory folders to sync, comma separated |
| `BELLEK_RECALL` | `briefing,prompt,files,gate` | What the hooks put in front of the model. `gate` refuses other tool calls until the session has read Bellek, see [hooks.md](hooks.md#the-gate). Empty turns all four off |
| `BELLEK_BRIEF_TOKENS` | `4000` | Size of the briefing at session start |
| `BELLEK_STATE_DIR` | `$XDG_STATE_HOME/bellek`, else `~/.local/state/bellek` | Where the hooks keep their state |
| `LOG_LEVEL` | `info` | Log level on stderr. `warn` stops the MCP bridge from logging every tool call |

`bellek config` prints the settings it reads, with the key masked. Its `tokenSource` line says whether the key comes from `BELLEK_TOKEN` or from the stored login.

## Login

```bash
bellek login
bellek logout
```

`bellek login` prints a page address on the server in `BELLEK_URL` and opens it in the browser; `--no-browser` only prints it. Log in there, pick a workspace, name the key and approve. The command waits five minutes for the answer.

- Run it on a machine only you use. Another user of the same machine can see the page address while the browser starts and answer in your place; the last line names the account whose key was stored, so check it.
- The browser must run on the same machine: the page answers on `127.0.0.1`, on a port the command picked. Over ssh, forward that port or use `BELLEK_TOKEN`.
- The server makes a new API key and seals it for the waiting command, so the page, the browser history and the address bar never hold the key.
- The key is stored in `credentials.json` in the `bellek` folder of your config directory, `~/.config/bellek` on Linux and `~/Library/Application Support/bellek` on macOS. The file is readable by you alone and holds one key for each server. `bellek` refuses a file that other users can read or write, or that is a link, and says how to repair it.
- The key shows on the API keys page under the name you gave it, `bellek login on <hostname>` unless changed, and never expires. Revoke it there or with `bellek logout`.
- `BELLEK_TOKEN` wins when both exist. `bellek login` says so when the variable is set.

`bellek logout` revokes the stored key of the server in `BELLEK_URL` and removes it from the file. When the server cannot be reached it still removes the key and names the one to revoke on the API keys page.

[hooks.md](hooks.md) explains each hook and each setting, and [mcp.md](mcp.md) the MCP tools.
