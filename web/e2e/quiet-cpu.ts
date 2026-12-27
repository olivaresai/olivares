// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A TIMING IS TAKEN ONLY ON CPUS THE PROOF HAS TO ITSELF. A budget the browser's own clock judges (a first
// paint, a reload to a usable composer) speaks for the console only when nothing else ran on the CPUs the
// browser had: on a runner whose CPUs were shared the same page and bytes measured 336-832 ms against
// 88-264 ms alone, and a performance core whose sibling thread was busy, or an efficiency core, gave the same
// reload 1.5 to 2 times the time with a busy loop's share at 0.95. The budgets are never stretched for that:
// the timed proofs run on a slice whose cores nothing else uses (CI's speed runner), and each checks, over
// the very window it measured, that it had those cores to itself. Watched are the CPUs this process may run
// on and the sibling threads of their cores; foreign is the time they were busy (user, nice, system and
// steal, from /proc/stat) less the CPU time of this proof's own cgroup (the job, its engine and its browser,
// from cpu.stat). Interrupt time is left out of both: on the proof's own cores it serves the proof's own
// disk and loopback traffic. Before it measures it waits, at most QUIET_WAIT_MS, for a second in which its
// CPUs are its own. Other work only adds time, also the work this accounting cannot see (a loaded host
// lowers the clock and shares the memory), so a budget met once is met, and a missed one is measured again,
// at most MAX_WINDOWS times. A proof that missed every time fails: with «could not measure» if other work
// took more than MAX_FOREIGN_SHARE of every window, with its budget otherwise. Shared by the timed proofs;
// not a spec.
import { readFileSync } from 'node:fs'

/** Clock ticks per second in /proc/stat (USER_HZ): 100 on Linux on x86-64 and arm64. */
const USER_HZ = 100
/** The share of the watched CPUs' time other work may take in a measured window. */
export const MAX_FOREIGN_SHARE = 0.05
const ALONE_SAMPLE_MS = 1_000
const QUIET_POLL_MS = 5_000
/** The longest a proof waits for its CPUs to be its own before its first window. */
const QUIET_WAIT_MS = 6 * 60_000
/** The same before each window it repeats. */
const QUIET_REPEAT_WAIT_MS = 60_000
/** The windows a proof measures at most while its budget is missed. */
export const MAX_WINDOWS = 3
/** All the waiting judgedWindow can do; a timed proof adds it to its own time limit. */
export const QUIET_WAITS_MS =
  QUIET_WAIT_MS + (MAX_WINDOWS - 1) * QUIET_REPEAT_WAIT_MS

/** A kernel CPU list («0-3,8,10-11») as numbers. */
export function cpuList(text: string): number[] {
  const cpus: number[] = []
  for (const part of text.trim().split(',')) {
    if (!part) continue
    const [from, to = from] = part.split('-').map(Number)
    for (let c = from; c <= to; c++) cpus.push(c)
  }
  return cpus
}

/** Numbers as a kernel CPU list. */
export function cpuRanges(cpus: number[]): string {
  const out: string[] = []
  for (let i = 0; i < cpus.length; i++) {
    let j = i
    while (j + 1 < cpus.length && cpus[j + 1] === cpus[j] + 1) j++
    out.push(j > i ? `${cpus[i]}-${cpus[j]}` : `${cpus[i]}`)
    i = j
  }
  return out.join(',')
}

/** The busy time of `cpus` since boot in µs: user, nice, system and steal of their /proc/stat lines. */
export function busyUs(procStat: string, cpus: number[]): number {
  let ticks = 0
  for (const line of procStat.split('\n')) {
    const m = /^cpu(\d+)\s+(.*)$/.exec(line)
    if (!m || !cpus.includes(Number(m[1]))) continue
    const f = m[2].trim().split(/\s+/).map(Number)
    ticks += f[0] + f[1] + f[2] + (f[7] ?? 0)
  }
  return (ticks * 1_000_000) / USER_HZ
}

/** The cgroup v2 path of a /proc/<pid>/cgroup text («0::/speed.slice/x.service»), or null. */
export function cgroupPath(procCgroup: string): string | null {
  const line = procCgroup.split('\n').find((l) => l.startsWith('0::'))
  return line ? line.slice(3).trim() : null
}

/** usage_usec of a cgroup's cpu.stat. */
export function usageUs(cpuStat: string): number {
  return Number(/^usage_usec (\d+)$/m.exec(cpuStat)?.[1] ?? Number.NaN)
}

/** What the watched CPUs did, at one moment. */
export type Snapshot = {
  /** performance.now(), ms. */
  at: number
  cpus: number[]
  cgroup: string | null
  busyUs: number
  ownUs: number
}

function read(path: string): string {
  try {
    return readFileSync(path, 'utf8')
  } catch {
    return ''
  }
}

/** The CPUs this process may run on, and the sibling threads of their cores. */
export function watchedCpus(): number[] {
  const own = cpuList(
    /^Cpus_allowed_list:\s*(.*)$/m.exec(read('/proc/self/status'))?.[1] ?? '',
  )
  const all = new Set(own)
  for (const c of own)
    for (const s of cpuList(
      read(`/sys/devices/system/cpu/cpu${c}/topology/thread_siblings_list`),
    ))
      all.add(s)
  return [...all].sort((a, b) => a - b)
}

export function snapshot(): Snapshot {
  const cpus = watchedCpus()
  const cgroup = cgroupPath(read('/proc/self/cgroup'))
  const stat = cgroup
    ? read(`/sys/fs/cgroup${cgroup === '/' ? '' : cgroup}/cpu.stat`)
    : ''
  return {
    at: performance.now(),
    cpus,
    cgroup,
    busyUs: busyUs(read('/proc/stat'), cpus),
    ownUs: usageUs(stat),
  }
}

/** What other work took of the watched CPUs between two snapshots. */
export type Seen = {
  cpus: number[]
  cgroup: string | null
  windowMs: number
  foreignMs: number
  share: number
}

export function seenBetween(before: Snapshot, after: Snapshot): Seen {
  const windowMs = after.at - before.at
  const foreignMs =
    Math.max(0, after.busyUs - before.busyUs - (after.ownUs - before.ownUs)) /
    1000
  return {
    cpus: before.cpus,
    cgroup: before.cgroup,
    windowMs,
    foreignMs,
    share: foreignMs / (windowMs * before.cpus.length),
  }
}

/** The window in words: «CPUs 8-11, other work 0.4 % (51 ms of 3.2 s on 4 CPUs)». */
export function told(seen: Seen): string {
  return (
    `CPUs ${cpuRanges(seen.cpus) || 'unknown'}, other work ${(seen.share * 100).toFixed(1)} % ` +
    `(${Math.round(seen.foreignMs)} ms of ${(seen.windowMs / 1000).toFixed(1)} s on ${seen.cpus.length} CPUs, ` +
    `bound ${(MAX_FOREIGN_SHARE * 100).toFixed(0)} %)`
  )
}

/** Why a window cannot be judged, or null when the proof had its CPUs to itself. */
export function couldNotMeasure(seen: Seen): string | null {
  if (!seen.cgroup || seen.cgroup === '/')
    return `could not measure: this proof's cgroup is ${seen.cgroup ?? 'unknown'}, so its own CPU time cannot be told from the rest of the host's`
  if (
    !(seen.windowMs > 0) ||
    seen.cpus.length === 0 ||
    !Number.isFinite(seen.share)
  )
    return `could not measure: the CPU accounting could not be read (${told(seen)})`
  if (seen.share > MAX_FOREIGN_SHARE)
    return `could not measure: other work ran on the CPUs this proof measured with: ${told(seen)}`
  return null
}

/** Waits for a second in which the watched CPUs are this proof's own, at most `longest` ms; says what it saw. */
async function untilAlone(longest: number): Promise<string> {
  const start = Date.now()
  for (;;) {
    const before = snapshot()
    await new Promise((resolve) => setTimeout(resolve, ALONE_SAMPLE_MS))
    const seen = seenBetween(before, snapshot())
    const waited = Math.round((Date.now() - start) / 1000)
    if (couldNotMeasure(seen) === null)
      return `alone after ${waited} s: ${told(seen)}`
    if (Date.now() - start >= longest)
      return `not alone after ${waited} s: ${told(seen)}`
    await new Promise((resolve) => setTimeout(resolve, QUIET_POLL_MS))
  }
}

/** A measurement and why it cannot be judged: null when its budget is met or a window was the proof's own. */
export type Judged<T> = { result: T; blocked: string | null; said: string }

/** Measures until the budget is met, at most MAX_WINDOWS times. */
export async function judgedWindow<T>(
  measure: () => Promise<T>,
  met: (result: T) => boolean,
  probe: {
    wait: (longest: number) => Promise<string>
    see: () => Snapshot
  } = { wait: untilAlone, see: snapshot },
): Promise<Judged<T>> {
  let own = false
  for (let n = 1; ; n++) {
    const alone = await probe.wait(
      n === 1 ? QUIET_WAIT_MS : QUIET_REPEAT_WAIT_MS,
    )
    const window = probe.see()
    const result = await measure()
    const seen = seenBetween(window, probe.see())
    const shared = couldNotMeasure(seen)
    own ||= shared === null
    if (met(result) || n === MAX_WINDOWS)
      return {
        result,
        blocked: met(result) || own ? null : shared,
        said: `window ${n} of at most ${MAX_WINDOWS}; while measuring: ${told(seen)}; before: ${alone}`,
      }
  }
}
