// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useMutation } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { AuthShell } from '@/components/layout/auth-shell'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { toast } from '@/components/ui/toaster'
import { authApi } from '@/lib/api/endpoints'
import { ApiError } from '@/lib/api/errors'
import '@/features/server-trust/i18n'

// The account rules the engine and the appliance's helper enforce
// (core/secure/hostaccount.go); checked here only to answer before a round trip.
const ACCOUNT = /^[a-z_][a-z0-9_-]{0,31}$/
const MIN_PASSWORD = 12

/** Whether this server's first run offers the host administrator step: only a
 * seedless appliance image whose host has no administrator yet. Any failure to
 * ask is "no": the step is an addition, never a gate on the product. */
export async function hostStepOpen(): Promise<boolean> {
  try {
    return (await authApi.hostAdminState()).state === 'open'
  } catch {
    return false
  }
}

/**
 * The host administrator step: right after the first product
 * administrator, on a seedless appliance image, that person makes their own
 * host account, in wheel, for Cockpit (port 9090) and SSH. It sends the setup
 * token the person already typed (or asks for it when they come back later);
 * the engine hashes the password and the appliance's one-shot helper creates
 * the account once.
 */
export function HostAccountStep({
  token: knownToken,
  onDone,
}: {
  token: string
  onDone: () => void
}) {
  const { t } = useTranslation(['serverTrust', 'auth'])
  const [token, setToken] = useState(knownToken)
  const [account, setAccount] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [checked, setChecked] = useState(false)
  const cockpit = `https://${window.location.hostname}:9090`

  const accountError =
    checked && !ACCOUNT.test(account)
      ? t('setup.hostAccountInvalid')
      : undefined
  const passwordError =
    checked && (password.length < MIN_PASSWORD || password === account)
      ? t('setup.hostPasswordWeak')
      : undefined
  const confirmError =
    checked && confirm !== password ? t('setup.hostMismatch') : undefined

  const mutation = useMutation({
    mutationFn: () =>
      authApi.createHostAdmin({ token: token.trim(), account, password }),
    onSuccess: (created) => {
      toast.success(
        t('setup.hostDone', { account: created.account, url: cockpit }),
      )
      onDone()
    },
  })

  const code = mutation.error instanceof ApiError ? mutation.error.code : ''
  const submitError = !mutation.error
    ? null
    : code === 'forbidden'
      ? t('auth:setup.invalidToken')
      : code === 'host_account_name_invalid'
        ? t('setup.hostAccountInvalid')
        : code === 'host_password_weak'
          ? t('setup.hostPasswordWeak')
          : code === 'host_admin_closed' || code === 'host_admin_exists'
            ? t('setup.hostAlready')
            : t('setup.hostFailed')

  function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    if (
      !token.trim() ||
      !ACCOUNT.test(account) ||
      password.length < MIN_PASSWORD ||
      password === account ||
      confirm !== password
    )
      return
    mutation.mutate()
  }

  return (
    <AuthShell>
      <Card>
        <div className="p-6">
          <div className="mb-5 flex flex-col gap-1">
            <h1 className="font-display text-title text-foreground">
              {t('setup.hostTitle')}
            </h1>
            <p className="text-body text-muted-foreground">
              {t('setup.hostBody', { url: cockpit })}
            </p>
          </div>
          <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
            {knownToken ? null : (
              <Field label={t('auth:setup.token')} htmlFor="host-token">
                <Input
                  id="host-token"
                  mono
                  autoComplete="off"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
              </Field>
            )}
            <Field
              label={t('setup.hostAccount')}
              htmlFor="host-account"
              description={t('setup.hostAccountHelp')}
              error={accountError}
              fix={accountError && t('common:fix.pickOther')}
            >
              <Input
                id="host-account"
                autoComplete="username"
                autoCapitalize="none"
                spellCheck={false}
                aria-invalid={!!accountError}
                value={account}
                onChange={(e) => setAccount(e.target.value)}
              />
            </Field>
            <Field
              label={t('setup.hostPassword')}
              htmlFor="host-password"
              description={t('setup.hostPasswordHelp')}
              error={passwordError}
              fix={passwordError && t('auth:invite.weakPasswordFix')}
            >
              <Input
                id="host-password"
                type="password"
                autoComplete="new-password"
                aria-invalid={!!passwordError}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </Field>
            <Field
              label={t('setup.hostConfirm')}
              htmlFor="host-confirm"
              error={confirmError}
              fix={confirmError && t('auth:invite.mismatchFix')}
            >
              <Input
                id="host-confirm"
                type="password"
                autoComplete="new-password"
                aria-invalid={!!confirmError}
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </Field>
            {submitError && (
              <p className="text-body text-danger" role="alert">
                {submitError}
              </p>
            )}
            <Button
              type="submit"
              variant="primary"
              disabled={mutation.isPending}
              className="w-full"
            >
              {t('setup.hostCreate')}
            </Button>
          </form>
        </div>
      </Card>
    </AuthShell>
  )
}
