// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DTOs for the Claude Code OPERATE portal (FASE V) — a 1:1 mirror of the
// modules/sessions OPERATE surface (runtime workspace governance).
// The web RENDERS these; it computes no product math (ARCHITECTURE.md). Minimal-data
// (docs/SECURITY-HARDENING.md): only references, flags, classifications and counters cross the wire —
// never a secret, token, env value, prompt, transcript or file bytes (file content is
// fetched hot through the governed read API and never persisted).
import type { paths } from '@/lib/api/openapi.gen'

/** A run's stored lifecycle state (the runtime OWNS the process, so it knows): pending, running,
 * idle, stopped, failed or cleaned. `idle` is DERIVED at read time from activity recency — the
 * process is not killed. */
export type RunState = RunDTO['state']

/** How Olivares drives the `claude` process. `stream-json` is the GOVERNED default
 * (bidirectional NDJSON bridged in full); `remote-control` is LIFECYCLE-ONLY — its I/O
 * is relayed to Anthropic's cloud, so Olivares manages the process but cannot show it. */
export type Transport = 'stream-json' | 'remote-control' | (string & {})

/** The launched process's containment posture. Only `native` is wired this release;
 * `container`/`sandbox` are forward-compat seam values the runtime refuses. */
export type Isolation = 'native' | 'container' | 'sandbox' | (string & {})

/** Claude Code `--permission-mode` values (verified against the deployed binary). */
export type PermissionMode =
  'default' | 'acceptEdits' | 'plan' | 'auto' | 'dontAsk' | 'bypassPermissions'

export const PERMISSION_MODES: PermissionMode[] = [
  'default',
  'acceptEdits',
  'plan',
  'auto',
  'dontAsk',
  'bypassPermissions',
]

/** Plan first: the tool reads and proposes, and changes nothing. */
export const PLAN_MODE: PermissionMode = 'plan'
/** The mode a session builds in: the engine's "Edits and commands" choice, a template
 * over `dontAsk`. Plan first returns to it, and a plan is implemented under it. */
export const BUILD_MODE: PermissionMode = 'dontAsk'

/** `--effort` levels (GA set). `ultracode` is a session-orchestration mode, NOT an
 * effort value, so it is deliberately absent (matches the backend validation). */
export type Effort = 'low' | 'medium' | 'high' | 'xhigh' | 'max'

export const EFFORT_LEVELS: Effort[] = ['low', 'medium', 'high', 'xhigh', 'max']

/** The mode the engine asks a second person to approve before a launch runs it: dontAsk,
 * unless under a built-in template with an allowlist (the launch checks that). Full and
 * Auto are an administrator's own choice and need none (isCriticalLaunch, cmd/olivares). */
export const CRITICAL_PERMISSION_MODES: PermissionMode[] = ['dontAsk']

/** The answer of POST and DELETE /runs/{ref}/pin: the signed-in person's pin state. */
export type RunPinDTO =
  paths['/v1/m/sessions/runs/{ref}/pin']['post']['responses'][200]['content']['application/json']

/** The answer of the snooze, done and unread routes: the signed-in person's marks. */
export type RunMarkDTO =
  paths['/v1/m/sessions/runs/{ref}/done']['post']['responses'][200]['content']['application/json']

/** One message waiting in a session's queue for the tool's turn to end. */
export type QueuedMessageDTO =
  paths['/v1/m/sessions/runs/{ref}/queue']['post']['responses'][201]['content']['application/json']

/** Why the first queued message has not gone. Absent: it goes at once. */
export type QueueHold = NonNullable<RunQueueDTO['hold']>

/** A session's queue in sending order (GET /runs/{ref}/queue). `can_steer` says whether
 * the session's tool takes a message into a running turn. */
export type RunQueueDTO =
  paths['/v1/m/sessions/runs/{ref}/queue']['get']['responses'][200]['content']['application/json']

/** One operated Claude Code session (GET /runs, /runs/{ref}). */
export type RunDTO =
  paths['/v1/m/sessions/runs/{ref}']['get']['responses'][200]['content']['application/json']

/** A person launched it, a work item or agent dispatched it, or it predates the record. */
export type RunActsFor = NonNullable<RunDTO['acts_for']>

/** Null values come with a `reason`; null is never "no" or 0. */
export type RunProof = NonNullable<RunDTO['proof']>

/** A limit a tool ended a turn on: the account's plan ran out (`usage`), or the
 * provider is throttling requests for a moment (`rate`). */
export type RunLimit = NonNullable<RunDTO['limit']>

/** One provider profile (GET /provider-profiles): the durable identity of ONE
 * configured provider instance on ONE execution environment. Configuration and
 * storage identity — never an authenticated provider account. No path here: the
 * homes are on the admin-only configuration read. */
export type ProviderAccentName =
  | 'orange'
  | 'green'
  | 'amber'
  | 'red'
  | 'blue'
  | 'purple'
  | 'pink'
  | 'teal'
  | 'slate'
export interface ProviderAccountMetadataPatch {
  /** The account's name (lowercase letters, digits and dashes). Absent keeps it. An engine
   * that does not know the field refuses (400 or 422) or ignores it. */
  name?: string
  display_name?: string
  accent?: ProviderAccentName | ''
}

export interface ProviderProfileDTO {
  max_data_class?: string
  profile_ref: string
  driver: string
  environment_ref: string
  display_name?: string
  accent?: ProviderAccentName | (string & {})
  state: 'active' | 'disabled' | 'retired' | (string & {})
  /** Belongs to THIS node's execution environment; a foreign one is shown as such
   * and never launched here. */
  local_environment: boolean
  /** Legacy enablement flag, preserved with its exact meaning: local, active, a
   * driver this runtime has REGISTERED, and — for a driver that needs one — an
   * authorized authentication source. It is not a launch guarantee and is not
   * the source of the requirements panel; that is GET …/launch-readiness. */
  operable: boolean
  /** An own-login profile that points at this server's user login (the engine
   * user's own ~/.claude and the like, how profiles were made before first-hour check). It is
   * not launched; sign in again to use a product login. */
  server_user_login?: boolean
  /** The AUTHORIZED authentication source: `provider_account_home` uses the saved
   * login inside the profile's own homes, `managed_injection` mints a
   * provider-compatible credential through that driver's governed adapter. They
   * are distinct authorizations with no fallback; absent authorizes neither. */
  auth_source?: 'provider_account_home' | 'managed_injection' | (string & {})
  /** The registered PROVIDER this profile's managed launches resolve their
   * credential from. Absent binds no registered provider; auth_source still governs
   * launch authentication. It is a reference: no key, no hint, no endpoint travels
   * with it. */
  provider_record_ref?: string
  /** The provider this account runs on, as the engine says it: the registered
   * provider's kind and name when one is bound, else the kind of the service its tool signs
   * in at. Absent when the engine does not know it. */
  provider_kind?: string
  provider_name?: string
  /** The state of the registered provider this profile is bound to. The profile's own state
   * stays `active` when its provider is revoked or switched off, and a start on it is
   * refused. Absent when none is bound, and on an engine that does not say it. */
  provider_state?: 'active' | 'disabled' | 'revoked' | (string & {})
  /** The name of a profile that is an account (`claude`, `claude-b`). Absent on the default
   * login, which has no name, and on an engine that does not give names yet. */
  account_name?: string
  session_work_grant?: SessionWorkGrantDTO | null
  /** The programs every session under this profile gets first on PATH. */
  session_programs?: string[]
  /** The npm registries those sessions install from; `secret` names a vault entry,
   * never a token. */
  session_registries?: {
    kind: string
    url: string
    scope?: string
    secret?: string
  }[]
  /** The hosts a confined session may reach beside its provider. */
  session_egress_hosts?: string[]
  /** Claude Code only: the token count its sessions compact at. Absent is the tool's
   * own default. */
  auto_compact_window?: number
  /** Extra launch arguments on the engine's allow-list for the tool. */
  launch_args?: string[]
  /** Extra environment variables on the engine's allow-list for the tool. */
  launch_env?: Record<string, string>
  /** Minutes without input or output before the next turn is compacted. */
  idle_compact_minutes?: number
  /** The model a new session of the profile starts on when none is picked; absent is
   * none declared. */
  default_model?: string
  /** The effort a new session of the profile runs at when none is picked; absent is none
   * declared. */
  default_effort?: string
  created_at?: string
  updated_at?: string
  retired_at?: string
}

/** What a profile is called: the label it was given, else the name of the account it is
 * (`claude-b`). Undefined for a profile nobody has named; the caller then falls back to
 * what suits its place (the reference, the tool). */
export function profileName(
  profile: Pick<ProviderProfileDTO, 'display_name' | 'account_name'>,
): string | undefined {
  return (
    profile.display_name?.trim() || profile.account_name?.trim() || undefined
  )
}

/** A profile as a person reads it: the name it was given, else its tool and the end of
 * its reference, so two unnamed accounts of one tool are still told apart. */
export function profileLabel(
  profile: Pick<
    ProviderProfileDTO,
    'display_name' | 'account_name' | 'driver' | 'profile_ref'
  >,
): string {
  return (
    profileName(profile) ?? `${profile.driver} ${profile.profile_ref.slice(-6)}`
  )
}

/** The ledger names a profile by its opaque reference, because the record is
 * append-only and an account name can be an email address. Showing it, the console
 * puts the name the person gave the account in its place; a reference it cannot
 * resolve (a profile retired or not readable) stays as it is. */
export function nameProfileRefs(
  detail: string,
  names: ReadonlyMap<string, string>,
): string {
  return detail.replace(/ppf_[0-9a-f-]{36}/g, (ref) => names.get(ref) ?? ref)
}

/** The ledger events whose detail names profiles. */
export function namesProfiles(event: string): boolean {
  return event === 'moved' || event === 'handed_off' || event === 'switched'
}

export type SessionWorkCapability =
  | 'work.read'
  | 'work.create'
  | 'work.assign'
  | 'work.review'
  | 'decision.read'
  | 'decision.write'

export interface SessionWorkGrantRequest {
  role: 'orchestrator'
  workspace_id: string
  capabilities: SessionWorkCapability[]
}

export interface SessionWorkGrantDTO extends SessionWorkGrantRequest {
  /** Output-only generation; clients must omit it when replacing the grant. */
  grant_id: string
}

/** The AUTHORIZED configuration read of one profile (GET
 * /provider-profiles/{ref}/configuration, `sessions:profile:admin`): the canonical
 * homes AS STORED, resolved by the execution environment that owns them. This is the
 * only read that carries a path, it is fetched on demand and never on render, and it
 * still carries no credential value. */
export interface ProviderProfileConfigurationDTO {
  profile_ref: string
  driver: string
  environment_ref: string
  /** Absent unless the caller is the profile's owner or a superadmin. */
  config_home?: string
  /** Absent unless the caller is the profile's owner or a superadmin. */
  user_home?: string
  state: 'active' | 'disabled' | 'retired' | (string & {})
  /** The executable a superadmin chose from the engine's detection; absent, the
   * server's own resolution runs. */
  binary_path?: string
}

/** POST /provider-profiles body. Without homes the server makes the profile's own. Homes
 * named here (by an administrator of the organization only) are EXISTING directories on
 * THIS node's execution environment: the server resolves and validates them (absolute,
 * symlinks resolved, existing, a directory). It installs and logs nothing in.
 * `environment_ref` may be omitted (this node) or must equal it; a profile for another
 * environment is created on that environment. No credential travels here. */
export interface CreateProfileRequest {
  driver: string
  config_home?: string
  user_home?: string
  display_name?: string
  environment_ref?: string
  /** The authorized authentication source. Absent authorizes neither, which
   * refuses every launch whose driver requires one. */
  auth_source?: 'provider_account_home' | 'managed_injection' | (string & {})
  /** Bind a registered provider in the same authorized call, so deploying an
   * agent is one step rather than a checklist. */
  provider_record_ref?: string
  session_work_grant?: SessionWorkGrantRequest | null
}

/** The provider record a resolved profile runs on, by reference (never a value). */
export interface ResolveProviderSource {
  provider_ref: string
  kind: string
  display_name?: string
  default_model?: string
  /** The models the key's last connection test listed: what a session may pick. */
  models?: string[]
}

/** GET /provider-profiles/resolve: what a new session of a tool would run on —
 * its own login, or the key or local model from Providers the engine's one rule
 * picks. Nothing is created; a tool with nothing to run on is refused (409) with
 * the sentence that says what to add. */
export interface ProfilePreviewDTO {
  reason: 'own_login' | 'api_key'
  provider?: ResolveProviderSource
  /** The tool cannot start on this key without a model, its own default included. Absent on
   * an engine that does not say. */
  model_required?: boolean
  /** The profile the session would reuse; absent when the launch would create one
   * (which declares no programs or registries). */
  profile?: ProviderProfileDTO
}

/** GET /provider-profiles/readiness: whether a new session can start on each tool the
 * engine drives. A tool that cannot carries a stable `code` and the one sentence that
 * says why (`message`); a key the provider refused at its last test is `key_refused`,
 * with the key in `provider`. */
export interface ToolReadinessDTO {
  driver: string
  ready: boolean
  reason?: 'own_login' | 'api_key'
  provider?: ResolveProviderSource
  model_required?: boolean
  code?: string
  message?: string
  /** The windows the tool last reported for its own login (the default sign-in), when it
   * runs on it; absent when the tool reported none. */
  usage?: ProviderAccountUsage[]
}

/** One model of a profile's live catalog (GET /provider-profiles/{ref}/models). Every
 * marker and capability is present only when the tool reports it: an absent one is
 * unknown, never false. */
export type ProfileModelDTO = ProfileModelCatalogDTO['models'][number]

/** GET /provider-profiles/{ref}/models: the models and effort levels the installed tool
 * or the bound provider of one profile reports now. `fresh` is a real answer; `unsupported`
 * and `failed` leave free text and the tool's own default. An empty `default_model` is the
 * tool's own default. */
export type ProfileModelCatalogDTO =
  paths['/v1/m/sessions/provider-profiles/{ref}/models']['get']['responses'][200]['content']['application/json']

/** POST /provider-profiles/resolve: the same answer, as the profile the session
 * runs under (reused, or created with the server's own homes). */
export interface ResolvedProfileDTO extends ProfilePreviewDTO {
  profile: ProviderProfileDTO
  created: boolean
}

/** PATCH /provider-profiles/{ref} body — the ONLY post-creation mutation: a label
 * and/or an active↔disabled transition. Retirement is irreversible and has its own
 * admin route (POST …/retire); driver, environment and homes are identity and are not
 * here. */
/** One allowance of GPUs, by its name: `nodes` for a session on this server, `cdi` for one
 * in a container. */
type SessionDevice = NonNullable<
  NonNullable<
    paths['/v1/m/sessions/provider-profiles/{ref}']['patch']['requestBody']
  >['content']['application/json']['session_devices']
>[number]

export interface PatchProfileRequest {
  display_name?: string
  state?: 'active' | 'disabled'
  auth_source?: 'provider_account_home' | 'managed_injection' | (string & {})
  /** Bind (or unbind, with "") the registered provider this profile's managed
   * launches use. A LIVE child keeps the one its own launch resolved. */
  provider_record_ref?: string
  /** Omitted preserves the grant; explicit null revokes its session authority. */
  session_work_grant?: SessionWorkGrantRequest | null
  /** Claude Code's auto-compact window in tokens (100000 to 1000000); 0 withdraws it. */
  auto_compact_window?: number
  /** Superadmin only: one of the executables the engine detected; "" withdraws it. */
  binary_path?: string
  /** Extra launch arguments on the engine's allow-list for the tool; [] withdraws them. */
  launch_args?: string[]
  /** Extra environment variables on the engine's allow-list for the tool; {} withdraws them. */
  launch_env?: Record<string, string>
  /** Minutes without input or output before the next turn is compacted (1 to 1440); 0
   * withdraws it. */
  idle_compact_minutes?: number
  /** The model a new session of the profile starts on when none is picked; "" withdraws
   * it. A tool whose launch takes no model refuses it (422). */
  default_model?: string
  /** The effort a new session of the profile runs at when none is picked; "" withdraws
   * it. A tool whose launch takes no effort refuses it (422). */
  default_effort?: string
  /** The GPUs each session of the profile may use: the whole list, [] withdraws them all. */
  session_devices?: SessionDevice[]
}

/** One source→profile binding (GET /provider-source-bindings): ONE configured source,
 * at ONE applied revision, on ONE execution environment, dedicated to ONE profile.
 * Identity is the source's persistent id + applied revision — never its editable
 * name (`source_name` is an informational snapshot taken at bind time). Rows are
 * immutable except for revocation. */
export interface ProviderBindingDTO {
  binding_ref: string
  source_id: string
  source_revision: number
  source_name?: string
  environment_ref: string
  selector_key: string
  profile_ref: string
  driver: string
  state: 'active' | 'revoked' | (string & {})
  bound_at: string
  revoked_at?: string
}

/** POST /provider-source-bindings body. `source_id` is the roster row's persistent id
 * and `source_revision` the EXACT revision this node applied, both read from the
 * source roster (`/v1/console/sources`: `id`, `applied_revision`) — a client never
 * derives either from a name or a stored version. Creating a binding additionally
 * requires administering the source (deployment-wide `system:admin`), which the
 * engine checks through its composition port. */
export interface CreateBindingRequest {
  source_id: string
  source_revision: number
  profile_ref: string
}

/** One provider account (GET /provider-accounts, /provider-accounts/{ref}): a provider
 * profile that has been NAMED. An unnamed profile is not an account and is never listed
 * as one. The reference is the profile's own; there is no second id. No path travels
 * here — `home_relative` is a location under the server's accounts root, and the console
 * does not paint it — and no credential ever. */
export interface ProviderAccountDTO {
  account_ref: string
  name: string
  display_name?: string
  accent?: ProviderAccentName | (string & {})
  driver: string
  environment_ref: string
  state: 'active' | 'disabled' | 'retired' | (string & {})
  /** `adopted`: the operator's existing home, left where it is. */
  home_mode: 'adopted' | 'managed' | (string & {})
  home_generation: number
  home_relative: string
  /** Always stated by the server, never inferred: an adopted home is `shared`. */
  isolation_level: 'shared' | 'dedicated' | (string & {})
  /** The person whose own login this is; absent for an account nobody owns. */
  owner_id?: string
  os_user?: string
  release_ref?: string
  pending_release?: string
  auth_source: string
  /** The provider this account runs on, as the engine says it, and the state of a registered
   * one, as in ProviderProfileDTO. */
  provider_kind?: string
  provider_name?: string
  provider_state?: 'active' | 'disabled' | 'revoked' | (string & {})
  provider_record_ref?: string
  /** Who the provider says is signed in, and where that came from. Source `none`
   * means nothing asked the provider: the identity is empty, not guessed. */
  identity: string
  identity_source: 'none' | (string & {})
  /** Whether the account's home holds its tool's own login (the file is looked for, never
   * opened). Absent is not known, or an account that has no login of its own. */
  login_present?: boolean
  last_login_at?: string
  /** The plan the account's tool last reported, raw (`max`, `promax`). Absent is unknown. */
  plan?: string
  /** The windows the account's tool last reported (Claude Code, Codex, Antigravity, Grok and
   * Cursor): `five_hour`, `seven_day`, `seven_day:<model>` or a name of the tool's own.
   * Absent is unknown. */
  usage?: ProviderAccountUsage[]
  /** Claude Code only: the token count its sessions compact at. Absent is the tool's
   * own default. */
  auto_compact_window?: number
  /** Extra launch arguments on the engine's allow-list for the tool. */
  launch_args?: string[]
  /** Extra environment variables on the engine's allow-list for the tool. */
  launch_env?: Record<string, string>
  /** Minutes without input or output before the next turn is compacted. */
  idle_compact_minutes?: number
  /** The model a new session of the account's profile starts on when none is picked;
   * absent is none declared. */
  default_model?: string
  /** The effort a new session of the account's profile runs at when none is picked;
   * absent is none declared. */
  default_effort?: string
  /** The GPUs each session of the profile may use; absent is none. */
  session_devices?: SessionDevice[]
  /** The profile's configuration directory: given to its owner and superadmins only. */
  config_dir?: string
  /** Who this subscription was assigned to before the upgrade kept it to one person: each
   * needs a seat of their own. Absent for every other account. */
  seat_needed_by?: SeatSubject[]
  created_at: string
  updated_at: string
}

/** One subject a subscription seat was assigned to before the upgrade: a person (`user`, their
 * account id), a group (`user_group`), a department (`workspace`) or a role. */
export type SeatSubject = NonNullable<
  paths['/v1/m/sessions/provider-accounts']['get']['responses'][200]['content']['application/json']['items'][number]['seat_needed_by']
>[number]

/** One model-access grant as the models module lists it; the console reads only the ones that
 * withhold a model from everyone (a forbid whose subject is `everyone`). */
export interface ModelAccessGrantDTO {
  id: string
  subject_kind: string
  subject_ref: string
  target_kind: string
  target_ref: string
  effect?: string
}

export interface ProviderAccountUsage {
  window: string
  label: string
  /** Percent of the window used. */
  utilization?: number
  /** Burn-rate pace classification relative to the elapsed fraction of the window. */
  pace?: 'under_pace' | 'on_track' | 'ahead_of_pace' | 'at_limit' | 'unknown'
  /** Percent of the window duration elapsed (0-100) when known. */
  elapsed_percent?: number
  /** Credit figures are independent of percentage windows; absent is unknown. */
  credit?: { balance?: string; unlimited: boolean; has_credits?: boolean }
  resets_at?: string
  observed_at: string
}

/** One total of `GET /v1/m/sessions/usage`: the runs of one key, account, model, provider,
 * tool or person. A sum no run reported is `null`; `cost_micro_usd` is absent for a caller
 * without the money permission. */
export interface RunUsageRowDTO {
  key?: string
  day?: string
  runs: number
  input_tokens: number | null
  output_tokens: number | null
  cost_micro_usd?: number | null
  runs_without_tokens: number
  runs_without_cost: number
}

export interface RunUsageDTO {
  /** Whose runs the totals hold: `own` the caller's own (below Business, and for a caller
   * who is not an administrator of runs), `all` every run the caller may read. Absent on an
   * engine before it was said; read as own, never as all. */
  scope?: 'own' | 'all'
  group_by: string
  items: RunUsageRowDTO[]
}

/** One stable creation request. Retries keep the same body and key. */
export interface CreateAccountRequest {
  driver: string
  name?: string
  idempotency_key: string
  owner_id?: string
  provider_record_ref?: string
  shared?: boolean
}

/** POST /provider-accounts/{profile_ref}/adopt body. An absent name asks the server to
 * generate one; a present name is checked exactly as typed. The isolation level is not
 * a field: an adopted home is shared by what it is. */
export interface AdoptAccountRequest {
  name?: string
}

/** GET …/activity: what a Claude Code session's tool is doing, read by the engine from the
 * transcript the tool keeps (modules/sessions/session_activity.go). */
export type ActivityState =
  'running' | 'completed' | 'failed' | 'stopped' | 'scheduled'

export interface ActivityAgentDTO {
  tool_use_id: string
  agent_id?: string
  type?: string
  description?: string
  state: ActivityState
  background?: boolean
  started_at?: string
  ended_at?: string
  duration_ms?: number
  tokens?: number
  tool_uses?: number
  model?: string
  summary?: string
  /** The agent_id of the subagent that spawned this agent; absent for the session's own
   * agents. The engine reads it from the tool's own records.*/
  parent_id?: string
  /** This agent's own context, from its own transcript; absent where the tool keeps none. */
  context?: ActivityAgentContextDTO
  /** The agent_id of the agent whose stop ended this one, still running when the agent
   * that spawned it was stopped.*/
  stopped_with?: string
  /** The tool wrote this agent's launch and not yet its conversation.*/
  awaiting_transcript?: boolean
}

/** One agent's context, as RunActivityDTO carries the session's. */
export interface ActivityAgentContextDTO {
  model?: string
  effort?: string
  context_tokens: number
  context_window?: number | null
  context_percent?: number | null
  compactions: RunActivityDTO['compactions']
  skills: string[]
  mcp_servers: string[]
  /** The time of the agent's latest record: its conversation is read again when it moves. */
  updated_at?: string
}

export interface ActivityWorkflowDTO {
  run_id: string
  name?: string
  duration_ms?: number
  /** Agents the tool has observed so far, not an estimate of future work. */
  agents_total: number
  agents_done: number
  agents_failed?: number
  phases: {
    index: number
    title: string
    detail?: string
    /** Live state describes observed active/failed agents, not script-phase
     * completion. Only a completed workflow summary ends its phases. */
    state?: ActivityState
    agents_total: number
    agents_done: number
    agents_failed?: number
  }[]
}

export interface ActivityTaskDTO {
  tool_use_id: string
  task_id?: string
  /** shell, monitor, workflow or wakeup. */
  kind: string
  description?: string
  command?: string
  state: ActivityState
  started_at?: string
  ended_at?: string
  due_at?: string
  summary?: string
  workflow?: ActivityWorkflowDTO
}

export interface ActivityFileDTO {
  path: string
  added: number
  removed: number
  created?: boolean
  edits: number
  last_at?: string
}

export interface ActivityTodoDTO {
  content: string
  status: 'pending' | 'in_progress' | 'completed' | string
  active_form?: string
}

/** One message of a session's transcript, as GET /runs/{ref}/messages indexes it.
 * `id` is its position among the session's messages; `text` is only present when one
 * message is read whole by id. */
export interface RunMessageDTO {
  id: number
  role: 'user' | 'assistant'
  at?: string
  first_line: string
  text?: string
  /** With `text`: the text was cut at 64 KiB and ends in " [...]". */
  clipped?: boolean
  /** With `text`: how many later messages of the same sender repeat its first line. */
  later_same?: number
}

export interface RunMessagesDTO {
  driver: string
  /** read; pending (not written yet); missing (it should be there). */
  transcript: 'read' | 'pending' | 'missing'
  /** Every message that matches, not only this page. */
  total: number
  /** Oldest first, whichever end of the session the page was read from. */
  items: RunMessageDTO[]
  /** The cursor of the page that continues in the order asked; absent at the end. */
  next?: string
  unreadable?: number
}

/** What the messages read accepts: a phrase, a start time, every sender or the person's
 * own, the end to read from and a page cursor. */
export interface RunMessagesParams {
  q?: string
  at?: string
  role?: 'user' | 'all'
  order?: 'asc' | 'desc'
  cursor?: string
  limit?: number
  id?: number
  /** Every message of the page carries its whole `text` (Copy transcript). */
  text?: 1
}

export interface RunActivityDTO {
  driver: string
  /** read; pending (not reported or not written yet); missing (it should be there). */
  transcript: 'read' | 'pending' | 'missing'
  model?: string
  effort?: string
  context_tokens: number
  /** The tool's reported window; null/absent means unknown. */
  context_window?: number | null
  /** Already a percentage, calculated by the engine. */
  context_percent?: number | null
  compactions: {
    at?: string
    trigger?: string
    pre_tokens?: number
    post_tokens?: number
  }[]
  agents: ActivityAgentDTO[]
  tasks: ActivityTaskDTO[]
  files: ActivityFileDTO[]
  todos: ActivityTodoDTO[]
  skills: string[]
  mcp_servers: string[]
  unreadable?: number
  updated_at?: string
}

/** GET …/activity/agents/{agent}: one subagent's transcript in plain turns. */
export interface ActivityAgentTranscriptDTO {
  agent_id: string
  turns: {
    role: 'user' | 'assistant' | 'tool' | 'result' | string
    text: string
  }[]
  unreadable?: number
}

/** What GET …/activity/calls/{call} answers: one tool call of a Claude Code
 * session, read from the transcript (or, with `agent`, from that subagent's), redacted like
 * every read of it. `result` is one page of the result's text, in UTF-8 bytes: `next` is the
 * offset of the following page, absent at the end; `total` is the whole result's length. */
export type ActivityCallDTO =
  paths['/v1/m/sessions/runs/{ref}/activity/calls/{call}']['get']['responses'][200]['content']['application/json']

/** What GET …/activity/agents/{agent}/lines answers: a subagent's own
 * records as conversation lines, in the form the attach history sends (one JSON line each,
 * redacted, an inline image's bytes left out), so its view folds them into the same rows.
 * `next` is the `after` of the following page; `more` says there is one. */
export type ActivityAgentLinesDTO =
  paths['/v1/m/sessions/runs/{ref}/activity/agents/{agent}/lines']['get']['responses'][200]['content']['application/json']

/** What GET …/handoff answers: the text a handoff would start from, for review. */
export interface HandoffPreviewDTO {
  summary: string
  source_driver: string
  /** The requests the conversation holds. */
  turns: number
  transcript_bytes: number
}

/** POST …/handoff. `summary` is the reviewed text; absent, the engine generates it. */
export interface HandoffRunRequest {
  provider_profile_ref: string
  summary?: string
  name?: string
}

/** What became of the first turn of a handoff. Only `delivered` is a certainty. */
export type HandoffSummaryState =
  'delivered' | 'not_delivered' | 'unknown' | 'waits_for_approval'

/** The new, linked session and what became of its first turn. `first_turn` is the
 * text the engine would have sent, present only when it did not arrive. */
export type HandoffRunResult = RunDTO & {
  summary_state: HandoffSummaryState
  first_turn?: string
}

/** One lifecycle-ledger event (GET /runs/{ref}/events), seq-ordered. The PayloadHash
 * + audit_seq cross-link the transition to the tamper-evident core audit ledger. */
export interface RunEventDTO {
  seq: number
  at: string
  event: string
  from_state?: string
  to_state?: string
  detail?: string
  actor?: string
  actor_kind?: string
  payload_hash: string
  audit_seq: number
}

/** POST /runs body. `env_allow` is the operator's allowlist of host env var NAMES to
 * forward to the child (values are never sent — only names). */
export interface CreateRunRequest {
  import_conversation_id?: string
  name: string
  transport: Transport
  permission_mode: PermissionMode | string
  effort: string
  model?: string
  fast_mode?: boolean
  service_tier?: string
  workspace_ref: string
  /** The enrolled remote node selected by Run on; absent means the local engine. */
  run_on?: string
  isolation: Isolation
  env_allow: string[]
  /** Opt in to a git worktree and branch of the session's own, made from the
   * workspace's repository. Sent only when chosen: absent keeps the session in the
   * workspace folder itself. */
  /** A new, empty folder of the session's own, not the person's My files; it names no
   * folder, so it takes no workspace_ref. */
  new_folder?: boolean
  worktree?: boolean
  /** With `worktree`: start the worktree at this commit id or local branch of the
   * workspace's repository instead of its current commit (the work a handoff names).
   * Sent only when a handoff's start was chosen. */
  worktree_from?: string
  /** With `worktree`: start the worktree with the files a turn of another of the person's
   * sessions in the same folder held when it began (`turn` is the checkpoint's `seq`).
   * Typed here until the engine publishes it. */
  from_checkpoint?: { run: string; turn: number }
  /** The page of a GitHub issue or pull request to start from. It implies `worktree` and
   * names the branch after the item; the launch reads the item first (see
   * `agentOpsApi.sourceItem`) and sends its title and body as the first message. */
  source_url?: string
  /** The workspace template whose terms GOVERN this launch. The server resolves
   * it, merges its terms over the fields above BEFORE the governance gates, and writes
   * the result into the child's argv — so the restriction holds for a caller that never
   * opens this console. The restrictions themselves are never sent from here: only the
   * template id is, which is why a client cannot post itself an empty allowlist. */
  template_id?: string
  /** The provider profile to launch under. Only the REFERENCE leaves the
   * browser: the server resolves and validates the profile's homes, persists the
   * snapshot on the run before the spawn and refuses a disabled, retired, foreign or
   * non-operable profile. Absent ⇒ the legacy launch under the runner's own home. */
  provider_profile_ref?: string
  /** Vault secrets (env/…) the child receives as environment variables, by NAME. The
   * server opens the values and needs tenant administration from the caller. */
  secret_env?: SecretEnvRef[]
  /** Managed credentials (credential/…) the session may use, by NAME. The engine's
   * broker gives the child a helper that uses each one; the sealed value never
   * reaches the browser or the child. Business; the server asks tenant
   * administration from the caller. */
  credentials?: string[]
}

/** GET source-items: the issue or pull request a start names, as the page shows it
 * (modules/sessions session_source_item.go sourceItemDTO). */
export interface SourceItemDTO {
  url: string
  kind: 'issue' | 'pull_request'
  number: number
  title: string
  body: string
}

/** One vault secret a session receives as an environment variable: names only. */
export interface SecretEnvRef {
  env: string
  secret: string
}

/** A shell the person opened in a folder: its id and what the server holds it to. */
/** The caller's own open terminals in a folder, oldest first. */
/** The answer of PATCH /workspaces/{ref}: the workspace as saved. */
export type SavedWorkspaceDTO =
  paths['/v1/m/sessions/workspaces/{ref}']['patch']['responses'][200]['content']['application/json']

/** A registered workspace (host root a session works in). No file bytes or secrets. */
export interface WorkspaceDTO {
  /** The folder's stored resource: what a grant on the folder names (scope_ref). An engine
   * from before it was reported omits it. */
  resource_id?: string
  data_class?: string
  backup?: boolean
  workspace_ref: string
  name?: string
  /** A person's own folder (My files): the engine made it for them and it keeps its name. */
  personal?: boolean
  root_path: string
  mount_mode: 'rw' | 'ro' | string
  container_target?: string
  allow_subpaths?: string[]
  max_read_bytes: number
  dlp_mode: 'label' | 'deny' | 'off' | string
  state: 'active' | 'disabled' | string
  /** Host folders a session in this workspace may read and never change. The engine canonicalizes
   * and checks them; an engine from before acceptance omits the field. */
  read_only_folders?: string[]
  /** The permission a session started in this folder is offered first, by its name
   * (session-launch.ts PERMISSION_NAME). Absent when the folder has none. */
  default_permission?: string
  created_at?: string
  updated_at?: string
  /** Set on a listing: what the signed-in person may do with the folder. `work`: a session
   * of theirs may start in it; `read`: they may open and read it, not start a session there;
   * `manage`: they see it only to administer it (another person's own folder). */
  access?: 'work' | 'read' | 'manage'
  /** Set on a listing, for a folder a person owns: that person's name. */
  owner_name?: string
  /** Set on a listing, for a person's own folder (My files, `personal` true): `own` is the
   * signed-in person's, `other` another person's. */
  personal_kind?: 'own' | 'other'
  /** Set on a listing, and on the read of a folder the person only manages: this «My
   * files» belongs to a person who left the organization (removed, suspended or
   * deactivated). It is listed to deregister; its files stay its owner's. */
  owner_left?: boolean
}

/** Why a folder the person's tool used cannot be registered now (GET
 * /v1/m/sessions/workspace-candidates). */
export type FolderCandidateSkip = NonNullable<FolderCandidateDTO['skip']>

/** One folder a tool already worked in, from that tool's own records: the folder, the
 * tool, the last use and how many conversations it kept there. `preselected`: used in
 * the last 30 days, in at least 3 conversations. `skip` is set when it cannot be registered. */
export type FolderCandidateDTO = FolderCandidatesDTO['folders'][number]

/** A tool whose records were looked at; `readable: false` when they could not be read. */
export type FolderCandidateToolDTO = FolderCandidatesDTO['tools'][number]

export type FolderCandidatesDTO =
  paths['/v1/m/sessions/workspace-candidates']['get']['responses'][200]['content']['application/json']

type FolderRemoteRoute = paths['/v1/m/sessions/workspaces/{ref}/remote']

/** A registered folder's own remote (GET/PUT/DELETE /workspaces/{ref}/remote); never its
 * credential. `pull_requests` says whether a pull request is opened on the remote's server
 * (a forge; a plain Git server takes only the push), `can_set` whether the caller is the
 * folder's registrar, who sets its remote. */
export type FolderRemoteDTO =
  FolderRemoteRoute['get']['responses'][200]['content']['application/json']

/** PUT /workspaces/{ref}/remote body. */
export type SetFolderRemoteRequest =
  FolderRemoteRoute['put']['requestBody']['content']['application/json']

/** The remote's server: a forge, where a pull request is opened, or a plain Git server. */
export type FolderRemoteKind = NonNullable<SetFolderRemoteRequest['kind']>

/** POST /workspaces body. */
export interface CreateWorkspaceRequest {
  name: string
  root_path: string
  mount_mode: 'rw' | 'ro'
  container_target: string
  allow_subpaths: string[]
  max_read_bytes: number
  dlp_mode: 'label' | 'deny' | 'off'
}

/** The engine's folder default for an empty dlp_mode (modules/sessions/workspace.go). Every
 * console path that registers a folder starts from it, so the same folder gets the same approvals. */
export const DEFAULT_DLP_MODE: CreateWorkspaceRequest['dlp_mode'] = 'off'

/** One DLP sensitivity label on a read (the class/rule/severity — NEVER the matched value). */
export interface SensitivityHit {
  class: string
  rule?: string
  count?: number
  severity?: string
}

/** A directory entry (GET .../files, .../files/stat, mkdir result). */
export interface FileEntry {
  name: string
  path: string
  type: 'file' | 'dir' | 'symlink' | 'other' | string
  size: number
  mode: string
  mtime: string
  is_symlink?: boolean
}

/** A paginated directory listing (GET .../files). */
export interface FileListResponse {
  path: string
  entries: FileEntry[]
  cursor?: string
  has_more: boolean
}

type FileSearchRoute =
  paths['/v1/m/sessions/workspaces/{ref}/files/search']['get']

/** What GET .../files/search takes. */
export type FileSearchParams = FileSearchRoute['parameters']['query']

/** A search of one workspace's files (GET .../files/search). */
export type FileSearchResponse =
  FileSearchRoute['responses'][200]['content']['application/json']

/** A governed file read (GET .../files/raw). UTF-8 text or base64 binary + DLP labels. */
export interface FileReadResponse {
  path: string
  size: number
  encoding: 'utf-8' | 'base64' | string
  content: string
  truncated?: boolean
  sensitivity?: SensitivityHit[]
  sha256?: string
  /** The version a save sends back as If-Match; an engine without versions sends none. */
  etag?: string
}

/** A confirmed write (PUT .../files/raw). Content is anchored by hash, never echoed. */
export interface WriteResponse {
  path: string
  size: number
  sha256: string
  created: boolean
  /** The DLP labels a read of the same bytes shows (classes, never the matched values). */
  sensitivity?: SensitivityHit[]
  /** The version this write made, for the next save's If-Match; an engine without versions sends none. */
  etag?: string
}

// --- Attach stream frames (GET /runs/{ref}/attach, SSE) --------------------------

/** One bridged I/O frame (event: `output`). `line` is one NDJSON line from the process. */
export interface AttachFrame {
  seq: number
  stream: 'stdout' | 'stderr' | string
  line: string
  /** When the engine read the frame (RFC 3339); absent from an older engine. */
  at?: string
}

/** A backpressure/gap sentinel (event: `lag`): the ring evicted frames below the cursor
 * — N frames are gone for good and the stream resumed at `next_seq`. Surfaced honestly,
 * never a silent drop. */
export interface AttachLag {
  type: 'lag'
  dropped: number
  next_seq: number
}

/** Typed I/O-absence on an attach `notice`. Additive and stable; the English
 * `detail` is not the discriminator. Unknown values must not stop reconnect. */
export type AttachIOUnavailable = 'not_live_on_node' | 'remote_control'

export function isAttachIOUnavailable(
  value: unknown,
): value is AttachIOUnavailable {
  return value === 'not_live_on_node' || value === 'remote_control'
}

/** A lifecycle notice frame (event: `notice`), e.g. a remote-control "I/O not bridged"
 * sentinel or a state change. `io_unavailable` is absent on legacy notices. */
export interface AttachNotice {
  type: string
  state?: string
  detail?: string
  io_unavailable?: string
}

/**
 * One entry of the "/" menu: a command or skill (both are typed as /name) or an agent,
 * exactly as the session's tool reports it. `source` is empty when the tool does not say.
 */
export type RunCommandDTO = RunCommandsDTO['commands'][number]

/**
 * What the session's tool reports it offers (GET /runs/{ref}/commands). `reported` is
 * false when the tool reported nothing: the session is not live, or its tool is not read yet.
 * `stale` is true when the last ask of the tool failed and `commands` is what it reported before.
 */
export type RunCommandsDTO =
  paths['/v1/m/sessions/runs/{ref}/commands']['get']['responses'][200]['content']['application/json']

/** GET /v1/m/sessions/runs/{ref}/changes: files the session changed in its folder. */
export interface RunChangesDTO {
  /** The folder by name; empty when the run has no folder on this node. */
  folder: string
  since?: string
  files: {
    path: string
    size: number
    modified_at: string
    /** Absent for binary, oversized, or uncountable files. */
    added?: number
    removed?: number
  }[]
  truncated: boolean
}

/** One turn of a session and what it changed in the session's folder. */
export interface RunCheckpointDTO {
  seq: number
  /** The message that started the turn; `clipped` when it is only the start of it. */
  prompt: string
  clipped: boolean
  /** The id of the accepted input that began the turn; the message that is that input
   * carries the same. Absent from an engine that does not name it. */
  input_id?: string
  at: string
  /** The newest turn until the next starts: its files are the changes so far. */
  open: boolean
  files: WorktreeDiffFileDTO[]
  truncated: boolean
  /** True when the files of this turn could not be read, or are not taken yet (a delayed
   * or failed checkpoint, or the turn after it delayed): `files` is then empty, which
   * does not mean the turn changed nothing. Absent otherwise. */
  files_unreadable?: boolean
  /** complete: the folder as the message found it is kept. delayed: its snapshot goes on
   * after the message; a rewind is refused until it is complete. failed: none was kept,
   * and its changes are counted in the turn before it. Absent from an older engine,
   * which kept only complete ones. */
  checkpoint?: 'complete' | 'delayed' | 'failed'
  /** Why a failed turn has no checkpoint. */
  checkpoint_reason?: string
}

/** GET /v1/m/sessions/runs/{ref}/checkpoints: the session's turns, oldest first.
 * `available` is false, with a `reason`, when its folder cannot be checkpointed.
 * `files` is what the folder differs by now from the start of the first turn. */
export interface RunCheckpointsDTO {
  available: boolean
  reason?: string
  turns: RunCheckpointDTO[]
  files: WorktreeDiffFileDTO[]
  truncated: boolean
}

/** POST /v1/m/sessions/runs/{ref}/checkpoints/{seq}/rewind: what was put back. */
export type RunRewindDTO =
  paths['/v1/m/sessions/runs/{ref}/checkpoints/{seq}/rewind']['post']['responses'][200]['content']['application/json']

/** GET /v1/m/sessions/runs/{ref}/changes/file?path=: one file's current text. */
export interface RunChangedFileDTO {
  path: string
  size: number
  text: string
  binary: boolean
  truncated: boolean
}

export type WorktreeDiffStatus = 'added' | 'modified' | 'deleted'

/** One changed path between two trees; `added` and `removed` count its lines and are
 * absent for a binary file (and for a turn kept before the engine counted them). */
export interface WorktreeDiffFileDTO {
  path: string
  status: WorktreeDiffStatus
  added?: number
  removed?: number
}

/** GET /v1/m/sessions/runs/{ref}/diff: the paths the session's worktree branch changed
 * since it left the workspace's current commit (committed work only). `base` and `head`
 * are full commit ids. For a session that works in its Git folder directly the answer
 * has `working_tree: true`: `base` is the folder's last commit, `head` is "", the other
 * side is the folder as it is now, and `branch` is "" when that commit is detached. */
export interface RunWorktreeDiffDTO {
  branch: string
  base: string
  head: string
  /** Absent for a session's own worktree branch. */
  working_tree?: boolean
  files: WorktreeDiffFileDTO[]
  truncated: boolean
}

/** GET /v1/m/sessions/runs/{ref}/diff/file?path=: one path at the base and at the
 * branch tip; `original` or `modified` is empty where the file does not exist. */
export interface RunWorktreeDiffFileDTO {
  path: string
  status: WorktreeDiffStatus
  original: string
  modified: string
  binary: boolean
  truncated: boolean
}
/** A page of the caller's own provider accounts (GET /provider-accounts/mine). */
export type OwnProviderAccountsDTO =
  paths['/v1/m/sessions/provider-accounts/mine']['get']['responses'][200]['content']['application/json']
type RunGitPath = paths['/v1/m/sessions/runs/{ref}/git']
/** The folder's Git state as the engine reads it. With ?path=: that file's hunks (none for a
 * new, deleted, binary or untracked file, which is staged whole) and, for a file in conflict,
 * its sides' texts. */
export type RunGitStatusDTO =
  RunGitPath['get']['responses'][200]['content']['application/json']
/** What a ship of the session would commit (this session's changes, and only them) and the
 * folder's other changes it would leave in the work tree, with why (GET …/git?ship=1). */
export type RunShipPreviewDTO = NonNullable<RunGitStatusDTO['ship']>
/** Why a ship leaves a change of the folder out. */
export type RunShipLeftReason = RunShipPreviewDTO['left_out'][number]['reason']
/** The merge, rebase or cherry-pick paused in the folder. */
export type RunGitOperationKind = NonNullable<
  RunGitStatusDTO['operation']
>['kind']
/** One file in conflict: each side's text, null where that side has no such file. `text` is
 * false for a binary, large or non-regular file: it is resolved by a side. */
export type RunGitConflictDTO = NonNullable<RunGitStatusDTO['conflict']>
export type RunGitHunksDTO = NonNullable<RunGitStatusDTO['hunks']>
/** One hunk of Git's diff of a file: its @@ line and its lines as Git wrote them. */
export type RunGitHunkDTO = RunGitHunksDTO['staged'][number]
/** What a Git action answers once applied; resolving with the agent answers it when the agent
 * was asked (202). */
export type RunGitApplied =
  paths['/v1/m/sessions/runs/{ref}/git/stage']['post']['responses'][200]['content']['application/json']
export type RunGitAsked =
  paths['/v1/m/sessions/runs/{ref}/git/resolve-with-agent']['post']['responses'][202]['content']['application/json']

export type RunGitAction =
  | 'stage'
  | 'unstage'
  | 'commit'
  | 'branch'
  | 'init'
  | 'resolve'
  | 'continue'
  | 'abort'
  | 'resolve-with-agent'
export interface RunGitRequest {
  paths?: string[]
  /** One hunk the status read listed, in place of paths (stage, unstage). */
  hunk?: { path: string; id: string }
  /** resolve: the file in conflict, and either a side or the resolved text. */
  path?: string
  side?: 'ours' | 'theirs'
  content?: string
  message?: string
  name?: string
  create?: boolean
  work_lease_fence?: number
}

/** The two request bodies `POST /runs/{ref}/input` accepts. */
export type SessionTurnBody = { text: string } | { line: string }

/**
 * Where on a session's branch diff a comment was made: a path of the diff, a line from 1,
 * and the version it belongs to (`original` is the base the branch started from,
 * `modified` the branch tip). It rides beside the turn as `review_comment`, so the ledger
 * records the place; the turn itself is the sentence the agent reads.
 */
export interface ReviewCommentPlace {
  path: string
  line: number
  side: 'original' | 'modified'
}
