import assert from 'node:assert/strict'
import childProcess from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { registerHooks, syncBuiltinESMExports } from 'node:module'
import { tmpdir } from 'node:os'
import { delimiter, join } from 'node:path'
import { afterEach, beforeEach, test } from 'node:test'
import bellek from '../../plugin/omp/bellek.js'

const host = {
  '@oh-my-pi/pi-coding-agent/config/registry': "export const lookup = (id) => ({ get: (settings) => settings[id] })",
  '@oh-my-pi/pi-coding-agent/memories': "export const getMemoryRoot = (agentDir, cwd) => agentDir + '/memories/' + cwd.replaceAll('/', '-')",
  '@oh-my-pi/pi-utils': "export const getAgentDir = () => globalThis.agentDir\nexport const getMemoriesDir = (agentDir) => agentDir + '/memories'",
}

registerHooks({
  resolve: (specifier, context, next) =>
    specifier in host && globalThis.agentDir ? { url: `data:text/javascript,${encodeURIComponent(host[specifier])}`, shortCircuit: true } : next(specifier, context),
})

const path = process.env.PATH
let dir

beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), 'bellek-omp-'))
  const bin = join(dir, 'bellek')
  writeFileSync(
    bin,
    `#!${process.execPath}
const { appendFileSync, existsSync, readFileSync } = require('node:fs')
const [command, flag, harness, event] = process.argv.slice(2)
const input = JSON.parse(readFileSync(0, 'utf8'))
appendFileSync(${JSON.stringify(join(dir, 'calls'))}, JSON.stringify({ command, flag, harness, event, input }) + '\\n')
const answer = ${JSON.stringify(join(dir, 'answer-'))} + event
if (existsSync(answer)) process.stdout.write(readFileSync(answer))
`,
  )
  chmodSync(bin, 0o755)
  process.env.PATH = dir + delimiter + path
})

afterEach(() => {
  process.env.PATH = path
  delete globalThis.agentDir
  delete globalThis.Bun
  rmSync(dir, { recursive: true })
})

const answer = (event, value) => writeFileSync(join(dir, `answer-${event}`), typeof value === 'string' ? value : JSON.stringify(value))
const context = (text) => ({ hookSpecificOutput: { additionalContext: text } })
const calls = () => (existsSync(join(dir, 'calls')) ? readFileSync(join(dir, 'calls'), 'utf8').trim().split('\n').map((line) => JSON.parse(line)) : [])
const events = () => calls().map((call) => call.event)

function session({ id = 'main-1', kind = 'main', file = `/sessions/${id}.jsonl`, entries = [], backend } = {}) {
  const handlers = {}
  const notices = []
  const ctx = {
    cwd: '/repo',
    agent: { kind, id: kind === 'main' ? 'main' : 'kid' },
    sessionManager: { getSessionId: () => id, getSessionFile: () => file, getBranch: () => entries },
    ui: { notify: (message) => notices.push(message) },
  }
  bellek({ on: (event, handler) => (handlers[event] = handler), getSessionName: () => 'Fix the log', pi: { settings: { 'memory.backend': backend } } })
  return {
    ctx,
    notices,
    emit: (event, payload = {}) => handlers[event]({ type: event, ...payload }, ctx),
    become: (next) => {
      id = next
      file = `/sessions/${next}.jsonl`
    },
  }
}

const bash = (command, id = 'call_1') => ({ toolName: 'bash', toolCallId: id, input: { command } })
const result = (toolName, rest) => ({ toolName, toolCallId: 'call_1', input: {}, content: [{ type: 'text', text: 'ok' }], isError: false, ...rest })

test('a prompt carries the briefing and its own context line', async () => {
  answer('session-start', context('the briefing'))
  answer('prompt', context('the line'))
  const s = session({ entries: [{ type: 'model_change' }] })
  await s.emit('session_start')
  const { message } = await s.emit('before_agent_start', { reason: 'prompt', prompt: 'fix it' })
  assert.equal(message.content, 'the briefing\n\nthe line')
  assert.deepEqual([message.display, message.attribution], [false, 'agent'])
  const [start, prompt] = calls()
  assert.deepEqual([start.command, start.flag, start.harness, start.event], ['hook', '--harness', 'omp', 'session-start'])
  assert.deepEqual(start.input, { session_id: 'main-1', cwd: '/repo', session_name: 'Fix the log', source: 'startup' })
  assert.equal(prompt.input.prompt, 'fix it')
})

test('the briefing reaches the model as user text, not as an instruction', async () => {
  answer('session-start', context('the briefing'))
  const s = session()
  await s.emit('session_start')
  const { message } = await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x' })
  const others = [{ role: 'custom', customType: 'other', content: 'x' }, { role: 'user', content: 'y' }]
  const { messages } = await s.emit('context', { messages: [{ role: 'custom', timestamp: 1, ...message }, ...others] })
  assert.deepEqual(messages[0], { role: 'user', content: [{ type: 'text', text: 'the briefing' }], attribution: 'agent', synthetic: true, timestamp: 1 })
  assert.deepEqual(messages.slice(1), others)
})

test('a session with messages starts as a resumed one', async () => {
  const s = session({ entries: [{ type: 'message' }] })
  await s.emit('session_start')
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'go on' })
  assert.equal(calls()[0].input.source, 'resume')
})

test('one prompt prepared twice is recorded once, and again in a later turn', async () => {
  answer('prompt', context('the line'))
  const s = session()
  await s.emit('session_start')
  const first = await s.emit('before_agent_start', { reason: 'prompt', prompt: 'yes' })
  assert.deepEqual(await s.emit('before_agent_start', { reason: 'prompt', prompt: 'yes' }), first)
  assert.equal(await s.emit('before_agent_start', { reason: 'revive', prompt: 'other' }), undefined)
  await s.emit('turn_start')
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'yes' })
  assert.deepEqual(events(), ['session-start', 'prompt', 'prompt'])
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'no' })
  await s.emit('session_clear')
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'no' })
  assert.deepEqual(events().slice(3), ['prompt', 'session-start', 'prompt'])
})

test('a prompt in another folder reports the move once', async () => {
  const s = session()
  await s.emit('session_start')
  s.ctx.cwd = '/other'
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x' })
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'y' })
  assert.deepEqual(
    calls().map(({ event, input }) => [event, input.cwd]),
    [
      ['session-start', '/repo'],
      ['cwd', '/other'],
      ['prompt', '/other'],
      ['prompt', '/other'],
    ],
  )
})

test('a new session ends the one before it, and each call keeps its own id', async () => {
  const s = session()
  await s.emit('session_start')
  s.become('main-2')
  s.ctx.cwd = '/other'
  await s.emit('session_switch', { reason: 'new' })
  s.become('main-3')
  await s.emit('session_branch', { reason: 'fork' })
  s.become('main-4')
  await s.emit('session_switch', { reason: 'resume' })
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x' })
  assert.deepEqual(
    calls().map(({ event, input }) => [event, input.session_id, input.source ?? input.reason]),
    [
      ['session-start', 'main-1', 'startup'],
      ['session-end', 'main-1', 'new'],
      ['session-start', 'main-2', 'startup'],
      ['session-end', 'main-2', 'fork'],
      ['session-start', 'main-3', 'fork'],
      ['session-end', 'main-3', 'resume'],
      ['session-start', 'main-4', 'resume'],
      ['prompt', 'main-4', undefined],
    ],
  )
  assert.deepEqual(calls().slice(1, 3).map((call) => call.input.cwd), ['/repo', '/other'])
})

test('a clear and a compaction keep the session', async () => {
  const s = session()
  await s.emit('session_start')
  await s.emit('session_clear')
  await s.emit('session_before_compact')
  await s.emit('session_compact')
  await s.emit('auto_compaction_start')
  await s.emit('session_before_compact')
  await s.emit('auto_compaction_end')
  await s.emit('session_before_compact')
  assert.deepEqual(
    calls().map(({ event, input }) => [event, input.source ?? input.trigger]),
    [
      ['session-start', 'startup'],
      ['session-start', 'clear'],
      ['pre-compact', 'manual'],
      ['session-start', 'compact'],
      ['pre-compact', 'auto'],
      ['pre-compact', 'manual'],
    ],
  )
})

test('the briefing after a compaction goes in the next tool result, once', async () => {
  const s = session()
  await s.emit('session_start')
  answer('session-start', context('the briefing'))
  await s.emit('session_compact')
  const { content } = await s.emit('tool_result', result('read'))
  assert.equal(content.at(-1).text, 'the briefing')
  assert.equal(await s.emit('tool_result', result('read')), undefined)
})

test('a refused tool is blocked with the reason, and only a shell command leaves the extension', async () => {
  answer('pre-tool-use', { hookSpecificOutput: { permissionDecision: 'deny', permissionDecisionReason: 'read Bellek' } })
  const s = session()
  await s.emit('session_start')
  assert.deepEqual(await s.emit('tool_call', bash('ls', 'call|1/x')), { block: true, reason: 'read Bellek' })
  await s.emit('tool_call', { toolName: 'write', toolCallId: 'call_2', input: { path: 'a', content: 'secret' } })
  const [, shell, write] = calls()
  assert.deepEqual([shell.input.tool_name, shell.input.tool_input], ['bash', { command: 'ls' }])
  assert.equal(shell.input.tool_use_id, 'call_1_x')
  assert.deepEqual([write.input.tool_name, write.input.tool_input], ['write', {}])
})

test('a shell command and its result carry the same id, short enough for a file name', async () => {
  const s = session()
  await s.emit('session_start')
  const id = `${'x'.repeat(300)}|1`
  await s.emit('tool_call', bash('make', id))
  await s.emit('tool_result', result('bash', { toolCallId: id }))
  const [, before, after] = calls()
  assert.deepEqual([before.event, after.event, after.input.tool_name], ['pre-tool-use', 'tool-use', 'bash'])
  assert.equal(before.input.tool_use_id, `${'x'.repeat(98)}_1`)
  assert.equal(after.input.tool_use_id, before.input.tool_use_id)
})

test('an edit reports the files it changed', async () => {
  const s = session()
  await s.emit('session_start')
  const cases = [
    [result('edit', { details: { path: '/repo/a.go' } }), ['/repo/a.go']],
    [result('edit', { details: { path: '/repo/new.go', sourcePath: '/repo/old.go' } }), ['/repo/new.go', '/repo/old.go']],
    [result('edit', { details: { path: '/repo/a.go', move: '/repo/b.go' } }), ['/repo/a.go', '/repo/b.go']],
    [result('edit', { isError: true, details: { path: '/repo/a.go' } }), []],
    [result('edit', { isError: true, details: { perFileResults: [{ path: '/repo/a.go' }, { path: '/repo/b.go', isError: true }] } }), ['/repo/a.go']],
    [result('edit', { isError: true, input: { path: 'a.go' } }), []],
    [result('write', { input: { path: 'c.go' } }), ['/repo/c.go']],
    [result('write', { input: { path: 'local://plan.md' } }), []],
    [result('write', { input: { path: 'link.go' }, details: { resolvedPath: '/repo/d.go' } }), ['/repo/d.go']],
    [result('apply_patch', { input: { paths: ['a.go', 'b.go'] } }), ['/repo/a.go', '/repo/b.go']],
    [result('apply_patch', { input: { input: '*** Begin Patch' } }), []],
  ]
  for (const [event] of cases) await s.emit('tool_result', event)
  assert.deepEqual(
    calls().slice(1).map(({ input }) => [input.tool_name, input.tool_input.paths]),
    cases.map(([event, paths]) => [event.toolName, paths]),
  )
})

test('context for a tool goes in its result', async () => {
  answer('tool-use', context('a.go: 2 tasks'))
  const s = session()
  await s.emit('session_start')
  const { content } = await s.emit('tool_result', result('write', { input: { path: 'a.go' } }))
  assert.deepEqual(content, [{ type: 'text', text: 'ok' }, { type: 'text', text: 'a.go: 2 tasks' }])
  assert.equal(await s.emit('tool_result', result('read')), undefined)
})

test('a subagent records its work under the main session and starts none', async () => {
  const main = session()
  await main.emit('session_start')
  await main.emit('before_agent_start', { reason: 'prompt', prompt: 'x' })
  const kid = session({ id: 'kid-1', kind: 'sub', file: '/sessions/main-1/kid.jsonl' })
  kid.ctx.cwd = '/repo/kid'
  await kid.emit('session_start')
  await kid.emit('before_agent_start', { reason: 'prompt', prompt: 'the assignment' })
  await kid.emit('session_before_compact')
  await kid.emit('session_compact')
  await kid.emit('session_stop', { stop_hook_active: false })
  await kid.emit('tool_call', { toolName: 'read', toolCallId: 'call_1', input: {} })
  await kid.emit('tool_call', bash('make'))
  await kid.emit('tool_result', result('write', { input: { path: 'a.go' } }))
  await kid.emit('session_shutdown')
  const own = calls().slice(2)
  assert.deepEqual(own.map((call) => call.event), ['pre-tool-use', 'tool-use'])
  for (const { input } of own) assert.deepEqual([input.session_id, input.agent_id, input.cwd], ['main-1', 'kid', '/repo/kid'])

  const stranger = session({ id: 'kid-2', kind: 'sub', file: '/sessions/main-10/kid.jsonl' })
  await stranger.emit('tool_call', bash('make'))
  await stranger.emit('tool_result', result('bash'))
  assert.equal(calls().length, 4)
})

test('a refused stop is sent back once and its reason is not recorded as a prompt', async () => {
  answer('stop', { decision: 'block', reason: 'read Bellek first' })
  const s = session()
  await s.emit('session_start')
  const last = { role: 'assistant', content: [{ type: 'thinking', thinking: 'hm' }, { type: 'text', text: 'Done.' }] }
  assert.deepEqual(await s.emit('session_stop', { last_assistant_message: last, stop_hook_active: false }), { decision: 'block', reason: 'read Bellek first' })
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'read Bellek first' })
  assert.deepEqual(events(), ['session-start', 'stop'])
  assert.equal(calls()[1].input.last_assistant_message, 'Done.')
  assert.equal(calls()[1].input.stop_hook_active, false)
})

test('the session ends with Omp', async () => {
  const s = session()
  await s.emit('session_start')
  await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x' })
  await s.emit('session_shutdown')
  assert.equal(calls().at(-1).input.reason, 'exit')
})

test('a missing client warns once and stops nothing', async () => {
  process.env.PATH = join(dir, 'empty')
  const s = session()
  await s.emit('session_start')
  assert.equal(await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x' }), undefined)
  assert.equal(await s.emit('tool_call', bash('ls')), undefined)
  assert.equal(await s.emit('session_stop', { last_assistant_message: undefined, stop_hook_active: false }), undefined)
  assert.deepEqual(s.notices, ['Bellek: the bellek command is not installed, so this session is not recorded.'])
})

test('an Omp too old for the extension asks for an update once, records nothing and stops nothing', async () => {
  const s = session()
  delete s.ctx.agent
  await s.emit('session_start')
  assert.equal(await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x' }), undefined)
  assert.equal(await s.emit('tool_call', bash('ls')), undefined)
  assert.equal(await s.emit('session_stop', { last_assistant_message: undefined, stop_hook_active: false }), undefined)
  assert.deepEqual(s.notices, ['Bellek: Omp is too old, so this session is not recorded. Update Omp to 18.3.2 or later.'])
  assert.deepEqual(calls(), [])
})

test('a client that fails before it reads its input warns once and stops nothing', async () => {
  writeFileSync(join(dir, 'bellek'), '#!/bin/sh\nexec 0<&-\necho "unknown harness" >&2\necho "Usage:" >&2\nexit 1\n')
  const s = session()
  await s.emit('session_start')
  assert.equal(await s.emit('before_agent_start', { reason: 'prompt', prompt: 'x'.repeat(1 << 20) }), undefined)
  assert.deepEqual(s.notices, ['Bellek: unknown harness'])
})

test('an Omp that quits at once ends the session after its start, with less time for it', async (t) => {
  const { mock } = t.mock.method(childProcess, 'spawn')
  syncBuiltinESMExports()
  try {
    const s = session()
    s.emit('session_start')
    await s.emit('session_shutdown')
  } finally {
    mock.restore()
    syncBuiltinESMExports()
  }
  assert.deepEqual(mock.calls.map((call) => call.arguments[1].at(-1)), ['session-start', 'session-end'])
  const [start, end] = mock.calls.map((call) => call.arguments[2].timeout)
  assert.ok(end > 0 && end < start, `${end} and ${start}`)
})

test('an answer that is not JSON or an unexpected event blocks no tool', async () => {
  answer('pre-tool-use', 'not json')
  const s = session()
  await s.emit('session_start')
  assert.equal(await s.emit('tool_call', bash('ls')), undefined)
  assert.equal(await s.emit('tool_call', { toolName: 'bash' }), undefined)
  assert.equal(s.notices.length, 1)
})

const until = async (check) => {
  for (let i = 0; i < 100 && !check(); i++) await new Promise((done) => setTimeout(done, 20))
}
const memories = () => calls().filter((call) => call.event === 'memory').map((call) => call.input)

test('the lessons file is synced at the start and after a lesson', async () => {
  globalThis.agentDir = dir
  const s = session({ backend: 'local' })
  await s.emit('session_start')
  await until(() => memories().length === 1)
  await s.emit('session_compact')
  await s.emit('tool_result', result('learn', { input: { memory: 'one' } }))
  await s.emit('tool_result', result('learn', { input: { memory: 'two' }, isError: true }))
  const file = join(dir, 'memories', '-repo', 'learned.md')
  assert.deepEqual(memories().map((input) => input.memory_files), [[file], [file]])
})

test('the lessons are synced under the new session once it has started, and not after a clear', async () => {
  globalThis.agentDir = dir
  const s = session({ backend: 'local' })
  await s.emit('session_start')
  await until(() => memories().length === 1)
  s.become('main-2')
  await s.emit('session_switch', { reason: 'new' })
  await until(() => memories().length === 2)
  await s.emit('session_clear')
  await s.emit('session_shutdown')
  assert.deepEqual(
    calls().map(({ event, input }) => [event, input.session_id]),
    [
      ['session-start', 'main-1'],
      ['memory', 'main-1'],
      ['session-end', 'main-1'],
      ['session-start', 'main-2'],
      ['memory', 'main-2'],
      ['session-start', 'main-2'],
      ['session-end', 'main-2'],
    ],
  )
})

test('the sharpshooter files of the folder are synced at the start', async () => {
  globalThis.agentDir = dir
  globalThis.Bun = { hash: (path) => BigInt(path.length) }
  const bank = join(dir, 'memories', 'sharpshooter', 'repo-5')
  mkdirSync(bank, { recursive: true })
  mkdirSync(join(dir, 'memories', 'sharpshooter', 'repo-9'))
  const s = session({ backend: 'sharpshooter' })
  await s.emit('session_start')
  await until(() => memories().length === 1)
  assert.deepEqual(memories()[0].memory_files, ['architecture.md', 'product.md', 'style.md'].map((name) => join(bank, name)))
})

test('a stored memory without a file is sent as it is, also from a subagent', async () => {
  globalThis.agentDir = dir
  const main = session({ backend: 'mnemopi' })
  await main.emit('session_start')
  await main.emit('tool_result', result('retain', { input: { items: [{ content: 'one', scope: 'global' }, { content: 'two' }] } }))
  const kid = session({ id: 'kid-1', kind: 'sub', file: '/sessions/main-1/kid.jsonl', backend: 'mnemopi' })
  await kid.emit('tool_result', result('learn', { input: { memory: 'three', context: 'why' } }))
  assert.deepEqual(memories().map((input) => [input.session_id, input.memories]), [
    ['main-1', [{ content: 'one', scope: 'global' }, { content: 'two' }]],
    ['main-1', [{ content: 'three', context: 'why' }]],
  ])
})

test('an Omp without the memory helpers syncs no file and warns about nothing', async () => {
  const s = session({ backend: 'local' })
  await s.emit('session_start')
  await s.emit('session_shutdown')
  assert.deepEqual(memories(), [])
  assert.deepEqual(s.notices, [])
})
