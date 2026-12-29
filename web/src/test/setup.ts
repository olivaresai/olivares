// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Global test setup for vitest, for both environments (vite.config.ts, `test.projects`).
// Every file gets the engine tool table and the fake router reset. A file that runs in
// jsdom (every *.test.tsx, and a *.test.ts that says `// @vitest-environment jsdom`) also
// gets the browser setup: it registers jest-dom matchers and stubs the browser APIs jsdom
// does not implement but the UI relies on (matchMedia for the theme bootstrap,
// ResizeObserver + pointer capture + scrollIntoView for Radix). A *.test.ts file in Node
// loads none of that, so it pays neither for jsdom nor for the dictionaries.
// We assign through loose Record casts to add APIs the DOM lib types claim already
// exist (so a plain `in`/property access would not type-narrow correctly).
import { afterAll, afterEach, beforeEach, vi } from 'vitest'
import {
  detachClipboardStub,
  installDomIsolation,
  resetClipboardStub,
  resetDomBetweenFiles,
  resetFileModules,
} from './isolate-reset'

// The engine's tool table as the shell reads it (GET /v1/m/sessions/tools).
// modules/sessions/tools_api_test.go holds the fixture to the engine's answer; each test
// starts from it, so one that adds a tool row cannot leak it into the next.
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { setEngineTools } from '@/lib/api/sessions/engine-tools'
setEngineTools(engineTools.tools)
beforeEach(() => setEngineTools(engineTools.tools))

// The fake router's address is module state: a tab one test opens must not be where the
// next test starts (views keep their tab in the address).
import { fakeRouter } from './fake-router'
beforeEach(() => fakeRouter.reset())

// Sweep any mutable src module the prior file left, before this file's vi.mock calls and imports
// run: a file that fails to load never reaches the afterAll below.
resetFileModules({ preserveSetup: true })

let domCleanup: (() => void) | undefined
let resetQueryManagers: (() => void) | undefined
let clearBroadcastChannels: (() => void) | undefined

if (typeof window !== 'undefined') {
  ;(globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true
  const [
    ,
    { cleanup, configure },
    { onlineManager, focusManager },
    { installDictionaryFetch },
    i18nModule,
  ] = await Promise.all([
    import('@testing-library/jest-dom/vitest'),
    import('@testing-library/react'),
    import('@tanstack/react-query'),
    import('./dictionary-fetch'),
    import('@/lib/i18n'),
  ])
  domCleanup = cleanup
  resetQueryManagers = () => {
    onlineManager.setOnline(true)
    focusManager.setFocused(undefined)
  }
  resetQueryManagers()

  // ⛔ THE LIMIT THAT TRIGGERS IS NOT THE ONE YOU SEE. `vitest.config.ts` declares
  // `testTimeout: 90_000`, and that reads as "there are ninety seconds". There are not, for a
  // `findBy*`: testing-library brings its OWN clock, `asyncUtilTimeout`, which defaults to
  // **1000 ms**, and that is the one that decides. The two numbers coexist: one is written and the other is not.
  //
  // Measured on 2026-08-19: the `web` job of mainline-ci failed in
  // access-map-view.test.tsx with
  //
  //   Unable to find an element with the text: /step-up|verification/i
  //
  // while the SAME file passes 37/37 in the development repository's CI in 7.9 s. The message mentions time
  // nowhere, so it reads as "that screen does not render the ceremony" — a product defect —
  // when what happens is that the clock ran out on a loaded machine: several
  // self-hosted runners share a single host.
  //
  // 15 s instead of 1 s, and still far below the test's 90 s: 5 s ran out too (2026-12-29, a
  // view whose module was still loading). What it costs is that a test that REALLY fails
  // takes 15 s to fail instead of 1; what it saves is not reading a timing
  // flake as a UI regression, which is exactly the trade this tree
  // measured four times the same night with four other badly set limits.
  //
  // It affects the 139 test files that use findBy/waitFor: the defect was of the class, not
  // of this screen.
  configure({ asyncUtilTimeout: 15_000 })

  // The console fetches its non-English dictionaries by URL (lib/i18n/index.ts): the foundation's
  // and each feature's. Served lazily via ./dictionary-fetch so English-only files never parse
  // the dictionary glob map.
  installDictionaryFetch()

  // Initialize i18n once so components using useTranslation render real (English) copy.
  // English only: a file that reads another language calls withEveryLanguage()
  // (src/test/languages.ts) and pays for the other ten itself.
  await i18nModule.i18nReady

  afterEach(() => {
    cleanup()
    resetClipboardStub()
  })

  installDomIsolation()

  const win = window as unknown as Record<string, unknown>
  const proto = Element.prototype as unknown as Record<string, unknown>

  // Reset browser stubs unconditionally per file so viewport/observer/scroll spies from
  // one file (e.g. stubViewportWidth) never bleed into the next file in a reused worker.
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    configurable: true,
    value: (query: string) =>
      ({
        matches: false,
        media: query,
        onchange: null,
        addEventListener: () => {},
        removeEventListener: () => {},
        addListener: () => {},
        removeListener: () => {},
        dispatchEvent: () => false,
      }) as MediaQueryList,
  })

  win.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }

  // Node's global BroadcastChannel (node:worker_threads) delivers across every Vitest
  // worker thread in the process. Concurrent test files that mount <Providers> both open
  // BroadcastChannel('olivares.principal') via syncPrincipalAcrossTabs(), so one worker's
  // session clear/rotation ends another worker's session mid-test. Replace it per file
  // with an in-memory worker-local channel; tests that need custom scheduling (such as
  // cross-tab-principal.test.tsx) still override BroadcastChannel via vi.stubGlobal.
  const openChannels = new Set<LocalBroadcastChannel>()
  class LocalBroadcastChannel extends EventTarget {
    readonly name: string
    onmessage: ((event: MessageEvent) => void) | null = null
    onmessageerror: ((event: MessageEvent) => void) | null = null
    constructor(name: string) {
      super()
      this.name = String(name)
      openChannels.add(this)
    }
    postMessage(data: unknown): void {
      if (!openChannels.has(this)) return
      for (const other of openChannels) {
        if (other === this || other.name !== this.name) continue
        const copy = structuredClone(data)
        queueMicrotask(() => {
          if (!openChannels.has(other)) return
          const event = new MessageEvent('message', { data: copy })
          other.onmessage?.(event)
          other.dispatchEvent(event)
        })
      }
    }
    close(): void {
      openChannels.delete(this)
    }
  }
  clearBroadcastChannels = () => openChannels.clear()
  ;(globalThis as Record<string, unknown>).BroadcastChannel =
    LocalBroadcastChannel
  win.BroadcastChannel = LocalBroadcastChannel

  // Sigma.js subclasses WebGL2RenderingContext at module-load time to feature-detect
  // the GL context. jsdom has no WebGL, so the symbol is undefined and merely
  // IMPORTING sigma throws a ReferenceError. We stub the constructors so the module
  // loads; we still never instantiate a Sigma renderer in jsdom (no real GL) — the
  // renderer's tests exercise the pure graphology builder, not the canvas.
  if (typeof win.WebGL2RenderingContext !== 'function') {
    win.WebGL2RenderingContext = class {}
  }
  if (typeof win.WebGLRenderingContext !== 'function') {
    win.WebGLRenderingContext = class {}
  }

  // jsdom has no layout engine; the UI calls these as no-ops. Fresh vi.fn() per file so
  // call counts never carry across files.
  proto.scrollIntoView = vi.fn()
  proto.hasPointerCapture = vi.fn(() => false)
  proto.setPointerCapture = vi.fn()
  proto.releasePointerCapture = vi.fn()

  // CodeMirror 6 measures text by calling getClientRects() on a Range; jsdom has no
  // layout engine and ships no Range.getClientRects, so CM's measure pass throws
  // `textRange(...).getClientRects is not a function`. The throw fires from a queued
  // requestAnimationFrame that can outlive the test that mounted the editor, surfacing
  // as an unhandled error that fails the whole run. Shim the two Range measurement
  // methods to benign empties (same philosophy as the layout no-ops above) so CM's
  // measure is a no-op under jsdom instead of a crash. We never assert pixel layout.
  const rangeProto = Range.prototype as unknown as Record<string, unknown>
  const emptyRectList = {
    length: 0,
    item: () => null,
    *[Symbol.iterator]() {},
  } as unknown as DOMRectList
  rangeProto.getClientRects = () => emptyRectList
  rangeProto.getBoundingClientRect = () =>
    ({
      x: 0,
      y: 0,
      width: 0,
      height: 0,
      top: 0,
      right: 0,
      bottom: 0,
      left: 0,
      toJSON: () => ({}),
    }) as DOMRect
}

afterAll(async () => {
  domCleanup?.()
  // A view this file loaded with React.lazy may still be loading, and nothing awaits it. Let every
  // import in flight end here: one that outlived the reset below would go on in a later file's module
  // graph, bound to the real modules that file mocks (setup.late-import.test.ts). An import that
  // never settles fails this hook, in the file that started it.
  await vi.dynamicImportSettled()
  clearBroadcastChannels?.()
  detachClipboardStub()
  resetQueryManagers?.()
  // Restore spies before real timers so a spy over a fake timer never restores the fake one.
  vi.restoreAllMocks()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
  resetDomBetweenFiles()
  resetFileModules()
})
