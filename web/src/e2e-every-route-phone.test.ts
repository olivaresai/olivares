// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { AUTH_ROUTES } from '../e2e-visual/routes'

const WEB = join(__dirname, '..')
const SPEC = 'e2e/console-every-route-phone.spec.ts'
const spec = readFileSync(join(WEB, SPEC), 'utf8')
const ROOT = join(WEB, '..')
const runner = readFileSync(join(ROOT, 'scripts/web-e2e-demo.sh'), 'utf8')
// The two workflows that run a browser against a built engine on a pull request: console-first-use
// (the development repository) and pr-ci's pr-web job (the public one).
const WORKFLOWS = [
  '.github/workflows/console-first-use.yml',
  '.github/workflows/pr-ci.yml',
]

// TWO BROWSER MEASURES. «No sideways scroll at 390 px; check the 76 routes» and «axe plus a
// keyboard-only pass on each area» are browser measures: jsdom has no layout. What a unit test can
// hold is that the browser spec walks EVERY route the shell mounts, not a hand-written slice, and
// that the demo runner (the CI leg that has a seeded engine) runs it.
describe('the phone walk of every route', () => {
  it('walks the routes the authenticated shell mounts, read from the one inventory', () => {
    // registry.a11y-coverage.test.ts pins AUTH_ROUTES to the mounted router in both directions.
    expect(spec).toContain("from '../e2e-visual/routes'")
    expect(spec).toContain('for (const route of AUTH_ROUTES)')
    expect(AUTH_ROUTES.length).toBeGreaterThan(60)
  })

  it('measures a 390 px viewport for sideways scroll, axe and the keyboard', () => {
    expect(spec).toMatch(/width: 390/)
    expect(spec).toContain('scrollWidth')
    expect(spec).toContain('AxeBuilder')
    expect(spec).toContain("'wcag22aa'")
    expect(spec).toContain("keyboard.press('Tab')")
  })

  it('runs in the seeded-engine leg of the demo runner', () => {
    expect(spec).toContain('DEMO_TENANT')
    expect(runner).toContain(SPEC)
  })

  // Owner rule (23:59Z): a spec only a manual script runs proves nothing. A workflow that CI runs
  // on every ready pull request must run this one against the seeded engine.
  it('is run by the workflows CI runs, in their one E2E_DEMO_SPECS list', () => {
    expect(runner).toContain('E2E_DEMO_SPECS')
    for (const file of WORKFLOWS) {
      const text = readFileSync(join(ROOT, file), 'utf8')
      // ONE list per workflow: the step that runs the seeded demo engine names every spec it runs,
      // so two proofs on the same engine never replace each other.
      const lists = text.match(/^ *E2E_DEMO_SPECS:.*$/gm) ?? []
      expect(lists, `${file} names one E2E_DEMO_SPECS list`).toHaveLength(1)
      const list = lists[0] ?? ''
      expect(list.trim().split(/\s+/)).toContain(SPEC)
      const step = text.match(
        /- name: [^\n]*seeded demo engine[^\n]*every route at 390 px[^\n]*\n(?: {8,}[^\n]*\n)+/,
      )
      expect(
        step,
        `${file} has a step on the seeded demo engine for every route at 390 px`,
      ).not.toBeNull()
      expect(step?.[0]).toContain(list.trim())
      expect(step?.[0]).toContain('run: bash scripts/web-e2e-demo.sh')
    }
  })

  it('wakes the first-use workflow when the demo runner changes', () => {
    // the development suite calls the workflow on every ready run, and the workflow no longer decides from
    // the paths a change diffs whether to run: a change to the demo runner starts it, as any
    // change does. A path filter coming back would let a change outside it skip the journey.
    const text = readFileSync(join(ROOT, WORKFLOWS[0]), 'utf8')
    expect(text, 'no step decides from the paths a change diffs').not.toMatch(
      /git diff --name-only/,
    )
    expect(text, 'no step hangs on a change detection').not.toMatch(
      /steps\.changed\./,
    )
  })
})
