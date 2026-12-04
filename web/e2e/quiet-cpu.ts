// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// AN IDLE HOST, NOT A BUSY RUNNER: the wait a timed proof takes before it measures. A budget the
// browser's own clock judges (a first paint, a reload to a usable composer) is measured with the CPU
// the browser gets: on a runner whose CPUs are oversubscribed the same page and bytes measured
// 336-832 ms against 88-264 ms with a share to itself, and that runner's figure is the runner's,
// not the console's. So before the measured loads a quarter-second busy loop in this process says
// what share of one CPU it got, and below QUIET_CPU_SHARE the proof waits (a sample every
// QUIET_POLL_MS, at most QUIET_WAIT_MS). Nothing measured changes: the budgets stay as they are, a
// host that never quiets is measured anyway and judged by the same budget, and the verdict names
// the share before and after. Shared by the timed proofs; not a spec: Playwright runs none of it.

/** The share of one CPU a busy loop must get for the host to count as not oversubscribed. */
export const QUIET_CPU_SHARE = 0.9
const QUIET_SAMPLE_MS = 250
const QUIET_POLL_MS = 5_000
/** The longest a proof waits for the host to quiet; its own time limit adds this. */
export const QUIET_WAIT_MS = 6 * 60_000

/** The share of one CPU this process got over a busy loop of `ms` (1 when nothing competes). */
export function cpuShare(ms = QUIET_SAMPLE_MS): number {
  const start = performance.now()
  const used = process.cpuUsage()
  while (performance.now() - start < ms) {
    // Busy on purpose: the scheduler's answer is the CPU time this loop is given.
  }
  const { user, system } = process.cpuUsage(used)
  return (user + system) / 1000 / (performance.now() - start)
}

/** Waits until the CPU is not oversubscribed, or QUIET_WAIT_MS; says what it saw. */
export async function untilQuiet(): Promise<string> {
  const start = Date.now()
  let share = cpuShare()
  while (share < QUIET_CPU_SHARE && Date.now() - start < QUIET_WAIT_MS) {
    await new Promise((resolve) => setTimeout(resolve, QUIET_POLL_MS))
    share = cpuShare()
  }
  const waited = Math.round((Date.now() - start) / 1000)
  return share >= QUIET_CPU_SHARE
    ? `CPU share ${share.toFixed(2)} after ${waited} s`
    : `CPU share ${share.toFixed(2)}, still oversubscribed after ${waited} s`
}
