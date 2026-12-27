# MCP

Bellek serves its twelve operations as MCP tools over HTTP at `/mcp`. `bellek mcp` bridges stdio to that route for agents that speak stdio.

## Claude Code over stdio

The Bellek plugin installs the server together with the hooks, see [hooks.md](hooks.md). In [Omp](omp.md) it does the same. Without the plugin, add a `.mcp.json` to the project you are working in:

```json
{
  "mcpServers": {
    "bellek": {
      "command": "/absolute/path/to/bellek",
      "args": ["mcp"],
      "alwaysLoad": true
    }
  }
}
```

`alwaysLoad` keeps the twelve tools in context when Claude Code defers the tools of other servers behind its tool search. The file holds no key, because a project's `.mcp.json` is often committed. `bellek mcp` reads `BELLEK_URL`, default `https://bellek.si`, and `BELLEK_TOKEN`, an API key, from the environment, usually the `env` block of Claude Code's settings. Without `BELLEK_TOKEN` it uses the key `bellek login` stored, see [the README](../README.md#api-keys). It does not start with a server or a project's `.env` it [refuses](configuration.md#which-server-gets-your-key).

`bellek mcp` connects to `BELLEK_URL/mcp` with the key, mirrors the tools and the instructions the server offers and forwards every call, so new tools and instructions need no new client. It sends the key to the host of `BELLEK_URL` only, never to a host a redirect names. It logs to stderr, so stdout stays clean for the protocol: at `info`, one `mcp call` line per forwarded call, with the tool name, `durationMs` and the error when there is one. Claude Code shows that stderr only in its debug log, so run `claude --debug` to read it.

The bridge fills `repoRemote` and `branch`, each one only when the tool takes it and the caller left it out. Both come from the directory the bridge was started in. No local path is sent. Four tools take a project: `session_start`, `memory_get`, `memory_search` and `task_next`; the rest use the project of `sessionId`. `repoRemote` is the repository address, such as `github.com/acme/app`: the bridge turns any clone url into it, so an SSH and an HTTPS clone of one repository name the same project, and a remote the caller passes is turned the same way. A repository with no remote, or with a remote on the local disk, has no address. For it the bridge fills `repoId`, the id it keeps in that repository's git config under `bellek.repoId` and writes on first use, and on `session_start` also `repoName`, the folder name of the main worktree, redacted. Once such a repository has a remote, the bridge sends its address and the id, so the next `session_start` gives the project the address. The server finds the project by `projectKey`, else by `repoRemote`, else by `repoId`. To reach another repository's project, pass its `projectKey` or its `repoRemote`; the bridge then leaves `repoId` and `repoName` out. A folder outside any git repository has neither an address nor an id, and a call that names no `projectKey` finds no project. After a repository rename a workspace admin sets the new address on the project's settings page at [bellek.si](https://bellek.si), or the next session starts a new project.

## HTTP

`POST https://bellek.si/mcp` takes an API key, as the API does. A key acts as its user in its workspace. Call it directly when you do not want the stdio bridge. It runs in stateless JSON response mode: one JSON body per request, no event streams, no `initialize` needed. Send `Accept: application/json, text/event-stream`, or the request is refused with 400. Nothing fills `repoRemote`, `repoId` or `branch` here, so pass `projectKey` or `repoRemote` yourself.

```bash
curl -s -X POST "https://bellek.si/mcp" \
  -H @<(printf 'Authorization: Bearer %s\n' "$BELLEK_TOKEN") \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

## Tools

| Tool | Read only hint | Purpose |
|---|---|---|
| `session_start` | no | Start a session, resolve or create the project, return the briefing |
| `session_end` | no | End the session, write a handoff per claimed task, release leases |
| `memory_briefing` | yes | The session's intent and files, claims, blocked tasks, unread signals, handoffs, decisions, global decisions, frontier, other sessions, and the sessions of other projects on what you follow. Shows the newest three unread signals and marks them read, and renews its leases |
| `memory_get` | yes | One node in full with the titles of its neighbors and its recent events, optional `asOf`. At most thirty neighbors are listed. When other live sessions read it or hold its lease, `followers` names up to ten of them in projects you read, counts those in other projects, and gives the `address` that signals them, empty on a team or org rule you may not write |
| `memory_search` | yes | Full text hits in the project, then in every scope you read, plus one hop of related nodes. A word matches its plural and verb forms. When no node holds every word, the hits hold some of them, fullest first, and the result names the words no hit holds. With fewer than three text hits it also counts the hits in the other projects you read. A text hit carries a snippet, not the body. The markdown marks a scope hit as `(kind, <scope key>)`, such as `(decision, team-a)`. `kinds` `["session"]` finds who worked on something |
| `memory_note` | no | Write a note or decision, linked to related work automatically. `projectKey` `global` writes your own rule for every repository; `team-<team key>` or `org` writes a team or org rule, which a reader who may not write there sends with the tag `proposed` for an admin to accept. A new decision or report is shared with everyone in the project; any other new note is private to you and the admins above you, and `visibility` `shared` gives it to everyone |
| `memory_signal` | no | Message another session, or the live sessions that follow a task, decision or note (for a task, also those that worked on it, or that hold or focus a child or dependent task), at most 200 characters, up to the workspace's limit of receivers. `to` is looked up in your project first. In another project you read, name a session by its id or key, a task by its id, and any task, session, decision or note as `<project key>/<key>`. A signal to a node also joins its timeline. A private note takes none, and only an admin of that team or org signals the followers of its rules. The text is not redacted |
| `task_upsert` | no | Create or update a task |
| `task_status` | no | Move a task through the state machine. Its description asks for the report note at `done` or `review` |
| `task_claim` | no | Claim, release or renew a lease. A claim makes the task the session's focus and returns its briefing |
| `task_handoff` | no | Manual handoff with summary, open questions, next steps, files touched |
| `task_next` | yes | Unblocked, unclaimed tasks by priority |

[`api/tools.go`](../api/tools.go) defines the tools, their arguments and the instructions the server sends. Change them there.

Field names are camelCase. Fields, defaults and rules match the `/v1` HTTP routes, whose shapes are in the [`api`](../api) package, except:

- A key or id the route takes in its path is a field: `key` on `memory_get`, `task_upsert`, `task_status`, `task_claim` and `task_handoff`, and `sessionId` on `session_end`.
- `memory_get` and `memory_search` take an optional `sessionId`. With it, every task, decision and note the call returns, in any project, is linked to that session, and a later change to one of them reaches the session as an `info` signal that names it and what changed. An edit of a private note sends nothing, and writing one on a task tells only its author's own sessions. Without it the call reads the same and links nothing. The project still comes from `projectKey` or `repoRemote`, not from the session.
- `memory_get` reads a `depth` of 0 as 1. The route returns the node without neighbors for 0.
- `memory_get` takes no `author`, and `memory_note` no `authorId`: an agent reads and writes its own note under a key, else the shared one.
- `peek` is HTTP only, because a briefing that marks nothing read and renews no leases is the UI's read path, not an agent's.

A task field, `key`, `parentKey`, `dependsOn`, `blockedBy`, `relatedTo`, `relatedKey`, `to` and a handoff's `taskKey`, takes the task's id, such as `widgets-12`, or its key. The markdown names a task by its id then its key, `widgets-12 auth-refresh`, and the server instructions ask the model to name tasks to the user by id.

`parentKey`, `dependsOn`, `blockedBy` and `relatedTo` may also name a task of another project you read, by its id, such as `api-12`, or as `<project key>/<key>`. Such a task must exist: a link into another project is never left waiting for a key. `dependsOn` and `blockedBy` keep the task out of `task_next` until the other task is `done` or `cancelled`; `relatedTo` blocks nothing. A reader who cannot read the other project sees the link as that project's name and the task id, and nothing of the task.

A successful result carries two text blocks: a short markdown summary and the JSON payload. For a claim the markdown block also carries the task briefing.

Leave `baseVersion` on `memory_note` and `task_upsert` empty. It is for the browser's editor and verdict buttons, which show the newer version when the server refuses a stale write with `conflict`.

## Suggested flow

The server instructions give every client a short form of this flow. With the hooks installed, the session is already started and its briefing, with the session id, is already in context:

1. `memory_search` or `memory_get` before touching a task or a file. Pass your `sessionId` to both, so that later changes to the tasks, decisions and notes you read reach you.
2. `task_upsert` for each piece of work the user asks for or you pull from a tracker such as Linear or Jira, with `parentKey`, `dependsOn`, `blockedBy` and `relatedTo` for related work. Then `task_claim` it and move it to `inProgress` with `task_status`, before your first edit, even for a small one line request. The claim returns the task's briefing, and from then on the session's prompts, edits and notes are recorded against the task until it is released, handed off or finished. A claim leaves the status alone, from `todo` a task can only go to `inProgress` or `cancelled`, and a move to the status it already has changes nothing and is not refused. Then `task_status` as it moves; `done` or `review` on the task you hold writes the handoff for you when you wrote none.
3. `memory_note` for decisions, lessons and open questions. Without `relatedKey`, the note relates to the task you hold. When you move a task to `done` or `review`, also write a `memory_note` tagged `report` with key `<task key>-report`, `relatedKey` the task and the headings `## What`, `## Why`, `## Changes` and `## Conclusion`. The report on the task reads it.
4. `task_handoff` if you stop mid task.

Other sessions are in the briefing's active sessions section with their key, name and focus. Reach a live Claude Code peer on the same machine with Claude Code's own `SendMessage` by its name, and any other session, on any machine or harness and in any project you read, with `memory_signal` to its session key. Reach the live sessions that follow a task, decision or note with `memory_signal` to the `address` from `memory_get`. The target sees the signal on its next prompt when it runs the hooks, see [hooks.md](hooks.md#what-the-model-sees), or in its next briefing. Answer a `request` with kind `response`, the sender's key as `to` and the same `threadId`; that works even when you do not read the sender's project.

Without the hooks, call `session_start` with `agentKind` and `agentId` first and keep the session id it returns. Call `memory_briefing` when you need to know where things stand, and `session_end` when you stop. The server ends a session that has not written or read its briefing for a day.

## Errors

A failed call returns an error result whose text starts with a code and a colon, such as `notFound: project not found`. The codes are `validation`, `noRepository`, `notFound`, `sessionEnded`, `leaseHeld`, `conflict`, `invalidTransition`, `paymentRequired` and `internal`, the same codes as the HTTP API. `paymentRequired` is a Free workspace at its cap refusing a new task, note or decision from `task_upsert` or `memory_note`: `paymentRequired: Free holds 100 records, upgrade at <url>`. Editing an existing key, `task_status`, `task_claim`, `task_handoff`, `memory_briefing` and the rest keep working, and the briefing then carries the line "Bellek's free plan is full, so new tasks, notes and decisions are not saved." Branch on the prefix. An `internal` error reads `internal: internal error`; the server logs the real one. There is no `badRequest`: a `sessionId` that is not a uuid or a time that is not RFC3339 arrives as `validation`. Arguments that break the tool's input schema, such as a missing required field or a string where a number belongs, are refused before Bellek sees them, with text that starts `validating "arguments"` instead.
