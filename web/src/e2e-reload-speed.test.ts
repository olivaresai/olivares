// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const WEB = join(__dirname, '..')
const SPEC = 'e2e/session-reload-speed.spec.ts'
const spec = readFileSync(join(WEB, SPEC), 'utf8')
// The two timed proofs: figures of the browser's own clock, judged raw against their budgets.
const TIMED = {
  [SPEC]: spec,
  'e2e/first-paint-budget.spec.ts': readFileSync(
    join(WEB, 'e2e/first-paint-budget.spec.ts'),
    'utf8',
  ),
}
const ROOT = join(WEB, '..')
const runner = readFileSync(join(ROOT, 'scripts/web-e2e-demo.sh'), 'utf8')
const WORKFLOWS_DIR = join(ROOT, '.github/workflows')
// The one job that runs the timed proofs: console-first-use's console-proofs, on the speed runner.
const SPEED_WORKFLOW = 'console-first-use.yml'

// AREA 4949 ROW 3, «reload returns fast»: kept at 914 ms (measured). Time to a composer you can type in is
// a browser measure; a unit test holds that the measure exists, takes its budget from our own time, and that
// CI starts it in the one job whose runner gives it CPUs of its own.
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

  // A timing is a measurement: it is taken on CPUs the proof has to itself, or not at all. Each timed proof
  // checks its window before its budget, and neither divides, stretches, skips or retries on that answer.
  it('judges a timed proof raw, and only after the check that it had its CPUs to itself', () => {
    for (const [file, text] of Object.entries(TIMED)) {
      const valid = text.search(/expect\(\s*couldNotMeasure\(seen\)/)
      const budget = text.search(
        /\.toBeLessThan\((RELOAD_BUDGET_MS|FIRST_PAINT_MS)\)/,
      )
      expect(valid, file).toBeGreaterThan(-1)
      expect(budget, file).toBeGreaterThan(valid)
      expect(text, file).toContain('seenBetween(window, snapshot())')
      expect(text, file).not.toMatch(/slowdown|atReference|workMs/)
      expect(text, file).not.toMatch(/test\.(skip|fixme)\((?!\s*!demoTenant)/)
      expect(text, file).not.toMatch(/retries:/)
    }
  })

  // The demo runner's own list runs on any runner, shared ones too: the timed proofs are not in it. They
  // run where a workflow names them, on the speed runner.
  it("is left out of the demo runner's default list, which runs on shared runners", () => {
    expect(spec).toContain('DEMO_TENANT')
    for (const file of Object.keys(TIMED))
      expect(runner, file).not.toMatch(
        new RegExp(`SPECS(\\+)?=\\([^)]*${file.replace(/[./]/g, '\\$&')}`),
      )
  })

  // Owner rule (23:59Z): a spec only a manual script runs proves nothing. The workflow CI runs on every
  // ready pull request runs both timed proofs against the seeded engine, in the job on the speed runner.
  it('is run by console-first-use on the speed runner, on the seeded demo engine', () => {
    expect(runner).toContain('E2E_DEMO_SPECS')
    const text = readFileSync(join(WORKFLOWS_DIR, SPEED_WORKFLOW), 'utf8')
    const job = text.match(/\n {2}console-proofs:\n(?:(?: {4,}[^\n]*)?\n)+/)
    expect(job, `${SPEED_WORKFLOW} has its console-proofs job`).not.toBeNull()
    expect(job?.[0]).toMatch(/\n {4}runs-on: [^\n]*vars\.CI_RUNNER_SPEED/)
    const step = job?.[0].match(
      /- name: [^\n]*seeded demo engine[^\n]*reload[^\n]*\n(?: {8,}[^\n]*\n)+/,
    )
    expect(
      step,
      'console-proofs has a reload step on the seeded demo engine',
    ).not.toBeNull()
    for (const file of Object.keys(TIMED))
      expect(step?.[0], file).toMatch(
        new RegExp(`E2E_DEMO_SPECS: [^\\n]*${file.replace(/[./]/g, '\\$&')}`),
      )
    expect(step?.[0]).toContain('run: bash scripts/web-e2e-demo.sh')
  })

  // A timed proof judges raw time, so it runs only where its CPUs are its own. No other workflow, and no other
  // job of console-first-use, names it: they run on hosted or shared runners.
  it('is named by no workflow job but the one on the speed runner', () => {
    for (const name of readdirSync(WORKFLOWS_DIR).filter((f) =>
      /\.ya?ml$/.test(f),
    )) {
      let text = readFileSync(join(WORKFLOWS_DIR, name), 'utf8')
      if (name === SPEED_WORKFLOW)
        text = text.replace(
          /\n {2}console-proofs:\n(?:(?: {4,}[^\n]*)?\n)+/,
          '\n',
        )
      for (const file of [...Object.keys(TIMED), 'e2e/quiet-cpu.spec.ts'])
        expect(
          text,
          `${name} names ${file} outside the speed runner's job`,
        ).not.toContain(file)
    }
  })
})
