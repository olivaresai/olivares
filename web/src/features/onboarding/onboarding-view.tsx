// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The setup wizard: three steps from a fresh install to a running agent session —
// install an agent tool, sign it in with its own login, start a session in a folder
// (features/first-hour). The default workspace already exists and counts. Inviting
// people, an identity provider, policies, MCP servers and budgets are optional next
// suggestions that link to their own pages; none of them is pending or blocking, and
// one whose module is off on this installation, or whose edition this installation does
// not hold, is not offered.
// Dismiss hides the guide on this browser and is reversible.
import { preferenceStorage } from '@/lib/preference-storage'
import './i18n'
import { Link } from '@tanstack/react-router'
import { Rocket } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { INSTALL_COMMAND } from '@/components/layout/command-line-dialog'
import { Button } from '@/components/ui/button'
import { CodeLine } from '@/components/ui/code-line'
import { EmptyState } from '@/components/ui/empty-state'
import { ForbiddenState } from '@/components/ui/error-state'
import { PageHeader } from '@/components/ui/page-header'
import { PanelSlot } from '@/components/ui/trust-chrome'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useOfferedPanels } from '@/features/panels'
import { FirstHourSteps } from '@/features/first-hour/first-hour'
import '@/features/first-hour/i18n'
import { NoSessionStarts } from '@/features/posture/host-refusal'
import { useAuth } from '@/lib/auth/context'
import { COST_VIEW, FEATURE_VIEWS } from '@/features/registry'
import { useViewAccess } from '@/features/navigation/authorization'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { useModuleEnabled } from '@/stores/modules'

const DISMISS_KEY = 'olivares.onboarding.dismissed'

// `view` names the registry view whose module must run for the suggestion to be offered:
// a page of a module that is off has nothing to show (stores/modules.ts), and a fresh
// install runs with most modules off.
const NEXT: readonly { key: string; to: string; view?: string }[] = [
  { key: 'invite', to: '/identity' },
  // Single sign-on is a section of Settings › Sign-in, and it is Business: offered only
  // where a license in effect covers Business (Settings › Sign-in sets it up there).
  { key: 'identity', to: '/settings?section=signIn#single-sign-on' },
  // Managed settings, not the page's default Drift tab: drift reads the Security
  // module's findings, and a fresh install runs without Security.
  {
    key: 'policies',
    to: '/claude-policy?tab=managed-settings',
    view: 'claudePolicy',
  },
  { key: 'mcp', to: '/capabilities?tab=servers', view: 'capabilities' },
  // Stored budgets remain useful after an edition change; offered where the console has a
  // cost view (features/finops), which a console without that folder has not.
  ...(COST_VIEW
    ? [{ key: 'budgets', to: COST_VIEW.path, view: COST_VIEW.id }]
    : []),
]

/** A suggestion whose page this console does not carry is not offered: the Community
 * console registers no view of a folder placed above it (features/claude-policy,
 * features/capabilities), and a link to it would open a page that is not there. */
const carried = (view?: string) =>
  view === undefined || FEATURE_VIEWS.some((v) => v.id === view)

export function OnboardingView() {
  const { t } = useTranslation(['onboarding', 'firstHour'])
  const { can } = useAuth()
  const editionCards = useOfferedPanels(
    PANEL_EXTENSIONS.onboardingCards ?? [],
  ).map((panel) => (
    <PanelSlot key={panel.id}>
      <panel.Component />
    </PanelSlot>
  ))
  const access = useViewAccess()
  const moduleEnabled = useModuleEnabled()
  const sso = useLicensedCapability('business').canAuthor
  const [dismissed, setDismissed] = useState<boolean>(() => {
    try {
      return preferenceStorage.getItem(DISMISS_KEY) === 'true'
    } catch {
      return false
    }
  })
  const remember = (value: boolean) => {
    try {
      if (value) preferenceStorage.setItem(DISMISS_KEY, 'true')
      else preferenceStorage.removeItem(DISMISS_KEY)
    } catch {
      // localStorage unavailable: the choice still holds for this visit
    }
    setDismissed(value)
  }

  if (!can('system:admin')) return <ForbiddenState />
  if (dismissed) {
    return (
      <div className="flex flex-col gap-4">
        {editionCards}
        <EmptyState
          icon={<Rocket />}
          title={t('dismissed.title')}
          description={t('dismissed.description')}
          action={
            <Button variant="secondary" onClick={() => remember(false)}>
              {t('dismissed.resume')}
            </Button>
          }
        />
      </div>
    )
  }
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-5">
      <PageHeader
        icon={Rocket}
        title={t('title')}
        description={t('subtitle')}
        actions={
          <Button
            variant="ghost"
            size="sm"
            onClick={() => remember(true)}
            offlineOk
          >
            {t('dismiss')}
          </Button>
        }
      />
      <NoSessionStarts />
      {editionCards}
      <FirstHourSteps />
      <section
        className="flex flex-col gap-2"
        aria-labelledby="first-hour-next"
      >
        <h2 id="first-hour-next" className="text-body font-semibold text-text">
          {t('firstHour:next.title')}
        </h2>
        <ul className="flex flex-wrap gap-x-5 gap-y-1.5">
          {NEXT.filter((n) =>
            n.key === 'budgets'
              ? !!COST_VIEW && access.navigable(COST_VIEW)
              : n.key === 'identity'
                ? sso
                : carried(n.view) && moduleEnabled(undefined, n.view),
          ).map((n) => (
            <li key={n.key}>
              <Link
                to={n.to as '/'}
                className="text-body text-foreground underline underline-offset-2"
              >
                {/* The cost view's own nav label: features/finops carries it, and a console
                    without that folder offers no budgets suggestion (NEXT above). */}
                {n.key === 'budgets' && n.view === 'storedBudgets'
                  ? t(`nav:items.${n.view}`)
                  : t(`firstHour:next.${n.key}`)}
              </Link>
            </li>
          ))}
        </ul>
        <p className="text-caption text-text-2">
          {t('firstHour:next.cliHint')}
        </p>
        <CodeLine command={INSTALL_COMMAND} label={null} />
      </section>
    </div>
  )
}
