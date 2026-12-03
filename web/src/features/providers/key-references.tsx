// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Governed references to provider keys and workspaces: a masked hint, never a secret. They
// sit on Providers beside the API keys sessions run on, so a provider key has one
// destination (AI tools shows them to a reader who cannot open Providers). P7 puts
// the masked references in every edition. Only the licensed console fills the
// registration control through KeyReferenceRegister.
import { Lock, KeyRound } from 'lucide-react'
import { Suspense, useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { DataTable, type TableColumn } from '@/components/data/data-table'
import { StatusBadge } from '@/components/data/badges'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Badge } from '@/components/ui/badge'
import { StateBlock } from '@/components/ui/state-block'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { EDITION_SLOTS } from '@/features/edition-slots'
import {
  ListTruncationBadge,
  IntelNotice,
  SectionCard,
} from '@/features/_intel'
import { EVIDENCE_PAGE } from '@/features/console/evidence-page'
import { useAuth } from '@/lib/auth/context'
import { cn } from '@/lib/utils'
import { formatDate, humanize } from '@/lib/format'
import { useModuleEnabled, useModuleOn } from '@/stores/modules'
import {
  keyReferenceKeys,
  keyReferencesApi,
  type KeyRef,
} from './key-references-api'
import './i18n'

/** The anchor /models?tab=keys lands on (features/registry.tsx TAB_ALIASES). */
export const KEY_REFERENCES_ANCHOR = 'provider-key-references'

export function ProviderKeyReferences() {
  const { t } = useTranslation('providers')
  const { activeTenant, can } = useAuth()
  const { KeyReferenceRegister } = EDITION_SLOTS
  // The register is the models module's (/v1/m/models/keys): read only while it runs here (EU18).
  const modelsOn = useModuleOn('models')
  const mayRead = !!activeTenant && modelsOn && can('models:keys:read')
  // The masked references are read in every edition (EDITIONS P7: models:keys:read, which the
  // Community stand-in declares and serves). Registering one is the models module's own write,
  // which only the Engineer build declares: it is asked only where that module runs.
  const on = useModuleEnabled()
  const may = (permission: string) => can(permission) && on(permission)
  const params = { limit: EVIDENCE_PAGE }
  const keysQ = useQuery({
    queryKey: keyReferenceKeys.keys(activeTenant, params),
    queryFn: () => keyReferencesApi.list(params),
    enabled: mayRead,
  })
  if (!mayRead) return null
  return (
    <div id={KEY_REFERENCES_ANCHOR} className="scroll-mt-4">
      <SectionCard
        title={t('keyReferences.title')}
        description={t('keyReferences.description')}
        actions={
          KeyReferenceRegister && may('models:keys:write') ? (
            <Suspense fallback={null}>
              <KeyReferenceRegister />
            </Suspense>
          ) : null
        }
      >
        <IntelNotice tone="info" className="mb-3">
          {t('keyReferences.maskedOnly')}
        </IntelNotice>
        <ListTruncationBadge
          query={keysQ}
          filas={keysQ.data?.items?.length ?? 0}
          label={t('keyReferences.truncated', {
            n: keysQ.data?.items?.length ?? 0,
          })}
          hint={t('keyReferences.truncatedHint')}
        />
        {keysQ.isLoading ? (
          <StateBlock state="loading" rows={4} />
        ) : keysQ.isError ? (
          <QueryErrorState
            size="panel"
            error={keysQ.error}
            retry={() => void keysQ.refetch()}
          />
        ) : !keysQ.data ? null : keysQ.data.items.length === 0 ? (
          <StateBlock
            state="empty"
            description={t('keyReferences.emptyHint')}
            title={t('keyReferences.empty')}
          />
        ) : (
          <KeyRefsTable keys={keysQ.data.items} />
        )}
      </SectionCard>
    </div>
  )
}

// --- key references (masked) -------------------------------------------------

/** A masked key hint — NEVER the secret. The lock + tooltip make the minimal-data
 *  guarantee explicit (docs/SECURITY-HARDENING.md).*/
export function MaskedHint({ hint }: { hint: string }) {
  const { t } = useTranslation('providers')
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span className="inline-flex items-center gap-1.5 font-mono text-caption text-muted-foreground">
          <Lock className="size-3 text-border-strong" />
          {hint || '—'}
        </span>
      </TooltipTrigger>
      <TooltipContent>{t('keyReferences.maskedOnly')}</TooltipContent>
    </Tooltip>
  )
}

export function KeyRefsTable({
  keys,
  onDelete,
}: {
  keys: KeyRef[]
  onDelete?: (k: KeyRef) => void
}) {
  const { t, i18n } = useTranslation('providers')
  const columns = useMemo<TableColumn<KeyRef>[]>(
    () => [
      {
        accessorKey: 'name',
        header: t('keyReferences.columns.name'),
        cell: ({ row }) => (
          <span className="flex items-center gap-2 text-foreground">
            <KeyRound className="size-3.5 text-muted-foreground" />
            {row.original.name}
          </span>
        ),
      },
      {
        accessorKey: 'provider_ref',
        header: t('keyReferences.columns.provider'),
        cell: ({ row }) => (
          <span className="text-muted-foreground">
            {row.original.provider_ref}
          </span>
        ),
      },
      {
        accessorKey: 'ref_kind',
        header: t('keyReferences.columns.kind'),
        cell: ({ row }) => (
          <Badge variant="neutral">
            {t(`keyReferences.kind.${row.original.ref_kind}`, {
              defaultValue: humanize(row.original.ref_kind),
            })}
          </Badge>
        ),
      },
      {
        accessorKey: 'ext_id',
        header: t('keyReferences.columns.extId'),
        cell: ({ row }) => (
          <span className="font-mono text-caption text-muted-foreground">
            {row.original.ext_id}
          </span>
        ),
      },
      {
        accessorKey: 'hint',
        header: t('keyReferences.columns.hint'),
        cell: ({ row }) => <MaskedHint hint={row.original.hint ?? ''} />,
      },
      {
        accessorKey: 'owner_ref',
        header: t('keyReferences.columns.owner'),
        cell: ({ row }) => (
          <span className="font-mono text-caption text-muted-foreground">
            {row.original.owner_ref || '—'}
          </span>
        ),
      },
      {
        accessorKey: 'status',
        header: t('keyReferences.columns.status'),
        cell: ({ row }) => <StatusBadge status={row.original.status} />,
      },
      {
        accessorKey: 'created_at',
        header: t('keyReferences.columns.created'),
        cell: ({ row }) => (
          <span className="text-caption text-muted-foreground">
            {formatDate(row.original.created_at, i18n.language)}
          </span>
        ),
      },
    ],
    [t, i18n.language],
  )
  return (
    <DataTable<KeyRef>
      columns={columns}
      data={keys}
      // A stored reference always has its id; the provider's own id stands in otherwise.
      getRowId={(r) => r.id ?? r.ext_id}
      onRowClick={onDelete}
      className={cn(onDelete && 'cursor-pointer')}
      empty={
        <StateBlock
          state="empty"
          title={t('keyReferences.tableEmpty.title')}
          description={t('keyReferences.tableEmpty.description')}
        />
      }
    />
  )
}
