// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  Copy,
  FileText,
  KeyRound,
  MoreHorizontal,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { RowOpenButton } from '@/components/data/row-open-button'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { RelTimeLabel } from '@/features/shared'
import type { VaultKind, VaultRow } from './model'
import './i18n'

export type Copied = 'password' | 'code' | 'note'

const KIND_ICON: Record<VaultKind, typeof KeyRound> = {
  login: KeyRound,
  note: FileText,
  totp: ShieldCheck,
}

/** One item of a vault: open it, copy its secret, or (where it may be changed) delete it. */
export function ItemRow({
  row,
  busy,
  onOpen,
  onCopy,
  onDelete,
}: {
  row: VaultRow
  busy: boolean
  onOpen: () => void
  onCopy: (what: Copied) => void
  /** Absent where the item may only be read: the menu offers no Delete. */
  onDelete?: () => void
}) {
  const { t } = useTranslation('vault')
  const Icon = KIND_ICON[row.kind]
  const copyButton = (what: Copied, key: string) => (
    <Button
      variant="ghost"
      size="icon"
      disabled={busy}
      aria-label={t(key, { label: row.label })}
      title={t(key, { label: row.label })}
      onClick={() => onCopy(what)}
    >
      <Copy />
    </Button>
  )
  return (
    <tr>
      <td>
        {/* The button shows the item's name and is named «Open <name>», so its accessible
            name holds its visible text (WCAG 2.5.3); the description reads beside it. */}
        <div className="flex items-center gap-3">
          <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
          <span className="min-w-0">
            <RowOpenButton
              className="block"
              aria-label={t('row.open', { label: row.label })}
              onOpen={onOpen}
            >
              <span className="block truncate font-medium text-foreground">
                {row.label}
              </span>
            </RowOpenButton>
            {row.description ? (
              <span className="block truncate text-caption text-muted-foreground">
                {row.description}
              </span>
            ) : null}
          </span>
        </div>
      </td>
      <td className="whitespace-nowrap text-muted-foreground">
        {t(`kind.${row.kind}`)}
        {row.hasCode && row.kind !== 'totp' ? ` · ${t('kind.code')}` : ''}
      </td>
      <td className="text-muted-foreground">
        {t(`usedBy.${row.usedBy ?? 'unknown'}`)}
      </td>
      <td className="text-muted-foreground">
        <RelTimeLabel ts={row.lastUsedAt} />
      </td>
      <td>
        <div className="flex items-center justify-end">
          {row.kind === 'login' && copyButton('password', 'row.copyPassword')}
          {row.kind === 'note' && copyButton('note', 'row.copyNote')}
          {row.hasCode && copyButton('code', 'row.copyCode')}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('row.menu', { label: row.label })}
              >
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={onOpen}>
                {t('row.openItem')}
              </DropdownMenuItem>
              {onDelete && (
                <DropdownMenuItem onSelect={onDelete}>
                  <Trash2 />
                  {t('row.delete')}
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </td>
    </tr>
  )
}
