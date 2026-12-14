// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The first hour: install an agent tool, sign it in with its own login, start a
// session in a folder. Everything here composes engine routes that already
// exist; the only first-hour routes are the tool sign-in (/v1/m/agenttools/sign-in).
// The session itself starts through the one launch module (agentops/session-launch).
import { http } from '@/lib/api'
import type { RequestOptions } from '@/lib/api/client'
import { ApiError } from '@/lib/api/errors'
import type { paths } from '@/lib/api/openapi.gen'
import { agentToolsApi, type ToolJob } from '@/features/agent-tools/api'
import type {
  RunDTO,
  SecretEnvRef,
  WorkspaceDTO,
} from '@/lib/api/sessions/types'

import {
  sessionTools,
  toolOffered,
  toolName,
  type SessionTool,
} from '@/lib/api/sessions/engine-tools'

type OperatorSignInRoute = paths['/v1/m/agenttools/sign-in']
type OperatorSignInFlowRoute = paths['/v1/m/agenttools/sign-in/{id}']
type SignInCancelResponse =
  OperatorSignInFlowRoute['delete']['responses'][200]['content']['application/json']

/** The tools whose own login the engine relays: the first-hour tools, Grok Build, whose
 * release is installed from AI tools (HU-R15), and OpenCode, which signs in with its own
 * OpenCode key (Zen or Go) or with ChatGPT. */
export type SignInTool =
  OperatorSignInRoute['get']['parameters']['query']['driver']
export type ToolKey = Extract<SignInTool, 'claude' | 'antigravity' | 'opencode'>
export const FIRST_HOUR_TOOLS: readonly ToolKey[] = [
  'claude',
  'antigravity',
  'opencode',
]
/** Primary first-party session tools in their display tier order; ACP Registry tools follow. */
export const PRIMARY_SESSION_TOOLS = [
  'claude',
  'antigravity',
  'opencode',
  'codex',
  'grok',
  'cursor',
] as const
/** Session tools distributed via the ACP Registry group below primary tools. */
export const ACP_REGISTRY_SESSION_TOOLS: ReadonlySet<string> = new Set([
  'gemini-cli',
  'muse-code',
  'qwen-code',
  'mistral-vibe',
  'kimi-code',
  'glm-agent',
  'github-copilot',
])
/** The order the AI tools page lists installed tools in, ACP Registry tools among them: the
 * 1.0 launch order, the demo estate's (scripts/seed-demo-dataset.py TOOL_PRIORITY), where
 * DeepSeek runs as OpenCode on its own key. */
export const LAUNCH_TOOL_ORDER = [
  'claude',
  'antigravity',
  'opencode',
  'kimi-code',
  'codex',
  'grok',
  'qwen-code',
  'mistral-vibe',
] as const
/** A tool's place on the AI tools page: the launch order first; then the other primary tools
 * in their tier order, any other tool, and the other ACP Registry tools. Ties keep the
 * engine's order (the sort is stable). */
export function launchRank(driver: string): number {
  const launch = (LAUNCH_TOOL_ORDER as readonly string[]).indexOf(driver)
  if (launch >= 0) return launch
  const primary = (PRIMARY_SESSION_TOOLS as readonly string[]).indexOf(driver)
  return (
    LAUNCH_TOOL_ORDER.length +
    (primary >= 0
      ? primary
      : PRIMARY_SESSION_TOOLS.length +
        (ACP_REGISTRY_SESSION_TOOLS.has(driver) ? 1 : 0))
  )
}
/** Session tools ordered by the unified 1.0 launch order (`LAUNCH_TOOL_ORDER` first, then
 * remaining primary and ACP Registry tools), excluding the tools this release offers no more
 * (the engine's `not_offered`, toolOffered). */
export function orderedSessionTools(): SessionTool[] {
  return sessionTools()
    .filter(toolOffered)
    .slice()
    .sort((a, b) => launchRank(a) - launchRank(b))
}
/** The sign-in request of the published contract. */
type SignInStartBody = NonNullable<
  OperatorSignInRoute['post']['requestBody']
>['content']['application/json']
/** The tools a session can start on, by the engine's own table (agentops/engine-tools). */
export { sessionTools, toolName, type SessionTool }

export type SignInStatus =
  OperatorSignInRoute['get']['responses'][200]['content']['application/json']

/** One official login method. `key`: the tool's own login waits for an API key the
 * person types (the flow reaches needs_key). */
export type SignInMethod = NonNullable<SignInStatus['methods']>[number]

export type SignInFlow = NonNullable<SignInStatus['pending']>

/** The tool still runs a login for this status: a pending flow that has neither signed
 * in nor failed. While it runs, a second start would replace it. */
export function isSigningIn(status: SignInStatus | undefined): boolean {
  const state = status?.pending?.state
  return !!state && state !== 'signed_in' && state !== 'failed'
}

/** A status still checking, or a login still running: read again until the tool answers. */
export function isUnsettled(status: SignInStatus | undefined): boolean {
  return isSigningIn(status) || status?.checking === true
}

/** While a login runs, its status is read again until the tool answers. */
export const SIGNING_IN_POLL_MS = 5000

const SIGN_IN = '/v1/m/agenttools/sign-in'

/** A tool's own login is the ORGANIZATION's (first-hour check): the engine keeps it in the
 * tenant's own home, never the server user's. These are system routes, which
 * ignore the tenant selection, so the organization is named on every call. */
export const signInApi = {
  status: (
    driver: SignInTool,
    tenant: string | null,
    signal?: AbortSignal,
    accountRef?: string,
    options?: RequestOptions,
  ) =>
    http.get<SignInStatus>(SIGN_IN, {
      ...options,
      query: {
        driver,
        tenant_id: tenant ?? '',
        ...(accountRef ? { account_ref: accountRef } : {}),
      },
      signal: signal ?? options?.signal,
      ...(accountRef ? { sessionEffects: 'none' as const } : {}),
    }),
  start: (
    driver: SignInTool,
    tenant: string | null,
    accountRef?: string,
    options?: RequestOptions,
    /** One of the status's method ids; omitted, the tool's default method. */
    method?: string,
    /** The Google Cloud project and region an Antigravity Gemini Enterprise or Vertex AI
     * sign-in names: the contract's own fields of the sign-in request. */
    extra?: Pick<SignInStartBody, 'gcp_project' | 'gcp_location'>,
  ) =>
    http.post<SignInFlow>(
      SIGN_IN,
      {
        driver,
        tenant_id: tenant ?? '',
        ...(accountRef ? { account_ref: accountRef } : {}),
        ...(method ? { method } : {}),
        ...(extra?.gcp_project ? { gcp_project: extra.gcp_project } : {}),
        ...(extra?.gcp_location ? { gcp_location: extra.gcp_location } : {}),
      },
      options,
    ),
  get: (id: string, signal?: AbortSignal, options?: RequestOptions) =>
    http.get<SignInFlow>(`${SIGN_IN}/${encodeURIComponent(id)}`, {
      ...options,
      signal: signal ?? options?.signal,
    }),
  /** The code the sign-in page shows, or the key a needs_key login waits for: the
   * engine hands it to the tool's own login and keeps none of it. */
  code: (id: string, code: string, options?: RequestOptions) =>
    http.post<SignInFlow>(
      `${SIGN_IN}/${encodeURIComponent(id)}/code`,
      {
        code,
      },
      options,
    ),
  cancel: (id: string, options?: RequestOptions) =>
    http.delete<SignInCancelResponse>(
      `${SIGN_IN}/${encodeURIComponent(id)}`,
      undefined,
      options,
    ),
}

/** The sign-in routes a login flow is driven through: the operator's (signInApi) or a
 * person's own account's (ownSignInApi). */
export type SignInTransport = typeof signInApi

/** The cache segment of an account's sign-in status: the owner's read and an operator's
 * are different answers and never share an entry. */
export const statusSegment = (own: boolean) =>
  own ? 'own-account-sign-in' : 'account-sign-in'

/** Matches both cache segments used for an account's sign-in status so invalidation and
 * loading checks never leave the owner's own-account segment behind. */
export function isAccountSignInStatusKey(
  queryKey: readonly unknown[],
): boolean {
  return (
    queryKey.includes(statusSegment(true)) ||
    queryKey.includes(statusSegment(false))
  )
}

/** A person's own account is signed in by its owner on the account's own routes
 * (/v1/m/sessions/provider-accounts/{ref}/sign-in), never on the operator's system routes:
 * the same tool login, relayed the same way, with the organization taken from the active
 * tenant and the flow bound to that person. The driver, tenant and account arguments
 * the operator's routes take are the account's own here, so they are not sent. */
export function ownSignInApi(accountRef: string): SignInTransport {
  const ref = encodeURIComponent(accountRef)
  return {
    status: (_driver, _tenant, signal, _accountRef, options) =>
      http.get<SignInStatus>(
        `/v1/m/sessions/provider-accounts/${ref}/sign-in`,
        {
          ...options,
          signal: signal ?? options?.signal,
          sessionEffects: 'none' as const,
        },
      ),
    start: (_driver, _tenant, _accountRef, options, method, extra) =>
      http.post<SignInFlow>(
        `/v1/m/sessions/provider-accounts/${ref}/sign-in`,
        {
          ...(method ? { method } : {}),
          ...(extra?.gcp_project ? { gcp_project: extra.gcp_project } : {}),
          ...(extra?.gcp_location ? { gcp_location: extra.gcp_location } : {}),
        },
        options,
      ),
    get: (id, signal, options) =>
      http.get<SignInFlow>(
        `/v1/m/sessions/provider-accounts/${ref}/sign-in/${encodeURIComponent(id)}`,
        { ...options, signal: signal ?? options?.signal },
      ),
    code: (id, code, options) =>
      http.post<SignInFlow>(
        `/v1/m/sessions/provider-accounts/${ref}/sign-in/${encodeURIComponent(id)}/code`,
        { code },
        options,
      ),
    cancel: (id, options) =>
      http.delete<SignInCancelResponse>(
        `/v1/m/sessions/provider-accounts/${ref}/sign-in/${encodeURIComponent(id)}`,
        undefined,
        options,
      ),
  }
}

export const firstHourKeys = {
  /** Everything first-hour reads for a tenant: a Providers change refreshes it. */
  all: (tenant: string | null) => ['first-hour', tenant] as const,
  signIn: (tenant: string | null, driver: SignInTool) =>
    ['first-hour', tenant, 'sign-in', driver] as const,
  /** Whether each tool can start a session (the engine's one answer). A sign-in or an
   * install that settles, and every Providers change, asks again. */
  readiness: (tenant: string | null) =>
    ['first-hour', tenant, 'readiness'] as const,
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** The install this console started last, settled either way. The engine runs
 * one install at a time and answers a second with 409, which the browser prints
 * to its console on every try; so installs started here wait for each other. */
let installTurn: Promise<unknown> = Promise.resolve()

/** Install the latest official release of a tool in one action: the engine
 * resolves and verifies the release, then installs it; this waits for the job.
 * The engine installs one tool at a time, so a second Install waits its turn:
 * for an install started here it is not even sent until the first has ended,
 * and an install started elsewhere (the CLI, another tab) is retried once a second.
 * `onProgress` receives every job it reads, so a page can show the download. */
export function installLatest(
  driver: SignInTool,
  authority?: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  onProgress?: (job: ToolJob) => void,
): Promise<ToolJob> {
  const done = installTurn.then(() =>
    installWhenFree(driver, authority, onProgress),
  )
  installTurn = done.catch(() => undefined)
  return done
}

async function installWhenFree(
  driver: SignInTool,
  authority?: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  onProgress?: (job: ToolJob) => void,
): Promise<ToolJob> {
  authority?.dispatchGuard?.()
  const plan = await agentToolsApi.plan(
    driver,
    'latest',
    authority?.signal,
    authority,
  )
  const request = { plan_digest: plan.digest, request_id: crypto.randomUUID() }
  let job: ToolJob | undefined
  for (let i = 0; !job; i++) {
    try {
      authority?.dispatchGuard?.()
      job = await agentToolsApi.install(request, authority)
    } catch (err) {
      if (!(err instanceof ApiError && err.code === 'install_busy') || i >= 600)
        throw err
      await sleep(1000)
    }
  }
  onProgress?.(job)
  for (let i = 0; job.state === 'running' && i < 600; i++) {
    await sleep(1000)
    authority?.dispatchGuard?.()
    job = await agentToolsApi.job(job.id, authority?.signal, authority)
    onProgress?.(job)
  }
  return job
}

/** One vault secret (env/…) chosen for a session, and the variable it is read from. */
export type SecretEnvChoice = SecretEnvRef

/** The folder a new session starts in unless the user changes it: the registered folder of
 * the most recent session that had one and did not fail (runs come newest first; a failed one
 * may have failed on its folder). Only a folder still registered counts: starting in one an
 * operator deregistered would register it again, or fail for a user who may not register
 * folders. Keep its reference too, so a later deregistration refuses the launch rather than
 * registering the path again. An empty folder when none qualifies gives the session one of its own
 * (an internal design note (not shipped)).*/
export function lastFolder(
  runs: readonly Pick<RunDTO, 'state' | 'workspace_ref'>[],
  registered: readonly Pick<
    WorkspaceDTO,
    'workspace_ref' | 'root_path' | 'state'
  >[],
): { folder: string; workspace_ref?: string } {
  const active = new Map(
    registered
      .filter((w) => w.state === 'active')
      .map((w) => [w.workspace_ref, w]),
  )
  for (const r of runs) {
    const workspace =
      r.state !== 'failed' && r.workspace_ref && active.get(r.workspace_ref)
    if (workspace && workspace.root_path)
      return {
        folder: workspace.root_path,
        workspace_ref: workspace.workspace_ref,
      }
  }
  return { folder: '' }
}
