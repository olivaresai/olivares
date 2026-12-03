// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The key that is INVALIDATED has to be a prefix of the one that is QUERIED.
//
// ⛔ THIS DEFECT WAS ALIVE AND LEFT NO TRACE. `invalidateQueries({ queryKey })` matches by
// PREFIX. The panel queried with `workspaces(t, { limit: PAGE })` and the two mutations
// invalidated with `workspaces(t)`, which resolves to `[…,'workspaces', null]`. That trailing `null` is NOT a
// prefix of `[…,'workspaces', {limit}]`, so the invalidation matched nothing.
//
// For the operator: they register a directory, the dialog closes WITHOUT error —the call succeeded,
// 201 verified against the engine— and the screen keeps saying «No workspaces registered». No
// toast, no console error. A failure that cannot be seen.
//
// ⚠ And that is why the assertion is on the KEYS and not on a render: the defect is not in what is
// painted, it is in two arrays that do not fit. A component cell would hide it as soon as the double
// returned the already-updated list.
import { QueryClient } from '@tanstack/react-query'
import { describe, expect, it } from 'vitest'
import { agentOpsKeys } from '@/lib/api/sessions/api'

/** The react-query rule, written as a function so it can be mutated and the cell seen to fall. */
function esPrefijo(prefijo: readonly unknown[], clave: readonly unknown[]) {
  if (prefijo.length > clave.length) return false
  return prefijo.every((x, i) => JSON.stringify(x) === JSON.stringify(clave[i]))
}

describe('agentops invalidation keys', () => {
  const t = 'tenant-1'

  it('keeps the branch file key compatible with the existing diff prefix', () => {
    expect(agentOpsKeys.runWorktreeDiffFile(t, 'run-1', 'README')).toEqual([
      ...agentOpsKeys.runWorktreeDiff(t, 'run-1'),
      'file',
      'README',
    ])
    expect(agentOpsKeys.runWorktreeDiffFile(null, 'run-1', null)).toEqual([
      ...agentOpsKeys.runWorktreeDiff(null, 'run-1'),
      'file',
      null,
    ])
  })

  it('isolates branch files by tenant, run and path and invalidates only the run', async () => {
    const client = new QueryClient()
    const key = agentOpsKeys.runWorktreeDiffFile(t, 'run-1', 'README')
    const siblings = [
      agentOpsKeys.runWorktreeDiffFile('tenant-2', 'run-1', 'README'),
      agentOpsKeys.runWorktreeDiffFile(t, 'run-2', 'README'),
      agentOpsKeys.runWorktreeDiffFile(t, 'run-1', 'other.txt'),
    ]
    client.setQueryData(key, 'branch text')
    for (const sibling of siblings) {
      expect(client.getQueryData(sibling)).toBeUndefined()
      client.setQueryData(sibling, 'other text')
    }
    await client.invalidateQueries({
      queryKey: agentOpsKeys.runWorktreeDiff(t, 'run-1'),
    })
    expect(client.getQueryState(key)?.isInvalidated).toBe(true)
    expect(
      siblings.map((sibling) => client.getQueryState(sibling)?.isInvalidated),
    ).toEqual([false, false, true])
    client.clear()
  })

  it('the key without params is a prefix of the one the LIST uses', () => {
    const lista = agentOpsKeys.workspaces(t, { limit: 50 })
    expect(
      esPrefijo(agentOpsKeys.workspaces(t), lista),
      `invalidar con ${JSON.stringify(agentOpsKeys.workspaces(t))} no alcanza a ` +
        `${JSON.stringify(lista)}: the list would not refresh`,
    ).toBe(true)
  })

  it('and it is identical to itself', () => {
    expect(
      esPrefijo(agentOpsKeys.workspaces(t), agentOpsKeys.workspaces(t)),
    ).toBe(true)
  })

  /** ⛔ THERE USED TO BE A CELL HERE THAT PINNED THE DEFECT: it asserted that `workspaces(t)` was NOT a prefix of
   *  `workspaces(t, {limit})`, as a regression guard. It was removed when the constructor was fixed, which
   *  is right — a cell that demands the failure stay there prevents fixing it.
   *
   *  What replaces it is the SHAPE check: the key without params cannot end in
   *  an extra element, because that is the `null` that broke the prefix. */
  it('the key without params does not drag an extra element', () => {
    expect(agentOpsKeys.workspaces(t)).toHaveLength(3)
    expect(agentOpsKeys.workspaces(t, { limit: 50 })).toHaveLength(4)
  })

  // The two lists of the profile plane follow the SAME rule as workspaces — the
  // key without params is a prefix of the one the list uses and carries no extra element —,
  // and the configuration (the only read with routes) hangs from ITS profile: invalidating the profile
  // reaches it, invalidating the list does not touch it, and all of them carry the tenant in the same slot.
  it('profiles and links: without params it is a prefix of the list and drags nothing', () => {
    const e = 7
    expect(
      esPrefijo(
        agentOpsKeys.profiles(t, e),
        agentOpsKeys.profiles(t, e, { limit: 100 }),
      ),
    ).toBe(true)
    expect(
      esPrefijo(
        agentOpsKeys.bindings(t, e),
        agentOpsKeys.bindings(t, e, { profile_ref: 'ppf_a', limit: 100 }),
      ),
    ).toBe(true)
    expect(agentOpsKeys.profiles(t, e)).toHaveLength(5)
    expect(agentOpsKeys.bindings(t, e)).toHaveLength(5)
    // The configuration read (the only one that carries a path) has NO key on
    // purpose: it never enters the QueryCache — it lives in the sheet's explicit
    // reveal cycle and leaves with it (useFreshRead).
    expect('profileConfiguration' in agentOpsKeys).toBe(false)
    expect(
      esPrefijo(
        agentOpsKeys.profiles(t, e),
        agentOpsKeys.profile(t, e, 'ppf_a'),
      ),
    ).toBe(false)
    expect(
      esPrefijo(
        agentOpsKeys.profile(t, e, 'ppf_a'),
        agentOpsKeys.launchReadiness(t, e, 'ppf_a', {
          transport: 'stream-json',
          isolation: 'native',
        }),
      ),
    ).toBe(true)
    expect(
      esPrefijo(
        agentOpsKeys.launchReadiness(t, e, 'ppf_a', {
          transport: 'stream-json',
          isolation: 'native',
        }),
        agentOpsKeys.launchReadiness(t, e, 'ppf_b', {
          transport: 'stream-json',
          isolation: 'native',
        }),
      ),
    ).toBe(false)
    for (const k of [
      agentOpsKeys.profiles(t, e),
      agentOpsKeys.profile(t, e, 'ppf_a'),
      agentOpsKeys.bindings(t, e),
      agentOpsKeys.binding(t, e, 'psb_1'),
    ]) {
      expect(k[0]).toBe('agentops')
      expect(k[1]).toBe(t)
    }
  })

  // C3: the profile plane is PARTITIONED by authority boundary (an opaque
  // epoch), not just by tenant. The epoch goes BELOW the tenant, so that the
  // scope of a boundary is a prefix of all its keys —and of none of another
  // boundary's— and `all(t)` still reaches everything.
  it('the authority boundary separates two principals of the same tenant', () => {
    const a = agentOpsKeys.boundaryScope(t, 1)
    const b = agentOpsKeys.boundaryScope(t, 2)
    for (const mk of [
      (e: number) => agentOpsKeys.profiles(t, e, { limit: 100 }),
      (e: number) => agentOpsKeys.profile(t, e, 'ppf_a'),
      (e: number) =>
        agentOpsKeys.launchReadiness(t, e, 'ppf_a', {
          transport: 'stream-json',
          isolation: 'native',
        }),
      (e: number) => agentOpsKeys.bindings(t, e, { limit: 100 }),
      (e: number) => agentOpsKeys.binding(t, e, 'psb_1'),
    ]) {
      expect(esPrefijo(a, mk(1))).toBe(true)
      expect(esPrefijo(a, mk(2))).toBe(false)
      expect(esPrefijo(b, mk(2))).toBe(true)
      expect(esPrefijo(agentOpsKeys.all(t), mk(1))).toBe(true)
      expect(esPrefijo(agentOpsKeys.all('otro'), mk(1))).toBe(false)
    }
    // An epoch is an opaque number: not a user id, not a session id, not a token.
    expect(typeof a[3]).toBe('number')
  })

  // CONTROL: `all` does reach, but it ALSO invalidates runs and files. The narrow prefix is preferred;
  // this cell exists so it is written down that the broad alternative worked and was
  // discarded on purpose, not out of ignorance.
  it('all would reach it, and it is wider than necessary', () => {
    expect(
      esPrefijo(agentOpsKeys.all(t), agentOpsKeys.workspaces(t, { limit: 50 })),
    ).toBe(true)
    expect(esPrefijo(agentOpsKeys.all(t), agentOpsKeys.runs(t, {}))).toBe(true)
  })

  it('wiki reads sit under the authority boundary and one workspace', () => {
    const scope = agentOpsKeys.boundaryScope(t, 7)
    const read = agentOpsKeys.wiki(t, 7, 'ws-1', 'raw', 'raw/in')
    expect(read).toEqual([...scope, 'wiki', 'ws-1', 'raw', 'raw/in'])
    // The boundary cleanup in auth-boundary.ts removes by this prefix.
    expect(esPrefijo(scope, read)).toBe(true)
    // Ingest invalidates `raw`; it must reach every directory listing and only this workspace.
    expect(esPrefijo(agentOpsKeys.wiki(t, 7, 'ws-1', 'raw'), read)).toBe(true)
    expect(esPrefijo(agentOpsKeys.wiki(t, 7, 'ws-1'), read)).toBe(true)
    for (const other of [
      agentOpsKeys.wiki(t, 7, 'ws-2', 'raw', 'raw/in'),
      agentOpsKeys.wiki('tenant-2', 7, 'ws-1', 'raw', 'raw/in'),
      agentOpsKeys.wiki(t, 8, 'ws-1', 'raw', 'raw/in'),
    ]) {
      expect(esPrefijo(agentOpsKeys.wiki(t, 7, 'ws-1'), other)).toBe(false)
    }
  })
})
