// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The vault: a person's own logins, notes and authenticator keys, sealed on this server
// where only they can read them back. The page is a search box and a list. Add, find,
// copy and delete are each one action: a row copies its password or code in one click
// (the clipboard is cleared 30 seconds later), and opening an item reveals it.
import { useQuery } from '@tanstack/react-query'
import { LockKeyhole, Plus } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { PageHeader } from '@/components/ui/page-header'
import { SearchInput } from '@/components/ui/search-input'
import { Spinner } from '@/components/ui/spinner'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { VaultsView } from '@/features/governance/vaults-view'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useModuleOn } from '@/stores/modules'
import { vaultApi, vaultKeys } from './api'
import { ItemDetail } from './item-detail'
import { ItemForm } from './item-form'
import { ItemRow } from './item-row'
import { findRows, vaultRows, type VaultRow } from './model'
import { useVaultCopy } from './use-vault-copy'
import './i18n'

export function VaultView() {
  const boundary = useAuthBoundary()
  // Whatever was open belonged to the previous person or organization: a new boundary
  // mounts a fresh page, with nothing open and nothing typed.
  return <VaultBody key={boundary.key} />
}

function VaultBody() {
  const { t } = useTranslation(['vault', 'common'])
  const { principal, can } = useAuth()
  const boundary = useAuthBoundary()
  const userId = principal?.user_id ?? ''
  const governanceOn = useModuleOn('governance')
  const shared = governanceOn && can('governance:vault:read')
  const [query, setQuery] = useState('')
  const [adding, setAdding] = useState(false)
  const [opened, setOpened] = useState<VaultRow | null>(null)
  const [deleting, setDeleting] = useState<VaultRow | null>(null)

  const list = useQuery({
    queryKey: vaultKeys.list(boundary.tenant, boundary.epoch),
    queryFn: ({ signal }) =>
      vaultApi.list({ signal, tenant: boundary.tenant ?? undefined }),
    enabled: !!boundary.tenant && !!userId,
  })
  const rows = useMemo(
    () => vaultRows(list.data?.secrets ?? [], userId),
    [list.data, userId],
  )
  const shown = useMemo(() => findRows(rows, query), [rows, query])
  const taken = useMemo(() => new Set(rows.map((r) => r.label)), [rows])

  const copy = useVaultCopy()

  // The tenant of the click travels in the variables: TanStack hands a pending
  // mutation the newest options on every render, mutationFn included.
  const remove = usePrivilegedMutation<
    { row: VaultRow; tenant: string | null },
    void
  >({
    stepUpAction: 'secrets',
    mutationFn: ({ row, tenant }, authority) =>
      vaultApi.remove(row.name, { ...authority, tenant }),
    invalidateKeys: () => [vaultKeys.list(boundary.tenant, boundary.epoch)],
    successMessage: t('vault:deleted'),
    onDone: () => setDeleting(null),
  })

  const sealerMissing = list.data && !list.data.sealer_available

  return (
    <div className="flex h-full flex-col gap-4">
      <PageHeader
        icon={LockKeyhole}
        title={t('vault:title')}
        description={t('vault:subtitle')}
        primaryAction={
          // Adding waits for the list: without it the form cannot tell that a name is taken,
          // and saving over an existing item would replace it. The empty state offers the
          // same verb only when a successful read proves the vault is empty; a read that
          // failed or is still running keeps the verb here, disabled until the list answers.
          !(list.isSuccess && rows.length === 0) ? (
            <Button disabled={!list.isSuccess} onClick={() => setAdding(true)}>
              <Plus />
              {t('vault:add')}
            </Button>
          ) : undefined
        }
      />
      {/* The vault's kind of secret, in the person's words: the engine gives a vault item to
          no session, in any edition. */}
      <p className="text-body text-muted-foreground">{t('vault:peopleRead')}</p>
      {sealerMissing && (
        <p className="text-body text-warning" role="status">
          {t('vault:sealerUnavailable')}
        </p>
      )}
      {rows.length > 0 && (
        <SearchInput
          className="max-w-md"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label={t('vault:search')}
          placeholder={t('vault:search')}
        />
      )}
      {!userId ? (
        <p className="text-body text-muted-foreground" role="status">
          {t('vault:needPerson')}
        </p>
      ) : !boundary.tenant ? (
        <p className="text-body text-muted-foreground" role="status">
          {t('vault:needOrganization')}
        </p>
      ) : list.isLoading ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : list.isError ? (
        <QueryErrorState error={list.error} retry={() => void list.refetch()} />
      ) : rows.length === 0 ? (
        <EmptyState
          icon={<LockKeyhole />}
          title={t('vault:empty.title')}
          description={t('vault:empty.description')}
          action={
            <Button
              variant="primary"
              disabled={!list.isSuccess}
              onClick={() => setAdding(true)}
            >
              <Plus />
              {t('vault:add')}
            </Button>
          }
        />
      ) : shown.length === 0 ? (
        <p className="text-body text-muted-foreground" role="status">
          {t('vault:noMatch', { query })}
        </p>
      ) : (
        <XScroll
          className="rounded-lg border border-border"
          accessibleLabel={t('vault:title')}
        >
          <StaticTable aria-label={t('vault:title')}>
            <thead>
              <tr>
                <th scope="col">{t('vault:form.name')}</th>
                <th scope="col">{t('vault:form.type')}</th>
                <th scope="col">{t('vault:row.usedBy')}</th>
                <th scope="col">{t('vault:row.lastUsed')}</th>
                <th scope="col">
                  <span className="sr-only">{t('vault:row.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((row) => (
                <ItemRow
                  key={row.name}
                  row={row}
                  busy={copy.isPending}
                  onOpen={() => setOpened(row)}
                  onCopy={(what) =>
                    copy.mutate({ row, what, tenant: boundary.tenant })
                  }
                  onDelete={() => setDeleting(row)}
                />
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      )}

      {shared && <VaultsView />}

      <Dialog open={adding} onOpenChange={setAdding}>
        <DialogContent className="max-h-[85vh] max-w-lg overflow-y-auto">
          {adding && (
            <ItemForm
              userId={userId}
              taken={taken}
              onCancel={() => setAdding(false)}
              onSaved={() => setAdding(false)}
            />
          )}
        </DialogContent>
      </Dialog>

      <Dialog
        open={opened !== null}
        onOpenChange={(o) => !o && setOpened(null)}
      >
        <DialogContent className="max-h-[85vh] max-w-lg overflow-y-auto">
          {opened && (
            <ItemDetail
              key={`${boundary.key}:${opened.name}`}
              row={opened}
              userId={userId}
              taken={taken}
              onClose={() => setOpened(null)}
            />
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={t('vault:delete.title', { label: deleting?.label ?? '' })}
        description={t('vault:delete.body')}
        confirmLabel={t('vault:delete.confirm')}
        tone="danger"
        pending={remove.isPending}
        onConfirm={() =>
          deleting && remove.mutate({ row: deleting, tenant: boundary.tenant })
        }
      />
    </div>
  )
}
