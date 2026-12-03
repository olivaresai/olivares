// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Suspense } from 'react'
import { EditionNote } from '@/components/ui/edition-note'
import { ForbiddenState } from '@/components/ui/error-state'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'

/** On the rules page the edition sentence marks the missing export. At its own
 * address a licensed operator gets the full plan and apply workflow. */
export function PolicyExportSection({
  noteOnly = false,
}: {
  noteOnly?: boolean
}) {
  const { can, isSuperadmin } = useAuth()
  const { canAuthor } = useLicensedCapability('business')
  const Export = EDITION_SLOTS.AgentCoreExport
  if (!can('governance:agentcore-export:admin'))
    return noteOnly ? null : <ForbiddenState />
  if (!canAuthor || !Export)
    return (
      <EditionNote
        refusal={{
          edition: 'business',
          capability: 'agentcore-export',
          message: '',
        }}
        canAddLicense={isSuperadmin}
        whole
      />
    )
  if (noteOnly) return null
  return (
    <Suspense fallback={null}>
      <Export />
    </Suspense>
  )
}
