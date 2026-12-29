// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useNavigate, useRouterState } from '@tanstack/react-router'
import {
  Bot,
  Cable,
  FolderTree,
  KeyRound,
  Link2,
  Network,
  Plug,
  ShieldCheck,
  SlidersHorizontal,
  UserCog,
} from 'lucide-react'
import { Suspense, useCallback, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { PageHeader, WORK_CHROME_ROW } from '@/components/ui/page-header'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  useValidatedUrlState,
  type UrlState,
  type UrlStateDecoded,
} from '@/lib/hooks/use-url-state'
import './i18n'
import { EditionRefusalNote } from '@/components/layout/query-error-state'
import { Spinner } from '@/components/ui/spinner'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { useOpensAtEdition } from './commercial-edition'
import { ADMINISTRATION_TABS } from './administration-tabs'
import { AgentSecretsSection } from './agent-secrets-section'
import { AgentsTab } from './agents-tab'
import { ConsoleAccessTab } from './console-access-tab'
import { ConnectionsTab } from './connections-tab'
import { ConnectorsTab } from './connectors-tab'
import { RolesTab } from './roles-tab'
import { ScopesTab } from './scopes-tab'
import { SecretsTab } from './secrets-tab'
import {
  AGENT_CREATION,
  GROUP_CREATION,
  GRANT_CREATION,
  useConsoleOperation,
} from './console-authority'
import { WorkspaceSwitcher } from '@/components/layout/workspace-switcher'

/** Each tab of Administration wears one sober icon beside its name; the name carries it. */
const TAB_ICON = 'size-3.5 shrink-0'

/** A department reviewer's posture decision is the sourcescope module's (Engineer): that folder's fill answers it (features/sourcescope/edition-slots.ts), and a
 * console without the folder holds none. The slot is fixed per build, so the hook is called
 * the same way on every render. */
const usePostureReview =
  EDITION_SLOTS.usePostureReview ??
  (() => ({ current: false, workspace: null, access: null }))

/**
 * ConsoleView is the FASE X control console, Administration: the tenant's agents,
 * workspaces and agent-groups, source bindings, secrets and connectors. People, single
 * sign-on, roles and API keys have places of their own (MOVED_TABS below). It composes one tab per surface;
 * each tab gates its privileged write actions behind RBAC + an AAL3 step-up (RequireAssurance) and
 * runs them through the standard privileged-mutation pattern. Hang their
 * own panels (sources, model governance) off this console.
 *
 * — `?tab=` DEEP LINK. This console OWNS the scoped grants and the agent↔identity
 * bindings, which is where the access map has to send an operator who has just seen a
 * least-privilege finding. Until now the tab was local state seeded at 'people', so a
 * link here landed on the wrong surface and the operator had to go hunting — the exact
 * "leads nowhere" the map suffered from. The seam mirrors model-ops-view.tsx:55-84: an
 * unknown or absent value falls back rather than showing an empty shell, and selecting a
 * tab REPLACES the history entry so Back leaves the view instead of walking the tabs.
 *
 * N2 (2026-09-07) — the URL DRIVES the mounted selection. `initialTab()` used to
 * read `window.location.search` once into `useState`; a later router navigation
 * (Back/Forward, a Link, a command) moved `?tab=` while this view stayed mounted
 * and kept the old panel. `useValidatedUrlState` is the existing contract for
 * that: owned key `tab`, known fallback, refused values cleared with replace
 * without touching unrelated search/hash, user clicks still replace.
 */
const TAB_VALUES = ADMINISTRATION_TABS

/**
 * ONE NAVIGATION — the tabs a tenant administrator finds in another place now, and where an
 * old `?tab=` link lands, at the anchor that place gives the section: People holds people,
 * Settings › Sign-in single sign-on and API keys, Rules › Permissions roles and delegation,
 * Settings › Edition the edition. Roles stays here for a workspace (delegated) administrator,
 * who cannot open the copy on Permissions, so these wait for the authority and are not route
 * TAB_ALIASES (features/registry.tsx), which already land the old MCP gateway tab.
 */
const MOVED_TABS: Readonly<
  Record<
    string,
    { to: string; search?: Readonly<Record<string, string>>; hash?: string }
  >
> = {
  people: { to: '/identity' },
  sso: {
    to: '/settings',
    search: { section: 'signIn' },
    hash: 'single-sign-on',
  },
  roles: {
    to: '/permissions',
    search: { tab: 'policies' },
    hash: 'delegation',
  },
  apiKeys: { to: '/settings', search: { section: 'signIn' }, hash: 'api-keys' },
  license: { to: '/settings', search: { section: 'edition' } },
}

const TAB_URL_KEYS = ['tab'] as const
const FALLBACK_TAB = 'agents'

function decodeConsoleTab(
  raw: UrlState,
  fallback = FALLBACK_TAB,
  tenantAdmin = false,
  systemAdmin = false,
): UrlStateDecoded<string> {
  const want = raw.tab
  if (want === undefined) {
    return { value: fallback, issues: [] }
  }
  // Console access is a system administrator's (console-access-tab.tsx); anyone else's link
  // to it lands on their first tab and keeps the address as it was.
  if (want === 'access' && !systemAdmin) {
    return { value: fallback, issues: [] }
  }
  const moved = Object.hasOwn(MOVED_TABS, want)
  if (
    (TAB_VALUES as readonly string[]).includes(want) &&
    !(tenantAdmin && moved)
  ) {
    return { value: want, issues: [] }
  }
  // A moved tab is never refused: the view sends the whole address to its new place once
  // the authority says this is a tenant administrator, who may still be answering.
  if (moved) {
    return { value: fallback, issues: [] }
  }
  // Named so the hook can drop it from the address bar (a refused value must
  // not stay in a copied link) without rewriting any other key.
  return { value: fallback, issues: ['tab'] }
}

/** The Bindings and Workspace Connectors tabs are the sourcescope module's (P6, Engineer): the
 * build that carries it fills them (features/edition-slots.ts); a console without it names
 * the edition there. */
function SourceScopeTab({
  tab,
  title,
}: {
  tab: 'Bindings' | 'WorkspaceConnectors'
  title: string
}) {
  const Tab = EDITION_SLOTS.SourceScopeTabs?.[tab]
  if (!Tab)
    return (
      <div className="pt-4">
        <EditionRefusalNote
          refusal={{
            edition: 'engineer',
            capability: 'sourcescope',
            message: title,
          }}
        />
      </div>
    )
  return (
    <Suspense fallback={<Spinner />}>
      <Tab />
    </Suspense>
  )
}

export default function ConsoleView() {
  const { t } = useTranslation(['console', 'common'])
  const { can } = useAuth()
  const authority = useConsoleOperation('', 'tenant:admin')
  const tenantAdmin = authority.current
  const agents = useConsoleOperation(AGENT_CREATION, 'agent:write')
  const groups = useConsoleOperation(GROUP_CREATION, 'agent:write')
  const grants = useConsoleOperation(GRANT_CREATION, 'governance:rbac:admin')
  const postureReview = usePostureReview()
  const systemAdmin = can('system:admin')
  const fallback = systemAdmin
    ? 'access'
    : tenantAdmin
      ? FALLBACK_TAB
      : agents.current
        ? 'agents'
        : groups.current
          ? 'scopes'
          : grants.current
            ? 'roles'
            : postureReview.current
              ? 'bindings'
              : 'agents'
  // The view reads only its own address. While a moved tab's redirect is under way the router
  // already reports the new place's, whose `tab` (Permissions' `policies`) is not one of these:
  // refusing it there would clear it from the page the person is being sent to.
  const pathname = useRouterState({
    select: (s: { location: { pathname: string } }) => s.location.pathname,
  })
  const decode = useCallback(
    (raw: UrlState): UrlStateDecoded<string> =>
      pathname === '/console'
        ? decodeConsoleTab(raw, fallback, tenantAdmin, systemAdmin)
        : { value: fallback, issues: [] },
    [pathname, fallback, tenantAdmin, systemAdmin],
  )
  const [tab, patchTab] = useValidatedUrlState(
    TAB_URL_KEYS,
    decode,
    // NOT a page change, so the router takes no part in scroll restoration for it.
    // With `scrollRestoration: true` (app/router.tsx) every navigation otherwise
    // restores, after render, the cached offsets of every element that ever fired a
    // `scroll` event — the tab strip included, whose cached position predates the
    // reveal of the tab just selected (its own scroll event is still pending when the
    // router snapshots) — and scrolls the window to the top. Measured 2026-09-06
    // (console-tab-scroll-restoration): 3/11 selected tabs visible at 390 px because
    // the strip was written back to a stale scrollLeft. The strip also re-reveals
    // after a router restore (components/ui/tabs.tsx); this keeps the router out of
    // a tab switch altogether, so nothing is restored, reset or re-revealed.
    { resetScroll: false },
  )

  const setTab = useCallback(
    (value: string) => {
      patchTab({ tab: value })
    },
    [patchTab],
  )

  const navigate = useNavigate()
  const requested = new URLSearchParams(
    useRouterState({
      select: (s: { location: { searchStr: string } }) => s.location.searchStr,
    }),
  ).get('tab')
  const moved =
    tenantAdmin && requested !== null && Object.hasOwn(MOVED_TABS, requested)
      ? MOVED_TABS[requested]
      : undefined
  useEffect(() => {
    if (!moved) return
    // An alias's redirect: the rest of the query comes along, and the hash unless the place
    // gives the section an anchor of its own; the old address leaves history, so Back
    // returns to where the link was followed from.
    void navigate({
      to: moved.to,
      search: ({ tab: _tab, ...rest }: Record<string, unknown>) => ({
        ...rest,
        ...moved.search,
      }),
      hash: moved.hash ?? true,
      replace: true,
    } as never)
  }, [moved, navigate])
  const opensAt = useOpensAtEdition()
  if (moved) return null

  if (!tenantAdmin && authority.access !== null && !authority.workspace) {
    return (
      <>
        <PageHeader title={t('console:title')} icon={SlidersHorizontal} />
        <WorkspaceSwitcher variant="card" />
      </>
    )
  }

  // The strip offers what opens on this server. A tab that would only name another edition, or
  // another administrator, is left out of it; its address still answers, and then it shows.
  const offered: Partial<Record<string, boolean>> = {
    connections:
      systemAdmin &&
      !!EDITION_SLOTS.Connections &&
      opensAt({ minEdition: 'business' }),
    wsConnectors: !!EDITION_SLOTS.SourceScopeTabs?.WorkspaceConnectors,
    bindings: !!EDITION_SLOTS.SourceScopeTabs?.Bindings,
  }
  const shows = (id: string) => offered[id] === true || tab === id

  return (
    <Tabs value={tab} onValueChange={setTab}>
      {/* Title and the one control line share a 36 px row so the first table
          row can sit at y ≤ 136 (header 48 + this row + thead). A stacked
          title, then tabs, then a section heading is what measured 272. */}
      <div data-slot="work-chrome" className={WORK_CHROME_ROW}>
        <PageHeader
          className="min-w-0"
          actionsPanelAnchor="row"
          title={t('console:title')}
          description={t('console:subtitle')}
          icon={SlidersHorizontal}
        />
        <TabsList className="min-w-0">
          {systemAdmin && (
            <TabsTrigger value="access">
              <ShieldCheck aria-hidden className={TAB_ICON} />
              {t('console:tabs.access')}
            </TabsTrigger>
          )}
          <TabsTrigger value="agents">
            <Bot aria-hidden className={TAB_ICON} />
            {t('console:tabs.agents')}
          </TabsTrigger>
          {tenantAdmin && (
            <>
              <TabsTrigger value="secrets">
                <KeyRound aria-hidden className={TAB_ICON} />
                {t('console:tabs.secrets')}
              </TabsTrigger>
              <TabsTrigger value="connectors">
                <Plug aria-hidden className={TAB_ICON} />
                {t('console:tabs.connectors')}
              </TabsTrigger>
            </>
          )}
          {tenantAdmin && shows('connections') && (
            <TabsTrigger value="connections">
              <Network aria-hidden className={TAB_ICON} />
              {t('console:tabs.connections')}
            </TabsTrigger>
          )}
          {tenantAdmin && shows('wsConnectors') && (
            <TabsTrigger value="wsConnectors">
              <Cable aria-hidden className={TAB_ICON} />
              {t('console:tabs.wsConnectors')}
            </TabsTrigger>
          )}
          <TabsTrigger value="scopes">
            <FolderTree aria-hidden className={TAB_ICON} />
            {t('console:tabs.scopes')}
          </TabsTrigger>
          {(tenantAdmin || postureReview.current) && shows('bindings') && (
            <TabsTrigger value="bindings">
              <Link2 aria-hidden className={TAB_ICON} />
              {t('console:tabs.bindings')}
            </TabsTrigger>
          )}
          {!tenantAdmin && (
            <TabsTrigger value="roles">
              <UserCog aria-hidden className={TAB_ICON} />
              {t('console:tabs.roles')}
            </TabsTrigger>
          )}
        </TabsList>
      </div>
      <TabsContent value="access">
        <ConsoleAccessTab />
      </TabsContent>
      <TabsContent value="agents" className="pt-0">
        <AgentsTab />
      </TabsContent>
      <TabsContent value="scopes" className="pt-0">
        <ScopesTab />
      </TabsContent>
      <TabsContent value="roles" className="pt-0">
        <RolesTab />
      </TabsContent>
      <TabsContent value="bindings" className="pt-0">
        <SourceScopeTab tab="Bindings" title={t('console:tabs.bindings')} />
      </TabsContent>
      {/* The section heading keeps the tab row's own space above it (the gallery found it
          pressed against the tabs). */}
      <TabsContent value="secrets">
        <AgentSecretsSection />
        <SecretsTab />
      </TabsContent>
      <TabsContent value="connections" flush>
        <ConnectionsTab />
      </TabsContent>
      <TabsContent value="connectors" className="pt-0">
        <ConnectorsTab />
      </TabsContent>
      <TabsContent value="wsConnectors" className="pt-0">
        <SourceScopeTab
          tab="WorkspaceConnectors"
          title={t('console:tabs.wsConnectors')}
        />
      </TabsContent>
    </Tabs>
  )
}
