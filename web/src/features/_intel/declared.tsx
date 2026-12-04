// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DeclaredSection — AsyncSection's seam-aware sibling for the admin dashboards.
// When a DECLARED endpoint (a UI data contract this session exposes for the backend
// to implement) is not yet live — 404 / 501 / 405 via isContractPending — it renders
// an honest "backend pending" seam (SeamBadge + a one-line caveat) instead of a red
// error. Every other state (loading / forbidden / network / data) matches AsyncSection
// so the four states stay consistent. Honest-seam precedent: Claude-policy
// identity (never fake live data, never dress a missing API as working).
import { QueryErrorState } from '@/components/layout/query-error-state'
import type { ComponentType, ReactNode } from 'react'
import type { UseQueryResult } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ForbiddenState } from '@/components/ui/error-state'
import { Skeleton } from '@/components/ui/skeleton'
import { StepUpRequiredState } from '@/components/layout/step-up-state'
import { editionRefusal } from '@/components/ui/edition-note'
import { ApiError, NetworkError, isOpenCoreSeam } from '@/lib/api/errors'
import { isContractPending } from '@/lib/api/contract'
import { cn } from '@/lib/utils'
import { CaveatNotice, SeamBadge } from './notices'
// The `intel` namespace travels with the modules that translate: these are deep-
// imported across features (`@/features/_intel/notices`), where the barrel — and so
// the registration — is never in the chunk.
import './i18n'

/** The honest "backend pending" seam: a DECLARED endpoint is not wired to the engine
 *  yet, so the view shows the declared shape, never fabricated live data. A feature
 *  whose panels still work locally says so in its own `badge` and `body`. */
export function ContractPendingNotice({
  what,
  badge,
  body,
  className,
}: {
  /** Human label of the declared capability (e.g. "the rate-limit inventory"). */
  what: string
  badge?: string
  body?: string
  className?: string
}) {
  const { t } = useTranslation('intel')
  return (
    <CaveatNotice tone="info" className={cn('items-center', className)}>
      <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
        <SeamBadge label={badge} />
        <span>{body ?? t('notices.seamBody', { what })}</span>
      </span>
    </CaveatNotice>
  )
}

export function DeclaredSection<T>({
  query,
  what,
  live = false,
  seam: Seam = ContractPendingNotice,
  refusal: Refusal,
  skeletonHeight = 120,
  className,
  children,
}: {
  query: Pick<
    UseQueryResult<T>,
    'data' | 'isLoading' | 'isError' | 'error' | 'refetch'
  >
  /** Human label of the declared capability, for the pending-seam copy. */
  what: string
  /**
   * Set when the endpoint IS MOUNTED on the engine. The pending seam says the backend
   * endpoint is not live yet — true for a contract a backend session has yet to
   * implement, and a flat falsehood for a route that is serving today. A live route's
   * 404 is a real answer (a missing row, another tenant's, a module not loaded here);
   * dressing it as unbuilt hides a failure and leaves the operator nothing to retry.
   */
  live?: boolean
  /** The pending seam in the feature's own words (default: the intel sentence). */
  seam?: ComponentType<{ what: string }>
  /** Given, a route this edition does not serve (a 501 open-core seam or an edition
   *  refusal) renders it instead of the pending seam. */
  refusal?: ComponentType<{ error: unknown }>
  skeletonHeight?: number
  className?: string
  children: (data: T) => ReactNode
}) {
  const { t } = useTranslation('errors')
  if (query.isLoading) {
    return (
      <Skeleton
        className={cn('w-full', className)}
        style={{ height: skeletonHeight }}
      />
    )
  }
  if (query.isError) {
    const error = query.error
    if (Refusal && (isOpenCoreSeam(error) || editionRefusal(error)))
      return <Refusal error={error} />
    if (!live && isContractPending(error)) return <Seam what={what} />
    // ASSURANCE before ROLE — see AsyncSection. A step-up demand is not a missing
    // permission, and ForbiddenState said it was.
    if (error instanceof ApiError && error.isStepUpRequired) {
      return (
        <StepUpRequiredState
          action="showPage"
          onElevated={() => void query.refetch()}
        />
      )
    }
    if (error instanceof ApiError && error.isForbidden) {
      return (
        <div className="flex min-h-40 items-center justify-center">
          <ForbiddenState
            title={t('forbidden.title')}
            description={t('forbidden.description')}
          />
        </div>
      )
    }
    const isNetwork = error instanceof NetworkError
    return (
      <QueryErrorState
        error={query.error}
        title={isNetwork ? undefined : t('serverError.title')}
        description={isNetwork ? undefined : t('serverError.description')}
        retry={() => void query.refetch()}
      />
    )
  }
  if (query.data === undefined) return null
  return <>{children(query.data)}</>
}
