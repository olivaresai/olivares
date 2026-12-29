// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

// runDTO is the API shape of one operated Claude Code session. It carries NO
// secret, env value, prompt or transcript — only references and non-sensitive
// lifecycle facts (minimal-data, docs/SECURITY-HARDENING.md), but for `title`: the person's own first
// words, which showContent (run_title.go) adds only for a caller who may read the
// output. `state` is the DERIVED state: stored `running` shows as `idle` when
// activity is stale (a read-time projection, never a stored flip-flop — mirrors the
// observe overlay's cc_state).
type runDTO struct {
	LastTurn *runTurnDTO `json:"last_turn,omitempty"`
	// Completion belongs only to an originating in-process launch call.
	Completion RuntimeLaunchCompletion `json:"-"`
	RunRef     string                  `json:"run_ref"`
	Peers      []string                `json:"peers"`
	PeersRule  string                  `json:"peers_rule,omitempty"`
	Name       string                  `json:"name,omitempty"`
	// Title is a phrase cut from the first message (run_title.go), shown where the run has no
	// name; it is never the name and never an address. toRunDTO leaves it empty: only
	// showContent sets it, for a caller who may read the conversation it was cut from.
	Title string `json:"title,omitempty"`
	// StatusLine, Phase, and StatusUpdatedAt are the active session's self-reported
	// one-line status and phase, cleared at turn end. Like Title, toRunDTO leaves them
	// empty and only showContent populates them for callers who may read conversation output.
	StatusLine      string `json:"status_line,omitempty"`
	Phase           string `json:"phase,omitempty"`
	StatusUpdatedAt string `json:"status_updated_at,omitempty"`
	Transport       string `json:"transport"`
	PermissionMode  string `json:"permission_mode"`
	Effort          string `json:"effort,omitempty"`
	ModelRef        string `json:"model_ref,omitempty"`
	FastMode        *bool  `json:"fast_mode,omitempty"`
	ServiceTier     string `json:"service_tier,omitempty"`
	CostCapMicroUSD int64  `json:"cost_cap_micro_usd,omitempty"`
	RunDeadlineAt   string `json:"run_deadline_at,omitempty"`
	WorkspaceRef    string `json:"workspace_ref,omitempty"`
	RunOn           string `json:"run_on,omitempty"`
	// AuthzWorkspaceID is the stored core authorization scope, separate from the folder.
	AuthzWorkspaceID string `json:"authz_workspace_id,omitempty"`
	// WorkspacePath is the HOST directory this session's child was started in: the
	// registered workspace's canonical root, or the directory of its own this plane
	// created under the data directory. It is shown by NAME because the walk of
	// 2026-09-18 could only answer "where is this session working" by reading the
	// child's own init frame — and the answer then was the engine's own directory.
	// Empty on a run that predates the column, which reads as "not recorded".
	WorkspacePath string `json:"workspace_path,omitempty"`
	// WorktreeBranch is the branch of the session's own git worktree, named by the
	// plane that made it. Empty for a session that works in its workspace directly.
	WorktreeBranch string `json:"worktree_branch,omitempty"`
	// HandoffOf is the session this one was handed off from, when a handoff started it.
	// A reference: the transcript the handoff attached is not part of the resource.
	HandoffOf string `json:"handoff_of,omitempty"`
	// ParentRunRef is the session that started this one through the session tools, its
	// relation to it (child reports back, sibling does not) and how many agent starts lie
	// between it and its person's own session (session_delegation.go). Absent for a session
	// a person started; showLineage sets them.
	ParentRunRef       string `json:"parent_run_ref,omitempty"`
	DelegationRelation string `json:"delegation_relation,omitempty"`
	DelegationDepth    int    `json:"delegation_depth,omitempty"`
	// SourceURL is the page of the GitHub issue or pull request the session was started
	// from (session_source_item.go), shown on the session as a link. Empty for a session
	// started any other way.
	SourceURL string `json:"source_url,omitempty"`
	// StartedBySchedule is the recurring session schedule that started this session for
	// the person who owns it: its id and its name at that start. Absent for a session a
	// person started.
	StartedBySchedule *runScheduleDTO `json:"started_by_schedule,omitempty"`
	TemplateID        string          `json:"template_id,omitempty"`
	TemplateVersion   int64           `json:"template_version,omitempty"`
	// SecretEnv names the vault secrets this session receives as environment
	// variables. Names only: no read of a run ever returns a value.
	SecretEnv []SecretEnvRef `json:"secret_env,omitempty"`
	// SecretGrants names the secrets granted to the person who started this session
	// (session_secret_grants.go): the variable each declares, the secret and the grant's
	// id. They are not in the session: no value is opened for them and its environment
	// does not hold them. Names only.
	SecretGrants []SecretEnvRef `json:"secret_grants,omitempty"`
	// SecretGrantNotice says so in one sentence, for a person to read. Empty when the
	// run keeps no such binding.
	SecretGrantNotice string `json:"secret_grant_notice,omitempty"`
	// GitRead names the repository binding this session gets a read credential
	// for. The binding only: no read of a run returns the token.
	GitRead string `json:"git_read,omitempty"`
	// Credentials names the managed credentials this session was given a way to use
	// (Business). Names only: no read of a run returns a secret.
	Credentials     []string `json:"credentials,omitempty"`
	MaxDurationSecs int64    `json:"max_duration_secs,omitempty"`
	Isolation       string   `json:"isolation"`
	State           string   `json:"state"`
	// Hibernated is true when the idle policy stopped this finished session to free
	// host RAM and it can be woken in-place by sending a message or resuming it.
	// State stays "stopped" for backwards compatibility with existing clients.
	Hibernated bool `json:"hibernated,omitempty"`
	// RestartCutApproval is true when a server restart closed a pending human approval
	// on this session, so the console can offer 1-click continuation & re-request.
	RestartCutApproval bool             `json:"restart_cut_approval,omitempty"`
	ProcessState       string           `json:"process_state"`
	WorkScope          *runWorkScopeDTO `json:"work_scope,omitempty"`
	ClaudeSessionID    string           `json:"claude_session_id,omitempty"`
	PID                *int64           `json:"pid,omitempty"` // the session's root process; on Linux the session guard, which holds TERM, INT, HUP and QUIT
	CredentialID       string           `json:"credential_id,omitempty"`
	ExitCode           *int64           `json:"exit_code,omitempty"`
	Reason             string           `json:"reason,omitempty"`
	LastEventSeq       int64            `json:"last_event_seq"`
	CreatedAt          string           `json:"created_at,omitempty"`
	StartedAt          string           `json:"started_at,omitempty"`
	LastActivityAt     string           `json:"last_activity_at,omitempty"`
	StoppedAt          string           `json:"stopped_at,omitempty"`
	// ArchivedAt is when the session was archived (run_name_archive.go); absent when
	// it is not. Every reader sees the same mark: lists are not narrowed by it.
	ArchivedAt string `json:"archived_at,omitempty"`

	// Pinned is THE CALLER'S OWN pin on this run (run_pin.go): present only on
	// reads that looked the caller's pins up (list, get one, the pin routes);
	// absent on control answers that never asked, so a stop or resume response
	// cannot claim a pin state it does not know. PinnedAt is when this person
	// pinned it — the order pinned rows hold at the top of their list.
	Pinned   *bool  `json:"pinned,omitempty"`
	PinnedAt string `json:"pinned_at,omitempty"`
	// Done, Unread and SnoozedUntil are THE CALLER'S OWN marks on this run
	// (run_mark.go), on the same reads as Pinned and for the same reason. SnoozedUntil
	// is present only while the snooze is still to end; Unread says the run did
	// something after the caller last saw it.
	Done         *bool  `json:"done,omitempty"`
	Unread       *bool  `json:"unread,omitempty"`
	SnoozedUntil string `json:"snoozed_until,omitempty"`
	// DiscardedQueue is what a release of the session threw away: the messages that
	// were still waiting in its queue (run_queue.go), so the person can copy them.
	// Present only on the answer of that release, and only when there were some.
	DiscardedQueue []queuedMessageDTO `json:"discarded_queue,omitempty"`

	// Governance posture, the non-sensitive launch-decision facts the portal
	// renders per session. AgentRef lets the client query the kill-switch/budget scoped on
	// this run; ApprovalRef lets it deep-link the HITL approval's live status. PEPProvisioned
	// reports whether the managed PreToolUse hook reaches the governed PEP (its tool-calls
	// are policed in line) vs deny-closed per-tool; RecordIO whether the bridged I/O is
	// anchored as ledger evidence; Critical whether it was a privileged launch.
	AgentRef       string `json:"agent_ref,omitempty"`
	PEPProvisioned bool   `json:"pep_provisioned"`
	RecordIO       bool   `json:"record_io"`
	ApprovalRef    string `json:"approval_ref,omitempty"`
	ApprovalURL    string `json:"approval_url,omitempty"`
	Critical       bool   `json:"critical"`

	// PendingApprovalRef is the existing human request this supervised run currently awaits.
	PendingApprovalRef string `json:"pending_approval_ref,omitempty"`

	// ResumeApprovalRef is the human launch approval opened when a stopped run's resume
	// waited for authorization, cleared once resumed, rejected, or stopped.
	ResumeApprovalRef string `json:"resume_approval_ref,omitempty"`

	// NeedsPerson is set while a person must answer: the session spent its budget of
	// policy denials, its turn was interrupted, and no operator has answered yet
	// (runtime_denial_budget.go).
	NeedsPerson *needsPersonDTO `json:"needs_person,omitempty"`

	// Work binding is references-only dispatch provenance. All fields are empty
	// for historical/ordinary runs; a work-launched run exposes the complete
	// generation stamp so operators can correlate it with its durable lease.
	WorkItemID      model.ID `json:"work_item_id,omitempty"`
	WorkLeaseFence  *int64   `json:"work_lease_fence,omitempty"`
	WorkDispatchKey string   `json:"work_dispatch_key,omitempty"`
	WorkOwnerEpoch  *int64   `json:"work_owner_epoch,omitempty"`
	// WorkLeaseState is the read-time control posture: active, ended or unknown.
	// It carries no lease details and never replaces effect-time fence checks.
	WorkLeaseState string `json:"work_lease_state,omitempty"`

	// Provider-profile facts (B1), persisted at launch: the profile, its driver and
	// its execution environment. References and labels only — the homes live on the
	// profile's authorized configuration read, never here. All empty for a legacy
	// run, which is never assigned a profile after the fact.
	ProviderProfileRef     string `json:"provider_profile_ref,omitempty"`
	ProviderDriver         string `json:"provider_driver,omitempty"`
	MCPGovernanceWarning   string `json:"mcp_governance_warning,omitempty"`
	ProviderEnvironmentRef string `json:"provider_environment_ref,omitempty"`
	// ReadsConversation says whether the engine can read this session's conversation, so the
	// console offers the surfaces that depend on it (activity, messages, the title cut from the
	// first message) and asks for none that the engine would refuse. It is the engine's own
	// reader registry that decides (conversationReaders), never a list of tool names in a
	// client, and it is sent whether true or false: an engine that predates it sends neither,
	// and a client tells the two apart. A legacy run, launched under no profile, is false.
	ReadsConversation bool `json:"reads_conversation"`
	// ReadsAgentTranscripts says whether the engine also reads the transcripts of the subagents
	// the tool spawns (the activity of one agent), so the console opens a subagent row only where
	// the engine would serve it. Sent true or false like reads_conversation, from the same
	// registry; false for a tool that is not read at all.
	ReadsAgentTranscripts bool `json:"reads_agent_transcripts"`
	// ProviderConversationID is the DRIVER-NEUTRAL name of the provider
	// conversation this run owns (Codex `thread.id`, Grok ACP `sessionId`, Claude's
	// init `session_id`). It is the same persisted value `claude_session_id`
	// carries; that older field stays for the clients already shipped against it,
	// and this one is what a non-Claude consumer should read.
	ProviderConversationID string `json:"provider_conversation_id,omitempty"`
	// ProviderAuthSource is the AUTHORIZED authentication source this run was
	// launched under; ProviderAuthState is the readiness the provider itself
	// reported. Neither is a credential, and the second is never derived from the
	// first: a home path and an injected value are not proof of an account.
	ProviderAuthSource string `json:"provider_auth_source,omitempty"`
	ProviderAuthState  string `json:"provider_auth_state,omitempty"`
	// StartQueue is present while the run's start (a create or a resume) waits for its
	// turn on this server: one tool initializes at a time in a tool home, and only so many
	// at once on the host (start_admission.go). Additive; absent otherwise.
	StartQueue *startQueueDTO `json:"start_queue,omitempty"`
	// ProviderInstance is the AI tools instance (GET /v1/m/agenttools/providers) whose
	// login this run uses, when it runs on the organization's own login of its tool;
	// absent for a run on a key or on homes of its own. A name, never a path.
	ProviderInstance string `json:"provider_instance,omitempty"`
	// What the governed turns of this session have cost, credited from the
	// provider's own result frames (runtime_usage.go). POINTERS, because the
	// difference between "the driver reported no usage" and "the turn was free" is
	// the whole point: an absent field is UNKNOWN and a zero would be a claim. A
	// session that has taken no turn yet carries none of them.
	//
	// InputTokens is the TOTAL input volume (uncached + cache-write + cache-read).
	// UsageModelRef is the model the provider reported using, which is not the
	// same fact as `model_ref` above — that one is what the launch ASKED for, and
	// on the golden path it was empty while the child answered on an explicit
	// model.
	InputTokens   *int64 `json:"input_tokens,omitempty"`
	OutputTokens  *int64 `json:"output_tokens,omitempty"`
	CostMicroUSD  *int64 `json:"cost_micro_usd,omitempty"`
	UsageModelRef string `json:"usage_model_ref,omitempty"`
	// ToolMode is the session's mode as the tool itself last reported it (Claude
	// Code's permission mode; Codex's approval policy and sandbox), beside the
	// permission_mode the launch asked for. Absent until the tool says.
	ToolMode string `json:"tool_mode,omitempty"`

	// A server-owned continuation; cancellation remains visible until a turn succeeds.
	ResumeCancelled bool   `json:"resume_cancelled,omitempty"` //nolint:misspell // JSON, config or column key, a user contract
	ResumeAt        string `json:"resume_at,omitempty"`

	// Limit is the usage or rate limit the tool ended its last turn with, from the
	// tool's own result (runtime_limit.go). Absent until a turn ends on one, and again
	// after a later turn succeeds.
	Limit *runLimit `json:"limit,omitempty"`

	// TurnFailed says the last turn ended on a provider error that is not a limit, such
	// as a refused request. Absent otherwise, and again after a later turn succeeds; the
	// run stays open either way.
	TurnFailed bool `json:"turn_failed,omitempty"`

	// LiveRef (B2) is the opaque id of the plane's managed live row for this run,
	// present only once the bridge proved the run owns its provider id. A console
	// navigates from a profiled run to its session by THIS, never by the bare
	// claude_session_id, which two homes may share.
	LiveRef string `json:"live_ref,omitempty"`

	// CanonicalSID is this session's canonical osn_ ID: what a peer send names and
	// what another run's `peers` holds (no read of a run showed it).
	CanonicalSID string `json:"canonical_sid,omitempty"`
	// CoreSessionID is the core Session of the current launch attempt, the row the
	// session cockpit lists. Empty before a first launch and on old runs.
	CoreSessionID string `json:"core_session_id,omitempty"`
	// AuditTargetID is how the ledger names this run: the target_id of its own entries
	// (target_kind sessions.run). Its tool calls name it by CanonicalSID instead (actor
	// "session:<sid>"), so a reader joins the two through this row.
	AuditTargetID string `json:"audit_target_id,omitempty"`

	// The six facts a console shows about a session (session_facts.go). They ride
	// the list and the detail read only; a control reply omits them.
	ActsFor   *runActsForDTO   `json:"acts_for,omitempty"`
	RunsAs    *runRunsAsDTO    `json:"runs_as,omitempty"`
	Reaches   *runReachesDTO   `json:"reaches,omitempty"`
	Cost      *runCostDTO      `json:"cost,omitempty"`
	Approvals *runApprovalsDTO `json:"approvals,omitempty"`
	Proof     *runProofDTO     `json:"proof,omitempty"`
}

// toRunDTO projects a run record, deriving the displayed state at read time.
func (m *Module) toRunDTO(rec model.Record) runDTO {
	out := runDTO{
		RunRef:          rec.String(colRunRef),
		Peers:           runPeers(rec),
		PeersRule:       rec.String(colRunPeersRule),
		Name:            rec.String(colRunName),
		Transport:       rec.String(colTransport),
		PermissionMode:  rec.String(colPermissionMode),
		Effort:          rec.String(colEffort),
		ModelRef:        rec.String(colRunModelRef),
		FastMode:        runFastMode(rec),
		ServiceTier:     rec.String(colRunServiceTier),
		CostCapMicroUSD: rec.Int(colRunCostCap), RunDeadlineAt: rec.String(colRunDeadline),
		WorkspaceRef:           rec.String(colWorkspaceRef),
		RunOn:                  rec.String(colRunOn),
		AuthzWorkspaceID:       rec.String(colRunAuthzWorkspaceID),
		WorkspacePath:          rec.String(colRunWorkspacePath),
		WorktreeBranch:         rec.String(colRunWorktreeBranch),
		HandoffOf:              rec.String(colRunHandoffOf),
		SourceURL:              rec.String(colRunSourceURL),
		StartedBySchedule:      runScheduleOf(rec),
		TemplateID:             rec.String(colTemplateID),
		TemplateVersion:        rec.Int(colTemplateVersion),
		SecretEnv:              ungrantedSecretEnv(storedSecretEnvNames(rec)),
		SecretGrants:           grantedSecretEnv(storedSecretEnvNames(rec)),
		GitRead:                rec.String(colRunGitRead),
		Credentials:            m.storedCredentialNames(rec),
		MaxDurationSecs:        rec.Int(colTemplateCeiling),
		Isolation:              rec.String(colIsolation),
		State:                  m.deriveRunState(rec),
		Hibernated:             isHibernatedRecord(rec),
		RestartCutApproval:     restartCutApprovalPending(rec.String(colReason)),
		ProcessState:           rec.String(colState),
		WorkScope:              runWorkScope(rec),
		ClaudeSessionID:        rec.String(colClaudeSessionID),
		PID:                    intPtr(rec, colPID),
		CredentialID:           rec.String(colCredentialID),
		ExitCode:               intPtr(rec, colExitCode),
		Reason:                 rec.String(colReason),
		LastEventSeq:           rec.Int(colLastEventSeq),
		CreatedAt:              rec.String(model.ColCreatedAt),
		StartedAt:              rec.String(colStartedAt),
		LastActivityAt:         rec.String(colLastActivityAt),
		StoppedAt:              rec.String(colStoppedAt),
		ArchivedAt:             rec.String(colRunArchivedAt),
		AgentRef:               rec.String(colRunAgentRef),
		PEPProvisioned:         rec.Bool(colPEPProvisioned),
		RecordIO:               rec.Bool(colRecordIO),
		ApprovalURL:            approvalURL(rec.String(colApprovalRef)),
		ApprovalRef:            rec.String(colApprovalRef),
		PendingApprovalRef:     m.pendingRunApproval(rec),
		ResumeApprovalRef:      rec.String(colRunResumeApprovalRef),
		NeedsPerson:            m.runNeedsPerson(rec),
		Critical:               rec.Bool(colCritical),
		WorkItemID:             model.ID(rec.String(colRunWorkItemID)),
		WorkLeaseFence:         intPtr(rec, colRunWorkLeaseFence),
		WorkDispatchKey:        hex.EncodeToString(rec.Bytes(colRunWorkDispatchKey)),
		WorkOwnerEpoch:         intPtr(rec, colRunWorkOwnerEpoch),
		ProviderProfileRef:     rec.String(colRunProfileID),
		ProviderDriver:         rec.String(colRunProfileDriver),
		ReadsConversation:      readsConversation(storedProfileSnapshot(rec)),
		ReadsAgentTranscripts:  readsAgentTranscripts(storedProfileSnapshot(rec)),
		ProviderEnvironmentRef: rec.String(colRunProfileEnvRef),
		ProviderConversationID: rec.String(colClaudeSessionID),
		ProviderAuthSource:     rec.String(colRunProviderAuthSource),
		ProviderAuthState:      rec.String(colRunProviderAuthState),
		LiveRef:                rec.String(colRunLiveRef),
		InputTokens:            intPtr(rec, colRunInputTokens),
		OutputTokens:           intPtr(rec, colRunOutputTokens),
		CostMicroUSD:           intPtr(rec, colRunCostMicroUSD),
		UsageModelRef:          rec.String(colRunUsageModelRef),
		ToolMode:               rec.String(colRunToolMode),
		Limit:                  storedRunLimit(rec),
		TurnFailed:             rec.Bool(colRunTurnFailed),
		ResumeAt:               rec.String(colRunResumeAt),
		ResumeCancelled:        rec.Bool(colRunResumeCancelled),
	}
	if sid := rec.String(colRunClaimSID); validCanonicalSID(sid) {
		out.CanonicalSID = sid
	}
	out.CoreSessionID = rec.String(colRunCoreSessionID)
	out.AuditTargetID = rec.String(model.ColID)
	if m.usesOwnToolLogin(model.TenantID(rec.String(model.ColTenantID)), out.ProviderDriver, out.ProviderAuthSource, rec.String(colRunProfileConfigHome)) {
		out.ProviderInstance = driverfacts.OlivaresLoginInstance(out.ProviderDriver)
	}
	if lr, ok := m.rt.getLive(model.TenantID(rec.String(model.ColTenantID)), out.RunRef); ok {
		m.addInflightUsage(lr, &out)
	}
	// A start waiting for its turn says where it stands (start_admission.go).
	out.StartQueue = m.rt.starts.position(liveKey(model.TenantID(rec.String(model.ColTenantID)), out.RunRef))
	if runHasWorkBinding(rec) {
		out.WorkLeaseState = "unknown"
	}
	out.MCPGovernanceWarning = mcpGovernanceWarning(out.ProviderDriver)
	out.SecretGrantNotice = grantedSecretNotice(out.SecretGrants)
	return out
}

// mcpGovernanceWarning is what a run of driver says about MCP servers it does not
// govern; "" for a driver whose MCP configuration Olivares owns. Gemini CLI also
// starts no MCP server at all, the session's own included, in a folder it does not
// trust, and reports nothing; trusting one is the person's choice because it also
// applies that folder's settings.
func mcpGovernanceWarning(driver string) string {
	const base = "MCP servers configured in this tool's own settings are not governed by Olivares."
	switch driver {
	case providerDriverGrok, providerDriverOpenCode, providerDriverCursor:
		return base
	case providerDriverGemini:
		return base + " Gemini CLI starts no MCP server in a folder it does not trust, so the Olivares session tools are missing there." +
			" Trusting a folder in the profile's .gemini/trustedFolders.json also applies that folder's own Gemini settings." +
			" If the profile's or the folder's .gemini defines an MCP server, an extension or an agent, the session tools are refused too."
	}
	if acpGenericDriver(driver) {
		return base
	}
	return ""
}

// deriveRunState derives the displayed state: a stored `running` session that has
// answered its turn and waits for the person's next input is shown as `idle`, and so
// is one whose last activity is older than the idle window (the process is not killed
// in either case). Every other stored state is shown verbatim.
func (m *Module) deriveRunState(rec model.Record) string {
	if rec.String(colState) != stateRunning {
		return rec.String(colState)
	}
	if m.runWaitsForInput(rec) {
		return stateIdle
	}
	if t, err := model.ParseTimestamp(rec.String(colLastActivityAt)); err == nil {
		if m.now().Sub(t.Time()) > m.rt.idleWindow {
			return stateIdle
		}
	}
	return stateRunning
}

// runEventDTO is one lifecycle-ledger event (the queryable per-session chain). It
// exposes the PayloadHash anchor and the global-chain audit_seq so a consumer can
// cross-check the transition against the tamper-evident core audit ledger.
type runEventDTO struct {
	Seq            int64  `json:"seq"`
	At             string `json:"at"`
	Event          string `json:"event"`
	FromState      string `json:"from_state,omitempty"`
	ToState        string `json:"to_state,omitempty"`
	Detail         string `json:"detail,omitempty"`
	Actor          string `json:"actor,omitempty"`
	ActorKind      string `json:"actor_kind,omitempty"`
	PayloadHash    string `json:"payload_hash"`
	AuditSeq       int64  `json:"audit_seq"`
	WorkItemID     string `json:"work_item_id,omitempty"`
	WorkHolderSID  string `json:"work_holder_sid,omitempty"`
	WorkLeaseFence *int64 `json:"work_lease_fence,omitempty"`
	// P1: present only on a terminal event written after this change. The ID is the
	// generation that was retired; the observation says what was actually seen. An
	// unbound legacy recovery carries the observation and omits the ID.
	RetiredRuntimeLaunchID string `json:"retired_runtime_launch_id,omitempty"`
	TerminalObservation    string `json:"terminal_observation,omitempty"`
}

func toRunEventDTO(rec model.Record) runEventDTO {
	out := runEventDTO{
		Seq:           rec.Int(colEvSeq),
		At:            rec.String(colEvAt),
		Event:         rec.String(colEvEvent),
		FromState:     rec.String(colEvFromState),
		ToState:       rec.String(colEvToState),
		Detail:        rec.String(colEvDetail),
		Actor:         rec.String(colEvActor),
		ActorKind:     rec.String(colEvActorKind),
		PayloadHash:   rec.String(colEvPayloadHash),
		AuditSeq:      rec.Int(colEvAuditSeq),
		WorkItemID:    rec.String(colEvWorkItemID),
		WorkHolderSID: rec.String(colEvWorkSID),

		RetiredRuntimeLaunchID: rec.String(colEvRetiredLaunchID),
		TerminalObservation:    rec.String(colEvTerminalObservation),
	}
	if !rec.IsNull(colEvWorkFence) {
		fence := rec.Int(colEvWorkFence)
		out.WorkLeaseFence = &fence
	}
	return out
}

// createRunRequest is the POST /runs body.
//
// TemplateID is the ONLY template-shaped thing a caller may send. The restrictions
// themselves — the tool allowlist, the duration ceiling, the DLP floor — are read from
// the stored template by the server (templateapply.go), never accepted from the wire:
// a caller who could post an allowlist could post an empty one, and the body is
// exactly the surface the whole pack exists to stop being authoritative.
type createRunRequest struct {
	// ImportConversationID is checked against the selected managed account before launch.
	ImportConversationID string `json:"import_conversation_id"`

	RepositoryURL   string   `json:"repository_url"`
	RepositoryRef   string   `json:"repository_ref"`
	CostCapMicroUSD int64    `json:"cost_cap_micro_usd"`
	TimeoutSeconds  float64  `json:"timeout_seconds"`
	Name            string   `json:"name"`
	Transport       string   `json:"transport"`
	PermissionMode  string   `json:"permission_mode"`
	Effort          string   `json:"effort"`
	Model           string   `json:"model"`
	FastMode        *bool    `json:"fast_mode"`
	ServiceTier     string   `json:"service_tier"`
	WorkspaceRef    string   `json:"workspace_ref"`
	TemplateID      string   `json:"template_id"`
	Isolation       string   `json:"isolation"`
	EnvAllow        []string `json:"env_allow"`
	RunOn           string   `json:"run_on"`
	// Worktree opts the session into a git worktree and branch of its own, made from
	// the workspace's repository. Absent or false keeps today's default: the session
	// runs in the workspace folder itself (runtime_worktree.go).
	Worktree bool `json:"worktree"`
	NoSetup  bool `json:"no_setup"`
	// NewFolder starts the session in a new, empty folder of its own under this node's
	// session root («A new folder for this session»). Absent or false, a session that
	// names no folder, repository, template or node starts in its launcher's own folder
	// («My files»). It names no folder, so it takes no workspace_ref.
	NewFolder bool `json:"new_folder"`
	// WorktreeFrom starts that worktree at a commit id or a local branch of the
	// workspace's repository instead of the workspace's HEAD (the work a handoff names).
	// Absent keeps today's start; it needs Worktree.
	WorktreeFrom string `json:"worktree_from"`
	// FromCheckpoint starts that worktree with the files the named turn of another of the
	// caller's sessions in the same folder found («Edit from here»); it needs Worktree.
	FromCheckpoint *RunCheckpointRef `json:"from_checkpoint"`
	// SourceURL is the page of a GitHub issue or pull request to start from. It implies
	// Worktree and names the branch after the item (session_source_item.go).
	SourceURL string `json:"source_url"`
	// SecretEnv names vault secrets (env/…) the child receives as environment
	// variables. Names only; the server opens the values and needs tenant
	// administration from the caller.
	SecretEnv []SecretEnvRef `json:"secret_env"`
	// GitRead names one approved repository binding ("<binding id>:<owner>/<name>")
	// the session gets a short-lived GitHub read credential for. Needs tenant
	// administration, like SecretEnv.
	GitRead string `json:"git_read"`
	// Credentials names managed credentials (Business) the child gets a way to use: an
	// SSH key or certificate, a database login or an API account, held by the engine and
	// never handed to the session. Names only; needs tenant administration, like SecretEnv.
	Credentials []string `json:"credentials"`
	// ProviderProfileRef (B1) names the provider profile to launch under. Only the
	// reference: no home, environment, driver, binding, canonical sid, process
	// handle or authentication source is accepted from a client — the source is an
	// authorization held by the profile, and a request body cannot grant one.
	ProviderProfileRef string `json:"provider_profile_ref"`
	// Driver is the tool of a session that names no profile (claude when empty): the
	// engine's launch decision for the caller and that tool chooses its profile. It is
	// refused with a profile, whose own tool runs, and with an import, whose login says it.
	Driver string `json:"driver"`
}

// cleanupRunRequest is the optional POST /runs/{ref}/cleanup body; the endpoint has
// always accepted none, and it still takes any body: handleCleanupRun reads this
// leniently, so only an explicit true counts. DiscardWorktree confirms that the
// session's worktree and branch may be removed although the branch is not merged, the
// worktree holds uncommitted files or its HEAD is off the branch, and that a worktree
// this node cannot reach may be left in place; without it a release that would
// destroy or orphan that work is refused.
type cleanupRunRequest struct {
	DiscardWorktree bool `json:"discard_worktree"`
}

// inputRequest is the POST /runs/{ref}/input body (one NDJSON message to stdin).
type inputRequest struct {
	// Line is the raw NDJSON message to write to the process's stdin. Exactly one
	// of Line / Message is used; Message is JSON-encoded to a line for convenience.
	Line    string          `json:"line"`
	Message json.RawMessage `json:"message"`
	// Text is the input of a session driven by an OWNED provider protocol: the
	// driver turns it into that provider's own turn method. It is a separate field
	// because a raw frame and a turn are different things — writing a raw line onto
	// an RPC peer's stdin would be a method call, not an input. It may be sent WITH
	// work_lease_fence: a work-bound driver run is spoken to through the same fence
	// as its other controls, not through a second, unfenced door.
	Text string `json:"text"`
	// Attachments are the ids of images uploaded to this session
	// (POST /runs/{ref}/attachments), sent with Text as one message.
	Attachments    []string `json:"attachments,omitempty"`
	WorkLeaseFence *int64   `json:"work_lease_fence,omitempty"`
	// ReviewComment says the input is a comment on one line of the session's branch diff
	// (GET /runs/{ref}/diff). The message itself is the input as usual; this only names
	// the place, so the ledger records it once the input was accepted.
	ReviewComment *reviewCommentPlace `json:"review_comment,omitempty"`
	// CommandID names this input, so a retry of the same send runs the agent once and
	// answers the first receipt (run_command.go). A canonical UUID; absent, every send
	// is a new input, as before.
	CommandID string `json:"command_id,omitempty"`
}

// reviewCommentPlace is where on a session's branch diff a comment was made: a file of
// the branch, a line number, and the version the line belongs to (the base the branch
// started from, or the branch tip).
type reviewCommentPlace struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
}

// reviewCommentMaxPath is the longest path git and the diff route accept.
const reviewCommentMaxPath = 4096

// valid reports whether the place can be a line of the diff: the same shape of path the
// diff route reads, a line from 1, and one of the two versions.
func (p reviewCommentPlace) valid() bool {
	return isRepoRelativePath(p.Path) && len(p.Path) <= reviewCommentMaxPath &&
		p.Line >= 1 && (p.Side == "original" || p.Side == "modified")
}

// stopRunRequest is optional for backward compatibility: the original stop
// endpoint accepted an empty body. A positive fence selects K2 work control;
// Reason is meaningful only on that fenced path.
type stopRunRequest struct {
	WorkLeaseFence *int64 `json:"work_lease_fence,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// interruptRunRequest is optional for backward compatibility: the interrupt
// endpoint has always accepted an empty body, and for a non-work run that stays
// the whole contract. A positive fence selects the fenced control plane — the
// same plane the run's input and stop already use — so a work-bound run can have
// its TURN canceled without ending its process.
type interruptRunRequest struct {
	WorkLeaseFence *int64 `json:"work_lease_fence,omitempty"`
}

// intPtr returns the column as *int64, or nil when the column is NULL (so the DTO
// distinguishes "no exit code yet" / "no pid" from a real 0).
func intPtr(rec model.Record, col string) *int64 {
	if rec.IsNull(col) {
		return nil
	}
	v := rec.Int(col)
	return &v
}

// decodeOptionalJSONBody decodes a request body that MAY be absent, leaving v at its
// zero value when it is. It is deliberately narrow: only a body that is entirely empty
// is tolerated, and anything present is held to decodeJSONBody's full strictness
// (bounded, unknown fields rejected, exactly one document).
//
// It exists because a route can gain a body without breaking the clients that were
// shipped before it had one — POST /templates/{id}/apply is called with no body by every
// generated SDK and by the console. The alternative, requiring the body, would turn a
// widening into a breaking change for a contract that is already published.
func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Body == nil || r.ContentLength == 0 {
		return true
	}
	// Optional: a chunked/unknown-length body that turns out to be empty also
	// keeps v at its zero value.
	if err := api.DecodeRequestBody(w, r, v, api.RequestBodySpec{MaxBytes: 1 << 20, Optional: true}); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody(api.RequestBodyErrorMessage(err, "invalid request body")))
		return false
	}
	return true
}

// toolRequestMaxBytes is the largest request the tools' model API takes: 128 MB on the
// first-party Claude API (https://platform.claude.com/docs/en/api/overview#request-size-limits;
// the cloud platforms take less and answer the tool with their own 413). One message,
// its images included, reaches the model in one request, so no message is larger; the
// engine takes and carries every message up to it.
const toolRequestMaxBytes = 128_000_000

// decodeMessageBody decodes the body of a message to a session: the message, its text
// included, may be as large as one model request (toolRequestMaxBytes). Over it the
// refusal is a 413 that names the limit, not an invalid body.
func decodeMessageBody(w http.ResponseWriter, r *http.Request, v any) bool {
	err := api.DecodeRequestBody(w, r, v, api.RequestBodySpec{MaxBytes: toolRequestMaxBytes})
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
		return true
	case errors.As(err, &tooBig):
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody(messageOverRequest))
	default:
		writeJSON(w, http.StatusBadRequest, errorBody(api.RequestBodyErrorMessage(err, "invalid request body")))
	}
	return false
}

// messageOverRequest is the refusal of a message larger than one model request.
var messageOverRequest = fmt.Sprintf("the message is over the %d MB one request to the model takes", toolRequestMaxBytes/1_000_000)

// decodeJSONBody decodes a bounded JSON request body with unknown-field rejection.
// It writes a 400 and returns false on any decode error.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := api.DecodeRequestBody(w, r, v, api.RequestBodySpec{MaxBytes: 1 << 20}); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody(api.RequestBodyErrorMessage(err, "invalid request body")))
		return false
	}
	return true
}

// And K2 integration left two independent implementations of
// decodeOptionalJSONBody here. The retained version guarded a nil or zero-length
// body before decoding and used errors.Is(err, io.EOF) instead of direct equality
// to recognize wrapped EOF errors. The removed copy covered no additional case.

// runScheduleDTO names the recurring session schedule that started a session.
type runScheduleDTO struct {
	ScheduleID string `json:"schedule_id"`
	Name       string `json:"name"`
}

func runScheduleOf(rec model.Record) *runScheduleDTO {
	id := rec.String(colRunScheduleRef)
	if id == "" {
		return nil
	}
	return &runScheduleDTO{ScheduleID: id, Name: rec.String(colRunScheduleName)}
}
