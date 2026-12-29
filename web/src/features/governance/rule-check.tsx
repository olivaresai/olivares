// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A RULE IS READ BEFORE IT IS SAVED. An enabled rule applies from its save, so the form says
// first what the rule as written would match: a deny rule, which permissions it takes and
// from whom; an approval rule, which of the requests this server already has it would have
// asked about. The engine offers no trial run of these two kinds, so the match is read here
// (rule-match.ts) and the note says that the server decides.
import { useQuery } from '@tanstack/react-query'
import { TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Notice } from '@/components/ui/notice'
import { Skeleton } from '@/components/ui/skeleton'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useAuth } from '@/lib/auth/context'
import { EVER, governanceApi, governanceKeys } from './api'
import './i18n'
import { approvalHead } from './approval-preview'
import { permissionsMatched, requestsMatched, whoItStops } from './rule-match'
import type { AbacSpec, ApprovalSpec } from './types'

/** The permission to change rules: a rule that takes it from people takes its own way back. */
const CHANGE_RULES = 'governance:policy:admin'
const SHOWN = 12

export function DenyRuleCheck({ spec }: { spec: AbacSpec }) {
  const { t } = useTranslation('governance')
  const catalog = useQuery({
    queryKey: consoleKeys.rbacCatalog(),
    queryFn: () => consoleApi.rbacCatalog(),
    staleTime: 5 * 60_000,
  })
  if (catalog.isLoading) return <Skeleton className="h-16 w-full" />
  if (catalog.error || !catalog.data)
    return (
      <QueryErrorState error={catalog.error} retry={() => catalog.refetch()} />
    )
  const known = catalog.data.permissions ?? []
  const read = (spec.rules ?? []).map((rule) => ({
    who: whoItStops(rule),
    level: rule.min_aal,
    permissions: permissionsMatched(rule, known),
  }))
  const locksRules = read.some(
    (r) => r.who !== 'tokens' && r.permissions.includes(CHANGE_RULES),
  )
  return (
    <div className="flex flex-col gap-2">
      <ol className="flex flex-col gap-2">
        {read.map((r, i) => (
          <li key={i} className="flex min-w-0 flex-col gap-1">
            {r.permissions.length === 0 ? (
              <span className="text-body text-warning">
                {t('ruleCheck.matchesNothing', { n: i + 1 })}
              </span>
            ) : (
              <>
                <span className="text-body text-foreground">
                  {t(`ruleCheck.who.${r.who}`, {
                    n: i + 1,
                    count: r.permissions.length,
                    level: r.level,
                  })}
                </span>
                <span className="font-mono text-caption break-words text-text-2">
                  {r.permissions.slice(0, SHOWN).join(', ')}
                  {r.permissions.length > SHOWN
                    ? ` ${t('ruleCheck.andMore', { more: r.permissions.length - SHOWN })}`
                    : null}
                </span>
              </>
            )}
          </li>
        ))}
      </ol>
      {locksRules ? (
        <Notice tone="warn" icon={<TriangleAlert />}>
          {t('ruleCheck.locksRules')}
        </Notice>
      ) : null}
    </div>
  )
}

export function ApprovalRuleCheck({ spec }: { spec: ApprovalSpec }) {
  const { t } = useTranslation('governance')
  const { activeTenant, can } = useAuth()
  const canRead = can('governance:approval:read')
  // The requests that wait, and the page of the ones decided last.
  const recent = useQuery({
    queryKey: [...governanceKeys.approvals(activeTenant), 'rule-check'],
    queryFn: async () => {
      const [waiting, decided] = await Promise.all([
        governanceApi.listApprovals({ status: 'pending' }),
        governanceApi.listDecidedApprovals(EVER),
      ])
      return [...waiting.items, ...decided.items]
    },
    enabled: canRead,
    staleTime: 60_000,
  })
  if (!canRead)
    return (
      <p className="text-body text-text-2">{t('ruleCheck.cannotReadQueue')}</p>
    )
  if (recent.isLoading) return <Skeleton className="h-16 w-full" />
  if (recent.error || !recent.data)
    return (
      <QueryErrorState error={recent.error} retry={() => recent.refetch()} />
    )
  const requests = recent.data
  if (requests.length === 0)
    return <p className="text-body text-text-2">{t('ruleCheck.noRequests')}</p>
  const matched = requestsMatched(spec, requests)
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <p className="text-body text-foreground">
        {t('ruleCheck.requests', {
          matched: matched.length,
          total: requests.length,
        })}
      </p>
      {matched.length > 0 ? (
        <ul className="flex min-w-0 flex-col gap-0.5 text-caption text-text-2">
          {matched.slice(0, 5).map((r) => (
            <li key={r.id} className="truncate">
              {[approvalHead(r, undefined), r.review?.text || r.reason]
                .filter(Boolean)
                .join(' · ') || r.id}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  )
}
