// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHERE THE RULES ARE, FROM WHERE THEY ARE MET. The approvals page names the rules that made
// it wait, and the rules page names the other pages that hold rules of their own. Each link
// is offered only where its page opens for this person.
import { useQuery } from '@tanstack/react-query'
import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { readableAction } from '@/components/layout/bell-events'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { AppLink } from '@/components/ui/app-link'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Skeleton } from '@/components/ui/skeleton'
import { useViewAccess } from '@/features/navigation/authorization'
import {
  viewById,
  viewDescription,
  viewLabel,
} from '@/features/navigation/model'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { governanceApi, governanceKeys } from './api'
import './i18n'
import type { ApprovalSpec } from './types'

/** The pages, besides this place's own two, where a rule that can stop or hold an agent is
 * written. */
const RULE_PAGES = [
  'routinePolicies',
  'claudePolicy',
  'inferenceProxy',
  'security',
  'killswitch',
]

function useRulePages() {
  const { t } = useTranslation('nav')
  const { listed } = useViewAccess()
  return RULE_PAGES.flatMap((id) => {
    const view = viewById(id)
    return view && listed(view)
      ? [
          {
            id,
            href: view.path,
            label: viewLabel(t, id),
            does: viewDescription(t, id),
          },
        ]
      : []
  })
}

/** What an approval rule waits for, in words: the action, what it acts on, or any request. */
function RuleWhen({ spec }: { spec: ApprovalSpec }): ReactNode {
  const { t } = useTranslation('governance')
  const action = spec.match?.action
  const target = spec.match?.subject_kind
  if (action && target)
    return t('rulesThatAsk.actionOn', {
      action: readableAction(action),
      target: readableAction(target),
    })
  if (action) return readableAction(action)
  if (target)
    return t('rulesThatAsk.anythingOn', { target: readableAction(target) })
  return t('rulesThatAsk.everything')
}

/** The approval rules in force, beside the requests they hold. Nothing for a person who may
 * not read the rules. */
export function RulesThatAsk() {
  const { t } = useTranslation(['governance', 'nav'])
  const { activeTenant, can } = useAuth()
  const headingId = useId()
  const pages = useRulePages()
  const canRead = can('governance:policy:read')
  const policies = useQuery({
    queryKey: governanceKeys.policies(activeTenant),
    queryFn: () => governanceApi.listPolicies(),
    enabled: canRead,
    staleTime: 60_000,
  })
  const refused = policies.error instanceof ApiError ? policies.error : null
  // Refused by role: nothing to show here. Asked to confirm the sign-in first is not that,
  // and it says so below.
  if (
    !canRead ||
    (refused && !refused.isStepUpRequired && refused.isForbiddenOrEdition)
  )
    return null
  const rules = (policies.data?.items ?? []).filter(
    (p) => p.kind === 'approval' && p.enabled,
  )
  const routines = pages.find((p) => p.id === 'routinePolicies')
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-2">
      <h2 id={headingId} className="text-body font-medium text-foreground">
        {t('rulesThatAsk.title')}
      </h2>
      {policies.isLoading ? (
        <Skeleton className="h-12 w-full" />
      ) : policies.error ? (
        <QueryErrorState
          error={policies.error}
          retry={() => policies.refetch()}
        />
      ) : rules.length === 0 ? (
        <p className="text-caption text-text-2">{t('rulesThatAsk.none')}</p>
      ) : (
        <BoxedList role="list" aria-labelledby={headingId}>
          {rules.map((p) => {
            const spec = (p.spec ?? {}) as ApprovalSpec
            return (
              <BoxedListRow key={p.id ?? p.name} role="listitem">
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="truncate font-medium text-foreground">
                    {p.name}
                  </span>
                  <span className="truncate text-caption text-text-2">
                    <RuleWhen spec={spec} />
                  </span>
                </span>
                {spec.required_approvals ? (
                  <span className="shrink-0 text-caption text-text-2">
                    {t('rulesThatAsk.approvals', {
                      count: spec.required_approvals,
                    })}
                  </span>
                ) : null}
              </BoxedListRow>
            )
          })}
        </BoxedList>
      )}
      <p className="flex flex-wrap gap-x-4 gap-y-1 text-caption text-foreground">
        <AppLink
          href="/permissions?tab=policies"
          className="underline underline-offset-2"
        >
          {t('rulesThatAsk.all')}
        </AppLink>
        {routines ? (
          <AppLink
            href={routines.href}
            className="underline underline-offset-2"
          >
            {routines.label}
          </AppLink>
        ) : null}
      </p>
    </section>
  )
}

/** The other pages that hold rules, from the one that lists the rules of access and
 * approval: one place to find every rule from. Nothing where this person opens none. */
export function RulesElsewhere() {
  const { t } = useTranslation('governance')
  const headingId = useId()
  const pages = useRulePages()
  if (pages.length === 0) return null
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-2">
      <h2 id={headingId} className="text-body font-medium text-foreground">
        {t('rulesElsewhere.title')}
      </h2>
      <BoxedList role="list" aria-labelledby={headingId}>
        {pages.map((page) => (
          <BoxedListRow key={page.id} role="listitem" interactive>
            <span className="flex min-w-0 flex-1 flex-col gap-0.5 text-foreground">
              <AppLink
                href={page.href}
                className="rounded-md font-medium outline-none after:absolute after:inset-0 focus-ring"
              >
                {page.label}
              </AppLink>
              {page.does ? (
                <span className="text-caption text-text-2">{page.does}</span>
              ) : null}
            </span>
          </BoxedListRow>
        ))}
      </BoxedList>
    </section>
  )
}
