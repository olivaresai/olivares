// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE MAIN-THREAD CPU OF TYPING: what a keystroke in a field costs the page's main thread (its
// handlers, React, style and layout), as CPU time. Shared by the budgets that measure typing (a long
// thread's composer, the ledger's search). Not a spec: Playwright runs none of it.
import type { Locator, Page } from '@playwright/test'
import { readFileSync, readdirSync } from 'node:fs'
import { setTimeout as delay } from 'node:timers/promises'

/** One frame at 60 Hz: the budget of a keystroke. */
export const FRAME_MS = 1000 / 60

/**
 * The CPU time the renderers' main threads have used, in ms: utime + stime of the main thread of
 * every renderer this test's browser started (Linux /proc, 100 ticks a second). The main
 * thread runs the console's handlers, React, style and layout; CPU time, not wall time, so a host
 * whose other jobs keep the browser waiting for a core adds nothing to it.
 */
export function rendererCpuMs(): number {
  const parent = new Map<number, number>()
  const renderers: number[] = []
  for (const entry of readdirSync('/proc')) {
    if (!/^\d+$/.test(entry)) continue
    try {
      const stat = readFileSync(`/proc/${entry}/stat`, 'utf8')
      const fields = stat.slice(stat.lastIndexOf(')') + 2).split(' ')
      parent.set(Number(entry), Number(fields[1]))
      if (
        readFileSync(`/proc/${entry}/cmdline`, 'utf8').includes(
          '--type=renderer',
        )
      )
        renderers.push(Number(entry))
    } catch {
      // a process that ended while the table was read
    }
  }
  const ours = (pid: number) => {
    for (let p = parent.get(pid); p; p = parent.get(p))
      if (p === process.pid) return true
    return false
  }
  let ticks = 0
  for (const pid of renderers.filter(ours)) {
    try {
      // A process's main thread is its task whose id is the process id (Chrome leaves its name).
      const stat = readFileSync(`/proc/${pid}/task/${pid}/stat`, 'utf8')
      const fields = stat.slice(stat.lastIndexOf(')') + 2).split(' ')
      ticks += Number(fields[11]) + Number(fields[12])
    } catch {
      // ended meanwhile
    }
  }
  return ticks * 10
}

/**
 * The main-thread CPU time a keystroke in `field` costs, averaged over `text`, after the same
 * time of idle has been taken off (the page's own polling): `perKey`, with the two raw readings.
 */
export async function typingCost(
  page: Page,
  field: Locator,
  text: string,
  delayMs = 40,
) {
  await field.click()
  const idleFrom = rendererCpuMs()
  const idleStart = Date.now()
  // Sample the renderer's idle polling CPU over the same window as typing (not a UI state wait).
  await delay(text.length * delayMs)
  const idleMs = rendererCpuMs() - idleFrom
  const idleSpan = Date.now() - idleStart
  const from = rendererCpuMs()
  const start = Date.now()
  await field.pressSequentially(text, { delay: delayMs })
  await page.evaluate(
    () =>
      new Promise((done) => requestAnimationFrame(() => setTimeout(done, 0))),
  )
  const typingMs = rendererCpuMs() - from
  const span = Date.now() - start
  const perKey =
    Math.max(0, typingMs - (idleMs * span) / idleSpan) / text.length
  return { perKey, typingMs, idleMs }
}
