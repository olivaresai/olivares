// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// An invitation link's token stayed readable in the address bar for about 2 s after the link
// opened (measured on a recorded walk): the page that scrubbed it is a lazily loaded route, so
// the token stayed in the address, the tab's history entry and the router's state until that
// chunk had loaded. The document's first script now takes it out. These cases run THAT script,
// as shipped in index.html, on each link that carries a credential.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'
import { CREDENTIAL_PARAM, urlCredential } from './url-credential'

const html = readFileSync(join(__dirname, '../../index.html'), 'utf8')
const tag =
  /<script nonce="__CSP_NONCE__" data-url-credential>([\s\S]*?)<\/script>/
const firstScript = tag.exec(html)?.[1]

// Opens address and runs the document's first script; returns how many entries the tab's
// history had before that script ran.
function openLink(address: string): number {
  window.history.replaceState(null, '', address)
  const entries = window.history.length
  // eslint-disable-next-line @typescript-eslint/no-implied-eval
  new Function(firstScript as string)()
  return entries
}

afterEach(() => {
  delete window.__olivaresUrlCredential
  window.history.replaceState(null, '', '/')
})

describe("a link's credential leaves the address before anything loads (index.html)", () => {
  it('is the first script of the document, ahead of every fetch and every other script', () => {
    expect(firstScript).toBeTruthy()
    const head = html.slice(html.indexOf('<head>'), html.indexOf('</head>'))
    const at = head.indexOf(
      '<script nonce="__CSP_NONCE__" data-url-credential>',
    )
    expect(at).toBeGreaterThan(0)
    // Nothing the document fetches or runs comes before it: no link, no other script.
    expect(head.slice(0, at)).not.toMatch(/<link\b|<script\b|<style\b/)
    // The module bundle comes after the whole head.
    expect(html.indexOf('<script type="module"')).toBeGreaterThan(
      html.indexOf('</head>'),
    )
  })

  it.each([
    ['/setup#token=olst_FROMTHELINK', '/setup', 'olst_FROMTHELINK'],
    [
      '/accept-invite#token=olvi_sel_secret',
      '/accept-invite',
      'olvi_sel_secret',
    ],
    ['/pair#pair=private-one-time-token', '/pair', 'private-one-time-token'],
    // An invitation issued before the fragment carried it in the query.
    [
      '/accept-invite?token=olvi_old_secret',
      '/accept-invite',
      'olvi_old_secret',
    ],
    // A trailing slash names the same page.
    ['/setup/#token=olst_FROMTHELINK', '/setup', 'olst_FROMTHELINK'],
  ] as const)(
    '%s: the address is bare at once, the page gets the credential',
    (address, path, value) => {
      const entries = openLink(address)
      // Synchronously, before the bundle is fetched and before the first paint.
      expect(window.location.hash).toBe('')
      expect(window.location.search).toBe('')
      expect(window.location.pathname).toBe(path)
      expect(window.location.href).not.toContain(value)
      expect(document.URL).not.toContain(value)
      // A replace, not a push: Back does not return to an address with the credential.
      expect(window.history.length).toBe(entries)
      // Handed to the page once, then held by nothing else.
      expect(urlCredential(path)).toBe(value)
      expect(window.__olivaresUrlCredential).toBeUndefined()
      expect(urlCredential(path)).toBe('')
    },
  )

  it('leaves every other address as it is', () => {
    openLink('/sessions?tab=open#recent')
    expect(
      window.location.pathname + window.location.search + window.location.hash,
    ).toBe('/sessions?tab=open#recent')
    expect(window.__olivaresUrlCredential).toBeUndefined()
  })

  it('hands a credential only to the page it belongs to', () => {
    openLink('/setup#token=olst_FROMTHELINK')
    expect(urlCredential('/accept-invite')).toBe('')
    expect(window.__olivaresUrlCredential).toBeUndefined()
  })

  it('names the same pages and fragment names as the module', () => {
    const table = /var PARAM = (\{[^}]*\})/.exec(firstScript as string)?.[1]
    // eslint-disable-next-line @typescript-eslint/no-implied-eval
    expect(new Function(`return ${table}`)()).toEqual(CREDENTIAL_PARAM)
  })

  it('reads and scrubs the address itself when the first script did not run', () => {
    window.history.replaceState(null, '', '/pair#pair=private-one-time-token')
    expect(urlCredential('/pair')).toBe('private-one-time-token')
    expect(window.location.hash).toBe('')
  })
})
