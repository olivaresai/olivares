// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Two more runtime rows. Idle compaction, a Claude Code profile's: a session with no input
// or output for longer than N minutes gets Claude Code's /compact before its next turn.
// The configuration directory, any tool's profile's: the engine gives it to the profile's
// owner and to superadmins only, and this shows it when it is given.
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PathText } from '@/components/ui/path-text'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import './i18n'

const MAX_IDLE_MINUTES = 1440

/** The minutes typed, 0 for none (empty), or undefined when not a whole number in range. */
function minutesOf(text: string): number | undefined {
  const typed = text.trim()
  if (typed === '') return 0
  if (!/^[1-9]\d*$/.test(typed)) return undefined
  const minutes = Number(typed)
  return minutes <= MAX_IDLE_MINUTES ? minutes : undefined
}

export function IdleCompaction({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const stored = account.idle_compact_minutes ?? 0
  const [text, setText] = useState(stored ? String(stored) : '')
  const [problem, setProblem] = useState<string | null>(null)
  const minutes = minutesOf(text)
  let error = problem ?? undefined
  if (minutes === undefined) error = t('runtime.idleCompactInvalid')
  // The tenant travels in the mutation's variables, never from the render that runs it.
  const save = usePrivilegedMutation<
    { value: number; tenant: string | null },
    unknown
  >({
    stepUpAction: 'agentTools',
    mutationFn: ({ value, tenant }, authority) =>
      agentOpsApi.patchProfile(
        account.account_ref,
        { idle_compact_minutes: value },
        { tenant, dispatchGuard: authority.dispatchGuard },
      ),
    successMessage: t('runtime.saved'),
    // The lists of the tenant the write was asked in (its variables), not the render's.
    invalidateKeys: (_data, { tenant }) => [
      agentOpsKeys.accounts(tenant, boundary.epoch),
      agentOpsKeys.profiles(tenant, boundary.epoch),
    ],
    onDone: () => setProblem(null),
    onError: (err) => {
      if (
        err instanceof ApiError &&
        (err.status === 400 || err.status === 422)
      ) {
        setProblem(err.message)
        return true
      }
      return false
    },
  })
  return (
    <>
      <Field
        label={t('runtime.idleCompact')}
        description={t('runtime.idleCompactHint')}
        error={error}
        fix={
          minutes === undefined
            ? t('common:fix.wholeNumber')
            : t('common:fix.rejected')
        }
      >
        <Input
          value={text}
          onChange={(event) => setText(event.target.value)}
          inputMode="numeric"
          autoComplete="off"
          spellCheck={false}
          placeholder={t('runtime.idleCompactPlaceholder')}
        />
      </Field>
      {minutes !== stored ? (
        <Button
          className="self-start"
          disabled={minutes === undefined || save.isPending}
          onClick={() =>
            minutes !== undefined &&
            save.mutate({ value: minutes, tenant: activeTenant })
          }
        >
          {t('runtime.saveIdleCompact')}
        </Button>
      ) : null}
    </>
  )
}

/** The profile's configuration directory, when the engine gives it to this person. */
export function ConfigDir({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  if (!account.config_dir) return null
  return (
    <div className="flex flex-col gap-1">
      <span className="text-body font-medium text-text">
        {t('runtime.configDir')}
      </span>
      <PathText value={account.config_dir} tone="muted" size="small" />
    </div>
  )
}
