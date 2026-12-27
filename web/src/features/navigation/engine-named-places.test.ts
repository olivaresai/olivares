// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// EVERY CONSOLE PLACE THE ENGINE NAMES EXISTS. A refusal, a remedy or a CLI line that sends a
// person to «Settings › Sign-in» must name a page the console opens, by the labels it shows
// there. This reads every string literal of the engine's Go sources, finds each path written
// with › or >, and requires it to be one of PLACES below; each place is checked against the
// console itself: its route resolves to a page, the page is the one its first steps name, and
// every step is the console's English label for its key. A path the engine invents, or one the
// console renames, fails here and names the file and line.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { SETTINGS_SECTIONS } from '@/features/settings/sections'
import { resolveLocation } from './model'

const ROOT = resolve(__dirname, '../../../..')
const WEB_SRC = resolve(__dirname, '../..')

/** One step of a path: an i18n key (`ns:dotted.key`), or a name the console draws from the
 * engine, with the engine source line that declares it. */
type Step = string | { text: string; file: string; fact: string }

interface Place {
  /** The path as the engine writes it; › and > are the same separator. */
  crumb: string
  /** Where the place opens: a console URL. */
  path: string
  steps: Step[]
}

const SETTINGS = 'nav:items.settings'
const settings = (section: string, ...more: Step[]): Omit<Place, 'crumb'> => ({
  path: `/settings?section=${section}`,
  steps: [SETTINGS, `settings:nav.${section}`, ...more],
})

/** The AI tools page heads each tool with the name the engine's tool list gives it. */
const OLLAMA: Step = {
  text: 'Ollama',
  file: 'core/driverfacts/facts.go',
  fact: '{Key: "ollama", Name: "Ollama",',
}

/** The console places the engine may name. A new one is added here with its route and keys. */
const PLACES: Place[] = [
  { crumb: 'Settings › Server address', ...settings('serverAddress') },
  {
    crumb: 'Settings › Server address › Certificate',
    ...settings('serverAddress', 'serverTrust:certificate.title'),
  },
  { crumb: 'Settings › Sign-in', ...settings('signIn') },
  {
    crumb: 'Settings › Sign-in › Extra check for administrative actions',
    ...settings('signIn', 'identity:stepUpPolicy.title'),
  },
  { crumb: 'Settings › Notifications', ...settings('notifications') },
  { crumb: 'Settings › Modules', ...settings('modules') },
  { crumb: 'Settings › Edition', ...settings('edition') },
  {
    crumb: 'AI › Providers',
    path: '/providers',
    steps: ['nav:areas.ai.label', 'nav:items.providers'],
  },
  {
    crumb: 'AI tools › Ollama',
    path: '/agent-tools',
    steps: ['nav:items.agent-tools', OLLAMA],
  },
  {
    crumb: 'AI tools › Ollama › Start',
    path: '/agent-tools',
    steps: ['nav:items.agent-tools', OLLAMA, 'agentTools:ollama.start'],
  },
  {
    crumb: 'People › Invite a person',
    path: '/identity?action=invite',
    steps: ['nav:items.identity', 'console:onboard.title'],
  },
  {
    crumb: 'Administration › Secrets',
    path: '/console?tab=secrets',
    steps: ['nav:items.console', 'console:tabs.secrets'],
  },
  {
    crumb: 'Administration › Source bindings › Relaxation review queue',
    path: '/console?tab=bindings',
    steps: [
      'nav:items.console',
      'console:tabs.bindings',
      'console:bindings.posture.title',
    ],
  },
]

/** Paths in engine strings that are not console places, each with its reason. */
const NOT_CONSOLE: ReadonlyArray<{ file: string; crumb: string; why: string }> =
  [
    {
      file: 'cmd/olivares/cmd_ui_security.go',
      crumb: 'Security › Approvals',
      why: 'a panel heading of the terminal UI (olivares ui)',
    },
    {
      file: 'cmd/olivares/cmd_ui_security.go',
      crumb: 'Security › Audit ledger',
      why: 'a panel heading of the terminal UI (olivares ui)',
    },
    {
      file: 'cmd/olivares/cmd_ui_security.go',
      crumb: 'Security › Kill switch',
      why: 'a panel heading of the terminal UI (olivares ui)',
    },
    {
      file: 'connectors/cowork/governance.go',
      crumb: 'Organization settings › Usage',
      why: "a place in the vendor's own console",
    },
  ]

const norm = (s: string) => s.replace(/ > /g, ' › ')

// --- the console's English labels, read from the locale files ---------------------------

function camel(dir: string): string {
  return dir.replace(/-([a-z])/g, (_, c: string) => c.toUpperCase())
}

function localeFile(ns: string): string | null {
  const core = join(WEB_SRC, 'lib/i18n/locales/en', `${ns}.json`)
  if (existsSync(core)) return core
  for (const dir of readdirSync(join(WEB_SRC, 'features'))) {
    if (camel(dir) !== ns) continue
    const f = join(WEB_SRC, 'features', dir, 'i18n/en.json')
    if (existsSync(f)) return f
  }
  return null
}

function label(key: string): string | undefined {
  const [ns, path] = key.split(':') as [string, string]
  const file = localeFile(ns)
  if (!file) return undefined
  let node: unknown = JSON.parse(readFileSync(file, 'utf8'))
  for (const part of path.split('.')) {
    if (node === null || typeof node !== 'object') return undefined
    node = (node as Record<string, unknown>)[part]
  }
  return typeof node === 'string' ? node : undefined
}

const stepText = (s: Step) => (typeof s === 'string' ? label(s) : s.text)

// --- the paths the engine names -------------------------------------------------------------

function goFiles(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) {
      if (name !== 'testdata' && name !== 'node_modules') goFiles(p, out)
    } else if (name.endsWith('.go') && !name.endsWith('_test.go')) {
      out.push(p)
    }
  }
  return out
}

// Every English label of the console: the step texts a path may end on.
function allLabels(): Set<string> {
  const out = new Set<string>()
  const add = (node: unknown) => {
    if (typeof node === 'string') out.add(node)
    else if (node && typeof node === 'object') Object.values(node).forEach(add)
  }
  const read = (f: string) => add(JSON.parse(readFileSync(f, 'utf8')))
  const core = join(WEB_SRC, 'lib/i18n/locales/en')
  for (const f of readdirSync(core))
    if (f.endsWith('.json')) read(join(core, f))
  for (const dir of readdirSync(join(WEB_SRC, 'features'))) {
    const i18n = join(WEB_SRC, 'features', dir, 'i18n')
    if (existsSync(join(i18n, 'en.json'))) read(join(i18n, 'en.json'))
    if (existsSync(join(i18n, 'en')))
      for (const f of readdirSync(join(i18n, 'en')))
        if (f.endsWith('.json')) read(join(i18n, 'en', f))
  }
  for (const p of PLACES)
    for (const st of p.steps) if (typeof st !== 'string') out.add(st.text)
  return out
}

/** The string literals of a Go source, interpreted and raw, never inside a comment. */
function goLiterals(src: string): Array<{ text: string; index: number }> {
  const out: Array<{ text: string; index: number }> = []
  let i = 0
  while (i < src.length) {
    const c = src[i]!
    if (c === '/' && src[i + 1] === '/') {
      i = src.indexOf('\n', i)
      if (i === -1) break
    } else if (c === '/' && src[i + 1] === '*') {
      i = src.indexOf('*/', i + 2)
      if (i === -1) break
      i += 2
    } else if (c === "'") {
      // A rune: skip it, escapes included, so a quote inside does not open a string.
      i++
      while (i < src.length && src[i] !== "'") i += src[i] === '\\' ? 2 : 1
      i++
    } else if (c === '"' || c === '`') {
      const start = i++
      while (i < src.length && src[i] !== c) {
        if (c === '"' && src[i] === '\\') i++
        if (c === '"' && src[i] === '\n') break
        i++
      }
      out.push({ text: src.slice(start, i + 1), index: start })
      i++
    } else {
      i++
    }
  }
  return out
}
// A separator between two steps; a step after it starts with a capitalized word or «AI».
const SEPARATOR = / › (?=(?:[A-Z][a-z]+|AI)(?![A-Za-z]))/g
// What ends a step inside a sentence.
const STOP = /[.;:,()"`!?]/

interface Named {
  at: string
  file: string
  text: string
}

/** Each path an engine literal names, as the steps it writes. */
function namedPlaces(): Named[] {
  const labels = allLabels()
  const firsts = new Set(
    [...PLACES, ...NOT_CONSOLE].map((p) => p.crumb.split(' › ')[0]!),
  )
  const out: Named[] = []
  for (const top of ['core', 'modules', 'cmd', 'connectors', 'sdk']) {
    const dir = join(ROOT, top)
    if (!existsSync(dir)) continue
    for (const file of goFiles(dir)) {
      const src = readFileSync(file, 'utf8')
      const rel = relative(ROOT, file)
      for (const lit of goLiterals(src)) {
        const s = norm(lit.text)
        const seps = [...s.matchAll(SEPARATOR)].map((m) => m.index!)
        let i = 0
        while (i < seps.length) {
          // The first step: the shortest run of words before the separator that starts a known
          // path; otherwise the capitalized words there.
          const words = s.slice(0, seps[i]).split(/[\s("'`]+/)
          let first = ''
          for (let n = 1; n <= Math.min(4, words.length); n++) {
            const candidate = words.slice(-n).join(' ')
            if (firsts.has(candidate)) {
              first = candidate
              break
            }
          }
          if (!first) {
            const tail = words.slice(-3)
            const at = tail.findIndex((w) => /^(?:[A-Z][a-z]|AI$)/.test(w))
            if (at === -1) {
              i++
              continue
            }
            first = tail.slice(at).join(' ')
          }
          const steps = [first]
          // The middle steps: the text between two separators with nothing that ends a step.
          let j = i
          while (
            j + 1 < seps.length &&
            !STOP.test(s.slice(seps[j]! + 3, seps[j + 1]))
          ) {
            steps.push(s.slice(seps[j]! + 3, seps[j + 1]).trim())
            j++
          }
          // The last step: the longest run of its words that is a label of the console.
          const after = s
            .slice(seps[j]! + 3)
            .split(STOP)[0]!
            .trim()
            .split(/\s+/)
          let last = ''
          for (let n = after.length; n >= 1; n--) {
            const candidate = after.slice(0, n).join(' ')
            if (labels.has(candidate)) {
              last = candidate
              break
            }
          }
          steps.push(last || after.join(' '))
          const line = src.slice(0, lit.index).split('\n').length
          out.push({ at: `${rel}:${line}`, file: rel, text: steps.join(' › ') })
          i = j + 1
        }
      }
    }
  }
  return out
}

describe('the console places the engine names', () => {
  const named = namedPlaces()

  it('finds the paths the engine writes', () => {
    expect(named.length).toBeGreaterThan(10)
  })

  it('names only places the console has', () => {
    const crumbs = new Set(PLACES.map((p) => p.crumb))
    const unknown = named.filter(
      (n) =>
        !crumbs.has(n.text) &&
        !NOT_CONSOLE.some((x) => x.file === n.file && x.crumb === n.text),
    )
    expect(
      unknown.map((n) => `${n.at}: «${n.text}»`),
      'an engine string names a console path the console does not have (or PLACES lacks)',
    ).toEqual([])
  })

  it('keeps no exemption that no longer matches a string', () => {
    // A file a lower edition withholds is not there to hold its string.
    const stale = NOT_CONSOLE.filter(
      (x) =>
        existsSync(join(ROOT, x.file)) &&
        !named.some((n) => n.file === x.file && n.text === x.crumb),
    )
    expect(stale.map((x) => `${x.file}: «${x.crumb}»`)).toEqual([])
  })

  it.each(PLACES)(
    '$crumb opens a page of the console by its own labels',
    (place) => {
      for (const st of place.steps)
        if (typeof st !== 'string')
          expect(readFileSync(join(ROOT, st.file), 'utf8'), st.file).toContain(
            st.fact,
          )
      const texts = place.steps.map(stepText)
      expect(texts.join(' › '), `the labels of ${place.path}`).toBe(place.crumb)
      const url = new URL(place.path, 'https://console.invalid')
      const loc = resolveLocation(url.pathname)
      expect(loc.kind, `${url.pathname} resolves to a page`).not.toBe('unknown')
      const keys = place.steps.filter((s): s is string => typeof s === 'string')
      if (loc.kind === 'settings') {
        const section = url.searchParams.get('section')
        expect(SETTINGS_SECTIONS.map((s) => s.id as string)).toContain(section)
        expect(keys.slice(0, 2)).toEqual([SETTINGS, `settings:nav.${section}`])
      } else if (loc.kind === 'view') {
        // The page is the one its steps name: its own label, after its area's when given.
        expect(keys).toContain(`nav:items.${loc.view.id}`)
        if (keys[0]!.startsWith('nav:areas.')) {
          expect(keys[0]).toBe(`nav:areas.${loc.area?.id}.label`)
        }
      }
    },
  )
})
