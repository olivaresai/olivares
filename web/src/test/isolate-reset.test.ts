// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Per-file module isolation inside reused Vitest workers (`isolate: false`).
//
// An earlier test file can leave an in-flight dynamic import (for example a React.lazy
// route) whose ModuleRunner `directRequest` settles after `afterAll` runs
// `resetFileModules()`, writing `mod.exports` and `mod.evaluated = true` back onto the
// same EvaluatedModuleNode. If `resetFileModules()` leaves that node in the worker's
// module maps, the next file's transitive imports (such as `use-privileged-mutation.ts`
// under `bulk-action-bar.test.tsx`) receive the stale unmocked exports instead of
// re-evaluating against the new file's `vi.mock('@/components/ui/toaster')`.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { resetFileModules } from './isolate-reset'

interface FakeModuleNode {
  id: string
  url: string
  file: string
  meta?: unknown
  map?: unknown
  promise?: unknown
  exports?: unknown
  evaluated: boolean
  imports: Set<string>
  importers: Set<string>
}

interface FakeEvaluatedModules {
  idToModuleMap: Map<string, FakeModuleNode>
  urlToIdModuleMap: Map<string, FakeModuleNode>
  fileToModulesMap: Map<string, Set<FakeModuleNode>>
}

const ROOT = '/repo/web'

function makeNode(relPath: string, exportsValue: unknown): FakeModuleNode {
  const full = `${ROOT}/${relPath}`
  return {
    id: full,
    url: `/${relPath}`,
    file: full,
    meta: { code: `/* ${relPath} */` },
    map: { version: 3 },
    promise: Promise.resolve(exportsValue),
    exports: exportsValue,
    evaluated: true,
    imports: new Set([`${ROOT}/src/components/ui/toaster.tsx`]),
    importers: new Set([`${ROOT}/src/components/data/bulk-action-bar.tsx`]),
  }
}

function registerNode(mods: FakeEvaluatedModules, node: FakeModuleNode): void {
  mods.idToModuleMap.set(node.id, node)
  mods.urlToIdModuleMap.set(node.url, node)
  const set = mods.fileToModulesMap.get(node.file) ?? new Set<FakeModuleNode>()
  set.add(node)
  mods.fileToModulesMap.set(node.file, set)
}

function createFakeEvaluatedModules(): FakeEvaluatedModules {
  return {
    idToModuleMap: new Map(),
    urlToIdModuleMap: new Map(),
    fileToModulesMap: new Map(),
  }
}

const g = globalThis as unknown as {
  __vitest_worker__?: unknown
  __vitest_mocker__?: unknown
}

let savedWorker: unknown
let savedMocker: unknown
let swapped = false

function withFakeVitestGlobals(worker: unknown, mocker: unknown): void {
  if (!swapped) {
    savedWorker = g.__vitest_worker__
    savedMocker = g.__vitest_mocker__
    swapped = true
  }
  g.__vitest_worker__ = worker
  g.__vitest_mocker__ = mocker
}

afterEach(() => {
  if (swapped) {
    g.__vitest_worker__ = savedWorker
    g.__vitest_mocker__ = savedMocker
    swapped = false
  }
})

describe('resetFileModules', () => {
  it('detaches reset src modules from all module maps so a late in-flight evaluation cannot poison the next file', () => {
    const evaluatedModules = createFakeEvaluatedModules()
    const staleMutationNode = makeNode(
      'src/lib/hooks/use-privileged-mutation.ts',
      { reportEditionRefusal: () => true },
    )
    const hotUtilNode = makeNode('src/lib/utils.ts', { cn: () => '' })
    const vendorNode = makeNode('node_modules/sonner/dist/index.mjs', {
      toast: {},
    })

    registerNode(evaluatedModules, staleMutationNode)
    registerNode(evaluatedModules, hotUtilNode)
    registerNode(evaluatedModules, vendorNode)

    const mockerReset = vi.fn()
    withFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      { reset: mockerReset },
    )

    resetFileModules()

    // In-place invalidation clears Vite's full node state (meta, map, imports, importers).
    expect(staleMutationNode.evaluated).toBe(false)
    expect(staleMutationNode.exports).toBeUndefined()
    expect(staleMutationNode.promise).toBeUndefined()
    expect(staleMutationNode.meta).toBeUndefined()
    expect(staleMutationNode.map).toBeUndefined()
    expect(staleMutationNode.imports.size).toBe(0)
    expect(staleMutationNode.importers.size).toBe(0)

    // Simulate a late-settling ModuleRunner directRequest from the finished file writing
    // back onto its captured module node reference.
    staleMutationNode.exports = { reportEditionRefusal: () => false }
    staleMutationNode.evaluated = true

    // Because the node was detached from every map, the next file cannot observe it.
    expect(
      evaluatedModules.idToModuleMap.get(staleMutationNode.id),
    ).toBeUndefined()
    expect(
      evaluatedModules.urlToIdModuleMap.get(staleMutationNode.url),
    ).toBeUndefined()
    expect(
      evaluatedModules.fileToModulesMap.get(staleMutationNode.file),
    ).toBeUndefined()

    // Hot immutable src modules and unmocked third-party packages remain cached.
    expect(evaluatedModules.idToModuleMap.get(hotUtilNode.id)).toBe(hotUtilNode)
    expect(hotUtilNode.evaluated).toBe(true)
    expect(evaluatedModules.idToModuleMap.get(vendorNode.id)).toBe(vendorNode)
    expect(vendorNode.evaluated).toBe(true)
    expect(mockerReset).toHaveBeenCalledTimes(1)
  })

  it('invalidates and detaches mocked modules registered in Vitest 4 singular registry and mockedIds', () => {
    const evaluatedModules = createFakeEvaluatedModules()
    const mockedHotNode = makeNode('src/lib/utils.ts', { cn: () => 'mocked' })
    const mockedVendorNode = makeNode('node_modules/sonner/dist/index.mjs', {
      toast: 'mocked',
    })
    const untouchedVendorNode = makeNode('node_modules/clsx/dist/clsx.mjs', {
      clsx: () => '',
    })

    registerNode(evaluatedModules, mockedHotNode)
    registerNode(evaluatedModules, mockedVendorNode)
    registerNode(evaluatedModules, untouchedVendorNode)

    const mockerReset = vi.fn()
    withFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      {
        registry: {
          keys: () => [mockedHotNode.url],
          values: () => [{ id: mockedHotNode.id, url: mockedHotNode.url }],
        },
        mockedIds: new Set([mockedVendorNode.id]),
        reset: mockerReset,
      },
    )

    resetFileModules()

    expect(mockedHotNode.evaluated).toBe(false)
    expect(evaluatedModules.idToModuleMap.get(mockedHotNode.id)).toBeUndefined()
    expect(mockedVendorNode.evaluated).toBe(false)
    expect(
      evaluatedModules.idToModuleMap.get(mockedVendorNode.id),
    ).toBeUndefined()
    expect(evaluatedModules.idToModuleMap.get(untouchedVendorNode.id)).toBe(
      untouchedVendorNode,
    )
    expect(untouchedVendorNode.evaluated).toBe(true)
    expect(mockerReset).toHaveBeenCalledTimes(1)
  })

  it('sweeps leaked src modules before a file starts while preserving setup modules', () => {
    const evaluatedModules = createFakeEvaluatedModules()
    const setupNode = makeNode('src/test/setup.ts', {})
    const fakeRouterNode = makeNode('src/test/fake-router.tsx', {})
    const leakedNode = makeNode('src/lib/hooks/use-privileged-mutation.ts', {
      reportEditionRefusal: () => false,
    })

    registerNode(evaluatedModules, setupNode)
    registerNode(evaluatedModules, fakeRouterNode)
    registerNode(evaluatedModules, leakedNode)

    const mockerReset = vi.fn()
    withFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      { reset: mockerReset },
    )

    resetFileModules({ preserveSetup: true })

    expect(evaluatedModules.idToModuleMap.get(leakedNode.id)).toBeUndefined()
    expect(leakedNode.evaluated).toBe(false)
    expect(evaluatedModules.idToModuleMap.get(setupNode.id)).toBe(setupNode)
    expect(setupNode.evaluated).toBe(true)
    expect(evaluatedModules.idToModuleMap.get(fakeRouterNode.id)).toBe(
      fakeRouterNode,
    )
    expect(fakeRouterNode.evaluated).toBe(true)
  })
})
