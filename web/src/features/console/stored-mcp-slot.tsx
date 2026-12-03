// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { EditionRefusalNote } from '@/components/layout/query-error-state'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useAuth } from '@/lib/auth/context'
import { useLicensedCapability } from './commercial-edition'

export function useStoredMcp() {
  const { activeTenant, can } = useAuth()
  const { readsStored } = useLicensedCapability('engineer')
  if (!activeTenant || !can('tenant:admin') || !readsStored) return undefined
  return PANEL_EXTENSIONS.storedMcp
}

export function StoredMcpNote() {
  return (
    <EditionRefusalNote
      refusal={{ edition: 'engineer', capability: 'mcp-gateway', message: '' }}
      whole
    />
  )
}
