import { spawn } from 'node:child_process'
import { readdir } from 'node:fs/promises'
import { join, resolve } from 'node:path'

const OLDEST_OMP = '18.3.2'
const HOOK_TIMEOUT = 5000
const SHUTDOWN_TIMEOUT = 1800
const TYPE = 'bellek'
const SHELL = 'bash'
const EDITS = new Set(['edit', 'write', 'apply_patch'])
const MEMORY = new Set(['learn', 'retain'])

// Omp loads the extension again for every subagent but keeps this module, so a subagent
// finds the session of its main agent here, by the folder both keep their files in.
const mains = new Map()

const folderOf = (ctx) => ctx.sessionManager.getSessionFile?.()?.replace(/\.jsonl$/, '')

function mainOf(ctx) {
  const file = folderOf(ctx)
  return [...mains].find(([folder]) => file?.startsWith(`${folder}/`))?.[1]
}

function textOf(message) {
  const content = message?.content
  if (typeof content === 'string') return content
  return (content ?? []).filter((block) => block.type === 'text').map((block) => block.text).join('\n')
}

function editedPaths(event, cwd) {
  const details = event.details ?? {}
  const files = details.perFileResults ?? (event.isError ? [] : [details])
  let paths = files.filter((file) => !file.isError).flatMap((file) => [file.path, file.move, file.sourcePath, file.resolvedPath]).filter(Boolean)
  if (paths.length === 0 && !event.isError) paths = event.input.paths ?? [event.input.path]
  return paths.filter((path) => typeof path === 'string' && !path.includes('://')).map((path) => resolve(cwd, path))
}

// Omp's own helpers find its memory, so a version without them syncs no file.
async function memoryOf(cwd, settings) {
  try {
    const [{ lookup }, { getMemoryRoot }, { getAgentDir, getMemoriesDir }] = await Promise.all([
      import('@oh-my-pi/pi-coding-agent/config/registry'),
      import('@oh-my-pi/pi-coding-agent/memories'),
      import('@oh-my-pi/pi-utils'),
    ])
    const backend = lookup('memory.backend').get(settings)
    if (backend === 'local') return { backend, files: [join(getMemoryRoot(getAgentDir(), cwd), 'learned.md')] }
    if (backend !== 'sharpshooter') return { backend, files: [] }
    const root = join(getMemoriesDir(getAgentDir()), 'sharpshooter')
    const bank = (await readdir(root)).find((name) => name.endsWith(`-${Bun.hash(resolve(cwd)).toString(36)}`))
    return { backend, files: bank ? ['architecture.md', 'product.md', 'style.md'].map((name) => join(root, bank, name)) : [] }
  } catch {
    return { files: [] }
  }
}

export default function bellek(pi) {
  let id
  let cwd
  let ready = Promise.resolve()
  let pending = ''
  let answered
  let refusal
  let warned = false
  let compactTrigger = 'manual'

  const warn = (ctx, message) => {
    if (warned) return
    warned = true
    ctx.ui.notify(`Bellek: ${message}`, 'warning')
  }

  const hook = (event, ctx, input, timeout = HOOK_TIMEOUT) =>
    new Promise((done) => {
      const child = spawn('bellek', ['hook', '--harness', 'omp', event], { stdio: ['pipe', 'pipe', 'pipe'], timeout })
      let out = ''
      let err = ''
      child.stdout.on('data', (chunk) => (out += chunk))
      child.stderr.on('data', (chunk) => (err += chunk))
      child.stdin.on('error', () => {})
      child.on('error', (error) => {
        warn(ctx, error.code === 'ENOENT' ? 'the bellek command is not installed, so this session is not recorded.' : error.message)
        done({})
      })
      child.on('close', (code) => {
        if (code) warn(ctx, err.trim().split('\n')[0])
        try {
          done(JSON.parse(out))
        } catch {
          done({})
        }
      })
      child.stdin.end(JSON.stringify({ session_id: id, cwd, session_name: pi.getSessionName?.(), ...input }))
    })

  const context = (answer) => answer.hookSpecificOutput?.additionalContext ?? ''

  const take = () => {
    const text = pending
    pending = ''
    return text
  }

  const syncFiles = async (ctx, who) => {
    const { files } = await memoryOf(ctx.cwd, pi.pi.settings)
    if (files.length > 0) await hook('memory', ctx, { ...who, memory_files: files })
  }

  const start = (ctx, source) => {
    const left = { session_id: id, cwd }
    id = ctx.sessionManager.getSessionId()
    cwd = ctx.cwd
    const now = { session_id: id, cwd }
    const folder = folderOf(ctx)
    if (folder) mains.set(folder, id)
    pending = ''
    answered = undefined
    const moved = left.session_id !== undefined && left.session_id !== id
    ready = ready
      .then(() => moved && hook('session-end', ctx, { ...left, reason: source === 'startup' ? 'new' : source }))
      .then(() => hook('session-start', ctx, { ...now, source }))
      .then((answer) => {
        pending = context(answer)
      })
    if (source !== 'compact' && source !== 'clear') ready.then(() => syncFiles(ctx, now)).catch((error) => warn(ctx, error.message))
  }

  // An error in a tool_call handler blocks the tool, and Bellek must never stop the work.
  const on = (event, handler) =>
    pi.on(event, async (payload, ctx) => {
      try {
        if (!ctx.agent) return warn(ctx, `Omp is too old, so this session is not recorded. Update Omp to ${OLDEST_OMP} or later.`)
        return await handler(payload, ctx)
      } catch (error) {
        warn(ctx, String(error?.message ?? error))
        return undefined
      }
    })

  const onMain = (event, handler) => on(event, (payload, ctx) => (ctx.agent.kind === 'main' ? handler(payload, ctx) : undefined))

  onMain('session_start', (_, ctx) => {
    const resumed = ctx.sessionManager.getBranch().some((entry) => entry.type === 'message')
    start(ctx, resumed ? 'resume' : 'startup')
  })
  onMain('session_switch', (event, ctx) => start(ctx, event.reason === 'new' ? 'startup' : event.reason))
  onMain('session_branch', (_, ctx) => start(ctx, 'fork'))
  onMain('session_clear', (_, ctx) => start(ctx, 'clear'))

  onMain('auto_compaction_start', () => {
    compactTrigger = 'auto'
  })
  onMain('auto_compaction_end', () => {
    compactTrigger = 'manual'
  })
  onMain('session_before_compact', async (_, ctx) => {
    await ready
    await hook('pre-compact', ctx, { trigger: compactTrigger })
  })
  onMain('session_compact', (_, ctx) => start(ctx, 'compact'))

  // Omp may prepare one prompt more than once. Only the first is recorded, the rest get its answer.
  onMain('before_agent_start', async (event, ctx) => {
    if (event.reason === 'revive') return undefined
    if (answered?.prompt === event.prompt) return answered.result
    await ready
    if (ctx.cwd !== cwd) {
      cwd = ctx.cwd
      await hook('cwd', ctx, {})
    }
    // Omp sends the reason of a refused stop back as a prompt, which nobody typed.
    const line = event.prompt === refusal ? '' : context(await hook('prompt', ctx, { prompt: event.prompt }))
    const content = [take(), line].filter(Boolean).join('\n\n')
    const result = content ? { message: { customType: TYPE, content, display: false, attribution: 'agent' } } : undefined
    answered = { prompt: event.prompt, result }
    return result
  })
  // Omp sends a custom message with the weight of its own instructions to some models.
  // The briefing quotes other people, so it goes as plain user text.
  on('context', ({ messages }) => ({
    messages: messages.map((message) =>
      message.role === 'custom' && message.customType === TYPE
        ? { role: 'user', content: [{ type: 'text', text: message.content }], attribution: 'agent', synthetic: true, timestamp: message.timestamp }
        : message,
    ),
  }))
  onMain('turn_start', () => {
    answered = undefined
  })

  const caller = (ctx) => (ctx.agent.kind === 'main' ? { session_id: id } : { session_id: mainOf(ctx), agent_id: ctx.agent.id, cwd: ctx.cwd })
  const callId = (event) => event.toolCallId.replace(/[^\w-]/g, '_').slice(-100)

  on('tool_call', async (event, ctx) => {
    const who = caller(ctx)
    if (!who.session_id || (who.agent_id && event.toolName !== SHELL)) return undefined
    await ready
    const input = event.toolName === SHELL ? { command: event.input.command } : {}
    const answer = await hook('pre-tool-use', ctx, { ...who, tool_name: event.toolName, tool_use_id: callId(event), tool_input: input })
    const { permissionDecision, permissionDecisionReason } = answer.hookSpecificOutput ?? {}
    return permissionDecision === 'deny' ? { block: true, reason: permissionDecisionReason } : undefined
  })

  // The text goes in the tool's result, not in additionalContext, because it quotes what other
  // people wrote in Bellek and Omp gives additionalContext the weight of its own instructions.
  on('tool_result', async (event, ctx) => {
    const who = caller(ctx)
    await ready
    const texts = who.agent_id ? [] : [take()]
    if (who.session_id && (event.toolName === SHELL || EDITS.has(event.toolName))) {
      const paths = event.toolName === SHELL ? [] : editedPaths(event, ctx.cwd)
      const answer = await hook('tool-use', ctx, { ...who, tool_name: event.toolName, tool_use_id: callId(event), tool_input: { paths } })
      texts.push(context(answer))
    }
    if (who.session_id && MEMORY.has(event.toolName) && !event.isError) {
      const { backend, files } = await memoryOf(ctx.cwd, pi.pi.settings)
      const { memory: content, context, scope, items = [{ content, context, scope }] } = event.input
      await hook('memory', ctx, { ...who, ...(backend === 'local' ? { memory_files: files } : { memories: items }) })
    }
    const text = texts.filter(Boolean).join('\n\n')
    return text ? { content: [...event.content, { type: 'text', text }] } : undefined
  })

  onMain('session_stop', async (event, ctx) => {
    await ready
    const answer = await hook('stop', ctx, { last_assistant_message: textOf(event.last_assistant_message), stop_hook_active: event.stop_hook_active })
    refusal = answer.decision === 'block' ? answer.reason : undefined
    return refusal ? { decision: 'block', reason: refusal } : undefined
  })

  onMain('session_shutdown', async (_, ctx) => {
    const folder = folderOf(ctx)
    if (folder) mains.delete(folder)
    await ready
    await hook('session-end', ctx, { reason: 'exit' }, SHUTDOWN_TIMEOUT)
  })
}
