// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// "Choose your own password": the one page a person reaches while their account
// still holds a password an administrator typed. The engine refuses every other
// request with 403 password_change_required until POST /v1/account/password
// succeeds; the shell sends such a session here (app-layout.tsx).
//
// The page leaves only through the principal: once the session's principal no
// longer carries the mark it renders the way into the console. Navigating on the
// 204 instead let the shell read the principal before the AuthProvider held the
// cleared one, and the shell sent the person straight back (release gate J2.3).
import { useQueryClient } from '@tanstack/react-query'
import { Navigate } from '@tanstack/react-router'
import { useId, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { AuthSheet, AuthShell } from '@/components/layout/auth-shell'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { queryKeys } from '@/lib/api'
import { http } from '@/lib/api/client'
import { ApiError } from '@/lib/api/errors'
import type { Whoami } from '@/lib/api/types'
import { useAuth } from '@/lib/auth/context'
import '@/features/account-setup/i18n'

export function ChoosePasswordPage() {
  const { t } = useTranslation(['accountSetup', 'auth'])
  const { status, principal } = useAuth()
  const queryClient = useQueryClient()
  const id = useId()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [pending, setPending] = useState(false)

  if (status === 'anonymous') return <Navigate to="/login" replace />
  // The password is the person's own (changed here, in another tab, or before a
  // reload): nothing holds them on this page.
  if (status === 'authenticated' && !principal?.password_change_required)
    return <Navigate to="/" replace />

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    if (next !== confirm) {
      setError(t('auth:invite.mismatch'))
      return
    }
    setError(null)
    setPending(true)
    try {
      await http.post<void>('/v1/account/password', {
        current_password: current,
        new_password: next,
      })
      // The 204 is the engine clearing the mark in the same write as the new
      // password: the principal says so at once, and a fresh read confirms it.
      // The page then leaves on its own, under the cleared principal.
      queryClient.setQueryData<Whoami>(queryKeys.whoami, (held) =>
        held ? { ...held, password_change_required: false } : held,
      )
      void queryClient.invalidateQueries({ queryKey: queryKeys.whoami })
    } catch (cause) {
      setError(
        cause instanceof ApiError
          ? cause.message
          : t('auth:passwordChange.failed'),
      )
      setPending(false)
    }
  }

  return (
    <AuthShell>
      <AuthSheet>
        <div className="flex flex-col gap-1">
          <h1 className="text-[1.375rem]/7 font-extrabold text-balance text-text">
            {t('choosePassword.title')}
          </h1>
          <p className="text-body text-pretty text-text-2">
            {t('choosePassword.body')}
          </p>
        </div>
        <form
          onSubmit={(event) => void submit(event)}
          className="flex flex-col gap-4"
          noValidate
        >
          <Field
            label={t('auth:passwordChange.current')}
            htmlFor={`${id}-current`}
          >
            <Input
              id={`${id}-current`}
              type="password"
              autoComplete="current-password"
              required
              value={current}
              onChange={(event) => setCurrent(event.target.value)}
              disabled={pending}
            />
          </Field>
          <Field
            label={t('auth:passwordChange.new')}
            htmlFor={`${id}-new`}
            description={t('auth:invite.passwordHint')}
          >
            <Input
              id={`${id}-new`}
              type="password"
              autoComplete="new-password"
              required
              value={next}
              onChange={(event) => setNext(event.target.value)}
              disabled={pending}
            />
          </Field>
          <Field
            label={t('auth:passwordChange.confirm')}
            htmlFor={`${id}-confirm`}
          >
            <Input
              id={`${id}-confirm`}
              type="password"
              autoComplete="new-password"
              required
              value={confirm}
              onChange={(event) => setConfirm(event.target.value)}
              disabled={pending}
            />
          </Field>
          {error && (
            <p className="text-body text-danger" role="alert">
              {error}
            </p>
          )}
          <Button
            type="submit"
            variant="primary"
            disabled={pending || !current || !next}
            className="w-full"
          >
            {pending
              ? t('auth:passwordChange.saving')
              : t('choosePassword.submit')}
          </Button>
        </form>
      </AuthSheet>
    </AuthShell>
  )
}
