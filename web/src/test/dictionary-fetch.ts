// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The console fetches its non-English dictionaries by URL (lib/i18n/index.ts): the foundation's,
// edition nav fragments, and each feature's. In a test the URL is the source path and nothing
// serves it, so each one is served from its module on demand (./dictionary-files): Vite reads it,
// as it reads every source file, and no test file reads the tree through this (the disk-reader
// census, src/test/disk-reads.ts). English-only test files never import ./dictionary-files at all.
const RAW_FETCH_KEY = Symbol.for('olivares.vitest.rawFetch')
const DICT_FETCH_MARK = Symbol.for('olivares.vitest.dictFetch')

let dictionariesLoad: Promise<typeof import('./dictionary-files')> | undefined

/** Serves /src/.../*.json dictionary fetches from Vite's module loader on demand. */
export function installDictionaryFetch(): void {
  const g = globalThis as unknown as Record<symbol, unknown>
  const current = globalThis.fetch as
    (typeof fetch & { [DICT_FETCH_MARK]?: true }) | undefined
  if (current?.[DICT_FETCH_MARK]) return
  const rawFetch = (g[RAW_FETCH_KEY] as typeof fetch | undefined) ?? current
  if (!g[RAW_FETCH_KEY] && rawFetch) {
    g[RAW_FETCH_KEY] = rawFetch
  }
  const passThrough = rawFetch!
  const wrapped = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const href =
      typeof input === 'string'
        ? input
        : input instanceof URL
          ? input.href
          : input.url
    const dictionary =
      /\/src\/((?:lib\/i18n\/locales\/[a-z]{2}|features\/[^?]+\/i18n(?:\/[a-z]{2})?)\/[a-z]+\.json)(?:\?.*)?$/.exec(
        href,
      )
    if (!dictionary) return passThrough(input, init)
    const { dictionaries } = await (dictionariesLoad ??=
      import('./dictionary-files'))
    const load = dictionaries[`../${dictionary[1]}`]
    if (!load) return new Response(null, { status: 404 })
    return new Response(await load(), {
      headers: { 'content-type': 'application/json' },
    })
  }) as typeof fetch & { [DICT_FETCH_MARK]?: true }
  wrapped[DICT_FETCH_MARK] = true
  globalThis.fetch = wrapped
}
