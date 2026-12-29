// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// STRUCTURED ASSISTANT CITATIONS: compact inline chips in the composer, serialized as
// `[assistant-quote-N]` markers + `<assistant_citations>` JSON on send, and rendered back
// into inline chips in sent operator bubbles and queued rows.
import { CITATIONS_PREFIX, subscribeSessionDrafts } from '@/lib/session-drafts'
import { DOCUMENT } from './sent-turns'

const DRAFT_PREFIX = 'olivares.draft.v1.'
const CONTEXT_CHARS = 48
const MAX_DRAFT_CITATIONS = 16
const MAX_AGE_MS = 24 * 60 * 60 * 1000
const EMPTY_CITATIONS: readonly DraftCitation[] = Object.freeze([])

export interface AssistantCitation {
  version: 1
  messageId: string
  text: string
  start: number
  end: number
  prefix: string
  suffix: string
}

export interface DraftCitation {
  id: string
  citation: AssistantCitation
}

export interface SerializedCitationEntry {
  id: string
  citation: AssistantCitation
}

export type CitedSegment =
  | { kind: 'text'; value: string }
  | { kind: 'citation'; id: string; citation: AssistantCitation }

export interface ParsedCitedMessage {
  hasCitations: boolean
  /** Message text with the `<assistant_citations>` JSON block removed. */
  body: string
  /** All parsed citation entries in declaration order. */
  citations: SerializedCitationEntry[]
  /** Citations referenced in a dedicated leading marker line above the body. */
  leadingCitations: SerializedCitationEntry[]
  /** Body segments after removing any leading marker line, with inline markers split out. */
  bodySegments: CitedSegment[]
  /** The exact trailing `<assistant_citations>...</assistant_citations>` suffix, if present. */
  rawBlock: string
}

/** The block ends the message, or stands before the documents the server writes after it. */
const CITATIONS_BLOCK_RE = new RegExp(
  String.raw`(?:\r?\n\r?\n|\r?\n)?<assistant_citations>\s*([\s\S]*?)\s*</assistant_citations>\s*(?=$|${DOCUMENT.source})`,
)
const MARKER_TOKEN_RE = /\[(assistant-quote-\d+)\]/g
const LEADING_MARKERS_LINE_RE =
  /^(\[assistant-quote-\d+\](?:[ \t]+\[assistant-quote-\d+\])*)[ \t]*(?:\r?\n\r?\n|\r?\n|$)/

/** Collapses internal whitespace and truncates a cited excerpt cleanly for chip labels. */
export function citationExcerpt(text: string, maxChars = 56): string {
  const clean = text.replace(/\s+/g, ' ').trim()
  if (clean.length <= maxChars) return clean
  return `${clean.slice(0, Math.max(1, maxChars - 1)).trimEnd()}…`
}

/** Builds a structured v1 citation with bounded prefix/suffix context from full reply text. */
export function buildAssistantCitation(
  messageId: string,
  fullText: string,
  selectedText: string,
  startHint?: number,
): AssistantCitation {
  const trimmed = selectedText.trim()
  let start =
    typeof startHint === 'number' &&
    Number.isFinite(startHint) &&
    startHint >= 0
      ? Math.min(startHint, fullText.length)
      : fullText.indexOf(trimmed)
  if (start < 0) start = 0
  const end = Math.min(fullText.length, start + trimmed.length)
  const prefix = fullText.slice(Math.max(0, start - CONTEXT_CHARS), start)
  const suffix = fullText.slice(
    end,
    Math.min(fullText.length, end + CONTEXT_CHARS),
  )
  return {
    version: 1,
    messageId,
    text: trimmed,
    start,
    end,
    prefix,
    suffix,
  }
}

/** Extracts a structured v1 citation from a live DOM Range inside an assistant reply element. */
export function citationFromRange(
  reply: Element,
  range: Range,
  rawText: string,
): AssistantCitation {
  const messageId = reply.getAttribute('data-item-id') ?? ''
  const fullText = reply.textContent ?? ''
  const trimmed = rawText.trim()
  let startHint: number | undefined
  try {
    const before = document.createRange()
    before.selectNodeContents(reply)
    before.setEnd(range.startContainer, range.startOffset)
    const leadingWs = rawText.length - rawText.trimStart().length
    startHint = before.toString().length + leadingWs
  } catch {
    startHint = undefined
  }
  return buildAssistantCitation(messageId, fullText, trimmed, startHint)
}

/** Serializes operator message text with `[assistant-quote-1..N]` markers and `<assistant_citations>` JSON. */
export function serializeCitations(
  text: string,
  citations: readonly DraftCitation[],
): string {
  if (citations.length === 0) return text
  const entries: SerializedCitationEntry[] = citations.map((entry, idx) => ({
    id: `assistant-quote-${idx + 1}`,
    citation: entry.citation,
  }))
  const unreferenced = entries
    .filter((entry) => !text.includes(`[${entry.id}]`))
    .map((entry) => `[${entry.id}]`)
  const trimmed = text.trim()
  let body: string
  if (unreferenced.length === 0) {
    body = trimmed
  } else if (trimmed) {
    body = `${unreferenced.join(' ')}\n\n${trimmed}`
  } else {
    body = unreferenced.join(' ')
  }
  return `${body}\n\n<assistant_citations>\n${JSON.stringify(entries)}\n</assistant_citations>`
}

function isAssistantCitation(value: unknown): value is AssistantCitation {
  if (typeof value !== 'object' || value === null) return false
  const c = value as Record<string, unknown>
  return (
    c.version === 1 &&
    typeof c.messageId === 'string' &&
    typeof c.text === 'string' &&
    c.text.trim().length > 0 &&
    typeof c.start === 'number' &&
    typeof c.end === 'number' &&
    typeof c.prefix === 'string' &&
    typeof c.suffix === 'string'
  )
}

function isSerializedEntry(value: unknown): value is SerializedCitationEntry {
  if (typeof value !== 'object' || value === null) return false
  const e = value as Record<string, unknown>
  return (
    typeof e.id === 'string' &&
    /^assistant-quote-\d+$/.test(e.id) &&
    isAssistantCitation(e.citation)
  )
}

/** Parses a message containing an `<assistant_citations>` JSON block into displayable segments. */
export function parseAssistantCitations(raw: string): ParsedCitedMessage {
  const match = CITATIONS_BLOCK_RE.exec(raw)
  if (!match) {
    return {
      hasCitations: false,
      body: raw,
      citations: [],
      leadingCitations: [],
      bodySegments: raw ? [{ kind: 'text', value: raw }] : [],
      rawBlock: '',
    }
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(match[1]!)
  } catch {
    return {
      hasCitations: false,
      body: raw,
      citations: [],
      leadingCitations: [],
      bodySegments: raw ? [{ kind: 'text', value: raw }] : [],
      rawBlock: '',
    }
  }
  if (
    !Array.isArray(parsed) ||
    parsed.length === 0 ||
    !parsed.every(isSerializedEntry)
  ) {
    return {
      hasCitations: false,
      body: raw,
      citations: [],
      leadingCitations: [],
      bodySegments: raw ? [{ kind: 'text', value: raw }] : [],
      rawBlock: '',
    }
  }
  const byId = new Map(parsed.map((entry) => [entry.id, entry]))
  const rawBlock = match[0]
  const body =
    raw.slice(0, match.index) + raw.slice(match.index + rawBlock.length)

  // Check if the body starts with a dedicated row of leading citation markers.
  const leadingCitations: SerializedCitationEntry[] = []
  let remainder = body
  const lead = LEADING_MARKERS_LINE_RE.exec(body)
  if (lead) {
    const ids = Array.from(lead[1]!.matchAll(MARKER_TOKEN_RE)).map((m) => m[1]!)
    if (ids.length > 0 && ids.every((id) => byId.has(id))) {
      for (const id of ids) leadingCitations.push(byId.get(id)!)
      remainder = body.slice(lead[0].length)
    }
  }

  const bodySegments: CitedSegment[] = []
  let cursor = 0
  for (const token of remainder.matchAll(MARKER_TOKEN_RE)) {
    const id = token[1]!
    const entry = byId.get(id)
    if (!entry) continue
    const idx = token.index ?? 0
    if (idx > cursor) {
      bodySegments.push({ kind: 'text', value: remainder.slice(cursor, idx) })
    }
    bodySegments.push({
      kind: 'citation',
      id: entry.id,
      citation: entry.citation,
    })
    cursor = idx + token[0].length
  }
  if (cursor < remainder.length) {
    bodySegments.push({ kind: 'text', value: remainder.slice(cursor) })
  }

  return {
    hasCitations: true,
    body,
    citations: parsed,
    leadingCitations,
    bodySegments,
    rawBlock,
  }
}

/** Human-readable text of a cited message with the trailing metadata JSON block stripped. */
export function citedPlainText(raw: string): string {
  const parsed = parseAssistantCitations(raw)
  if (!parsed.hasCitations) return raw
  const quotes = parsed.leadingCitations
    .map((c) => `“${c.citation.text}”`)
    .join('\n')
  const bodyText = parsed.bodySegments
    .map((s) => (s.kind === 'text' ? s.value : `“${s.citation.text}”`))
    .join('')
    .trim()
  return [quotes, bodyText].filter(Boolean).join('\n\n')
}

// --- Per-draft citation store (reactive for useSyncExternalStore) --------------

const changes = new EventTarget()
const memoryFallback = new Map<
  string,
  { items: DraftCitation[]; updatedAt: number }
>()
const snapshotCache = new Map<
  string,
  { raw: string | null; items: readonly DraftCitation[]; updatedAt: number }
>()
let nextLocalId = 0

function storageKeyFor(draftKey: string): string {
  return draftKey.startsWith(DRAFT_PREFIX)
    ? CITATIONS_PREFIX + draftKey.slice(DRAFT_PREFIX.length)
    : CITATIONS_PREFIX + draftKey
}

function isFresh(at: unknown): boolean {
  return (
    typeof at === 'number' &&
    Number.isFinite(at) &&
    at <= Date.now() &&
    Date.now() - at <= MAX_AGE_MS
  )
}

function parseStored(
  raw: string,
): { items: DraftCitation[]; updatedAt: number } | null {
  try {
    const data: unknown = JSON.parse(raw)
    if (
      typeof data !== 'object' ||
      data === null ||
      !isFresh((data as Record<string, unknown>).updatedAt) ||
      !Array.isArray((data as Record<string, unknown>).items)
    )
      return null
    const items = (data as { items: unknown[] }).items
    const valid: DraftCitation[] = []
    for (const item of items) {
      if (
        typeof item === 'object' &&
        item !== null &&
        typeof (item as Record<string, unknown>).id === 'string' &&
        isAssistantCitation((item as Record<string, unknown>).citation)
      ) {
        valid.push(item as DraftCitation)
      }
    }
    return {
      items: valid,
      updatedAt: (data as { updatedAt: number }).updatedAt,
    }
  } catch {
    return null
  }
}

function notify(): void {
  changes.dispatchEvent(new Event('change'))
}

function writeList(draftKey: string, items: DraftCitation[]): void {
  const key = storageKeyFor(draftKey)
  const payload = { items, updatedAt: Date.now() }
  try {
    if (items.length === 0) {
      sessionStorage.removeItem(key)
      snapshotCache.delete(key)
    } else {
      const raw = JSON.stringify(payload)
      sessionStorage.setItem(key, raw)
      snapshotCache.set(key, {
        raw,
        items: Object.freeze([...items]),
        updatedAt: payload.updatedAt,
      })
    }
    memoryFallback.delete(key)
  } catch {
    if (items.length === 0) memoryFallback.delete(key)
    else memoryFallback.set(key, payload)
    snapshotCache.set(key, {
      raw: null,
      items: Object.freeze([...items]),
      updatedAt: payload.updatedAt,
    })
  }
  notify()
}

export function subscribeDraftCitations(listener: () => void): () => void {
  changes.addEventListener('change', listener)
  // Every key of the draft is heard here too: the snapshots stay, so the same citations
  // are the same list (a read compares each with what the tab stores).
  const unsubDrafts = subscribeSessionDrafts(() => {
    memoryFallback.clear()
    listener()
  })
  return () => {
    changes.removeEventListener('change', listener)
    unsubDrafts()
  }
}

/** Stable snapshot of the draft's citations for `useSyncExternalStore`. */
export function readDraftCitations(
  draftKey: string | null,
): readonly DraftCitation[] {
  if (!draftKey) return EMPTY_CITATIONS
  const key = storageKeyFor(draftKey)
  const mem = memoryFallback.get(key)
  if (mem) {
    if (isFresh(mem.updatedAt)) {
      const cached = snapshotCache.get(key)
      if (cached && cached.raw === null) return cached.items
      const frozen = Object.freeze([...mem.items])
      snapshotCache.set(key, {
        raw: null,
        items: frozen,
        updatedAt: mem.updatedAt,
      })
      return frozen
    }
    memoryFallback.delete(key)
  }
  let raw: string | null
  try {
    raw = sessionStorage.getItem(key)
  } catch {
    return EMPTY_CITATIONS
  }
  if (raw === null) {
    snapshotCache.delete(key)
    return EMPTY_CITATIONS
  }
  const cached = snapshotCache.get(key)
  if (cached && cached.raw === raw && isFresh(cached.updatedAt))
    return cached.items
  const parsed = parseStored(raw)
  if (!parsed || parsed.items.length === 0) {
    snapshotCache.delete(key)
    try {
      sessionStorage.removeItem(key)
    } catch {
      // ignore storage cleanup errors
    }
    return EMPTY_CITATIONS
  }
  const frozen = Object.freeze(parsed.items)
  snapshotCache.set(key, { raw, items: frozen, updatedAt: parsed.updatedAt })
  return frozen
}

function sameCitation(a: AssistantCitation, b: AssistantCitation): boolean {
  return (
    a.messageId === b.messageId &&
    a.text === b.text &&
    a.start === b.start &&
    a.end === b.end
  )
}

export function addDraftCitation(
  draftKey: string | null,
  citation: AssistantCitation,
): void {
  if (!draftKey || !citation.text.trim()) return
  const current = readDraftCitations(draftKey)
  if (current.some((entry) => sameCitation(entry.citation, citation))) return
  if (current.length >= MAX_DRAFT_CITATIONS) return
  const id = `cite-${Date.now().toString(36)}-${++nextLocalId}`
  writeList(draftKey, [...current, { id, citation }])
}

export function removeDraftCitation(draftKey: string | null, id: string): void {
  if (!draftKey) return
  const current = readDraftCitations(draftKey)
  const next = current.filter((entry) => entry.id !== id)
  if (next.length === current.length) return
  writeList(draftKey, next)
}

export function discardDraftCitations(
  draftKey: string | null,
  ids: readonly string[],
): void {
  if (!draftKey || ids.length === 0) return
  const drop = new Set(ids)
  const current = readDraftCitations(draftKey)
  const next = current.filter((entry) => !drop.has(entry.id))
  if (next.length === current.length) return
  writeList(draftKey, next)
}

export function clearDraftCitations(draftKey: string | null): void {
  if (!draftKey) return
  writeList(draftKey, [])
}

export function replaceDraftCitations(
  draftKey: string | null,
  citations: readonly AssistantCitation[],
): void {
  if (!draftKey) return
  const next: DraftCitation[] = citations
    .slice(0, MAX_DRAFT_CITATIONS)
    .filter((c) => c.text.trim().length > 0)
    .map((citation) => ({
      id: `cite-${Date.now().toString(36)}-${++nextLocalId}`,
      citation,
    }))
  writeList(draftKey, next)
}
