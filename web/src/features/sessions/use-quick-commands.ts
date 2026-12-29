// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useAuth } from '@/lib/auth/context'
import { quickCommandsApi, quickCommandsKey } from './quick-commands-api'

/** The saved prompts a person can put in a message of a session in `folder`: their own and
 * the folder's. One that cannot be read (an engine without them, no right) stays undefined,
 * and nothing is offered of it. */
export function useQuickCommands(folder: string | undefined, enabled: boolean) {
  const { activeTenant, can } = useAuth()
  const { epoch } = useAuthBoundary()
  const read = {
    retry: false,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  } as const
  const own = useQuery({
    ...read,
    queryKey: quickCommandsKey(activeTenant, epoch, null),
    queryFn: ({ signal }) =>
      quickCommandsApi.list(undefined, { tenant: activeTenant, signal }),
    enabled: enabled && !!activeTenant && can('sessions:run:read'),
  })
  const shared = useQuery({
    ...read,
    queryKey: quickCommandsKey(activeTenant, epoch, folder ?? ''),
    queryFn: ({ signal }) =>
      quickCommandsApi.list(folder, { tenant: activeTenant, signal }),
    enabled:
      enabled && !!activeTenant && !!folder && can('sessions:workspace:read'),
  })
  return {
    own,
    shared,
    canSaveOwn: can('sessions:run:write'),
    canShare: !!folder && can('sessions:workspace:write'),
  }
}
