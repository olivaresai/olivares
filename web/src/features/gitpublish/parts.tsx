// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Small pieces the Git publication screens share: the state badge, the authority line an
// action carries, and the panel that says what an answer means.
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useStepUpSatisfied } from '@/features/identity/assurance'
import { useAuth } from '@/lib/auth/context'
import { usePermissionWords } from '@/lib/auth/permission-words'
import { cn } from '@/lib/utils'
import {
  actionAuthority,
  refusalKey,
  secretWayOut,
  stateTone,
  type GovernedAction,
  type PublicationOutcome,
} from './model'
import type { IntentState } from './types'
import './i18n'

export function IntentStateBadge({ state }: { state: IntentState }) {
  const { t } = useTranslation('gitpublish')
  return <Badge variant={stateTone(state)}>{t(`states.${state}`)}</Badge>
}

/** The authority the engine mounts an action with, stated before the operator acts. An
 * AAL3 route floor is the administrative step-up, which the deployment's policy decides
 * (off by default), so the extra check is named only when this session does not meet it.
 * Beside the act itself it is said only while something is missing: a person who has the
 * access reads «Requires write access» as the reason why the button does not answer. */
export function AuthorityNote({
  action,
  always = false,
  className,
}: {
  action: GovernedAction
  /** The list of what each action requires, which says it to everybody. */
  always?: boolean
  className?: string
}) {
  const { t } = useTranslation('gitpublish')
  const { can } = useAuth()
  const stepUpSatisfied = useStepUpSatisfied()
  const permissionWords = usePermissionWords()
  const { permission, aal3 } = actionAuthority(action)
  const access = permissionWords(permission)
  const stepUpMissing = aal3 && !stepUpSatisfied
  if (!always && can(actionAuthority(action).permission) && !stepUpMissing)
    return null
  return (
    <p className={cn('text-caption text-muted-foreground', className)}>
      {stepUpMissing
        ? t('authority.requiresStepUp', { permission: access })
        : t('authority.requires', { permission: access })}
    </p>
  )
}

/** The look at an intent, named by its whole id. The label may wrap at any character and
 * the button grows in height: a button that never wraps is as wide as its 36-character id
 * and widens its dialog's grid column past a 390 px screen. */
function OpenIntentButton({
  id,
  onOpenIntent,
}: {
  id: string
  onOpenIntent: (id: string) => void
}) {
  const { t } = useTranslation('gitpublish')
  return (
    <Button
      size="sm"
      variant="outline"
      className="h-auto min-h-7 max-w-full whitespace-normal break-all py-1"
      onClick={() => onOpenIntent(id)}
    >
      {t('intents.open', { id })}
    </Button>
  )
}

/**
 * What an answer means, in the operator's terms. Every branch that follows a dispatch
 * offers only reconcile or a look at the intent — never a resend.
 */
export function OutcomePanel({
  outcome,
  onOpenIntent,
  onReconcile,
  reconciling = false,
  canReconcile,
}: {
  outcome: PublicationOutcome
  onOpenIntent: (id: string) => void
  onReconcile?: (id: string) => void
  reconciling?: boolean
  canReconcile: boolean
}) {
  const { t } = useTranslation('gitpublish')
  switch (outcome.kind) {
    case 'settled':
      return (
        <section
          role="status"
          className="space-y-2 rounded-md border border-success-line bg-success-soft p-3 text-body"
        >
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="font-medium text-success">
              {t('outcome.settled.title')}
            </h3>
            <IntentStateBadge state={outcome.intent.state} />
          </div>
          <p className="text-foreground">
            {t(`receipts.${outcome.intent.receipt}`)}
          </p>
          <OpenIntentButton
            id={outcome.intent.id}
            onOpenIntent={onOpenIntent}
          />
        </section>
      )
    case 'uncertain':
      return (
        <section
          role="status"
          className="space-y-2 rounded-md border border-warning-line bg-warning-soft p-3 text-body"
        >
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="font-medium text-warning">
              {t('outcome.uncertain.title')}
            </h3>
            <IntentStateBadge state={outcome.intent.state} />
          </div>
          <p className="text-foreground">{t('outcome.uncertain.body')}</p>
          <div className="flex flex-wrap gap-2">
            {canReconcile && onReconcile ? (
              <Button
                size="sm"
                variant="primary"
                disabled={reconciling}
                onClick={() => onReconcile(outcome.intent.id)}
              >
                {t('actions.reconcile')}
              </Button>
            ) : null}
            <OpenIntentButton
              id={outcome.intent.id}
              onOpenIntent={onOpenIntent}
            />
          </div>
        </section>
      )
    case 'rejected':
      return (
        <section
          role="alert"
          className="space-y-2 rounded-md border border-danger-line bg-danger-soft p-3 text-body"
        >
          <h3 className="font-medium text-danger">
            {t('outcome.rejected.title')}
          </h3>
          <p className="text-foreground">
            {outcome.intent.reason
              ? t(refusalKey(outcome.intent.reason))
              : t('outcome.rejected.body')}
          </p>
          {outcome.intent.reason ? (
            <code className="break-all font-mono text-caption">
              {outcome.intent.reason}
            </code>
          ) : null}
          <div>
            <OpenIntentButton
              id={outcome.intent.id}
              onOpenIntent={onOpenIntent}
            />
          </div>
        </section>
      )
    case 'refused':
      return (
        <section
          role="alert"
          className="space-y-2 rounded-md border border-danger-line bg-danger-soft p-3 text-body"
        >
          <h3 className="font-medium text-danger">
            {t('outcome.refused.title')}
          </h3>
          <p className="text-foreground">
            {outcome.reason
              ? t(
                  outcome.code === 'commit_refused'
                    ? `commitRefused.${outcome.reason}`
                    : `refusalReasons.${outcome.reason}`,
                )
              : t(refusalKey(outcome.code))}
          </p>
          {outcome.secret ? (
            <p className="break-words text-foreground">
              {secretWayOut(outcome.secret, t)}
            </p>
          ) : null}
          {outcome.detail ? (
            <p className="font-mono text-caption break-words text-foreground">
              {outcome.detail}
            </p>
          ) : null}
          <p className="text-caption text-muted-foreground">
            {t('outcome.refused.code')}{' '}
            <code className="font-mono">{outcome.code}</code>
          </p>
          {outcome.intentId ? (
            <OpenIntentButton
              id={outcome.intentId}
              onOpenIntent={onOpenIntent}
            />
          ) : null}
        </section>
      )
    case 'unknown':
      return (
        <section
          role="alert"
          className="space-y-2 rounded-md border border-warning-line bg-warning-soft p-3 text-body"
        >
          <h3 className="font-medium text-warning">
            {t('outcome.unknown.title')}
          </h3>
          <p className="text-foreground">{t('outcome.unknown.body')}</p>
        </section>
      )
  }
}
