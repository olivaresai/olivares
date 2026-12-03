// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { RelTimeLabel } from '@/features/shared'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { consoleApi, consoleKeys } from './api'
import './i18n'

/** Who left: the account id the engine keys the lists by, and how the screen names them. */
export interface LeftPerson {
  userId: string
  label: string
}

/**
 * What to replace now that a person has left (dev): the vault items they could read and
 * the secrets their sessions were given, by name, as their removal (or, in Business, their
 * suspension) kept them. Their access has ended, but a person who read a password still knows
 * it, so the dialog says to replace these and does not pretend otherwise.
 */
export function MemberToReplaceDialog({
  person,
  onClose,
}: {
  person: LeftPerson | null
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant } = useAuth()
  const query = useQuery({
    queryKey: consoleKeys.memberToReplace(activeTenant, person?.userId ?? ''),
    queryFn: ({ signal }) =>
      consoleApi.memberToReplace(person!.userId, {
        tenant: activeTenant,
        signal,
      }),
    enabled: person !== null,
    retry: false,
  })
  const nothingKept = query.error instanceof ApiError && query.error.isNotFound

  return (
    <Dialog open={person !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[85vh] max-w-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {t('console:toReplace.title', { who: person?.label ?? '' })}
          </DialogTitle>
          <DialogDescription>{t('console:toReplace.body')}</DialogDescription>
        </DialogHeader>
        {query.isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        ) : nothingKept ? (
          <p className="text-body text-muted-foreground">
            {t('console:toReplace.nothingKept')}
          </p>
        ) : query.isError ? (
          <QueryErrorState
            error={query.error}
            retry={() => void query.refetch()}
          />
        ) : query.data ? (
          <div className="flex flex-col gap-4">
            {query.data.unread ? (
              <p role="status" className="text-body text-warning">
                {t('console:toReplace.unread')}
              </p>
            ) : null}
            <NameList
              title={t('console:toReplace.vaultItems')}
              names={query.data.vault_items}
              none={t('console:toReplace.none')}
            />
            <NameList
              title={t('console:toReplace.sessionSecrets')}
              names={query.data.session_secrets}
              none={t('console:toReplace.none')}
            />
            <p className="text-caption text-muted-foreground">
              {t('console:toReplace.keptAt')}{' '}
              <RelTimeLabel ts={query.data.removed_at} />
            </p>
          </div>
        ) : null}
        <DialogFooter>
          <Button variant="secondary" offlineOk onClick={onClose}>
            {t('common:actions.close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function NameList({
  title,
  names,
  none,
}: {
  title: string
  names: string[]
  none: string
}) {
  return (
    <section className="flex flex-col gap-1.5">
      <h3 className="text-body font-medium text-foreground">{title}</h3>
      {names.length === 0 ? (
        <p className="text-body text-muted-foreground">{none}</p>
      ) : (
        <ul aria-label={title} className="flex flex-col gap-1">
          {names.map((name) => (
            <li key={name} className="font-mono text-caption break-all">
              {name}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
