// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// Every address the Tools fold retired, and where it lands now. Area A2, row 2.2 (one page per
// concept, old routes redirect) adds the three provider pages and /agentops, which rendered
// AI tools and Sessions under a second name.
// Each
// one redirects through the real route tree, keeping the query it carried and the anchor;
// a bookmark or a runbook link opens the place that holds the page now, never a 404.
import { createMemoryHistory, createRouter } from '@tanstack/react-router'
import { describe, expect, it } from 'vitest'
import { routeTree } from './routes'

const OLD_URLS: readonly {
  from: string
  path: string
  search?: Record<string, string>
  hash?: string
}[] = [
  // Provider keys left Models for AI tools, which every reader of them may open: the
  // references for one who cannot open Providers, else a line leading there.
  {
    from: '/models?tab=keys',
    path: '/agent-tools',
    hash: 'provider-key-references',
  },
  // MCP servers: one destination, MCP & skills' Servers tab (the gateway and the catalog).
  { from: '/mcp-servers', path: '/capabilities', search: { tab: 'servers' } },
  {
    from: '/mcp-servers?server=github#trust',
    path: '/capabilities',
    search: { tab: 'servers', server: 'github' },
    hash: 'trust',
  },
  {
    from: '/console?tab=mcpGateway',
    path: '/capabilities',
    search: { tab: 'servers' },
  },
  // The provider account, profile and binding pages were AI tools under three more names: one
  // concept, one page. The query and the anchor ride along.
  { from: '/provider-accounts', path: '/agent-tools' },
  { from: '/provider-profiles', path: '/agent-tools' },
  { from: '/provider-bindings', path: '/agent-tools' },
  {
    from: '/provider-accounts?account=a1#bindings',
    path: '/agent-tools',
    search: { account: 'a1' },
    hash: 'bindings',
  },
  // /agentops was Sessions under a second name.
  { from: '/agentops', path: '/sessions' },
  {
    from: '/agentops?session=s1',
    path: '/sessions',
    search: { session: 's1' },
  },
  // Skills: one destination, MCP & skills' Skills tab (the pack catalog and what was found).
  { from: '/skills', path: '/capabilities', search: { tab: 'skills' } },
  {
    from: '/skills?pack=p1',
    path: '/capabilities',
    search: { tab: 'skills', pack: 'p1' },
  },
]

async function land(from: string) {
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [from] }),
  })
  await router.load()
  return router.state.location
}

describe('the addresses the Tools fold retired', () => {
  for (const row of OLD_URLS)
    it(`${row.from} lands on ${row.path}`, async () => {
      const at = await land(row.from)
      expect(at.pathname).toBe(row.path)
      if (row.search)
        expect(at.search).toEqual(expect.objectContaining(row.search))
      if (row.hash) expect(at.hash).toBe(row.hash)
    })
})

/**
 * People is one page (CONCEPT §1.1): the sections of its old second navigation live where
 * their concept does, and each old `/identity?tab=…` lands there, at the section's anchor,
 * keeping the rest of the query and replacing the old entry. People itself keeps its address.
 */
const PEOPLE_SECTIONS: readonly {
  tab: string
  path: string
  search?: Record<string, string>
  hash?: string
}[] = [
  {
    tab: 'sso',
    path: '/settings',
    search: { section: 'signIn' },
    hash: 'single-sign-on',
  },
  {
    tab: 'federation',
    path: '/settings',
    search: { section: 'signIn' },
    hash: 'single-sign-on',
  },
  {
    tab: 'login',
    path: '/settings',
    search: { section: 'signIn' },
    hash: 'privileged-login',
  },
  {
    tab: 'totp',
    path: '/settings',
    search: { section: 'signIn' },
    hash: 'authenticator-app',
  },
  {
    tab: 'apiKeys',
    path: '/settings',
    search: { section: 'signIn' },
    hash: 'api-keys',
  },
  {
    tab: 'roles',
    path: '/permissions',
    search: { tab: 'policies' },
    hash: 'delegation',
  },
  { tab: 'inventory', path: '/identities' },
  {
    tab: 'mcp',
    path: '/capabilities',
    search: { tab: 'servers' },
    hash: 'tool-sign-in',
  },
]

describe('the sections People held', () => {
  for (const row of PEOPLE_SECTIONS)
    it(`/identity?tab=${row.tab} lands on ${row.path}`, async () => {
      const at = await land(`/identity?tab=${row.tab}&focus=svc_pool`)
      expect(at.pathname).toBe(row.path)
      expect(at.search).toEqual({ ...row.search, focus: 'svc_pool' })
      if (row.hash) expect(at.hash).toBe(row.hash)
    })

  it.each(['/identity', '/identity?tab=people'])(
    '%s stays on People',
    async (from) => {
      const at = await land(from)
      expect(at.pathname).toBe('/identity')
    },
  )
})
