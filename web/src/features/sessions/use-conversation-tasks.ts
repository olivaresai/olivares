// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { readsNativeRecord } from '@/features/agentops/provider-contract'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'

/** Use the engine's list, shared with Activity: Claude tasks and Codex plans survive
 * a reload and live-frame eviction without a second transcript fold in the browser.
 * Another person's record is theirs (the engine answers 404, readsContent): not asked. */
export function useConversationTasks(
  run: RunDTO | undefined,
  tenant: string | null,
  enabled = true,
) {
  const { principal } = useAuth()
  const key = agentOpsKeys.runActivity(tenant, run?.run_ref ?? '')
  return useQuery({
    queryKey: [
      ...agentOpsKeys.runActivity(tenant, run?.run_ref ?? ''),
      run?.state,
    ],
    queryFn: ({ signal }) => agentOpsApi.activity(run!.run_ref, { signal }),
    placeholderData: (previous, previousQuery) =>
      key.every((part, i) => previousQuery?.queryKey[i] === part)
        ? previous
        : undefined,
    enabled:
      enabled &&
      !!run &&
      readsNativeRecord(run) &&
      run.transport !== 'remote-control' &&
      !launchedByAnother(run, principal?.user_id),
  })
}
