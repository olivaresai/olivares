// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQueries } from '@tanstack/react-query'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Badge } from '@/components/ui/badge'
import { PathText } from '@/components/ui/path-text'
import { StateBlock } from '@/components/ui/state-block'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { gitpublishApi, gitpublishKeys } from './api'
import { safePullRequestUrl, targetName } from './model'
import type { HostPullRequest, PublicationTarget } from './types'

/** What a failed host read says, by the engine's code: a refused credential, a rate limit
 * and an unreachable host each have their own words; anything else says it could not be
 * read. */
type Failure = { title: string; next?: string }
const FAILURES: Record<string, Failure> = {
  host_credential_refused: {
    title: 'hostPullRequests.refused',
    next: 'hostPullRequests.refusedNext',
  },
  host_rate_limited: {
    title: 'hostPullRequests.rateLimited',
    next: 'hostPullRequests.rateLimitedNext',
  },
  host_unavailable: {
    title: 'hostPullRequests.unreachable',
    next: 'hostPullRequests.unreachableNext',
  },
}
const READ_FAILED: Failure = { title: 'hostPullRequests.readFailed' }

type Row = { key: string; target: PublicationTarget; pull: HostPullRequest }

/** Every open pull request of the targets' repositories, as each host lists it now,
 * whoever opened it, newest update first. A plain Git remote has none and is not read. A
 * pull request two targets share is listed once. Each read mints a capability on the host,
 * so it runs only while this list is shown, and a failure is not retried by itself. */
export function HostPullRequests({
  targets,
}: {
  targets: PublicationTarget[]
}) {
  const { t } = useTranslation('gitpublish')
  const { activeTenant } = useAuth()
  const heading = useId()
  const read = targets.filter((tg) => tg.host !== 'git')
  const lists = useQueries({
    queries: read.map((tg) => ({
      queryKey: gitpublishKeys.pullRequests(activeTenant, tg.id),
      queryFn: () => gitpublishApi.pullRequests(tg.id),
      retry: false,
      refetchOnWindowFocus: false,
    })),
  })
  const seen = new Set<string>()
  const rows: Row[] = []
  read.forEach((target, n) => {
    for (const pull of lists[n]?.data?.items ?? []) {
      const key = pull.url ?? `${target.id}#${pull.number}`
      if (seen.has(key)) continue
      seen.add(key)
      rows.push({ key, target, pull })
    }
  })
  rows.sort((a, b) =>
    (b.pull.updated_at ?? '').localeCompare(a.pull.updated_at ?? ''),
  )
  const more = lists.some((r) => r.data?.has_more)
  const failed = lists.some((r) => r.isError)

  return (
    <section aria-labelledby={heading} className="border-b border-border">
      <div className="px-4 pt-3 pb-2">
        <h3 id={heading} className="text-body font-medium">
          {t('hostPullRequests.title')}
        </h3>
        <p className="text-caption text-muted-foreground">
          {t('hostPullRequests.description')}
        </p>
      </div>
      {read.length === 0 ? (
        <p className="px-4 pb-3 text-caption text-muted-foreground">
          {t('hostPullRequests.plainOnly')}
        </p>
      ) : lists.some((r) => r.isPending) ? (
        <StateBlock state="loading" />
      ) : (
        <>
          {read.map((tg, n) => {
            const list = lists[n]
            if (!list?.isError) return null
            const name = targetName(tg, t)
            const code = list.error instanceof ApiError ? list.error.code : ''
            const words = FAILURES[code] ?? READ_FAILED
            return (
              <QueryErrorState
                key={tg.id}
                error={list.error}
                subject={name}
                title={t(words.title, { target: name })}
                description={words.next ? t(words.next) : undefined}
                retry={() => void list.refetch()}
                size="panel"
              />
            )
          })}
          {rows.length > 0 ? (
            <XScroll accessibleLabel={t('hostPullRequests.title')}>
              <StaticTable>
                <caption className="sr-only">
                  {t('hostPullRequests.title')}
                </caption>
                <thead>
                  <tr>
                    <th scope="col">{t('columns.target')}</th>
                    <th scope="col">{t('pullRequests.pullRequest')}</th>
                    <th scope="col">{t('pullRequests.branch')}</th>
                    <th scope="col">{t('hostPullRequests.state')}</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row) => (
                    <HostPullRequestRow key={row.key} row={row} />
                  ))}
                </tbody>
              </StaticTable>
            </XScroll>
          ) : failed ? null : (
            // A read that failed never says that none is open.
            <StateBlock
              state="empty"
              size="panel"
              title={t('hostPullRequests.empty')}
              description={t('hostPullRequests.emptyNext')}
            />
          )}
          {more ? (
            <p className="px-4 py-2 text-caption text-muted-foreground">
              {t('hostPullRequests.more', { n: rows.length })}
            </p>
          ) : null}
        </>
      )}
    </section>
  )
}

function HostPullRequestRow({ row }: { row: Row }) {
  const { t } = useTranslation('gitpublish')
  const { pull } = row
  const name = t('pullRequests.link', {
    number: pull.number,
    title: pull.title,
  })
  const url = safePullRequestUrl(pull.url)
  return (
    <tr>
      <td>{targetName(row.target, t)}</td>
      <td>
        {url ? (
          <a
            href={url}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium underline"
          >
            {name}
          </a>
        ) : (
          <span>{name}</span>
        )}
      </td>
      <td>
        <span className="inline-flex min-w-0 max-w-full items-center gap-1">
          <PathText value={pull.head_ref} copy={false} size="small" />
          {' → '}
          <PathText value={pull.base_ref} copy={false} size="small" />
        </span>
      </td>
      <td>
        <Badge variant="outline">
          {pull.state === 'draft'
            ? t('hostPullRequests.draft')
            : t('hostPullRequests.open')}
        </Badge>
      </td>
    </tr>
  )
}
