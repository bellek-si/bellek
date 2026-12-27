# What leaves your machine

`bellek` sends data only to `BELLEK_URL`, `https://bellek.si` by default, with your key in the `Authorization` header and nowhere else. [configuration.md](configuration.md#which-server-gets-your-key) says which servers it accepts. A redirect to another host does not carry the key. Every request also names the client release in the `User-Agent` header, as `bellek/<version>`, so the server can log which release called it. A plain `http://` address on another machine would send the key unencrypted, so every command warns about it on stderr. Every text the hooks send goes through `internal/redact` first, see [hooks.md](hooks.md#what-is-captured-and-what-is-not) for what it removes, and anything between `<private>` and `</private>` never leaves, except in one case: Omp's `learn` with the `local` backend, see [Memory sync](omp.md#memory-sync). Three values are sent as they are: your hostname, the `name` of a Claude Code memory, and the paths of edited files, which `BELLEK_CAPTURE_IGNORE` filters.

## The hooks

| Hook | Request | What it carries |
|---|---|---|
| `session-start` | `POST /v1/sessions` | The repository address, such as `github.com/acme/app`, which carries no credentials, the `repoId` when the repository has one, and `repoName` when it has no address, see below, the branch, `agentKind` `claudeCode` or `omp`, your hostname as `agentId`, the agent's session id when it is a uuid, and the briefing budget |
| `session-start` on a reused session | `GET /v1/briefing` | The Bellek session id and the briefing budget |
| `session-start` | `POST /v1/notes` | One note per Claude Code memory file that changed since the last start, see [Memory sync](hooks.md#memory-sync) |
| `prompt` | `POST /v1/sessions/:id/prompt` | Your prompt, cut at 16 KiB, and the ids of the signals the last prompt showed |
| `pre-tool-use` | none | Reads the name of the tool about to run, for [the gate](hooks.md#the-gate), and saves the size and time of the files `git status` lists. Both stay on your machine |
| `tool-use` | `POST /v1/sessions/:id/artifacts` | The paths of the files the tool wrote, relative to the repository. Never their contents. Paths matching `BELLEK_CAPTURE_IGNORE` are left out |
| `tool-use` on a memory file | `POST /v1/notes` | That memory file as a note |
| `memory`, in Omp only | `POST /v1/notes` | One note per new or removed lesson, changed memory file or stored memory, see [Memory sync](omp.md#memory-sync). The key of a `sharpshooter` note holds a hash of your hostname and the folder of the file, not the path |
| `stop` | `POST /v1/sessions/:id/progress` | The closing message of the turn, cut at 16 KiB, and the name of the session when it changed |
| `prompt` in a repository that had no remote | `POST /v1/sessions/:id/location` | Once the repository has a remote: its address, the `repoId` and the branch |
| `cwd` | `POST /v1/sessions/:id/location` | The repository address, the `repoId` when the repository has one, and the branch of the new directory |
| `pre-compact` | `POST /v1/notes` | A checkpoint note: the trigger, the time, the branch and `git diff --stat` |
| `session-end` | `POST /v1/sessions/:id/progress` | `git diff --stat` of the checkout, when it shows changes, and the name of the session when it changed |
| `session-end` | `POST /v1/sessions/:id/end` | Why the session ended, such as `clear` or `logout` |

`BELLEK_CAPTURE` turns the prompt, file, progress and memory requests off one by one; the session start, location, checkpoint and end requests always run. Each prompt, file, `stop`, checkpoint and memory request carries a `requestId`, a random uuid that lets the server store a request sent twice only once. The final diff at session end carries none and is not sent again.

What waits on your disk, in `BELLEK_STATE_DIR/spool`, in the same redacted form in which it is sent:

- A prompt, file, `stop` or checkpoint request that fails, until a later hook sends it. A request the server refuses does not wait.
- Every memory, from just before it is sent until the server takes or refuses it. A Claude Code memory file at session start and a memory file of Omp are removed when the request fails, because the next sync reads the file again. They stay only when they replaced an older version there or the hook was killed.

An entry older than seven days is never sent. The next session start deletes it, also while the server is down, or an earlier replay or failed request does. Until a hook runs with an API key and settings it accepts, it stays on your disk; you can delete the folder yourself.

A git repository without a remote is recorded too, and there is no setting to stop it. The hooks or the bridge write a random uuid to its git config as `bellek.repoId` and send it as `repoId`, with `repoName`, the folder name of its main worktree, redacted. No other part of the path is sent. A folder outside any git repository is not recorded.

Never sent: the contents of any file other than a memory file of Claude Code or Omp, tool output, command lines, and the transcript. In Claude Code the hooks read the last 64 KiB of the transcript for the session name alone; in Omp they do not read it.

## `bellek mcp`

The MCP bridge forwards the tool calls the model makes to `/mcp`, with the arguments the model chose, as the model wrote them. It adds the repository address and the branch to a call when the tool takes them and the model left them out, and both go through `internal/redact` like the location a hook sends. It also adds the `repoId` the repository holds, writing one first in a repository without a remote, and there, on `session_start`, the redacted `repoName`. It adds neither when the model named a `projectKey` or a `repoRemote`. A remote the model wrote is turned into its address too, so it never carries credentials.

## The other commands

`bellek doctor` reads `/v1/health`, `/v1/me` and, for an admin, `/v1/doctor`. `bellek export` reads a project and writes it to your disk. `bellek import` sends the markdown files you name: a Claude Code memory file goes through `internal/redact` as in memory sync, and a plan or Bellek markdown file goes as written. None of them sends anything else.

`bellek login` sends nothing by itself. It opens a page whose address carries, after the `#`, a one time public key, a one time state value, the local port it listens on and this machine's hostname for the key name. A browser never sends that part of an address to a server. When you approve, the page sends the public key, the workspace you picked and the key name it shows, and the server answers with the new key sealed for the waiting command. The page hands that sealed key to the command on `127.0.0.1`, or shows it as the login code you paste. `bellek login` then reads `/v1/me` once to check the key. `bellek logout` calls `DELETE /v1/me/key`.

## Who reads it

On the server, only you read your prompts, closing messages and session names. Others in the project, admins included, see that the session exists, the task it holds and the files it touched. A decision or a task report starts shared with the project. Any other note, and every synced memory of Claude Code or Omp, starts private to you and the admins above you.
