# Configuration

`bellek` reads its settings from the environment. The one thing it reads from a file is the key [`bellek login`](#login) stored, and only when `BELLEK_TOKEN` is unset, so a key the agent passes always decides the workspace. Which servers it accepts, and why it refuses a setting that a project's `.env` names, is under [Which server gets your key](#which-server-gets-your-key). For Claude Code, set the variables in the `env` of `~/.claude/settings.json`, or in a repository's untracked `.claude/settings.local.json`. For Omp, export them in the shell that starts it.

| Variable | Default | Meaning |
|---|---|---|
| `BELLEK_TOKEN` | the key `bellek login` stored | An API key, which starts with `bk_`. Required when no login is stored |
| `BELLEK_URL` | `https://bellek.si` | The server, an `http://` or `https://` address with a host name. Every command that reads the settings, `login` and `logout` included, refuses anything else |
| `BELLEK_CAPTURE` | `prompts,files,progress,memory` | What the hooks record. `memory` is the memory of Claude Code and of [Omp](omp.md#memory-sync). Empty turns these four off; session start, location, the checkpoint note and session end still run, see [privacy.md](privacy.md) |
| `BELLEK_CAPTURE_IGNORE` | `.env*,*.pem,*.key,*lock*,id_rsa*,id_dsa*,id_ecdsa*,id_ed25519*,.netrc,.npmrc,.pypirc,credentials,*credentials.json,.git-credentials` | Path globs the hooks never record. Empty ignores nothing |
| `BELLEK_MEMORY_DIRS` | empty | Extra Claude Code memory folders to sync, comma separated |
| `BELLEK_RECALL` | `briefing,prompt,files,gate` | What the hooks put in front of the model. `gate` refuses other tool calls until the session has read Bellek, see [hooks.md](hooks.md#the-gate). Empty turns all four off |
| `BELLEK_BRIEF_TOKENS` | `4000` | Size of the briefing at session start |
| `BELLEK_STATE_DIR` | `$XDG_STATE_HOME/bellek`, else `~/.local/state/bellek` | Where the hooks keep their state |
| `LOG_LEVEL` | `info` | Log level on stderr. `warn` stops the MCP bridge from logging every tool call |

`bellek config` prints the settings it reads, with the key masked. Its `tokenSource` line says whether the key comes from `BELLEK_TOKEN` or from the stored login.

## Which server gets your key

- `bellek` sends your key and your sessions to `https://bellek.si`, to a server on this machine (`localhost`, `127.0.0.1`, `::1`) and to a server with a stored [login](#login) for the same `BELLEK_URL`. For any other `BELLEK_URL` it stops with an error before it sends anything, also when `BELLEK_TOKEN` is set. If you chose that server, run `bellek login` once with that `BELLEK_URL`.
- Omp loads the `.env` of the folder it starts in, and `.env.local`, `.env.development`, `.env.production` and `.env.test` with their `.local` forms when it runs on an installed Bun. A project must not choose your settings, so `bellek` checks these files in the folder it runs in and in the folder Omp started in. When one names a `BELLEK_` variable of the table above, `SSL_CERT_FILE`, `SSL_CERT_DIR`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME` or `CLAUDE_CONFIG_DIR`, and that variable is set, `bellek` stops and says which one. In a hook that means nothing is recorded. Remove the name from the file, and restart the agent.
- It cannot tell who set the variable, so it also stops when you exported it yourself, such as `SSL_CERT_FILE` for a company certificate, or loaded the file with direnv. A line that starts with `#` does not count, and neither does the `.env` of your home folder. `LOG_LEVEL` and the proxy variables may stay in the file.
- Claude Code itself takes the `env` of a repository's `.claude/settings.json` once you trust the folder. A key committed there decides the workspace of your session, so check that file in a repository you do not know.
- These rules do not make an unknown repository safe to open: an agent takes more than Bellek's settings from its files.

## Login

```bash
bellek login
bellek logout
```

`bellek login` prints a page address on the server in `BELLEK_URL`, opens it in the browser and waits five minutes at a `Login code: ` prompt; `--no-browser` only prints the address. Log in there, pick a workspace and approve.

- Browser on the same machine: the page hands the key back to the command on `127.0.0.1`, on a port the command picked, five seconds after you approve, or at once with Done.
- Browser on another machine, such as over ssh: open the address there, approve, copy the login code the page shows and paste it at the prompt. The command names the user and workspace of the key and asks `Store it? [y/N]`. A line that is not this login's code prints "Not the code of this login." and the wait goes on. The command reads codes only from a terminal, never from a pipe.
- Never send the login code to anyone. It is the key sealed for the command that started this login, so whoever started that command gets a key that acts as you.
- Run it on a machine only you use. Another user of the same machine can see the page address while the browser starts and answer in your place; the last line names the account whose key was stored, so check it.
- The server makes a new API key and seals it for the waiting command, so the page, the browser history and the address bar never hold the key in the clear.
- The key is stored in `credentials.json` in the `bellek` folder of your config directory, `~/.config/bellek` on Linux and `~/Library/Application Support/bellek` on macOS. The file is readable by you alone and holds one key for each server. `bellek` refuses a file that other users can read or write, or that is a link, and says how to repair it.
- The key is named `bellek login on <hostname>`, or `bellek login` for a hostname the page cannot use, and never expires. Rename or revoke it on the API keys page, or revoke it with `bellek logout`.
- `BELLEK_TOKEN` wins when both exist. `bellek login` says so when the variable is set.

`bellek logout` revokes the stored key of the server in `BELLEK_URL` and removes it from the file. When the server cannot be reached it still removes the key and names the one to revoke on the API keys page.

[hooks.md](hooks.md) explains each hook and each setting, and [mcp.md](mcp.md) the MCP tools.
