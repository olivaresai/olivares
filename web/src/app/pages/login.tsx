// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  useIsMutating,
  useMutation,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query'
import { lazy, Suspense, useState } from 'react'
import { Link, Navigate, useNavigate, useSearch } from '@tanstack/react-router'
import { CircleAlert } from 'lucide-react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { isEngineEmail } from '@/lib/email'
import { AuthSheet, AuthShell } from '@/components/layout/auth-shell'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { ApiError, NetworkError } from '@/lib/api/errors'
import { networkErrorText } from '@/lib/api/network-error-text'
import { queryKeys } from '@/lib/api/query'
import { proxyRefusalText, remedyText } from '@/lib/api/remedy'
import type { Whoami } from '@/lib/api/types'
import { useAuth } from '@/lib/auth/context'
import { consoleReturnPath } from '@/lib/auth/return-path'
import { can as rbacCan } from '@/lib/auth/rbac'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { SsoButtons, SsoRefusalNotice } from './login-sso'
import { offersPasskey, PASSKEY_SIGN_IN, PasskeySignIn } from './login-passkey'

const SecondFactorPanel = lazy(() =>
  import('@/features/identity/totp-login').then((m) => ({
    default: m.SecondFactorPanel,
  })),
)
import type { LoginChallenge } from '@/lib/api/types'
import { viewById } from '@/features/navigation/model'
import type { FeatureView } from '@/features/registry'
import { ANONYMOUS_VIEWS } from '@/features/anonymous-registry'
import {
  START_PAGE_IDS,
  useClientSettings,
} from '@/features/settings/preferences'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'

/**
 * The tenant `can()` will settle on once sign-in has stored whoami. A persisted
 * choice is kept when it still belongs to this principal; otherwise the first
 * grant is the one the session effect selects. Superadmin authority does not
 * need a grant.
 */
function tenantFor(principal: Whoami): string | null {
  const active = useTenantStore.getState().activeTenant
  const ids = principal.grants
    .map((grant) => grant.tenant)
    .filter((id) => id.length > 0)
  if (active && (principal.superadmin || ids.includes(active))) return active
  return ids[0] ?? null
}

/**
 * Sign-in writes whoami before this callback runs, and the hook's `can` is still
 * the anonymous closure from the render that submitted the form. Prefer that
 * stored principal. When the cache is empty (the page is only rendering), the
 * hook is already current.
 */
export function permitsNow(
  client: QueryClient,
  hookCan: (permission: string) => boolean,
): (view: FeatureView) => boolean {
  const principal = client.getQueryData<Whoami>(queryKeys.whoami) ?? null
  if (!principal) return (view) => !view.permission || hookCan(view.permission)
  const tenant = tenantFor(principal)
  return (view) =>
    !view.permission || rbacCan(view.permission, { principal, tenant })
}

/** Where sign-in lands. An unknown or refused destination opens Now, never back to `/`. */
export function startPath(permits: (view: FeatureView) => boolean): string {
  const homePath = viewById('home')!.path
  const choice = useClientSettings.getState().startPage
  if (!(START_PAGE_IDS as readonly string[]).includes(choice)) return homePath
  const view = viewById(choice)
  if (!view) return homePath
  if (!permits(view)) return homePath
  return view.path
}

type LoginValues = {
  email: string
  password: string
}

/** Whether the input is a valid sign-in identifier when user name sign-in is enabled. */
function isLoginIdentifier(input: string): boolean {
  const trimmed = input.trim()
  return (
    trimmed.length > 0 &&
    trimmed.length <= 512 &&
    // eslint-disable-next-line no-control-regex
    !/[\u0000-\u001f\u007f]/.test(trimmed)
  )
}

export function LoginPage() {
  const { t } = useTranslation(['auth', 'common', 'errors'])
  const endReason = useSessionStore((s) => s.endReason)
  const { status, login, adoptSession, can } = useAuth()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { returnTo, sso } = useSearch({ from: '/login' })
  const requestedPath = consoleReturnPath(returnTo, window.location.origin)
  const destination = () =>
    requestedPath
      ? {
          to: requestedPath.split(/[?#]/)[0] as '/',
          href: requestedPath,
          replace: true,
        }
      : { to: startPath(permitsNow(queryClient, can)) as '/' }
  const serverInfo = useServerInfo()
  const usernameLogin = serverInfo.data?.username_login === true
  const passkeyBusy = useIsMutating({ mutationKey: PASSKEY_SIGN_IN }) > 0
  const form = useForm<LoginValues>({
    defaultValues: { email: '', password: '' },
  })

  // The second-factor challenge a verified password returned: the form swaps
  // for the code/enrolment leg, and nothing is stored until a code (or a
  // first-factor activation) completes the login.
  const [challenge, setChallenge] = useState<LoginChallenge | null>(null)

  const mutation = useMutation({
    mutationFn: (values: LoginValues) => login(values),
    onSuccess: (res) => {
      if ('mfa_required' in res && res.mfa_required) {
        setChallenge(res)
        return
      }
      navigate(destination())
    },
  })

  const finishSecondFactor = async (session: {
    csrf_token: string
    session_id: string
    expires_at: string
  }) => {
    await adoptSession(session)
    navigate(destination())
  }

  // First-boot has no users yet → the setup flow takes precedence.
  if (serverInfo.data?.setup_required) return <Navigate to="/setup" />
  if (status === 'authenticated') return <Navigate {...destination()} />

  // Only a refusal of the credentials says they are wrong: a server that failed, or that
  // does not trust the reverse proxy in front of it, never judged them, and an account
  // bound to its organization's sign-in is told where to sign in instead.
  const failure = mutation.error
  const submitError =
    proxyRefusalText(failure, t) ??
    (failure instanceof ApiError
      ? failure.isLockedOut
        ? t('login.lockedOut')
        : failure.isServerError
          ? (remedyText(failure, t) ?? t('errors:serverError.description'))
          : failure.code === 'sso_required'
            ? t('login.passkeySsoRequired')
            : t(usernameLogin ? 'login.invalidIdentifier' : 'login.invalid')
      : failure
        ? failure instanceof NetworkError
          ? networkErrorText(t).line
          : t('errors:network.title') // a non-API failure, not bad creds
        : null)

  return (
    <AuthShell>
      <AuthSheet>
        <div className="flex flex-col gap-1">
          <h1 className="text-[1.375rem]/7 font-extrabold text-balance text-text">
            {t('login.title')}
          </h1>
          {/* ⛔ THE SUBTITLE USED TO RESTATE THE TITLE. "Sign in to the control
              plane." under a heading that says "Sign in" tells an operator nothing
              they did not read half a second earlier, and in Spanish it read
              "Accede al control plane." — an English term inside a Spanish sentence
              on screen one. It now says what the credentials ARE. */}
          <p className="text-body text-pretty text-text-2">
            {t('login.subtitle')}
          </p>
          {sso ? <SsoRefusalNotice reason={sso} /> : null}
          {endReason ? (
            <p className="text-body text-text" role="status">
              {t(
                endReason === 'expired'
                  ? 'login.sessionExpired'
                  : 'login.sessionEnded',
              )}
            </p>
          ) : null}
        </div>
        {challenge ? (
          <Suspense fallback={null}>
            <SecondFactorPanel
              challenge={challenge}
              onDone={(session) => void finishSecondFactor(session)}
              onRestart={() => {
                setChallenge(null)
                mutation.reset()
              }}
            />
          </Suspense>
        ) : (
          <>
            <form
              onSubmit={form.handleSubmit((v) =>
                mutation.mutate(
                  usernameLogin
                    ? { email: v.email.trim(), password: v.password }
                    : v,
                ),
              )}
              className="flex flex-col gap-4.5"
              noValidate
            >
              <Field
                label={t(usernameLogin ? 'login.identifier' : 'login.email')}
                htmlFor="email"
                error={
                  form.formState.errors.email
                    ? t(
                        usernameLogin
                          ? 'common:validation.required'
                          : 'common:validation.email',
                      )
                    : undefined
                }
                fix={t(
                  usernameLogin ? 'common:fix.required' : 'common:fix.email',
                )}
              >
                <Input
                  id="email"
                  type={usernameLogin ? 'text' : 'email'}
                  autoComplete="username"
                  placeholder={t(
                    usernameLogin
                      ? 'login.identifierPlaceholder'
                      : 'login.emailPlaceholder',
                  )}
                  aria-invalid={!!form.formState.errors.email}
                  {...form.register('email', {
                    validate: usernameLogin ? isLoginIdentifier : isEngineEmail,
                  })}
                />
              </Field>
              <Field
                label={t('login.password')}
                htmlFor="password"
                error={
                  form.formState.errors.password
                    ? t('common:validation.required')
                    : undefined
                }
                fix={t('common:fix.required')}
              >
                <Input
                  id="password"
                  type="password"
                  autoComplete="current-password"
                  aria-invalid={!!form.formState.errors.password}
                  {...form.register('password', {
                    validate: (value) => value.length > 0,
                  })}
                />
              </Field>

              {submitError && (
                <Notice tone="bad" icon={<CircleAlert />} role="alert">
                  {submitError}
                </Notice>
              )}

              <Button
                type="submit"
                variant="primary"
                size="lg"
                disabled={mutation.isPending || passkeyBusy}
                className="mt-0.5 w-full"
              >
                {mutation.isPending ? t('login.signingIn') : t('login.submit')}
              </Button>
            </form>
            <SsoButtons
              providers={serverInfo.data?.sso_providers}
              returnTo={requestedPath}
            >
              {offersPasskey(serverInfo.data) && (
                <PasskeySignIn
                  disabled={mutation.isPending}
                  onSession={finishSecondFactor}
                  onUnusable={() => form.setFocus('email')}
                />
              )}
            </SsoButtons>
          </>
        )}
        {ANONYMOUS_VIEWS.some((view) => view.loginLabel) && (
          <div className="flex flex-col gap-4.5">
            {ANONYMOUS_VIEWS.filter((view) => view.loginLabel).map((view) => (
              <Button
                key={view.id}
                asChild
                variant="secondary"
                className="h-auto min-h-10 w-full whitespace-normal py-2"
              >
                <Link to={view.path as '/'}>{view.loginLabel?.()}</Link>
              </Button>
            ))}
          </div>
        )}
      </AuthSheet>
      <div className="flex flex-col items-center">
        {/*surface the public status page (it needs no session) so an operator
         * facing a login failure can tell an outage from a credential problem. */}
        <p className="text-caption text-text-3">
          <Link
            to="/status-page"
            className="inline-flex min-h-6 items-center text-foreground underline underline-offset-[3px] max-md:min-h-11"
          >
            {t('login.statusPage')}
          </Link>
        </p>
      </div>
    </AuthShell>
  )
}
