// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Navigate, useNavigate } from '@tanstack/react-router'
import { useForm } from 'react-hook-form'
import { Trans, useTranslation } from 'react-i18next'
import { z } from 'zod'
import { useEffect, useState } from 'react'
import { isEngineEmail } from '@/lib/email'
import { AuthSheet, AuthShell } from '@/components/layout/auth-shell'
import { Button } from '@/components/ui/button'
import { AppLink } from '@/components/ui/app-link'
import { Checkbox } from '@/components/ui/checkbox'
import { CodeLine } from '@/components/ui/code-line'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { StateBlock } from '@/components/ui/state-block'
import { PathText } from '@/components/ui/path-text'
import { toast } from '@/components/ui/toaster'
import { authApi } from '@/lib/api/endpoints'
import { ApiError } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import { proxyRefusalText } from '@/lib/api/remedy'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useAuth } from '@/lib/auth/context'
import { useTenantStore } from '@/stores/tenant'
import { urlCredential } from '@/security/url-credential'
import { addressStepApplies, needsName } from './setup-address'
import { HostAccountStep, hostStepOpen } from './setup-host'
import '@/features/server-trust/i18n'
import {
  classifyConsoleHost,
  PasskeyAddressNotice,
} from '@/features/identity/passkey-address'

const schema = z.object({
  token: z.string().min(1),
  // The first administrator gives their name like every person added later, so people
  // read who invited them and who acted. Left empty, the engine keeps «Administrator».
  display_name: z.string().trim().max(128),
  email: z.string().refine(isEngineEmail),
  password: z.string().min(8),
})
type SetupValues = z.infer<typeof schema>

// Where each install shows the one-time setup token, as the README and the install guides
// give it. A package's service writes to the journal, which other accounts than root read,
// so the token never goes there: root mints one on a terminal. A container prints it in the
// log of its first start; the Server's first boot leaves it root-only on the machine.
const PANEL = "sed -n '/FIRST-BOOT SETUP/,/========================/p'"
const TOKEN_COMMANDS = {
  package: 'sudo olivares first-boot --data-dir=/var/lib/olivares --new-token',
  openrc: `sudo ${PANEL} /var/log/olivares.log`,
  container: `docker logs olivares | ${PANEL}`,
  containerNew: 'docker exec olivares olivares first-boot --new-token',
  server: 'sudo cat /var/lib/olivares-appliance/setup-token',
}

export function SetupPage() {
  const { t, i18n } = useTranslation(['auth', 'common', 'errors'])
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const serverInfo = useServerInfo()
  const [backupKeySaved, setBackupKeySaved] = useState(false)
  // The startup panel's `Setup:` link carries the token in the fragment, which never
  // reaches an access log or a Referer; the document's first script took it out of the
  // address before this page loaded (security/url-credential.ts).
  const [linkToken] = useState(() => urlCredential('/setup'))
  // After the first administrator signs in, when the address has something to offer this
  // browser: make it safe, then add a person. Otherwise they land in the product.
  // On a seedless appliance image the host administrator comes first: the
  // account Cockpit and SSH sign in with, made once with the token typed above.
  const [step, setStep] = useState<'account' | 'host' | 'address' | 'person'>(
    'account',
  )
  const [setupToken, setSetupToken] = useState('')
  const backupKeyPath = serverInfo.data?.backup_key_path
  const setActiveTenant = useTenantStore((s) => s.setActiveTenant)
  const form = useForm<SetupValues>({
    resolver: zodResolver(schema),
    defaultValues: {
      token: linkToken,
      display_name: '',
      email: '',
      password: '',
    },
  })

  const { login, status, principal } = useAuth()
  // Someone who signed in after setup and comes back here: the host step, while
  // it is still open, is the only thing left to do on this page.
  const [returning, setReturning] = useState<'unknown' | 'host' | 'done'>(
    'unknown',
  )
  const setupDone = !!serverInfo.data && !serverInfo.data.setup_required
  useEffect(() => {
    if (!setupDone || status !== 'authenticated' || step !== 'account') return
    let live = true
    void hostStepOpen().then((open) => {
      if (live) setReturning(open ? 'host' : 'done')
    })
    return () => {
      live = false
    }
  }, [setupDone, status, step])
  const afterHost = () => {
    if (
      addressStepApplies(
        window.location.hostname,
        !!serverInfo.data?.ca_fingerprint_sha256,
      )
    )
      setStep('address')
    else navigate({ to: '/sessions' as '/' })
  }
  const mutation = useMutation({
    // The engine stores its own English default when no name is sent
    // (core/api/handlers_auth.go firstOrgNaming), and the console shows the stored
    // name as is. English keeps that published default; any other language names
    // the first organization in the person's own. `fallbackLng: false` makes a
    // catalog that did not load send nothing (the engine default) rather than
    // the English text under a different handle.
    mutationFn: ({ display_name, ...values }: SetupValues) => {
      // No name, no field: the engine keeps «Administrator», and a request without the
      // field is the one every earlier client sent.
      const request = {
        ...values,
        ...(display_name ? { display_name } : {}),
        ...(serverInfo.data?.backup_key_required
          ? { backup_key_saved: backupKeySaved }
          : {}),
      }
      const lng = i18n.resolvedLanguage
      const organization =
        lng && lng !== 'en'
          ? t('setup.organization', { fallbackLng: false, defaultValue: '' })
          : ''
      return authApi.setup(
        organization ? { ...request, organization } : request,
      )
    },
    onSuccess: async (created, values) => {
      // Setup creates the first organization together with the superadmin that
      // owns it (core/api/handlers_auth.go handleSetup). SELECT it here: the
      // tenant store is persisted, so by the time the operator finishes signing
      // in, the client is already sending X-Olivares-Tenant and the console
      // opens on a working panel instead of a screen of "tenant required".
      // Signing in as a principal WITHOUT that grant is safe — AuthProvider's
      // tenant effect drops a selection the principal cannot act in.
      if (created?.organization?.tenant_id)
        setActiveTenant(created.organization.tenant_id)
      // Sign the new administrator in with what they just typed (it stays in
      // memory only) and open the work surface. Anything short of a session —
      // a second-factor demand, a refusal, a network error — falls back to the
      // ordinary sign-in page with the same message as before. Navigate BEFORE
      // refreshing the server info: a refreshed "setup done" re-renders this
      // page's own redirect to the sign-in page.
      let signedIn = false
      try {
        const res = await login({
          email: values.email,
          password: values.password,
        })
        // The sign-in page's own test: whatever carries the session (a bearer
        // or the browser cookie), only a second-factor demand is not one.
        signedIn = !!res && !('mfa_required' in res && res.mfa_required)
      } catch {
        // fall through to the sign-in page
      }
      if (signedIn && (await hostStepOpen())) {
        setSetupToken(values.token)
        setStep('host')
      } else if (signedIn) {
        if (
          addressStepApplies(
            window.location.hostname,
            !!serverInfo.data?.ca_fingerprint_sha256,
          )
        )
          setStep('address')
        else navigate({ to: '/sessions' as '/' })
      } else {
        toast.success(t('setup.done'))
        navigate({ to: '/login', search: { returnTo: '/sessions' } })
      }
      await queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
    },
  })

  if (serverInfo.isPending) {
    return (
      <AuthShell>
        <AuthSheet>
          <StateBlock state="loading" rows={3} />
        </AuthSheet>
      </AuthShell>
    )
  }
  if (step === 'host' || (step === 'account' && returning === 'host')) {
    return <HostAccountStep token={setupToken} onDone={afterHost} />
  }
  if (step === 'person') {
    return (
      <AuthShell>
        <AuthSheet>
          <div className="flex flex-col gap-1">
            <h1 className="font-display text-title text-foreground">
              {t('serverTrust:setup.personTitle')}
            </h1>
            <p className="text-body text-muted-foreground">
              {t('serverTrust:setup.personBody')}
            </p>
          </div>
          <Button asChild variant="primary" className="w-full">
            <AppLink href="/identity?action=invite">
              {t('serverTrust:setup.person')}
            </AppLink>
          </Button>
          <Button asChild variant="secondary" className="w-full">
            <AppLink href="/sessions">{t('serverTrust:setup.later')}</AppLink>
          </Button>
        </AuthSheet>
      </AuthShell>
    )
  }
  if (step === 'address') {
    const fingerprint = serverInfo.data?.ca_fingerprint_sha256
    const fingerprintSha1 = serverInfo.data?.ca_fingerprint_sha1
    return (
      <AuthShell>
        <AuthSheet>
          <div className="flex flex-col gap-1">
            <h1 className="font-display text-title text-foreground">
              {t('serverTrust:setup.title')}
            </h1>
            <p className="text-body text-muted-foreground">
              {t('serverTrust:setup.body', { url: window.location.origin })}
            </p>
          </div>
          {fingerprint ? (
            <>
              <div className="flex flex-col gap-1">
                <p className="text-body text-muted-foreground">
                  {t('serverTrust:trust.expected')}
                </p>
                <p className="break-all font-mono text-body">
                  SHA-256 {fingerprint}
                </p>
                {fingerprintSha1 ? (
                  <p className="break-all font-mono text-body">
                    SHA-1 {fingerprintSha1}
                  </p>
                ) : null}
              </div>
              <Button asChild variant="primary" size="lg" className="w-full">
                <a href="/v1/server/ca.crt" download="olivares-ca.crt">
                  {t('serverTrust:setup.download')}
                </a>
              </Button>
              <AppLink
                href="/trust"
                className="inline-flex min-h-11 items-center underline underline-offset-2"
              >
                {t('serverTrust:setup.howto')}
              </AppLink>
            </>
          ) : null}
          {needsName(window.location.hostname) ? (
            <AppLink
              href="/settings?section=serverAddress"
              className="inline-flex min-h-11 items-center underline underline-offset-2"
            >
              {t('serverTrust:setup.name')}
            </AppLink>
          ) : null}
          <Button
            variant={fingerprint ? 'secondary' : 'primary'}
            className="w-full"
            onClick={() => setStep('person')}
          >
            {t('serverTrust:setup.continue')}
          </Button>
        </AuthSheet>
      </AuthShell>
    )
  }
  // Setup is a one-time door: once an admin exists, it is closed. Not for the person
  // who just submitted it: their own navigation decides, even while the next page is
  // still loading and the refreshed server info already says setup is done.
  if (
    serverInfo.data &&
    !serverInfo.data.setup_required &&
    !mutation.isPending &&
    !mutation.isSuccess
  ) {
    if (status === 'authenticated' && returning === 'unknown') return null
    if (status === 'authenticated') return <Navigate to={'/sessions' as '/'} />
    return <Navigate to="/login" />
  }

  // The engine's plain refusal of the token (handleSetup); a 403 with its own code, such as
  // residency_violation, or caused by the reverse proxy in front of the server says what it
  // is instead. It is the token field's own error: the sentence, the command that fixes it,
  // and the technical details folded.
  const proxyRefused = proxyRefusalText(mutation.error, t)
  const tokenRefused =
    mutation.error instanceof ApiError &&
    mutation.error.code === 'forbidden' &&
    !proxyRefused &&
    !form.formState.errors.token
  const submitError =
    tokenRefused || !mutation.error
      ? null
      : (proxyRefused ??
        (mutation.error instanceof ApiError
          ? mutation.error.code === 'weak_password'
            ? t('setup.weakPassword')
            : t(`errors:codes.${mutation.error.code}`, {
                defaultValue: t('errors:generic'),
              })
          : t('errors:generic')))

  const infoPolicy = serverInfo.data as
    { step_up_policy?: string; admin_step_up?: string } | undefined
  const stepUpPolicy =
    infoPolicy?.step_up_policy ??
    infoPolicy?.admin_step_up ??
    principal?.admin_step_up ??
    'none'

  const currentHost =
    typeof window !== 'undefined'
      ? classifyConsoleHost(window.location.hostname)
      : null
  const hostCannotHoldPasskey =
    currentHost !== null && !currentHost.relyingParty

  return (
    <AuthShell>
      <AuthSheet>
        <div className="flex flex-col gap-1">
          <h1 className="font-display text-title text-foreground">
            {t('setup.title')}
          </h1>
          <p className="text-body text-muted-foreground">
            {t('setup.subtitle')}
          </p>
        </div>
        {/* When opened by an IP literal or single-label host that cannot hold passkeys, always
         *  warn the administrator before setup completes. On a valid relying-party host
         *  (such as localhost), keep the elsewhere-origin notice gated on step-up policy. */}
        {hostCannotHoldPasskey ? (
          <PasskeyAddressNotice />
        ) : stepUpPolicy !== 'none' ? (
          <PasskeyAddressNotice onlyElsewhere />
        ) : null}
        <form
          onSubmit={form.handleSubmit((v) => mutation.mutate(v))}
          className="flex flex-col gap-4"
          noValidate
        >
          <Field
            label={t('setup.token')}
            htmlFor="token"
            error={
              form.formState.errors.token
                ? t('common:validation.required')
                : tokenRefused
                  ? t('setup.invalidToken')
                  : undefined
            }
            fix={
              form.formState.errors.token
                ? t('common:fix.required')
                : tokenRefused
                  ? withInlineCommands(t('setup.invalidTokenFix'))
                  : undefined
            }
            details={
              tokenRefused && mutation.error instanceof ApiError
                ? [
                    'POST /v1/setup',
                    mutation.error.status,
                    mutation.error.code,
                    mutation.error.requestId,
                  ]
                    .filter(Boolean)
                    .join(' · ')
                : undefined
            }
          >
            <Input
              id="token"
              mono
              autoComplete="off"
              placeholder={t('setup.tokenPlaceholder')}
              aria-describedby={
                form.formState.errors.token || tokenRefused
                  ? 'setup-token-where token-error'
                  : 'setup-token-where'
              }
              aria-invalid={!!form.formState.errors.token || tokenRefused}
              {...form.register('token')}
            />
          </Field>
          <details
            id="setup-token-where"
            className="-mt-2 text-caption text-muted-foreground"
          >
            <summary className="cursor-pointer">
              {t('serverTrust:setup.whereToken')}
            </summary>
            <div className="mt-2 flex flex-col gap-1.5">
              <span>{t('serverTrust:setup.whereIntro')}</span>
              <span>{t('serverTrust:setup.wherePackage')}</span>
              <CodeLine command={TOKEN_COMMANDS.package} />
              <span>{t('serverTrust:setup.whereOpenrc')}</span>
              <CodeLine command={TOKEN_COMMANDS.openrc} />
              <span>{t('serverTrust:setup.whereContainer')}</span>
              <CodeLine command={TOKEN_COMMANDS.container} />
              <span>{t('serverTrust:setup.lost')}</span>
              <CodeLine command={TOKEN_COMMANDS.containerNew} />
              <span>{t('serverTrust:setup.whereServer')}</span>
              <CodeLine command={TOKEN_COMMANDS.server} />
            </div>
          </details>
          <Field
            label={t('setup.name')}
            htmlFor="setup-name"
            description={t('setup.nameHelp')}
          >
            <Input
              id="setup-name"
              autoComplete="name"
              maxLength={128}
              {...form.register('display_name')}
            />
          </Field>
          <Field
            label={t('setup.email')}
            htmlFor="setup-email"
            error={
              form.formState.errors.email
                ? t('common:validation.email')
                : undefined
            }
            fix={t('common:fix.email')}
          >
            <Input
              id="setup-email"
              type="email"
              autoComplete="username"
              placeholder={t('serverTrust:setup.emailPlaceholder')}
              aria-invalid={!!form.formState.errors.email}
              {...form.register('email')}
            />
          </Field>
          <Field
            label={t('setup.password')}
            htmlFor="setup-password"
            description={t('serverTrust:setup.passwordHelp')}
            error={
              form.formState.errors.password
                ? form.getValues('password') === ''
                  ? t('common:validation.required')
                  : t('serverTrust:setup.passwordShort')
                : undefined
            }
            fix={
              form.getValues('password') === ''
                ? t('common:fix.required')
                : t('auth:invite.weakPasswordFix')
            }
          >
            <Input
              id="setup-password"
              type="password"
              autoComplete="new-password"
              aria-invalid={!!form.formState.errors.password}
              {...form.register('password')}
            />
          </Field>

          {submitError && (
            <p className="text-body text-danger" role="alert">
              {withInlineCommands(submitError)}
            </p>
          )}

          {serverInfo.data?.backup_key_required && (
            <div className="flex flex-col gap-2">
              <p className="text-caption text-muted-foreground">
                {backupKeyPath ? (
                  <Trans
                    t={t}
                    i18nKey="setup.backupKeyHint"
                    components={{
                      path: <PathText value={backupKeyPath} size="small" />,
                    }}
                  />
                ) : (
                  t('errors:generic')
                )}
              </p>
              <label
                className="flex items-start gap-2 text-body"
                htmlFor="backup-key-saved"
              >
                <Checkbox
                  id="backup-key-saved"
                  className="mt-0.5"
                  checked={backupKeySaved}
                  disabled={!backupKeyPath}
                  onCheckedChange={(checked) =>
                    setBackupKeySaved(checked === true)
                  }
                />
                {t('setup.backupKeySaved')}
              </label>
            </div>
          )}

          <Button
            type="submit"
            variant="primary"
            disabled={
              mutation.isPending ||
              (serverInfo.data?.backup_key_required === true &&
                (!backupKeySaved || !backupKeyPath))
            }
            className="w-full"
          >
            {mutation.isPending ? t('setup.creating') : t('setup.submit')}
          </Button>
        </form>
      </AuthSheet>
    </AuthShell>
  )
}
