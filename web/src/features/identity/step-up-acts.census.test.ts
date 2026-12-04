// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// EVERY STEP-UP NAMES THE ACT IT CONFIRMS. A person asked for the server's extra check
// reads «<the act> needs …». Real use met «Managing connectors needs …» on People ›
// Invite, and «This action» wherever a demand named nothing. Each place in this console
// that can ask for the step-up names one act of STEP_UP_ACTS, and each act has its words
// in every language.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { STEP_UP_ACTS } from '@/stores/step-up'

const SRC = resolve(__dirname, '../..')
const LOCALES = [
  'en',
  'de',
  'es',
  'fr',
  'it',
  'ja',
  'ko',
  'pt',
  'ru',
  'uk',
  'zh',
]

function files(dir: string, out: string[] = []): string[] {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) files(p, out)
    else if (/\.tsx?$/.test(n) && !n.includes('.test.') && !n.endsWith('.d.ts'))
      out.push(p)
  }
  return out
}

/** Source without comments: prose about a demand is not a demand. */
function code(text: string): string {
  return text
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/^\s*\/\/.*$/gm, '')
    .replace(/\s\/\/\s.*$/gm, '')
}

const SOURCES = files(SRC).map(
  (p) => [relative(SRC, p), code(readFileSync(p, 'utf8'))] as const,
)
const KNOWN = new Set<string>(STEP_UP_ACTS)

/** The body of the call that starts at `at`: up to its balanced closing parenthesis. */
function callAt(src: string, at: number): string {
  const open = src.indexOf('(', at)
  let depth = 0
  for (let i = open; i < src.length; i++) {
    if (src[i] === '(') depth++
    else if (src[i] === ')' && --depth === 0) return src.slice(open, i + 1)
  }
  return src.slice(open)
}

/** Every place a demand is made, with the act it names ('' when it names none). */
function demands(): { file: string; kind: string; act: string }[] {
  const out: { file: string; kind: string; act: string }[] = []
  for (const [file, src] of SOURCES) {
    if (
      file === 'lib/hooks/use-privileged-mutation.ts' ||
      file === 'stores/step-up.ts'
    )
      continue
    for (const m of src.matchAll(
      /<(RequireAssurance|StepUpRequiredState)\b([^>]*)>/g,
    )) {
      const act = /\baction="(\w+)"/.exec(m[2]!)?.[1] ?? ''
      out.push({ file, kind: m[1]!, act })
    }
    for (const m of src.matchAll(/\busePrivilegedMutation\b(?=\s*[<(])/g)) {
      const call = callAt(src, m.index!)
      const act = /\bstepUpAction:\s*'(\w+)'/.exec(call)?.[1] ?? ''
      out.push({ file, kind: 'usePrivilegedMutation', act })
    }
    for (const m of src.matchAll(
      /\buseFailedActionReporter\(\s*(?:'(\w+)')?/g,
    )) {
      out.push({ file, kind: 'useFailedActionReporter', act: m[1] ?? '' })
    }
    for (const m of src.matchAll(
      /useStepUpStore\.getState\(\)\.require\(\{([\s\S]*?)\}\)/g,
    )) {
      const act = /\baction:\s*'(\w+)'/.exec(m[1]!)?.[1] ?? ''
      out.push({ file, kind: 'require', act })
    }
  }
  return out
}

describe('the acts the step-up names', () => {
  it('finds the demands it guards (the census reads real call sites)', () => {
    const kinds = new Set(demands().map((d) => d.kind))
    expect([...kinds].sort()).toEqual([
      'RequireAssurance',
      'StepUpRequiredState',
      'require',
      'useFailedActionReporter',
      'usePrivilegedMutation',
    ])
  })

  it('names one known act at every place that can ask for the step-up', () => {
    const unnamed = demands()
      .filter((d) => !KNOWN.has(d.act))
      .map((d) => `${d.file}: ${d.kind} ${d.act || '(no act)'}`)
    expect(unnamed).toEqual([])
  })

  it('has the words of every act in every language', () => {
    const missing: string[] = []
    for (const locale of LOCALES) {
      const actions = JSON.parse(
        readFileSync(
          join(SRC, `features/identity/i18n/${locale}.json`),
          'utf8',
        ),
      ).assurance.actions as Record<string, string>
      for (const act of STEP_UP_ACTS)
        if (!actions[act]?.trim()) missing.push(`${locale}: ${act}`)
    }
    expect(missing).toEqual([])
  })
})
