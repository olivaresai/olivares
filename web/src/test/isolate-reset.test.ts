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
import { describe, expect, it, vi } from 'vitest'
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
  __vitest_worker__?: { rpc?: unknown }
  __vitest_mocker__?: unknown
}

// Vitest reads its own worker state from globalThis.__vitest_worker__ whenever it reports
// progress (`rpc().onTaskUpdate`), and it reports the start of the afterEach hooks before any
// of them runs. A fake left in place past the call is read there whenever more than 100 ms
// have passed since the last report (a loaded runner): an unhandled TypeError that turns the
// run red with every test passing, repeated at the end of each later file of the same
// worker. The fakes are installed for the synchronous call only, and restored before Vitest
// can run again.
function resetWithFakeVitestGlobals(
  worker: unknown,
  mocker: unknown,
  options?: Parameters<typeof resetFileModules>[0],
): void {
  const savedWorker = g.__vitest_worker__
  const savedMocker = g.__vitest_mocker__
  g.__vitest_worker__ = worker as typeof savedWorker
  g.__vitest_mocker__ = mocker
  try {
    resetFileModules(options)
  } finally {
    g.__vitest_worker__ = savedWorker
    g.__vitest_mocker__ = savedMocker
  }
}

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
    resetWithFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      { reset: mockerReset },
    )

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
    resetWithFakeVitestGlobals(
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
    resetWithFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      { reset: mockerReset },
      { preserveSetup: true },
    )

    expect(evaluatedModules.idToModuleMap.get(leakedNode.id)).toBeUndefined()
    expect(leakedNode.evaluated).toBe(false)
    expect(evaluatedModules.idToModuleMap.get(setupNode.id)).toBe(setupNode)
    expect(setupNode.evaluated).toBe(true)
    expect(evaluatedModules.idToModuleMap.get(fakeRouterNode.id)).toBe(
      fakeRouterNode,
    )
    expect(fakeRouterNode.evaluated).toBe(true)
  })

  // extensions.composition.test.ts mocks ./extension-routes and imports
  // e2e-visual/routes.ts, which sits beside src/, not under it. Only src/ was reset, so the next
  // file's registry.a11y-coverage.test.ts got the real router with the fixture's route lists.
  it('invalidates and detaches first-party modules outside src/ but keeps node_modules hot', () => {
    const evaluatedModules = createFakeEvaluatedModules()
    const firstParty = [
      makeNode('e2e-visual/routes.ts', { AUTH_ROUTES: ['/extension-fixture'] }),
      makeNode('e2e/browser-session.ts', { journeyShellLink: () => '' }),
      makeNode('eslint-rules/no-small-text.js', { default: {} }),
      makeNode('scripts/pwa-icons.mjs', { ICONS: [] }),
      makeNode('openapi/openapi.json', { default: {} }),
      makeNode('index.html?raw', { default: '' }),
    ]
    const vendorNode = makeNode('node_modules/sonner/dist/index.mjs', {
      toast: {},
    })
    const prebundledNode = makeNode('node_modules/.vite/vitest/deps/react.js', {
      default: {},
    })
    const outsideRootNode: FakeModuleNode = {
      ...makeNode('unused.ts', {}),
      id: '/elsewhere/lib/shared.ts',
      url: '/@fs/elsewhere/lib/shared.ts',
      file: '/elsewhere/lib/shared.ts',
    }
    for (const node of [
      ...firstParty,
      vendorNode,
      prebundledNode,
      outsideRootNode,
    ]) {
      registerNode(evaluatedModules, node)
    }

    resetWithFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      { reset: vi.fn() },
    )

    for (const node of firstParty) {
      expect(node.evaluated, node.id).toBe(false)
      expect(node.exports, node.id).toBeUndefined()
      expect(
        evaluatedModules.idToModuleMap.get(node.id),
        node.id,
      ).toBeUndefined()
      expect(
        evaluatedModules.urlToIdModuleMap.get(node.url),
        node.id,
      ).toBeUndefined()
      expect(
        evaluatedModules.fileToModulesMap.get(node.file),
        node.id,
      ).toBeUndefined()
    }
    for (const node of [vendorNode, prebundledNode, outsideRootNode]) {
      expect(evaluatedModules.idToModuleMap.get(node.id), node.id).toBe(node)
      expect(node.evaluated, node.id).toBe(true)
    }
  })

  it('does not take a sibling directory that shares the root as a prefix for the project', () => {
    const evaluatedModules = createFakeEvaluatedModules()
    const sibling: FakeModuleNode = {
      ...makeNode('unused.ts', {}),
      id: `${ROOT}-other/routes.ts`,
      url: '/@fs/repo/web-other/routes.ts',
      file: `${ROOT}-other/routes.ts`,
    }
    registerNode(evaluatedModules, sibling)

    resetWithFakeVitestGlobals(
      { config: { root: ROOT, isolate: false }, evaluatedModules },
      { reset: vi.fn() },
    )

    expect(evaluatedModules.idToModuleMap.get(sibling.id)).toBe(sibling)
    expect(sibling.evaluated).toBe(true)
  })

  it('gives Vitest its own worker state back before the test goes on', () => {
    const own = g.__vitest_worker__
    expect(own?.rpc).toBeDefined()
    resetWithFakeVitestGlobals(
      {
        config: { root: ROOT, isolate: false },
        evaluatedModules: createFakeEvaluatedModules(),
      },
      { reset: vi.fn() },
    )
    expect(g.__vitest_worker__).toBe(own)
  })
})
