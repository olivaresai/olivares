// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Suspense } from 'react'
import { EditionNote } from '@/components/ui/edition-note'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { useLicensedCapability } from '@/features/console/commercial-edition'

export function SecretGrants() {
  const { activeTenant, can, isSuperadmin } = useAuth()
  const { readsStored } = useLicensedCapability('engineer')
  const Stored = EDITION_SLOTS.StoredSecretGrants
  if (!activeTenant || !can('tenant:admin')) return null
  if (Stored && readsStored)
    return (
      <Suspense fallback={null}>
        <Stored />
      </Suspense>
    )
  return (
    <EditionNote
      refusal={{
        edition: 'engineer',
        capability: 'session-secrets',
        message: '',
      }}
      canAddLicense={isSuperadmin}
      whole
    />
  )
}
