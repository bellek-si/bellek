# Omp

The Bellek plugin works in [Omp](https://github.com/can1357/oh-my-pi) too. An Omp session is recorded, briefed and held at the gate as a Claude Code session is. This page says what differs; everything else in [hooks.md](hooks.md) applies.

## Setup

You need Omp 18.3.2 or later. `omp --version` prints your version, and `omp update` installs the latest.

1. Install `bellek` and run `bellek login`, see the [README](../README.md#quick-start). Omp reads no `env` block of Claude Code, so for a key from the API keys page export `BELLEK_TOKEN` in the shell that starts Omp.
2. Install the plugin:

```bash
omp plugin marketplace add bellek-si/bellek
omp plugin install bellek@bellek
```

3. Start `omp` in a git repository.

`omp --plugin-dir` loads the MCP server and the skill of a plugin, not its extension, so it records nothing. To test a checkout, pass its path to `omp plugin marketplace add`.

## How it runs

Omp has no hook settings file. `plugin/package.json` names an extension, `plugin/omp/bellek.js`, that calls `bellek hook --harness omp <event>` with the event as JSON on stdin.

| Omp event | Hook |
|---|---|
| `session_start`, `session_switch`, `session_branch`, `session_clear`, `session_compact` | `session-start`, after a `session-end` of the session left behind. Then `memory`, except after a clear or a compaction |
| `before_agent_start` | `prompt`, and `cwd` first when the folder changed |
| `tool_call` | `pre-tool-use` |
| `tool_result` | `tool-use` for `bash`, `edit`, `write` and `apply_patch`, `memory` for `learn` and `retain` |
| `session_stop` | `stop` |
| `session_before_compact` | `pre-compact` |
| `session_shutdown` | `session-end` |

- The briefing and the context line reach the model with your prompt, as a message the terminal does not show and the model reads as user text. After a compaction in the middle of a turn, the briefing comes with the next tool result.
- Omp offers MCP tools as commands inside `bash`, such as `mcp__bellek_bellek_memory_search --q auth`. The gate lets a command line that starts with a Bellek tool run, and opens when the tool itself is called.
- A subagent starts no session. Its edits and memories are recorded under the session of its main agent.
- The session name is the one Omp shows. The transcript is not read.
- `session-end` gives up after 1.5 seconds, because the extension stops it after 1.8 when Omp shuts down.
- Sessions, recall markers and snapshots are kept in `BELLEK_STATE_DIR/omp`. The spool and the memory markers are shared with Claude Code.
- Before 18.20.1, Omp does not tell the plugin about `/clear`. The session is still recorded, but the briefing comes back only with a compaction, or when you start, resume or branch a session.
- When `bellek` is missing or exits with an error, or Omp is too old, Omp shows one warning per run and goes on. When a setting is wrong or the API key is missing, the model gets a line that says so with your first prompt, see [hooks.md](hooks.md#what-the-model-sees).
- Keep Bellek's settings out of a project's `.env`, which Omp loads: when it names one, such as `BELLEK_TOKEN`, the session is not recorded and the model gets a line that says so, see [configuration.md](configuration.md#which-server-gets-your-key). For a key of another workspace, export `BELLEK_TOKEN` in the shell instead.

`omp --resume <id>` opens a recorded session again. The session page at [bellek.si](https://bellek.si) shows the command.

## Memory sync

Bellek copies what Omp remembers, one way. It never writes Omp's memory. Omp remembers nothing by default: set `memory.backend`, and set `autolearn.enabled` to `true` for the `learn` tool. What is sent depends on `memory.backend`:

| Backend | Sent | When |
|---|---|---|
| `local` | each new lesson in `learned.md` | at session start and after each `learn` |
| `sharpshooter` | `architecture.md`, `product.md` and `style.md` of the folder, each when it changed | at session start |
| `mnemopi`, `hindsight`, any backend not listed here, and an Omp whose setting Bellek cannot read | the text and the context the model passes to `learn` and `retain` | when the call succeeds |
| `off` | nothing | |

- Each memory is a note with the tag `memory`, the prop `source: ompMemory`, and the tag `lesson` or the name of the file. It is redacted like every capture, and starts private to you and the admins above you.
- A lesson is one note, whose key comes from its text, so the same lesson learned twice is one note. With `mnemopi` and `hindsight`, a call with `scope` `global` goes to your `global` scope. Everything else goes to the project; the `local` backend has no global scope.
- A lesson you delete from `learned.md` gets a version tagged `removed`. Omp itself drops the oldest lesson once the file holds 100, so from a full file nothing is marked removed. A deleted file, one with no lessons left, or one where redaction hides a whole lesson marks nothing removed either.
- Two folders of one project that hold the same lesson share its note, so deleting the lesson in one folder marks the note `removed` for both.
- Omp keeps `sharpshooter` files per folder, so each checkout has its own notes.
- Text between `<private>` and `</private>` in a memory file, or in a call to `learn` or `retain`, is not sent. The one exception is `learn` with the `local` backend: Omp removes the angle brackets before it writes the lesson, so the text is sent.
- The hook reads only the four files named in the table. It skips one that is over 1 MiB or is a symbolic link.
- A `sharpshooter` file is cut at 64 KiB, a lesson at 32 KiB and its context at 16 KiB.
- The `memory` hook gives up after four seconds. A file it could not finish is read again at the next sync. A failed `learn` or `retain` memory waits in the [spool](hooks.md#guarantees). The hook then replays the spool, unless one of its own notes failed.
- Never sent: `MEMORY.md`, `memory_summary.md`, the skills Omp writes, the skill passed to `learn`, and what `mnemopi` or `hindsight` keeps by itself or held before.

Take `memory` out of `BELLEK_CAPTURE` to turn it off.
