// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The OPERATE entities adds to module II. They live in the SAME "sessions"
// namespace as the observe overlay (chose to extend module II), so their
// dotted Kind keeps the namespace hyphen-free and SQL-safe.
const (
	// runKind is one operated Claude Code session (mutable lifecycle row).
	runKind model.Kind = "sessions.run"
	// runEventKind is one immutable lifecycle-ledger event (per-session,
	// queryable, anchored in PayloadHash via the core audit chain).
	runEventKind model.Kind = "sessions.run_event"
)

// Physical tables (namespace_snake, ≤40 chars).
const (
	runTable      = "sessions_run"
	runEventTable = "sessions_run_event"
)

// sessions.run columns. NO column holds a secret, an env value, a prompt, a
// transcript, or process arguments (minimal-data, docs/SECURITY-HARDENING.md). The inference
// token is injected in-memory and discarded; only its non-sensitive id lands.
const (
	colRunQueuedUserID            = "queued_user_id"
	colRunQueuedCredentialID      = "queued_credential_id"
	colRunQueuedCredentialKind    = "queued_credential_kind"
	colRunQueuedCredentialVersion = "queued_credential_version"
	colRunQueuedCredentialSeal    = "queued_credential_seal"
	colRunQueuedActor             = "queued_actor"
	colRunQueuedActorKind         = "queued_actor_kind"
	// The launcher's credential, kept on every run so the engine's own resume can
	// revalidate that exact login after a restart (runtime_engine_stop_resume.go). Unlike the
	// queued_* columns, which end with the approval wait, these stay for the life of the run.
	colRunResumeCredentialID      = "resume_credential_id"
	colRunResumeCredentialKind    = "resume_credential_kind"
	colRunResumeCredentialVersion = "resume_credential_version"
	colRunResumeCredentialSeal    = "resume_credential_seal"
	colRunEnvAllow                = "env_allow_names"
	colRunSecretEnv               = "secret_env_names"
	colRunGitRead                 = "git_read"
	colRunCredentials             = "credential_names"
	colRunRegistrySecrets         = "registry_secret_names"
	colRunStandardsRefs           = "standards_refs"
	colRunQueuedIntent            = "queued_intent"
	colRunRef                     = "run_ref"
	colRunPeers                   = "peers"
	colRunPeersRule               = "peers_rule"
	colRunName                    = "name"
	colRunTitle                   = "title"
	colRunArchivedAt              = "archived_at"
	colTransport                  = "transport"
	colPermissionMode             = "permission_mode"
	colEffort                     = "effort"
	colRunFastMode                = "fast_mode"
	colRunServiceTier             = "service_tier"
	colRunCostCap                 = "cost_cap_micro_usd"
	colRunDeadline                = "run_deadline_at"
	colRunModelRef                = "model_ref"
	colWorkspaceRef               = "workspace_ref"
	colRunOn                      = "run_on"
	// colRunWorkspacePath is the EFFECTIVE working directory this run's child was
	// started in: the canonical root of the registered workspace it named, or the
	// directory of its own this plane created under the data directory when it
	// named none (runtime_workspace_dir.go). It is a path and never a secret, and
	// it is what makes "where did this session run" answerable instead of
	// inferable: on 2026-09-18 that question could only be answered by reading the
	// child's own init frame. Nullable: a run that predates the column reads as
	// "not recorded", which is honest, and is never assigned today's directory
	// after the fact.
	colRunWorkspacePath = "workspace_path"
	// colRunWorkspaceDirOwned is the OWNERSHIP fact the release purge acts on: did
	// THIS module create the directory named by colRunWorkspacePath, for THIS run?
	//
	// ⛔ IT IS NOT DERIVABLE FROM THE PATH, and that is the whole reason it exists.
	// The same column carries the canonical root of a REGISTERED workspace, and an
	// operator may register one that sits directly under this node's own session
	// root — at which point every string predicate the purge can make on the path
	// alone ("its parent is my root") says "mine" about the operator's project.
	//
	// ⛔ AND IT IS A COLUMN RATHER THAN A MARKER INSIDE THE DIRECTORY, deliberately.
	// A marker file would live where the session's own child process has write
	// access, and the directory this guard must never remove IS one the child can
	// write to — so a marker is forgeable by exactly the thing being guarded
	// against. This column is written by this module alone, on a row no session
	// reaches, and it survives a restart because the run table is durable.
	//
	// Nullable, and read DENY-CLOSED: absent or false means "not proven mine", and
	// an unproven directory is never removed. A row that predates the column
	// therefore leaks its directory rather than risking someone else's.
	colRunWorkspaceDirOwned = "workspace_dir_owned"
	colTemplateID           = "template_id"       // the workspace template whose terms govern this run
	colTemplateVersion      = "template_version"  // the REVISION of it this run was launched from
	colTemplateCeiling      = "max_duration_secs" // the session-duration ceiling this run was launched under
	colIsolation            = "isolation"
	colState                = "state"
	colClaudeSessionID      = "claude_session_id"
	colPID                  = "pid"
	colRunProcessIdentity   = "process_identity"
	colCredentialID         = "credential_id"
	colExitCode             = "exit_code"
	colReason               = "reason"
	colLastEventSeq         = "last_event_seq"
	colStartedAt            = "started_at"
	colLastActivityAt       = "last_activity_at"
	colStoppedAt            = "stopped_at"

	// colRunWorktreeBranch is the branch of the git worktree this module made for the
	// run (runtime_worktree.go), and its presence is the proof that the directory in
	// colRunWorkspacePath is that worktree. Like colRunWorkspaceDirOwned it is a column
	// and not a marker in the folder, because the child can write the folder.
	// Nullable: a run that asked for no worktree, or predates the column, has none,
	// and resume and release leave its directory alone.
	colRunWorktreeBranch = "worktree_branch"

	// colRunSetupPending says the run is a new worktree whose approved setup command has
	// not yet been settled: it is set when the run is made (false when this start skipped
	// setup) and cleared when the setup finishes or the session's first process starts,
	// whichever is first. A start of such a run, whether a create, an approved queued
	// start or a resume after a failed first start, runs the setup (runtime_worktree_setup.go).
	// Nullable: a run that predates the column has none; resume derives it from an empty
	// started_at instead, because legacy no_setup was not recorded.
	colRunSetupPending = "worktree_setup_pending"

	// colRunSetupCleanupFailed records that the setup guard exited without proving
	// its detached descendants were gone. Resume is then refused: a new setup must
	// never start beside a process whose custody was lost. Nullable for legacy rows.
	colRunSetupCleanupFailed = "worktree_setup_cleanup_failed"

	// colRunHandoffOf is the run_ref of the session this one was handed off from
	// (session_handoff.go): a reference, never content. Nullable: a run that was not
	// started by a handoff, or predates the column, names none.
	colRunHandoffOf = "handoff_of"

	// colRunEgressGrants is the JSON array of the destinations a person approved for
	// this run after its proxy refused them (egress_grant.go), each "scheme://host:port".
	// They live and die with the run and join the policy of its next launch. Nullable:
	// a run with no grant, or one that predates the column, has none.
	colRunEgressGrants = "egress_grants"

	// colRunSourceURL is the page of the GitHub issue or pull request the session was
	// started from (session_source_item.go): a link kept on the session, never the
	// item's text. Nullable: a session started any other way has none.
	colRunSourceURL = "source_url"

	// colRunScheduleRef and colRunScheduleName are the recurring session schedule that
	// started the session for its owner (schedule_worker.go), its id and its name at that
	// start. Nullable: a session a person started, or one that predates the columns, has none.
	colRunScheduleRef  = "started_by_schedule_ref"
	colRunScheduleName = "started_by_schedule_name"

	// Governance facts: the non-sensitive launch-decision posture persisted
	// on the run so the portal renders the per-session governance panel without the
	// secrets that decided it. References and flags only — never a token, env value,
	// prompt or transcript (minimal-data, docs/SECURITY-HARDENING.md). The column name "agent_ref"
	// matches the observe entity's column but lives on a different table; the Go const is
	// distinct (colAgentRef is the observe one).
	colRunAgentRef          = "agent_ref"           // the agent NHI dimension the kill-switch/budget scope on
	colPEPProvisioned       = "pep_provisioned"     // the managed PreToolUse PEP env was injected (tool-calls governed in line)
	colRecordIO             = "record_io"           // the bridged I/O is anchored as governed ledger evidence
	colApprovalRef          = "approval_ref"        // the HITL approval opened for a CRITICAL launch, or for one another session starts outside its folder (empty otherwise)
	colCritical             = "critical"            // a privileged launch (drove the HITL + mandatory recording floor)
	colRunResumeApprovalRef = "resume_approval_ref" // the HITL launch approval opened when a resume waited on human approval
	colRunPendingSwitch     = "pending_switch"      // JSON descriptor of a Tier-2 mid-session switch awaiting resume approval (references only, no secrets or accounts)

	// SG-02-b admission stamp: the claim under which this run was last launched. A
	// reference and a counter, never a secret.
	colClaimHolder = "claim_holder"
	colClaimFence  = "claim_fence"
	colRunClaimSID = "claim_sid"
	// colRunLauncherUserID is the account that launched the run, written once when the row is
	// created and never changed by a resume (claim_holder is re-stamped by each resume). It is
	// the account behind a token launch too, which the actor string does not carry. Evidence,
	// not authority: the edition gate on steering reads it (edition_steering.go), and the engine's
	// resume names it beside the launch credential, whose own owner must be that account
	// (runtime_engine_stop_resume.go), so it adds no authority.
	colRunLauncherUserID = "launcher_user_id"

	// P2/W2: the CORE workspace whose authority governs this run, resolved from
	// the run's own session identity at creation. It is the run's authorization
	// lineage, and it is deliberately NOT the free-text workspace_ref above —
	// that one is a launch input, this one is a resolved authority fact.
	//
	// ⛔ ITS UNSET MEANING IS THE OPPOSITE OF sessions.identity's, ON PURPOSE.
	// The identity descriptor declares WorkspaceUnsetMeansDefault, so an identity
	// minted before that column existed reads as the tenant default. A run does
	// not get that reading: the producer always writes an EXPLICIT id, including
	// the default workspace's own id, so NULL here means "no lawful lineage was
	// established" and a confined reader must see nothing at all. Copying the
	// neighboring table's spelling would silently turn every unresolved legacy
	// run into a run the default workspace owns.
	colRunAuthzWorkspaceID = "authz_workspace_id"

	// G/K3 dual runtime credentials. The bearer values never enter this table:
	// only the two revocation handles, their expiries, and the exact server-owned
	// binding needed to revoke them after a restart are durable.
	colCommunicationWorkspaceID  = "communication_workspace_id"
	colWorkCredentialID          = "work_credential_id"
	colWorkCredentialExpiresAt   = "work_credential_expires_at"
	colCommunicationCredentialID = "communication_credential_id"
	colCommunicationExpiresAt    = "communication_credential_expires_at"
	colRuntimeLaunchID           = "runtime_launch_id"

	// K2 work-kernel binding. These four columns are one nullable stamp: legacy
	// runs have all four NULL, while a work-launched run records the exact
	// WorkItem generation and lease authority under which it was dispatched.
	// The Go names are run-specific because workitem_schema.go already owns the
	// entity-level work_item_id and owner_epoch constants.
	colRunWorkItemID      = "work_item_id"
	colRunWorkLeaseFence  = "work_lease_fence"
	colRunWorkDispatchKey = "work_dispatch_key"
	colRunWorkOwnerEpoch  = "work_owner_epoch"
	// colRunWorkLaunchSpecHash binds an idempotent K4 dispatch reservation to
	// the complete semantic launch request. The dispatch key deliberately names
	// the WorkItem generation, not every runtime choice; this digest is what
	// makes reusing the same key with a different profile a conflict.
	colRunWorkLaunchSpecHash = "work_launch_spec_hash"

	// B1 provider-profile snapshot. The profile a run was launched under and the
	// NON-SECRET home snapshot resolved server-side BEFORE the spawn. All five are
	// one nullable stamp: a legacy run has them all NULL and is never assigned the
	// current HOME after the fact. The paths are persisted so a resume can prove
	// it continues on the SAME location (rename of the profile is fine, a moved
	// home is not); they are exposed only on the authorized configuration read,
	// never in the run list/detail DTOs. A snapshot, never a credential value.
	colRunProfileID         = "provider_profile_id"
	colRunProfileDriver     = "provider_driver"
	colRunProfileEnvRef     = "provider_environment_ref"
	colRunProfileConfigHome = "provider_config_home"
	colRunProfileUserHome   = "provider_user_home"
	// colRunProfileOwnerRef is the person whose own login the run was launched (or moved)
	// on: the profile's owner at that moment, NULL for a login nobody owned. The owned-login
	// rule reads it (runLoginOwner), so a profile row that later loses its owner or is gone
	// does not hand the live session, which still holds that person's vendor login, to
	// anyone else (B1 6.3).
	colRunProfileOwnerRef = "provider_profile_owner_ref"
	colRunSkillsSelection = "skills_selection"
	// The AUTHORIZED authentication source this run was launched under, and the
	// readiness the provider itself reported. Two different things: the first is a
	// decision somebody made before the launch (and it travels in the K4 dispatch
	// digest), the second is an observation the child answered afterwards. Neither
	// is a credential, and neither is derived from a home path. Both NULL on a
	// legacy run and on a profile that names no source.
	colRunProviderAuthSource = "provider_auth_source"
	colRunProviderAuthState  = "provider_auth_state"
	// colRunProviderRecordRef (v26.10) is the PROVIDER RECORD this run's credential
	// was resolved from. It is a reference and never a value, it is written with
	// the rest of the snapshot BEFORE the spawn, and it is what makes "which
	// credential authorized this session" answerable after a rotation, a rebinding
	// or a revocation. NULL on a legacy run and on a profile that names none.
	colRunProviderRecordRef = "provider_record_ref"
	// colRunLiveRef (B2) is the id of the plane's MANAGED live row for this run,
	// written by the bridge in the transaction that proved the run owns its
	// announced provider id (runtime_profile.go). It is the run→row half of the
	// join whose row→run half is sessions_live.run_ref; both are persisted facts,
	// never a lookup by bare external id. NULL for a legacy run and for a profiled
	// run whose id was never captured.
	colRunLiveRef = "live_ref"
	// colRunCoreSessionID is the core Session the run's current launch attempt opened
	// in the transaction that stamped its launch id (runtime_core_session.go), the row
	// the session cockpit lists. NULL before a first launch and on a historical run.
	colRunCoreSessionID = "core_session_id"

	// The metering of the governed turns this run has taken, credited from the
	// official CLI's own result frames (runtime_usage.go). Counts and money, never
	// a prompt or a completion: a token count is not content (docs/SECURITY-HARDENING.md).
	//
	// All four are NULLABLE and that is load-bearing, not expand-contract hygiene:
	// NULL means the driver reported NO usage, which is UNKNOWN. Zero would be a
	// claim that the turn was free, and what was measured on 2026-09-18 was the
	// opposite defect — a turn whose cost was on the wire and nowhere else.
	colRunInputTokens   = "input_tokens"
	colRunOutputTokens  = "output_tokens"
	colRunCostMicroUSD  = "cost_micro_usd"
	colRunUsageModelRef = "usage_model_ref"
	// Native result-frame window metadata only. NULL on older sessions means
	// unknown; reconcileColumns adds this nullable field without a backfill.
	colRunContextWindows = "context_windows"
	colRunUsageCredited  = "usage_credited"

	// colRunUsageLimit is the usage or rate limit the TOOL ended a turn with
	// (runtime_limit.go): kind, reset time and the account that hit it. NULL means
	// the last turn did not end on a limit; a later successful turn writes NULL again.
	colRunUsageLimit = "usage_limit"

	// colRunTurnFailed says the last turn ended on a provider error that is not a limit
	// (runtime_limit.go): the process lives on, so the run state cannot say it. NULL
	// means it did not; a later successful turn writes NULL again.
	colRunTurnFailed = "turn_failed"

	// colRunToolMode is the session's mode as the TOOL last reported it
	// (runtime_tool_mode.go): Claude Code's permission mode, Codex's approval
	// policy and sandbox. It is not colPermissionMode, which is what the launch
	// asked for. NULL means the tool has not said.
	colRunToolMode = "tool_mode"

	// A nullable proof: false means this engine has never attempted Codex input.
	// Old rows remain NULL; failure to record true must refuse input.
	colRunCodexInputAttempted = "codex_input_attempted"
)

// sessions.run_event columns (append-only ledger; per-session hash anchor).
const (
	colEvRunRef      = "run_ref"
	colEvSeq         = "seq"
	colEvAt          = "at"
	colEvEvent       = "event"
	colEvFromState   = "from_state"
	colEvToState     = "to_state"
	colEvDetail      = "detail"
	colEvActor       = "actor"
	colEvActorKind   = "actor_kind"
	colEvPayloadHash = "payload_hash"
	colEvAuditSeq    = "audit_seq"
	colEvWorkItemID  = "work_item_id"
	colEvWorkSID     = "work_holder_sid"
	colEvWorkFence   = "work_lease_fence"
	// P1: the runtime generation a terminal transition retired, and what was
	// actually observed about the process. Nullable, so every historical and
	// non-terminal event stays exactly as it was written.
	colEvRetiredLaunchID     = "retired_runtime_launch_id"
	colEvTerminalObservation = "terminal_observation"
)

// registerRuntimeSchema declares the two operate entities. The engine creates
// the tables, injects the base columns (id/tenant_id/created_at/updated_at/
// version) and attaches the tenant + append-only guards. Called from
// RegisterSchema (schema.go) alongside the observe entities.
func (m *Module) registerRuntimeSchema(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  runKind,
		Table: runTable,
		Fields: []model.FieldSpec{
			{Name: colRunRef, Kind: model.KindText, Principal: pdeclNoneRunRef},
			// Nullable expansion: historical runs have no peer authority.
			{Name: colRunPeers, Kind: model.KindText, Nullable: true, Principal: model.Nested([]string{}, model.ClassAuthority, model.Leaf("[]", pdeclNoneSID))},
			{Name: colRunPeersRule, Kind: model.KindText, Nullable: true, Principal: model.None("the closed same-template peer selection rule, not an identity: session_peers.go:21")},
			{Name: colRunQueuedUserID, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassAuthority)},
			{Name: colRunQueuedActor, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserRef, model.ClassAuthority)},
			{Name: colRunQueuedCredentialID, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeCredentialID, model.ClassAuthority)},
			{Name: colRunQueuedCredentialKind, Kind: model.KindText, Nullable: true, Principal: model.None("credential discriminator: user session or API token, no identity: runtime.go:1253")},
			{Name: colRunQueuedCredentialVersion, Kind: model.KindInt, Nullable: true},
			{Name: colRunQueuedCredentialSeal, Kind: model.KindText, Nullable: true, Principal: model.None("irreversible SHA-256 of a credential verifier; never bearer material or an identity: runtime.go:1253")},
			{Name: colRunQueuedActorKind, Kind: model.KindText, Nullable: true, Principal: model.None("actor kind of the queued launch, not a principal reference: runtime_approval_wait.go:57")},
			// Nullable for the expand-contract reason: an existing sessions_run gains them on the
			// next boot, and a run that predates them records no credential to resume with.
			{Name: colRunResumeCredentialID, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeCredentialID, model.ClassAuthority)},
			{Name: colRunResumeCredentialKind, Kind: model.KindText, Nullable: true, Principal: model.None("credential discriminator: user session or API token, no identity: runtime.go:3085, runtime_engine_stop_resume.go:188")},
			{Name: colRunResumeCredentialVersion, Kind: model.KindInt, Nullable: true},
			{Name: colRunResumeCredentialSeal, Kind: model.KindText, Nullable: true, Principal: model.None("irreversible SHA-256 of a credential verifier; never bearer material or an identity: runtime.go:3087, runtime_engine_stop_resume.go:189")},
			{Name: colRunEnvAllow, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of permitted environment variable names; never their values: runtime.go:1332-1333")},
			{Name: colRunSecretEnv, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of {env, secret} NAMES of the vault secrets a run is given, then of the bindings it keeps for a grant on its launcher, each with the granted secret's id, the HTTPS address it declares and, when the launch delivers nothing for it, a fixed reason code; never their values or the stand-ins a session holds: session_secret_values.go:93, session_secret_grants.go:215, session_secret_door.go:234, runtime.go:3735, runtime.go:2418")},
			{Name: colRunGitRead, Kind: model.KindText, Nullable: true, Principal: model.None("the approved repository binding id a run gets a GitHub read credential for; never the token: session_git_read.go:144-157, runtime_dto.go:173")},
			{Name: colRunCredentials, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of the NAMES of the managed credentials a run was given a way to use; never a secret or its location: session_credentials.go:235, runtime.go:1674, runtime_dto.go:203, session_move.go:177")},
			// Nullable for the expand-contract reason: an existing sessions_run gains it on the
			// next boot. A launch records "[]" when it opens none, so a row with no value
			// predates it and is unknown (usedRegistryTokens).
			{Name: colRunStandardsRefs, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of the ids of the session templates whose instructions a launch of the run was given as its department and group standards; template ids, never an account: department_standards.go:325, runtime.go:1647, runtime.go:3169")},
			{Name: colRunRegistrySecrets, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of {env, secret} NAMES of the vault secrets holding the package registry tokens a launch of the run used; never their values: provider_profile_packages.go:331, provider_profile_packages.go:345, runtime.go:2908, runtime.go:1673")},
			{Name: colRunQueuedIntent, Kind: model.KindText, Nullable: true, Principal: model.None("references-only launch question pinned to the original approval: runtime_approval_wait.go:53")},
			{Name: colRunName, Kind: model.KindText, Nullable: true, Principal: model.None("an operator-chosen run label, shown only: runtime_dto.go:119")},
			// A phrase cut from the first message (run_title.go), shown where the run has no name.
			// Nullable for the expand-contract reason: an existing sessions_run gains it on the next
			// boot (reconcileColumns) and a row that predates it has none.
			{Name: colRunTitle, Kind: model.KindText, Nullable: true, Principal: model.None("a display title cut from the first message the person sent: text the person typed, shown to readers of the session's output: run_title.go:176, run_title.go:254, run_title.go:207, run_title.go:226")},
			// When the session was archived (run_name_archive.go): the session's own
			// state, shared by everyone who reads it, not a person's mark. Nullable for
			// the expand-contract reason: an existing sessions_run gains it on the next
			// boot (reconcileColumns) and a row that predates it is not archived.
			{Name: colRunArchivedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colTransport, Kind: model.KindText, Principal: model.None("a run transport, a closed set: runtime_ports.go:39-49, runtime_dto.go:120")},
			{Name: colPermissionMode, Kind: model.KindText, Principal: pdeclNonePermissionMode},
			{Name: colEffort, Kind: model.KindText, Nullable: true, Principal: model.None("an effort level, a closed set: runtime_ports.go:98-100, runtime_dto.go:122")},
			{Name: colRunModelRef, Kind: model.KindText, Nullable: true, Principal: model.None("a model id the launch passes to the child, shown only: runtime_dto.go:123")},
			{Name: colRunFastMode, Kind: model.KindBool, Nullable: true},
			{Name: colRunCostCap, Kind: model.KindInt, Nullable: true},
			{Name: colRunDeadline, Kind: model.KindTimestamp, Nullable: true},
			{Name: colRunServiceTier, Kind: model.KindText, Nullable: true, Principal: model.None("a provider service tier passed to the owned tool, not an identity: driver_codex.go:349")},
			{Name: colWorkspaceRef, Kind: model.KindText, Nullable: true, Principal: model.None("the id of a registered host workspace, never an account: workspace.go:82, runtime_dto.go:124")},
			{Name: colRunOn, Kind: model.KindText, Nullable: true, Principal: model.None("the enrolled remote node selected for this run, never an account: one node name validated at runtime_placement.go:32, read at runtime.go:1674")},
			// Nullable for the expand-contract reason every stamp below gives: an
			// existing sessions_run gains it on the next boot (reconcileColumns) and a
			// row that predates it carries no recorded directory.
			{Name: colRunWorkspacePath, Kind: model.KindText, Nullable: true, Principal: model.None("the effective working directory path of the run, shown only: runtime_dto.go:125")},
			// Nullable for the same expand-contract reason, and read deny-closed: a run
			// that predates it cannot PROVE the directory is this plane's, so release
			// leaves it alone instead of removing a path it cannot account for.
			{Name: colRunWorkspaceDirOwned, Kind: model.KindBool, Nullable: true},
			// Nullable for the same expand-contract reason: an existing sessions_run gains
			// it on the next boot and a row that predates it names no worktree.
			{Name: colRunWorktreeBranch, Kind: model.KindText, Nullable: true, Principal: model.None("a git branch name this plane made for the run's worktree, read for resume and release, never an account: runtime_worktree.go:442-443, runtime_worktree.go:523-524, runtime_dto.go:169")},
			// Nullable for the same expand-contract reason: an existing sessions_run gains
			// it on the next boot. A legacy never-started worktree row runs its setup once.
			{Name: colRunSetupPending, Kind: model.KindBool, Nullable: true},
			// A run that predates the cleanup flag has none and keeps the legacy behavior.
			{Name: colRunSetupCleanupFailed, Kind: model.KindBool, Nullable: true},
			// The session this one was handed off from. Nullable for the same
			// expand-contract reason: an existing sessions_run gains it on the next boot.
			{Name: colRunHandoffOf, Kind: model.KindText, Nullable: true, Principal: model.None("the run_ref of the session a handoff started this one from, a reference and never content: runtime.go:2874, runtime_dto.go:173")},
			// The destinations approved for the run. Nullable for the same expand-contract
			// reason: an existing sessions_run gains it on the next boot.
			{Name: colRunEgressGrants, Kind: model.KindText, Nullable: true, Principal: model.None("JSON array of approved destination URLs, scheme://host:port, never an account: egress_grant.go:61, egress_grant.go:74")},
			// The GitHub issue or pull request page the session was started from. Nullable for
			// the same expand-contract reason: an existing sessions_run gains it on the next boot.
			{Name: colRunSourceURL, Kind: model.KindText, Nullable: true, Principal: model.None("the public page URL of a GitHub issue or pull request the person named, kept as a link and never an account: runtime.go:3355, runtime_dto.go:225")},
			// The recurring session schedule that started the session. Nullable for the same
			// expand-contract reason: an existing sessions_run gains them on the next boot.
			{Name: colRunScheduleRef, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the sessions_schedule row that started this run, a reference and never an account: runtime_dto.go:678")},
			{Name: colRunScheduleName, Kind: model.KindText, Nullable: true, Principal: model.None("the owner-chosen name of that schedule at the start, shown only: runtime_dto.go:682")},
			// the template this run was last launched under. A reference, never the
			// template's body — the terms are re-resolved from the template row on every
			// launch and resume, so a tightened template governs the next relaunch rather
			// than a snapshot nobody can see going stale. Nullable: an untemplated run.
			{Name: colTemplateID, Kind: model.KindText, Nullable: true, Principal: model.None("the id of a workspace template row: runtime.go:1239, runtime_dto.go:126")},
			// The template's store version at launch. A template is MUTABLE, so its id alone
			// does not say what a running child was started under; with the revision an
			// operator can tell an edited template from the terms actually applied, and the
			// launch gate can bind a human approval to the revision it approved.
			{Name: colTemplateVersion, Kind: model.KindInt, Nullable: true},
			// The duration ceiling this run was launched under, in seconds. The timer that
			// ENFORCES it is in-process and does not survive a restart (expireRun says so);
			// persisting the value is what lets a later boot reconcile a child that outlived
			// its ceiling, and lets the panel state the limit rather than imply one.
			{Name: colTemplateCeiling, Kind: model.KindInt, Nullable: true},
			{Name: colIsolation, Kind: model.KindText, Principal: model.None("an isolation posture, a closed set: runtime_ports.go:70-72, runtime_dto.go:129")},
			{Name: colState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunState},
			{Name: colRunCodexInputAttempted, Kind: model.KindBool, Nullable: true},
			{Name: colClaudeSessionID, Kind: model.KindText, Nullable: true, Principal: model.None("the provider's own conversation id captured from the child's stream, shown only: runtime_bridge.go:180, runtime_dto.go:131")},
			{Name: colPID, Kind: model.KindInt, Nullable: true},
			{Name: colRunProcessIdentity, Kind: model.KindText, Nullable: true, Principal: model.None("the node, boot, pid and start time of the run's last launched process, never an account: process_identity.go:44, provider_account_owner_removal.go:242")},
			{Name: colCredentialID, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the per-run credential, a revocation handle and never the bearer value: runtime.go:2412, runtime_dto.go:133")},
			{Name: colExitCode, Kind: model.KindInt, Nullable: true},
			{Name: colReason, Kind: model.KindText, Nullable: true, Principal: model.None("the detail text of the last transition, shown only: runtime.go:2743, runtime_dto.go:135")},
			{Name: colLastEventSeq, Kind: model.KindInt},
			{Name: colStartedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colLastActivityAt, Kind: model.KindTimestamp, Nullable: true, Indexed: true},
			{Name: colStoppedAt, Kind: model.KindTimestamp, Nullable: true},
			// Governance facts, all nullable so a row that predates them reads
			// as the safe default (Record.Bool ⇒ false; missing text ⇒ "").
			{Name: colRunAgentRef, Kind: model.KindText, Nullable: true, Principal: model.None("the run's agent identity string, compared as part of the launch snapshot and shown, never an account: runtime.go:2072, runtime_communication_credential.go:706, runtime_dto.go:141")},
			{Name: colPEPProvisioned, Kind: model.KindBool, Nullable: true},
			{Name: colRecordIO, Kind: model.KindBool, Nullable: true},
			{Name: colApprovalRef, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the approval opened for a critical launch, shown only: runtime.go:2073, runtime_dto.go:144")},
			{Name: colRunResumeApprovalRef, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the launch approval a stopped run awaits before resuming, shown only: runtime.go:2284, runtime_dto.go:298")},
			{Name: colRunPendingSwitch, Kind: model.KindJSON, Nullable: true, Principal: model.None("pending mid-session switch target and baseline references awaiting resume approval, never a secret or account: runtime.go:2503, runtime_switch.go:110-119")},
			{Name: colCritical, Kind: model.KindBool, Nullable: true},
			// SG-02-b: the admission stamp. The claim this run is operating under, written
			// under that claim's own authority at launch, so a later governed write has a
			// DURABLE thing to compare the live claim against instead of re-reading the
			// current fence and comparing it with itself. Nullable: NULL means a run that
			// predates the control, which the next launch adopts and stamps once.
			{Name: colClaimHolder, Kind: model.KindText, Nullable: true, Principal: pdeclActorRef},
			{Name: colRunLauncherUserID, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
			{Name: colClaimFence, Kind: model.KindInt, Nullable: true},
			{Name: colRunClaimSID, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneSID},
			// Nullable for the same expand-contract reason as the stamp above: an
			// existing sessions_run gains it on the next boot (reconcileColumns),
			// and a row that predates it carries no lawful lineage.
			{Name: colRunWorkScope, Kind: model.KindText, Nullable: true, Principal: model.None("references-only work authority snapshot for the current launch; never a bearer or live authorization verdict: modules/sessions/runtime_work_scope.go:57")},
			{Name: colRunAuthzWorkspaceID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the core workspace id of the run's authorization lineage, never an account: runtime_schema.go:325-323, identity_read.go:158")},
			{Name: colCommunicationWorkspaceID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the core workspace id a communication credential was bound to: runtime_communication_credential.go:325, runtime_communication_credential.go:511")},
			{Name: colWorkCredentialID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneRuntimeCredentialHandle},
			{Name: colWorkCredentialExpiresAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colCommunicationCredentialID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneRuntimeCredentialHandle},
			{Name: colCommunicationExpiresAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colRuntimeLaunchID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the run's current launch generation: runtime_communication_credential.go:282, managed_stop_phases.go:497")},
			// K2: nullable is an expand-contract requirement for historical runs.
			{Name: colRunWorkItemID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the work item a work launch was dispatched for: runtime_work_lease.go:315, runtime_dto.go:146")},
			{Name: colRunWorkLeaseFence, Kind: model.KindInt, Nullable: true},
			{Name: colRunWorkDispatchKey, Kind: model.KindBytes, Nullable: true, Principal: model.None("the digest key of a work dispatch reservation: runtime_work_lease.go:333, runtime_dto.go:148")},
			{Name: colRunWorkOwnerEpoch, Kind: model.KindInt, Nullable: true},
			{Name: colRunWorkLaunchSpecHash, Kind: model.KindBytes, Nullable: true, Principal: model.None("a SHA-256 of the complete launch request of a work dispatch, compared only for replay: runtime.go:2435, runtime_work_launch.go:158")},
			// B1: nullable so an existing sessions_run gains them on the next boot
			// (reconcileColumns) and a pre-profile row reads as "no profile".
			{Name: colRunProfileID, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneProfileRef},
			{Name: colRunProfileDriver, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDriverKey},
			{Name: colRunProfileEnvRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneEnvRef},
			{Name: colRunProfileConfigHome, Kind: model.KindText, Nullable: true, Principal: pdeclNoneHomePath},
			{Name: colRunProfileUserHome, Kind: model.KindText, Nullable: true, Principal: pdeclNoneHomePath},
			// Nullable for the same expand-contract reason: an existing sessions_run gains it
			// on the next boot, and a run that predates it asks the profile row (runLoginOwner).
			{Name: colRunProfileOwnerRef, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
			{Name: colRunSkillsSelection, Kind: model.KindJSON, Nullable: true, Principal: pdeclSkillsSelection},
			// Nullable for the same expand-contract reason as the B1 stamp above: an
			// existing sessions_run gains them on the next boot (reconcileColumns) and a
			// row that predates them reads as "no authorized source, readiness unknown".
			{Name: colRunProviderAuthSource, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAuthSource},
			{Name: colRunProviderAuthState, Kind: model.KindText, Nullable: true, Principal: model.None("the provider's reported authentication readiness, a closed set: runtime_provider_auth.go:55-57, runtime_driver.go:893")},
			{Name: colRunProviderRecordRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProviderRecordRef},
			{Name: colRunLiveRef, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the plane's managed live row for the run: runtime_profile.go:337, runtime_dto.go:156")},
			{Name: colRunCoreSessionID, Kind: model.KindText, Nullable: true, Principal: model.None("the id of the core Session this run's current launch attempt opened, never an account: runtime_core_session.go:47, runtime_core_session.go:77, runtime_dto.go:198")},
			// Nullable = UNKNOWN, never zero: see the constants. A run that predates
			// these columns gains them on the next boot (reconcileColumns) and reads as
			// "the provider reported no usage", which is what was true.
			{Name: colRunInputTokens, Kind: model.KindInt, Nullable: true},
			{Name: colRunOutputTokens, Kind: model.KindInt, Nullable: true},
			{Name: colRunCostMicroUSD, Kind: model.KindInt, Nullable: true},
			{Name: colRunUsageModelRef, Kind: model.KindText, Nullable: true, Principal: model.None("the model id reported with the run's usage, shown only: runtime_usage.go:374, runtime_dto.go:160")},
			{Name: colRunContextWindows, Kind: model.KindJSON, Nullable: true, Principal: model.None("model/window numbers reported by Claude Code, shown only: runtime_usage.go:411, session_activity.go:375")},
			{Name: colRunUsageCredited, Kind: model.KindJSON, Nullable: true, Principal: model.None("per-model token and cost baselines credited by the session runtime, never user or prompt content: runtime_usage.go:702, runtime.go:2441")},
			{Name: colRunResumeCancelled, Kind: model.KindBool, Nullable: true},
			{Name: colRunResumeAfterLimit, Kind: model.KindBool, Nullable: true},
			{Name: colRunResumeDismissed, Kind: model.KindBool, Nullable: true},
			{Name: colLimitResumeUser, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
			{Name: colLimitResumeCredentialID, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeCredentialID, model.ClassAuthority)},
			{Name: colLimitResumeCredentialKind, Kind: model.KindText, Nullable: true, Principal: model.None("credential kind discriminator, not an identity: runtime_limit_resume.go:318")},
			{Name: colLimitResumeCredentialVersion, Kind: model.KindInt, Nullable: true},
			{Name: colLimitResumeCredentialSeal, Kind: model.KindText, Nullable: true, Principal: model.None("irreversible verifier fingerprint, never bearer material or identity: runtime_limit_resume.go:318")},
			{Name: colRunResumeAt, Kind: model.KindTimestamp, Nullable: true, Indexed: true},
			{Name: colRunUsageLimit, Kind: model.KindJSON, Nullable: true, Principal: model.None("the limit kind, reset time and profile reference the tool reported, shown only: runtime_limit.go:51, runtime_limit.go:198, runtime_dto.go:231")},
			{Name: colRunTurnFailed, Kind: model.KindBool, Nullable: true},
			{Name: colRunToolMode, Kind: model.KindText, Nullable: true, Principal: model.None("the session's mode as the tool reported it, shown only: runtime_tool_mode.go:29-39, runtime_tool_mode.go:45-51, runtime_dto.go:211")},
			{Name: colRunAgentStatusLine, Kind: model.KindText, Nullable: true, Principal: model.None("the session's own short activity status line (<=80 characters), cleared at turn end and shown only: run_agent_status.go:272, run_title.go:272, runtime_dto.go:41")},
			{Name: colRunAgentPhase, Kind: model.KindText, Nullable: true, Principal: model.None("the session's own single-word phase label (<=24 characters), cleared at turn end and shown only: run_agent_status.go:276, run_title.go:273, runtime_dto.go:42")},
			{Name: colRunAgentStatusAt, Kind: model.KindTimestamp, Nullable: true},
		},
		// The run's authorization lineage. Unset is HIDDEN, never the tenant
		// default: see colRunAuthzWorkspaceID. Declaring it is also what turns a
		// confined Ext(runKind) from a refusal into a filter.
		WorkspaceLineage: model.WorkspaceLineageSpec{
			Column:   colRunAuthzWorkspaceID,
			Encoding: model.WorkspaceLineageID,
			Unset:    model.WorkspaceUnsetHidden,
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "sessions_run_ref_uniq",
				Columns: []string{model.ColTenantID, colRunRef},
				Unique:  true,
			},
			{
				Name:    "sessions_run_dispatch_key_uniq",
				Columns: []string{model.ColTenantID, colRunWorkDispatchKey},
				Unique:  true,
			},
			{
				// One run per core Session: ReadCoreSessionRunInScope reads it by equality.
				Name:    "sessions_run_core_session_uniq",
				Columns: []string{model.ColTenantID, colRunCoreSessionID},
				Unique:  true,
			},
			{
				// A copied conversation id is looked up among one launcher's runs, newest
				// first (resolveAgentTarget). The id last gives that order from the index
				// itself: without it, SQLite, which keeps no statistics here, reads the
				// tenant's runs through (tenant_id, id) to skip the sort. A store that
				// predates it gains it at boot (the module descriptor reconcile).
				Name:    "sessions_run_launcher_conversation_idx",
				Columns: []string{model.ColTenantID, colRunLauncherUserID, colClaudeSessionID, model.ColID},
			},
		},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind:       runEventKind,
		Table:      runEventTable,
		AppendOnly: true, // immutability: no UPDATE/DELETE (engine triggers/grants)
		WorkspaceInheritedRead: model.WorkspaceInheritedReadSpec{
			ParentKind: runKind, ParentColumn: colRunRef, Column: colEvRunRef,
		},
		// A request of a person confined to a department appends to the log of their own
		// session (its launch, a stop): inserted under the run, never updated.
		WorkspaceInheritedAppend: true,
		Fields: []model.FieldSpec{
			{Name: colEvRunRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunRef},
			{Name: colEvSeq, Kind: model.KindInt},
			{Name: colEvAt, Kind: model.KindTimestamp},
			{Name: colEvEvent, Kind: model.KindText, Principal: model.None("a lifecycle event name chosen by this module: runtime_ledger.go:189, runtime_dto.go:207")},
			{Name: colEvFromState, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunState},
			{Name: colEvToState, Kind: model.KindText, Nullable: true, Principal: pdeclNoneRunState},
			{Name: colEvDetail, Kind: model.KindText, Nullable: true, Principal: model.None("transition detail text, shown only: runtime_ledger.go:196, runtime_dto.go:210")},
			{Name: colEvActor, Kind: model.KindText, Nullable: true, Principal: pdeclActorRef},
			{Name: colEvActorKind, Kind: model.KindText, Nullable: true, Principal: model.None("the caller's audit actor kind label, never an account: runtime_api.go:525, runtime_ledger.go:198, runtime_dto.go:212")},
			{Name: colEvPayloadHash, Kind: model.KindText, Principal: model.None("the hex SHA-256 anchoring the event in the audit chain: runtime_ledger.go:151, runtime_ledger.go:190")},
			{Name: colEvAuditSeq, Kind: model.KindInt},
			// K2: complete generation under which a fenced runtime action was
			// settled. Nullable keeps historical/non-work events compatible.
			{Name: colEvWorkItemID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the work item whose lease generation settled the action: runtime_ledger.go:200, runtime_dto.go:215")},
			{Name: colEvWorkSID, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSID},
			{Name: colEvWorkFence, Kind: model.KindInt, Nullable: true},
			// P1: which launch generation this terminal event retired, and what the
			// owner actually observed about that process. The engine's descriptor
			// reconciler adds both to an existing database before module SQL runs, so
			// no migration file declares them and no append-only row is rewritten.
			{Name: colEvRetiredLaunchID, Kind: model.KindUUID, Nullable: true, Principal: model.None("the id of the launch generation a terminal event retired: runtime_ledger.go:89-98, runtime_ledger.go:209, runtime_dto.go:218")},
			{Name: colEvTerminalObservation, Kind: model.KindText, Nullable: true, Principal: model.None("a terminal process observation, a closed set: runtime_ledger.go:63-69, runtime_ledger.go:99")},
		},
	})
}

// Principal declarations of the operated-run descriptors. The run row and its
// ledger name sessions, profiles, credentials and work by opaque ids; the only
// principal-bearing columns are the actor strings, kept as evidence.
var (
	pdeclNoneRunState                = model.None("a run lifecycle state, a closed set: runtime_ports.go:77-84, runtime_dto.go:168-169, runtime_dto.go:208-209")
	pdeclNoneRuntimeCredentialHandle = model.None("the id of a runtime credential, a revocation handle and never the bearer value or an account: runtime_communication_credential.go:513-515, runtime_communication_credential.go:560-565")
)
