// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The profile's defaults for its new sessions: the model a session starts on and the effort
// it runs at when nobody picks one. Every new session of the profile starts on them, from
// the console, the CLI or the API; a session that picks its own keeps its own, and a
// resumed one keeps what it ran. The choices are the profile's live catalog, in the same
// picker as New session (ModelEffortFields), so the list is the tool's and nothing here
// names a model. The engine checks what is saved: a model nobody may run is refused at
// launch, as a typed one is.
//
// Claude Code and Codex take both at launch (Codex: the model on thread/start, the effort
// on every turn). What a Codex session may do (its sandbox and approval policy) is not a
// default here: it follows the session's permission, as for every tool.
//
// Who changes them is who changes how the profile launches: on a person's own profile its
// owner, on a profile nobody owns its administrators (sessions:profile:admin). Who may only
// launch on a shared profile reads them, as the engine refuses their write (403).
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { KvList, KvRow } from '@/components/ui/kv'
import { ModelEffortFields } from '@/features/agentops/model-effort-picker'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useOwnAccount } from './own-account'
import './i18n'

type Defaults = { model: string; effort: string }

export function SessionDefaults({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { can } = useAuth()
  const own = useOwnAccount(account)
  if (own || can('sessions:profile:admin'))
    return <SessionDefaultsEditor account={account} />
  return (
    <div className="flex flex-col gap-2">
      <span className="text-body font-medium text-text">
        {t('runtime.defaults')}
      </span>
      <KvList>
        <SessionDefaultsSummary account={account} />
      </KvList>
    </div>
  )
}

function SessionDefaultsEditor({ account }: { account: ProviderAccountDTO }) {
  const { t } = useTranslation('agentTools')
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const stored: Defaults = {
    model: account.default_model ?? '',
    effort: account.default_effort ?? '',
  }
  const [draft, setDraft] = useState<Defaults>(stored)
  const [problem, setProblem] = useState<string | null>(null)
  // The tenant travels in the mutation's variables, never from the render that runs it.
  const save = usePrivilegedMutation<
    { value: Defaults; tenant: string | null },
    unknown
  >({
    stepUpAction: 'agentTools',
    mutationFn: ({ value, tenant }, authority) =>
      agentOpsApi.patchProfile(
        account.account_ref,
        { default_model: value.model, default_effort: value.effort },
        { tenant, dispatchGuard: authority.dispatchGuard },
      ),
    successMessage: t('runtime.saved'),
    // The lists of the tenant the write was asked in (its variables), not the render's,
    // and the profile's catalog, which says these defaults to every picker.
    invalidateKeys: (_data, { tenant }) => [
      agentOpsKeys.accounts(tenant, boundary.epoch),
      agentOpsKeys.profiles(tenant, boundary.epoch),
      agentOpsKeys.profileModels(tenant, boundary.epoch, account.account_ref),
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
  const changed = draft.model !== stored.model || draft.effort !== stored.effort
  return (
    <div className="flex flex-col gap-2">
      <span className="text-body font-medium text-text">
        {t('runtime.defaults')}
      </span>
      <p className="text-caption text-text-2">{t('runtime.defaultsHint')}</p>
      {/* The tool's own defaults, never this profile's: "" here withdraws the profile's. */}
      <ModelEffortFields
        profileRef={account.account_ref}
        driver={account.driver}
        model={draft.model}
        effort={draft.effort}
        onChange={(next) => {
          setProblem(null)
          setDraft(next)
        }}
        enabled
        profileDefaults={false}
      />
      {problem ? (
        <p role="alert" className="text-caption text-danger">
          {problem}
        </p>
      ) : null}
      {changed ? (
        <Button
          className="self-start"
          disabled={save.isPending}
          onClick={() => save.mutate({ value: draft, tenant: activeTenant })}
        >
          {t('runtime.saveDefaults')}
        </Button>
      ) : null}
    </div>
  )
}

/** The defaults as a person who may read the profile and not change it reads them. */
export function SessionDefaultsSummary({
  account,
}: {
  account: ProviderAccountDTO
}) {
  const { t } = useTranslation('agentTools')
  const { t: tOps } = useTranslation('agentops')
  const effort = account.default_effort
  return (
    <>
      <KvRow label={t('runtime.defaultModel')} mono={!!account.default_model}>
        {account.default_model || t('runtime.toolDefault')}
      </KvRow>
      <KvRow label={t('runtime.defaultEffort')}>
        {effort
          ? tOps(`effort.${effort}`, { defaultValue: effort })
          : t('runtime.toolDefault')}
      </KvRow>
    </>
  )
}
