// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { vaultApi } from './api'
import { CLIPBOARD_CLEAR_MS, copySecret } from './clipboard'
import { parseItem, primaryValue, type VaultRow } from './model'
import type { Copied } from './item-row'
import './i18n'

/** Copies an item's password, note or code to the clipboard in one click. The copy happens
 * inside the request, so the secret is never kept as the answer; the clipboard clears itself. */
export function useVaultCopy() {
  const { t } = useTranslation(['vault', 'common'])
  // The tenant of the click travels in the variables: TanStack hands a pending
  // mutation the newest options on every render, mutationFn included.
  return usePrivilegedMutation<
    { row: VaultRow; what: Copied; tenant: string | null },
    Copied
  >({
    stepUpAction: 'secrets',
    mutationFn: async ({ row, what, tenant }, authority) => {
      const opts = { ...authority, tenant }
      let text: string
      if (what === 'code') {
        text = (await vaultApi.code(row.name, opts)).code
      } else {
        const { value = '' } = await vaultApi.reveal(row.name, opts)
        const item = parseItem(value)
        text = item ? primaryValue(item) : value
      }
      if (text === '') throw new Error(t('vault:nothingToCopy'))
      if (!(await copySecret(text))) throw new Error(t('vault:copyBlocked'))
      return what
    },
    successMessage: (what) =>
      t('vault:rowCopied', {
        what: t(`vault:what.${what}`),
        seconds: CLIPBOARD_CLEAR_MS / 1000,
      }),
  })
}
