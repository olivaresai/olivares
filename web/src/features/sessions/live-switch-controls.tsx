// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// CHANGING THE MODEL, THE EFFORT OR THE ACCOUNT OF THE OPEN SESSION, in the panel of the
// message box's model button. What the change does is said before it is made, in the engine's
// own answer (`dry_run`): from the next message, by starting the tool again on the same
// conversation, or in a new session that goes on from a summary the person reads first.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { toast } from '@/components/ui/toaster'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import {
  AccountUsage,
  AtLimit,
  hasFigures,
  limitReached,
} from '@/features/agentops/account-usage'
import { ToolMark } from '@/features/agentops/tool-mark'
import { currentControlFence } from '@/features/agentops/work-fence'
import { governanceKeys } from '@/features/governance/api'
import { ApiError } from '@/lib/api/errors'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { toolName } from '@/lib/api/sessions/engine-tools'
import {
  profileLabel,
  type ProviderProfileDTO,
  type RunDTO,
} from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { sessionsKeys } from './api'
import { switchChoice, switchRun } from './live-switch-api'
import './i18n'

/** The refusals the console says in the person's language; any other is the engine's own
 * sentence. */
const REFUSALS = new Set([
  'approval_required',
  'work_bound_relaunch_unsupported',
  'template_pins_model',
  'template_pins_effort',
])

/**
 * The accounts the session can go on with, its own tool's first, each with what is left of
 * its limits. An account at its limit is closed. A session that was given secrets stays on
 * its account (the engine refuses it any other), and the list says so, closed.
 */
export function AccountSelect({
  run,
  profiles,
  value,
  onPick,
}: {
  run: RunDTO
  profiles: readonly ProviderProfileDTO[]
  value: string
  onPick: (account: ProviderProfileDTO) => void
}) {
  const { t } = useTranslation('sessions')
  const accounts = useProfileList().data?.accounts
  const usable = profiles.filter(
    (p) =>
      p.profile_ref === run.provider_profile_ref ||
      (p.state === 'active' && p.local_environment && p.operable),
  )
  if (!usable.some((p) => p.profile_ref !== run.provider_profile_ref))
    return null
  const ordered = [
    ...usable.filter((p) => p.driver === run.provider_driver),
    ...usable.filter((p) => p.driver !== run.provider_driver),
  ]
  const held =
    !!run.secret_env?.some((s) => !s.grant) ||
    !!run.git_read ||
    !!run.credentials?.length
  return (
    <div className="flex flex-col gap-1">
      <label className="flex flex-col gap-1 text-caption text-text-2">
        {t('switch.account')}
        <Select
          value={value}
          disabled={held}
          onValueChange={(ref) => {
            const picked = ordered.find((p) => p.profile_ref === ref)
            if (picked) onPick(picked)
          }}
        >
          <SelectTrigger
            aria-label={t('switch.account')}
            data-testid="composer-account"
          >
            <SelectValue placeholder={t('switch.ownAccount')} />
          </SelectTrigger>
          <SelectContent>
            {ordered.map((p) => {
              const usage = accounts?.find(
                (a) => a.account_ref === p.profile_ref,
              )?.usage
              const full = !!limitReached(usage)
              return (
                <SelectItem
                  key={p.profile_ref}
                  value={p.profile_ref}
                  disabled={full && p.profile_ref !== run.provider_profile_ref}
                  hint={
                    full ? (
                      <AtLimit usage={usage} quiet />
                    ) : hasFigures(usage) ? (
                      <AccountUsage usage={usage} />
                    ) : undefined
                  }
                >
                  <span className="flex min-w-0 items-center gap-1.5">
                    <ToolMark driver={p.driver} />
                    <span className="min-w-0 truncate">
                      {p.driver === run.provider_driver
                        ? profileLabel(p)
                        : `${toolName(p.driver)} · ${profileLabel(p)}`}
                    </span>
                  </span>
                </SelectItem>
              )
            })}
          </SelectContent>
        </Select>
      </label>
      {held ? (
        <p className="text-caption text-text-2">{t('switch.holdsSecrets')}</p>
      ) : null}
    </div>
  )
}

/**
 * What the choice does to the session, and the button that does it. The engine is asked as
 * soon as the choice changes; an engine that cannot say (an older one, a read that failed)
 * leaves only what is always possible, a new session with the choice (`children`).
 */
export function LiveSwitch({
  run,
  change,
  onSwitched,
  onReview,
  keeps,
  children,
}: {
  run: RunDTO
  /** What changes of the session (`switchChoice`), or null when only a new session can. */
  change: ReturnType<typeof switchChoice>
  onSwitched: () => void
  /** The change needs a new session: the summary it starts from is read first. */
  onReview: () => void
  /** The sentence for a choice this session cannot take. */
  keeps: string
  children: (offered: boolean) => ReactNode
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const qc = useQueryClient()
  const preview = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'switch-preview',
      run.run_ref,
      // The engine's answer holds for this run as it is: at work, at rest, on this choice.
      run.state,
      run.provider_profile_ref,
      run.model_ref,
      run.effort,
      change,
    ],
    queryFn: async ({ signal }) =>
      switchRun(
        run.run_ref,
        {
          ...change,
          work_lease_fence: await currentControlFence(run, {
            tenant: activeTenant,
            signal,
          }),
          dry_run: true,
        },
        { tenant: activeTenant, signal },
      ),
    enabled: change !== null,
    retry: false,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })
  const apply = useMutation({
    // `tenant` is the one the change was asked in, whatever is on screen when it is sent.
    mutationFn: async ({
      tenant,
      body,
    }: {
      tenant: string | null
      body: NonNullable<typeof change>
    }) =>
      switchRun(
        run.run_ref,
        {
          ...body,
          work_lease_fence: await currentControlFence(run, { tenant }),
        },
        { tenant },
      ),
    onSuccess: (answer) => {
      toast.success(
        t(
          answer.waiting_approval
            ? 'switch.waits'
            : answer.mode_applied === 'live_hot'
              ? 'switch.doneHot'
              : 'switch.doneRelaunch',
        ),
      )
      onSwitched()
    },
    onError: (error) =>
      toast.error(
        error instanceof ApiError
          ? REFUSALS.has(error.code)
            ? t(`switch.refused.${error.code}`)
            : error.message
          : t('move.failed'),
      ),
    onSettled: (_answer, error, { tenant }) => {
      void qc.invalidateQueries({
        queryKey: agentOpsKeys.all(tenant),
        // A change that was made is not asked about again while its panel closes.
        predicate: ({ queryKey }) =>
          error !== null || !queryKey.includes('switch-preview'),
      })
      void qc.invalidateQueries({ queryKey: sessionsKeys.all(tenant) })
      void qc.invalidateQueries({ queryKey: governanceKeys.approvals(tenant) })
    },
  })

  const answer = change && !preview.isError ? preview.data : undefined
  if (change && preview.isPending)
    return (
      <>
        <p role="status" className="text-caption text-text-2">
          {t('switch.checking')}
        </p>
        {children(false)}
      </>
    )
  if (!answer)
    return (
      <>
        <p className="text-caption text-text-2">{keeps}</p>
        {children(false)}
      </>
    )
  const asks = !answer.allowed && answer.refusal_code === 'approval_required'
  const offered = answer.allowed || asks
  const reason =
    answer.refusal_code && REFUSALS.has(answer.refusal_code)
      ? t(`switch.refused.${answer.refusal_code}`)
      : answer.refusal_reason || keeps
  return (
    <>
      <p
        role="status"
        data-testid="composer-switch-says"
        className="text-caption text-text-2"
      >
        {offered ? t(`switch.mode.${answer.mode_applied}`) : reason}
        {asks ? ` ${reason}` : null}
      </p>
      {offered ? (
        <Button
          type="button"
          variant="secondary"
          size="sm"
          data-testid="composer-switch"
          disabled={apply.isPending}
          onClick={() =>
            answer.mode_applied === 'handoff_created'
              ? onReview()
              : change && apply.mutate({ tenant: activeTenant, body: change })
          }
        >
          {t(
            answer.mode_applied === 'handoff_created'
              ? 'switch.review'
              : asks
                ? 'switch.ask'
                : 'switch.apply',
          )}
        </Button>
      ) : null}
      {children(offered)}
    </>
  )
}
