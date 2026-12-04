// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// AUTOMATED / SCHEDULED / PR-WATCH TURN DETECTION.
// Identifies operator turns originated by server schedules (`<scheduled_session_turn>`),
// limit-reset resumes (`[Scheduled resume]`), or PR-watch wakeups (`<pr_watch_event>`)
// so the conversation renders them as collapsible trigger pills distinct from human prompts.

export type TriggerKind = 'automation' | 'pr_watch'

export interface ParsedTriggerMessage {
  kind: TriggerKind
  /** Concise title shown in the collapsed pill (empty falls back to localized label). */
  title: string
  /** Full prompt or formatted event payload shown when expanded. */
  body: string
  /** Optional ISO timestamp carried by the trigger envelope. */
  firedAt?: string
  /** Optional schedule cadence type (`interval`, `fixed_time`, `once`, `webhook`). */
  scheduleType?: string
}

const SCHEDULED_TURN_RE =
  /^<scheduled_session_turn\b([^>]*)>\s*([\s\S]*?)\s*<\/scheduled_session_turn>\s*$/
const AUTOMATION_TAG_RE =
  /^<automation_turn\b([^>]*)>\s*([\s\S]*?)\s*<\/automation_turn>\s*$/
const PR_WATCH_TAG_RE =
  /^<pr_watch_event\b([^>]*)>\s*([\s\S]*?)\s*<\/pr_watch_event>\s*$/
const SCHEDULED_RESUME_RE = /^\[Scheduled resume\]\s*([\s\S]*)$/i
const AUTOMATION_PREFIX_RE =
  /^\[(?:Automation|Schedule)(?:\s*[:|-]\s*([^\]]+))?\]\s*([\s\S]*)$/i
const PR_WATCH_PREFIX_RE =
  /^\[PR\s*Watch(?:\s*[:|-]?\s*([^\]]+))?\]\s*([\s\S]*)$/i

function readAttr(attrs: string, name: string): string | undefined {
  const m = new RegExp(`\\b${name}="([^"]*)"`, 'i').exec(attrs)
  return m?.[1]?.trim() || undefined
}

function firstLineSnippet(text: string, maxChars = 64): string {
  const line =
    text
      .split(/\r?\n/)
      .map((l) => l.trim())
      .find(Boolean) ?? ''
  if (line.length <= maxChars) return line
  return `${line.slice(0, maxChars - 1).trimEnd()}…`
}

interface RawPRWatchEvent {
  repo?: string
  repository?: string
  number?: number
  pr_number?: number
  kind?: string
  event?: string
  summary?: string
}

function summarizePRWatchPayload(rawBody: string): {
  title: string
  body: string
} {
  const lines = rawBody
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean)
  const parsed: RawPRWatchEvent[] = []
  for (const line of lines) {
    try {
      const value: unknown = JSON.parse(line)
      if (value && typeof value === 'object' && !Array.isArray(value)) {
        parsed.push(value as RawPRWatchEvent)
      }
    } catch {
      // Non-JSON line stays in body verbatim.
    }
  }
  if (parsed.length === 0) {
    return { title: firstLineSnippet(rawBody, 56), body: rawBody }
  }
  const first = parsed[0]!
  const num = first.number ?? first.pr_number
  const repo = first.repo ?? first.repository
  const kinds = Array.from(
    new Set(
      parsed
        .map((e) => (e.kind ?? e.event ?? '').replace(/_/g, ' ').trim())
        .filter(Boolean),
    ),
  )
  const head = [
    repo && num ? `${repo}#${num}` : num ? `#${num}` : repo || '',
    kinds.slice(0, 2).join(', '),
  ]
    .filter(Boolean)
    .join(' · ')
  const formattedBody = parsed
    .map((e) => JSON.stringify(e, null, 2))
    .join('\n\n')
  return { title: head, body: formattedBody }
}

/** Parses an operator message into a structured trigger pill when it carries automation or PR-watch metadata. */
export function parseTriggerMessage(raw: string): ParsedTriggerMessage | null {
  const trimmed = raw.trim()
  if (!trimmed) return null

  const sched = SCHEDULED_TURN_RE.exec(trimmed)
  if (sched) {
    const attrs = sched[1] ?? ''
    const body = (sched[2] ?? '').trim()
    const titleAttr =
      readAttr(attrs, 'title') ??
      readAttr(attrs, 'task') ??
      readAttr(attrs, 'name') ??
      readAttr(attrs, 'schedule')
    const scheduleType = readAttr(attrs, 'type')
    const firedAt = readAttr(attrs, 'fired_at')
    return {
      kind: 'automation',
      title: titleAttr ?? firstLineSnippet(body),
      body,
      ...(firedAt ? { firedAt } : {}),
      ...(scheduleType ? { scheduleType } : {}),
    }
  }

  const autoTag = AUTOMATION_TAG_RE.exec(trimmed)
  if (autoTag) {
    const attrs = autoTag[1] ?? ''
    const body = (autoTag[2] ?? '').trim()
    const titleAttr =
      readAttr(attrs, 'title') ??
      readAttr(attrs, 'task') ??
      readAttr(attrs, 'name') ??
      readAttr(attrs, 'schedule')
    const firedAt = readAttr(attrs, 'fired_at')
    return {
      kind: 'automation',
      title: titleAttr ?? firstLineSnippet(body),
      body,
      ...(firedAt ? { firedAt } : {}),
    }
  }

  const prWatch = PR_WATCH_TAG_RE.exec(trimmed)
  if (prWatch) {
    const attrs = prWatch[1] ?? ''
    const inner = (prWatch[2] ?? '').trim()
    const { title: payloadTitle, body } = summarizePRWatchPayload(inner)
    const repoAttr = readAttr(attrs, 'repository') ?? readAttr(attrs, 'repo')
    const numAttr = readAttr(attrs, 'number') ?? readAttr(attrs, 'pr_number')
    const attrTitle =
      repoAttr && numAttr
        ? `${repoAttr}#${numAttr}`
        : numAttr
          ? `#${numAttr}`
          : repoAttr || undefined
    return {
      kind: 'pr_watch',
      title: attrTitle ?? payloadTitle,
      body,
    }
  }

  const resume = SCHEDULED_RESUME_RE.exec(trimmed)
  if (resume) {
    const body = (resume[1] ?? '').trim() || trimmed
    return {
      kind: 'automation',
      title: 'Scheduled resume',
      body,
    }
  }

  const autoPrefix = AUTOMATION_PREFIX_RE.exec(trimmed)
  if (autoPrefix) {
    const explicit = autoPrefix[1]?.trim()
    const body = (autoPrefix[2] ?? '').trim() || trimmed
    return {
      kind: 'automation',
      title: explicit || firstLineSnippet(body),
      body,
    }
  }

  const prPrefix = PR_WATCH_PREFIX_RE.exec(trimmed)
  if (prPrefix) {
    const explicit = prPrefix[1]?.trim()
    const body = (prPrefix[2] ?? '').trim() || trimmed
    return {
      kind: 'pr_watch',
      title: explicit || firstLineSnippet(body),
      body,
    }
  }

  return null
}
