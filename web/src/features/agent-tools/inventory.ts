// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ProviderSnapshot, ToolDetection, ToolInventory } from './api'

/** "codex-cli 0.162.0" is the tool's own words; the list says "0.162.0". */
const versionNumber = (raw?: string) =>
  raw?.match(/\d+(?:\.\d+)+\S*/)?.[0] ?? raw

const versionParts = (v: string) =>
  /^\d+(?:\.\d+)*$/.test(v) ? v.split('.').map(Number) : undefined

/** Whether dotted version `b` is newer than `a`; false when either is not one. */
function isNewer(a?: string, b?: string) {
  const have = a ? versionParts(a) : undefined
  const next = b ? versionParts(b) : undefined
  if (!have || !next) return false
  for (let i = 0; i < Math.max(have.length, next.length); i++) {
    const x = have[i] ?? 0
    const y = next[i] ?? 0
    if (x !== y) return y > x
  }
  return false
}

/** The newest release when it is newer than the installed one; otherwise nothing, and
 * nothing when either version is not a dotted number. */
export function newerRelease(installed?: string, newest?: string) {
  return isNewer(installed, newest) ? newest : undefined
}

/** The newest of the versions installed; the first one when none of them compares. */
function newestOf(versions: (string | undefined)[]) {
  return versions.reduce<string | undefined>(
    (best, v) => (!best || isNewer(best, v) ? (v ?? best) : best),
    undefined,
  )
}

/** The Tools page and palette agree on managed and externally installed tools. */
export function toolFacts(
  inventory: ToolInventory | undefined,
  snaps: ProviderSnapshot[],
) {
  const drivers = [
    ...new Set([
      ...(inventory?.drivers ?? []),
      ...snaps.map((snap) => snap.driver),
    ]),
  ]
  return drivers.map((driver) => {
    const installs =
      inventory?.inventory.installed.filter((row) => row.driver === driver) ??
      []
    const own = snaps.filter((s) => s.driver === driver)
    const managed = installs.filter((row) => row.state === 'installed')
    // Two versions may be on disk at once (one installed beside the other): the tool's is
    // the newest of every version installed here, an install outside Olivares included.
    const version = newestOf(
      [...managed.map((row) => row.version), ...own.map((s) => s.version)].map(
        versionNumber,
      ),
    )
    const newest = inventory?.newest_releases?.[driver]?.version
    return {
      driver,
      installs,
      installed: managed.length > 0 || own.some((s) => s.installed),
      version,
      /** «Update to x»: the newest release, only when it is newer than `version`, the
       * newest version installed. */
      updateTo: newerRelease(version, newest),
      /** The engine knows the newest release and both versions compare. */
      newestKnown: !!(
        version &&
        newest &&
        versionParts(version) &&
        versionParts(newest)
      ),
      snapshots: own,
    }
  })
}

/** Releases the engine treats as the tool: verified, or observed in place. */
const toolMatches = new Set([
  'registered',
  'manifest-corroborated',
  'unregistered-observed',
])

/**
 * Tools whose program name is too generic to be evidence of the tool
 * (core/driverfacts NoPATHFallback): only a managed install counts.
 */
const managedOnly = new Set(['cursor', 'antigravity'])

/**
 * The executables a profile may choose, as the engine decides them
 * (cmd/olivares acceptedToolCandidate): never an unverified or damaged
 * release, and for a generic program name only a managed install.
 */
export function choosableExecutables(
  driver: string,
  candidates: ToolDetection['candidates'],
) {
  return candidates
    .filter(
      (c) =>
        c.executable &&
        toolMatches.has(c.match) &&
        (!managedOnly.has(driver) || c.origin === 'managed'),
    )
    .map((c) => c.path)
}
