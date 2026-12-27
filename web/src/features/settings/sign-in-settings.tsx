// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { ApiKeysTab } from '@/features/console/api-keys-tab'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { SignInMethodList } from './sign-in-method-list'
import { useTranslation } from 'react-i18next'
import { BoxedList } from '@/components/ui/boxed-list'
import { StatusChip } from '@/components/ui/status-chip'
import {
  EditionRefusalNote,
  QueryErrorState,
} from '@/components/layout/query-error-state'
import { PanelSlot } from '@/components/ui/trust-chrome'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useOfferedPanels } from '@/features/panels'
import { AuthSessionsSection } from '@/features/identity/auth-sessions'
import {
  AssuranceStatusSection,
  PasskeysManagementSection,
} from '@/features/identity/privileged-login'
import { StepUpPolicySetting } from '@/features/identity/step-up-policy'
import { AuthorityReferences } from '@/features/identity/references'
import { TOTPTab } from '@/features/identity/totp'
import { identityApi, identityKeys, totpApi } from '@/features/identity/api'
import { useAuth } from '@/lib/auth/context'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { SettingsRow } from './settings-row'
import '@/features/console/i18n'
import '@/features/identity/i18n'

/** The anchors of the sections People held: their old links (`/identity?tab=…`, the
 * registry's TAB_ALIASES) land on them. */
export const SIGN_IN_ANCHORS = {
  sso: 'single-sign-on',
  login: 'privileged-login',
  totp: 'authenticator-app',
  apiKeys: 'api-keys',
} as const

export function SignInSettings() {
  const { t } = useTranslation(['settings', 'identity', 'common'])
  const { principal, can, activeTenant } = useAuth()
  const info = useServerInfo()
  const MethodList = EDITION_SLOTS.SignInPolicyMethods ?? SignInMethodList
  // How people sign in to this installation is this page's (CONCEPT §4.14): single sign-on,
  // privileged login and the API keys pipelines sign in with left People for it, each for
  // whom People showed it. An organization admin sets single sign-on up and keeps the keys;
  // anyone else reads its live state and sets up their own factors. An API key acts in the
  // whole organization, so an admin placed in a department is not shown them.
  const tenantAdmin = can('tenant:admin')
  // Single sign-on is Business: the identity folder fills the
  // edition seam with its set-up and its live state; a licensed build still shows its stored
  // provider under a lower licence. Elsewhere the section names the edition.
  const business = useLicensedCapability('business')
  const SSO = business.readsStored ? EDITION_SLOTS.IdentitySSO : undefined
  const Federation = business.readsStored
    ? EDITION_SLOTS.IdentityFederation
    : undefined
  const ssoEdition = (
    <EditionRefusalNote
      refusal={{
        edition: 'business',
        capability: 'sso',
        message: t('identity:tabs.federation'),
      }}
      whole
    />
  )
  // The edition's sign-in cards, as the identity page's login tab showed them.
  const cards = useOfferedPanels(PANEL_EXTENSIONS.identityLoginCards ?? [])
  // The person's own passkeys and one-time codes, read as their sections below read them
  // (the same queries, so one read serves both the row and the section).
  const passkeys = useQuery({
    queryKey: identityKeys.webauthnCredentials(activeTenant),
    queryFn: () => identityApi.webauthnCredentials(),
  })
  const totp = useQuery({
    queryKey: identityKeys.totp(activeTenant),
    queryFn: () => totpApi.status(),
  })
  const lifetime = principal?.session_ttl_seconds
  const stepUp = principal?.admin_step_up
    ? t(`identity:stepUpPolicy.options.${principal.admin_step_up}`)
    : t('settings:edition.unknown')
  return (
    <div className="flex flex-col gap-6">
      {tenantAdmin ? null : (
        <p
          data-slot="read-only-notice"
          className="text-caption text-muted-foreground"
        >
          {t('identity:ownSignInOnly')}
        </p>
      )}
      <section
        aria-labelledby="sign-in-methods"
        className="flex flex-col gap-2"
      >
        <h2
          id="sign-in-methods"
          className="text-body-l font-semibold text-text"
        >
          {t('settings:signIn.methods')}
        </h2>
        <MethodList>
          <SettingsRow
            name={t('settings:signIn.passkeys')}
            description={t('settings:signIn.passkeysHint')}
            control={
              <MethodState
                state={
                  passkeys.data
                    ? passkeys.data.items.length > 0
                      ? t('settings:signIn.passkeysCount', {
                          count: passkeys.data.items.length,
                        })
                      : t('settings:signIn.passkeysNone')
                    : null
                }
                on={(passkeys.data?.items.length ?? 0) > 0}
                href="#passkeys"
                manage={t('settings:signIn.managePasskeys')}
              />
            }
          />
          <SettingsRow
            name={t('settings:signIn.oneTimeCodes')}
            description={t('settings:signIn.oneTimeCodesHint')}
            control={
              <MethodState
                state={
                  totp.data
                    ? t(
                        totp.data.enrolled
                          ? 'settings:signIn.on'
                          : 'settings:signIn.off',
                      )
                    : null
                }
                on={totp.data?.enrolled ?? false}
                href="#one-time-codes"
                manage={t('settings:signIn.manageOneTimeCodes')}
              />
            }
          />
        </MethodList>
        {info.isError ? (
          <QueryErrorState
            error={info.error}
            retry={() => void info.refetch()}
          />
        ) : null}
        {!info.data && !info.isError ? (
          <p role="status">{t('common:states.loading')}</p>
        ) : null}
      </section>
      <section
        id={SIGN_IN_ANCHORS.sso}
        aria-labelledby="sign-in-sso"
        className="flex scroll-mt-4 flex-col gap-2"
      >
        <h2 id="sign-in-sso" className="text-body-l font-semibold text-text">
          {t('identity:tabs.federation')}
        </h2>
        {tenantAdmin ? SSO ? <SSO /> : ssoEdition : null}
        {Federation ? <Federation /> : tenantAdmin ? null : ssoEdition}
      </section>
      <section
        aria-labelledby="sign-in-session"
        className="flex flex-col gap-2"
      >
        <h2
          id="sign-in-session"
          className="text-body-l font-semibold text-text"
        >
          {t('settings:signIn.sessionGroup')}
        </h2>
        <BoxedList>
          <SettingsRow
            name={t('settings:signIn.session')}
            description={t('settings:signIn.sessionHint')}
            control={
              <span className="text-body text-text-2">
                {typeof lifetime === 'number' &&
                Number.isFinite(lifetime) &&
                lifetime > 0
                  ? t('settings:signIn.hours', { count: lifetime / 3600 })
                  : t('settings:edition.unknown')}
              </span>
            }
          />
        </BoxedList>
      </section>
      {can('system:admin') ? (
        <StepUpPolicySetting />
      ) : (
        <BoxedList>
          <SettingsRow
            name={t('identity:stepUpPolicy.title')}
            description=""
            control={<span className="text-body text-text-2">{stepUp}</span>}
          />
        </BoxedList>
      )}
      <AuthSessionsSection />
      {/* Privileged login, as People's login tab held it: the session's assurance, the
          person's passkeys and an edition's cards, each at the anchor the method rows above
          link to, and the standards it reflects. */}
      <div
        id={SIGN_IN_ANCHORS.login}
        className="flex scroll-mt-4 flex-col gap-6"
      >
        <AssuranceStatusSection />
        <div id="passkeys" className="scroll-mt-4">
          <PasskeysManagementSection />
        </div>
        {cards.map(({ id, Component }) => (
          <div key={id} id={id} className="scroll-mt-4">
            <PanelSlot>
              <Component />
            </PanelSlot>
          </div>
        ))}
        <AuthorityReferences area="login" keys={['webauthn']} />
      </div>
      {/* The authenticator app answers both its old link and the one-time codes row above. */}
      <div id={SIGN_IN_ANCHORS.totp} className="scroll-mt-4">
        <div id="one-time-codes" className="scroll-mt-4">
          <TOTPTab />
        </div>
      </div>
      {tenantAdmin && can('token:read') ? (
        <div id={SIGN_IN_ANCHORS.apiKeys} className="scroll-mt-4">
          <ApiKeysTab />
        </div>
      ) : null}
    </div>
  )
}

/** A method's state, and the way to its section on this page. */
function MethodState({
  state,
  on,
  href,
  manage,
}: {
  state: string | null
  on: boolean
  href: string
  manage: string
}) {
  return (
    <span className="flex items-center gap-3">
      {state ? (
        <StatusChip tone={on ? 'ok' : 'neutral'}>{state}</StatusChip>
      ) : null}
      <a className="text-body underline" href={href}>
        {manage}
      </a>
    </span>
  )
}
