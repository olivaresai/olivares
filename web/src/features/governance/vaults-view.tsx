// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Suspense } from 'react'
import { useTranslation } from 'react-i18next'
import { EditionNote } from '@/components/ui/edition-note'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import '@/features/vault/i18n'

export function VaultsView() {
  const { t } = useTranslation('vault')
  const { isSuperadmin } = useAuth()
  const { readsStored } = useLicensedCapability('business')
  const SharedVaults = EDITION_SLOTS.SharedVaults
  if (!SharedVaults || !readsStored)
    return (
      <EditionNote
        refusal={{
          edition: 'business',
          capability: 'shared-vaults',
          message: '',
        }}
        capabilityLabel={t('shared')}
        canAddLicense={isSuperadmin}
        whole
      />
    )
  return (
    <section className="flex flex-col gap-3">
      <h2 className="text-body font-medium">{t('shared')}</h2>
      <Suspense fallback={null}>
        <SharedVaults />
      </Suspense>
    </section>
  )
}
