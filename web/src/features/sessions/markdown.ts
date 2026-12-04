// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ASSISTANT'S MARKDOWN, READ INTO DATA AND NEVER INTO HTML. What the model says
// can be shaped by what it read, so the reply is parsed into a small tree that the console
// paints as elements: there is no HTML string, no pass-through of tags and no sanitizer to
// get wrong. A link survives only with a web or mail address; any other destination stays in
// the text as it was written, so nothing the model said is dropped.
//
// The subset is the one replies are written in: paragraphs, headings, lists (nested), fenced
// code, quotes, tables, rules, and inline code, bold, italic and links. Setext headings,
// indented code, footnotes and raw HTML are not read; they stay as the characters they were
// sent in. ponytail: a subset parser, not CommonMark; adopt a parser through the
// `olivares-html` Trusted Types policy only when a reply this one cannot read matters.

export type Inline =
  | string
  | { kind: 'code'; text: string }
  | { kind: 'strong' | 'em'; children: Inline[] }
  | { kind: 'link'; href: string; children: Inline[] }

export type Block =
  | { kind: 'paragraph'; inline: Inline[] }
  | { kind: 'heading'; level: number; inline: Inline[] }
  | { kind: 'code'; text: string; lang?: string; title?: string }
  | { kind: 'quote'; blocks: Block[] }
  | { kind: 'list'; ordered: boolean; start: number; items: Block[][] }
  | { kind: 'table'; head: Inline[][]; rows: Inline[][][] }
  | { kind: 'rule' }

// A reply is untrusted input: nesting and size are bounded so a hostile or runaway one costs
// a plain paragraph, never a frozen tab or a blown stack.
const MAX_DEPTH = 8
const MAX_INLINE_CHARS = 20_000
const MAX_LABEL_CHARS = 1_000
const MAX_URL_CHARS = 2_000

// Only what would otherwise be read as markup inside a line: `\.` and `\h` in a path stay.
const ESCAPABLE = '\\`*_[]()<>|~'
const WEB_OR_MAIL = /^(?:https?:\/\/|mailto:)[^\s<>]+$/i
const AUTOLINK = /<((?:https?:\/\/|mailto:)[^\s<>]+)>/y
const WORD = /\w/
const PUNCT = /[!-/:-@[-`{-~]/

// A fence names an optional language and optional info metadata (such as `title="foo.ts"`
// or `{1-3}`), while prose lines like ```ls -la``` or ```Warning: deletes data or
// ~~~important~~~ stay prose. `fenceOf` validates the trailing info string linearly so a
// long line of blanks never backtracks quadratically.
const FENCE = /^ {0,3}(`{3,}|~{3,})[ \t]*([\w+#.-]*)(.*)$/
const FENCE_TITLE = /\b(?:title|filename|file)=(?:"([^"]+)"|'([^']+)'|([^\s]+))/
const HEADING = /^ {0,3}(#{1,6})[ \t]+([\s\S]*)$/
const RULE = /^ {0,3}([-*_])(?:\s*\1){2,}\s*$/
const QUOTE = /^ {0,3}>\s?/
const ITEM = /^( *)([-*+]|\d{1,9}[.)])\s+([\s\S]*)$/

const isSpace = (ch: string | undefined) => ch === undefined || /\s/.test(ch)
const isPunct = (ch: string | undefined) => ch !== undefined && PUNCT.test(ch)
const indentOf = (line: string) => /^ */.exec(line)![0].length
// A leading tab reads as four spaces where indentation is measured; the line itself keeps
// it, so a code block keeps its tabs (a Makefile recipe needs them, the regression).
const spaced = (line: string) =>
  line.replace(/^\t+/, (tabs) => '    '.repeat(tabs.length))

/** A paragraph's lines as CommonMark reads them: a line that ends in two spaces or a
 * backslash is a hard break (a newline); any other line end is a space, and the next
 * line's indentation is not part of the text. */
function joinLines(lines: readonly string[]): string {
  let out = lines[0]!
  for (const line of lines.slice(1)) {
    const hard = / {2,}$|\\$/.exec(out)
    out =
      (hard ? `${out.slice(0, hard.index)}\n` : `${out.trimEnd()} `) +
      line.trimStart()
  }
  return out
}

/** The line without `n` columns of indentation. A leading tab wider than what is left to
 * drop stays: it belongs to the text, a code line's tab most of all. */
function dropIndent(line: string, n: number): string {
  const tabs = /^\t*/.exec(line)![0].length
  const whole = Math.min(tabs, Math.floor(n / 4))
  if (whole < tabs) return line.slice(whole)
  const rest = line.slice(whole)
  return rest.slice(Math.min(n - whole * 4, indentOf(rest)))
}

/** The address a link may point at, or null: only web and mail addresses are links. */
export function safeHref(url: string): string | null {
  return WEB_OR_MAIL.test(url) ? url : null
}

/** The caller may resolve governed file links; replies keep the web/mail policy. */
export type HrefResolver = (url: string) => string | null

/** Internal scheme prefix for validated file links resolved inside a session conversation. */
export const FILE_LINK_PREFIX = 'olivares-file:'

const TRAVERSAL_SEGMENT = /(?:^|\/)\.\.(?:\/|$)/
const SCHEME_PREFIX = /^([a-zA-Z][a-zA-Z0-9+.-]*):/
const SAFE_SESSION_REF = /^[A-Za-z0-9._:@-]{1,128}$/
const SESSION_ADDRESS_PREFIX = /^(?:run|live|sess):[A-Za-z0-9._:@-]{1,128}$/
const CANONICAL_SESSION_ID = /^osn_[A-Za-z0-9_-]{4,120}$/

function hasUnsafeUrlChar(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x20 || code === 0x7f || value[i] === '<' || value[i] === '>') {
      return true
    }
  }
  return false
}

/** A parsed file reference with optional 1-based start line and inclusive end line. */
export interface PathRef {
  path: string
  line?: number
  endLine?: number
}

/** Parses a path or file URL destination into a validated PathRef, rejecting XSS schemes, `..` traversal, and (when `root` is given) paths outside `root`. */
export function fileHrefToPathRef(
  rawUrl: string,
  root?: string | null,
): PathRef | null {
  const trimmed = rawUrl.trim()
  if (!trimmed || trimmed.length > MAX_URL_CHARS) return null
  if (hasUnsafeUrlChar(trimmed)) return null

  let candidate = trimmed
  const schemeMatch = SCHEME_PREFIX.exec(trimmed)
  if (schemeMatch) {
    const scheme = schemeMatch[1]!.toLowerCase()
    if (scheme !== 'file') return null
    if (!/^file:\/\//i.test(trimmed)) return null
    let rest = trimmed.replace(/^file:\/\/(?:localhost)?/i, '')
    if (!rest.startsWith('/')) return null
    // Separate optional #L... fragment before percent-decoding the path.
    const hashAt = rest.indexOf('#')
    const rawPath = hashAt >= 0 ? rest.slice(0, hashAt) : rest
    const fragment = hashAt >= 0 ? rest.slice(hashAt) : ''
    let decodedPath: string
    try {
      decodedPath = decodeURIComponent(rawPath)
    } catch {
      return null
    }
    if (!decodedPath.startsWith('/') || hasUnsafeUrlChar(decodedPath))
      return null
    rest = `${decodedPath}${fragment}`
    candidate = rest
  } else {
    // Reject protocol-relative URLs (`//example.com/...`) and console session routes (`/sessions?...`).
    if (candidate.startsWith('//') || /^\/sessions(?:[/?#]|$)/i.test(candidate))
      return null
    const hashAt = candidate.indexOf('#')
    const rawPath = hashAt >= 0 ? candidate.slice(0, hashAt) : candidate
    const fragment = hashAt >= 0 ? candidate.slice(hashAt) : ''
    if (rawPath.includes('%')) {
      try {
        const decoded = decodeURIComponent(rawPath)
        if (hasUnsafeUrlChar(decoded)) return null
        candidate = `${decoded}${fragment}`
      } catch {
        return null
      }
    }
  }

  const parsed = pathRef(candidate)
  if (!parsed) return null
  if (root) {
    const resolved = pathInFolder(root, parsed.path)
    if (!resolved.inside) return null
    const trailingSlash = parsed.path.endsWith('/') ? '/' : ''
    return { ...parsed, path: `${resolved.relative}${trailingSlash}` }
  }
  return parsed
}

/** Encodes a validated PathRef into the internal `olivares-file:` link href. */
export function encodeFileLinkHref(ref: PathRef): string {
  const suffix =
    ref.line !== undefined
      ? ref.endLine !== undefined && ref.endLine > ref.line
        ? `#L${ref.line}-L${ref.endLine}`
        : `#L${ref.line}`
      : ''
  return `${FILE_LINK_PREFIX}${encodeURIComponent(ref.path)}${suffix}`
}

/** Decodes an internal `olivares-file:` link href back into a validated PathRef. */
export function decodeFileLinkHref(href: string): PathRef | null {
  if (!href.startsWith(FILE_LINK_PREFIX)) return null
  const body = href.slice(FILE_LINK_PREFIX.length)
  const hashAt = body.indexOf('#')
  const encodedPath = hashAt >= 0 ? body.slice(0, hashAt) : body
  const fragment = hashAt >= 0 ? body.slice(hashAt) : ''
  let path: string
  try {
    path = decodeURIComponent(encodedPath)
  } catch {
    return null
  }
  return pathRef(`${path}${fragment}`)
}

/** Parses a session link href (`/sessions?session=...`, `session://`, `t3-thread://`, `conversation://`, or `osn_...`). */
export function parseSessionLinkHref(
  rawUrl: string,
): { address: string; rawRef: string } | null {
  const trimmed = rawUrl.trim()
  if (!trimmed || trimmed.length > MAX_URL_CHARS || hasUnsafeUrlChar(trimmed))
    return null

  // Direct internal session route: `/sessions?session=...`
  if (trimmed.startsWith('/sessions?')) {
    try {
      const parsed = new URL(trimmed, 'http://olivares.local')
      const session = parsed.searchParams.get('session')?.trim()
      if (session && SESSION_ADDRESS_PREFIX.test(session)) {
        return {
          address: session,
          rawRef: session.slice(session.indexOf(':') + 1),
        }
      }
      if (session && CANONICAL_SESSION_ID.test(session)) {
        return { address: `sess:${session}`, rawRef: session }
      }
    } catch {
      return null
    }
    return null
  }

  // Same-origin or explicit http(s) `/sessions?session=...` URL
  if (/^https?:\/\//i.test(trimmed)) {
    try {
      const parsed = new URL(trimmed)
      if (
        typeof window !== 'undefined' &&
        window.location?.origin &&
        parsed.origin !== window.location.origin
      ) {
        return null
      }
      if (parsed.pathname !== '/sessions') return null
      const session = parsed.searchParams.get('session')?.trim()
      if (session && SESSION_ADDRESS_PREFIX.test(session)) {
        return {
          address: session,
          rawRef: session.slice(session.indexOf(':') + 1),
        }
      }
      if (session && CANONICAL_SESSION_ID.test(session)) {
        return { address: `sess:${session}`, rawRef: session }
      }
    } catch {
      return null
    }
    return null
  }

  // Deep-link schemes: `session://`, `t3-thread://`, `conversation://`
  const custom = /^(?:session|t3-thread|conversation):\/\/([^/?#]+)$/i.exec(
    trimmed,
  )
  if (custom) {
    const ref = custom[1]!.trim()
    if (SESSION_ADDRESS_PREFIX.test(ref)) {
      return { address: ref, rawRef: ref.slice(ref.indexOf(':') + 1) }
    }
    if (CANONICAL_SESSION_ID.test(ref)) {
      return { address: `sess:${ref}`, rawRef: ref }
    }
    if (SAFE_SESSION_REF.test(ref)) {
      return { address: `run:${ref}`, rawRef: ref }
    }
    return null
  }

  if (SESSION_ADDRESS_PREFIX.test(trimmed)) {
    return { address: trimmed, rawRef: trimmed.slice(trimmed.indexOf(':') + 1) }
  }
  if (CANONICAL_SESSION_ID.test(trimmed)) {
    return { address: `sess:${trimmed}`, rawRef: trimmed }
  }
  return null
}

/** Extracts an optional `:line[-end]` or `#Lline[-L?end]` suffix from a link label such as `file.go:530-594`. */
export function extractLineRangeFromLabel(label: string): {
  line?: number
  endLine?: number
} {
  const m = /(?::(\d+)(?:-(\d+))?|#L(\d+)(?:-L?(\d+))?)\s*$/.exec(label.trim())
  if (!m) return {}
  const line = Number(m[1] ?? m[3])
  const rawEnd = m[2] ?? m[4]
  const end = rawEnd ? Number(rawEnd) : undefined
  if (!Number.isFinite(line) || line < 1) return {}
  return end !== undefined && Number.isFinite(end) && end > line
    ? { line, endLine: end }
    : { line }
}

/**
 * Governed link resolver for session conversations:
 * - preserves standard `http(s):` and `mailto:` web/mail links;
 * - resolves validated session links (`/sessions?session=...`, `session://`, `t3-thread://`, `osn_...`);
 * - resolves workspace/file links (`file:///...`, `/abs/path`, or relative workspace paths when `root` is known)
 *   into safe `olivares-file:` destinations while strictly rejecting XSS schemes and `..` traversal.
 */
export function createConversationHrefResolver(
  root?: string | null,
): HrefResolver {
  return (url: string): string | null => {
    const web = safeHref(url)
    if (web) return web
    const session = parseSessionLinkHref(url)
    if (session)
      return `/sessions?session=${encodeURIComponent(session.address)}`
    if (!root) return null
    const file = fileHrefToPathRef(url, root)
    if (!file) return null
    return encodeFileLinkHref(file)
  }
}

interface Hit {
  nodes: Inline[]
  end: number
}

function codeSpan(text: string, at: number): Hit | null {
  let run = 1
  while (text[at + run] === '`') run++
  const mark = '`'.repeat(run)
  let from = at + run
  for (;;) {
    const close = text.indexOf(mark, from)
    if (close < 0) return null
    if (text[close + run] === '`') {
      // a longer run of backticks is not this span's closer
      from = close + run
      while (text[from] === '`') from++
      continue
    }
    let body = text.slice(at + run, close).replace(/\n/g, ' ')
    if (
      body.length > 2 &&
      body.trim() &&
      body.startsWith(' ') &&
      body.endsWith(' ')
    )
      body = body.slice(1, -1)
    return { nodes: [{ kind: 'code', text: body }], end: close + run }
  }
}

function emphasis(
  text: string,
  at: number,
  depth: number,
  inLink: boolean,
  dead: Set<string>,
  resolveHref: HrefResolver,
): Hit | null {
  const ch = text[at]!
  const double = text[at + 1] === ch
  const mark = double ? ch + ch : ch
  const open = at + mark.length
  // a mark that found no closer once finds none after it: no rescan of the rest per opener
  if (dead.has(mark)) return null
  const next = text[open]
  const prev = text[at - 1]
  // an opener hugs the word that follows it; "2 * 3" and "*.go *.ts" are not emphasis
  if (isSpace(next) || next === ch) return null
  if (isPunct(next) && !isSpace(prev) && !isPunct(prev)) return null
  // snake_case is a name, not emphasis
  if (ch === '_' && at > 0 && WORD.test(prev!)) return null
  for (let from = open; ;) {
    const close = text.indexOf(mark, from)
    if (close < 0) {
      dead.add(mark)
      return null
    }
    from = close + 1
    if (!double) {
      // a single mark never closes on half of a double one: skip the whole run
      let n = 1
      while (text[close + n] === ch) n++
      if (n > 1) {
        from = close + n
        continue
      }
    }
    if (close === open) continue
    // a closer hugs the word before it
    const before = text[close - 1]
    const after = text[close + mark.length]
    if (isSpace(before)) continue
    if (isPunct(before) && !isSpace(after) && !isPunct(after)) continue
    if (ch === '_' && after !== undefined && WORD.test(after)) continue
    return {
      nodes: [
        {
          kind: double ? 'strong' : 'em',
          children: parseInline(
            text.slice(open, close),
            depth + 1,
            inLink,
            resolveHref,
          ),
        },
      ],
      end: close + mark.length,
    }
  }
}

/** The index of the `]` that closes the `[` at `open`, or -1. */
function closingBracket(text: string, open: number): number {
  let depth = 0
  const end = Math.min(text.length, open + MAX_LABEL_CHARS)
  for (let i = open; i < end; i++) {
    const ch = text[i]
    if (ch === '\\') i++
    else if (ch === '[') depth++
    else if (ch === ']' && --depth === 0) return i
  }
  return -1
}

/** `(url "title")` after a link label: the url and where the link ends, or null. */
function destination(
  text: string,
  from: number,
): { url: string; end: number } | null {
  let k = from
  while (text[k] === ' ') k++
  let url: string
  if (text[k] === '<') {
    const gt = text.indexOf('>', k)
    if (gt < 0) return null
    url = text.slice(k + 1, gt)
    k = gt + 1
  } else {
    const start = k
    let depth = 0
    while (k < text.length && k - start < MAX_URL_CHARS && !isSpace(text[k])) {
      if (text[k] === '(') depth++
      else if (text[k] === ')' && depth-- === 0) break
      k++
    }
    url = text.slice(start, k)
  }
  while (k < text.length && isSpace(text[k])) k++
  const quote = text[k]
  if (quote === '"' || quote === "'") {
    const q = text.indexOf(quote, k + 1)
    if (q < 0) return null
    k = q + 1
    while (k < text.length && isSpace(text[k])) k++
  }
  return text[k] === ')' ? { url, end: k + 1 } : null
}

/** The words of inline nodes, without their styling. */
function wordsOf(nodes: Inline[]): string {
  return nodes
    .map((n) =>
      typeof n === 'string'
        ? n
        : n.kind === 'code'
          ? n.text
          : wordsOf(n.children),
    )
    .join('')
}

const hostOf = (href: string) => {
  try {
    return new URL(href).hostname
  } catch {
    return ''
  }
}

/**
 * A label that reads as an address must not hide where the link goes: when it names a
 * different host than the link does, the real host is added in the words. The destination is
 * also the link's title, but a keyboard or a finger never sees a title.
 */
function showRealHost(children: Inline[], href: string): Inline[] {
  const label = wordsOf(children).trim()
  const named = /^(?:https?:\/\/|www\.)([^\s/?#:]+)/i.exec(label)?.[1]
  if (!named) return children
  const host = hostOf(href)
  const bare = (h: string) => h.toLowerCase().replace(/^www\./, '')
  return host && bare(host) !== bare(named)
    ? [...children, ` (${host})`]
    : children
}

function link(
  text: string,
  at: number,
  depth: number,
  inLink: boolean,
  resolveHref: HrefResolver,
): Hit | null {
  const open = text[at] === '!' ? at + 1 : at
  const labelEnd = closingBracket(text, open)
  if (labelEnd < 0 || text[labelEnd + 1] !== '(') return null
  const dest = destination(text, labelEnd + 2)
  if (!dest) return null
  const children = parseInline(
    text.slice(open + 1, labelEnd),
    depth + 1,
    true,
    resolveHref,
  )
  const href = resolveHref(dest.url)
  // A link inside a link label is one anchor, with its address kept in the words; an
  // address that is not a web or mail one stays in the text as written, never dropped.
  if (inLink) return { nodes: [...children, ` (${dest.url})`], end: dest.end }
  if (!href) return { nodes: [text.slice(at, dest.end)], end: dest.end }
  return {
    nodes: [
      {
        kind: 'link',
        href,
        children: children.length ? showRealHost(children, href) : [href],
      },
    ],
    end: dest.end,
  }
}

export function parseInline(
  text: string,
  depth = 0,
  inLink = false,
  resolveHref: HrefResolver = safeHref,
): Inline[] {
  if (depth > MAX_DEPTH || text.length > MAX_INLINE_CHARS) return [text]
  const out: Inline[] = []
  const dead = new Set<string>()
  let plain = ''
  const flush = () => {
    if (plain) out.push(plain)
    plain = ''
  }
  for (let at = 0; at < text.length;) {
    const ch = text[at]!
    const next = text[at + 1]
    if (ch === '\\' && next !== undefined && ESCAPABLE.includes(next)) {
      plain += next
      at += 2
      continue
    }
    let hit: Hit | null = null
    if (ch === '`') hit = codeSpan(text, at)
    else if (ch === '*' || ch === '_')
      hit = emphasis(text, at, depth, inLink, dead, resolveHref)
    else if (ch === '[' || (ch === '!' && next === '['))
      hit = link(text, at, depth, inLink, resolveHref)
    else if (ch === '<' && !inLink) {
      AUTOLINK.lastIndex = at
      const m = AUTOLINK.exec(text)
      const href = m ? safeHref(m[1]!) : null
      if (m && href)
        hit = {
          nodes: [{ kind: 'link', href, children: [href] }],
          end: at + m[0].length,
        }
    }
    if (hit) {
      flush()
      out.push(...hit.nodes)
      at = hit.end
      continue
    }
    if (ch === '`') {
      // an unclosed run is the characters themselves, all of them
      let n = 1
      while (text[at + n] === '`') n++
      plain += text.slice(at, at + n)
      at += n
      continue
    }
    plain += ch
    at++
  }
  flush()
  return out
}

function tableCells(line: string): string[] {
  const body = line.trim().replace(/^\|/, '')
  const cells: string[] = []
  let cell = ''
  for (let i = 0; i < body.length; i++) {
    if (body[i] === '\\' && body[i + 1] === '|') {
      cell += '|'
      i++
    } else if (body[i] === '|') {
      cells.push(cell.trim())
      cell = ''
    } else cell += body[i]
  }
  // text after the last pipe is a cell; the empty tail of a closing pipe is not
  if (cell.trim()) cells.push(cell.trim())
  return cells
}

const isTableRule = (line: string | undefined, width: number) => {
  if (line === undefined || !line.includes('-')) return false
  const cells = tableCells(line)
  return cells.length === width && cells.every((c) => /^:?-+:?$/.test(c))
}

/** The marker, optional language, and optional title of a line that opens a fence, else null. */
function fenceOf(
  line: string,
): { mark: string; lang?: string; title?: string } | null {
  const m = FENCE.exec(line)
  if (!m) return null
  const mark = m[1]!
  const lang = m[2]!
  const rest = m[3]!.trimEnd()
  if (rest) {
    if (!lang || !/^[ \t]/.test(rest)) return null
    if (rest.includes(mark[0]!)) return null
  }
  const titleMatch = rest ? FENCE_TITLE.exec(rest) : null
  const title = titleMatch?.[1] ?? titleMatch?.[2] ?? titleMatch?.[3]
  return {
    mark,
    ...(lang ? { lang } : {}),
    ...(title ? { title } : {}),
  }
}

function startsBlock(line: string): boolean {
  if (fenceOf(line) || HEADING.test(line) || RULE.test(line)) return true
  if (QUOTE.test(line)) return true
  const item = ITEM.exec(line)
  // only a list that starts at 1 may interrupt a paragraph: "in\n2019. it" is prose
  return item !== null && (!/\d/.test(item[2]!) || parseInt(item[2]!, 10) === 1)
}

function closesFence(line: string, mark: string): boolean {
  const t = line.trim()
  return t.length >= mark.length && t === mark[0]!.repeat(t.length)
}

/** The heading's words, without the optional closing `###` of "## Title ##". */
function headingText(raw: string): string {
  const text = raw.trimEnd()
  // walk back over the closing run: a `/#+$/` search restarts at every `#` of a long run
  let end = text.length
  while (end > 0 && text[end - 1] === '#') end--
  if (end < text.length && /\s/.test(text[end - 1] ?? '')) {
    return text.slice(0, end).trimEnd()
  }
  return text
}

function parseList(
  raw: string[],
  lines: string[],
  start: number,
  depth: number,
  resolveHref: HrefResolver,
): { block: Block; end: number } {
  const first = ITEM.exec(lines[start]!)!
  const base = first[1]!.length
  const ordered = /\d/.test(first[2]!)
  const items: Block[][] = []
  let i = start
  for (;;) {
    // a blank line between two items of one list does not end it
    let j = i
    while (j < lines.length && !lines[j]!.trim()) j++
    const m = j < lines.length ? ITEM.exec(lines[j]!) : null
    if (!m || m[1]!.length !== base || /\d/.test(m[2]!) !== ordered) break
    i = j + 1
    const content = [m[3]!]
    const contentIndent = base + m[2]!.length + 1
    while (i < lines.length) {
      const line = lines[i]!
      if (!line.trim()) {
        // the whole run of blank lines at once: one scan, however long the run
        let k = i + 1
        while (k < lines.length && !lines[k]!.trim()) k++
        if (k >= lines.length || indentOf(lines[k]!) <= base) break
        for (; i < k; i++) content.push('')
        continue
      }
      const indent = indentOf(line)
      if (indent <= base) break
      content.push(dropIndent(raw[i]!, contentIndent))
      i++
    }
    items.push(parseBlocks(content, depth + 1, resolveHref))
  }
  return {
    block: {
      kind: 'list',
      ordered,
      start: ordered ? parseInt(first[2]!, 10) : 1,
      items,
    },
    end: i,
  }
}

/** `raw` lines as written; a fence body keeps them, everything else reads them spaced. */
function parseBlocks(
  raw: string[],
  depth: number,
  resolveHref: HrefResolver,
): Block[] {
  const lines = raw.map(spaced)
  if (depth > MAX_DEPTH)
    return [{ kind: 'paragraph', inline: [lines.join('\n')] }]
  const blocks: Block[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]!
    if (!line.trim()) {
      i++
      continue
    }
    const fence = fenceOf(line)
    if (fence) {
      const body: string[] = []
      i++
      while (i < lines.length && !closesFence(lines[i]!, fence.mark))
        body.push(raw[i++]!)
      i++ // the closing fence; a block still streaming runs to the end
      // The fence's language, when it names one: a shell block can run in a terminal.
      const lang = fence.lang
      blocks.push({
        kind: 'code',
        text: body.join('\n'),
        ...(lang ? { lang: lang.toLowerCase() } : {}),
        ...(fence.title ? { title: fence.title } : {}),
      })
      continue
    }
    const heading = HEADING.exec(line)
    if (heading) {
      blocks.push({
        kind: 'heading',
        level: heading[1]!.length,
        inline: parseInline(headingText(heading[2]!), 0, false, resolveHref),
      })
      i++
      continue
    }
    if (RULE.test(line)) {
      blocks.push({ kind: 'rule' })
      i++
      continue
    }
    if (QUOTE.test(line)) {
      const inner: string[] = []
      while (i < lines.length && QUOTE.test(lines[i]!))
        inner.push(lines[i++]!.replace(QUOTE, ''))
      blocks.push({
        kind: 'quote',
        blocks: parseBlocks(inner, depth + 1, resolveHref),
      })
      continue
    }
    if (ITEM.test(line)) {
      const list = parseList(raw, lines, i, depth, resolveHref)
      blocks.push(list.block)
      i = list.end
      continue
    }
    const head = line.includes('|') ? tableCells(line) : []
    if (head.length > 0 && isTableRule(lines[i + 1], head.length)) {
      // Rows keep the cells they have: a short row stays short and a wide one is not cut,
      // so a row costs what its line costs and nothing it said is dropped.
      const rows: Inline[][][] = []
      i += 2
      while (i < lines.length && lines[i]!.trim() && lines[i]!.includes('|'))
        rows.push(
          tableCells(lines[i++]!).map((c) =>
            parseInline(c, 0, false, resolveHref),
          ),
        )
      blocks.push({
        kind: 'table',
        head: head.map((c) => parseInline(c, 0, false, resolveHref)),
        rows,
      })
      continue
    }
    // The lines join as CommonMark joins them: a soft break is a space; a line that ends
    // in two spaces or a backslash breaks (the painter shows that newline). A log keeps
    // its lines in a fence.
    const text: string[] = [line]
    i++
    while (
      i < lines.length &&
      lines[i]!.trim() &&
      !startsBlock(lines[i]!) &&
      !(
        lines[i]!.includes('|') &&
        isTableRule(lines[i + 1], tableCells(lines[i]!).length)
      )
    )
      text.push(lines[i++]!)
    blocks.push({
      kind: 'paragraph',
      inline: parseInline(joinLines(text), 0, false, resolveHref),
    })
  }
  return blocks
}

/** The reply as blocks, ready to paint; never produces markup. */
export function parseMarkdown(
  text: string,
  resolveHref: HrefResolver = safeHref,
): Block[] {
  return parseBlocks(text.replace(/\r\n?/g, '\n').split('\n'), 0, resolveHref)
}

/** A reply as the person reads it, for a copy: no markers, a list item keeps
 * its bullet or number, a code block its text exactly, a link its address. */
export function plainText(blocks: readonly Block[], gap = '\n\n'): string {
  const inline = (nodes: readonly Inline[]): string =>
    nodes
      .map((node) => {
        if (typeof node === 'string') return node
        if (node.kind === 'code') return node.text
        if (node.kind !== 'link') return inline(node.children)
        // the real host `showRealHost` added gives way to the whole address
        const shown = node.children
        const label = inline(
          shown.at(-1) === ` (${hostOf(node.href)})`
            ? shown.slice(0, -1)
            : shown,
        )
        const fileRef = decodeFileLinkHref(node.href)
        if (fileRef) {
          const linePart =
            fileRef.line !== undefined
              ? fileRef.endLine !== undefined
                ? `:${fileRef.line}-${fileRef.endLine}`
                : `:${fileRef.line}`
              : ''
          const full = `${fileRef.path}${linePart}`
          return label === full ? label : `${label} (${full})`
        }
        return label === node.href || `mailto:${label}` === node.href
          ? label
          : `${label} (${node.href})`
      })
      .join('')
  const block = (b: Block): string => {
    switch (b.kind) {
      case 'paragraph':
      case 'heading':
        return inline(b.inline)
      case 'code':
        return b.text
      case 'quote':
        return plainText(b.blocks)
      case 'list':
        return b.items
          .map((item, i) => {
            const mark = b.ordered ? `${b.start + i}.` : '-'
            return `${mark} ${plainText(item, '\n').replace(/\n/g, '\n  ')}`
          })
          .join('\n')
      case 'table':
        return [b.head, ...b.rows]
          .map((row) => row.map(inline).join('\t'))
          .join('\n')
      case 'rule':
        return ''
    }
  }
  return blocks
    .map(block)
    .filter((text) => text !== '')
    .join(gap)
}

/** A path with an optional :line[-end] or #Lline[-L?end], slash-separated names with no spaces
 * (a home path, ~/…, names no folder the engine knows, so it stays code); a lone name needs
 * an extension ("README.md"), so a word or a version ("make", "v1.2.3") is not one. */
const PATH =
  /^(\/?[\w.@+-]+(?:\/[\w.@+-]+)*\/?)(?::(\d+)(?:-(\d+))?|#L(\d+)(?:-L?(\d+))?)?$/
const EXTENSION = /\.[A-Za-z][A-Za-z0-9]{0,7}$/

export function pathRef(text: string): PathRef | null {
  const match = PATH.exec(text)
  if (!match) return null
  const path = match[1]!
  if (TRAVERSAL_SEGMENT.test(path)) return null
  if (!path.includes('/') && !EXTENSION.test(path)) return null
  const rawStart = match[2] ?? match[4]
  const rawEnd = match[3] ?? match[5]
  if (!rawStart) return { path }
  const line = Number(rawStart)
  if (!Number.isFinite(line) || line < 1) return null
  if (rawEnd) {
    const endLine = Number(rawEnd)
    if (Number.isFinite(endLine) && endLine > line) {
      return { path, line, endLine }
    }
  }
  return { path, line }
}

/** Splits a plain text segment into literal strings and bare canonical session ids (`osn_...`). */
const BARE_SESSION_RE =
  /(?<![A-Za-z0-9_:/.-])(osn_[A-Za-z0-9_-]{4,120})(?![A-Za-z0-9_-])/g

export function splitBareSessionRefs(
  text: string,
): Array<{ kind: 'text'; value: string } | { kind: 'session'; ref: string }> {
  const out: Array<
    { kind: 'text'; value: string } | { kind: 'session'; ref: string }
  > = []
  let cursor = 0
  for (const match of text.matchAll(BARE_SESSION_RE)) {
    const at = match.index ?? 0
    if (at > cursor) out.push({ kind: 'text', value: text.slice(cursor, at) })
    out.push({ kind: 'session', ref: match[1]! })
    cursor = at + match[0].length
  }
  if (cursor < text.length)
    out.push({ kind: 'text', value: text.slice(cursor) })
  return out
}

/** A path read against the session's folder: whole, and relative to it when it is inside. */
export function pathInFolder(root: string, path: string) {
  const base = root.replace(/\/+$/, '')
  const bare = path.replace(/\/+$/, '')
  const full = bare.startsWith('/')
    ? bare
    : `${base}/${bare.replace(/^\.\//, '')}`
  const inside = full.startsWith(`${base}/`)
  return {
    base,
    bare,
    full,
    inside,
    relative: inside ? full.slice(base.length + 1) : full,
  }
}
