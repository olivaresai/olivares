// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Per-file isolation inside long-lived worker threads (`pool: 'threads'`, `isolate: false`).
//
// Reusing worker threads keeps `jsdom`, V8 JIT code, English foundation i18n resources, and
// unmocked third-party packages (`react`, `react-dom`, `@testing-library/*`, `lucide-react`,
// `@radix-ui/*`, `@tanstack/*`, `i18next`, `zod`, `zustand`) hot across all 1,100+ test files
// instead of respawning a worker and rebuilding JSDOM for every file. Between files, this
// module restores full per-file isolation:
//   1. Resets DOM, storage, cookies, selection, viewport/navigator/document overrides, and
//      URL history while keeping React / Testing Library's one-time document listeners intact.
//   2. Resets shared library singletons (i18n feature/language state, TanStack Query
//      onlineManager/focusManager), clears every `vi.mock` registration, and invalidates
//      all non-immutable `src/` modules, every other first-party module under the project
//      root outside `node_modules/` (e2e-visual/, e2e/, scripts/, …), plus any mocked
//      third-party modules in Vitest's module runner so module state and mocks never leak
//      from one file to the next.
const DOM_ISOLATION_KEY = Symbol.for('olivares.vitest.domIsolation')
const DEFAULT_URL = 'http://localhost:3000/'

interface ClipboardStubController {
  resetClipboardStub?: () => void
  detachClipboardStub?: () => void
}

function findClipboardStubControl(): ClipboardStubController | undefined {
  if (typeof navigator === 'undefined') return undefined
  // Read via Reflect.get so clipboard-owners.census.test.ts keeps enforcing that no product
  // code reads the browser clipboard directly while tests detach user-event's clipboard stub.
  const clip = Reflect.get(navigator, 'clipboard') as unknown as
    Record<symbol, unknown> | undefined
  if (!clip || typeof clip !== 'object') return undefined
  for (const sym of Object.getOwnPropertySymbols(clip)) {
    const ctrl = clip[sym] as ClipboardStubController | undefined
    if (typeof ctrl?.resetClipboardStub === 'function') return ctrl
  }
  return undefined
}

/** Resets @testing-library/user-event's clipboard stub between tests in reused workers. */
export function resetClipboardStub(): void {
  findClipboardStubControl()?.resetClipboardStub?.()
}

/** Detaches @testing-library/user-event's clipboard stub between files in reused workers. */
export function detachClipboardStub(): void {
  findClipboardStubControl()?.detachClipboardStub?.()
}

interface DomIsolationState {
  baseWindowKeys: Set<string>
  fastGetComputedStyle: typeof window.getComputedStyle
  globalTimers: {
    setTimeout: typeof globalThis.setTimeout
    clearTimeout: typeof globalThis.clearTimeout
    setInterval: typeof globalThis.setInterval
    clearInterval: typeof globalThis.clearInterval
    Date: typeof globalThis.Date
  }
  windowTimers: {
    setTimeout: typeof window.setTimeout
    clearTimeout: typeof window.clearTimeout
    setInterval: typeof window.setInterval
    clearInterval: typeof window.clearInterval
    Date: typeof window.Date
    requestAnimationFrame: typeof window.requestAnimationFrame
    cancelAnimationFrame: typeof window.cancelAnimationFrame
  }
}

const NON_RENDERED_TAGS = new Set([
  'HEAD',
  'LINK',
  'META',
  'NOSCRIPT',
  'SCRIPT',
  'STYLE',
  'TEMPLATE',
  'TITLE',
])

const INLINE_TAGS = new Set([
  'A',
  'ABBR',
  'B',
  'BDI',
  'BDO',
  'BR',
  'BUTTON',
  'CITE',
  'CODE',
  'DATA',
  'DEL',
  'DFN',
  'EM',
  'I',
  'IMG',
  'INPUT',
  'INS',
  'KBD',
  'LABEL',
  'MARK',
  'METER',
  'OUTPUT',
  'PROGRESS',
  'Q',
  'S',
  'SAMP',
  'SELECT',
  'SMALL',
  'SPAN',
  'STRONG',
  'SUB',
  'SUP',
  'SVG',
  'TEXTAREA',
  'TIME',
  'U',
  'VAR',
])

const PRESERVED_WINDOW_KEYS = new Set([
  'BroadcastChannel',
  'matchMedia',
  'ResizeObserver',
  'WebGL2RenderingContext',
  'WebGLRenderingContext',
  'getComputedStyle',
  'IS_REACT_ACT_ENVIRONMENT',
])

function createFastGetComputedStyle(
  origGetComputedStyle: typeof window.getComputedStyle,
): typeof window.getComputedStyle {
  const fastComputedStyle = (elt: Element): CSSStyleDeclaration => {
    const inline = (elt as HTMLElement).style
    const computeDisplay = () => {
      const d = inline?.display
      if (d) return d
      if (
        elt.hasAttribute('hidden') ||
        NON_RENDERED_TAGS.has(elt.tagName) ||
        (elt.tagName === 'INPUT' && (elt as HTMLInputElement).type === 'hidden')
      ) {
        return 'none'
      }
      if (INLINE_TAGS.has(elt.tagName)) return 'inline'
      return 'block'
    }
    const computeInherited = (
      prop: 'visibility' | 'pointerEvents' | 'direction',
      fallback: string,
    ) => {
      let cur: Element | null = elt
      while (cur) {
        const val = (cur as HTMLElement).style?.[prop]
        if (val) return val
        if (prop === 'direction') {
          const dir = cur.getAttribute('dir')
          if (dir === 'rtl' || dir === 'ltr') return dir
        }
        cur = cur.parentElement
      }
      return fallback
    }
    const computeCustomProp = (name: string) => {
      let cur: Element | null = elt
      while (cur) {
        const val = (cur as HTMLElement).style?.getPropertyValue(name)
        if (val) return val
        cur = cur.parentElement
      }
      return ''
    }
    const base: Record<string, unknown> = {
      get display() {
        return computeDisplay()
      },
      get visibility() {
        return computeInherited('visibility', 'visible')
      },
      get pointerEvents() {
        return computeInherited('pointerEvents', 'auto')
      },
      get opacity() {
        return inline?.opacity || '1'
      },
      get direction() {
        return computeInherited('direction', 'ltr')
      },
      get animationName() {
        return inline?.animationName || 'none'
      },
      get overflow() {
        return inline?.overflow || 'visible'
      },
      get overflowX() {
        return inline?.overflowX || inline?.overflow || 'visible'
      },
      get overflowY() {
        return inline?.overflowY || inline?.overflow || 'visible'
      },
      getPropertyValue(prop: string): string {
        if (prop === 'display') return computeDisplay()
        if (prop === 'visibility')
          return computeInherited('visibility', 'visible')
        if (prop === 'pointer-events')
          return computeInherited('pointerEvents', 'auto')
        if (prop === 'opacity') return inline?.opacity || '1'
        if (prop === 'direction') return computeInherited('direction', 'ltr')
        if (prop === 'animation-name') return inline?.animationName || 'none'
        if (prop === 'overflow') return inline?.overflow || 'visible'
        if (prop === 'overflow-x')
          return inline?.overflowX || inline?.overflow || 'visible'
        if (prop === 'overflow-y')
          return inline?.overflowY || inline?.overflow || 'visible'
        if (prop.startsWith('--')) return computeCustomProp(prop)
        return inline?.getPropertyValue(prop) ?? ''
      },
    }
    return new Proxy(base, {
      get(target, prop, receiver) {
        if (prop in target) return Reflect.get(target, prop, receiver)
        if (typeof prop === 'string' && inline) {
          const val = (inline as unknown as Record<string, unknown>)[prop]
          return typeof val === 'function' ? val.bind(inline) : (val ?? '')
        }
        return ''
      },
    }) as unknown as CSSStyleDeclaration
  }

  return ((elt: Element, pseudoElt?: string | null) => {
    if (
      pseudoElt ||
      document.styleSheets.length > 0 ||
      !(elt instanceof Element)
    ) {
      return origGetComputedStyle(elt, pseudoElt)
    }
    return fastComputedStyle(elt)
  }) as typeof window.getComputedStyle
}

/** Installs fast getComputedStyle and snapshots baseline window keys once per JSDOM worker. */
export function installDomIsolation(): void {
  if (typeof window === 'undefined') return
  const winRecord = window as unknown as Record<symbol, DomIsolationState>
  let state = winRecord[DOM_ISOLATION_KEY]
  if (!state) {
    const origGetComputedStyle = window.getComputedStyle.bind(window)
    const fastGetComputedStyle =
      createFastGetComputedStyle(origGetComputedStyle)

    state = {
      baseWindowKeys: new Set(Object.getOwnPropertyNames(window)),
      fastGetComputedStyle,
      globalTimers: {
        setTimeout: globalThis.setTimeout,
        clearTimeout: globalThis.clearTimeout,
        setInterval: globalThis.setInterval,
        clearInterval: globalThis.clearInterval,
        Date: globalThis.Date,
      },
      windowTimers: {
        setTimeout: window.setTimeout,
        clearTimeout: window.clearTimeout,
        setInterval: window.setInterval,
        clearInterval: window.clearInterval,
        Date: window.Date,
        requestAnimationFrame: window.requestAnimationFrame,
        cancelAnimationFrame: window.cancelAnimationFrame,
      },
    }
    winRecord[DOM_ISOLATION_KEY] = state
  }
  window.getComputedStyle = state.fastGetComputedStyle
}

function removeAllAttributes(el: Element | null): void {
  if (!el) return
  for (let i = el.attributes.length - 1; i >= 0; i--) {
    const attr = el.attributes[i]
    if (attr) el.removeAttribute(attr.name)
  }
}

function clearCookies(doc: Document): void {
  const raw = doc.cookie
  if (!raw) return
  for (const part of raw.split(';')) {
    const name = part.split('=')[0]?.trim()
    if (name) {
      doc.cookie = `${name}=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/`
    }
  }
}

function deleteOwnIfConfigurable(obj: object, prop: string): void {
  const desc = Object.getOwnPropertyDescriptor(obj, prop)
  if (desc?.configurable) {
    delete (obj as Record<string, unknown>)[prop]
  }
}

/** Resets JSDOM state between test files in a reused worker thread. */
export function resetDomBetweenFiles(): void {
  if (typeof window === 'undefined') return
  const state = (window as unknown as Record<symbol, DomIsolationState>)[
    DOM_ISOLATION_KEY
  ]

  document.head?.replaceChildren()
  document.body?.replaceChildren()
  document.title = ''
  removeAllAttributes(document.documentElement)
  removeAllAttributes(document.head)
  removeAllAttributes(document.body)
  if (document.documentElement) document.documentElement.style.cssText = ''
  if (document.body) document.body.style.cssText = ''
  clearCookies(document)
  try {
    window.getSelection()?.removeAllRanges()
  } catch {
    // Ignore selection cleanup failures.
  }
  deleteOwnIfConfigurable(navigator, 'clipboard')
  deleteOwnIfConfigurable(document, 'visibilityState')
  deleteOwnIfConfigurable(document, 'hidden')
  deleteOwnIfConfigurable(window, 'IntersectionObserver')
  try {
    Object.defineProperty(window, 'innerWidth', {
      writable: true,
      configurable: true,
      value: 1024,
    })
    Object.defineProperty(window, 'innerHeight', {
      writable: true,
      configurable: true,
      value: 768,
    })
  } catch {
    // Ignore if non-configurable.
  }
  try {
    window.localStorage.clear()
  } catch {
    // Ignore if a test replaced localStorage with a throwing stub.
  }
  try {
    window.sessionStorage.clear()
  } catch {
    // Ignore if a test replaced sessionStorage with a throwing stub.
  }
  if (window.location.href !== DEFAULT_URL) {
    try {
      window.history.replaceState(null, '', DEFAULT_URL)
    } catch {
      // Ignore if a test modified origin.
    }
  }
  if (state) {
    for (const key of Object.getOwnPropertyNames(window)) {
      if (state.baseWindowKeys.has(key) || PRESERVED_WINDOW_KEYS.has(key)) {
        continue
      }
      deleteOwnIfConfigurable(window, key)
    }
    window.getComputedStyle = state.fastGetComputedStyle
    // Restore pristine native timer globals so a spy restored after fake timers
    // can never leave a dead fake setTimeout/Date behind for the next file.
    globalThis.setTimeout = state.globalTimers.setTimeout
    globalThis.clearTimeout = state.globalTimers.clearTimeout
    globalThis.setInterval = state.globalTimers.setInterval
    globalThis.clearInterval = state.globalTimers.clearInterval
    globalThis.Date = state.globalTimers.Date
    window.setTimeout = state.windowTimers.setTimeout
    window.clearTimeout = state.windowTimers.clearTimeout
    window.setInterval = state.windowTimers.setInterval
    window.clearInterval = state.windowTimers.clearInterval
    window.Date = state.windowTimers.Date
    window.requestAnimationFrame = state.windowTimers.requestAnimationFrame
    window.cancelAnimationFrame = state.windowTimers.cancelAnimationFrame
  }
}

interface EvaluatedModuleNode {
  id?: string
  url?: string
  file?: string | null
  meta?: unknown
  map?: unknown
  promise?: unknown
  exports?: unknown
  evaluated?: boolean
  imports?: Set<string>
  importers?: Set<string>
}

interface VitestWorkerLike {
  config?: { root?: string; isolate?: boolean }
  evaluatedModules?: {
    idToModuleMap?: Map<string, EvaluatedModuleNode>
    urlToIdModuleMap?: Map<string, EvaluatedModuleNode>
    fileToModulesMap?: Map<string, Set<EvaluatedModuleNode>>
  }
}

interface VitestMockerRegistryLike {
  values?: () => Iterable<{ id?: string; url?: string; raw?: string }>
  keys?: () => Iterable<string>
}

interface VitestMockerLike {
  registry?: VitestMockerRegistryLike
  registries?: Map<string, VitestMockerRegistryLike>
  mockedIds?: Iterable<string>
  reset?: () => void
}

const HOT_IMMUTABLE_SRC = new Set([
  'lib/i18n/index.ts',
  'lib/preference-storage.ts',
  'lib/i18n/dictionary-urls.ts',
  'lib/utils.ts',
  'features/agentops/engine-tools.fixture.json',
  'test/dictionary-files.ts',
  'components/ui/avatar.tsx',
  'components/ui/badge.tsx',
  'components/ui/card.tsx',
  'components/ui/input.tsx',
  'components/ui/label.tsx',
  'components/ui/portal-container.tsx',
  'components/ui/popover.tsx',
  'components/ui/scroll-area.tsx',
  'components/ui/separator.tsx',
  'components/ui/skeleton.tsx',
  'components/ui/tooltip.tsx',
])

function isHotImmutableSrc(normalized: string, srcPrefix: string): boolean {
  const rel = normalized.slice(normalized.indexOf(srcPrefix) + srcPrefix.length)
  const clean = rel.split('?')[0] ?? rel
  if (HOT_IMMUTABLE_SRC.has(clean)) return true
  if (clean.startsWith('lib/i18n/locales/en/') && clean.endsWith('.json')) {
    return true
  }
  if (/^features\/[^/]+\/i18n\/en\/nav\.json$/.test(clean)) return true
  return false
}

// The singletons reset between files, by module path under src/ and the export that resets
// them. Both modules are in HOT_IMMUTABLE_SRC, so the worker keeps one evaluated instance of
// each; the reset reaches that very instance through the worker's module map. Nothing is
// imported for it: a Node-environment file never loads i18n. A file that mocks one of these
// modules has its real module invalidated below, so the next file evaluates it afresh.
const SINGLETON_RESETS: ReadonlyArray<readonly [string, string]> = [
  ['lib/i18n/index.ts', 'resetI18nForTests'],
  ['lib/preference-storage.ts', 'resetPreferenceStorageForTests'],
]

function resetSingletons(worker: VitestWorkerLike): void {
  const idMap = worker.evaluatedModules?.idToModuleMap
  if (!idMap) return
  const root = worker.config?.root?.replace(/\\/g, '/').replace(/\/$/, '')
  const srcPrefix = root ? `${root}/src/` : '/src/'
  for (const [id, node] of idMap) {
    if (!node.evaluated || !node.exports) continue
    const normalized = id.replace(/\\/g, '/').split('?')[0] ?? id
    if (normalized.startsWith('mock:')) continue
    for (const [path, name] of SINGLETON_RESETS) {
      if (!normalized.endsWith(`${srcPrefix}${path}`)) continue
      const reset = (node.exports as Record<string, unknown>)[name]
      if (typeof reset === 'function') (reset as () => void)()
    }
  }
}

const SETUP_PRESERVED_SRC = new Set([
  'test/disk-reads.ts',
  'test/isolate-reset.ts',
  'test/setup.ts',
  'test/fake-router.tsx',
  'lib/api/sessions/engine-tools.ts',
])

function isSetupPreservedSrc(normalized: string, srcPrefix: string): boolean {
  const rel = normalized.slice(normalized.indexOf(srcPrefix) + srcPrefix.length)
  const clean = rel.split('?')[0] ?? rel
  return SETUP_PRESERVED_SRC.has(clean)
}

// A module of the project beside src/ (e2e-visual/routes.ts, e2e/, eslint-rules/, scripts/,
// openapi/openapi.json, index.html?raw) is as much the file's own as one under src/: it can
// read a module the file mocks, so it is reset with it (e2e-visual/routes.ts once kept the
// route lists of extensions.composition.test.ts's mock into registry.a11y-coverage.test.ts).
// Third-party packages and Vite's pre-bundled deps live under node_modules/ and stay hot.
function isFirstPartyOutsideSrc(
  normalized: string,
  rootPrefix: string | undefined,
): boolean {
  if (!rootPrefix || !normalized.includes(rootPrefix)) return false
  return !normalized.includes('/node_modules/')
}

function collectRegistryMockedIds(
  registry: VitestMockerRegistryLike | undefined,
  out: Set<string>,
): void {
  if (!registry) return
  if (registry.keys) {
    for (const k of registry.keys()) out.add(k)
  }
  if (registry.values) {
    for (const entry of registry.values()) {
      if (entry.id) out.add(entry.id)
      if (entry.url) out.add(entry.url)
    }
  }
}

/**
 * Resets shared library singletons (i18n, preferenceStorage), clears all `vi.mock`
 * registrations, and invalidates and detaches every mutable `src/` module, every other
 * first-party module under the project root (e2e-visual/, e2e/, scripts/, …) and any mocked
 * third-party module, while keeping unmocked `node_modules/`, Vite pre-bundled deps, and
 * immutable English foundation i18n modules hot in the worker thread's module cache.
 *
 * A file ends with no import in flight: setup.ts awaits `vi.dynamicImportSettled()` before this.
 * Detaching the reset nodes from Vite's module maps keeps a late import from writing stale
 * unmocked exports back into them, but not from adding a node for each module it still has to load.
 */
export function resetFileModules(options?: { preserveSetup?: boolean }): void {
  const preserveSetup = options?.preserveSetup === true
  const g = globalThis as unknown as {
    __vitest_worker__?: VitestWorkerLike
    __vitest_mocker__?: VitestMockerLike
  }
  const worker = g.__vitest_worker__
  if (!worker || worker.config?.isolate !== false) return

  if (!preserveSetup) resetSingletons(worker)

  const mocker = g.__vitest_mocker__
  const mockedIds = new Set<string>()
  collectRegistryMockedIds(mocker?.registry, mockedIds)
  if (mocker?.registries) {
    for (const registry of mocker.registries.values()) {
      collectRegistryMockedIds(registry, mockedIds)
    }
  }
  if (mocker?.mockedIds) {
    for (const id of mocker.mockedIds) mockedIds.add(id)
  }
  mocker?.reset?.()

  const evaluatedModules = worker.evaluatedModules
  const idMap = evaluatedModules?.idToModuleMap
  if (!idMap) return

  const root = worker.config?.root?.replace(/\\/g, '/').replace(/\/$/, '')
  const srcPrefix = root ? `${root}/src/` : '/src/'
  const rootPrefix = root ? `${root}/` : undefined

  const isMocked = (id: string, node: EvaluatedModuleNode) => {
    if (mockedIds.size === 0) return false
    if (mockedIds.has(id)) return true
    if (node.url && mockedIds.has(node.url)) return true
    if (node.file && mockedIds.has(node.file)) return true
    return false
  }

  const resetIds: string[] = []
  const resetNodes = new Set<EvaluatedModuleNode>()

  for (const [id, node] of idMap) {
    const normalized = id.replace(/\\/g, '/')
    const mocked = isMocked(id, node)
    const inSrc = normalized.includes(srcPrefix)
    const inProject = inSrc || isFirstPartyOutsideSrc(normalized, rootPrefix)
    const preserved =
      !mocked &&
      inSrc &&
      (isHotImmutableSrc(normalized, srcPrefix) ||
        (preserveSetup && isSetupPreservedSrc(normalized, srcPrefix)))
    const shouldReset =
      normalized.startsWith('mock:') || mocked || (inProject && !preserved)
    if (!shouldReset) continue
    node.meta = undefined
    node.map = undefined
    node.promise = undefined
    node.exports = undefined
    node.evaluated = false
    node.imports?.clear()
    node.importers?.clear()
    resetIds.push(id)
    resetNodes.add(node)
  }

  for (const id of resetIds) idMap.delete(id)

  const urlMap = evaluatedModules.urlToIdModuleMap
  if (urlMap && resetNodes.size > 0) {
    for (const [url, node] of urlMap) {
      if (resetNodes.has(node)) urlMap.delete(url)
    }
  }

  const fileMap = evaluatedModules.fileToModulesMap
  if (fileMap && resetNodes.size > 0) {
    for (const node of resetNodes) {
      if (!node.file) continue
      const nodes = fileMap.get(node.file)
      if (!nodes) continue
      nodes.delete(node)
      if (nodes.size === 0) fileMap.delete(node.file)
    }
  }
}
