// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ApiError, NetworkError } from '@/lib/api/errors'
import { InvariantError } from '@/lib/api/invariant-error'
import {
  apiFetchRaw,
  http,
  type RequestOptions,
  type TenantRequestOptions,
} from '@/lib/api/client'
import { serverFilename } from '@/lib/api/download'
import type { ListResponse } from '@/lib/api/types'
import type { paths } from '@/lib/api/openapi.gen'
import { keepPreviousData, queryOptions } from '@tanstack/react-query'
import { isEngineTool, setEngineTools } from './engine-tools'
import { agentOpsBoundaryScope } from './keys'
import type { TitleStyle } from '@/stores/preferences'
import type {
  LaunchReadinessIsolation,
  LaunchReadinessTransport,
  SessionLaunchReadiness,
} from './launch-readiness'
import {
  parseHostToolObservation,
  type HostToolObservation,
} from './host-tools'
import type {
  ActivityAgentLinesDTO,
  ActivityAgentTranscriptDTO,
  ActivityCallDTO,
  AdoptAccountRequest,
  CreateBindingRequest,
  CreateProfileRequest,
  CreateRunRequest,
  CreateWorkspaceRequest,
  FileEntry,
  FolderRemoteDTO,
  FileListResponse,
  FileReadResponse,
  FileSearchParams,
  FileSearchResponse,
  OwnProviderAccountsDTO,
  PatchProfileRequest,
  SetFolderRemoteRequest,
  ModelAccessGrantDTO,
  ProfileModelCatalogDTO,
  ProfilePreviewDTO,
  ProviderAccountDTO,
  ProviderAccountMetadataPatch,
  ProviderBindingDTO,
  ProviderProfileConfigurationDTO,
  ProviderProfileDTO,
  ResolvedProfileDTO,
  ReviewCommentPlace,
  RunChangedFileDTO,
  RunChangesDTO,
  RunCheckpointsDTO,
  RunCommandsDTO,
  RunGitApplied,
  RunGitAsked,
  RunGitStatusDTO,
  RunGitAction,
  RunGitRequest,
  RunRewindDTO,
  RunWorktreeDiffDTO,
  RunWorktreeDiffFileDTO,
  RunActivityDTO,
  RunMessagesDTO,
  RunMessagesParams,
  RunDTO,
  RunMarkDTO,
  RunPinDTO,
  RunQueueDTO,
  QueuedMessageDTO,
  SessionTurnBody,
  RunEventDTO,
  HandoffPreviewDTO,
  HandoffRunRequest,
  HandoffRunResult,
  SourceItemDTO,
  ToolReadinessDTO,
  FolderCandidatesDTO,
  SavedWorkspaceDTO,
  WorkspaceDTO,
  WriteResponse,
} from './types'

/** The answer to a terminal's input, as the contract publishes it: already_applied when a
 * numbered input sent again was typed once and is not typed again. */
type TerminalInputAnswer =
  paths['/v1/m/sessions/workspaces/{ref}/terminals/{tid}/input']['post']['responses'][200]['content']['application/json']

// The other terminal answers, as the contract publishes them: a registered folder's
// terminals, and a session's own folder's under its run (`run:<run_ref>`).
type FolderTerminalStarted =
  paths['/v1/m/sessions/workspaces/{ref}/terminals']['post']['responses'][201]['content']['application/json']
type RunTerminalStarted =
  paths['/v1/m/sessions/runs/{ref}/terminals']['post']['responses'][201]['content']['application/json']
type FolderTerminalList =
  paths['/v1/m/sessions/workspaces/{ref}/terminals']['get']['responses'][200]['content']['application/json']
type RunTerminalList =
  paths['/v1/m/sessions/runs/{ref}/terminals']['get']['responses'][200]['content']['application/json']
type RunTerminalInputAnswer =
  paths['/v1/m/sessions/runs/{ref}/terminals/{tid}/input']['post']['responses'][200]['content']['application/json']
type FolderTerminalResized =
  paths['/v1/m/sessions/workspaces/{ref}/terminals/{tid}/size']['post']['responses'][200]['content']['application/json']
type RunTerminalResized =
  paths['/v1/m/sessions/runs/{ref}/terminals/{tid}/size']['post']['responses'][200]['content']['application/json']
type FolderTerminalClosed =
  paths['/v1/m/sessions/workspaces/{ref}/terminals/{tid}']['delete']['responses'][200]['content']['application/json']
type RunTerminalClosed =
  paths['/v1/m/sessions/runs/{ref}/terminals/{tid}']['delete']['responses'][200]['content']['application/json']
type FolderGitTrust =
  paths['/v1/m/sessions/workspaces/{ref}/git-trust']['get']['responses'][200]['content']['application/json']
type RunGitTrust =
  paths['/v1/m/sessions/runs/{ref}/git-trust']['get']['responses'][200]['content']['application/json']
type FolderGitTrustAccepted =
  paths['/v1/m/sessions/workspaces/{ref}/git-trust']['post']['responses'][200]['content']['application/json']
type RunGitTrustAccepted =
  paths['/v1/m/sessions/runs/{ref}/git-trust']['post']['responses'][200]['content']['application/json']
type FolderGitTrustUndone =
  paths['/v1/m/sessions/workspaces/{ref}/git-trust']['delete']['responses'][200]['content']['application/json']
type RunGitTrustUndone =
  paths['/v1/m/sessions/runs/{ref}/git-trust']['delete']['responses'][200]['content']['application/json']

/**
 * Claude Code OPERATE endpoints (module II) — under /v1/m/sessions/,
 * gated by `sessions:run:{read,write,admin}` (runs/live) and
 * `sessions:workspace:{read,write,admin}` (files). The web consumes the engine's
 * governed API and renders it; it adds no logic (ARCHITECTURE.md). The SSE attach stream
 * (`/runs/{ref}/attach`) is consumed via the dedicated cursor-aware `useRunAttach` hook
 * (attach.ts), NOT a path here.
 *
 * Runs and workspaces are newest-first by default: cursor is ignored and limit widens the
 * page. Both also accept `pagination: 'cursor'` for a complete ID-ordered traversal.
 * Workspace root_path/state filters apply before the limit. File listings
 * are keyset-paginated (cursor + has_more).
 *
 * Every run filter narrows the STORE (modules/sessions/runtime_api.go, handleListRuns),
 * so each answers "…among all runs", never "…among the N most recent":
 *  - `state` and `provider_profile_ref` (the account), so a count of the running
 *    sessions of one account holds for a session older than the newest page. The
 *    displayed `running` and `idle` are both stored as running; the engine derives
 *    which one a run shows, over every stored-running run.
 *  - `claude_session_id` is how a session card learns whether Olivares
 *    LAUNCHED this session or merely FOUND it; a page-bound answer would report
 *    "discovered" for a session whose run has simply scrolled off.
 */
const RUNS = '/v1/m/sessions/runs'
const WORKSPACES = '/v1/m/sessions/workspaces'
const FOLDER_CANDIDATES = '/v1/m/sessions/workspace-candidates'
const PROFILES = '/v1/m/sessions/provider-profiles'
const BINDINGS = '/v1/m/sessions/provider-source-bindings'
const ACCOUNTS = '/v1/m/sessions/provider-accounts'
const ref = (r: string) => encodeURIComponent(r)

/** The terminal place of a session that works in a folder of its own, which no registered
 * folder holds («A new folder for this session»): `run:` and the run's reference. */
export const RUN_TERMINAL_PREFIX = 'run:'

/** A Git repository as the guard of a person's git sees it (GET …/git-trust). */
export type GitTrust = FolderGitTrust

/** The run of a session-own terminal place (`run:<run_ref>`); null for a registered folder.
 * The calls below name each route literally, so the DTO census reads every route. */
export function terminalRun(place: string): string | null {
  return place.startsWith(RUN_TERMINAL_PREFIX)
    ? place.slice(RUN_TERMINAL_PREFIX.length)
    : null
}

/**
 * A Send names what it sends with a command_id, so a retry of an attempt whose answer
 * was lost runs the agent once (the engine answers the first receipt). Every Send mints
 * a new id; an attempt that fails leaves its id here under its route, tenant, session
 * and text, and the next Send of the same text takes it back. Two Sends of the same text
 * that are both in flight keep two ids: neither is a retry of the other. Without
 * crypto.randomUUID (an insecure origin) a Send carries no id, as before.
 */
const failedCommands = new Map<string, string>()
const MAX_FAILED_COMMANDS = 50

async function withCommandId<T>(
  key: string,
  send: (commandId: string | undefined) => Promise<T>,
): Promise<T> {
  let commandId = failedCommands.get(key)
  failedCommands.delete(key)
  if (
    commandId === undefined &&
    typeof crypto !== 'undefined' &&
    typeof crypto.randomUUID === 'function'
  )
    commandId = crypto.randomUUID()
  try {
    return await send(commandId)
  } catch (err) {
    if (commandId !== undefined) {
      failedCommands.set(key, commandId)
      for (const oldest of failedCommands.keys()) {
        if (failedCommands.size <= MAX_FAILED_COMMANDS) break
        failedCommands.delete(oldest)
      }
    }
    throw err
  }
}

const commandKey = (
  route: string,
  run: string,
  tenant: string | null,
  input: string,
) => JSON.stringify([route, tenant ?? '', run, input])

const named = <B extends object>(body: B, commandId: string | undefined) =>
  commandId === undefined ? body : { ...body, command_id: commandId }

/**
 * A session launch carries an `Idempotency-Key` header so a response lost in transit
 * replays the created session instead of spawning an orphan duplicate. Every launch mints
 * a fresh key; an ambiguous failure (transport drop, 5xx, 408, 429) retains the key for a
 * bounded window under its tenant, actor, and payload so a manual retry reuses it too.
 * Definite 4xx refusals release the key, and two concurrent launches keep distinct keys.
 */
const failedRunCreates = new Map<string, { key: string; savedAt: number }>()
const MAX_FAILED_RUN_CREATES = 50
const FAILED_RUN_CREATE_TTL_MS = 15 * 60 * 1000

function stableJson(value: unknown): string {
  if (value === null || typeof value !== 'object') return JSON.stringify(value)
  if (Array.isArray(value)) return `[${value.map(stableJson).join(',')}]`
  const record = value as Record<string, unknown>
  const keys = Object.keys(record)
    .filter((k) => record[k] !== undefined)
    .sort()
  return `{${keys.map((k) => `${JSON.stringify(k)}:${stableJson(record[k])}`).join(',')}}`
}

export function runCreateIntentKey(
  tenant: string | null,
  actor: string,
  body: CreateRunRequest,
): string {
  return JSON.stringify([tenant ?? '', actor, stableJson(body)])
}

function isAmbiguousRunCreateFailure(err: unknown): boolean {
  if (err instanceof NetworkError) return true
  if (err instanceof ApiError)
    return err.status >= 500 || err.status === 408 || err.status === 429
  return false
}

export async function withRunIdempotencyKey<T>(
  intentKey: string,
  send: (idempotencyKey: string | undefined) => Promise<T>,
): Promise<T> {
  const now = Date.now()
  const saved = failedRunCreates.get(intentKey)
  failedRunCreates.delete(intentKey)
  let key =
    saved !== undefined && now - saved.savedAt <= FAILED_RUN_CREATE_TTL_MS
      ? saved.key
      : undefined
  if (
    key === undefined &&
    typeof crypto !== 'undefined' &&
    typeof crypto.randomUUID === 'function'
  )
    key = crypto.randomUUID()
  try {
    return await send(key)
  } catch (err) {
    if (key !== undefined && isAmbiguousRunCreateFailure(err)) {
      failedRunCreates.set(intentKey, { key, savedAt: Date.now() })
      for (const oldest of failedRunCreates.keys()) {
        if (failedRunCreates.size <= MAX_FAILED_RUN_CREATES) break
        failedRunCreates.delete(oldest)
      }
    }
    throw err
  }
}

/** The default page of the two profile-plane lists. A caller may narrow or widen it,
 * but a call that names no ceiling still asks for ONE page — the client never asks
 * the engine for "everything", and a screen that shows a page says so. */
export const PROFILE_PAGE = 100

export interface RunListParams {
  /** Complete traversal in stable ID order; absent keeps the recency page. */
  pagination?: 'cursor'
  state?: string
  /**: the LEGACY observed session a run drives — an EXACT store lookup, not a
   * page narrowing, and answered with legacy (unprofiled) runs only: a profiled run
   * is found by `live_ref`. Empty/absent lists every run. */
  claude_session_id?: string
  /** The run the plane PROVED owns a live row (the managed row's run, written by
   * the bridge in the transaction that bound the id). An observed, source or legacy
   * row has no proven run: the answer is empty, never "the first match". */
  live_ref?: string
  /** Archived runs only (`true`) or unarchived only (`false`), as a store filter: the
   * archive is the oldest rows, which a recency page would not reach. Absent lists both. */
  archived?: 'true' | 'false'
  limit?: number
  cursor?: string
}

export interface ProfileListParams {
  state?: string
  limit?: number
  cursor?: string
}

/** The page of the account list. The list is keyset-paginated (cursor + has_more);
 * a screen that shows one page says whether more exist. */
export const ACCOUNT_PAGE = 100
/** The most pages the withheld-models read follows: 20 x 100 is far past any real estate. */
const WITHHELD_PAGES = 20

export interface AccountListParams {
  cursor?: string
}

export interface BindingListParams {
  /** Narrow to the bindings of ONE profile (exact store filter). */
  profile_ref?: string
  limit?: number
  cursor?: string
}

export interface EventListParams {
  limit?: number
  cursor?: string
}

export interface WorkspaceListParams {
  pagination?: 'cursor'
  limit?: number
  cursor?: string
  root_path?: string
  state?: string
}

export interface FileListParams {
  path?: string
  limit?: number
  cursor?: string
}

/**
 * THE SCOPE A READ IS PINNED TO — the twin of `SessionsReadScope` in
 * features/sessions/api.ts, and deliberately declared here rather than imported from
 * there: the run plane does not depend on the observed plane, and a shared alias would
 * invert that. A WHITELIST for the reason `TenantListOptions` gives in client.ts
 * (`Omit` would readmit `anonymous` into the literal whose point is a mandatory tenant).
 *
 * OPTIONAL: a caller that passes nothing behaves exactly as before.
 */
export type AgentOpsReadScope = TenantRequestOptions &
  Pick<RequestOptions, 'signal'>

/*
 * EVERY WRITE BELOW TAKES THE TENANT IT WAS STARTED UNDER, and the argument
 * is REQUIRED (scripts/check-tenant-bound-writes.sh). The client pins the
 * active tenant when a request starts, but a mutation react-query paused
 * (offline, retry) starts its request only when it resumes, after a possible
 * tenant switch: without the tenant of the click it would act on the
 * organization switched to. A caller passes the tenant it captured when the
 * person acted: in a mutation's variables, never its render closure, which
 * react-query refreshes on every render. Written out per signature, never
 * aliased: the gate reads each one.
 */

export const agentOpsApi = {
  /** One file of a session in a folder or worktree of its own, through the run's own read
   * (GET /runs/{ref}/outputs/file): the exact bytes. `path` is the name the outputs read
   * gave, sent back unchanged (the query encodes it), never a path built by the caller. */
  outputFile: (runRef: string, path: string) =>
    apiFetchRaw(
      `/v1/m/sessions/runs/${encodeURIComponent(runRef)}/outputs/file`,
      {
        query: { path },
      },
    ),
  // --- Runs (lifecycle) ---------------------------------------------------------
  listRuns: (params?: RunListParams, scope?: AgentOpsReadScope) =>
    http.get<ListResponse<RunDTO>>(RUNS, {
      // Rebuilt, never spread (client.ts, TenantListOptions).
      query: { ...params },
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  getRun: (r: string, options?: RequestOptions) =>
    http.get<RunDTO>(`${RUNS}/${ref(r)}`, options),
  createRun: (
    body: CreateRunRequest,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    withRunIdempotencyKey(runCreateIntentKey(opts.tenant, '', body), (key) =>
      http.post<RunDTO>(
        RUNS,
        body,
        key === undefined
          ? opts
          : {
              ...opts,
              idempotent: true,
              headers: { 'Idempotency-Key': key },
            },
      ),
    ),
  /** The issue or pull request a start names, read by the engine with the repository
   * credential an administrator registered for the folder's workspace. */
  sourceItem: (
    workspaceRef: string,
    url: string,
    opts?: Pick<RequestOptions, 'tenant' | 'signal' | 'dispatchGuard'>,
  ) =>
    http.get<SourceItemDTO>('/v1/m/sessions/source-items', {
      query: { workspace_ref: workspaceRef, url },
      tenant: opts?.tenant,
      signal: opts?.signal,
      dispatchGuard: opts?.dispatchGuard,
    }),
  runEvents: (r: string, params?: EventListParams) =>
    http.get<ListResponse<RunEventDTO>>(`${RUNS}/${ref(r)}/events`, {
      query: { ...params },
    }),
  /**
   * Write one raw NDJSON line to a live stream-json session's stdin (202 accepted).
   *
   * ⛔ RAW FRAMES ONLY, AND ONLY FOR THE FRAME-DRIVEN CHILD. This is the historical
   * Claude path. A run driven by an owned provider protocol refuses it with 400
   * before any child effect, and rightly: its child is a JSON-RPC peer that would
   * read the line as a method call. Use `inputText` for those — the two are separate
   * operations on purpose, and neither is derived from the other's payload.
   *
   * A work-bound run presents the fence observed on that exact run, exactly as
   * `olivares agent session input --line … --work-lease-fence N` does: one sibling
   * key, omitted entirely when there is none.
   */
  input: (
    r: string,
    line: string,
    workLeaseFence: number | undefined,
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    withCommandId(
      commandKey('input', r, options.tenant, JSON.stringify({ line })),
      (commandId) =>
        http.post<{ accepted: boolean }>(
          `${RUNS}/${ref(r)}/input`,
          named(
            workLeaseFence === undefined
              ? { line }
              : { line, work_lease_fence: workLeaseFence },
            commandId,
          ),
          options,
        ),
    ),
  /**
   * Send one TURN to a session driven by an owned provider protocol (202 accepted).
   * The driver encodes the text as that provider's own turn method; the console never
   * builds a protocol frame itself.
   *
   * Work-bound runs present their fence here too — the fenced plane is the ONLY one a
   * stamped run answers on, and it is reached with the same sibling key the CLI sends.
   */
  inputText: (
    r: string,
    text: string,
    workLeaseFence: number | undefined,
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    withCommandId(
      commandKey('input', r, options.tenant, JSON.stringify({ text })),
      (commandId) =>
        http.post<{ accepted: boolean }>(
          `${RUNS}/${ref(r)}/input`,
          named(
            workLeaseFence === undefined
              ? { text }
              : { text, work_lease_fence: workLeaseFence },
            commandId,
          ),
          options,
        ),
    ),
  /**
   * Store one image with the session (201). It is sent with the next message by the id
   * this returns; the engine refuses a type it does not take, a file over the tool's
   * limit, and a tool that takes no images, before anything is sent.
   */
  uploadAttachment: (
    r: string,
    body: { media_type: string; data: string },
    options: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) =>
    http.post<{ id: string; media_type: string; size_bytes: number }>(
      `${RUNS}/${ref(r)}/attachments`,
      body,
      options,
    ),
  /** One stored image, as the engine serves it (the console cannot put its tenant and
   * token on an <img>, so the bytes come through the authenticated client). */
  attachmentImage: async (
    r: string,
    id: string,
    options?: Pick<RequestOptions, 'signal'>,
  ): Promise<Blob> => {
    const res = await apiFetchRaw(
      `${RUNS}/${ref(r)}/attachments/${encodeURIComponent(id)}`,
      { ...options, method: 'GET' },
    )
    return res.blob()
  },
  /** Send one message with stored images (202). The engine encodes it for the
   * session's tool; a work-bound session takes none. */
  inputWithAttachments: (
    r: string,
    text: string,
    attachments: string[],
    options: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) =>
    http.post<{ accepted: boolean }>(
      `${RUNS}/${ref(r)}/input`,
      { text, attachments },
      options,
    ),
  /** Send a comment on one line of the session's branch diff (202): the same turn the
   * run takes as any message (`body` is `sessionTurnBody`'s), with the place beside it
   * so the ledger records where it was made. A work-bound run presents its fence. */
  reviewComment: (
    r: string,
    body: SessionTurnBody,
    place: ReviewCommentPlace,
    workLeaseFence: number | undefined,
    options: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) =>
    http.post<{ accepted: boolean }>(
      `${RUNS}/${ref(r)}/input`,
      {
        ...body,
        review_comment: place,
        ...(workLeaseFence === undefined
          ? {}
          : { work_lease_fence: workLeaseFence }),
      },
      options,
    ),
  // --- The message queue: what the person lined up while the tool works -----
  /** The session's queue in sending order, and why its first message has not gone. */
  queue: (r: string, options?: Pick<RequestOptions, 'signal'>) =>
    http.get<RunQueueDTO>(`${RUNS}/${ref(r)}/queue`, options),
  /** Queue a message after the others (201). The engine sends it by itself when the turn
   * ends, or at once when the session is not busy. A retry queues it once. */
  queueAdd: (
    r: string,
    text: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'> & {
        attachments?: string[]
      },
  ) => {
    const { attachments, ...opts } = request
    const body = attachments?.length ? { text, attachments } : { text }
    const key = attachments?.length ? `${text}\0${attachments.join(',')}` : text
    return withCommandId(
      commandKey('queue', r, opts.tenant, key),
      (commandId) =>
        http.post<QueuedMessageDTO>(
          `${RUNS}/${ref(r)}/queue`,
          named(body, commandId),
          opts,
        ),
    )
  },
  queueEdit: (
    r: string,
    id: string,
    text: string,
    request: TenantRequestOptions & { attachments?: string[] },
  ) => {
    const { attachments, ...opts } = request
    return http.patch<QueuedMessageDTO>(
      `${RUNS}/${ref(r)}/queue/${ref(id)}`,
      attachments !== undefined ? { text, attachments } : { text },
      opts,
    )
  },
  /** Set the sending order: every queued id, once. */
  queueOrder: (r: string, ids: string[], request: TenantRequestOptions) =>
    http.put<RunQueueDTO>(`${RUNS}/${ref(r)}/queue`, { ids }, request),
  queueRemove: (r: string, id: string, request: TenantRequestOptions) =>
    http.delete<RunQueueDTO>(
      `${RUNS}/${ref(r)}/queue/${ref(id)}`,
      undefined,
      request,
    ),
  /** Send one queued message now: into the running turn through the tool's own input,
   * interrupting the running turn first when `interrupt` is true (ACP tools without
   * mid-turn steer), or as the next message when the session waits (202). */
  queueSteer: (
    r: string,
    id: string,
    request: TenantRequestOptions & { interrupt?: boolean },
  ) => {
    const { interrupt, ...opts } = request
    return http.post<{ accepted: boolean }>(
      `${RUNS}/${ref(r)}/queue/${ref(id)}/steer`,
      undefined,
      interrupt ? { ...opts, query: { interrupt: '1' } } : opts,
    )
  },
  /** Cancel the active turn while retaining the owned process and conversation.
   * Work-bound runs must present the fence observed on that exact run. */
  /** Stops one background task of the session (Claude Code's stop_task); the session keeps running. */
  stopTask: (r: string, task: string, request: TenantRequestOptions) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/tasks/${encodeURIComponent(task)}/stop`,
      undefined,
      request,
    ),
  interrupt: (
    r: string,
    workLeaseFence: number | undefined,
    request: TenantRequestOptions,
  ) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/interrupt`,
      workLeaseFence === undefined
        ? undefined
        : { work_lease_fence: workLeaseFence },
      request,
    ),
  /** Local Git status; every action runs inside the session OS boundary. */
  gitStatus: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunGitStatusDTO>(`${RUNS}/${ref(r)}/git`, opts),
  /** The Git status with what a ship would commit (this session's changes, and only them),
   * what it would leave in the folder with why, and what commits already on the branch would
   * be pushed. Reading changes nothing in the folder. */
  gitShipPreview: (r: string, opts?: { base?: string; signal?: AbortSignal }) =>
    http.get<RunGitStatusDTO>(`${RUNS}/${ref(r)}/git`, {
      query: opts?.base ? { ship: '1', base: opts.base } : { ship: '1' },
      signal: opts?.signal,
    }),
  /** The Git status with one file's staged and unstaged hunks. Reading changes nothing. */
  gitHunks: (r: string, path: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunGitStatusDTO>(`${RUNS}/${ref(r)}/git`, {
      query: { path },
      signal: opts?.signal,
    }),
  gitAction: (
    r: string,
    action: RunGitAction,
    body: RunGitRequest,
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard' | 'sessionEffects'>,
  ) => {
    switch (action) {
      case 'stage':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/stage`,
          body,
          options,
        )
      case 'unstage':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/unstage`,
          body,
          options,
        )
      case 'commit':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/commit`,
          body,
          options,
        )
      case 'branch':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/branch`,
          body,
          options,
        )
      case 'init':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/init`,
          body,
          options,
        )
      case 'resolve':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/resolve`,
          body,
          options,
        )
      case 'continue':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/continue`,
          body,
          options,
        )
      case 'abort':
        return http.post<RunGitApplied>(
          `${RUNS}/${ref(r)}/git/abort`,
          body,
          options,
        )
      case 'resolve-with-agent':
        return http.post<RunGitAsked>(
          `${RUNS}/${ref(r)}/git/resolve-with-agent`,
          body,
          options,
        )
    }
  },
  /** The loopback ports the session's own processes listen on (none when not live). */
  previewPorts: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<{ ports: number[] }>(`${RUNS}/${ref(r)}/preview`, {
      signal: opts?.signal,
    }),
  /** Opens a browser preview of one of those ports: a same-origin URL whose token is
   * its only credential, valid within the hour and while the session runs. */
  openPreview: (r: string, port: number, request: TenantRequestOptions) =>
    http.post<{ url: string; port: number; expires_at: string }>(
      `${RUNS}/${ref(r)}/preview`,
      { port },
      request,
    ),
  /** The commands, skills and agents the session's tool reports (the "/" menu). */
  commands: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunCommandsDTO>(`${RUNS}/${ref(r)}/commands`, {
      signal: opts?.signal,
    }),
  /** The files the session changed in its folder since it started (read-only). */
  changes: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunChangesDTO>(`${RUNS}/${ref(r)}/changes`, {
      signal: opts?.signal,
    }),
  /** One changed file's current text (at most 256 KiB), or with `rev: 'HEAD'` the text
   * git HEAD holds for it (404: no readable repository, or the file is not in HEAD).
   * `turn` and `side` read its start, end, or current folder; an absent file is empty. */
  changedFile: (
    r: string,
    path: string,
    opts?: {
      signal?: AbortSignal
      rev?: 'HEAD'
      turn?: number
      side?: 'start' | 'end' | 'current'
    },
  ) =>
    http.get<RunChangedFileDTO>(`${RUNS}/${ref(r)}/changes/file`, {
      query: { path, rev: opts?.rev, turn: opts?.turn, side: opts?.side },
      signal: opts?.signal,
    }),
  /** What the session's worktree branch changed since it left the workspace's current
   * commit (committed work only, read-only), or for a session that works in its Git
   * folder directly, that folder's uncommitted changes against its last commit (409 while
   * the folder has no commit yet). 404 for a session with neither. */
  worktreeDiff: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunWorktreeDiffDTO>(`${RUNS}/${ref(r)}/diff`, {
      signal: opts?.signal,
    }),
  /** What each turn of the session changed in its folder, oldest turn first (read-only). */
  runCheckpoints: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunCheckpointsDTO>(`${RUNS}/${ref(r)}/checkpoints`, opts),
  /** Puts the folder back as it was before turn `seq` (`start`), or as it was when it
   * ended (`end`, which undoes a rewind). The tool's own conversation is not changed. */
  rewindRun: (
    r: string,
    seq: number,
    to: 'start' | 'end',
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<RunRewindDTO>(
      `${RUNS}/${ref(r)}/checkpoints/${seq}/rewind`,
      { to },
      options,
    ),
  /** One path of that branch at the base and at the branch tip (at most 64 KiB each); for
   * a folder session, at its last commit and as it is now (the workspace's read limit). */
  worktreeDiffFile: (
    r: string,
    path: string,
    opts?: { signal?: AbortSignal },
  ) =>
    http.get<RunWorktreeDiffFileDTO>(`${RUNS}/${ref(r)}/diff/file`, {
      query: { path },
      signal: opts?.signal,
    }),
  /** Which sessions this run may message or hand work to (ARCH COMMS-PATH #1, MC): a list
   * of canonical session ids, or every live session of the run's template. */
  setPeers: (
    r: string,
    body: { peers: string[] } | { peers_rule: 'same-template' },
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.put<RunDTO>(`${RUNS}/${ref(r)}/peers`, body, request),
  /** Stop the run. A work-bound run presents its fence until its lease has ended
   * (`currentControlFence`); then the engine applies ordinary control. */
  stop: (
    r: string,
    workLeaseFence: number | undefined,
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard' | 'sessionEffects'>,
  ) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/stop`,
      workLeaseFence === undefined
        ? undefined
        : { work_lease_fence: workLeaseFence },
      options,
    ),
  mergeWorktree: (
    r: string,
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard' | 'sessionEffects'>,
  ) => http.post<void>(`${RUNS}/${ref(r)}/git/merge`, {}, options),
  resume: (
    r: string,
    permissionMode: string | undefined,
    request: TenantRequestOptions,
  ) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/resume`,
      permissionMode ? { permission_mode: permissionMode } : undefined,
      request,
    ),
  resumeAtReset: (r: string, request: TenantRequestOptions) =>
    http.post<RunDTO>(`${RUNS}/${ref(r)}/resume`, { at_reset: true }, request),
  cancelResumeAtReset: (r: string, request: TenantRequestOptions) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/resume`,
      { cancel_reset: true },
      request,
    ),
  limitResumeSettings: (opts?: Pick<RequestOptions, 'signal'>) =>
    http.get<{ automatic: boolean }>(
      '/v1/m/sessions/limit-resume-settings',
      opts,
    ),
  /** The person's own preference, stored in the tenant they set it in (the
   * handler keys it by `mc.Tenant` and the user: limit_resume_settings.go). */
  setLimitResumeSettings: (
    automatic: boolean,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.put<{ automatic: boolean }>(
      '/v1/m/sessions/limit-resume-settings',
      { automatic },
      opts,
    ),
  personalFoldersSettings: (opts?: Pick<RequestOptions, 'signal'>) =>
    http.get<{ enabled: boolean }>(
      '/v1/m/sessions/personal-folders-settings',
      opts,
    ),
  /** An organization setting (personal_folder.go writes `mc.Tenant`'s). */
  setPersonalFoldersSettings: (
    enabled: boolean,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.put<{ enabled: boolean }>(
      '/v1/m/sessions/personal-folders-settings',
      { enabled },
      opts,
    ),
  /** Pin the session for the signed-in person, or unpin it: their own mark, kept on the
   * server so it follows them to another browser. Both are idempotent. */
  pin: (r: string, request: TenantRequestOptions) =>
    http.post<RunPinDTO>(`${RUNS}/${ref(r)}/pin`, undefined, request),
  unpin: (r: string, request: TenantRequestOptions) =>
    http.delete<RunPinDTO>(`${RUNS}/${ref(r)}/pin`, undefined, request),
  /** Snooze the session for the signed-in person until `until` (RFC 3339), or end the
   * snooze; mark it done, or not done. Their own marks, kept on the engine like the pin. */
  snooze: (r: string, until: string, request: TenantRequestOptions) =>
    http.post<RunMarkDTO>(`${RUNS}/${ref(r)}/snooze`, { until }, request),
  unsnooze: (r: string, request: TenantRequestOptions) =>
    http.delete<RunMarkDTO>(`${RUNS}/${ref(r)}/snooze`, undefined, request),
  markDone: (r: string, request: TenantRequestOptions) =>
    http.post<RunMarkDTO>(`${RUNS}/${ref(r)}/done`, undefined, request),
  unmarkDone: (r: string, request: TenantRequestOptions) =>
    http.delete<RunMarkDTO>(`${RUNS}/${ref(r)}/done`, undefined, request),
  /** Mark the session unread for the signed-in person, or read (they have seen it up to
   * now): the console sends the second when a session is opened. Both are idempotent. */
  markUnread: (r: string, request: TenantRequestOptions) =>
    http.post<RunMarkDTO>(`${RUNS}/${ref(r)}/unread`, undefined, request),
  markRead: (r: string, request: TenantRequestOptions) =>
    http.delete<RunMarkDTO>(`${RUNS}/${ref(r)}/unread`, undefined, request),
  /** The session's name, kept by the engine and shown wherever it is listed; an empty
   * one gives the session back the name the console derives. */
  rename: (r: string, name: string, request: TenantRequestOptions) =>
    http.put<RunDTO>(`${RUNS}/${ref(r)}/name`, { name }, request),
  /** Cuts the session's title from its first message, in a style (the engine's default
   * is `sentence`). `ifUntitled` makes one only for a session with no name and no title. */
  generateTitle: (
    r: string,
    body: { style?: TitleStyle; if_untitled?: boolean },
    request: TenantRequestOptions,
  ) => http.post<RunDTO>(`${RUNS}/${ref(r)}/title`, body, request),
  /** Files the session under Archived, out of the default list, or brings it
   * back, in the organization the person acted in (an Undo after a switch
   * included). */
  archive: (r: string, request: TenantRequestOptions) =>
    http.post<RunDTO>(`${RUNS}/${ref(r)}/archive`, undefined, request),
  unarchive: (r: string, request: TenantRequestOptions) =>
    http.delete<RunDTO>(`${RUNS}/${ref(r)}/archive`, undefined, request),
  /** Rebinds a stopped session to another profile of its tool, carrying the tool's own
   * conversation state. Starts nothing; the next resume is the ordinary one. */
  move: (r: string, profileRef: string, request: TenantRequestOptions) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/move`,
      { provider_profile_ref: profileRef },
      request,
    ),
  /** What the session's tool is doing, read from its own transcript: agents, background
   * tasks, changed files, its task list and its context. Read-only. */
  activity: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<RunActivityDTO>(`${RUNS}/${ref(r)}/activity`, {
      signal: opts?.signal,
    }),
  /** The session's messages from the transcript its tool keeps: the index of what
   * the person sent, a phrase search, a start time, one message whole by `id`. Paged. */
  messages: (
    r: string,
    params?: RunMessagesParams,
    opts?: Pick<RequestOptions, 'tenant' | 'signal' | 'dispatchGuard'>,
  ) =>
    http.get<RunMessagesDTO>(`${RUNS}/${ref(r)}/messages`, {
      query: { ...params },
      tenant: opts?.tenant,
      signal: opts?.signal,
      dispatchGuard: opts?.dispatchGuard,
    }),
  /** One subagent's transcript, in plain turns. */
  activityAgent: (r: string, agent: string, opts?: { signal?: AbortSignal }) =>
    http.get<ActivityAgentTranscriptDTO>(
      `${RUNS}/${ref(r)}/activity/agents/${encodeURIComponent(agent)}`,
      { signal: opts?.signal },
    ),
  /** One tool call whole: its input and a page of its result. */
  activityCall: (
    r: string,
    call: string,
    params: { agent?: string; offset?: number; limit?: number } = {},
    opts?: { signal?: AbortSignal },
  ) =>
    http.get<ActivityCallDTO>(
      `${RUNS}/${ref(r)}/activity/calls/${encodeURIComponent(call)}`,
      { query: { ...params }, signal: opts?.signal },
    ),
  /** A subagent's own records as conversation lines, a page at a time. */
  activityAgentLines: (
    r: string,
    agent: string,
    params: { after?: number; limit?: number } = {},
    opts?: { signal?: AbortSignal },
  ) =>
    http.get<ActivityAgentLinesDTO>(
      `${RUNS}/${ref(r)}/activity/agents/${encodeURIComponent(agent)}/lines`,
      { query: { ...params }, signal: opts?.signal },
    ),
  /** The summary a handoff would start from: generated, read-only, for review. */
  handoffPreview: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<HandoffPreviewDTO>(`${RUNS}/${ref(r)}/handoff`, {
      signal: opts?.signal,
    }),
  /** Starts a new session in another profile, linked to this one. */
  handoff: (
    r: string,
    body: HandoffRunRequest,
    request: TenantRequestOptions,
  ) => http.post<HandoffRunResult>(`${RUNS}/${ref(r)}/handoff`, body, request),
  // discardWorktree is the person's confirmation to remove the session's worktree and
  // branch although its work is not merged; without it no body is sent.
  cleanup: (
    r: string,
    discardWorktree: boolean,
    options: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard' | 'sessionEffects'>,
  ) =>
    http.post<RunDTO>(
      `${RUNS}/${ref(r)}/cleanup`,
      discardWorktree ? { discard_worktree: true } : undefined,
      options,
    ),
  deleteRun: (r: string, request: TenantRequestOptions) =>
    http.delete<{ deleted: boolean }>(`${RUNS}/${ref(r)}`, undefined, request),

  // --- Provider profiles (references and labels, never a path) ----------
  // Gated by `sessions:profile:{read,write,admin}`: read lists/gets, write creates
  // and renames/enables/disables, admin retires (irreversible) and reads the
  // configuration — the ONLY call that carries a path, so it is issued on demand
  // by an explicit control, never on render.
  // The reads take an optional AbortSignal (react-query's queryFn context): when the
  // authority boundary moves, the previous boundary's queries are cancelled and the
  // network request goes with them, so a late answer cannot land anywhere.
  listProfiles: (params?: ProfileListParams, opts?: { signal?: AbortSignal }) =>
    http.get<ListResponse<ProviderProfileDTO>>(PROFILES, {
      query: { limit: PROFILE_PAGE, ...params },
      signal: opts?.signal,
    }),
  /** Reads one profile; a read on a write's path passes the tenant it writes to. */
  getProfile: (
    r: string,
    opts?: { signal?: AbortSignal; tenant?: string | null },
  ) =>
    http.get<ProviderProfileDTO>(`${PROFILES}/${ref(r)}`, {
      signal: opts?.signal,
      ...(opts && 'tenant' in opts ? { tenant: opts.tenant } : {}),
    }),
  createProfile: (
    body: CreateProfileRequest,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<ProviderProfileDTO>(PROFILES, body, opts),
  /** Which profile a new session of a tool uses is the engine's one rule (its own
   * login when signed in, otherwise a key or local model from Providers): the
   * readiness reads its answer for every tool, the resolve acts on it. Clients never
   * choose. */
  toolsReadiness: (opts?: Pick<RequestOptions, 'tenant' | 'signal'>) =>
    http.get<{ tools: ToolReadinessDTO[] }>(`${PROFILES}/readiness`, {
      tenant: opts?.tenant,
      signal: opts?.signal,
    }),
  /** The models and effort levels one profile's tool or bound provider reports now
   * (cached by the engine for two minutes). It sends no prompt and returns no credential;
   * `refresh` bypasses the cache. */
  profileModels: (
    profileRef: string,
    opts?: Pick<RequestOptions, 'tenant' | 'signal'> & { refresh?: boolean },
  ) =>
    http.get<ProfileModelCatalogDTO>(`${PROFILES}/${ref(profileRef)}/models`, {
      tenant: opts?.tenant,
      signal: opts?.signal,
      ...(opts?.refresh ? { query: { refresh: true } } : {}),
    }),
  previewProfile: (
    driver: string,
    opts?: Pick<RequestOptions, 'tenant' | 'signal'>,
  ) =>
    http.get<ProfilePreviewDTO>(`${PROFILES}/resolve`, {
      ...opts,
      query: { driver },
    }),
  resolveProfile: (
    driver: string,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<ResolvedProfileDTO>(`${PROFILES}/resolve`, { driver }, opts),
  patchProfile: (
    r: string,
    body: PatchProfileRequest,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.patch<ProviderProfileDTO>(`${PROFILES}/${ref(r)}`, body, opts),
  retireProfile: (
    r: string,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<ProviderProfileDTO>(
      `${PROFILES}/${ref(r)}/retire`,
      undefined,
      opts,
    ),
  /** The authorized configuration read. It takes an AbortSignal because its caller is
   * an EXPLICIT reveal cycle (useFreshRead), never a cached query: Hide, unmount or a
   * change of permission/identity/tenant/credential aborts it, and a response that
   * lands afterwards is discarded rather than painted or cached. */
  profileConfiguration: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<ProviderProfileConfigurationDTO>(
      `${PROFILES}/${ref(r)}/configuration`,
      { signal: opts?.signal },
    ),
  /**
   * Point read of ONE profile's local launch requirements. It is not an
   * inventory, not a launchable boolean and not an authorization. The query is
   * closed: only transport and isolation. Cache-Control: no-store on the
   * engine; the caller must not reuse another selection's answer.
   */
  profileLaunchReadiness: (
    r: string,
    query: {
      transport?: LaunchReadinessTransport
      isolation?: LaunchReadinessIsolation
    },
    opts?: { signal?: AbortSignal },
  ) =>
    http.get<SessionLaunchReadiness>(`${PROFILES}/${ref(r)}/launch-readiness`, {
      query,
      signal: opts?.signal,
    }),
  /** HC1: the official CLI candidates the service observed for ONE selected profile.
   * No query field exists (the engine refuses any). The body is parsed against the
   * closed contract before a caller sees it; the result is advisory and never a launch,
   * readiness or installation decision. */
  profileHostTools: async (
    r: string,
    opts?: { signal?: AbortSignal },
  ): Promise<HostToolObservation> =>
    parseHostToolObservation(
      await http.get<unknown>(`${PROFILES}/${ref(r)}/host-tools`, {
        signal: opts?.signal,
      }),
    ),

  // --- Source → profile bindings ------------------------------------------
  // Gated by `sessions:profile-binding:{read,write,admin}` — independent of the
  // profile tiers. Creating one ALSO needs source administration (`system:admin`),
  // checked by the engine's composition port.
  listBindings: (params?: BindingListParams, opts?: { signal?: AbortSignal }) =>
    http.get<ListResponse<ProviderBindingDTO>>(BINDINGS, {
      query: { limit: PROFILE_PAGE, ...params },
      signal: opts?.signal,
    }),
  /** The point read of ONE binding, as the engine holds it NOW. Its caller is the
   * explicit Details cycle of the bindings table (useFreshRead): the read starts when
   * the dialog opens or on an explicit Refresh, and the signal ends it when the dialog
   * closes, the row changes, or the permission, principal, tenant or credential moves —
   * a late answer is discarded, never painted, never cached. */
  getBinding: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<ProviderBindingDTO>(`${BINDINGS}/${ref(r)}`, {
      signal: opts?.signal,
    }),
  createBinding: (
    body: CreateBindingRequest,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<ProviderBindingDTO>(BINDINGS, body, opts),
  revokeBinding: (
    r: string,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<ProviderBindingDTO>(
      `${BINDINGS}/${ref(r)}/revoke`,
      undefined,
      opts,
    ),

  // --- Provider accounts (named profiles; references and labels, never a path) ----
  // Gated by `sessions:account:{read,write}`: read lists and gets, write adopts an
  // existing profile as an account. The reads take the AbortSignal of their query, so
  // a moved authority boundary cancels them at the network.
  listAccounts: (params?: AccountListParams, opts?: { signal?: AbortSignal }) =>
    http.get<ListResponse<ProviderAccountDTO>>(ACCOUNTS, {
      query: { limit: ACCOUNT_PAGE, cursor: params?.cursor },
      signal: opts?.signal,
    }),
  /** The caller's own accounts only (sessions:own-account:write): a member, who reads no
   * account of the organization, reads theirs here. */
  listOwnAccounts: (
    params?: AccountListParams,
    opts?: { signal?: AbortSignal },
  ) =>
    http.get<OwnProviderAccountsDTO>(`${ACCOUNTS}/mine`, {
      query: { limit: ACCOUNT_PAGE, cursor: params?.cursor },
      signal: opts?.signal,
    }),
  /** The grants that withhold a model from everyone of the organization (a forbid whose subject
   * is `everyone`), every page of them: the models module's model-access read, which starts
   * nothing. More pages than a real organization has is an error, never a partial answer that
   * reads as complete. */
  withheldModels: async (
    opts: Pick<RequestOptions, 'tenant' | 'signal'>,
  ): Promise<ModelAccessGrantDTO[]> => {
    const all: ModelAccessGrantDTO[] = []
    let cursor: string | undefined
    for (let page = 0; page < WITHHELD_PAGES; page++) {
      const answer = await http.get<ListResponse<ModelAccessGrantDTO>>(
        '/v1/m/models/model-access',
        { ...opts, query: { subject_kind: 'everyone', limit: 100, cursor } },
      )
      all.push(...answer.items)
      if (!answer.has_more || !answer.cursor) return all
      cursor = answer.cursor
    }
    throw new Error('the withheld models run past the pages one read follows')
  },
  getAccount: (r: string, opts?: { signal?: AbortSignal }) =>
    http.get<ProviderAccountDTO>(`${ACCOUNTS}/${ref(r)}`, {
      signal: opts?.signal,
    }),
  patchAccountMetadata: (
    r: string,
    body: ProviderAccountMetadataPatch,
    scope: TenantRequestOptions & Pick<RequestOptions, 'dispatchGuard'>,
  ) =>
    http.patch<ProviderAccountDTO>(`${ACCOUNTS}/${ref(r)}`, body, {
      tenant: scope.tenant,
      dispatchGuard: scope.dispatchGuard,
    }),
  /**
   * Adopt ONE existing profile as an account. The body is always a JSON object — `{}`
   * asks the server to generate the name, and the engine refuses an empty body. The
   * tenant is the one the operator submitted under, and the dispatch guard runs
   * immediately before the request leaves, so a draft confirmed under one authority
   * is never sent under the next. Creating an account nobody owns (shared providers,
   * Engineer) is features/agentops/edition-account-create-api.ts, which the Community
   * export withholds.
   */
  adoptAccount: (
    profileRef: string,
    body: AdoptAccountRequest,
    scope: TenantRequestOptions & Pick<RequestOptions, 'dispatchGuard'>,
  ) =>
    http.post<ProviderAccountDTO>(
      `${ACCOUNTS}/${ref(profileRef)}/adopt`,
      body,
      {
        tenant: scope.tenant,
        dispatchGuard: scope.dispatchGuard,
      },
    ),

  // --- Workspaces (governed file plane) ----------------------------------------
  listWorkspaces: (params?: WorkspaceListParams, scope?: AgentOpsReadScope) =>
    http.get<ListResponse<WorkspaceDTO>>(WORKSPACES, {
      query: { ...params },
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  /** The folders the person's tools already worked in, read from the tools' own records.
   * It only reads: a folder is registered by createWorkspace once the person confirms. */
  listFolderCandidates: (scope?: AgentOpsReadScope) =>
    http.get<FolderCandidatesDTO>(FOLDER_CANDIDATES, {
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  getWorkspace: (r: string, scope?: AgentOpsReadScope) =>
    http.get<WorkspaceDTO>(`${WORKSPACES}/${ref(r)}`, {
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  createWorkspace: (
    body: CreateWorkspaceRequest,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<WorkspaceDTO>(WORKSPACES, body, opts),
  deleteWorkspace: (
    r: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.delete<{ deleted: boolean }>(
      `${WORKSPACES}/${ref(r)}`,
      undefined,
      request,
    ),
  /** Opens a shell in the folder. It acts (it starts a process), so it is never a read.
   * Opened from a session, the shell has that session's network, never more than its agent. */
  startTerminal: (
    r: string,
    body: { rows: number; cols: number; session?: string },
    opts: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) => {
    const run = terminalRun(r)
    return run === null
      ? http.post<FolderTerminalStarted>(
          `${WORKSPACES}/${ref(r)}/terminals`,
          body,
          opts,
        )
      : http.post<RunTerminalStarted>(
          `${RUNS}/${ref(run)}/terminals`,
          body,
          opts,
        )
  },
  /** The person's own open terminals in the folder, for a browser that lost their ids;
   * with a session, only the ones opened from it. */
  listTerminals: (
    r: string,
    opts?: Pick<RequestOptions, 'tenant' | 'signal'> & { session?: string },
  ) => {
    const run = terminalRun(r)
    const request = {
      tenant: opts?.tenant,
      signal: opts?.signal,
      query: { session: opts?.session },
    }
    return run === null
      ? http.get<FolderTerminalList>(
          `${WORKSPACES}/${ref(r)}/terminals`,
          request,
        )
      : http.get<RunTerminalList>(`${RUNS}/${ref(run)}/terminals`, request)
  },
  /** Keystrokes and sizes go to the tenant the terminal was OPENED in: the
   * caller passes the tenant its terminal group was opened with, never a fresh
   * read per keystroke. */
  terminalInput: (
    r: string,
    id: string,
    data: string,
    request: TenantRequestOptions,
    position?: { stream: string; seq: number },
  ) => {
    // A numbered input (stream, seq) is applied exactly once, so sending it again is safe.
    const body = position ? { data, ...position } : { data }
    const options = position ? { ...request, idempotent: true } : request
    const run = terminalRun(r)
    return run === null
      ? http.post<TerminalInputAnswer>(
          `${WORKSPACES}/${ref(r)}/terminals/${ref(id)}/input`,
          body,
          options,
        )
      : http.post<RunTerminalInputAnswer>(
          `${RUNS}/${ref(run)}/terminals/${ref(id)}/input`,
          body,
          options,
        )
  },
  terminalSize: (
    r: string,
    id: string,
    size: { rows: number; cols: number },
    request: TenantRequestOptions,
  ) => {
    const run = terminalRun(r)
    return run === null
      ? http.post<FolderTerminalResized>(
          `${WORKSPACES}/${ref(r)}/terminals/${ref(id)}/size`,
          size,
          request,
        )
      : http.post<RunTerminalResized>(
          `${RUNS}/${ref(run)}/terminals/${ref(id)}/size`,
          size,
          request,
        )
  },
  /** A Git repository in the folder as the guard of a person's git sees it, and whether the
   * caller accepted it as it is now. Reading it changes nothing. */
  gitTrust: (
    r: string,
    path: string,
    opts: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) => {
    const run = terminalRun(r)
    return run === null
      ? http.get<FolderGitTrust>(`${WORKSPACES}/${ref(r)}/git-trust`, {
          ...opts,
          query: { path },
        })
      : http.get<RunGitTrust>(`${RUNS}/${ref(run)}/git-trust`, {
          ...opts,
          query: { path },
        })
  },
  /** Accepts, for the caller alone, the repository with the configuration and hooks it read
   * (digest). A repository that changed since answers 409 git_repository_changed. */
  acceptGitRepository: (
    r: string,
    body: { path: string; digest: string },
    opts: TenantRequestOptions,
  ) => {
    const run = terminalRun(r)
    return run === null
      ? http.post<FolderGitTrustAccepted>(
          `${WORKSPACES}/${ref(r)}/git-trust`,
          body,
          opts,
        )
      : http.post<RunGitTrustAccepted>(
          `${RUNS}/${ref(run)}/git-trust`,
          body,
          opts,
        )
  },
  /** Ends the caller's acceptance of the repository. */
  undoGitTrust: (r: string, path: string, opts: TenantRequestOptions) => {
    const run = terminalRun(r)
    return run === null
      ? http.delete<FolderGitTrustUndone>(
          `${WORKSPACES}/${ref(r)}/git-trust`,
          undefined,
          {
            ...opts,
            query: { path },
          },
        )
      : http.delete<RunGitTrustUndone>(
          `${RUNS}/${ref(run)}/git-trust`,
          undefined,
          {
            ...opts,
            query: { path },
          },
        )
  },
  closeTerminal: (r: string, id: string, request: TenantRequestOptions) => {
    const run = terminalRun(r)
    return run === null
      ? http.delete<FolderTerminalClosed>(
          `${WORKSPACES}/${ref(r)}/terminals/${ref(id)}`,
          undefined,
          request,
        )
      : http.delete<RunTerminalClosed>(
          `${RUNS}/${ref(run)}/terminals/${ref(id)}`,
          undefined,
          request,
        )
  },
  initWiki: (
    r: string,
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<{ workspace_ref: string; created: string[] }>(
      `${WORKSPACES}/${ref(r)}/wiki`,
      undefined,
      opts,
    ),
  /** The folder's own remote: where its sessions' Changes publish. Never its credential. */
  getWorkspaceRemote: (r: string, scope?: AgentOpsReadScope) =>
    http.get<FolderRemoteDTO>(`${WORKSPACES}/${ref(r)}/remote`, {
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  /** Sets the folder's remote and the credential the engine publishes with: its registrar
   * only. The credential is sealed in the server and never answered. */
  setWorkspaceRemote: (
    r: string,
    body: SetFolderRemoteRequest,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.put<FolderRemoteDTO>(`${WORKSPACES}/${ref(r)}/remote`, body, request),
  /** Removes the folder's remote and destroys its credential. */
  deleteWorkspaceRemote: (
    r: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.delete<FolderRemoteDTO>(
      `${WORKSPACES}/${ref(r)}/remote`,
      undefined,
      request,
    ),
  /** Gives the folder the name people see in Files and New session; its path and files
   * stay as they are. The answer is the workspace as saved. */
  renameWorkspace: (
    r: string,
    name: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.patch<SavedWorkspaceDTO>(`${WORKSPACES}/${ref(r)}`, { name }, request),
  /** Replaces the whole list; [] removes every folder. The answer is the workspace as saved. */
  setWorkspaceReadOnlyFolders: (
    r: string,
    folders: string[],
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.patch<WorkspaceDTO>(
      `${WORKSPACES}/${ref(r)}`,
      { read_only_folders: folders },
      request,
    ),
  /** Stores the permission sessions in this folder start under, by its name; '' takes it
   * away. The answer is the workspace as saved. */
  setWorkspaceDefaultPermission: (
    r: string,
    permission: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.patch<WorkspaceDTO>(
      `${WORKSPACES}/${ref(r)}`,
      { default_permission: permission },
      request,
    ),

  // --- Files (jailed, DLP-labelled) --------------------------------------------
  listFiles: (r: string, params?: FileListParams, scope?: AgentOpsReadScope) =>
    http.get<FileListResponse>(`${WORKSPACES}/${ref(r)}/files`, {
      query: { ...params },
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  /** The files of a workspace by name, or the lines of its text files by content. */
  searchFiles: (
    r: string,
    params: FileSearchParams,
    scope?: AgentOpsReadScope,
  ) =>
    http.get<FileSearchResponse>(`${WORKSPACES}/${ref(r)}/files/search`, {
      query: { ...params },
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  statFile: (r: string, path: string, scope?: AgentOpsReadScope) =>
    http.get<FileEntry>(`${WORKSPACES}/${ref(r)}/files/stat`, {
      query: { path },
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  /** A file's content, or with `rev: 'HEAD'` the content git HEAD holds for it (404: no
   * readable repository, or the file is not in HEAD). */
  readFile: (
    r: string,
    path: string,
    rev?: 'HEAD',
    scope?: AgentOpsReadScope,
  ) =>
    http.get<FileReadResponse>(`${WORKSPACES}/${ref(r)}/files/raw`, {
      query: { path, rev },
      tenant: scope?.tenant,
      signal: scope?.signal,
    }),
  /** Write file content as RAW bytes (the API reads the body verbatim, never JSON). */
  writeFile: (
    r: string,
    path: string,
    content: string | Blob,
    {
      version,
      create = typeof content !== 'string',
      ...opts
    }: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'> & {
        /** The version the file was read at (its `etag`): the write replaces
         * only it. */
        version?: string
        /** Create only, never replace: a new file, and every upload of
         * bytes. */
        create?: boolean
      },
  ) =>
    http.putRaw<WriteResponse>(`${WORKSPACES}/${ref(r)}/files/raw`, content, {
      ...opts,
      // The route replaces what it finds: a save names the version it read, a create
      // creates only. A save whose read carried no version (an engine without versions)
      // goes as before, with neither.
      headers: version
        ? { 'If-Match': version }
        : create
          ? { 'If-None-Match': '*' }
          : undefined,
      query: {
        path,
        documents: typeof content === 'string' ? undefined : 'markdown',
      },
      contentType:
        typeof content === 'string'
          ? 'text/plain; charset=utf-8'
          : 'application/octet-stream',
    }),
  /** Several entries, or whole folders, as ONE zip. Each file is read as a governed read
   * (jail, size limit, DLP), and the engine refuses the whole archive when one is refused,
   * so a zip is never a shortened copy of what was asked for. */
  archiveFiles: async (r: string, paths: string[]) => {
    const res = await apiFetchRaw(`${WORKSPACES}/${ref(r)}/files/archive`, {
      query: { path: paths },
      headers: { Accept: 'application/zip' },
    })
    return {
      blob: await res.blob(),
      filename: serverFilename(res.headers, 'files.zip'),
      // The DLP classes found in the files of the zip (the labels a single read shows).
      labels: (res.headers.get('X-Olivares-Sensitivity') ?? '')
        .split(',')
        .filter(Boolean),
    }
  },
  mkdir: (r: string, path: string, request: TenantRequestOptions) =>
    http.post<FileEntry>(`${WORKSPACES}/${ref(r)}/files/dir`, undefined, {
      query: { path },
      tenant: request.tenant,
    }),
  moveFile: (
    r: string,
    from: string,
    to: string,
    request: TenantRequestOptions,
  ) =>
    http.post<{ moved: boolean }>(
      `${WORKSPACES}/${ref(r)}/files/move`,
      { from, to },
      // The route replaces what stands at `to`: a rename takes a free name only (409).
      { ...request, headers: { 'If-None-Match': '*' } },
    ),
  deleteFile: (
    r: string,
    path: string,
    recursive: boolean,
    request: TenantRequestOptions,
  ) =>
    http.delete<{ deleted: boolean }>(
      `${WORKSPACES}/${ref(r)}/files`,
      undefined,
      {
        query: { path, recursive: recursive ? 'true' : undefined },
        tenant: request.tenant,
      },
    ),
}

/** The SSE attach path for a run (consumed by useRunAttach with a `from` cursor). */
export function runAttachPath(r: string): string {
  return `${RUNS}/${ref(r)}/attach`
}

/** Tenant-scoped query keys (CONTRACT: tenant-scoped data MUST carry the active tenant
 * id; invalidate the narrowest prefix that changed). */
export const agentOpsKeys = {
  all: (tenant: string | null) => ['agentops', tenant] as const,
  runs: (tenant: string | null, params?: RunListParams) =>
    params === undefined
      ? (['agentops', tenant, 'runs'] as const)
      : (['agentops', tenant, 'runs', params] as const),
  /**
   * The run list UNDER an authority boundary, for a caller that must not hand a new
   * principal the runs the previous one read. It extends `boundaryScope` (below) like
   * every other scoped key, so the cancel + remove `useAuthBoundary` already performs
   * for the boundary that left reaches this list too — the run half of a scoped screen
   * needs no cleanup of its own.
   *
   * `runs(t, …)` above keeps its meaning and its callers: a screen whose reads are not
   * partitioned by boundary (the session card's exact-store lookups) still uses it.
   */
  runsScoped: (tenant: string | null, epoch: number, params?: RunListParams) =>
    params === undefined
      ? (['agentops', tenant, 'b', epoch, 'runs'] as const)
      : (['agentops', tenant, 'b', epoch, 'runs', params] as const),
  /** The cockpit's read, under the authority boundary like `runsScoped`; a decision on
   * an approval reads it again through `all(tenant)`. */
  cockpitScoped: (tenant: string | null, epoch: number) =>
    ['agentops', tenant, 'b', epoch, 'cockpit'] as const,
  run: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r] as const,
  runChanges: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'changes'] as const,
  runCheckpoints: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'checkpoints'] as const,
  /** The session's Git status, read under the authority boundary like `boundaryScope`. */
  runGit: (tenant: string | null, epoch: number, r: string) =>
    ['agentops', tenant, 'b', epoch, 'git', r] as const,
  /** What a ship of the session would commit and leave out. */
  runShip: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'ship'] as const,
  runActivity: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'activity'] as const,
  runMessages: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'messages'] as const,
  runCommands: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'commands'] as const,
  runQueue: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'queue'] as const,
  runAttachment: (tenant: string | null, r: string, id: string) =>
    ['agentops', tenant, 'run', r, 'attachment', id] as const,
  runPreviewPorts: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'preview'] as const,
  runWorktreeDiff: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'run', r, 'diff'] as const,
  runWorktreeDiffFile: (
    tenant: string | null,
    r: string,
    path: string | null,
  ) => ['agentops', tenant, 'run', r, 'diff', 'file', path] as const,
  /**
   * THE PROVIDER-PROFILE PLANE IS PARTITIONED BY AUTHORITY BOUNDARY, not only by
   * tenant. `epoch` is the OPAQUE number useAuthBoundary derives for one
   * (principal, tenant, credential) combination — never a user id, a session id or
   * a token — so two principals reading the same tenant with the same permission
   * hold DIFFERENT cache entries, and a remount under a new boundary starts with
   * nothing to paint until that boundary's own answer arrives. The tenant stays in
   * the key (the tenant contract of query.ts), the scope sits under it, and every
   * narrower key extends `boundaryScope`, so prefix invalidation keeps working:
   * `profiles(t, e)` ⊂ `profiles(t, e, params)`, `all(t)` ⊂ everything.
   */
  boundaryScope: agentOpsBoundaryScope,
  /** One workspace's wiki reads, under the authority boundary; `rest` narrows to one read. */
  wiki: (
    tenant: string | null,
    epoch: number,
    ref: string,
    ...rest: readonly unknown[]
  ) => ['agentops', tenant, 'b', epoch, 'wiki', ref, ...rest] as const,
  profiles: (
    tenant: string | null,
    epoch: number,
    params?: ProfileListParams,
  ) =>
    params === undefined
      ? (['agentops', tenant, 'b', epoch, 'profiles'] as const)
      : (['agentops', tenant, 'b', epoch, 'profiles', params] as const),
  profile: (tenant: string | null, epoch: number, r: string) =>
    ['agentops', tenant, 'b', epoch, 'profile', r] as const,
  /** One profile's live model catalog, under the authority boundary like the profile. */
  profileModels: (tenant: string | null, epoch: number, r: string) =>
    ['agentops', tenant, 'b', epoch, 'profile', r, 'models'] as const,
  /**
   * Point readiness of ONE selected tuple. Extends `profile(t, e, r)` so
   * invalidating that profile drops the observation; the selection object keeps
   * two tuples from sharing a cache entry. There is deliberately no inventory
   * key and no key without a profile ref.
   */
  launchReadiness: (
    tenant: string | null,
    epoch: number,
    r: string,
    selection: {
      transport: LaunchReadinessTransport
      isolation: LaunchReadinessIsolation
      state?: string
      auth_source?: string
      updated_at?: string
    },
  ) =>
    [
      'agentops',
      tenant,
      'b',
      epoch,
      'profile',
      r,
      'launch-readiness',
      selection,
    ] as const,
  /**
   * HC1 host-tool observation of ONE selected profile snapshot. Extends
   * `profile(t, e, r)`; the identity is the readiness snapshot it belongs to (version,
   * driver, profile environment and answering environment), so a newer snapshot never
   * shares an entry with an older one. No key exists without a profile ref.
   */
  hostTools: (
    tenant: string | null,
    epoch: number,
    r: string,
    identity: {
      profile_version: number
      driver: string
      environment_ref: string
      evaluated_environment_ref: string
    },
  ) =>
    [
      'agentops',
      tenant,
      'b',
      epoch,
      'profile',
      r,
      'host-tools',
      identity,
    ] as const,
  // There is deliberately NO key for the configuration read: the stored homes are
  // never placed in the QueryCache. They live in the explicit reveal cycle of the
  // sheet that asked for them (useFreshRead) and leave with it.
  bindings: (
    tenant: string | null,
    epoch: number,
    params?: BindingListParams,
  ) =>
    params === undefined
      ? (['agentops', tenant, 'b', epoch, 'bindings'] as const)
      : (['agentops', tenant, 'b', epoch, 'bindings', params] as const),
  binding: (tenant: string | null, epoch: number, r: string) =>
    ['agentops', tenant, 'b', epoch, 'binding', r] as const,
  /** The account list and the account point reads, under the same boundary scope as
   * the profile plane, so the boundary's cancel-and-remove reaches them too. Without a
   * ref, `account` is the prefix of every point read. */
  accounts: (tenant: string | null, epoch: number) =>
    ['agentops', tenant, 'b', epoch, 'accounts'] as const,
  account: (tenant: string | null, epoch: number, r?: string) =>
    r === undefined
      ? (['agentops', tenant, 'b', epoch, 'account'] as const)
      : (['agentops', tenant, 'b', epoch, 'account', r] as const),
  /** A submitted adoption whose answer the page has not shown (the profile reference
   *  only, never an account). No request answers this key: the page writes it. It is
   *  under the boundary scope, so a boundary move removes it. */
  accountCreation: (tenant: string | null, epoch: number) =>
    ['agentops', tenant, 'b', epoch, 'account-creation'] as const,
  accountAdoption: (tenant: string | null, epoch: number) =>
    ['agentops', tenant, 'b', epoch, 'account-adoption'] as const,
  runEvents: (tenant: string | null, r: string, params?: EventListParams) =>
    params === undefined
      ? (['agentops', tenant, 'run', r, 'events'] as const)
      : (['agentops', tenant, 'run', r, 'events', params] as const),
  workspaces: (tenant: string | null, params?: WorkspaceListParams) =>
    params === undefined
      ? (['agentops', tenant, 'workspaces'] as const)
      : (['agentops', tenant, 'workspaces', params] as const),
  workspace: (tenant: string | null, r: string) =>
    ['agentops', tenant, 'workspace', r] as const,
  files: (tenant: string | null, r: string, path: string) =>
    ['agentops', tenant, 'workspace', r, 'files', path] as const,
  file: (tenant: string | null, r: string, path: string) =>
    ['agentops', tenant, 'workspace', r, 'file', path] as const,
  /** What git HEAD holds for a file. A sibling of `file`, not a child: saving the file
   * invalidates `file`, and HEAD's text does not change when it is saved. */
  fileHead: (tenant: string | null, r: string, path: string) =>
    ['agentops', tenant, 'workspace', r, 'file-head', path] as const,
}

/** The read is tenant-scoped like every module route; the answer is the same for each. */
export function engineToolsQuery(tenant: string | null) {
  return queryOptions({
    queryKey: ['engine-tools', tenant] as const,
    queryFn: async () => {
      const answer = await http.get<{ tools?: unknown }>('/v1/m/sessions/tools')
      if (!Array.isArray(answer?.tools) || !answer.tools.every(isEngineTool))
        throw new InvariantError('engine_tools_not_listed')
      setEngineTools(answer.tools)
      return answer.tools
    },
    enabled: !!tenant,
    // One table per engine binary: an upgrade reloads the page. Another organization
    // keeps the answer it has while it asks, and a failed read is asked again only by
    // the status bar's Retry, never on a focus.
    staleTime: Infinity,
    placeholderData: keepPreviousData,
    refetchOnWindowFocus: false,
  })
}
