// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ConsoleExposure } from '@/features/settings/console-exposure'
import { InvitationPolicy } from '@/features/settings/invitation-policy'
import { useAuth } from '@/lib/auth/context'

/**
 * People › Administration opens on who reaches the console and from where (CONCEPT.md §1.3:
 * People › Administration is `/console`; §4.15: «boxed groups: console access, exposure,
 * invitations policy»; V5). The two groups moved here from Settings › Sign-in, which
 * keeps how a person signs in. Each group is a system administrator's and draws nothing for
 * anyone else, so the tab is offered to system administrators only (console-view.tsx).
 */
export function ConsoleAccessTab() {
  const { can } = useAuth()
  if (!can('system:admin')) return null
  return (
    <div data-slot="console-access" className="flex max-w-xl flex-col gap-8">
      <ConsoleExposure />
      <InvitationPolicy />
    </div>
  )
}
