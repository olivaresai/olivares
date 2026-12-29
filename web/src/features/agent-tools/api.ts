// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http, type RequestOptions } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
type PinsRoute = paths['/v1/m/agenttools/pins']
type PinsBody =
  PinsRoute['get']['responses'][200]['content']['application/json']
type ProvidersRoute = paths['/v1/m/agenttools/providers']
type ProvidersBody =
  ProvidersRoute['get']['responses'][200]['content']['application/json']
type OllamaRoute = paths['/v1/m/agenttools/ollama']
type PullRoute = paths['/v1/m/agenttools/ollama/pulls/{id}']
export interface InstalledTool {
  driver: string
  version: string
  state: string
  reason?: string
  executable: string
}
export type ToolVersionPin = PinsBody['pins'][number]
export interface ToolJob {
  id: string
  driver: string
  version: string
  state: 'running' | 'succeeded' | 'failed' | 'interrupted'
  progress: string
  error?: string
  audit_error?: string
  /** An update its own installer ran: absent, an install of this server. */
  kind?: 'update'
  /** The version an update started from; `version` is the one the tool reports since. */
  from_version?: string
}
export interface ToolInventory {
  drivers: string[]
  verification_levels?: Record<string, string>
  /** The executable a new session of each tool runs (the launch resolver); absent, none. */
  launch_programs?: Record<string, string>
  inventory: { installed: InstalledTool[]; leftovers: unknown[] }
  read_only: boolean
  jobs: ToolJob[]
  /** Each installed tool's newest official release, from the engine's cache: the read
   * asks no release channel. A failed check keeps the last version and says why. */
  newest_releases?: Record<string, NewestRelease>
}
export interface NewestRelease {
  version?: string
  checked_at: string
  error?: string
}
export interface ToolPlan {
  driver: string
  version: string
  digest: string
  verification: string
  executable: string
  /** The approval document. newest_unsupported is the newest release the vendor names
   * when this version of Olivares AI does not support it yet and the plan installs the
   * newest supported release instead. */
  document?: { newest_unsupported?: string }
}
export interface InstallRequest {
  plan_digest: string
  request_id: string
}
export interface ToolDetection {
  candidates: {
    path: string
    version?: string
    match: string
    executable?: boolean
    /** Where it was found: managed, path, default or named. */
    origin?: string
    probe_error?: string
    probe_skipped?: string
  }[]
  probe_error?: string
}
/** The Ollama this engine runs (HU-R17). */
export type OllamaStatus =
  OllamaRoute['get']['responses'][200]['content']['application/json']
/** A local model server the engine runs beside Ollama: llama.cpp (`llama-cpp`) or vLLM (`vllm`). */
export interface ModelServerStatus {
  kind: string
  name: string
  installed: boolean
  state: 'stopped' | 'starting' | 'running' | 'failed'
  /** While failed or starting: the server's own last line. */
  message?: string
  endpoint?: string
  model?: string
  models: string[]
}
/** One model download, with Ollama's own progress. */
export type OllamaPull =
  PullRoute['get']['responses'][200]['content']['application/json']
/** One usage window a tool reports for a plan login (5-hour, weekly). */
export type ProviderLimit = ProviderSnapshot['limits'][number]
/** One tool instance (the tool plus its config directory) as the tool itself reports it:
 * plan and method are its raw values, the email is masked by the engine. A stale snapshot
 * is the last good one, with `error` naming the command that failed. */
export type ProviderSnapshot = ProvidersBody['providers'][number]
const ROOT = '/v1/m/agenttools'
type Options = Pick<RequestOptions, 'signal' | 'dispatchGuard'>
/** Every AI tools read (the installs, their jobs, the Ollama panel) sits under this key. */
export const agentToolsKeys = {
  all: ['agent-tools'] as const,
  inventory: (tenant: string | null, epoch: number) =>
    ['agent-tools', epoch, 'inventory', tenant] as const,
}
/** Tail of the key under which Models > Available keeps its own read of the Ollama status
 * (under the auth boundary, so a boundary move ends it). Start, Stop and a finished download
 * refresh every entry that carries it. */
export const OLLAMA_AVAILABLE_KEY = 'ollama-available'

export const agentToolsApi = {
  pins: (tenantId: string, signal?: AbortSignal) =>
    http.get<PinsBody>(`${ROOT}/pins`, {
      query: { tenant_id: tenantId },
      signal,
    }),
  pin: (tenantId: string, body: ToolVersionPin, opts?: Options) =>
    http.put<{ ok: boolean }>(
      `${ROOT}/pins`,
      { ...body, tenant_id: tenantId },
      opts,
    ),
  remove: (driver: string, version: string, opts?: Options) =>
    http.delete<{ ok: boolean }>(`${ROOT}/releases`, { driver, version }, opts),
  inventory: (signal?: AbortSignal) =>
    http.get<ToolInventory>(`${ROOT}/inventory`, { signal }),
  detect: (
    driver: string,
    signal?: AbortSignal,
    probePath?: string,
    opts?: Options,
  ) =>
    http.get<ToolDetection>(`${ROOT}/detect`, {
      ...opts,
      query: { driver, ...(probePath ? { probe_path: probePath } : {}) },
      signal: signal ?? opts?.signal,
    }),
  plan: (
    driver: string,
    version: string,
    signal?: AbortSignal,
    opts?: Options,
    from?: string,
  ) =>
    http.post<ToolPlan>(
      `${ROOT}/plans`,
      from ? { from, version } : { driver, version },
      { ...opts, signal: signal ?? opts?.signal },
    ),
  install: (body: InstallRequest, opts?: Options) =>
    http.post<ToolJob>(`${ROOT}/installs`, body, opts),
  job: (id: string, signal?: AbortSignal, opts?: Options) =>
    http.get<ToolJob>(`${ROOT}/jobs/${encodeURIComponent(id)}`, {
      ...opts,
      signal: signal ?? opts?.signal,
    }),
  /** `tenantId` adds the logins that organization made through Olivares. */
  providers: (
    tenantId: string | null,
    signal?: AbortSignal,
    background = false,
  ) =>
    http.get<ProvidersBody>(`${ROOT}/providers`, {
      query: {
        ...(background ? { background: true } : {}),
        ...(tenantId ? { tenant_id: tenantId } : {}),
      },
      signal,
    }),
  ollama: (signal?: AbortSignal) =>
    http.get<OllamaStatus>(`${ROOT}/ollama`, { signal }),
  /** `tenantId` gets the endpoint in its Providers once Ollama answers; null, none does. */
  ollamaStart: (tenantId: string | null, opts?: Options) =>
    http.post<OllamaStatus>(
      `${ROOT}/ollama/start`,
      tenantId ? { tenant_id: tenantId } : undefined,
      opts,
    ),
  ollamaStop: () => http.post<OllamaStatus>(`${ROOT}/ollama/stop`, undefined),
  modelServers: (signal?: AbortSignal) =>
    http.get<{ servers: ModelServerStatus[] }>(`${ROOT}/model-servers`, {
      signal,
    }),
  /** `tenantId` is the organization whose Providers get the server's endpoint and key. */
  modelServerStart: (
    kind: string,
    model: string,
    tenantId: string,
    opts?: Options,
  ) =>
    http.post<ModelServerStatus>(
      `${ROOT}/model-servers/${encodeURIComponent(kind)}/start`,
      { model, tenant_id: tenantId },
      opts,
    ),
  modelServerStop: (kind: string) =>
    http.post<ModelServerStatus>(
      `${ROOT}/model-servers/${encodeURIComponent(kind)}/stop`,
      undefined,
    ),
  ollamaPull: (model: string, opts?: Options) =>
    http.post<OllamaPull>(`${ROOT}/ollama/pulls`, { model }, opts),
  ollamaPullStatus: (id: string, signal?: AbortSignal) =>
    http.get<OllamaPull>(`${ROOT}/ollama/pulls/${encodeURIComponent(id)}`, {
      signal,
    }),
  /** Ends a running download; one that already ended comes back unchanged. */
  ollamaPullCancel: (id: string) =>
    http.delete<OllamaPull>(`${ROOT}/ollama/pulls/${encodeURIComponent(id)}`),
  /** Deletes a model from the Ollama this engine runs. */
  ollamaRemove: (model: string, opts?: Options) =>
    http.delete<OllamaStatus>(`${ROOT}/ollama/models`, { model }, opts),
}
