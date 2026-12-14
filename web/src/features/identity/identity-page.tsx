// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Fingerprint } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTabParam } from '@/lib/hooks/use-tab-param'
import { useUrlState } from '@/lib/hooks/use-url-state'
import { useTranslation } from 'react-i18next'
import { ForbiddenNotice } from '@/components/layout/require-permission'
import { PageHeader } from '@/components/ui/page-header'
import {
  TabLabel,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui/tabs'
import { PanelSlot } from '@/components/ui/trust-chrome'
import { useAuth } from '@/lib/auth/context'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useOfferedPanels } from '@/features/panels'
import { usePendingCommandAction } from '@/features/navigation/command-actions'
import { PeopleTab } from '@/features/console/people-tab'
import '@/features/console/i18n'
import { RecordingNoticeSlot } from '@/features/recording-notice-slot'
import './i18n'

/** The people of the organization are an organization admin's, as the Administration
 * screen they came from required. */
const ADMIN_PERMISSION = 'tenant:admin'
const ACTION_KEYS = ['action'] as const

/**
 * People (CONCEPT §1.1, §4.15): one page, the people of the organization. Its sections live
 * where their concept does now, and their old links (`?tab=…`) land there (the registry's
 * TAB_ALIASES): single sign-on, privileged login, the authenticator app and API keys in
 * Settings › Sign-in, roles and delegation in Rules › Permissions, the identity inventory in
 * Security › Identities, tool sign-in beside the MCP servers.
 *
 * A licensed build adds panels of its own here (PANEL_EXTENSIONS.identityTabs); only then
 * does the page draw a tab strip, People first. A Community build adds none: no strip.
 */
export default function IdentityView() {
  const { t } = useTranslation(['identity', 'console'])
  const { can } = useAuth()
  const admin = can(ADMIN_PERMISSION)
  const panels = useOfferedPanels(PANEL_EXTENSIONS.identityTabs)
  const [tab, setTab] = useTabParam([
    ...(admin ? ['people'] : []),
    ...panels.map((p) => p.id),
  ])
  // ⌘K "Invite people" (registry `identity.invite`, membership:write) and the setup
  // wizard's «Add a person» link (`/identity?action=invite`): People, with its
  // onboarding dialog open in invite mode, where People is offered.
  const canInvite = admin && can('membership:write')
  const [urlAction, patchUrlAction] = useUrlState(ACTION_KEYS, {
    resetScroll: false,
  })
  const urlInvite = urlAction.action === 'invite'
  const [inviteRequested, setInviteRequested] = useState(
    () => urlInvite && canInvite,
  )
  const [prevUrlInvite, setPrevUrlInvite] = useState(urlInvite)
  if (urlInvite !== prevUrlInvite) {
    setPrevUrlInvite(urlInvite)
    if (urlInvite && canInvite) {
      setInviteRequested(true)
    }
  }
  usePendingCommandAction('identity', 'invite', () => {
    if (!canInvite) return
    setTab('people')
    setInviteRequested(true)
  })
  useEffect(() => {
    if (!urlInvite) return
    patchUrlAction({ action: undefined })
    if (!canInvite) return
    setTab('people')
  }, [urlInvite, canInvite, patchUrlAction, setTab])

  const people = admin ? (
    <PeopleTab
      inviteRequested={inviteRequested}
      onInviteHandled={() => setInviteRequested(false)}
    />
  ) : (
    <ForbiddenNotice
      systemOnly={false}
      page={t('identity:title')}
      feature="identity"
    />
  )

  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title={t('identity:title')}
        description={t('identity:subtitle')}
        icon={Fingerprint}
      />
      <RecordingNoticeSlot namespace="identity" />
      {panels.length === 0 ? (
        people
      ) : (
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList aria-label={t('identity:sections')}>
            {admin ? (
              <TabsTrigger value="people">
                {t('console:tabs.people')}
              </TabsTrigger>
            ) : null}
            {panels.map((p) => (
              <TabsTrigger key={p.id} value={p.id}>
                <TabLabel term={p.term}>{p.label()}</TabLabel>
              </TabsTrigger>
            ))}
          </TabsList>
          {admin ? (
            <TabsContent value="people" className="pt-0">
              {people}
            </TabsContent>
          ) : null}
          {panels.map(({ id, Component }) => (
            <TabsContent key={id} value={id} className="pt-0">
              <PanelSlot>
                <Component />
              </PanelSlot>
            </TabsContent>
          ))}
        </Tabs>
      )}
    </div>
  )
}
