// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const WEB = join(__dirname, '..')
const ROOT = join(WEB, '..')
const SPEC = 'e2e/navigation-places.spec.ts'
const spec = readFileSync(join(WEB, SPEC), 'utf8')
const runner = readFileSync(join(ROOT, 'scripts/web-e2e-demo.sh'), 'utf8')
// The two workflows that run a browser against a built engine on a pull request: console-first-use
// (the development repository) and pr-ci's pr-web job (the public one).
const WORKFLOWS = [
  '.github/workflows/console-first-use.yml',
  '.github/workflows/pr-ci.yml',
]

// R2 («at 390 px no header control overlaps another»), and the Ctrl+B and Ctrl+Alt+B reload of
// row 3: the browser cases live in `navigation-places.spec.ts`, which skips without the seeded demo
// estate. A spec no CI job runs proves nothing (owner rule, 23:59Z), so a unit test holds that the
// spec needs the seeded estate and that the demo runner and the workflows CI runs start it.
describe('the shell spec runs in CI', () => {
  it('measures the bar boxes at 390 px and needs the seeded demo estate', () => {
    expect(spec).toContain('DEMO_TENANT')
    expect(spec).toContain('getBoundingClientRect')
    expect(spec).toMatch(/at 390 px no control of the bar covers another/)
  })

  // The Overview header test holds every /v1/ answer for 800 ms; bare page.unroute lets Playwright
  // handle in-flight requests while the handler still sleeps, so its route.continue() throws.
  it('waits for held /v1/ route handlers when unrouting the Overview header test', () => {
    expect(spec).not.toMatch(/page\.unroute\(['"]\*\*\/v1\/\*\*['"]\)/)
    expect(spec).toMatch(/page\.unrouteAll\(\{\s*behavior:\s*'wait'\s*\}\)/)
  })

  it('is in the seeded-engine leg of the demo runner', () => {
    expect(runner).toContain(SPEC)
  })

  // ONE list per workflow: the step that runs the seeded demo engine names every spec it runs in its
  // single E2E_DEMO_SPECS, so two proofs never replace each other.
  it('is run by the workflows CI runs, in their one E2E_DEMO_SPECS list', () => {
    for (const file of WORKFLOWS) {
      const text = readFileSync(join(ROOT, file), 'utf8')
      const lists = text.match(/^ *E2E_DEMO_SPECS:.*$/gm) ?? []
      expect(lists, `${file} names one E2E_DEMO_SPECS list`).toHaveLength(1)
      const list = lists[0] ?? ''
      expect(list).toContain(SPEC)
      const step = text.match(
        /- name: [^\n]*seeded demo engine[^\n]*\n(?: {8,}[^\n]*\n)+/,
      )
      expect(step?.[0], `${file} has a seeded demo engine step`).toContain(
        list.trim(),
      )
      expect(step?.[0]).toContain('run: bash scripts/web-e2e-demo.sh')
    }
  })
})
