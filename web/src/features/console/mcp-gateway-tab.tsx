// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ForbiddenState } from '@/components/ui/error-state'
import { useAuth } from '@/lib/auth/context'
import { StoredMcpNote, useStoredMcp } from './stored-mcp-slot'

export function MCPGatewayTab({ titled = true }: { titled?: boolean }) {
  const gateway = useStoredMcp()
  const { activeTenant, can } = useAuth()
  if (!activeTenant || !can('tenant:admin')) return <ForbiddenState />
  return gateway ? <gateway.Tab titled={titled} /> : <StoredMcpNote />
}
