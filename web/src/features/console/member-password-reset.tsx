// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CircleAlert, Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { CopyStatus } from '@/components/ui/copy-button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import type { CopyState } from '@/components/ui/use-copy'
import { AAL, RequireAssuranceDialog } from '@/features/identity/assurance'
import { copySecret } from '@/features/vault/clipboard'
import { ApiError } from '@/lib/api/errors'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { consoleApi, consoleKeys, type RosterMemberDTO } from './api'
import './i18n'

/** The engine's shortest password (core/auth MinPasswordLen). */
export const MIN_PASSWORD_LENGTH = 8

// Letters and digits a person reads aloud or types without confusing them (no 0/O, 1/l/I).
const ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'

/** A temporary password of 16 characters from the browser's cryptographic source. */
export function generatePassword(): string {
  const bytes = new Uint8Array(16)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, (b) => ALPHABET[b % ALPHABET.length]).join('')
}

/** The refusals of POST /v1/members/{id}/password, by code, in the console's words. */
const REFUSALS: Record<string, string> = {
  sso_account: 'console:members.passwordResetSso',
  account_has_own_credentials: 'console:members.passwordResetOwnCredentials',
  cannot_reset_own_password: 'console:members.passwordResetOwn',
  role_ceiling: 'console:members.passwordResetCeiling',
  weak_password: 'console:members.passwordResetWeak',
}

/**
 * An administrator's reset of a member's forgotten password (People › a member › Reset
 * password). The temporary password is typed, masked, or generated and shown here once, in
 * the monospace face with a Copy beside Generate (the copy leaves the clipboard after a short
 * while, as every secret's does), to be given to the person; they choose their own at the
 * next sign-in, and every session they had ends. It is never kept: closing the dialog
 * forgets it. While the reset is on its way the password cannot be edited or replaced.
 */
export function MemberPasswordResetDialog({
  member,
  tenant,
  onClose,
}: {
  member: RosterMemberDTO
  tenant: string | null
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const [password, setPassword] = useState('')
  const [generated, setGenerated] = useState(false)
  const [copied, setCopied] = useState<CopyState>('idle')
  const [refused, setRefused] = useState('')
  // The tenant travels in the variables of mutate(), as every console write's does.
  const mutation = usePrivilegedMutation<
    { password: string; tenant: string | null },
    void
  >({
    stepUpAction: 'resetPassword',
    mutationFn: ({ password, tenant }) => {
      setRefused('')
      return consoleApi.resetMemberPassword(member.user_id, password, {
        tenant,
      })
    },
    onError: (err) => {
      if (!(err instanceof ApiError)) return false
      const key =
        err.detailString('remedy_key') === 'role_ceiling_directory'
          ? 'errors:roleCeiling.directory'
          : REFUSALS[err.code ?? '']
      if (!key) return false
      setRefused(t(key))
      return true
    },
    invalidateKeys: (_data, vars) => [consoleKeys.members(vars.tenant)],
    successMessage: t('console:members.passwordResetDone', {
      email: member.email,
    }),
    onDone: onClose,
  })
  const short = password.length < MIN_PASSWORD_LENGTH
  return (
    <RequireAssuranceDialog
      minAal={AAL.HARDWARE}
      action="resetPassword"
      onOpenChange={(open) => !open && onClose()}
      title={t('console:members.passwordResetTitle')}
    >
      <ConfirmDialog
        open
        onOpenChange={(open) => !open && onClose()}
        title={t('console:members.passwordResetTitle')}
        description={t('console:members.passwordResetBody', {
          email: member.email,
        })}
        confirmLabel={t('console:members.passwordReset')}
        tone="danger"
        confirmDisabled={short}
        pending={mutation.isPending}
        onConfirm={() => mutation.mutate({ password, tenant })}
      >
        <Field
          label={t('console:members.passwordResetField')}
          description={
            generated
              ? t('console:members.passwordResetShownOnce')
              : t('console:members.passwordResetHint', {
                  n: MIN_PASSWORD_LENGTH,
                })
          }
          required
        >
          {(control) => (
            // The password has the dialog's whole width and its actions a row of their own
            // under it, so a long word for Generate or Copy never narrows it on a phone.
            <div className="flex flex-col gap-2">
              <Input
                {...control}
                type={generated ? 'text' : 'password'}
                mono={generated}
                autoComplete="new-password"
                spellCheck={false}
                value={password}
                disabled={mutation.isPending}
                onChange={(e) => {
                  setPassword(e.target.value)
                  setGenerated(false)
                  setCopied('idle')
                }}
              />
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={mutation.isPending}
                  onClick={() => {
                    setPassword(generatePassword())
                    setGenerated(true)
                    setCopied('idle')
                  }}
                >
                  {t('console:members.passwordResetGenerate')}
                </Button>
                {generated ? (
                  <Button
                    type="button"
                    variant="secondary"
                    offlineOk
                    onClick={() => {
                      void copySecret(password).then((ok) =>
                        setCopied(ok ? 'copied' : 'failed'),
                      )
                    }}
                  >
                    <Copy aria-hidden="true" />
                    {t('console:members.passwordResetCopy')}
                  </Button>
                ) : null}
                <CopyStatus
                  state={copied}
                  copied={t('common:ui.copy.copied')}
                  failed={t('common:ui.copy.failed')}
                  showFailure
                />
              </div>
            </div>
          )}
        </Field>
        {refused ? (
          <Notice tone="bad" icon={<CircleAlert />} className="mt-3">
            {refused}
          </Notice>
        ) : null}
      </ConfirmDialog>
    </RequireAssuranceDialog>
  )
}
