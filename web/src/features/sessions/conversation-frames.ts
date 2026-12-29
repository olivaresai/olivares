// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE DRIVER'S FRAMES, TOLD AS A CONVERSATION.
//
// An operated session's attach stream is one NDJSON line per I/O frame. The default
// view is what those frames ARE — an operator turn, an assistant reply, a tool call,
// a quiet system line, a result footer — never the wire. The raw line is kept on
// every item so the inspector can show it; an unknown shape is never dropped.

export const CONVERSATION_KINDS = [
  'operator',
  'assistant',
  'thought',
  'tool',
  'system',
  'result',
  'unknown',
] as const

export type ConversationKind = (typeof CONVERSATION_KINDS)[number]

/** A question the agent asks, a plan it proposes or the list it keeps: the three tool calls
 * the conversation paints as a card the person reads (and, for a question, answers). */
export interface ToolQuestion {
  question: string
  header: string
  multiSelect: boolean
  options: { label: string; description: string }[]
}
export interface ToolTodo {
  content: string
  status: string
  activeForm: string
  /** The tool's id for the item, where it keeps one (Claude Code's TaskCreate). */
  id?: string
}
export type ToolCard =
  | { kind: 'question'; questions: ToolQuestion[] }
  | { kind: 'plan'; plan: string }
  | { kind: 'todos'; todos: ToolTodo[] }

export interface ConversationItem {
  kind: ConversationKind
  id: string
  /** One-line reading of the item. */
  summary: string
  /** Full text for operator and assistant messages. */
  text?: string
  toolName?: string
  /** The agent reported the tool failed (ACP `status: "failed"`). */
  toolFailed?: boolean
  toolArgsSummary?: string
  /** The path a file tool or a search acts on, whole (from the working folder when it is in
   * it). `toolArgsSummary` ends with it; the console shows it through PathText. */
  toolPath?: string
  /** A command tool's (Bash) command, whole: the row shows it, not its JSON input. */
  toolCommand?: string
  /** The description the agent gave a command, when it gave one. */
  toolDescription?: string
  toolResultSummary?: string
  /** The call is a question, a plan or a todo list, read from its input. */
  toolCard?: ToolCard
  toolId?: string
  /** How long the tool has been running, from Claude Code's `tool_progress`. */
  toolElapsedSeconds?: number
  /** When the tool answered (RFC 3339), where the engine said; `at` is when it was called. */
  toolEndAt?: string
  /** The call runs in the background (Claude Code `is_backgrounded`): its answer is a
   * receipt, and its outcome comes with the task's notification. */
  toolBackground?: boolean
  /** A row of the turn its background work started: the call again, once it ended
   * (threadParts, from the fold's `taskEnded` line). */
  taskEnded?: boolean
  /** Where the call stands when the tool says so: still running (an ACP or Codex call
   * in progress), completed, failed or stopped (Claude Code's task frames). */
  toolStatus?: 'running' | 'completed' | 'failed' | 'stopped'
  /** Claude Code's id of the task the call started: a task update names only it. */
  taskId?: string
  /** What an edit changed: lines added and removed, and the first lines of its diff, each
   * marked `+`, `-` or ` ` (unchanged). `numbers`: where each line is in its file (a removed
   * one in the file before the edit), where the tool said; `wholeDiff` reads all of them. */
  toolDiff?: {
    added: number
    removed: number
    lines: string[]
    numbers?: number[]
  }
  /** The Agent call a subagent's call or reply belongs to (Claude Code
   * `parent_tool_use_id`). */
  parentToolId?: string
  /** The limit that stopped the turn (systemKind `rate_limit`): its window
   * (`five_hour`, `seven_day`…), when it resets (RFC 3339) and how much of it was used (0-1). */
  limitWindow?: string
  limitResetsAt?: string
  limitUtilization?: number
  model?: string
  /** The model a change of model left (systemKind `model`); `model` is the new one. */
  fromModel?: string
  /** When the engine read the frame (RFC 3339), where it said. */
  at?: string
  /** The attach sequence number of the frame that started this item; absent for an item
   * of the stored history, which comes before every frame. */
  seq?: number
  /** A subagent's reply (Claude Code `parent_tool_use_id`), not the session's own turn. */
  subagent?: boolean
  inputTokens?: number
  outputTokens?: number
  /** What this turn cost; absent when it cannot be known. */
  costUsd?: number
  /** Claude Code's `total_cost_usd`: the running total of its process, which a turn's
   * cost is read from (what it added to the total before it). */
  costTotalUsd?: number
  durationMs?: number
  /** Init frame's working directory, when the driver reported one. */
  cwd?: string
  /** Init frame's tool count: `systemText` words the session-start line from it. */
  toolCount?: number
  systemKind?: string
  /** The line a notice offers to send as the person's next message, as the engine wrote
   * it (`continue`: a destination it approved, "try again"). Sent only on their press. */
  continueWith?: string
  /** The message a reply belongs to: ACP `agent_message_chunk.messageId`, Claude Code
   * `message.id`. */
  messageId?: string
  /** How an ACP turn stopped, when it did not simply finish (`stopReason` other than
   * end_turn): cancelled, refusal, max_tokens, max_turn_requests, or what the agent sent. */
  stopReason?: string
  /** How many retry frames one retrying line stands for. */
  attempts?: number
  /** The HTTP status a retried provider call answered (Claude Code's `error_status`). */
  httpStatus?: number
  /** A result the tool marked as an error (Claude Code `is_error`, an `error_*`
   * subtype): its text is the failure, and it is shown (F1C). */
  resultFailed?: boolean
  /** The turn was interrupted (Claude Code's "[Request interrupted by user]" or an
   * engine turn_interrupted notice): the turn ended as asked; it is no failure and no message. */
  interrupted?: boolean
  /** Who requested the interruption when known (`agent` for another session, `system` for
   * Olivares, absent or `user` for the human operator). */
  interruptedBy?: 'user' | 'agent' | 'system'
  /** The images the person attached to this message, by the id the engine keeps them
   * under (operator rows only). */
  attachments?: { id: string; mediaType: string }[]
  /** The engine's id of the accepted input this message is (operator rows only); the
   * turn it began carries the same (`RunCheckpointDTO.input_id`). Absent until the
   * engine names it. */
  input_id?: string
  /** A `thought` item: the model's reasoning, whole, as the tool gave it;
   * chunks of one thought join here. Absent when the tool gave no words of it. */
  thinkingText?: string
  /** What the tool gave of the reasoning: its whole text, a summary of it, a block the
   * provider redacted, or only its mark (a signature with no words, or a tool that sends
   * none). The conversation says which instead of an empty box. */
  thinkingState?: ThinkingState
  /** The thought is still arriving: the newest thought of a turn that is running. */
  thinkingLive?: boolean
  /** The call's input as the tool sent it, whole (the engine already redacted it): what the
   * opened call shows by name and, one click away, raw. */
  toolInput?: unknown
  /** The call's result as the frame carries it, whole: what the opened call shows, cut with
   * «Show all» when long. Absent while the call runs or when the frame carries none. */
  toolResultText?: string
  /** The frame carries a preview of a result the tool kept whole elsewhere (Claude Code's
   * <persisted-output>): the opened call reads it whole from the engine. */
  toolResultPartial?: boolean
  /** A command's exit code, where the tool says it. */
  toolExitCode?: number
  /** What the call does, in the person's terms, read from each tool's own name
   * for it on its wire. */
  toolKind?: ToolKind
  /** An MCP tool's server and that server's own name for the tool. */
  toolServer?: string
  toolServerTool?: string
  /** A change of the agent's task list: what this call added, started and
   * finished, and the whole list after it. */
  taskChange?: TaskChange
  /** A wait of the turn: a scheduled wake-up (until when), a watch on a
   * process, an approval the person has not given yet. */
  waitKind?: 'wakeup' | 'monitor' | 'approval'
  waitUntil?: string
  /** Every source line that built this item, in order. Never empty. */
  raw: string[]
}

export type ThinkingState = 'full' | 'summary' | 'redacted' | 'omitted'

export type ToolKind =
  | 'command'
  | 'read'
  | 'edit'
  | 'search'
  | 'web'
  | 'mcp'
  | 'skill'
  | 'agent'
  | 'tasks'
  | 'question'
  | 'plan'
  | 'wait'
  | 'other'

export interface TaskChange {
  added: string[]
  started: string[]
  done: string[]
  list: ToolTodo[]
}

/** What Claude Code writes, as a user frame, when the person interrupts a turn (and, after
 * "for tool use", when the interrupt lands on a tool call). */
const INTERRUPT_MARKER = '[Request interrupted by user'

const SUMMARY_CAP = 96

export function truncateSummary(value: string, cap = SUMMARY_CAP): string {
  const compact = value.replace(/\s+/g, ' ').trim()
  if (compact.length <= cap) return compact
  return `${compact.slice(0, Math.max(0, cap - 1)).trimEnd()}…`
}

// The escape sequences a terminal tool writes: colour and cursor (CSI), links and titles
// (OSC, ended by BEL or ST), and the short ones (a character set, a reverse index).
// Codex logs its errors in colour (acceptance: the console showed
// "\u001b[2m…\u001b[31mERROR\u001b[0m" as text).
const ANSI =
  // eslint-disable-next-line no-control-regex -- the point is to remove them.
  /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[ -/]*[0-~]/g

/** A tool's line as a person reads it: without terminal escape sequences. */
export function stripAnsi(value: string): string {
  return value.replace(ANSI, '')
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null
}

function asString(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value : undefined
}

function asNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

function summariseUnknown(value: unknown): string {
  if (typeof value === 'string') return truncateSummary(value)
  if (typeof value === 'number' || typeof value === 'boolean')
    return truncateSummary(String(value))
  if (value === null || value === undefined) return ''
  try {
    return truncateSummary(JSON.stringify(value))
  } catch {
    return truncateSummary(String(value))
  }
}

/** A tool call's summary, and its path whole when it acts on one. */
function toolFields(
  input: unknown,
  cwd: string | undefined,
): Pick<ConversationItem, 'toolArgsSummary' | 'toolPath'> {
  const { summary, path } = toolTarget(input, cwd)
  return path
    ? { toolArgsSummary: summary, toolPath: path }
    : { toolArgsSummary: summary }
}

/** A path inside the working folder is read from there; any other path is read whole. */
function insideFolder(path: string, cwd: string | undefined): string {
  const folder = cwd?.replace(/\/+$/, '')
  return folder && path.startsWith(`${folder}/`)
    ? path.slice(folder.length + 1)
    : path
}

/**
 * A TOOL CALL IN THE TOOL'S OWN SHORT FORM: what it acts on, never its JSON
 * (0.3 read `Write {"file_path":"/home/…`). A command is the command, a file tool its
 * path inside the working folder, a search its pattern, a subagent its description; any
 * other tool its first words (its fields stay for the expanded row).
 */
function toolTarget(
  input: unknown,
  cwd: string | undefined,
): { summary: string; path?: string } {
  const rec = asRecord(input)
  if (!rec) return { summary: summariseUnknown(input) }
  // A path stays whole: the console cuts it in its middle (PathText) and keeps all of it.
  const path = (key: string) => {
    const value = asString(rec[key])
    return value ? insideFolder(value, cwd) : undefined
  }
  const command = Array.isArray(rec.command)
    ? rec.command.filter((part) => typeof part === 'string').join(' ')
    : (asString(rec.command) ??
      asString(rec.CommandLine) ??
      asString(rec.command_line) ??
      asString(rec.commandLine))
  if (command) return { summary: truncateSummary(command) }
  const file =
    path('file_path') ??
    path('notebook_path') ??
    path('TargetFile') ??
    path('Path') ??
    path('AbsolutePath')
  if (file) return { summary: file, path: file }
  const role = asString(rec.Role)
  const subPrompt = asString(rec.Prompt)
  if (role && subPrompt)
    return { summary: truncateSummary(`${role} · ${subPrompt}`) }
  const pattern = asString(rec.pattern)
  if (pattern) {
    const where = path('path')
    return where
      ? { summary: `${truncateSummary(pattern)} · ${where}`, path: where }
      : { summary: truncateSummary(pattern) }
  }
  for (const key of ['url', 'query', 'description', 'skill']) {
    const value = asString(rec[key])
    if (value) return { summary: truncateSummary(value) }
  }
  const where = path('path')
  if (where) return { summary: where, path: where }
  // Any other tool reads by its first words; its fields stay for the expanded row.
  const first = Object.values(rec).map(asString).find(Boolean)
  return { summary: first ? truncateSummary(first) : '' }
}

/** The lines of a diff excerpt: an edit is shown by its first few changed lines. */
const EXCERPT_LINES = 6

type ToolDiff = NonNullable<ConversationItem['toolDiff']>

function linesOf(text: string): string[] {
  return text === '' ? [] : text.replace(/\n$/, '').split('\n')
}

/** `whole`: the lines are the whole file, so each is numbered from its first. */
function diffOf(
  removed: string[],
  added: string[],
  limit: number,
  whole = false,
): ToolDiff {
  const lines = [
    ...removed.map((line) => `-${line}`),
    ...added.map((line) => `+${line}`),
  ].slice(0, limit)
  return {
    added: added.length,
    removed: removed.length,
    lines,
    ...(whole && lines.length > 0
      ? { numbers: lines.map((_, i) => i + 1) }
      : {}),
  }
}

/** A patch as a diff: its counts, and its lines from the first change on, with the unchanged
 * line before it, each with its number where every hunk says where it starts. */
function patchDiff(
  hunks: readonly {
    oldStart?: number
    newStart?: number
    lines: readonly string[]
  }[],
  limit: number,
): ToolDiff | undefined {
  const lines = hunks.flatMap((hunk) => hunk.lines)
  const first = lines.findIndex((line) => line[0] === '+' || line[0] === '-')
  if (first < 0) return undefined
  const numbers = hunks.flatMap((hunk) => {
    let before = hunk.oldStart ?? Number.NaN
    let after = hunk.newStart ?? Number.NaN
    return hunk.lines.map((line) => {
      const number = line[0] === '-' ? before : after
      if (line[0] !== '+') before++
      if (line[0] !== '-') after++
      return number
    })
  })
  const start = Math.max(0, first - 1)
  return {
    added: lines.filter((line) => line[0] === '+').length,
    removed: lines.filter((line) => line[0] === '-').length,
    lines: lines.slice(start, start + limit),
    ...(numbers.some(Number.isNaN)
      ? {}
      : { numbers: numbers.slice(start, start + limit) }),
  }
}

/** The card a question, plan or todo call stands for, read from its input; undefined when
 * the call is another tool or its input is not the shape the tool sends (the call then
 * stays an ordinary tool row). */
function inputCard(
  name: string,
  input: Record<string, unknown> | null,
): ToolCard | undefined {
  if (name === 'AskUserQuestion' && Array.isArray(input?.questions)) {
    const questions: ToolQuestion[] = []
    for (const q of input.questions) {
      const rec = asRecord(q)
      const question = asString(rec?.question)
      if (!rec || !question || !Array.isArray(rec.options)) return undefined
      questions.push({
        question,
        header: asString(rec.header) ?? '',
        multiSelect: rec.multiSelect === true,
        options: rec.options.flatMap((o) => {
          const label = asString(asRecord(o)?.label)
          return label
            ? [{ label, description: asString(asRecord(o)?.description) ?? '' }]
            : []
        }),
      })
    }
    return questions.length > 0 ? { kind: 'question', questions } : undefined
  }
  if (name === 'ExitPlanMode' && asString(input?.plan))
    return { kind: 'plan', plan: input!.plan as string }
  if (name === 'TodoWrite' && Array.isArray(input?.todos)) {
    const todos = input.todos.flatMap((t) => {
      const content = asString(asRecord(t)?.content)
      return content
        ? [
            {
              content,
              status: asString(asRecord(t)?.status) ?? 'pending',
              activeForm: asString(asRecord(t)?.activeForm) ?? '',
            },
          ]
        : []
    })
    return { kind: 'todos', todos }
  }
  return undefined
}

/** An edit told by its own input, until the tool answers with its diff. */
function inputDiff(
  name: string,
  input: Record<string, unknown> | null,
  limit = EXCERPT_LINES,
): ToolDiff | undefined {
  const tool = name.toLowerCase()
  if (tool === 'write' && typeof input?.content === 'string')
    return diffOf([], linesOf(input.content), limit, true)
  if (
    tool === 'edit' &&
    typeof input?.old_string === 'string' &&
    typeof input.new_string === 'string'
  )
    return diffOf(linesOf(input.old_string), linesOf(input.new_string), limit)
  return undefined
}

/** WHAT A CALL DOES, IN A PERSON'S TERMS, from the tool's own name for it.
 * Claude Code's names (its tools and an MCP server's `mcp__<server>__<tool>`); a name not
 * here is `other`, a row that opens to its raw content, never dropped. */
const CLAUDE_KINDS: Record<string, ToolKind> = {
  bash: 'command',
  bashoutput: 'command',
  killshell: 'command',
  killbash: 'command',
  read: 'read',
  notebookread: 'read',
  edit: 'edit',
  write: 'edit',
  multiedit: 'edit',
  notebookedit: 'edit',
  grep: 'search',
  glob: 'search',
  ls: 'search',
  webfetch: 'web',
  websearch: 'web',
  skill: 'skill',
  agent: 'agent',
  task: 'agent',
  todowrite: 'tasks',
  taskcreate: 'tasks',
  taskupdate: 'tasks',
  tasklist: 'tasks',
  askuserquestion: 'question',
  exitplanmode: 'plan',
  schedulewakeup: 'wait',
  monitor: 'wait',
}

export function claudeToolKind(name: string): ToolKind {
  if (name.startsWith('mcp__')) return 'mcp'
  return CLAUDE_KINDS[name.toLowerCase()] ?? 'other'
}

/** An MCP tool's server and its own name for the tool: `mcp__github__create_issue`. */
function mcpNames(
  name: string,
): Pick<ConversationItem, 'toolServer' | 'toolServerTool'> {
  const [, server, ...tool] = name.split('__')
  return name.startsWith('mcp__') && server && tool.length
    ? { toolServer: server, toolServerTool: tool.join('__') }
    : {}
}

/** Parses a raw subagent transcript tool line such as `Bash {"command":"ls -altrh"}` into a
 * ConversationItem so callWords() renders it in human-readable form instead of raw JSON. */
export function toolCallFromText(
  text: string,
  cwd?: string,
): ConversationItem | null {
  const m = /^([A-Za-z0-9_.:-]+)\s+(\{[\s\S]*\})\s*$/.exec(text.trim())
  if (!m) return null
  const name = m[1]!
  let parsed: unknown
  try {
    parsed = JSON.parse(m[2]!)
  } catch {
    return null
  }
  const rec = asRecord(parsed)
  if (!rec) return null
  const toolKind = claudeToolKind(name)
  const fields = toolFields(rec, cwd)
  const command =
    toolKind === 'command'
      ? Array.isArray(rec.command)
        ? rec.command.filter((p) => typeof p === 'string').join(' ')
        : (asString(rec.command) ??
          asString(rec.CommandLine) ??
          asString(rec.command_line) ??
          asString(rec.commandLine))
      : undefined
  return {
    id: `lineage-tool:${name}`,
    kind: 'tool',
    summary: fields.toolArgsSummary ?? name,
    toolName: name,
    toolKind,
    toolInput: rec,
    ...mcpNames(name),
    ...fields,
    ...(command ? { toolCommand: command } : {}),
    raw: [text],
  }
}

/** ACP's `kind` of a tool call (the Agent Client Protocol's ToolKind), in the same terms. */
const ACP_KINDS: Record<string, ToolKind> = {
  read: 'read',
  edit: 'edit',
  delete: 'edit',
  move: 'edit',
  search: 'search',
  execute: 'command',
  fetch: 'web',
}

/** The exit code Claude Code puts first in a failed command's result («Exit code 2»). */
function exitCodeOf(text: string): number | undefined {
  const code = /^Exit code (-?\d+)/.exec(text)?.[1]
  return code === undefined ? undefined : Number(code)
}

/** Claude Code's preview of an output it kept beside its transcript (measured on 2.1.325). */
const PERSISTED_OUTPUT = '<persisted-output>'

/** What changed between two task lists, by each item's words. */
function taskChangeOf(
  before: readonly ToolTodo[] | undefined,
  after: ToolTodo[],
): TaskChange {
  const was = new Map((before ?? []).map((t) => [t.content, t.status]))
  const moved = (status: string) =>
    after
      .filter((t) => t.status === status && was.get(t.content) !== status)
      .map((t) => t.content)
  return {
    added: after.filter((t) => !was.has(t.content)).map((t) => t.content),
    started: moved('in_progress'),
    done: moved('completed'),
    list: after,
  }
}

/** The task list as it stood after the last change of the same agent (the session's own,
 * or one subagent's). */
function lastTaskList(
  items: readonly ConversationItem[],
  parent: string | undefined,
): ToolTodo[] | undefined {
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i]!
    if (item.taskChange && item.parentToolId === parent)
      return item.taskChange.list
  }
  return undefined
}

/** The task list after one of Claude Code's task calls, or undefined for a call that does
 * not change it (or an update of an item the list does not hold). TodoWrite sends the whole
 * list; a Claude 5 session keeps it one item at a time, TaskCreate adding one and
 * TaskUpdate changing or deleting it by the id TaskCreate's result gave (as the activity
 * folds them, modules/sessions/session_activity_fold.go). */
function claudeTaskList(
  name: string,
  input: Record<string, unknown> | null,
  list: readonly ToolTodo[] | undefined,
): ToolTodo[] | undefined {
  if (name === 'TodoWrite') {
    const card = inputCard(name, input)
    return card?.kind === 'todos' ? card.todos : undefined
  }
  if (name === 'TaskCreate') {
    const content = asString(input?.subject)
    return content
      ? [
          ...(list ?? []),
          {
            content,
            status: 'pending',
            activeForm: asString(input?.activeForm) ?? '',
          },
        ]
      : undefined
  }
  if (name === 'TaskUpdate') {
    const id = asString(input?.taskId)
    const at = list?.findIndex((t) => id !== undefined && t.id === id) ?? -1
    if (!list || at < 0) return undefined
    const status = asString(input?.status)
    if (status === 'deleted') return list.filter((_, i) => i !== at)
    return list.map((t, i) =>
      i === at
        ? {
            ...t,
            status: status ?? t.status,
            content: asString(input?.subject) ?? t.content,
            activeForm: asString(input?.activeForm) ?? t.activeForm,
          }
        : t,
    )
  }
  return undefined
}

/** TaskCreate's result names the item's id: the lists that hold the item learn it, so a
 * later TaskUpdate finds it. */
function withTaskId(
  items: ConversationItem[],
  call: ConversationItem,
  outcome: unknown,
): ConversationItem[] {
  const id = asString(asRecord(asRecord(outcome)?.task)?.id)
  const subject = asString(asRecord(call.toolInput)?.subject)
  if (call.toolName !== 'TaskCreate' || !id || !subject) return items
  return items.map((item) =>
    item.taskChange && item.parentToolId === call.parentToolId
      ? {
          ...item,
          taskChange: {
            ...item.taskChange,
            list: item.taskChange.list.map((t) =>
              t.content === subject && !t.id ? { ...t, id } : t,
            ),
          },
        }
      : item,
  )
}

/** A plan's status in the task list's words: Codex says `inProgress`. */
function todoStatus(status: unknown): string {
  const s = asString(status) ?? 'pending'
  return s === 'inProgress' ? 'in_progress' : s
}

/** What a thought gives: a block with no words gave only its mark; Claude 4 and
 * later models return a summary of their thinking, Claude 3 models the whole of it
 * (Anthropic, extended thinking). */
function claudeThinkingState(
  model: string | undefined,
  text: string,
): ThinkingState {
  if (!text.trim()) return 'omitted'
  return model && /claude-3/i.test(model) ? 'full' : 'summary'
}

/** The diff the tool answered with (Claude Code `tool_use_result.structuredPatch`, or the
 * content of a file it created): its counts, and its lines from the first change on, with
 * the unchanged line before it. */
function answeredDiff(
  outcome: unknown,
  limit = EXCERPT_LINES,
): ToolDiff | undefined {
  const rec = asRecord(outcome)
  if (!rec) return undefined
  const hunks = Array.isArray(rec.structuredPatch) ? rec.structuredPatch : []
  const patch = patchDiff(
    hunks.map((raw) => {
      const hunk = asRecord(raw)
      return {
        oldStart: asNumber(hunk?.oldStart),
        newStart: asNumber(hunk?.newStart),
        lines: (Array.isArray(hunk?.lines) ? hunk.lines : []).filter(
          (line): line is string =>
            typeof line === 'string' && !line.startsWith('\\'),
        ),
      }
    }),
    limit,
  )
  if (patch) return patch
  return rec.type === 'create' && typeof rec.content === 'string'
    ? diffOf([], linesOf(rec.content), limit, true)
    : undefined
}

/** What a Codex file change did: the lines it added and removed over every file it names, and
 * the lines of the first. A new or a deleted file comes as its content, any other as a patch. */
function codexDiff(
  changes: readonly Record<string, unknown>[],
  limit = EXCERPT_LINES,
): ToolDiff | undefined {
  const diffs = changes.flatMap((change): ToolDiff[] => {
    const text = asString(change.diff)
    if (!text) return []
    const hunks: { oldStart: number; newStart: number; lines: string[] }[] = []
    for (const line of linesOf(text)) {
      const at = /^@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(line)
      if (at)
        hunks.push({
          oldStart: Number(at[1]),
          newStart: Number(at[2]),
          lines: [],
        })
      else if (!line.startsWith('\\')) hunks.at(-1)?.lines.push(line || ' ')
    }
    const patch = patchDiff(hunks, limit)
    if (patch) return [patch]
    const kind = asString(asRecord(change.kind)?.type) ?? asString(change.kind)
    if (kind === 'add') return [diffOf([], linesOf(text), limit, true)]
    if (kind === 'delete') return [diffOf(linesOf(text), [], limit, true)]
    return []
  })
  const first = diffs[0]
  if (!first) return undefined
  return {
    ...first,
    added: diffs.reduce((sum, diff) => sum + diff.added, 0),
    removed: diffs.reduce((sum, diff) => sum + diff.removed, 0),
  }
}

/** An edit's diff with every line, for the opened call. Its row keeps the first ones, so the
 * rest are read again here from the frames the item holds, and nothing is kept twice. */
export function wholeDiff(item: ConversationItem): ToolDiff | undefined {
  const own = item.toolDiff
  if (!own || own.lines.length < EXCERPT_LINES) return own
  const input = asRecord(item.toolInput)
  const all = Number.POSITIVE_INFINITY
  for (const raw of item.raw.toReversed()) {
    let frame: Record<string, unknown> | null
    try {
      frame = asRecord(JSON.parse(raw) as unknown)
    } catch {
      continue
    }
    const params = asRecord(frame?.params)
    const update = asRecord(params?.update)
    const changes = asRecord(params?.item)?.changes
    const diff =
      answeredDiff(frame?.tool_use_result ?? frame?.toolUseResult, all) ??
      (Array.isArray(changes)
        ? codexDiff(
            changes
              .map(asRecord)
              .filter((c): c is Record<string, unknown> => !!c),
            all,
          )
        : undefined) ??
      (update
        ? acpToolDiff(update, input, asString(update.kind), all)
        : undefined)
    if (diff && diff.added === own.added && diff.removed === own.removed)
      return diff
  }
  const sent = inputDiff(item.toolName ?? '', input, all)
  return sent && sent.added === own.added && sent.removed === own.removed
    ? sent
    : own
}

/** The answer to a call started in the background is a receipt (an id and where its output
 * goes), not the call's result. */
function isReceipt(outcome: unknown): boolean {
  const rec = asRecord(outcome)
  return (
    asString(rec?.backgroundTaskId) !== undefined ||
    asString(rec?.status) === 'async_launched'
  )
}

function contentBlocks(value: unknown): Record<string, unknown>[] {
  if (Array.isArray(value)) {
    return value.map(asRecord).filter((b): b is Record<string, unknown> => !!b)
  }
  const rec = asRecord(value)
  if (rec?.content !== undefined) return contentBlocks(rec.content)
  return []
}

function textFromContent(value: unknown): string {
  if (typeof value === 'string') return value
  const rec = asRecord(value)
  if (typeof rec?.content === 'string') return rec.content
  const blocks = contentBlocks(value)
  const parts: string[] = []
  for (const block of blocks) {
    if (block.type === 'text' && typeof block.text === 'string') {
      parts.push(block.text)
    }
  }
  if (parts.length > 0) return parts.join('')
  if (typeof rec?.text === 'string') return rec.text
  return ''
}

function toolUses(value: unknown): Record<string, unknown>[] {
  return contentBlocks(value).filter((b) => b.type === 'tool_use')
}

function toolResults(value: unknown): Record<string, unknown>[] {
  return contentBlocks(value).filter((b) => b.type === 'tool_result')
}

function messageOf(frame: Record<string, unknown>): unknown {
  return frame.message ?? frame
}

function nextId(kind: ConversationKind, index: number, hint?: string): string {
  return hint && hint.trim() ? `${kind}-${hint}` : `${kind}-${index}`
}

/**
 * What a hook frame tells the person: `undefined` for a frame that is no hook, `''` for a hook
 * that started or passed (nothing to tell), and for one that failed, the reason in the
 * hook's own words (its stderr or output, else its name).
 */
function hookNotice(frame: Record<string, unknown>): string | undefined {
  const subtype = asString(frame.subtype)
  if (subtype === 'hook_started') return ''
  if (subtype !== 'hook_response') return undefined
  const exit = asNumber(frame.exit_code)
  const outcome = asString(frame.outcome)
  if (outcome !== 'error' && outcome !== 'cancelled' && !exit) return ''
  return (
    [frame.stderr, frame.output, frame.stdout, frame.hook_name]
      .map((v) => asString(v)?.trim())
      .find((v) => v) ?? 'hook'
  )
}

function systemSummary(frame: Record<string, unknown>):
  | {
      summary: string
      systemKind: string
      cwd?: string
      model?: string
      toolCount?: number
    }
  | undefined {
  const subtype = asString(frame.subtype) ?? ''
  if (subtype === 'init') {
    const tools = Array.isArray(frame.tools) ? frame.tools.length : 0
    const model = asString(frame.model)
    const cwd = asString(frame.cwd)
    // The English line is the fallback text; the rendered one comes from the catalog
    // (`systemText`, from `model` and `toolCount`).
    const parts = ['Session started']
    if (model) parts.push(model)
    if (tools > 0) parts.push(`${tools} tools`)
    return {
      summary: parts.join(' · '),
      systemKind: 'init',
      cwd,
      model,
      toolCount: tools,
    }
  }
  if (subtype === 'permission' || subtype === 'permission_prompt') {
    const tool = asString(frame.tool) ?? asString(frame.tool_name)
    return {
      summary: tool ? `Permission · ${tool}` : 'Permission prompt',
      systemKind: 'permission',
    }
  }
  return undefined
}

/** The system frames that speak to the person and say no level: the tool went on with
 * another model. */
const MODEL_WORDS = new Set([
  'model_fallback',
  'model_refusal_fallback',
  'model_refusal_no_fallback',
  'model_consent_fallback',
])

/**
 * A SYSTEM FRAME IS A ROW ONLY WHEN IT HAS WORDS FOR THE PERSON, never by its wire name: a
 * subtype is the tool's own word for its bookkeeping, and painted it read "status" above every
 * message (Claude Code 2.1.334 sends one before each request to its provider). What its schema
 * shows a person is shown in its own words: an `informational` frame above the level its own
 * transcript mode keeps to itself, a `notification` that is not routine, a change of model.
 * Every other one, and every new one, joins the line before it for the inspector.
 */
function systemWords(
  frame: Record<string, unknown>,
): { words: string; warns: boolean } | undefined {
  const subtype = asString(frame.subtype) ?? ''
  const level = asString(frame.level)
  const priority = asString(frame.priority)
  const speaks =
    MODEL_WORDS.has(subtype) ||
    (subtype === 'informational' && level !== 'info') ||
    (subtype === 'notification' &&
      (priority === 'high' || priority === 'immediate')) ||
    level === 'warning' ||
    level === 'error'
  if (!speaks) return undefined
  const words = stripAnsi(
    asString(frame.content) ?? asString(frame.text) ?? '',
  ).trim()
  // Markup is what the tool tells the model.
  if (!words || words.startsWith('<')) return undefined
  return { words, warns: level !== 'notice' }
}

/** The last line of a compaction in this turn, if it has one. */
function lastCompaction(items: readonly ConversationItem[]): number {
  for (let i = items.length - 1; i >= 0; i--) {
    const { kind, systemKind } = items[i]!
    if (systemKind === 'compacting' || systemKind === 'compacted') return i
    if (kind === 'operator' || kind === 'result' || kind === 'assistant')
      return -1
  }
  return -1
}

/**
 * COMPACTION IS ONE LINE THAT TELLS HOW IT STANDS: «Compacting…» while the tool summarizes the
 * conversation, then that it is compacted, or that it could not be; one that was given up
 * leaves none. Every other status (a request to the provider, a change of mode) is the tool's
 * bookkeeping.
 */
function foldStatus(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  raw: string,
  at: string | undefined,
): ConversationItem[] {
  const last = lastCompaction(items)
  const open = items[last]?.systemKind === 'compacting'
  const result = asString(frame.compact_result)
  const kind =
    asString(frame.subtype) === 'compact_boundary'
      ? 'compacted'
      : asString(frame.status) === 'compacting'
        ? 'compacting'
        : open
          ? result === 'success'
            ? 'compacted'
            : result === 'failed'
              ? 'compactFailed'
              : 'quiet'
          : undefined
  if (!kind) return foldQuiet(items, raw, 'status')
  // A line takes what it becomes; a compaction that begins after one that ended is another.
  if (last >= 0 && (open || kind === 'compacted'))
    return items.map((item, i) =>
      i === last
        ? { ...item, systemKind: kind, raw: [...item.raw, raw] }
        : item,
    )
  return [
    ...items,
    {
      kind: 'system',
      id: nextId('system', items.length, asString(frame.uuid)),
      summary: 'Compaction',
      systemKind: kind,
      ...(at ? { at } : {}),
      raw: [raw],
    },
  ]
}

function rateLimitSummary(frame: Record<string, unknown>): string {
  const info = asRecord(frame.rate_limit_info)
  const status = asString(info?.status) ?? 'rate limit'
  const type = asString(info?.rateLimitType)
  const utilization = asNumber(info?.utilization)
  const parts = [status.replace(/_/g, ' ')]
  if (type) parts.push(type.replace(/_/g, ' '))
  if (utilization !== undefined) parts.push(`${Math.round(utilization * 100)}%`)
  return truncateSummary(parts.join(' · '))
}

/** The system lines a conversation view leaves out: the tool's bookkeeping with no row. */
export const isQuiet = (item: ConversationItem): boolean =>
  item.systemKind === 'quiet'

/**
 * THE TOOL'S OWN BOOKKEEPING IS NO CONVERSATION ROW. A thinking-token counter and a
 * rate limit report that says `allowed` are neither a turn the person took nor words the
 * assistant said: painted as rows they read "thinking tokens" before the answer and
 * "allowed · five hour" after it. The line joins the item before it, so the inspector keeps
 * it and a streamed answer around it stays one message. With nothing before it, or only
 * the tool's printed output (a terminal block shows every raw line it holds), it is a quiet
 * item of its own that both views leave out. That one line is therefore not reachable in
 * the inspector: it carries no words and no turn, and only a line that opens the
 * conversation or follows printed output ends up there.
 */
function foldQuiet(
  items: ConversationItem[],
  trimmed: string,
  summary: string,
): ConversationItem[] {
  const last = items[items.length - 1]
  if (last && last.systemKind !== 'output')
    return [...items.slice(0, -1), { ...last, raw: [...last.raw, trimmed] }]
  return [
    ...items,
    {
      kind: 'system',
      id: nextId('system', items.length),
      summary,
      systemKind: 'quiet',
      raw: [trimmed],
    },
  ]
}

/**
 * THE LIMIT THAT STOPPED THE TURN IS ONE SENTENCE; ANY OTHER LIMIT STATE IS NO ROW.
 * A refusal (`rejected`) stopped the turn: its row says which window, how much was used and
 * when it resets. A warning, a window nearly used or an overage did not: that is the usage
 * meter beside the account, and 0.3's "allowed warning · seven day · 93%" row
 * read as an event of the conversation.
 */
function rateLimitStop(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  trimmed: string,
): ConversationItem[] {
  const info = asRecord(frame.rate_limit_info)
  const status = asString(info?.status) ?? ''
  if (status === 'allowed' || status === 'allowed_warning')
    return foldQuiet(items, trimmed, rateLimitSummary(frame))
  const window = asString(info?.rateLimitType)
  const reset = new Date((asNumber(info?.resetsAt) ?? Number.NaN) * 1000)
  const used =
    asNumber(info?.utilization) ??
    (window
      ? asNumber(
          asRecord(asRecord(info?.unifiedWindows)?.[window])?.utilization,
        )
      : undefined)
  return [
    ...items,
    {
      kind: 'system',
      id: nextId('system', items.length, asString(frame.uuid)),
      summary: rateLimitSummary(frame),
      systemKind: 'rate_limit',
      ...(window ? { limitWindow: window } : {}),
      ...(Number.isNaN(reset.getTime())
        ? {}
        : { limitResetsAt: reset.toISOString() }),
      ...(used !== undefined ? { limitUtilization: used } : {}),
      raw: [trimmed],
    },
  ]
}

function resultFields(
  frame: Record<string, unknown>,
): Pick<
  ConversationItem,
  | 'model'
  | 'inputTokens'
  | 'outputTokens'
  | 'costUsd'
  | 'costTotalUsd'
  | 'durationMs'
  | 'text'
  | 'summary'
  | 'resultFailed'
> {
  const usage = asRecord(frame.usage)
  const inputTokens =
    asNumber(usage?.input_tokens) ?? asNumber(usage?.inputTokens)
  const outputTokens =
    asNumber(usage?.output_tokens) ?? asNumber(usage?.outputTokens)
  const costTotalUsd = asNumber(frame.total_cost_usd)
  const costUsd = asNumber(frame.costUSD) ?? asNumber(frame.cost_usd)
  const durationMs =
    asNumber(frame.duration_ms) ?? asNumber(frame.duration_api_ms)
  const modelUsage = asRecord(frame.modelUsage)
  const modelFromUsage = modelUsage
    ? Object.keys(modelUsage).sort((a, b) => {
        const ca = asNumber(asRecord(modelUsage[a])?.costUSD) ?? 0
        const cb = asNumber(asRecord(modelUsage[b])?.costUSD) ?? 0
        return cb - ca
      })[0]
    : undefined
  const model =
    asString(frame.model) ??
    asString(asRecord(messageOf(frame) as Record<string, unknown>)?.model) ??
    modelFromUsage
  const text = asString(frame.result) ?? textFromContent(messageOf(frame))
  const parts = ['Result']
  if (model) parts.push(model)
  if (asString(frame.subtype)) parts.push(asString(frame.subtype) as string)
  const subtype = asString(frame.subtype) ?? ''
  const failed = frame.is_error === true || subtype.startsWith('error')
  return {
    model,
    inputTokens,
    outputTokens,
    ...(costUsd === undefined ? {} : { costUsd }),
    ...(costTotalUsd === undefined ? {} : { costTotalUsd }),
    durationMs,
    text: text || undefined,
    summary: parts.join(' · '),
    ...(failed ? { resultFailed: true } : {}),
  }
}

/** What a turn added to Claude Code's running total: the total less the one before it. A
 * total below it is a new process (a resume), whose total is this turn's alone; so is the
 * first total of a history read from its start. Read past a history's start, the turn
 * before is not known, and neither is this one's cost. */
function turnCost(
  items: readonly ConversationItem[],
  total: number | undefined,
  seq: number | undefined,
): number | undefined {
  if (total === undefined) return undefined
  let before: number | undefined
  for (let i = items.length - 1; i >= 0 && before === undefined; i--)
    if (items[i]!.kind === 'result') before = items[i]!.costTotalUsd
  if (before !== undefined) return total >= before ? total - before : total
  const first = items[0]?.seq ?? seq
  return first === undefined || first <= 1 ? total : undefined
}

/** A thinking delta's text: the engine sends the thought's block so far as one snapshot
 * (runtime_bridge.go), so it replaces, never appends. */
function streamDeltaThinking(
  frame: Record<string, unknown>,
): string | undefined {
  const delta = asRecord((asRecord(frame.event) ?? frame).delta)
  return asString(delta?.type) === 'thinking_delta' &&
    typeof delta?.thinking === 'string'
    ? delta.thinking
    : undefined
}

/** The thinking blocks of one Claude message, each a thought, in order.
 * Claude Code sends each block of a message as a frame of its own under the message's id;
 * the n-th thought of a message keeps the id `thought-<message>-<n>`, the same when the
 * stored transcript is read after a reload. */
function claudeThoughts(
  items: readonly ConversationItem[],
  message: unknown,
  frame: Record<string, unknown>,
  at: string | undefined,
  raw: string,
): ConversationItem[] {
  const parent = asString(frame.parent_tool_use_id)
  const key = asString(asRecord(message)?.id) ?? asString(frame.uuid)
  const model = asString(asRecord(message)?.model) ?? conversationModel(items)
  let n = key
    ? items.filter((i) => i.kind === 'thought' && i.messageId === key).length
    : 0
  return contentBlocks(message).flatMap((block) => {
    const type = asString(block.type)
    if (type !== 'thinking' && type !== 'redacted_thinking') return []
    const text =
      type === 'thinking' && typeof block.thinking === 'string'
        ? block.thinking
        : ''
    const id = key ? `thought-${key}-${n}` : `thought-${items.length + n}`
    n++
    return [
      {
        kind: 'thought' as const,
        id,
        summary: 'Thought',
        ...(text ? { thinkingText: text } : {}),
        thinkingState:
          type === 'redacted_thinking'
            ? ('redacted' as const)
            : claudeThinkingState(model, text),
        ...(key ? { messageId: key } : {}),
        ...(parent ? { subagent: true, parentToolId: parent } : {}),
        ...(at ? { at } : {}),
        raw: [raw],
      },
    ]
  })
}

function streamDeltaText(frame: Record<string, unknown>): string {
  const event = asRecord(frame.event) ?? frame
  const delta = asRecord(event.delta)
  if (
    asString(delta?.type) === 'text_delta' &&
    typeof delta?.text === 'string'
  ) {
    return delta.text
  }
  if (typeof event.text === 'string') return event.text
  return ''
}

function isJsonRpc(frame: Record<string, unknown>): boolean {
  return (
    (typeof frame.method === 'string' &&
      (frame.id !== undefined || frame.params !== undefined)) ||
    ((frame.result !== undefined || frame.error !== undefined) &&
      frame.id !== undefined &&
      !frame.type)
  )
}

function jsonRpcSummary(frame: Record<string, unknown>): string {
  if (typeof frame.method === 'string') {
    return truncateSummary(frame.method)
  }
  return 'Protocol frame'
}

/**
 * Fold one attach line (the `line` field of an output frame) into conversation
 * items. Unknown input is kept as an `unknown` item: the mapper never drops a
 * line it cannot name.
 */
/** A Codex error's sentence. Its `message` is sometimes the provider's own JSON error
 * (`{"error":{"message":…}}`); that inner message is the sentence. */
function codexErrorText(error: unknown): string | undefined {
  const message = asString(asRecord(error)?.message)
  if (!message?.trimStart().startsWith('{')) return message
  try {
    const inner = asRecord(asRecord(JSON.parse(message))?.error)
    return asString(inner?.message) ?? message
  } catch {
    return message
  }
}

/** The images the engine says a user message carried (it replaces the tool's own echo,
 * which holds the picture itself, with these references). */
function attachmentsOf(
  frame: Record<string, unknown>,
): { id: string; mediaType: string }[] {
  if (!Array.isArray(frame.attachments)) return []
  return frame.attachments.flatMap((a) => {
    const id = asString(asRecord(a)?.id)
    return id
      ? [{ id, mediaType: asString(asRecord(a)?.media_type) ?? '' }]
      : []
  })
}

/** One Codex app-server notification read as a conversation item, or null. */
function codexItem(
  frame: Record<string, unknown>,
  raw: string,
  n: number,
): ConversationItem | null {
  const method = asString(frame.method)
  const params = asRecord(frame.params)
  if (!method || !params) return null
  if (method === 'item/completed') {
    const item = asRecord(params.item)
    const kind = asString(item?.type)
    const itemID = asString(item?.id)
    const turnID = asString(params.turnId)
    const id = itemID && turnID ? `${turnID}:${itemID}` : itemID
    if (kind === 'agentMessage' && typeof item?.text === 'string') {
      return {
        kind: 'assistant',
        id: nextId('assistant', n, id),
        summary: truncateSummary(item.text),
        text: item.text,
        raw: [raw],
      }
    }
    if (kind === 'userMessage') {
      const content = Array.isArray(item?.content) ? item.content : []
      const text = content
        .map((c) => asString(asRecord(c)?.text) ?? '')
        .join(' ')
        .trim()
      if (text)
        return {
          kind: 'operator',
          id: nextId('operator', n, id),
          summary: truncateSummary(text),
          text,
          raw: [raw],
        }
    }
    if (kind === 'commandExecution') {
      const command = asString(item?.command) ?? ''
      const exit = asNumber(item?.exitCode)
      const output = item?.aggregatedOutput
      return {
        kind: 'tool',
        id: nextId('tool', n, id),
        summary: truncateSummary(command),
        toolName: 'command',
        toolKind: 'command',
        toolArgsSummary: truncateSummary(command),
        ...(command ? { toolCommand: command } : {}),
        toolInput: {
          command,
          ...(asString(item?.cwd) ? { cwd: item?.cwd } : {}),
        },
        ...(typeof output === 'string' ? { toolResultText: output } : {}),
        ...(exit !== undefined ? { toolExitCode: exit } : {}),
        ...(asNumber(item?.durationMs) !== undefined
          ? { durationMs: asNumber(item?.durationMs) }
          : {}),
        // A command in progress (a stored running turn) still runs; one declined, failed or
        // with a non-zero exit code failed; any other has completed.
        ...(asString(item?.status) === 'inProgress'
          ? { toolStatus: 'running' as const }
          : (exit !== undefined && exit !== 0) ||
              ['failed', 'declined'].includes(asString(item?.status) ?? '')
            ? { toolFailed: true, toolStatus: 'failed' as const }
            : { toolStatus: 'completed' as const }),
        raw: [raw],
      }
    }
    // The model's reasoning (recorded: cmd/olivares/cmd_session_codex_test.go): its summary
    // and, where the model gives it, its text.
    if (kind === 'reasoning') {
      const parts = (key: string) => {
        const list = item?.[key]
        return (Array.isArray(list) ? list : [])
          .map((p: unknown) => (typeof p === 'string' ? p : textFromContent(p)))
          .filter((p: string) => p.trim())
      }
      const content = parts('content')
      const summary = parts('summary')
      const text = (content.length ? content : summary).join('\n\n')
      return {
        kind: 'thought',
        id: nextId('thought', n, id),
        summary: 'Thought',
        ...(text ? { thinkingText: text } : {}),
        thinkingState: content.length
          ? 'full'
          : summary.length
            ? 'summary'
            : 'omitted',
        raw: [raw],
      }
    }
    // A file change, an MCP or dynamic tool and a web search, as the CLI's session view
    // reads them (cmd/olivares/sessionview.go).
    const failed =
      ['failed', 'declined'].includes(asString(item?.status) ?? '') ||
      asRecord(item?.error) !== null
    const ended = failed
      ? { toolFailed: true, toolStatus: 'failed' as const }
      : asString(item?.status) === 'inProgress'
        ? { toolStatus: 'running' as const }
        : { toolStatus: 'completed' as const }
    if (kind === 'fileChange') {
      const changes = (Array.isArray(item?.changes) ? item.changes : [])
        .map(asRecord)
        .filter((c): c is Record<string, unknown> => !!c)
      const paths = changes.map((c) => asString(c.path)).filter(Boolean)
      const first = paths[0] ?? ''
      const diff = changes
        .map((c) => asString(c.diff))
        .filter(Boolean)
        .join('\n')
      const read = codexDiff(changes)
      return {
        kind: 'tool',
        id: nextId('tool', n, id),
        summary: truncateSummary(first),
        toolName: 'fileChange',
        toolKind: 'edit',
        toolArgsSummary:
          paths.length > 1 ? `${first} +${paths.length - 1}` : first,
        ...(first ? { toolPath: first } : {}),
        toolInput: { changes },
        ...(diff ? { toolResultText: diff } : {}),
        ...(read ? { toolDiff: read } : {}),
        ...ended,
        raw: [raw],
      }
    }
    if (kind === 'mcpToolCall' || kind === 'dynamicToolCall') {
      const tool = asString(item?.tool) ?? 'tool'
      const server = asString(item?.server)
      const result = item?.result
      const text =
        result === undefined || result === null
          ? undefined
          : textFromContent(result) || JSON.stringify(result, null, 2)
      const error = asString(asRecord(item?.error)?.message)
      return {
        kind: 'tool',
        id: nextId('tool', n, id),
        summary: tool,
        toolName: tool,
        toolKind: kind === 'mcpToolCall' ? 'mcp' : 'other',
        ...(server ? { toolServer: server, toolServerTool: tool } : {}),
        ...toolFields(item?.arguments, undefined),
        toolInput: item?.arguments ?? null,
        ...(error
          ? { toolResultText: error, toolResultSummary: truncateSummary(error) }
          : text
            ? { toolResultText: text, toolResultSummary: truncateSummary(text) }
            : {}),
        ...ended,
        raw: [raw],
      }
    }
    if (kind === 'webSearch') {
      const query = asString(item?.query) ?? ''
      return {
        kind: 'tool',
        id: nextId('tool', n, id),
        summary: truncateSummary(query),
        toolName: 'webSearch',
        toolKind: 'web',
        toolArgsSummary: truncateSummary(query),
        toolInput: { query },
        ...ended,
        raw: [raw],
      }
    }
    return null
  }
  if (method === 'turn/completed') {
    // A failed turn is not a completed one: it says so, with the reason.
    const turn = asRecord(params.turn)
    if (asString(turn?.status) === 'failed') {
      return {
        kind: 'system',
        id: nextId('system', n, asString(turn?.id)),
        summary: truncateSummary(codexErrorText(turn?.error) ?? 'Turn failed'),
        systemKind: 'turnFailed',
        raw: [raw],
      }
    }
    if (asString(turn?.status) === 'interrupted') {
      return {
        kind: 'result',
        id: nextId('result', n, asString(turn?.id)),
        summary: 'Turn interrupted',
        stopReason: 'cancelled',
        raw: [raw],
      }
    }
    return {
      kind: 'result',
      id: nextId('result', n, asString(turn?.id)),
      summary: 'Turn completed',
      raw: [raw],
    }
  }
  if (method === 'error') {
    // `willRetry` is the client retrying on its own; without it the error is final.
    const retrying = params.willRetry === true
    return {
      kind: 'system',
      id: nextId('system', n),
      summary: truncateSummary(codexErrorText(params.error) ?? 'Error'),
      systemKind: retrying ? 'retrying' : 'error',
      ...(retrying ? { attempts: 1 } : {}),
      raw: [raw],
    }
  }
  return null
}

/** Live thinking id for the speaker (`parent_tool_use_id`, or the main session). */
function liveThoughtId(parent: string | undefined): string {
  return `thought-live-${parent ?? 'session'}`
}

function durationBetween(start?: string, end?: string): number | undefined {
  if (!start || !end) return undefined
  const ms = Date.parse(end) - Date.parse(start)
  return Number.isFinite(ms) && ms >= 0 ? ms : undefined
}

/** Pulls an open live thought for the speaker so updates or its final block replace it cleanly. */
function takeLiveThought(
  items: ConversationItem[],
  parent: string | undefined,
): { items: ConversationItem[]; live?: ConversationItem } {
  const liveId = liveThoughtId(parent)
  let index = -1
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i]!
    if (item.kind === 'thought' && item.thinkingLive && item.id === liveId) {
      index = i
      break
    }
  }
  if (index < 0) return { items }
  return {
    items: [...items.slice(0, index), ...items.slice(index + 1)],
    live: items[index],
  }
}

/** Marks open live-streamed thoughts as settled when the speaker moves on or the turn ends. */
function endSpeakerThoughts(
  items: ConversationItem[],
  parent: string | undefined,
  at: string | undefined,
  allSpeakers = false,
): ConversationItem[] {
  let changed = false
  const next = items.map((item) => {
    if (item.kind !== 'thought' || !item.thinkingLive) return item
    if (!allSpeakers && item.parentToolId !== parent) return item
    changed = true
    const ended = { ...item }
    delete ended.thinkingLive
    const ms = ended.durationMs ?? durationBetween(ended.at, at)
    if (ms !== undefined) ended.durationMs = ms
    return ended
  })
  return changed ? next : items
}

/** A streamed thought ends when anything else comes: it is no longer live. */
function endThought(items: ConversationItem[]): ConversationItem[] {
  const last = items[items.length - 1]
  if (last?.kind !== 'thought' || !last.thinkingLive) return items
  const ended = { ...last }
  delete ended.thinkingLive
  return [...items.slice(0, -1), ended]
}

/** A whole task list the agent sent: Codex's `turn/plan/updated` and ACP's
 * `plan` (recorded: cmd/olivares/cmd_session_acp_test.go). There is no call: the item
 * stands for the list's change, named by the wire's own word for it. */
function foldPlan(
  items: ConversationItem[],
  entries: unknown,
  name: string,
  raw: string,
  at: string | undefined,
): ConversationItem[] {
  const todos: ToolTodo[] = (Array.isArray(entries) ? entries : []).flatMap(
    (e) => {
      const rec = asRecord(e)
      const content = asString(rec?.step) ?? asString(rec?.content)
      return content
        ? [{ content, status: todoStatus(rec?.status), activeForm: '' }]
        : []
    },
  )
  if (todos.length === 0) return foldQuiet(items, raw, name)
  return [
    ...items,
    {
      kind: 'tool',
      id: nextId('tool', items.length),
      summary: name,
      toolName: name,
      toolKind: 'tasks',
      toolInput: entries,
      toolCard: { kind: 'todos', todos },
      taskChange: taskChangeOf(lastTaskList(items, undefined), todos),
      toolStatus: 'completed',
      ...(at ? { at } : {}),
      raw: [raw],
    },
  ]
}

/** Codex's reasoning as it streams (`item/reasoning/summaryTextDelta`, `textDelta`): the
 * thought grows under the id its completed item will take, which replaces it. */
function foldCodexReasoningDelta(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  raw: string,
): ConversationItem[] | null {
  const method = asString(frame.method)
  if (
    method !== 'item/reasoning/summaryTextDelta' &&
    method !== 'item/reasoning/textDelta'
  )
    return null
  const params = asRecord(frame.params)
  const delta = typeof params?.delta === 'string' ? params.delta : ''
  const itemID = asString(params?.itemId)
  const turnID = asString(params?.turnId)
  if (!delta || !itemID) return foldQuiet(items, raw, 'reasoning')
  const id = nextId(
    'thought',
    items.length,
    turnID ? `${turnID}:${itemID}` : itemID,
  )
  const at = items.findIndex((i) => i.id === id)
  const state: ThinkingState =
    method === 'item/reasoning/textDelta' ? 'full' : 'summary'
  if (at >= 0) {
    const item = items[at]!
    return [
      ...items.slice(0, at),
      {
        ...item,
        thinkingText: `${item.thinkingText ?? ''}${delta}`,
        raw: [...item.raw, raw],
      },
      ...items.slice(at + 1),
    ]
  }
  return [
    ...items,
    {
      kind: 'thought',
      id,
      summary: 'Thought',
      thinkingText: delta,
      thinkingState: state,
      thinkingLive: true,
      raw: [raw],
    },
  ]
}

/** The whole output an ACP `tool_call_update` carries: its content blocks' text, else its
 * rawOutput as the tool sent it. */
function acpToolOutputWhole(update: Record<string, unknown>): string {
  const blocks = Array.isArray(update.content) ? update.content : []
  const text = blocks
    .map((b) => textFromContent(asRecord(b)?.content))
    .filter(Boolean)
    .join('\n')
  if (text) return text
  const out = update.rawOutput
  if (out === undefined || out === null) return ''
  if (typeof out === 'string') return out
  const rec = asRecord(out)
  const printed = [
    rec?.stdout,
    rec?.combinedOutput,
    rec?.output,
    rec?.stderr,
  ].filter((v): v is string => typeof v === 'string' && v !== '')
  return printed.length ? printed.join('\n') : JSON.stringify(out, null, 2)
}

/** The output an ACP `tool_call_update` carries (its content blocks, else rawOutput), or ''
 * when it carries only a status: a status is not output, and must not replace output the
 * tool already sent (review on 0df0c254). */
function acpToolOutput(update: Record<string, unknown>): string {
  const blocks = Array.isArray(update.content) ? update.content : []
  const text = blocks
    .map((b) => textFromContent(asRecord(b)?.content))
    .filter(Boolean)
    .join('\n')
  if (text) return text
  const rec = asRecord(update.rawOutput)
  const combined =
    asString(rec?.combinedOutput) ??
    asString(rec?.stdout) ??
    asString(rec?.output)
  if (combined) return truncateSummary(combined)
  if (update.rawOutput !== undefined) return summariseUnknown(update.rawOutput)
  return ''
}

function acpToolDiff(
  update: Record<string, unknown>,
  input: Record<string, unknown> | null,
  acpKind: string | undefined,
  limit = EXCERPT_LINES,
): ToolDiff | undefined {
  const blocks = Array.isArray(update.content) ? update.content : []
  for (const rawBlock of blocks) {
    const b = asRecord(rawBlock)
    const inner = asRecord(b?.content) ?? b
    if (
      asString(inner?.type) === 'diff' &&
      (typeof inner?.oldText === 'string' || typeof inner?.newText === 'string')
    ) {
      return diffOf(
        linesOf(typeof inner.oldText === 'string' ? inner.oldText : ''),
        linesOf(typeof inner.newText === 'string' ? inner.newText : ''),
        limit,
      )
    }
  }
  if (!input) return undefined
  if (typeof input.Target === 'string' && typeof input.Replacement === 'string')
    return diffOf(linesOf(input.Target), linesOf(input.Replacement), limit)
  if (
    typeof input.TargetContent === 'string' &&
    typeof input.ReplacementContent === 'string'
  )
    return diffOf(
      linesOf(input.TargetContent),
      linesOf(input.ReplacementContent),
      limit,
    )
  if (
    typeof input.old_string === 'string' &&
    typeof input.new_string === 'string'
  )
    return diffOf(linesOf(input.old_string), linesOf(input.new_string), limit)
  const written = input.Content ?? input.CodeContent ?? input.content
  if (acpKind === 'edit' && typeof written === 'string')
    return diffOf([], linesOf(written), limit, true)
  return undefined
}

/**
 * ACP (OpenCode, Grok) told like Claude's conversation. The reply streams as
 * `session/update` `agent_message_chunk` pieces that share a `messageId`; the person's
 * own words come as `user_message_chunk` when the agent sends them (a loaded session
 * replays them); a tool is `tool_call`, then `tool_call_update`; the `session/prompt`
 * response (`stopReason`, `usage`) ends the turn. Commands, modes and plans return null
 * and stay in the quiet protocol line. Before this, every one of these frames was folded
 * into "Protocol frames: N" and the answer was never shown.
 */
function foldAcp(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  raw: string,
  at?: string,
): ConversationItem[] | null {
  if (frame.method === 'session/update') {
    const update = asRecord(asRecord(frame.params)?.update)
    const kind = asString(update?.sessionUpdate)
    if (!update || !kind) return null
    // The model's reasoning: its chunks join one thought until another kind
    // of update comes; the ACP tools send its words, so it is whole.
    if (kind === 'agent_thought_chunk') {
      const text = textFromContent(update.content)
      if (!text) return null
      const last = items[items.length - 1]
      if (last?.kind === 'thought' && last.thinkingLive) {
        const joined = `${last.thinkingText ?? ''}${text}`
        return [
          ...items.slice(0, -1),
          { ...last, thinkingText: joined, raw: [...last.raw, raw] },
        ]
      }
      return [
        ...items,
        {
          kind: 'thought',
          id: nextId('thought', items.length, asString(update.messageId)),
          summary: 'Thought',
          thinkingText: text,
          thinkingState: 'full',
          thinkingLive: true,
          ...(at ? { at } : {}),
          raw: [raw],
        },
      ]
    }
    if (kind === 'plan')
      return foldPlan(endThought(items), update.entries, 'plan', raw, at)
    items = endThought(items)
    if (kind === 'agent_message_chunk' || kind === 'user_message_chunk') {
      const text = textFromContent(update.content)
      if (!text) return null
      const role = kind === 'agent_message_chunk' ? 'assistant' : 'operator'
      const messageId = asString(update.messageId)
      // A chunk joins its message: by id when the agent sends one (another frame may
      // sit between two chunks), else the reply it directly follows.
      let at = -1
      if (messageId) {
        for (let i = items.length - 1; i >= 0; i--) {
          if (items[i]?.kind === role && items[i]?.messageId === messageId) {
            at = i
            break
          }
        }
      } else if (
        items[items.length - 1]?.kind === role &&
        items[items.length - 1]?.messageId === undefined
      ) {
        at = items.length - 1
      }
      if (at >= 0) {
        const item = items[at]!
        const joined = `${item.text ?? ''}${text}`
        return [
          ...items.slice(0, at),
          {
            ...item,
            text: joined,
            summary: truncateSummary(joined),
            raw: [...item.raw, raw],
          },
          ...items.slice(at + 1),
        ]
      }
      return [
        ...items,
        {
          kind: role,
          id: nextId(role, items.length, messageId),
          text,
          summary: truncateSummary(text),
          messageId,
          raw: [raw],
        },
      ]
    }
    if (kind === 'tool_call' || kind === 'tool_call_update') {
      const toolId = asString(update.toolCallId)
      const at = toolId
        ? items.findIndex((i) => i.kind === 'tool' && i.toolId === toolId)
        : -1
      const input = asRecord(update.rawInput)
      const command =
        asString(input?.command) ??
        asString(input?.CommandLine) ??
        asString(input?.command_line) ??
        asString(input?.commandLine)
      const name =
        asString(update.title) ??
        (at >= 0 ? items[at]!.toolName : undefined) ??
        asString(update.kind) ??
        'tool'
      const output = kind === 'tool_call_update' ? acpToolOutput(update) : ''
      const whole =
        kind === 'tool_call_update' ? acpToolOutputWhole(update) : ''
      const rawOut = asRecord(update.rawOutput)
      const exit =
        asNumber(rawOut?.exit_code) ??
        asNumber(rawOut?.exitCode) ??
        asNumber(rawOut?.exit_status)
      const acpKind = asString(update.kind)
      const isSubagent =
        /\b(?:start_subagent|invoke_subagent)\b/i.test(name) ||
        Boolean(asString(input?.Role) && asString(input?.Prompt))
      const resolvedKind: ToolKind = isSubagent
        ? 'agent'
        : command
          ? 'command'
          : (ACP_KINDS[acpKind ?? ''] ?? 'other')
      const diff = acpToolDiff(update, input, acpKind)
      const fields: Partial<ConversationItem> = {
        summary: name,
        toolName: name,
        ...(acpKind || isSubagent || command || at < 0
          ? { toolKind: resolvedKind }
          : {}),
        ...(update.rawInput !== undefined
          ? { toolInput: update.rawInput }
          : {}),
        ...(diff ? { toolDiff: diff } : {}),
        ...(whole ? { toolResultText: whole } : {}),
        ...(exit !== undefined ? { toolExitCode: exit } : {}),
        ...(input ? toolFields(input, conversationCwd(items)) : {}),
        ...(command
          ? {
              toolCommand: command,
              toolDescription:
                asString(input?.description) ??
                asString(input?.toolSummary) ??
                asString(input?.WorkingDirectory) ??
                asString(input?.working_dir),
            }
          : {}),
        ...(output ? { toolResultSummary: truncateSummary(output) } : {}),
        // A status is not output, but a failure is never hidden (review on e2083ea8), and a
        // call that completed without output has ended all the same.
        ...(asString(update.status) === 'failed'
          ? { toolFailed: true, toolStatus: 'failed' as const }
          : {}),
        ...(asString(update.status) === 'completed'
          ? { toolStatus: 'completed' as const }
          : {}),
        ...(['pending', 'in_progress'].includes(asString(update.status) ?? '')
          ? { toolStatus: 'running' as const }
          : {}),
      }
      if (at >= 0) {
        const item = items[at]!
        return [
          ...items.slice(0, at),
          { ...item, ...fields, raw: [...item.raw, raw] },
          ...items.slice(at + 1),
        ]
      }
      return [
        ...items,
        {
          kind: 'tool',
          id: nextId('tool', items.length, toolId),
          summary: name,
          toolId,
          ...fields,
          raw: [raw],
        },
      ]
    }
    return null
  }
  const result = asRecord(frame.result)
  if (
    frame.id !== undefined &&
    result &&
    typeof result.stopReason === 'string'
  ) {
    items = endThought(items)
    const fields = resultFields(result)
    const stop = result.stopReason
    const costUsd =
      turnCost(items, fields.costTotalUsd, undefined) ?? fields.costUsd
    return [
      ...items,
      {
        kind: 'result',
        id: nextId('result', items.length),
        ...fields,
        ...(costUsd === undefined ? {} : { costUsd }),
        summary:
          stop === 'end_turn' ? fields.summary : `${fields.summary} · ${stop}`,
        // The footer says how the turn stopped when it did not just finish (review).
        ...(stop === 'end_turn' ? {} : { stopReason: stop }),
        raw: [raw],
      },
    ]
  }
  return null
}

/** The same retry, again: one line that counts its attempts, not one line per frame. */
function foldRetry(
  items: ConversationItem[],
  item: ConversationItem,
): ConversationItem[] {
  const last = items[items.length - 1]
  if (
    item.attempts !== undefined &&
    last?.kind === 'system' &&
    last.systemKind === item.systemKind &&
    last.summary === item.summary &&
    // Only identical facts fold: a 503 and then a 529 are two answers, and folding them
    // showed only the first status (review on 906647d5).
    last.httpStatus === item.httpStatus &&
    last.attempts !== undefined
  ) {
    return [
      ...items.slice(0, -1),
      {
        ...last,
        attempts: last.attempts + item.attempts,
        raw: [...last.raw, ...item.raw],
      },
    ]
  }
  return [...items, item]
}

/**
 * Claude Code reports a running tool every 30 s (`tool_progress`). It is the tool's clock,
 * not a new event: it folds into its tool call, and is never a row (the regression: 0.3 painted
 * "Bash running · 30 s … 180 s", six rows for one command). Claude Code 2.1.3xx names the
 * beat `<call>-heartbeat-<n>` under the call as its parent. Progress for a call this view
 * has not seen joins the line before it.
 */
function foldToolProgress(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  raw: string,
): ConversationItem[] {
  const toolId = asString(frame.tool_use_id)
  const parent = asString(frame.parent_tool_use_id)
  const beat =
    parent !== undefined &&
    (frame.heartbeat === true || !!toolId?.startsWith(`${parent}-heartbeat`))
  const seconds = asNumber(frame.elapsed_time_seconds)
  const at = items.findLastIndex(
    (item) =>
      item.kind === 'tool' &&
      item.toolId !== undefined &&
      (item.toolId === toolId || (beat && item.toolId === parent)),
  )
  if (at < 0) return foldQuiet(items, raw, 'tool progress')
  const item = items[at]!
  return [
    ...items.slice(0, at),
    {
      ...item,
      toolElapsedSeconds: seconds ?? item.toolElapsedSeconds,
      raw: [...item.raw, raw],
    },
    ...items.slice(at + 1),
  ]
}

const STAMPED = new Set(['assistant', 'user', 'stream_event', 'result'])

const TASK_FRAMES = new Set([
  'task_started',
  'task_progress',
  'task_updated',
  'task_notification',
])

function taskOutcome(
  status: string | undefined,
): ConversationItem['toolStatus'] {
  switch (status) {
    case 'completed':
      return 'completed'
    case 'failed':
    case 'error':
      return 'failed'
    case 'killed':
    case 'stopped':
    case 'cancelled':
      return 'stopped'
    case undefined:
    case 'running':
    case 'pending':
    case 'in_progress':
      return undefined
    // An end this console does not know is not hidden as a success.
    default:
      return 'failed'
  }
}

/**
 * CLAUDE CODE'S TASK FRAMES ARE THE SIDE PANE'S ACTIVITY, NEVER A CONVERSATION ROW (the regression,
 * the regression: the engine reads them into Activity). 0.3 painted "task started", "task progress",
 * "task updated" and "task notification" between the turns. Each joins the call it belongs
 * to (by its call id, or a task update by its task id), which keeps the line for the
 * inspector and learns from it whether the call runs in the background and how it ended.
 */
function foldTask(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  raw: string,
  at?: string,
): ConversationItem[] {
  const subtype = asString(frame.subtype)
  const toolId = asString(frame.tool_use_id)
  const taskId = asString(frame.task_id)
  const index = items.findLastIndex(
    (item) =>
      item.kind === 'tool' &&
      (toolId
        ? item.toolId === toolId
        : taskId !== undefined && item.taskId === taskId),
  )
  if (index < 0)
    return foldQuiet(items, raw, (subtype ?? 'task').replace(/_/g, ' '))
  const item = items[index]!
  const started = subtype === 'task_started'
  // BACKGROUND WORK THAT ENDS AFTER ITS TURN STARTS ANOTHER: Claude Code takes up the
  // conversation by itself, with no message and no call of its own. The end is an item of that
  // turn, so it says what it answers to; the work stays under the call that started it.
  const endsLater = (status: ConversationItem['toolStatus']) =>
    status !== undefined &&
    item.toolBackground === true &&
    item.toolStatus === undefined &&
    item.parentToolId === undefined &&
    items.slice(index + 1).some((later) => later.kind === 'result')
  const status = taskOutcome(
    asString(frame.status) ?? asString(asRecord(frame.patch)?.status),
  )
  // How background work ended, in the task's own words, and when.
  const summary = asString(frame.summary)
  const ended =
    status && item.toolBackground
      ? {
          ...(summary && item.toolResultText === undefined
            ? { toolResultText: summary }
            : {}),
          ...(at ? { toolEndAt: at } : {}),
        }
      : {}
  return [
    ...items.slice(0, index),
    {
      ...item,
      ...ended,
      ...(started && taskId ? { taskId } : {}),
      ...(started && frame.is_backgrounded === true
        ? { toolBackground: true }
        : {}),
      ...(status ? { toolStatus: status } : {}),
      ...(status === 'failed' ? { toolFailed: true } : {}),
      raw: [...item.raw, raw],
    },
    ...items.slice(index + 1),
    ...(endsLater(status)
      ? [
          {
            kind: 'system' as const,
            id: nextId(
              'system',
              items.length,
              `ended-${item.toolId ?? item.id}`,
            ),
            summary: item.toolArgsSummary ?? item.summary,
            systemKind: 'taskEnded',
            toolId: item.toolId,
            ...(at ? { at } : {}),
            raw: [raw],
          },
        ]
      : []),
  ]
}

/** One model, whatever the tool's `[1m]` context suffix or a dated snapshot of the id says. */
export function sameModel(a: string, b: string): boolean {
  const base = (id: string) =>
    id.replace(/\[1m\]$/i, '').replace(/-\d{4}-?\d{2}-?\d{2}$/, '')
  return base(a) === base(b)
}

/** Two records of one message carry its one time (measured on Claude Code 2.1.333); this
 * much apart they are two messages. */
const SAME_MESSAGE_MS = 2000

/**
 * A MESSAGE IS SHOWN ONCE, though the stored conversation and the live stream can both carry
 * it: Claude Code writes it to its transcript and replays it on stdout. The row it has, or -1:
 * - the row of its uuid (the engine's `input_id` is that uuid);
 * - at the edge between the two, where one of them does not name it alike: the last row, when
 *   it came from the stored conversation (no `seq`), holds the same words, nothing was
 *   answered since, and no time tells them apart. The same words sent again are a frame of
 *   their own after a frame, with a uuid of their own: another message.
 */
function sentBefore(
  items: readonly ConversationItem[],
  frame: Record<string, unknown>,
  text: string,
  at: string | undefined,
  seq: number | undefined,
): number {
  const ids = [asString(frame.uuid), asString(frame.input_id)]
    .filter((id) => id !== undefined)
    .map((id) => nextId('operator', 0, id))
  const named = ids.length
    ? items.findLastIndex(
        (item) => item.kind === 'operator' && ids.includes(item.id),
      )
    : -1
  if (named >= 0 || seq === undefined || frame.isReplay !== true) return named
  const last = items.findLastIndex((item) => item.kind !== 'system')
  const row = items[last]
  if (
    row?.kind !== 'operator' ||
    row.seq !== undefined ||
    (row.text ?? '') !== text
  )
    return -1
  const apart = Math.abs(
    Date.parse(row.at ?? '') -
      Date.parse(asString(frame.timestamp) ?? at ?? ''),
  )
  return apart > SAME_MESSAGE_MS ? -1 : last
}

/** The model the session's own turns run on now: its last change, its start, or its last
 * own reply, whichever came last. A subagent's reply does not move it. */
export function conversationModel(
  items: readonly ConversationItem[],
): string | undefined {
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i]!
    // A message the tool wrote itself names `<synthetic>`, not a model.
    if (!item.model || item.model.startsWith('<')) continue
    if (
      item.kind === 'system' &&
      (item.systemKind === 'model' || item.systemKind === 'init')
    )
      return item.model
    if (item.kind === 'assistant' && !item.subagent) return item.model
  }
  return undefined
}

// the regression: a session that started on claude-opus-5-5 went on on claude-opus-4-8 and
// nothing said so. A reply of the session's own, or a resume, on another model is
// told before it.
function withModelChange(
  items: ConversationItem[],
  frame: Record<string, unknown>,
  model: string | undefined,
  raw: string,
  at: string | undefined,
): ConversationItem[] {
  // A message the tool wrote itself names `<synthetic>`, not a model.
  if (
    !model ||
    model.startsWith('<') ||
    typeof frame.parent_tool_use_id === 'string'
  )
    return items
  const from = conversationModel(items)
  if (!from || sameModel(from, model)) return items
  return [
    ...items,
    {
      kind: 'system',
      id: nextId(
        'system',
        items.length,
        asString(frame.uuid) && `model-${asString(frame.uuid)}`,
      ),
      summary: `Model changed: ${from} → ${model}`,
      systemKind: 'model',
      fromModel: from,
      model,
      ...(at ? { at } : {}),
      raw: [raw],
    },
  ]
}

/** A THOUGHT LASTED UNTIL WHAT CAME NEXT: when a line adds items, each
 * thought just before them that has a time and no duration yet takes the time from its
 * start to the first new item's. The look back is bounded: a thought is followed at once
 * by its reply or its calls. `next` is the fold's own new array, changed in place. */
function timeThoughts(from: number, next: ConversationItem[]): void {
  const end = Date.parse(next.slice(from).find((i) => i.at)?.at ?? '')
  if (Number.isNaN(end)) return
  for (let i = from - 1; i >= 0 && i >= from - 8; i--) {
    const item = next[i]!
    if (item.kind !== 'thought' || item.durationMs !== undefined || !item.at)
      continue
    const ms = end - Date.parse(item.at)
    if (ms > 0) next[i] = { ...item, durationMs: ms }
  }
}

/** Folds one line, and marks each item it starts with the line's frame `seq`. An item with no id of its own (its
 * position, `nextId(kind, index)`) takes one from that frame instead: the console maps its last frames again on every
 * frame and drops the oldest past its window, and a position would then move under every row. */
export function foldConversationLine(
  items: ConversationItem[],
  line: string,
  at?: string,
  seq?: number,
): ConversationItem[] {
  const next = foldLine(items, line, at, seq)
  if (next.length > items.length) timeThoughts(items.length, next)
  if (seq === undefined || next === items) return next
  for (let i = items.length; i < next.length; i++) {
    const item = next[i]!
    const k = i - items.length
    next[i] = {
      ...item,
      seq: item.seq ?? seq,
      ...(item.id === `${item.kind}-${i}`
        ? { id: `${item.kind}-f${seq}${k ? `.${k}` : ''}` }
        : {}),
    }
  }
  return next
}

function foldLine(
  items: ConversationItem[],
  line: string,
  at?: string,
  seq?: number,
): ConversationItem[] {
  const trimmed = line.trimEnd()
  if (!trimmed) return items
  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed) as unknown
  } catch {
    // A line that is not JSON is the tool's own output (its stderr, a log). Consecutive
    // lines are one quiet block, every line kept for the inspector (acceptance: an OpenCode
    // error dump was 18 "Unrecognised frame" rows). The summary is read without the
    // terminal's escape sequences; the inspector keeps the line as it came.
    const text = stripAnsi(trimmed).trim()
    if (!text) return items
    const last = items[items.length - 1]
    if (last?.kind === 'system' && last.systemKind === 'output')
      return [...items.slice(0, -1), { ...last, raw: [...last.raw, trimmed] }]
    return [
      ...items,
      {
        kind: 'system',
        id: nextId('system', items.length),
        summary: truncateSummary(text),
        systemKind: 'output',
        raw: [trimmed],
      },
    ]
  }
  const frame = asRecord(parsed)
  if (!frame) {
    return [
      ...items,
      {
        kind: 'unknown',
        id: nextId('unknown', items.length),
        summary: summariseUnknown(parsed),
        raw: [trimmed],
      },
    ]
  }

  const type = asString(frame.type)

  if (type === 'olivares_conversation' && Array.isArray(frame.turns)) {
    let restored = items
    for (const value of frame.turns) {
      const turn = asRecord(value)
      if (!turn || !Array.isArray(turn.items)) continue
      for (const item of turn.items) {
        restored = foldConversationLine(
          restored,
          JSON.stringify({
            method: 'item/completed',
            params: { item, turnId: turn.id },
          }),
        )
      }
      // A running turn has no outcome yet. Never show it as completed.
      if (['completed', 'failed', 'interrupted'].includes(String(turn.status)))
        restored = foldConversationLine(
          restored,
          JSON.stringify({
            method: 'turn/completed',
            params: { turn },
          }),
        )
    }
    return restored
  }

  // The engine's own notice in the session's output (an approval Olivares refused, and
  // why): one row in the engine's words, whole, never folded into a quiet block. Any code
  // renders its message, so a new code needs no console change.
  if (type === 'olivares_notice') {
    const code = asString(frame.code)
    if (code === 'turn_interrupted') {
      const rawKind = asString(frame.actor_kind)
      const interruptedBy: 'user' | 'agent' | 'system' =
        rawKind === 'agent' ? 'agent' : rawKind === 'system' ? 'system' : 'user'
      const last = items.at(-1)
      if (last?.kind === 'result' && last.interrupted) {
        return [
          ...items.slice(0, -1),
          {
            ...last,
            interruptedBy,
            raw: [...last.raw, trimmed],
          },
        ]
      }
      return [
        ...endSpeakerThoughts(items, undefined, at, true),
        {
          kind: 'result',
          id: nextId('result', items.length),
          summary: 'Interrupted',
          interrupted: true,
          interruptedBy,
          raw: [trimmed],
        },
      ]
    }
    const message = asString(frame.message)
    const next = asString(frame.continue)
    if (message)
      return [
        ...items,
        {
          kind: 'system',
          id: nextId('system', items.length),
          summary: message,
          systemKind: 'notice',
          ...(next ? { continueWith: next } : {}),
          raw: [trimmed],
        },
      ]
  }

  // Codex app-server frames are JSON-RPC notifications ({method, params}); the
  // ones that carry the conversation are told like Claude's. Everything else
  // stays an unknown item with its raw line, never dropped.
  // Codex's reasoning as it streams, and its task list.
  const reasoning = foldCodexReasoningDelta(items, frame, trimmed)
  if (reasoning) return reasoning
  if (frame.method === 'turn/plan/updated')
    return foldPlan(
      items,
      asRecord(frame.params)?.plan,
      'update_plan',
      trimmed,
      at,
    )

  const codex = codexItem(frame, trimmed, items.length)
  if (codex) {
    // Native item/turn identity, not matching words: repeated identical prompts
    // remain distinct; a persisted item replayed by the live ring appears once.
    const params = asRecord(frame.params)
    const entity = asRecord(params?.item ?? params?.turn)
    if (asString(entity?.id)) {
      const existing = items.findIndex((item) => item.id === codex.id)
      if (existing >= 0) {
        // It keeps the first frame that showed it; an item the stored history restored
        // takes this frame's (review of).
        const first = items[existing]!.seq ?? seq
        const replay = first === undefined ? codex : { ...codex, seq: first }
        return items.map((item, index) => (index === existing ? replay : item))
      }
    }
    return foldRetry(items, codex)
  }

  const acp = foldAcp(items, frame, trimmed, at)
  if (acp) return acp

  if (type === 'tool_progress') return foldToolProgress(items, frame, trimmed)

  // `control_response` answers a control request the plane itself sent (the turn
  // interrupt). Its outcome is the turn's own next frame and the person's toast, so
  // it is no row of its own: it joins the line before it, and the inspector keeps it.
  if (type === 'control_response') {
    const last = items[items.length - 1]
    if (last)
      return [...items.slice(0, -1), { ...last, raw: [...last.raw, trimmed] }]
    return [
      {
        kind: 'system',
        id: nextId('system', 0),
        summary: 'Control reply',
        systemKind: 'control',
        raw: [trimmed],
      },
    ]
  }

  if (type === 'rate_limit_event') return rateLimitStop(items, frame, trimmed)

  if (type === 'system' && asString(frame.subtype) === 'thinking_tokens')
    return foldQuiet(items, trimmed, 'thinking tokens')

  if (type === 'system' && TASK_FRAMES.has(asString(frame.subtype) ?? ''))
    return foldTask(items, frame, trimmed, at)

  // The list of tasks running in the background: the side pane's, not a row.
  if (
    type === 'system' &&
    asString(frame.subtype) === 'background_tasks_changed'
  )
    return foldQuiet(items, trimmed, 'background tasks')

  // Claude Code retrying the provider call: one line that counts the retries,
  // with the category (`error`) and the HTTP status (`error_status`) each frame carries.
  if (type === 'system' && asString(frame.subtype) === 'api_retry') {
    return foldRetry(items, {
      kind: 'system',
      id: nextId('system', items.length, asString(frame.uuid)),
      summary: asString(frame.error) ?? 'api retry',
      systemKind: 'apiRetry',
      httpStatus: asNumber(frame.error_status),
      attempts: 1,
      raw: [trimmed],
    })
  }

  if (type === 'system') {
    // A tool's own hooks are its bookkeeping: one that ran and passed is no row, it
    // joins the item before it for the inspector. A failed one is told in its own words.
    const hook = hookNotice(frame)
    if (hook !== undefined) {
      return hook
        ? [
            ...items,
            {
              kind: 'system',
              id: nextId('system', items.length, asString(frame.uuid)),
              summary: hook,
              systemKind: 'notice',
              raw: [trimmed],
            },
          ]
        : foldQuiet(items, trimmed, 'hook')
    }
    const subtype = asString(frame.subtype)
    if (subtype === 'status' || subtype === 'compact_boundary')
      return foldStatus(items, frame, trimmed, at)
    // What a local command (/usage, /context) printed: the tool shows it as its own words.
    const printed =
      subtype === 'local_command_output'
        ? stripAnsi(asString(frame.content) ?? '').trim()
        : ''
    if (printed)
      return [
        ...items,
        {
          kind: 'assistant',
          id: nextId('assistant', items.length, asString(frame.uuid)),
          text: printed,
          summary: truncateSummary(printed),
          raw: [trimmed],
        },
      ]
    // The tool could not write its record: nothing else says so.
    const lost = subtype === 'session_writes_lost'
    const said = lost ? { words: subtype, warns: true } : systemWords(frame)
    if (said)
      return [
        ...items,
        {
          kind: 'system',
          id: nextId('system', items.length, asString(frame.uuid)),
          summary: said.words,
          systemKind: lost ? 'writesLost' : said.warns ? 'notice' : 'said',
          raw: [trimmed],
        },
      ]
    const sys = systemSummary(frame)
    if (!sys) return foldQuiet(items, trimmed, 'system')
    if (sys.systemKind === 'init')
      items = withModelChange(items, frame, sys.model, trimmed, at)
    return [
      ...items,
      {
        kind: 'system',
        id: nextId(
          'system',
          items.length,
          asString(frame.uuid) ?? sys.systemKind,
        ),
        summary: sys.summary,
        systemKind: sys.systemKind,
        cwd: sys.cwd,
        model: sys.model,
        toolCount: sys.toolCount,
        raw: [trimmed],
      },
    ]
  }

  // A stored or streamed record says when it was written (the attach history's
  // `timestamp`); a frame says when the engine read it.
  if (!at && type && STAMPED.has(type)) at = asString(frame.timestamp)

  if (type === 'result') {
    items = endSpeakerThoughts(items, undefined, at, true)
    const fields = resultFields(frame)
    // The turn is named after the model of its own replies: the costliest model of a
    // turn can be a subagent's.
    const model =
      asString(frame.model) ?? conversationModel(items) ?? fields.model
    const costUsd = turnCost(items, fields.costTotalUsd, seq) ?? fields.costUsd
    // After an interrupt the tool ends the turn with an error result: it is the same
    // ending, so it joins the interrupted row and is not a failure.
    const last = items[items.length - 1]
    if (
      last?.kind === 'result' &&
      last.interrupted &&
      last.durationMs === undefined &&
      frame.is_error === true
    ) {
      const { inputTokens, outputTokens, costTotalUsd, durationMs } = fields
      return [
        ...items.slice(0, -1),
        {
          ...last,
          inputTokens,
          outputTokens,
          ...(costUsd === undefined ? {} : { costUsd }),
          ...(costTotalUsd === undefined ? {} : { costTotalUsd }),
          durationMs,
          ...(model ? { model } : {}),
          raw: [...last.raw, trimmed],
        },
      ]
    }
    return [
      ...items,
      {
        kind: 'result',
        id: nextId('result', items.length, asString(frame.uuid)),
        ...fields,
        ...(costUsd === undefined ? {} : { costUsd }),
        ...(model ? { model } : {}),
        ...(at ? { at } : {}),
        raw: [trimmed],
      },
    ]
  }

  if (type === 'stream_event') {
    const thinking = streamDeltaThinking(frame)
    if (thinking !== undefined) {
      const parent = asString(frame.parent_tool_use_id)
      const { items: base, live } = takeLiveThought(items, parent)
      const startedAt = live?.at ?? at
      return [
        ...base,
        {
          kind: 'thought',
          id: liveThoughtId(parent),
          summary: 'Thought',
          thinkingText: thinking,
          thinkingState: claudeThinkingState(conversationModel(base), thinking),
          thinkingLive: true,
          ...(parent ? { subagent: true, parentToolId: parent } : {}),
          ...(startedAt ? { at: startedAt } : {}),
          raw: [trimmed],
        },
      ]
    }
    const delta = streamDeltaText(frame)
    // A block that opens or closes, a tool's input as it is written: no words of it.
    if (!delta) return foldQuiet(items, trimmed, 'stream')
    const parent = asString(frame.parent_tool_use_id)
    items = endSpeakerThoughts(items, parent, at)
    const last = items[items.length - 1]
    if (last?.kind === 'assistant' && last.parentToolId === parent) {
      const text = `${last.text ?? ''}${delta}`
      return [
        ...items.slice(0, -1),
        {
          ...last,
          text,
          summary: truncateSummary(text),
          raw: [...last.raw, trimmed],
        },
      ]
    }
    return [
      ...items,
      {
        kind: 'assistant',
        id: nextId('assistant', items.length, asString(frame.uuid)),
        ...(parent ? { subagent: true, parentToolId: parent } : {}),
        text: delta,
        summary: truncateSummary(delta),
        raw: [trimmed],
      },
    ]
  }

  if (type === 'assistant') {
    const message = messageOf(frame)
    items = withModelChange(
      items,
      frame,
      asString(asRecord(message)?.model),
      trimmed,
      at,
    )
    // A subagent's reply and calls belong to the Agent call that started it.
    const parent = asString(frame.parent_tool_use_id)
    const subagent = parent ? { subagent: true, parentToolId: parent } : {}
    const messageId = asString(asRecord(message)?.id)
    let thoughts = claudeThoughts(items, message, frame, at, trimmed)
    if (thoughts.length > 0) {
      const { items: base, live } = takeLiveThought(items, parent)
      if (live) {
        const first = thoughts[0]!
        const startedAt = live.at ?? first.at
        const duration = first.durationMs ?? durationBetween(live.at, at)
        thoughts = [
          {
            ...first,
            ...(startedAt ? { at: startedAt } : {}),
            ...(duration !== undefined ? { durationMs: duration } : {}),
            raw: [...live.raw, ...first.raw],
          },
          ...thoughts.slice(1),
        ]
      }
      items = base
    } else {
      items = endSpeakerThoughts(items, parent, at)
    }
    const uses = toolUses(message)
    if (uses.length > 0) {
      const cwd = conversationCwd(items)
      let list = lastTaskList(items, parent)
      const added: ConversationItem[] = uses.map((use, i) => {
        const name = asString(use.name) ?? 'tool'
        const toolId = asString(use.id)
        const input = asRecord(use.input)
        const command = asString(input?.command)
        const diff = inputDiff(name, input)
        const card = inputCard(name, input)
        const toolKind = claudeToolKind(name)
        const before = list
        const tasks = claudeTaskList(name, input, list)
        if (tasks) list = tasks
        const delay = asNumber(input?.delaySeconds)
        const wakes =
          name === 'ScheduleWakeup' && delay !== undefined && at
            ? new Date(Date.parse(at) + delay * 1000)
            : undefined
        return {
          kind: 'tool' as const,
          id: nextId(
            'tool',
            items.length + thoughts.length + i,
            toolId ?? name,
          ),
          summary: name,
          toolName: name,
          toolId,
          toolKind,
          ...mcpNames(name),
          toolInput: use.input ?? null,
          ...(tasks ? { taskChange: taskChangeOf(before, tasks) } : {}),
          ...(name === 'ScheduleWakeup' ? { waitKind: 'wakeup' as const } : {}),
          ...(name === 'Monitor' ? { waitKind: 'monitor' as const } : {}),
          ...(wakes && !Number.isNaN(wakes.getTime())
            ? { waitUntil: wakes.toISOString() }
            : {}),
          ...toolFields(use.input, cwd),
          ...(command
            ? {
                toolCommand: command,
                toolDescription: asString(input?.description),
              }
            : {}),
          ...(diff ? { toolDiff: diff } : {}),
          ...(card ? { toolCard: card } : {}),
          ...(parent ? { parentToolId: parent } : {}),
          ...(at ? { at } : {}),
          raw: [trimmed],
        }
      })
      const text = textFromContent(message)
      if (text.trim()) {
        return [
          ...items,
          ...thoughts,
          {
            kind: 'assistant',
            id: nextId('assistant', items.length, asString(frame.uuid)),
            text,
            summary: truncateSummary(text),
            model: asString(asRecord(message)?.model),
            ...(messageId ? { messageId } : {}),
            ...subagent,
            raw: [trimmed],
          },
          ...added,
        ]
      }
      return [...items, ...thoughts, ...added]
    }
    const text = textFromContent(message)
    // A FRAME OF THINKING IS A THOUGHT: Claude Code sends the thinking of a
    // reply as a frame of its own, with no words. 0.3 painted a bare "Assistant" heading for
    // each, and before this it was no row at all; it is now the quiet «Thought» row. A frame
    // with neither words nor thinking joins the line before it, for the inspector.
    if (!text.trim()) {
      const blocks = contentBlocks(message).map((b) => asString(b.type) ?? '')
      if (
        blocks.every((b) =>
          ['thinking', 'redacted_thinking', 'text'].includes(b),
        )
      )
        return thoughts.length
          ? [...items, ...thoughts]
          : foldQuiet(items, trimmed, 'thinking')
      // Content this console does not read (a server tool, an error with no words) is
      // never dropped: it stays an item, counted with its raw text under Technical details.
      return [
        ...items,
        ...thoughts,
        {
          kind: 'unknown',
          id: nextId('unknown', items.length, asString(frame.uuid)),
          summary: truncateSummary(
            blocks.filter(Boolean).join(', ') || 'assistant',
          ),
          ...subagent,
          raw: [trimmed],
        },
      ]
    }
    const last = items[items.length - 1]
    // A frame joins the reply it continues: the same speaker (the session, or the same
    // subagent) and the same message, where both name one.
    if (
      thoughts.length === 0 &&
      last?.kind === 'assistant' &&
      last.parentToolId === parent &&
      (!messageId || !last.messageId || last.messageId === messageId)
    ) {
      const merged = `${last.text ?? ''}${last.text ? '\n' : ''}${text}`
      return [
        ...items.slice(0, -1),
        {
          ...last,
          text: merged,
          summary: truncateSummary(merged),
          raw: [...last.raw, trimmed],
        },
      ]
    }
    return [
      ...items,
      ...thoughts,
      {
        kind: 'assistant',
        id: nextId('assistant', items.length, asString(frame.uuid)),
        text,
        summary: truncateSummary(text),
        model: asString(asRecord(message)?.model),
        ...(messageId ? { messageId } : {}),
        ...subagent,
        raw: [trimmed],
      },
    ]
  }

  if (type === 'user') {
    const message = messageOf(frame)
    const results = toolResults(message)
    if (results.length > 0) {
      // What the tool did, beside its words (Claude Code `tool_use_result`; its own
      // transcript calls it `toolUseResult`): an edit's diff, a background receipt.
      const outcome = frame.tool_use_result ?? frame.toolUseResult
      let next = items
      for (const result of results) {
        const toolId = asString(result.tool_use_id)
        const body =
          typeof result.content === 'string'
            ? result.content
            : textFromContent(result.content) ||
              summariseUnknown(result.content)
        const failed = result.is_error === true ? { toolFailed: true } : {}
        const index = next.findIndex(
          (item) => item.kind === 'tool' && toolId && item.toolId === toolId,
        )
        if (index >= 0) {
          const item = next[index]!
          const diff = results.length === 1 ? answeredDiff(outcome) : undefined
          // The answer to a call started in the background is its receipt, not its result:
          // the outcome comes with the task's notification (the regression: 0.3 showed
          // "Async agent launched successfully… internal metadata, never quote").
          const receipt =
            item.toolBackground || (results.length === 1 && isReceipt(outcome))
          const shown = !receipt || result.is_error === true
          const exit = result.is_error === true ? exitCodeOf(body) : undefined
          next = [
            ...next.slice(0, index),
            {
              ...item,
              ...(receipt ? { toolBackground: true } : {}),
              // A receipt is not shown; a failure is, with its reason.
              ...(shown
                ? {
                    toolResultSummary: truncateSummary(body),
                    // The whole result, as the frame carries it.
                    toolResultText: body,
                    ...(body.startsWith(PERSISTED_OUTPUT)
                      ? { toolResultPartial: true }
                      : {}),
                  }
                : {}),
              ...(exit !== undefined ? { toolExitCode: exit } : {}),
              ...failed,
              ...(diff ? { toolDiff: diff } : {}),
              ...(at ? { toolEndAt: at } : {}),
              raw: [...item.raw, trimmed],
            },
            ...next.slice(index + 1),
          ]
          if (results.length === 1) next = withTaskId(next, item, outcome)
        } else {
          next = [
            ...next,
            {
              kind: 'tool',
              id: nextId('tool', next.length, toolId),
              summary: 'Tool result',
              toolId,
              toolResultSummary: truncateSummary(body),
              ...failed,
              raw: [trimmed],
            },
          ]
        }
      }
      return next
    }
    const text =
      textFromContent(message) ||
      (typeof frame.message === 'string' ? frame.message : '')
    // NOT THE PERSON'S TURN: a subagent's own prompt (it has a parent call), or a
    // notice the tool feeds itself and replays on stdout (a finished background task, as
    // `<task-notification>` markup). 0.3 painted the markup as the person's message.
    if (asString(frame.parent_tool_use_id) !== undefined)
      return foldQuiet(items, trimmed, 'subagent prompt')
    if (
      asString(asRecord(frame.origin)?.kind) === 'task-notification' ||
      text.trimStart().startsWith('<task-notification>')
    ) {
      // Its markup names the call and how it ended: the call learns it, as from the
      // task frame, should that frame be missing.
      const tag = (name: string) =>
        new RegExp(`<${name}>([^<]*)</${name}>`).exec(text)?.[1]?.trim()
      return foldTask(
        items,
        {
          subtype: 'task_notification',
          tool_use_id: tag('tool-use-id'),
          task_id: tag('task-id'),
          status: tag('status'),
          summary: tag('summary'),
        },
        trimmed,
        at,
      )
    }
    // THE INTERRUPT BUTTON'S ANSWER IS NOT THE PERSON'S WORDS: Claude Code writes
    // "[Request interrupted by user]" as a user frame. It is the turn's ending, told as
    // the result row; the `result` frame that follows joins it (below).
    if (text.trimStart().startsWith(INTERRUPT_MARKER)) {
      const last = items.at(-1)
      if (last?.kind === 'result' && last.interrupted) {
        return [
          ...items.slice(0, -1),
          {
            ...last,
            raw: [...last.raw, trimmed],
          },
        ]
      }
      return [
        ...endSpeakerThoughts(items, undefined, at, true),
        {
          kind: 'result',
          id: nextId('result', items.length, asString(frame.uuid)),
          summary: 'Interrupted',
          interrupted: true,
          raw: [trimmed],
        },
      ]
    }
    const attachments = attachmentsOf(frame)
    const told = sentBefore(items, frame, text, at, seq)
    if (told >= 0) {
      const first = items[told]!
      return items.map((item, i) =>
        i === told
          ? {
              ...first,
              // The frame's place: a message sent from this console settles on it.
              ...(first.seq === undefined && seq !== undefined ? { seq } : {}),
              // The stored record drops its images; the frame names them.
              ...(attachments.length > 0 ? { attachments } : {}),
              raw: [...first.raw, trimmed],
            }
          : item,
      )
    }
    return [
      ...items,
      {
        kind: 'operator',
        id: nextId('operator', items.length, asString(frame.uuid)),
        text: text || undefined,
        summary: text ? truncateSummary(text) : 'Operator',
        ...(attachments.length > 0 ? { attachments } : {}),
        ...(at ? { at } : {}),
        raw: [trimmed],
      },
    ]
  }

  if (isJsonRpc(frame)) {
    // PROTOCOL BOOKKEEPING IS ONE QUIET LINE, NOT A CONVERSATION TURN. Replies and lifecycle
    // notifications (initialize, thread/start, turn/start, token usage) read as a run of
    // "Unrecognised frame" cards on every Codex session. Consecutive frames fold into one
    // system line that keeps every raw line for the inspector; an error says what failed.
    const error = asRecord(frame.error)
    if (error) {
      return [
        ...items,
        {
          kind: 'system',
          id: nextId('system', items.length, asString(String(frame.id ?? ''))),
          summary: truncateSummary(
            asString(error.message) ?? jsonRpcSummary(frame),
          ),
          systemKind: 'protocolError',
          raw: [trimmed],
        },
      ]
    }
    const last = items[items.length - 1]
    if (last?.kind === 'system' && last.systemKind === 'protocol') {
      return [...items.slice(0, -1), { ...last, raw: [...last.raw, trimmed] }]
    }
    return [
      ...items,
      {
        kind: 'system',
        id: nextId('system', items.length, asString(String(frame.id ?? ''))),
        summary: jsonRpcSummary(frame),
        systemKind: 'protocol',
        raw: [trimmed],
      },
    ]
  }

  // THE QUEUE'S BOOKKEEPING IS NOT A TURN. Claude Code reports a command it queued (a
  // message that arrived while a turn ran, or a turn it starts itself, such as a scheduled
  // wakeup) by a uuid as queued, started, completed or cancelled: no words, only a state.
  // A person's message still arrives as its own user frame; these lines stay for the inspector.
  if (type === 'command_lifecycle')
    return foldQuiet(items, trimmed, 'command lifecycle')

  return [
    ...items,
    {
      kind: 'unknown',
      id: nextId('unknown', items.length, type),
      summary: type
        ? truncateSummary(type.replace(/_/g, ' '))
        : summariseUnknown(frame),
      raw: [trimmed],
    },
  ]
}

/** Map every attach line into conversation items, in order. */
export function mapConversationFrames(
  lines: readonly string[],
  /** When the engine read each line, where it said; same order as `lines`. */
  times?: readonly (string | undefined)[],
  /** Each line's attach `seq`, where it has one; same order as `lines`. */
  seqs?: readonly (number | undefined)[],
  /** The items the lines continue (the stored conversation they follow). */
  from: ConversationItem[] = [],
): ConversationItem[] {
  return lines.reduce<ConversationItem[]>(
    (items, line, i) =>
      foldConversationLine(items, line, times?.[i], seqs?.[i]),
    from,
  )
}

/** The fold of a growing list of frames over a base: a list that only grew is folded from
 * where it was, so each frame is folded once however many came before it. */
export function frameFold() {
  type Frame = { line: string; at?: string; seq: number }
  let base: ConversationItem[] | undefined
  let seen: readonly Frame[] = []
  let items: ConversationItem[] = []
  return (
    from: ConversationItem[],
    frames: readonly Frame[],
  ): ConversationItem[] => {
    const grew =
      from === base &&
      frames.length >= seen.length &&
      frames[0] === seen[0] &&
      frames[seen.length - 1] === seen[seen.length - 1]
    const added = grew ? frames.slice(seen.length) : frames
    items = mapConversationFrames(
      added.map((f) => f.line),
      added.map((f) => f.at),
      added.map((f) => f.seq),
      grew ? items : from,
    )
    base = from
    seen = frames
    return items
  }
}

/** Working directory the driver reported on init, if any. */
export function conversationCwd(
  items: readonly ConversationItem[],
): string | undefined {
  for (const item of items) {
    if (item.kind === 'system' && item.systemKind === 'init' && item.cwd) {
      return item.cwd
    }
  }
  return undefined
}
