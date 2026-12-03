// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const WEB = join(__dirname, '..')
const SPEC = 'e2e/session-reload-speed.spec.ts'
const spec = readFileSync(join(WEB, SPEC), 'utf8')
const ROOT = join(WEB, '..')
const runner = readFileSync(join(ROOT, 'scripts/web-e2e-demo.sh'), 'utf8')
// The two workflows that run a browser against a built engine on a pull request: console-first-use
// (the development repository) and pr-ci's pr-web job (the public one).
const WORKFLOWS = [
  '.github/workflows/console-first-use.yml',
  '.github/workflows/pr-ci.yml',
]

// AREA 4949 ROW 3, «reload returns fast»: kept at 914 ms (measured). Time to a composer you can type in is
// a browser measure; a unit test holds that the measure exists, takes its budget from our own time, and that
// the seeded-engine leg of the demo runner and the workflows CI runs start it.
describe('the reload budget', () => {
  it('times a reload to a composer that can be typed in, against our own time', () => {
    expect(spec).toContain('page.reload()')
    expect(spec).toContain('launcher-input')
    expect(spec).toContain('toBeEnabled')
  })

  // Bare /sessions is the session list (DEFAULT_PANE = 'rail'); the composer belongs to an open
  // session. The spec must open a session from the list before waiting on the composer and reloading.
  it('opens a session from the /sessions list before waiting for the composer and reloading', () => {
    const goto = spec.indexOf("page.goto('/sessions')")
    const openSession = spec.search(/toHaveURL\(\/\[\?&\]session=\/\)/)
    const composer = spec.indexOf("getByTestId('launcher-input')")
    expect(goto).toBeGreaterThan(-1)
    expect(openSession).toBeGreaterThan(goto)
    expect(composer).toBeGreaterThan(openSession)
  })

  // The budget is ours: 914 ms measured on the 0.9 release, with room for a loaded runner. The figure of
  // the product it was compared with, 2.6 times ours, let a console twice as slow as ours pass.
  it('derives its budget from our own measured time, not from another product', () => {
    const measured = Number(spec.match(/OUR_MEASURED_MS = (\d+)\b/)?.[1])
    const factor = Number(spec.match(/HEADROOM = (\d+(?:\.\d+)?)\b/)?.[1])
    expect(measured).toBe(914)
    expect(factor).toBeGreaterThan(1)
    expect(factor).toBeLessThanOrEqual(2)
    expect(spec).toMatch(
      /RELOAD_BUDGET_MS = Math\.round\(OUR_MEASURED_MS \* HEADROOM\)/,
    )
    expect(spec).not.toMatch(/RELOAD_BUDGET_MS = 2400\b/)
    expect(Math.round(measured * factor)).toBeLessThan(1_900)
  })

  it('runs in the seeded-engine leg of the demo runner', () => {
    expect(spec).toContain('DEMO_TENANT')
    expect(runner).toContain(SPEC)
  })

  // Owner rule (23:59Z): a spec only a manual script runs proves nothing. A workflow that CI runs
  // on every ready pull request must run this one against the seeded engine.
  it('is run by the workflows CI runs, on the seeded demo engine', () => {
    expect(runner).toContain('E2E_DEMO_SPECS')
    for (const file of WORKFLOWS) {
      const text = readFileSync(join(ROOT, file), 'utf8')
      const step = text.match(
        /- name: [^\n]*seeded demo engine[^\n]*reload[^\n]*\n(?: {8,}[^\n]*\n)+/,
      )
      expect(
        step,
        `${file} has a reload step on the seeded demo engine`,
      ).not.toBeNull()
      expect(step?.[0]).toContain(`E2E_DEMO_SPECS: ${SPEC}`)
      expect(step?.[0]).toContain('run: bash scripts/web-e2e-demo.sh')
    }
  })
})
