// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Endpoint helpers + query keys for the control console: user onboarding +
// invites, workspace / agent-group CRUD, and the managed SSO/IdP config. Thin
// wrappers over the core HTTP client (ARCHITECTURE.md — no logic here); the active
// tenant header is attached automatically. The SSO config is GLOBAL (deployment-
// wide), so its key carries no tenant.
import { http } from '@/lib/api'
import {
  type RequestOptions,
  type TenantRequestOptions,
} from '@/lib/api/client'
import {
  downloadBlob,
  fetchSupportBundle,
  type FetchedSupportBundle,
} from '@/lib/api/download'
import { ApiError } from '@/lib/api/errors'
// The list ceiling is ONE, and it lives in ./evidence-page (the Community console reads it without
// importing a file the export places above Community; features/models/api re-exports it).
// Defining a second constant here with the same 1000 makes two copies of one control, which
// age apart.
import { EVIDENCE_PAGE } from './evidence-page'
import type { components, paths } from '@/lib/api/openapi.gen'

// --- types -------------------------------------------------------------------

/** The JSON body of an answer or a request the contract publishes. */
type JsonOf<R> = R extends { content: { 'application/json': infer B } }
  ? B
  : never

/** A member's role in an organization, as a grant and an onboarding answer it. */
export type MembershipRef = components['schemas']['Membership']

/** An account as the engine answers it; `status` is the account's own. */
export type OnboardedUser = components['schemas']['User']

/** An invitation as its creator sees it once. A mailed link goes to the invitee only; on a
 * server with no mail the creator asks for delivery "link" and the engine hands its secret
 * to this session once (`token`), for the link the console shows. */
export type InviteHandle = components['schemas']['InviteHandle']

export type OnboardResult = components['schemas']['OnboardResult']

/** The answer (202) for an address whose account already exists and is not a
 * member here: nothing was written, and it joins only if its holder consents. */
export type ConsentRequired = JsonOf<
  paths['/v1/onboard']['post']['responses'][202]
>

/** What POST /v1/onboard answers: the result (201) or the consent it needs (202). */
export type OnboardResponse = OnboardResult | ConsentRequired

export function isConsentRequired(
  r: OnboardResponse | undefined,
): r is ConsentRequired {
  return !!r && 'status' in r && r.status === 'consent_required'
}

/** POST /v1/onboard; `delivery` "link" returns the invitation's secret once instead of
 * mailing it. */
export type OnboardInput = components['schemas']['OnboardInput']

/** POST /v1/memberships: a member's role in an organization. The route is an upsert
 * that also rewrites the confinement of the row it updates, so the console sends it only
 * for a tenant-wide member and never names a workspace. */
export type MemberRoleInput = components['schemas']['GrantMembershipInput']

export type InviteDTO = components['schemas']['Invite']

/** One member of the roster: `status` is suspended while the organization has suspended
 * the member (Business); `active_sessions` and `last_active_at` are their live sign-ins. */
export type RosterMemberDTO = components['schemas']['RosterMember']

/** GET /v1/members/{id}/to-replace: what a person who left could still know, as their newest
 * removal (or, in Business, suspension) kept it. Names only, never a value. */
export type MemberToReplaceDTO = JsonOf<
  paths['/v1/members/{id}/to-replace']['get']['responses'][200]
>

export type WorkspaceDTO = components['schemas']['Workspace']

export type AgentGroupDTO = components['schemas']['AgentGroup']

/** One agent as the engine answers it. */
type AgentDTO = components['schemas']['Agent']

export type AgentStatus = NonNullable<AgentDTO['status']>

export type AgentInput = components['schemas']['AgentInput']

/** One agent in a group: the generated AgentGroupMember body, field for field. */
export type AgentGroupMemberDTO = components['schemas']['AgentGroupMember']

// --- sealed runtime secret store ----------------------------------------
// A named secret in the deployment-wide sealed store. The control plane NEVER
// returns the value — only a non-secret `hint` (a short fingerprint) so an admin
// can tell a secret is set / changed without seeing it. Connector configs refer to
// a secret by `store:<name>` and the value is resolved at Open (no restart-to-
// reconfigure). Shapes mirror the /v1/console/secrets handler exactly.

/** The list response: the secrets plus whether a sealer backend is wired. A secret is
 * surfaced by name and a non-secret `hint`, never by value. */
export type SecretsListDTO = components['schemas']['SecretsList']

/** One named secret as the store surfaces it — never the value. `last_used_at` absent
 * means unknown, not never used. */
export type SecretDTO = SecretsListDTO['secrets'][number]

/** Create / rotate input. An empty `value` on an existing secret keeps the stored
 * value (edits the description only); a new secret requires a value. */
export type SecretInput = components['schemas']['SecretInput']

// --- console connector onboarding ---------------------------------------
// The descriptor-driven authoring surface for connectors AND their credentials:
// add/configure/test/remove a connector from the console, sealed and persisted in
// the database. A SECRET field's value is entered inline and the engine seals it
// into the store (the source row keeps only a `store:<name>` reference); a
// blank secret field on edit keeps the stored value. Shapes mirror the
// /v1/console/connectors handlers + the v1/console/sources list exactly.

/** One available connector kind the catalog offers. `fields_known` is false for an
 * out-of-process (plugin) kind whose schema the host cannot introspect; `hosting` is where
 * the observed system runs, as the engine derives it, and `unknown` is a real answer that
 * must never be rendered as vendor-hosted. */
export type ConnectorInfo = components['schemas']['ConnectorInfo']

/** One configuration field a connector declares, for descriptor-driven rendering. */
export type ConnectorField = NonNullable<ConnectorInfo['fields']>[number]

export type ConnectorHosting = ConnectorInfo['hosting']

type ConnectorTestAnswer = JsonOf<
  paths['/v1/console/connectors/test']['post']['responses'][200]
>

/** One document a document source's test previews, with the ACL it would be
 *  stored with. Nothing is stored. */
export type PreviewDocument = NonNullable<
  ConnectorTestAnswer['preview']
>[number]

/** A configured source as the live roster surfaces it. Config carries secret REFERENCES,
 * never values; `status` is the live state; `id` is the row's persistent id a binding
 * names; `applied_revision` is the revision this node applied, absent while it has not. */
export type SourceRosterEntry = components['schemas']['SourceRosterEntry']

/** Create/update/test payload. Non-secret settings in `config`; secret-declared
 * fields in `secrets` (blank = keep stored; a `<scheme>:<locator>` = used verbatim;
 * any other value = a literal the engine seals and references). */
export type ConnectorOnboardInput =
  components['schemas']['ConnectorOnboardInput']

/** The outcome of applying one connector change to the live engine. */
export type SourceApplyResult = components['schemas']['ConnectorApplyResult']

/** The result of a full runtime source-roster reconcile. `requires_restart` names the
 * configuration DOMAINS this live reload does NOT cover: the backend states them on EVERY
 * reload, so the UI surfaces them every time. */
export type SourceReloadReport = components['schemas']['SourceReloadReport']

// --- scoped administration (Roles & delegation) -------------------
// The structured RBAC surface the governance module projects to the Cedar engine:
// custom roles, permission-groups and scoped grants, plus the delegation ceiling.
// All shapes mirror modules/governance/scopedadmin_handlers.go exactly.

/**
 * The scopeable catalog that feeds the role/grant editors.
 *
 * split what used to be one list, because a MODULE permission kind
 * ("<ns>:<res>") is grantable without being a node of the scope tree:
 *  - `kinds`       — every grantable kind (tree kinds first, then module kinds);
 *  - `tree_kinds`  — the subset a workspace/agent-group/folder scope can filter on.
 *    A module kind on a tree scope is rejected by the backend (it would project a
 *    permit no module route can satisfy), so a scope-class picker MUST use this list;
 *  - `permissions` — the exact module permissions a mounted module declared. A module
 *    kind does NOT imply all three verbs, so the kind × verb grid must consult this
 *    before offering a checkbox, or it offers permissions the backend will reject.
 */
export type RBACCatalogDTO = JsonOf<
  paths['/v1/m/governance/rbac/catalog']['get']['responses'][200]
>

type RolePage = JsonOf<
  paths['/v1/m/governance/rbac/roles']['get']['responses'][200]
>

/** A tenant-wide reusable permission bundle (verb+kind perms ∪ its groups): `base_role` is
 * a built-in role resolved live on every projection, `excludes` are subtracted after the
 * base, the permissions and every included group, and `denies` are reads the role takes
 * away at the grant's scope (never the organization's owner's). */
export type CustomRoleDTO = RolePage['items'][number]

/** What creating or changing a custom role sends. */
export type CustomRoleInput = JsonOf<
  paths['/v1/m/governance/rbac/roles']['post']['requestBody']
>

type PermGroupPage = JsonOf<
  paths['/v1/m/governance/rbac/permission-groups']['get']['responses'][200]
>

/** A tenant-wide reusable permission bundle a custom role can include. */
export type PermGroupDTO = PermGroupPage['items'][number]

/** What creating or changing a permission group sends. */
export type PermGroupInput = JsonOf<
  paths['/v1/m/governance/rbac/permission-groups']['post']['requestBody']
>

type GrantPage = JsonOf<
  paths['/v1/m/governance/rbac/grants']['get']['responses'][200]
>

/** A scoped grant: a subject receives a role within a scope. */
export type ScopedGrantDTO = GrantPage['items'][number]

// --- S256 provisioned groups (membership-scoped, operator-managed) --------

/** A directory group as the generated contract publishes it: workspace_id is the department the
 * group is placed in, empty when unplaced (organization-wide) or concealed from a workspace-confined
 * caller; member_ids is absent for a caller confined to a department. */
export type GroupDTO = components['schemas']['DirectoryGroup']

/** The actor's delegation ceiling: the unbounded-root flag plus its domains. */
export type DelegationAuthorityDTO = JsonOf<
  paths['/v1/m/governance/rbac/delegation-authority']['get']['responses'][200]
>

/** One (scope, grantable-perms) pair the actor may delegate within. */
export type DelegationDomainDTO = DelegationAuthorityDTO['domains'][number]

const RBAC = '/v1/m/governance/rbac'

// --- AuthZEN search ------------------------------------------------------

/** An AuthZEN 1.0 search: who may do an action on a resource, or what a subject may do it
 * on; `page.limit` bounds the candidates scanned per page. */
export type AuthZenSearchRequest = components['schemas']['AuthZENSearchRequest']

export type AuthZenSubject = NonNullable<AuthZenSearchRequest['subject']>
export type AuthZenAction = NonNullable<AuthZenSearchRequest['action']>
export type AuthZenResource = NonNullable<AuthZenSearchRequest['resource']>

/** The subjects or resources allowed among one page of candidates; an empty
 * `page.next_token` means no more. */
export type AuthZenSearchResponse =
  components['schemas']['AuthZENSearchResponse']

export type AuthZenEntityResult = AuthZenSearchResponse['results'][number]

// GET /v1/auth/effective-rights (handlers_effective_rights.go): the eight trustee rights a
// subject holds at one node, each asked of the Authorizer, and the node's path outermost first.
// `unknown` is an engine that could not decide (logged server-side), never a deny.
export type EffectiveRightsResponse = components['schemas']['EffectiveRights']

export type EffectiveRightState =
  EffectiveRightsResponse['rights'][number]['state']

export type EffectiveRightsRequest =
  paths['/v1/auth/effective-rights']['get']['parameters']['query']

export type EffectiveRightsStep = components['schemas']['EffectiveRightsStep']
export type EffectiveRightsSubject =
  components['schemas']['EffectiveRightsSubject']
export type EffectiveRightsGrant = components['schemas']['EffectiveRightsGrant']
export type EffectiveRightsRemoval =
  components['schemas']['EffectiveRightsRemoval']

// --- live edition / license ---------------------------------------------
// The deployment-wide edition surface: install / observe / HOT-APPLY a commercial
// license without a restart (the Grafana/Elastic in-place model). It is pure edition
// plumbing — the open binary persists/displays/hot-applies the attestation but NEVER
// gates a feature on it (LICENSING.md); only the enterprise build's seat policy consumes
// the attested MaxUsers. Shapes mirror core/api.LicenseStatus exactly.

/** The live edition/license view: the build edition, the license's lifecycle and
 * attested claims, how it renews and whether it is active on this server. It counts no
 * people. */
export type LicenseKeyActivationDTO =
  components['schemas']['LicenseKeyActivation']

export type EditionSwitchStatusDTO =
  components['schemas']['EditionSwitchStatus']

export type LicenseKeyActivationResultDTO =
  components['schemas']['LicenseKeyActivationResult']

export type LicenseStatusDTO = components['schemas']['LicenseStatus']

// --- enterprise activation ----------------------------------------------
// The deployment-wide activation surface: read per-add-on state and enable/disable
// a preset (or promote a staged add-on). ENTERPRISE-ONLY — the community build 501s
// these routes, so the console shows an "available in the business edition" note.
// Changes stage the governed activation manifest. The running engine follows a change
// on its own; `restart_required` says when one still needs an engine restart.

type ActivationStatusWire = components['schemas']['ActivationStatus']

/** The rendered activation status for the console table. `restarting`: the engine is
 * restarting itself to apply the change; the console reconnects. */
export type ActivationStatusDTO = ActivationStatusWire

/** One add-on's activation row. `state`: active | pending | available | console. */
export type ActivationAddonDTO = ActivationStatusWire['addons'][number]

/** A preset and its add-on keys, for the enable chooser: a row of the generated
 * activation body's presets. */
export type ActivationPresetDTO = ActivationStatusWire['presets'][number]

/** A group of add-ons the edition sells together; turned on or off as a whole: a
 * row of the generated activation body's families (`active` lists the add-ons of
 * the family that are on now). */
export type ActivationFamilyDTO = NonNullable<
  ActivationStatusWire['families']
>[number]

/** What to enable, disable or preview: a preset, or one family on its own. */
export type ActivationSelection = JsonOf<
  paths['/v1/console/activation/preview']['post']['requestBody']
>

/** The diff a preview returns (shown before the operator confirms). */
export type ActivationPlanDTO = components['schemas']['ActivationPlan']

/** One line in a preview diff. `action`: activate | stage | unchanged | console. */
export type ActivationPlanEntryDTO = ActivationPlanDTO['entries'][number]

/** An enable/disable/promote instruction. */
export type ActivationApplyInput = JsonOf<
  paths['/v1/console/activation/apply']['post']['requestBody']
>

// --- API tokens (programmatic credentials) ----------------------------

export type TokenDTO = components['schemas']['Token']

export type IssueTokenInput = components['schemas']['IssueTokenInput']

/** The new token, shown once. */
export type IssueTokenResult = JsonOf<
  paths['/v1/tokens']['post']['responses'][201]
>

/** The new token, shown once, and the one it revoked. */
export type RotateTokenResult = JsonOf<
  paths['/v1/tokens/{id}/rotate']['post']['responses'][201]
>

// --- setup status + health summary ------------------------------------

export type SetupStatusDTO = components['schemas']['SetupStatus']

/** One setup step; `applicable` is false only for a step this build or deployment cannot
 * complete, and `reason` says why a step is incomplete or not applicable. */
export type SetupStep = SetupStatusDTO['steps'][number]

/** The health summary. The connector counts are kinds the build can wire, instances in the
 * roster, and those running or failed; `users` is a floor while `users_capped`. */
export type HealthSummaryDTO = components['schemas']['HealthSummary']

/** What this engine process measured of its own requests and queue (request_window.go). */
export type InstallationFiguresDTO = HealthSummaryDTO['installation']

// UpdateStatusDTO is the OTA update-availability indicator. It is present
// only when update checking is configured; on air-gapped deployments it is absent
// (the console shows no indicator — silence, never an error). It is the generated
// UpdateStatus body, field for field.
export type UpdateStatusDTO = components['schemas']['UpdateStatus']

/** Whether this server installs Olivares AI releases by itself; the health summary leaves it
 * out where the engine has no reader for it. */
export type AutomaticUpdatesDTO = components['schemas']['AutomaticUpdates']

/** The audit-spool budget indicator: present only when an audit-ledger budget is
 * declared; `engaged` is true while governed writes are refused (block) or dropped
 * (degrade) right now. */
export type AuditSpoolDTO = NonNullable<HealthSummaryDTO['audit_spool']>

/** Non-secret key/sealer custody metadata from /v1/console/keys. */
export type KeyCustodyDTO = components['schemas']['KeyCustody']
export type KeyInfoDTO = components['schemas']['KeyInfo']

export type EffectiveConfigDTO =
  components['schemas']['EffectiveConfigResponse']
export type EffectiveConfigEntryDTO =
  components['schemas']['EffectiveConfigEntry']

export type BusSnapshotDTO = components['schemas']['BusSnapshot']
export type BusSubscriberDTO = components['schemas']['BusSubscriber']
export type BusBridgeDTO = components['schemas']['BusBridge']

/** True only for the honest air-gap/unconfigured response from update-check. */
export function isUpdateCheckingUnavailable(err: unknown): boolean {
  return err instanceof ApiError && err.status === 501
}

/** Save a fetched support bundle using the browser's native download affordance. */
export function downloadSupportBundle(bundle: FetchedSupportBundle): void {
  downloadBlob(bundle.blob, bundle.filename)
}

// --- endpoints ---------------------------------------------------------------

// A tenant-resident write takes `request: TenantRequestOptions`: the tenant its
// caller captured when the action started, so a mutation paused offline and
// resumed after a tenant switch still lands where it was asked
// (scripts/check-tenant-bound-writes.sh). A write that takes no tenant is
// deployment-wide (a systemRoute) or carries its tenant in the body.
/** The edition summary the engine publishes (core/api EditionSummary). */
export type EditionSummaryDTO = components['schemas']['EditionSummary']

type MemberPage = JsonOf<paths['/v1/members']['get']['responses'][200]>
type InvitePage = JsonOf<paths['/v1/invites']['get']['responses'][200]>
type UserPage = JsonOf<paths['/v1/users/superadmins']['get']['responses'][200]>
type WorkspacePage = JsonOf<paths['/v1/workspaces']['get']['responses'][200]>
type AgentPage = JsonOf<paths['/v1/agents']['get']['responses'][200]>
type TokenPage = JsonOf<paths['/v1/tokens']['get']['responses'][200]>
type TOTPReset = JsonOf<
  paths['/v1/users/{id}/totp/reset']['post']['responses'][200]
>
type ConnectorCatalog = JsonOf<
  paths['/v1/console/connectors']['get']['responses'][200]
>
type SourceRoster = JsonOf<
  paths['/v1/console/sources']['get']['responses'][200]
>
type RoleMade = JsonOf<
  paths['/v1/m/governance/rbac/roles']['post']['responses'][201]
>
type RoleChanged = JsonOf<
  paths['/v1/m/governance/rbac/roles/{name}']['put']['responses'][200]
>
type RoleChange = JsonOf<
  paths['/v1/m/governance/rbac/roles/{name}']['put']['requestBody']
>
type PermGroupMade = JsonOf<
  paths['/v1/m/governance/rbac/permission-groups']['post']['responses'][201]
>
type PermGroupChanged = JsonOf<
  paths['/v1/m/governance/rbac/permission-groups/{name}']['put']['responses'][200]
>
type PermGroupChange = JsonOf<
  paths['/v1/m/governance/rbac/permission-groups/{name}']['put']['requestBody']
>

function memberPage(
  includeSecondFactors: boolean,
  scope?: { tenant?: string; signal?: AbortSignal; cursor?: string },
) {
  return http.get<MemberPage>('/v1/members', {
    tenant: scope?.tenant,
    signal: scope?.signal,
    query: {
      limit: EVIDENCE_PAGE,
      ...(scope?.cursor ? { cursor: scope.cursor } : {}),
      ...(includeSecondFactors ? { include_second_factors: true } : {}),
    },
  })
}

export const consoleApi = {
  // People: onboarding + invites.
  onboard: (input: OnboardInput, request: TenantRequestOptions) =>
    http.post<OnboardResponse>('/v1/onboard', input, request),
  listInvites: () =>
    http.get<InvitePage>('/v1/invites', {
      query: { limit: EVIDENCE_PAGE },
    }),
  revokeInvite: (id: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `/v1/invites/${encodeURIComponent(id)}`,
      undefined,
      request,
    ),
  /** Gives a pending invitation a new secret, so the old link stops working, and mails
   * it, or with delivery "link" hands it to this session once. */
  resendInvite: (
    id: string,
    delivery: 'link' | undefined,
    request: TenantRequestOptions,
  ) =>
    http.post<InviteHandle>(
      `/v1/invites/${encodeURIComponent(id)}/resend`,
      undefined,
      delivery ? { ...request, query: { delivery } } : request,
    ),
  listMembers: (includeSecondFactors = false, cursor?: string) =>
    memberPage(includeSecondFactors, cursor ? { cursor } : undefined),
  async memberRoster(tenant: string, signal: AbortSignal): Promise<MemberPage> {
    const members = new Map<string, RosterMemberDTO>()
    const seen = new Set<string>()
    let cursor: string | undefined
    for (;;) {
      signal.throwIfAborted()
      const page = await memberPage(false, { tenant, signal, cursor })
      signal.throwIfAborted()
      for (const member of page.items) members.set(member.user_id, member)
      if (page.has_more === false)
        return { items: [...members.values()], has_more: false }
      if (!page.cursor || seen.has(page.cursor)) {
        throw new ApiError(
          200,
          'invalid_response',
          'The member list did not return a new cursor.',
        )
      }
      seen.add(page.cursor)
      cursor = page.cursor
    }
  },
  /** reset a member's TOTP second factor — the lost-device path. The
   * factor and its recovery codes are deleted; the account enroles again at
   * next login (the policy's enrolment gate, never a lockout). */
  resetMemberTOTP: (userId: string, request: TenantRequestOptions) =>
    http.post<TOTPReset>(
      `/v1/users/${encodeURIComponent(userId)}/totp/reset`,
      {},
      request,
    ),
  /** End every live sign-in of a member (user:write + step-up). */
  endMemberSessions: (
    userId: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.delete<void>(
      `/v1/users/${encodeURIComponent(userId)}/sessions`,
      undefined,
      request,
    ),
  /** Reset a member's forgotten password to a temporary one, which the person replaces at
   * the next sign-in; every session of the account ends (user:write + step-up). */
  resetMemberPassword: (
    userId: string,
    password: string,
    request: TenantRequestOptions,
  ) =>
    http.post<void>(
      `/v1/members/${encodeURIComponent(userId)}/password`,
      { password },
      request,
    ),
  /** Remove a member from the organization (a scoped offboard; the account and
   * its other organizations stay). Every edition serves it. */
  removeMember: (userId: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `/v1/members/${encodeURIComponent(userId)}`,
      undefined,
      request,
    ),
  /** What to replace now that a person has left (dev): the secrets their sessions were
   * given and the vault items they could read. 404 when no removal or suspension kept it. */
  memberToReplace: (
    userId: string,
    request: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) =>
    http.get<MemberToReplaceDTO>(
      `/v1/members/${encodeURIComponent(userId)}/to-replace`,
      { tenant: request.tenant, signal: request.signal },
    ),
  /** Change a member's role (membership:write; the engine refuses a role above the
   * caller's). */
  changeMemberRole: (input: MemberRoleInput, request: TenantRequestOptions) =>
    http.post<MembershipRef>('/v1/memberships', input, request),
  /** Business: suspend a member (sessions and tokens stop at once; membership, role and
   * groups stay) or give the access back. */
  setMemberSuspended: (
    userId: string,
    suspended: boolean,
    request: TenantRequestOptions,
  ) =>
    http.post<void>(
      `/v1/members/${encodeURIComponent(userId)}/${suspended ? 'suspend' : 'reactivate'}`,
      undefined,
      request,
    ),

  // Internal-superadmin lifecycle (global, superadmin-gated; writes need an
  // AAL3 step-up). List the superadmin accounts (with active/inactive status) and
  // enable/disable one. Non-destructive: disabling marks the account inactive and
  // revokes its credentials; the backend is deny-closed against disabling the last
  // ACTIVE superadmin (`last_superadmin`, 409).
  listSuperadmins: () =>
    http.get<UserPage>('/v1/users/superadmins', {
      query: { limit: EVIDENCE_PAGE },
    }),
  setSuperadminActive: (id: string, active: boolean) =>
    active
      ? http.post<OnboardedUser>(`/v1/users/${encodeURIComponent(id)}/enable`)
      : http.post<OnboardedUser>(`/v1/users/${encodeURIComponent(id)}/disable`),

  // Scopes: workspaces + agent-groups.
  listWorkspaces: (opts?: { limit?: number }) =>
    http.get<WorkspacePage>('/v1/workspaces', {
      query: { ...opts, limit: opts?.limit ?? EVIDENCE_PAGE },
    }),
  /** ONE workspace, ASKED BY its ID. ⛔ The name says `ByID` and not a bare `get`
   *  because the route is `GET /v1/workspaces/{id}` and the handler does
   *  `Workspaces().Get(ctx, id)`: **there is no slug resolution anywhere**. An earlier
   *  comment said «accepts id or slug» and it was an unverified claim —
   *  passing it a slug returns 404, not the workspace. It exists because looking for the id inside
   *  `listWorkspaces()` —which serves ONE page— returned `undefined` as soon as the
   *  workspace did not fit, and the caller fell back to the raw id as a filter: the next
   *  query matched nothing and the screen claimed «there are no connectors». */
  getWorkspaceByID: (id: string, opts?: { signal?: AbortSignal }) =>
    http.get<WorkspaceDTO>(`/v1/workspaces/${encodeURIComponent(id)}`, opts),
  createWorkspace: (
    input: { name: string; slug: string },
    request: TenantRequestOptions,
  ) => http.post<WorkspaceDTO>('/v1/workspaces', input, request),
  updateWorkspace: (
    id: string,
    input: { name?: string; status?: string },
    request: TenantRequestOptions,
  ) =>
    http.patch<WorkspaceDTO>(
      `/v1/workspaces/${encodeURIComponent(id)}`,
      input,
      request,
    ),

  // SSO/IdP managed config, superadmin-gated. `scope` = a tenant id targets that
  // tenant's IdP (the per-tenant surface U6); omitted = the deployment-wide
  // global config. `alias` selects one IdP within the scope (U4); omitted /
  // Sealed secret store: global superadmin or explicit tenant MCP scope. Values are never
  // returned; PUT is used for both create and rotate (rotate = set a new value).
  listSecrets: (
    scope?: 'tenant',
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) =>
    http.get<SecretsListDTO>('/v1/console/secrets', {
      ...opts,
      query: scope ? { scope } : undefined,
    }),
  putSecret: (
    input: SecretInput,
    scope: 'tenant' | undefined,
    request: TenantRequestOptions & Omit<RequestOptions, 'method' | 'body'>,
  ) =>
    http.put<SecretDTO>('/v1/console/secrets', input, {
      ...request,
      query: scope ? { scope } : undefined,
    }),
  deleteSecret: (
    name: string,
    scope: 'tenant' | undefined,
    request: TenantRequestOptions & Omit<RequestOptions, 'method' | 'body'>,
  ) =>
    http.delete<void>(
      '/v1/console/secrets',
      { name },
      { ...request, query: scope ? { scope } : undefined },
    ),

  // Connector onboarding (global, superadmin-gated). The catalog feeds the
  // descriptor-driven form; putConnector seals inline credentials + applies live.
  listConnectors: () => http.get<ConnectorCatalog>('/v1/console/connectors'),
  // The signal exists for the session plane's bind dialog, which reads the roster
  // in an explicit cycle it can abort when the operator's authority changes.
  listSources: (opts?: { signal?: AbortSignal }) =>
    http.get<SourceRoster>('/v1/console/sources', {
      signal: opts?.signal,
    }),
  putConnector: (
    input: ConnectorOnboardInput,
    opts?: Pick<RequestOptions, 'signal' | 'dispatchGuard' | 'sessionEffects'>,
  ) =>
    http.put<SourceApplyResult>(
      '/v1/console/connectors',
      input,
      opts && {
        signal: opts.signal,
        dispatchGuard: opts.dispatchGuard,
        sessionEffects: opts.sessionEffects,
      },
    ),
  testConnector: (input: ConnectorOnboardInput) =>
    http.post<ConnectorTestAnswer>('/v1/console/connectors/test', input),
  deleteConnector: (name: string) =>
    http.delete<SourceApplyResult>('/v1/console/connectors', { name }),
  // Reconcile the LIVE source roster against the durable store (and best-effort
  // re-resolve the license). Disruptive: removed/rotated sources are torn down live.
  reloadRuntime: () =>
    http.post<SourceReloadReport>('/v1/console/runtime/reload', {}),

  // Roles & delegation (scoped administration).
  rbacCatalog: () => http.get<RBACCatalogDTO>(`${RBAC}/catalog`),
  delegationAuthority: (workspaceId?: string | null) =>
    http.get<DelegationAuthorityDTO>(
      `${RBAC}/delegation-authority`,
      workspaceId ? { query: { workspace_id: workspaceId } } : undefined,
    ),

  listRoles: () =>
    http.get<RolePage>(`${RBAC}/roles`, {
      query: { limit: EVIDENCE_PAGE },
    }),
  createRole: (input: CustomRoleInput, request: TenantRequestOptions) =>
    http.post<RoleMade>(`${RBAC}/roles`, input, request),
  updateRole: (
    name: string,
    input: RoleChange,
    request: TenantRequestOptions,
  ) =>
    http.put<RoleChanged>(
      `${RBAC}/roles/${encodeURIComponent(name)}`,
      input,
      request,
    ),
  deleteRole: (name: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `${RBAC}/roles/${encodeURIComponent(name)}`,
      undefined,
      request,
    ),

  listPermGroups: () =>
    http.get<PermGroupPage>(`${RBAC}/permission-groups`, {
      query: { limit: EVIDENCE_PAGE },
    }),
  createPermGroup: (input: PermGroupInput, request: TenantRequestOptions) =>
    http.post<PermGroupMade>(`${RBAC}/permission-groups`, input, request),
  updatePermGroup: (
    name: string,
    input: PermGroupChange,
    request: TenantRequestOptions,
  ) =>
    http.put<PermGroupChanged>(
      `${RBAC}/permission-groups/${encodeURIComponent(name)}`,
      input,
      request,
    ),
  deletePermGroup: (name: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `${RBAC}/permission-groups/${encodeURIComponent(name)}`,
      undefined,
      request,
    ),

  listGrants: (workspaceId?: string | null, cursor?: string) =>
    http.get<GrantPage>(`${RBAC}/grants`, {
      query: {
        limit: EVIDENCE_PAGE,
        ...(workspaceId ? { workspace_id: workspaceId } : {}),
        ...(cursor ? { cursor } : {}),
      },
    }),
  revokeGrant: (id: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `${RBAC}/grants/${encodeURIComponent(id)}`,
      undefined,
      request,
    ),

  // Live edition / license (global, superadmin-gated; writes need an AAL3
  // step-up). getLicense reads the live status + seat usage; installLicense verifies,
  // persists and hot-applies (acknowledge confirms a seat downgrade); uninstallLicense
  // removes it and reverts to community.
  getLicense: () => http.get<LicenseStatusDTO>('/v1/console/license'),
  // B5 step 8: which modules placed above the running edition run on this node,
  // by the edition each needs. It changes nothing.
  getEditionSummary: () =>
    http.get<EditionSummaryDTO>('/v1/console/edition/summary'),
  installLicense: (input: { license: string; acknowledge?: boolean }) =>
    http.post<LicenseStatusDTO>('/v1/console/license', input),
  activateLicenseKey: (input: { key: string; transfer?: boolean }) =>
    http.post<LicenseKeyActivationResultDTO>(
      '/v1/console/license/activate',
      input,
    ),
  uninstallLicense: (acknowledge: boolean) =>
    http.delete<LicenseStatusDTO>('/v1/console/license', undefined, {
      query: acknowledge ? { acknowledge: true } : undefined,
    }),

  // Enterprise activation (global, superadmin-gated; apply needs an AAL3
  // step-up). getActivation reads per-add-on state; previewActivation returns the
  // enable diff (no writes); applyActivation enables/disables a preset or promotes
  // a staged add-on. Enterprise-only — 501 in the community build.
  getActivation: () => http.get<ActivationStatusDTO>('/v1/console/activation'),
  previewActivation: (selection: ActivationSelection) =>
    http.post<ActivationPlanDTO>('/v1/console/activation/preview', selection),
  applyActivation: (
    input: ActivationApplyInput,
    options?: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<ActivationStatusDTO>(
      '/v1/console/activation/apply',
      input,
      options,
    ),

  // Agent-axis picker: read-only roster for binding authoring.
  listAgents: (
    params:
      | {
          tenant?: string
          workspace_id?: string
          limit?: number
          cursor?: string
        }
      | undefined,
    options: TenantRequestOptions,
  ) =>
    http.get<AgentPage>('/v1/agents', {
      ...options,
      query: { ...params, limit: params?.limit ?? EVIDENCE_PAGE },
    }),
  getAgent: (id: string) =>
    http.get<AgentDTO>(`/v1/agents/${encodeURIComponent(id)}`),
  createAgent: (
    input: AgentInput,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<AgentDTO>('/v1/agents', input, request),
  updateAgent: (id: string, input: AgentInput, request: TenantRequestOptions) =>
    http.patch<AgentDTO>(
      `/v1/agents/${encodeURIComponent(id)}`,
      input,
      request,
    ),
  deleteAgent: (id: string, request: TenantRequestOptions) =>
    http.delete<void>(
      `/v1/agents/${encodeURIComponent(id)}`,
      undefined,
      request,
    ),

  //AuthZEN search (reverse queries) + access-review export.
  searchSubjects: (
    input: AuthZenSearchRequest,
    request: TenantRequestOptions,
  ) =>
    http.post<AuthZenSearchResponse>(
      '/access/v1/search/subject',
      input,
      request,
    ),
  searchResources: (
    input: AuthZenSearchRequest,
    request: TenantRequestOptions,
  ) =>
    http.post<AuthZenSearchResponse>(
      '/access/v1/search/resource',
      input,
      request,
    ),
  effectiveRights: (input: EffectiveRightsRequest) =>
    http.get<EffectiveRightsResponse>('/v1/auth/effective-rights', {
      query: { ...input },
    }),

  //API token management (programmatic credentials).
  /** ⛔ THE BODY DISCARDED EVERYTHING EXCEPT `include_revoked`, so adding `limit?` to the TYPE would not have been
   *  enough: the ceiling would have stayed in the signature without ever reaching the URL. It is the same
   *  trap as the key that says one thing while the call sends another, but inside the client. */
  listTokens: (params?: { include_revoked?: boolean; limit?: number }) =>
    http.get<TokenPage>('/v1/tokens', {
      query: {
        limit: EVIDENCE_PAGE,
        ...(params?.include_revoked ? { include_revoked: 'true' } : {}),
        ...(params?.limit ? { limit: params.limit } : {}),
      },
    }),
  issueToken: (input: IssueTokenInput) =>
    http.post<IssueTokenResult>('/v1/tokens', input),
  revokeToken: (id: string) =>
    http.delete<void>(`/v1/tokens/${encodeURIComponent(id)}`),
  rotateToken: (id: string) =>
    http.post<RotateTokenResult>(`/v1/tokens/${encodeURIComponent(id)}/rotate`),

  //operational console (setup wizard + health dashboard).
  setupStatus: () => http.get<SetupStatusDTO>('/v1/console/setup-status'),
  healthSummary: () => http.get<HealthSummaryDTO>('/v1/console/health-summary'),
  keyCustody: () => http.get<KeyCustodyDTO>('/v1/console/keys'),
  effectiveConfig: () =>
    http.get<EffectiveConfigDTO>('/v1/console/config/effective'),
  busSnapshot: () => http.get<BusSnapshotDTO>('/v1/console/bus'),
  updateCheck: () => http.post<UpdateStatusDTO>('/v1/console/update-check'),
  supportBundle: () => fetchSupportBundle(),
}

// --- query keys (tenant-scoped where the data is tenant-resident) ------------

export const consoleKeys = {
  invites: (t: string | null) => ['console', t, 'invites'] as const,
  members: (t: string | null) => ['console', t, 'members'] as const,
  memberRoster: (t: string | null, epoch: number, workspace: string | null) =>
    ['console', t, 'members', 'complete', epoch, workspace] as const,
  memberToReplace: (t: string | null, userId: string) =>
    ['console', t, 'members', userId, 'to-replace'] as const,
  // Superadmins are GLOBAL principals (not tenant-scoped), so the key carries no tenant.
  superadmins: () => ['console', 'superadmins'] as const,
  workspace: (t: string | null, ref: string) =>
    ['console', t, 'workspace', ref] as const,
  workspaces: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'workspaces'] as const)
      : (['console', t, 'workspaces', params] as const),
  agentGroups: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'agentGroups'] as const)
      : (['console', t, 'agentGroups', params] as const),
  agentGroupMembers: (t: string | null, groupId: string) =>
    ['console', t, 'agentGroups', groupId, 'members'] as const,
  // SSO config: the deployment-wide global config, or a specific tenant's IdP
  // (U6) — the scope keys the cache so switching scope refetches; the alias
  // (U4) keys the specific IdP within the scope.
  sso: (scope?: string, alias?: string) =>
    ['console', 'sso', scope ?? 'global', alias ?? 'default'] as const,
  // The list of IdPs configured under a scope (U4).
  ssoIdps: (scope?: string) =>
    ['console', 'sso-idps', scope ?? 'global'] as const,
  // The sealed secret store is deployment-global, not tenant-scoped.
  secrets: () => ['console', 'secrets'] as const,
  // A tenant's own secrets (scope=tenant): the tenant is part of the key, so one
  // tenant's list is never served under another's.
  tenantSecrets: (tenant: string | null) =>
    ['console', 'secrets', 'tenant', tenant] as const,
  // Connector onboarding: catalog + configured sources, deployment-global.
  connectors: () => ['console', 'connectors'] as const,
  sources: () => ['console', 'sources'] as const,
  //workspace connector scoping (tenant-resident).
  connectorAssignments: (t: string | null) =>
    ['console', t, 'connectorAssignments'] as const,
  workspaceConnectors: (t: string | null) =>
    ['console', t, 'workspaceConnectors'] as const,
  //source-scope bindings/resources/posture (tenant-resident).
  resources: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'sourcescope', 'resources'] as const)
      : (['console', t, 'sourcescope', 'resources', params] as const),
  bindings: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'sourcescope', 'bindings'] as const)
      : (['console', t, 'sourcescope', 'bindings', params] as const),
  sourceScopeResolve: (
    t: string | null,
    params: {
      source_type: string
      source_ref: string
      actor_kind: string
      actor_ref: string
    },
  ) => ['console', t, 'sourcescope', 'resolve', params] as const,
  binding: (t: string | null, id: string) =>
    ['console', t, 'sourcescope', 'binding', id] as const,
  guardPostures: (t: string | null) =>
    ['console', t, 'sourcescope', 'guardPostures'] as const,
  assignments: (t: string | null) =>
    ['console', t, 'sourcescope', 'assignments'] as const,
  postureRequests: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'sourcescope', 'postureRequests'] as const)
      : (['console', t, 'sourcescope', 'postureRequests', params] as const),
  postureRequest: (t: string | null, id: string) =>
    ['console', t, 'sourcescope', 'postureRequest', id] as const,
  agents: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'agents'] as const)
      : (['console', t, 'agents', params] as const),
  agent: (t: string | null, id: string) =>
    ['console', t, 'agents', id] as const,
  // Roles & delegation (tenant-resident; the catalog is global enum data).
  rbacCatalog: () => ['console', 'rbac', 'catalog'] as const,
  delegationAuthority: (t: string | null) =>
    ['console', t, 'delegationAuthority'] as const,
  roles: (t: string | null) => ['console', t, 'roles'] as const,
  permGroups: (t: string | null) => ['console', t, 'permGroups'] as const,
  grants: (t: string | null) => ['console', t, 'grants'] as const,
  // The edition/license is deployment-global, not tenant-scoped.
  license: () => ['console', 'license'] as const,
  editionSummary: () => ['console', 'edition-summary'] as const,
  //enterprise activation is deployment-global.
  activation: () => ['console', 'activation'] as const,
  // S256: provisioned groups (tenant-resident).
  groups: (t: string | null) => ['console', t, 'groups'] as const,
  //model-groups + model-access (tenant-resident).
  modelGroups: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'modelGroups'] as const)
      : (['console', t, 'modelGroups', params] as const),
  modelAccess: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'modelAccess'] as const)
      : (['console', t, 'modelAccess', params] as const),
  //API tokens (tenant-scoped for bound tokens; global for superadmin).
  tokens: (t: string | null, params?: unknown) =>
    params === undefined
      ? (['console', t, 'tokens'] as const)
      : (['console', t, 'tokens', params] as const),
  //operational endpoints (deployment-global).
  setupStatus: () => ['console', 'setupStatus'] as const,
  healthSummary: () => ['console', 'healthSummary'] as const,
  keyCustody: () => ['console', 'keyCustody'] as const,
  effectiveConfig: () => ['console', 'effectiveConfig'] as const,
  busSnapshot: () => ['console', 'busSnapshot'] as const,
}
