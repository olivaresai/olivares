// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The setup checklist's progress, in a module small enough for the Settings list to read
// without loading the setup page: whether a tool can start a session (the engine's one
// readiness answer) and whether a session ran. The checklist (first-hour.tsx) and the
// Settings list read the same queries, so they never disagree about «done».
import { useQuery } from '@tanstack/react-query'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { sessionTools } from '@/lib/api/sessions/engine-tools'
import { useTenantStore } from '@/stores/tenant'
import { firstHourKeys } from './api'

/** How long the readiness answer is reused without asking (each read asks every tool's
 * own program for its sign-in). */
export const READINESS_STALE_MS = 10_000

/** How many recent sessions the "Start a session" step looks at for one that ran, and
 * the New session form for the last folder. */
export const STARTED_WINDOW = 20

/** What the engine says of every tool a session can run: ready, with what it would run
 * on (its own login, or a key or local model from Providers), or the one sentence that
 * says why not (not installed, nothing to run on, a refused key). One read, and one rule
 * in the engine for the console and the CLI (ARCH.C3); a refusal is data, not an error. */
export function useToolsReadiness(enabled = true) {
  const tenant = useTenantStore((s) => s.activeTenant)
  return useQuery({
    queryKey: firstHourKeys.readiness(tenant),
    queryFn: ({ signal }) => agentOpsApi.toolsReadiness({ signal }),
    enabled,
    retry: false,
    // The screens of one dialog mount at different moments and share one answer; a
    // sign-in, an install and every Providers change ask again at once (invalidation).
    staleTime: READINESS_STALE_MS,
  })
}

/** Whether a session of this organization ran: the checklist's third step. A session
 * that failed did not start (Root 19:15Z). */
export function useSessionStarted(enabled = true): boolean {
  const boundary = useAuthBoundary()
  const runs = useQuery({
    queryKey: agentOpsKeys.runsScoped(boundary.tenant, boundary.epoch, {
      limit: STARTED_WINDOW,
    }),
    queryFn: ({ signal }) =>
      agentOpsApi.listRuns(
        { limit: STARTED_WINDOW },
        { tenant: boundary.tenant, signal },
      ),
    enabled: enabled && !!boundary.tenant,
  })
  return (runs.data?.items ?? []).some((r) => r.state !== 'failed')
}

/**
 * Whether setup is done: every step of the checklist, as it counts them. A tool that can
 * start a session is installed and signed in (steps one and two), and a session ran
 * (step three). Unknown is not done: while either answer is out, setup stays offered.
 */
export function useSetupDone(enabled = true): boolean {
  // Personal Settings can open before the person has an organization.
  const tenant = useTenantStore((s) => s.activeTenant)
  const mayRead = enabled && !!tenant
  const readiness = useToolsReadiness(mayRead)
  const started = useSessionStarted(mayRead)
  const signedIn = sessionTools().some(
    (driver) =>
      readiness.data?.tools.find((tool) => tool.driver === driver)?.ready ===
      true,
  )
  return mayRead && signedIn && started
}
