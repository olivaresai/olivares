// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TIMED PROOFS' VALIDITY CHECK (quiet-cpu.ts) READS WHAT THE KERNEL WRITES, AND JUDGES ONLY A WINDOW
// THE PROOF HAD TO ITSELF. The reload and first-paint budgets are judged raw, and a missed one counts only
// after a check that no other work took the CPUs they measured with. These tests hold that check: the
// kernel's CPU lists, /proc/stat and cpu.stat are read as written; a missed budget is measured again, and
// when every window was missed the answer is «could not measure» unless other work stayed under
// MAX_FOREIGN_SHARE in one of them; and, on this runner, the cgroup read is the one that holds this process
// and the CPUs watched are the ones it runs on, so the proof's own work is never taken for another's. No
// engine and no browser.
import { expect, test } from '@playwright/test'
import {
  busyUs,
  cgroupPath,
  couldNotMeasure,
  cpuList,
  cpuRanges,
  judgedWindow,
  MAX_FOREIGN_SHARE,
  MAX_WINDOWS,
  seenBetween,
  snapshot,
  usageUs,
  watchedCpus,
  type Snapshot,
} from './quiet-cpu'

test('the CPU lists, /proc/stat and cpu.stat are read as the kernel writes them', () => {
  expect(cpuList('0-3,8,10-11\n')).toEqual([0, 1, 2, 3, 8, 10, 11])
  expect(cpuList('')).toEqual([])
  expect(cpuRanges([0, 1, 2, 3, 8, 10, 11])).toBe('0-3,8,10-11')
  // user nice system idle iowait irq softirq steal guest guest_nice, in ticks of 10 ms.
  const stat = [
    'cpu  900 0 900 9000 0 0 0 0 0 0',
    'cpu8 100 10 50 5000 7 300 400 5 0 0',
    'cpu9 1 0 1 5000 0 0 0 0 0 0',
    'cpu10 1000 0 0 0 0 0 0 0 0 0',
  ].join('\n')
  // Interrupt time is left out: on the proof's own cores it serves the proof's own traffic.
  expect(busyUs(stat, [8])).toBe((100 + 10 + 50 + 5) * 10_000)
  expect(busyUs(stat, [8, 9])).toBe((165 + 2) * 10_000)
  expect(busyUs(stat, [])).toBe(0)
  expect(cgroupPath('0::/speed.slice/actions.runner.x.service\n')).toBe(
    '/speed.slice/actions.runner.x.service',
  )
  expect(cgroupPath('12:cpu:/x\n')).toBeNull()
  expect(usageUs('usage_usec 1234\nuser_usec 1000\nsystem_usec 234\n')).toBe(
    1234,
  )
})

test('a window is judged only when other work stayed under the bound; past it, «could not measure»', () => {
  const at = (ms: number, busy: number, own: number): Snapshot => ({
    at: ms,
    cpus: [8, 9, 10, 11],
    cgroup: '/speed.slice/runner.service',
    busyUs: busy,
    ownUs: own,
  })
  // 10 s on 4 CPUs: 40 s of CPU time. All busy time the proof's own: judged.
  const alone = seenBetween(at(0, 0, 0), at(10_000, 30e6, 30e6))
  expect(alone.share).toBe(0)
  expect(couldNotMeasure(alone)).toBeNull()
  // Just under the bound: judged. Just over it: could not measure, saying what it saw.
  const under = seenBetween(
    at(0, 0, 0),
    at(10_000, 30e6 + MAX_FOREIGN_SHARE * 40e6 - 1e3, 30e6),
  )
  expect(couldNotMeasure(under)).toBeNull()
  const over = seenBetween(
    at(0, 0, 0),
    at(10_000, 30e6 + MAX_FOREIGN_SHARE * 40e6 + 1e5, 30e6),
  )
  expect(couldNotMeasure(over)).toMatch(
    /^could not measure: other work ran on the CPUs this proof measured with: CPUs 8-11, other work 5\.\d %/,
  )
  // A runner that shares its CPUs: half of them taken by others.
  expect(
    couldNotMeasure(seenBetween(at(0, 0, 0), at(10_000, 30e6, 10e6))),
  ).toMatch(/^could not measure: .* other work 50\.0 %/)
  // Accounting that cannot be told apart or read is never a pass.
  expect(couldNotMeasure({ ...alone, cgroup: '/' })).toMatch(
    /^could not measure: this proof's cgroup is \//,
  )
  expect(couldNotMeasure({ ...alone, cgroup: null })).toMatch(
    /^could not measure/,
  )
  expect(couldNotMeasure({ ...alone, share: Number.NaN })).toMatch(
    /^could not measure: the CPU accounting could not be read/,
  )
  expect(couldNotMeasure({ ...alone, cpus: [] })).toMatch(/^could not measure/)
})

test('a budget met once is met; a missed one is measured again, at most three times', async () => {
  const run = async (foreign: number[], times: number[]) => {
    let looks = 0
    let measured = 0
    const waits: number[] = []
    const judged = await judgedWindow(
      async () => times[measured++],
      (ms) => ms < 1_000,
      {
        wait: async (longest) => {
          waits.push(longest)
          return 'alone'
        },
        // 10 s on 4 CPUs; at the end of window n, other work took foreign[n] of their 40 s.
        see: () => {
          const n = Math.floor(looks / 2)
          const end = looks++ % 2 === 1
          return {
            at: end ? 10_000 : 0,
            cpus: [8, 9, 10, 11],
            cgroup: '/speed.slice/runner.service',
            busyUs: end ? foreign[n] * 40e6 : 0,
            ownUs: 0,
          }
        },
      },
    )
    return { ...judged, measured, waits }
  }
  // Other work only adds time: a budget met beside it is met, at the first window.
  expect(await run([0.5], [900])).toMatchObject({
    result: 900,
    blocked: null,
    measured: 1,
  })
  // Missed once, in any window: measured again, and the next one meets it.
  expect(await run([0, 0.5], [1_200, 900])).toMatchObject({
    result: 900,
    blocked: null,
    measured: 2,
  })
  // Missed every time, once in a window of its own: the budget is the verdict.
  expect(await run([0.5, 0, 0.5], [1_200, 1_100, 1_300])).toMatchObject({
    result: 1_300,
    blocked: null,
    measured: MAX_WINDOWS,
  })
  // Every window shared and every budget missed: could not measure, and it says so.
  const never = await run([0.5, 0.5, 0.5], [1_200, 1_300, 1_400])
  expect(never.measured).toBe(MAX_WINDOWS)
  expect(never.blocked).toMatch(/^could not measure: other work ran/)
  expect(never.waits[0]).toBeGreaterThan(never.waits[1])
})

test("on this runner the proof's own work is its own: its cgroup holds it, and the watched CPUs hold its time", () => {
  const before = snapshot()
  const used = process.cpuUsage()
  const start = performance.now()
  while (performance.now() - start < 600) {
    // Busy on purpose: CPU time of this process, which must count as the proof's own.
  }
  const { user, system } = process.cpuUsage(used)
  const after = snapshot()
  const mine = (user + system) / 1000
  const seen = seenBetween(before, after)
  const said = `${mine.toFixed(0)} ms of this process; cgroup ${before.cgroup}: ${((after.ownUs - before.ownUs) / 1000).toFixed(0)} ms; CPUs ${cpuRanges(before.cpus)} busy ${((after.busyUs - before.busyUs) / 1000).toFixed(0)} ms; other work ${(seen.share * 100).toFixed(1)} %`
  test.info().annotations.push({ type: 'own work', description: said })
  console.log(`the proof's own work: ${said}`)
  expect(before.cgroup, said).toMatch(/^\/./)
  // The cgroup read is the one that holds this process: it saw at least this process's time.
  expect(after.ownUs - before.ownUs, said).toBeGreaterThanOrEqual(
    mine * 1000 * 0.9,
  )
  // The CPUs watched include every CPU this process may run on, so its time lies on them (a tick is 10 ms
  // a CPU, so the busy count may fall short of the precise one by a tick on each).
  expect(before.cpus, said).toEqual(expect.arrayContaining(watchedCpus()))
  expect(after.busyUs - before.busyUs, said).toBeGreaterThanOrEqual(
    (mine - 10 * (before.cpus.length + 1)) * 1000,
  )
  expect(Number.isFinite(seen.share), said).toBe(true)
})
