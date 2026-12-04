// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The single-use credential a link carries in its address: the setup token (/setup#token=),
// an invitation (/accept-invite#token=) and a pairing (/pair#pair=). The document's first
// script (index.html, data-url-credential) takes it out of the address before the bundle
// loads or anything paints and leaves it in the page's memory (a window property, never
// storage) until the page asks for it here. Nothing writes it to storage, a log, a query
// string or the router.

/** The page each credential belongs to and its name in the fragment. MUST stay identical to
 *  the table of the data-url-credential script in index.html. */
export const CREDENTIAL_PARAM = {
  '/setup': 'token',
  '/accept-invite': 'token',
  '/pair': 'pair',
} as const

export type CredentialPath = keyof typeof CREDENTIAL_PARAM

declare global {
  interface Window {
    __olivaresUrlCredential?: { path: string; value: string }
  }
}

// The address still carries the credential (the first script did not run: a test, or a
// browser that refused the rewrite): read it, and replace the address with the bare path.
function readAddress(path: CredentialPath): string {
  if (window.location.pathname.replace(/\/+$/, '') !== path) return ''
  const name = CREDENTIAL_PARAM[path]
  const fromHash = new URLSearchParams(window.location.hash.slice(1)).get(name)
  const fromQuery =
    path === '/accept-invite'
      ? new URLSearchParams(window.location.search).get(name)
      : null
  if (window.location.hash || fromQuery !== null)
    window.history.replaceState(window.history.state, '', path)
  return fromHash || fromQuery || ''
}

/** The credential the link to path carried, or '' when it carried none. It is handed over
 *  once: the page keeps it in its own state (useState keeps the first answer), and nothing
 *  else holds it after that. */
export function urlCredential(path: CredentialPath): string {
  const stash = window.__olivaresUrlCredential
  if (stash !== undefined) {
    delete window.__olivaresUrlCredential
    if (stash.path === path && typeof stash.value === 'string')
      return stash.value
  }
  return readAddress(path)
}
