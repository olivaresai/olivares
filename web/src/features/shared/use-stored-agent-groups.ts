// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  EDITION_SLOTS,
  type ProvisionedGroupDirectory,
} from '@/features/edition-slots'
import { useLicensedCapability } from '@/features/console/commercial-edition'
import { useAuth } from '@/lib/auth/context'

export function useStoredAgentGroups() {
  const { readsStored } = useLicensedCapability('business')
  const { can } = useAuth()
  return readsStored && can('agent:read')
    ? EDITION_SLOTS.storedAgentGroups
    : undefined
}

const noProvisionedGroups: ProvisionedGroupDirectory = {
  rows: [],
  canRead: false,
  canChoose: false,
  isSuccess: false,
  isLoading: false,
  isError: false,
  error: null,
  refetch: () => {},
}

function useEmptyDirectory() {
  return noProvisionedGroups
}

export function useProvisionedGroups(
  enabled: boolean,
  mode: 'stored' | 'picker',
) {
  const useDirectory = EDITION_SLOTS.useProvisionedGroups ?? useEmptyDirectory
  return useDirectory(enabled, mode)
}
