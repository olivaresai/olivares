// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SETTING UP THE AUTHENTICATOR APP, wherever a person does it: Settings › Sign-in and
// security, or the step-up of an act that asked for a code (assurance.tsx). The QR and the
// secret are shown once, the app's code proves possession, and the recovery codes are
// revealed once with an explicit «I saved them»: after that nobody can read them again.
import { useMutation } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { ApiError } from '@/lib/api/errors'
import { totpApi, type TOTPEnrolmentDTO } from './api'

/** The honest failure line: a 403 step_up_required names the deployment's extra check for
 *  administrative actions, a 503 names the unwired sealer unless the server could not read
 *  what decides the act just now; other 403 refusals (role/policy
 *  or edition) preserve the engine's own message or fall back to standard refusal copy. */
export function totpErrorMessage(
  err: unknown,
  t: (k: string) => string,
): string {
  if (err instanceof ApiError && err.isStepUpRequired)
    return t('identity:totp.stepUpRequired')
  if (err instanceof ApiError && err.isUnreadDecision && err.message)
    return err.message
  if (err instanceof ApiError && err.status === 503)
    return t('identity:totp.sealerUnavailable')
  if (err instanceof ApiError && err.isEditionRefusal)
    return err.message || t('errors:notInEdition.generic')
  if (err instanceof ApiError && err.isForbidden)
    return err.message || t('errors:codes.forbidden')
  if (err instanceof Error && err.message) return err.message
  return t('common:status.error')
}

export function TOTPSetup({
  startLabel,
  doneLabel,
  onActivated,
  onDone,
  beside,
  idPrefix = 'totp',
}: {
  /** The button that starts the setup. */
  startLabel: string
  /** The button under the recovery codes, once the person has saved them. */
  doneLabel: string
  /** The factor is active (the engine has its code); the codes are still on screen. */
  onActivated?: () => void
  /** The person saved the recovery codes. */
  onDone?: () => void
  /** Shown beside the start button. */
  beside?: ReactNode
  idPrefix?: string
}) {
  const { t } = useTranslation(['identity', 'common', 'errors'])
  const [enrolment, setEnrolment] = useState<TOTPEnrolmentDTO | null>(null)
  const [code, setCode] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [error, setError] = useState<string | null>(null)

  const begin = useMutation({
    mutationFn: () => totpApi.enrol({}),
    onSuccess: (dto) => {
      setError(null)
      setCode('')
      setEnrolment(dto)
    },
    onError: (err) => setError(totpErrorMessage(err, t)),
  })
  const activate = useMutation({
    mutationFn: () => totpApi.activate({ code }),
    onSuccess: (res) => {
      setError(null)
      setEnrolment(null)
      setCode('')
      setRecoveryCodes(res.recovery_codes ?? [])
      onActivated?.()
    },
    onError: (err) => setError(totpErrorMessage(err, t)),
  })
  const codeId = `${idPrefix}-activate-code`

  return (
    <>
      {enrolment ? (
        <div className="mt-4 flex flex-col gap-3">
          <p className="text-body text-muted-foreground">
            {t('identity:totp.scanPrompt')}
          </p>
          <div className="flex flex-col items-start gap-4 sm:flex-row">
            <img
              src={`data:image/png;base64,${enrolment.qr_png_base64}`}
              alt={t('identity:totp.qrAlt')}
              width={192}
              height={192}
              // eslint-disable-next-line olivares/no-raw-palette -- a QR code needs a white quiet zone to scan, in every theme
              className="rounded border border-border bg-white p-2"
            />
            <div className="flex flex-col gap-2 break-all">
              <p className="text-caption text-muted-foreground">
                {t('identity:totp.manualEntry')}
              </p>
              <code className="rounded bg-muted px-2 py-1 font-mono text-body">
                {enrolment.secret}
              </code>
            </div>
          </div>
          <form
            className="flex flex-col gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              activate.mutate()
            }}
          >
            <Field label={t('identity:totp.codeLabel')} htmlFor={codeId}>
              <Input
                id={codeId}
                inputMode="numeric"
                autoComplete="one-time-code"
                value={code}
                onChange={(e) => setCode(e.target.value)}
                placeholder="000000"
                className="w-32"
              />
            </Field>
            <div className="flex gap-2">
              <Button
                type="submit"
                variant="primary"
                disabled={activate.isPending || code.trim().length < 6}
              >
                {activate.isPending
                  ? t('common:privileged.working')
                  : t('identity:totp.activate')}
              </Button>
              <Button
                type="button"
                variant="ghost"
                onClick={() => setEnrolment(null)}
                offlineOk
              >
                {t('common:actions.cancel')}
              </Button>
            </div>
          </form>
        </div>
      ) : recoveryCodes ? (
        <div className="mt-4 flex flex-col gap-3">
          <p className="text-body text-danger" role="alert">
            {t('identity:totp.recoveryWarning')}
          </p>
          <ul className="grid grid-cols-1 gap-1 font-mono text-body sm:grid-cols-2">
            {recoveryCodes.map((c) => (
              <li key={c} className="rounded bg-muted px-2 py-1">
                {c}
              </li>
            ))}
          </ul>
          <div>
            <Button
              variant="primary"
              onClick={() => {
                setRecoveryCodes(null)
                onDone?.()
              }}
            >
              {doneLabel}
            </Button>
          </div>
        </div>
      ) : (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button
            variant="primary"
            onClick={() => begin.mutate()}
            disabled={begin.isPending}
          >
            {startLabel}
          </Button>
          {beside}
        </div>
      )}
      {error ? (
        <p className="mt-3 text-body text-danger" role="alert">
          {error}
        </p>
      ) : null}
    </>
  )
}
