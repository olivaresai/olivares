// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
)

// The official Codex app-server driver (CLI 0.153.4).
//
// AUTHORITY. Every wire shape here comes from the generated schemas of THAT exact
// CLI, retained with the driver's recorded schemas
// and hashed in the contract check. Nothing is guessed and nothing is copied from
// another version: `initialize`/`initialized`, `account/read`, `thread/start`,
// `thread/resume`, `thread/unsubscribe`, `turn/start`, `turn/steer`,
// `turn/interrupt`, and the six server→client approval surfaces.
//
// WIRE. NDJSON over the owned child's stdio, JSON-RPC 2.0 SEMANTICS but WITHOUT
// the `"jsonrpc":"2.0"` member: JSONRPCRequest.json requires exactly `id` and
// `method`, and the recorded standalone capture of this CLI shows frames with no
// such member. ACP (Grok, next) does carry it — which is why the envelope is a
// field of the shared pump rather than an assumption inside it.
//
// OWNERSHIP. The spawn is always `codex app-server --listen stdio://` as OUR
// child, through the module's Runner with its own process group. There is no
// daemon, no `--remote`, no proxy and no adoption of a running app-server: a
// process we did not create is a process we cannot claim, stop or fence.
//
// EXPERIMENTAL SURFACES ARE NOT CLAIMED. `initialize` declares
// `experimentalApi: false`, and the experimental `item/tool/requestUserInput`
// request is answered with a protocol error rather than synthesized empty
// answers — advertising support in order to fabricate a reply would be a claim
// the product cannot keep.

// Codex environment and argv.
const (
	// envCodexHome is the configuration home variable of the official Codex CLI.
	// It is the Codex counterpart of CLAUDE_CONFIG_DIR and is owned by the profile.
	envCodexHome = driverfacts.CodexConfigHomeEnv
)

// Codex methods, exactly as the installed schemas name them.
const (
	codexMethodInitialize        = "initialize"
	codexMethodInitialized       = "initialized"
	codexMethodAccountRead       = "account/read"
	codexMethodConfigRead        = "config/read"
	codexMethodThreadStart       = "thread/start"
	codexMethodThreadResume      = "thread/resume"
	codexMethodThreadUnsubscribe = "thread/unsubscribe"
	codexMethodTurnStart         = "turn/start"
	codexMethodTurnSteer         = "turn/steer"
	codexMethodTurnInterrupt     = "turn/interrupt"

	codexNotifyTurnStarted   = "turn/started"
	codexNotifyTurnCompleted = "turn/completed"
	codexNotifyTokenUsage    = "thread/tokenUsage/updated"
	codexNotifyRateLimits    = "account/rateLimits/updated"
	// The provider's OWN statement that it lost, and then regained, the ability to
	// authenticate with the model provider. It is what makes readiness revocable
	// instead of a one-shot answer taken at launch.
	codexNotifyAuthRecoveryStarted   = "modelProvider/authRecoveryStarted"
	codexNotifyAuthRecoveryCompleted = "modelProvider/authRecoveryCompleted"
)

// CodexPolicy is the pair of INDEPENDENT controls a Codex thread runs under. They
// are separate on purpose (adjudication, §5.5): `never` on the approval policy
// means "send no approval requests", NOT permission to widen the sandbox.
//
// The zero value is the deny-closed floor this slice launches with — the tightest
// pair the schema offers. Widening either one is an explicit authorization
// decision that belongs to the profile/template plane, not to a default here, and
// it is deliberately NOT derived from Claude's permission_mode: that enum is
// Claude's and means nothing to Codex.
type CodexPolicy struct {
	// Approval is the AskForApproval value. Empty ⇒ "untrusted".
	Approval CodexApprovalPolicy
	// Sandbox is the SandboxMode value. Empty ⇒ "read-only".
	Sandbox string
}

// Codex SandboxMode values (SandboxMode in ThreadStartParams.json).
const (
	CodexSandboxReadOnly       = "read-only"
	CodexSandboxWorkspaceWrite = "workspace-write"
	CodexSandboxDangerFull     = "danger-full-access"
)

// Codex AskForApproval string values. The obsolete `on-failure` is deliberately
// absent: it is not in this CLI's schema and adding it would be an invention.
const (
	CodexApprovalUntrusted = "untrusted"
	CodexApprovalOnRequest = "on-request"
	CodexApprovalNever     = "never"
)

func (p CodexPolicy) approval() CodexApprovalPolicy {
	if p.Approval.isZero() {
		return CodexApprovalPolicy{Mode: CodexApprovalUntrusted}
	}
	return p.Approval
}

func (p CodexPolicy) sandbox() string {
	if p.Sandbox == "" {
		return CodexSandboxReadOnly
	}
	return p.Sandbox
}

// ValidCodexSandbox reports whether s is one of the three schema values.
func ValidCodexSandbox(s string) bool {
	return s == CodexSandboxReadOnly || s == CodexSandboxWorkspaceWrite || s == CodexSandboxDangerFull
}

// codexDriver is the stateless driver; all per-launch state lives in a session.
type codexDriver struct {
	policy CodexPolicy
}

// NewCodexDriver returns the official Codex app-server driver at the deny-closed
// policy floor (approval `untrusted`, sandbox `read-only`).
func NewCodexDriver() ProviderDriver { return codexDriver{} }

// NewCodexDriverWithPolicy returns the driver under an EXPLICITLY authorized pair
// of controls. It exists so widening is a decision somebody made and can be read
// back, never a default that drifted.
func NewCodexDriverWithPolicy(policy CodexPolicy) (ProviderDriver, error) {
	if policy.Sandbox != "" && !ValidCodexSandbox(policy.Sandbox) {
		return nil, errors.New("sessions: codex sandbox must be read-only, workspace-write or danger-full-access")
	}
	if err := policy.approval().validate(); err != nil {
		return nil, err
	}
	return codexDriver{policy: policy}, nil
}

func (codexDriver) Key() string { return providerDriverCodex }
func (codexDriver) ConfigHomeEnv() string {
	facts, _ := driverfacts.Lookup(providerDriverCodex)
	return facts.ConfigHomeEnv
}
func (codexDriver) DefaultProgram() string {
	facts, _ := driverfacts.Lookup(providerDriverCodex)
	return facts.Program
}

// TransportProfile describes the channel this driver's owned child actually
// speaks: the Codex app-server protocol over stdio, bridged in both directions,
// with one operator turn arriving as TEXT (the driver encodes it as that
// provider's own turn method). It is deliberately NOT the Claude stream-json
// contract and deliberately NOT remote-control — neither is a form this driver
// can produce, and this read must not let a console offer them.
func (codexDriver) TransportProfile() DriverTransportProfile {
	return DriverTransportProfile{
		Protocol: protocolCodexAppServer, IO: ioBidirectional, Input: inputText,
	}
}

// LaunchTerms declares what a Codex launch hands its child. The model travels on
// thread/start (and thread/resume) and the effort on every turn/start. The
// permission preset selects Codex's native approval policy and sandbox. A
// configured granular approval policy is retained. The models are discovered by
// probing the credential a profile binds; the driver lists none.
func (codexDriver) LaunchTerms() DriverLaunchTerms {
	return DriverLaunchTerms{
		Model:              TermCarried,
		Effort:             TermCarried,
		PermissionMode:     TermCarried,
		ModelDiscovery:     ModelDiscoveryBoundCredentialProbe,
		BoundModelRequired: true,
	}
}

// codexConfinedArgs turn Codex's own sandbox off where Olivares confines the session. The
// commands Codex runs are then confined apart from it and may not read its home, where its
// shell snapshot would live, so the snapshot, which they could only be refused, is off.
func codexConfinedArgs() []string {
	return []string{"-c", `sandbox_mode="danger-full-access"`, "-c", "features.shell_snapshot=false"}
}

// LaunchArgs is the ONLY operate form: an owned stdio app-server. The daemon,
// proxy and remote forms are not options this driver can produce.
//
// The form itself is declared ONCE, in cliruntime, beside the transport it
// requires (r3): a driver that kept its own copy would let the declaration and
// the launch drift apart without a test going red.
func (d codexDriver) LaunchArgs(l DriverLaunch) []string {
	args := cliruntime.CodexArgs(l.cliRuntimeRequest())
	if d.launchPolicy(l.Preset, l.CodexSandboxFallback).sandbox() == CodexSandboxDangerFull {
		// Full is explicitly authorized, or the bounded native probe established
		// that this host needs the required OS-confinement fallback.
		args = append(codexConfinedArgs(), args...)
	}
	endpoint, providerID := l.BoundProvider.Endpoint, codexBoundProviderID(l.BoundProvider)
	if providerID == "" && l.LocalModelEndpoint != "" {
		endpoint, providerID = l.LocalModelEndpoint, "olivares_ollama"
	}
	if providerID == "" {
		return args
	}
	if l.BoundProvider.Kind != "" {
		// Native table merging retains saved catalog URLs. Disable their startup
		// discovery before they can receive the bound record's credential.
		args = append([]string{"-c", "features.api_key_model_discovery=false", "-c", `cli_auth_credentials_store="ephemeral"`}, args...)
	}
	// Codex ignores overrides to its built-in providers. An owned provider id and
	// direct-argv config pin the endpoint without changing the authorized home.
	provider := `{name="Olivares record",base_url=` + strconv.Quote(endpoint) + `,wire_api="responses",requires_openai_auth=false`
	if l.BoundProvider.Kind != "" {
		provider += `,model_catalog_url=` + strconv.Quote(strings.TrimRight(endpoint, "/")+"/models")
	}
	if providerID != "olivares_ollama" {
		provider += `,env_key="OPENAI_API_KEY"`
	}
	provider += `}`
	return append([]string{"-c", "model_provider=" + strconv.Quote(providerID), "-c", "model_providers." + providerID + "=" + provider}, args...)
}

func codexBoundProviderID(bound BoundProvider) string {
	if bound.Kind == "" {
		return ""
	}
	if bound.Kind == ProviderKindOllama {
		return "olivares_ollama"
	}
	return "olivares_record"
}

func (d codexDriver) OpenSession(cfg DriverSessionConfig) DriverSession {
	s := &codexSession{cfg: cfg, policy: d.launchPolicy(cfg.Preset, cfg.CodexSandboxFallback), pending: map[string]*codexServerRequest{}}
	s.conn = newRPCConn(s.send, false)
	s.conn.onRequest = s.onServerRequest
	s.conn.onNotify = s.onNotification
	return s
}

func (d codexDriver) launchPolicy(preset string, fallback bool) CodexPolicy {
	policy := d.policy
	switch preset {
	case PresetReadOnly:
		policy.Sandbox = CodexSandboxReadOnly
		policy.Approval = CodexApprovalPolicy{Mode: CodexApprovalOnRequest}
	case PresetAsk, PresetEditsOnly, PresetEditsAndCommands:
		policy.Sandbox = CodexSandboxWorkspaceWrite
		policy.Approval = CodexApprovalPolicy{Mode: CodexApprovalUntrusted}
	case PresetFull:
		// The runtime admitted full only with the launcher's current run-admin
		// authority. Live tenant policy still answers each native approval.
		policy.Sandbox = CodexSandboxDangerFull
		policy.Approval = CodexApprovalPolicy{Mode: CodexApprovalUntrusted}
	}
	if fallback {
		policy.Sandbox = CodexSandboxDangerFull
	}
	if d.policy.Approval.Granular != nil {
		policy.Approval = d.policy.Approval
	}
	return policy
}

// codexSession is one owned conversation over one owned app-server child.
type codexSession struct {
	cfg    DriverSessionConfig
	policy CodexPolicy
	conn   *rpcConn

	mu              sync.Mutex
	catalogRequests map[string]struct{}
	configReadID    string
	threadID        string
	turnID          string
	// authState is the readiness the handshake read, and the input gate: a
	// required one refuses every message. reportedAuth is what the run row was last
	// told. What the provider says during the run moves only reportedAuth, so the
	// next message is still sent and judged by its own result: the person may have
	// signed in again, and Stop + Resume must not be the only way back.
	authState    string
	reportedAuth string
	// model and modelProvider are what the thread answer named: the model its
	// usage is metered on, and who serves it (what a list price is looked up under).
	model, modelProvider string
	// nextModel and nextEffort override the model/effort sent on the next turn/start
	// after a live mid-session hot switch (LiveSettingsSession).
	nextModel, nextEffort string
	// earlierUsage is a resumed thread's earlier total that arrived before the
	// handshake bound the thread; the handshake hands it over as the baseline.
	earlierUsage *modelUsage
	// turnSent is set once this launch has sent a turn. A total reported before it
	// is not this launch's spending (a resumed thread's earlier total); priorTurns
	// are the turns such totals named (bounded like finished), so the same total
	// repeated later is not credited either.
	turnSent   bool
	priorTurns []string
	// usageUnreadSaid: an unreadable usage report has been reported once already.
	usageUnreadSaid bool
	// limitWindows are the account's primary and secondary windows as Codex last
	// reported them (driver_codex_limit.go).
	limitWindows [2]codexRateLimitWindow
	// Native plan notifications also cover Code Mode's nested update_plan calls,
	// whose arguments need not be persisted in the rollout. Only the latest plan
	// is held with this already-owned live conversation; no second store.
	activityPlan           []activityTodo
	activityPlanAt         time.Time
	activityPlanSeen       bool
	activityPlanUnreadable int
	pending                map[string]*codexServerRequest
	approvalFacts          map[string]codexApprovalFacts
	closed                 bool
	// finished holds turn ids whose completion arrived BEFORE we had recorded them
	// as active. A fast provider can answer turn/start and complete the turn in the
	// same breath, and the two are processed by different goroutines: the response
	// unblocks the caller, the notification runs on the pump. Without this the
	// completion would clear nothing and the caller would then mark a finished turn
	// active — leaving the session convinced a turn is in flight for ever, refusing
	// every later input as "steer" on a turn that no longer exists. Bounded: a turn
	// id is only interesting until its own start returns.
	finished []string
}

// codexFinishedTurnMemory bounds the ids above. It only ever needs to cover turns
// whose start response has not been read yet, so a handful is generous.
const codexFinishedTurnMemory = 16

// --- wire types (exactly the installed schemas) ------------------------------

type codexClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type codexInitializeCapabilities struct {
	// ExperimentalAPI stays false: a stable-only driver does not receive
	// experimental methods and fields, and therefore never advertises them.
	ExperimentalAPI bool `json:"experimentalApi"`
}

type codexInitializeParams struct {
	ClientInfo   codexClientInfo             `json:"clientInfo"`
	Capabilities codexInitializeCapabilities `json:"capabilities"`
}

type codexAccountReadParams struct {
	// RefreshToken false is the supported LOCAL status read: it must not trigger a
	// refresh flow as a side effect of asking whether we are authenticated.
	RefreshToken bool `json:"refreshToken"`
}

type codexAccountReadResponse struct {
	Account            json.RawMessage `json:"account"`
	RequiresOpenaiAuth bool            `json:"requiresOpenaiAuth"`
}

type codexConfigReadParams struct {
	Cwd           *string `json:"cwd,omitempty"`
	IncludeLayers bool    `json:"includeLayers"`
}

type codexConfigReadResponse struct {
	Config struct {
		Model string `json:"model"`
	} `json:"config"`
}

type codexThreadStartParams struct {
	ServiceTier    *string             `json:"serviceTier,omitempty"`
	Cwd            *string             `json:"cwd,omitempty"`
	ApprovalPolicy CodexApprovalPolicy `json:"approvalPolicy"`
	Sandbox        string              `json:"sandbox"`
	Model          *string             `json:"model,omitempty"`
	ModelProvider  *string             `json:"modelProvider,omitempty"`
}

type codexThreadResumeParams struct {
	ServiceTier *string `json:"serviceTier,omitempty"`
	ThreadID    string  `json:"threadId"`
	// ExcludeTurns keeps the stored history out of the answer. The driver never reads
	// it (earlier turns arrive as notifications), and it lists every image a person
	// attached as a data URL: one 900 KiB screenshot makes a 1.2 MB line, which the
	// pump ends the session for (measured on codex-cli 0.162.1).
	ExcludeTurns   bool                `json:"excludeTurns"`
	Cwd            *string             `json:"cwd,omitempty"`
	ApprovalPolicy CodexApprovalPolicy `json:"approvalPolicy"`
	Sandbox        string              `json:"sandbox"`
	Model          *string             `json:"model,omitempty"`
	ModelProvider  *string             `json:"modelProvider,omitempty"`
}

// codexThread is the subset of Thread this driver reads. `parentThreadId` and
// `agentRole` are read for ONE reason: a subagent thread must never be bound as
// this launch's conversation.
type codexThread struct {
	ID             string  `json:"id"`
	ParentThreadID *string `json:"parentThreadId"`
	AgentRole      *string `json:"agentRole"`
}

type codexThreadResponse struct {
	Thread        codexThread `json:"thread"`
	ModelProvider string      `json:"modelProvider"`
	// Model, ApprovalPolicy and Sandbox are what Codex says this thread runs
	// under: the model its usage is metered on, and its mode (runtime_tool_mode.go).
	// The approval policy is a word or a {"granular":{…}} object.
	Model          string          `json:"model"`
	ServiceTier    *string         `json:"serviceTier"`
	ApprovalPolicy json.RawMessage `json:"approvalPolicy"`
	Sandbox        struct {
		Type string `json:"type"`
	} `json:"sandbox"`
}

// toolMode is Codex's own mode for the thread, "on-request · workspaceWrite", or
// "" when its answer names neither.
func (r codexThreadResponse) toolMode() string {
	var approval string
	if json.Unmarshal(r.ApprovalPolicy, &approval) != nil {
		var granular struct {
			Granular json.RawMessage `json:"granular"`
		}
		if json.Unmarshal(r.ApprovalPolicy, &granular) == nil && len(granular.Granular) > 0 {
			approval = "granular"
		}
	}
	var words []string
	for _, w := range []string{toolModeValue(approval), toolModeValue(r.Sandbox.Type)} {
		if w != "" {
			words = append(words, w)
		}
	}
	return strings.Join(words, " · ")
}

// codexUserInput is a text, image or skill block (codex-cli 0.162.1 UserInput schema).
type codexUserInput struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
}

type codexUserInputText = codexUserInput

type codexTurnStartParams struct {
	ThreadID string               `json:"threadId"`
	Input    []codexUserInputText `json:"input"`
	Model    *string              `json:"model,omitempty"`
	Effort   *string              `json:"effort,omitempty"`
}

type codexTurnSteerParams struct {
	ThreadID       string               `json:"threadId"`
	ExpectedTurnID string               `json:"expectedTurnId"`
	Input          []codexUserInputText `json:"input"`
}

type codexTurnInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

type codexThreadUnsubscribeParams struct {
	ThreadID string `json:"threadId"`
}

type codexTurn struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type codexTurnStartResponse struct {
	Turn codexTurn `json:"turn"`
}

type codexTurnSteerResponse struct {
	TurnID string `json:"turnId"`
}

// codexTurnCompletedNotification is also the shape of turn/started.
type codexTurnCompletedNotification struct {
	ThreadID string    `json:"threadId"`
	Turn     codexTurn `json:"turn"`
}

// --- session ------------------------------------------------------------------

// Keep the config/read identity before sending: its reply can contain saved
// provider secrets, even with includeLayers=false. The bridge projects that one
// response before any attach, recording or protocol consumer sees it.
func (s *codexSession) send(ctx context.Context, data []byte) error {
	var request requestOut
	if json.Unmarshal(data, &request) == nil && request.Method == "skills/list" {
		s.mu.Lock()
		if len(s.catalogRequests) >= maxAbandonedCommandRequests {
			s.mu.Unlock()
			return &runErr{http.StatusGatewayTimeout, "Codex has not answered its earlier catalog requests"}
		}
		if s.catalogRequests == nil {
			s.catalogRequests = map[string]struct{}{}
		}
		s.catalogRequests[strconv.FormatInt(request.ID, 10)] = struct{}{}
		s.mu.Unlock()
		// A menu caller may leave during a partial write. Finish this protocol
		// line under its own bounded deadline, as askClaudeCommands does.
		deadline := time.Now().Add(toolCommandsWait)
		sendCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
		defer cancel()
		return s.cfg.Send(sendCtx, data)
	}
	if request.Method == codexMethodConfigRead {
		s.mu.Lock()
		s.configReadID = strconv.FormatInt(request.ID, 10)
		s.mu.Unlock()
	}
	return s.cfg.Send(ctx, data)
}

func (s *codexSession) projectProfileModelResponse(data []byte) []byte {
	s.mu.Lock()
	id := s.configReadID
	s.mu.Unlock()
	if id == "" {
		return data
	}
	var frame struct {
		ID, Method, Result, Error json.RawMessage
	}
	decodeErr := json.Unmarshal(data, &frame)
	if decodeErr == nil && ((len(frame.Method) != 0 && string(frame.Method) != "null" && string(frame.Method) != `""`) || string(frame.ID) != id) {
		return data
	}
	if decodeErr == nil {
		// This is the one reply; later stdout is no longer config/read's.
		s.mu.Lock()
		if s.configReadID == id {
			s.configReadID = ""
		}
		s.mu.Unlock()
	}
	var model codexConfigReadResponse
	var reply any = responseOut{ID: frame.ID, Result: &model}
	if decodeErr != nil || (len(frame.Error) != 0 && string(frame.Error) != "null") || json.Unmarshal(frame.Result, &model) != nil {
		// Native errors or an unterminated EOF prefix can quote saved values.
		reply = errorOut{ID: json.RawMessage(id), Error: rpcError{Code: -32603, Message: "Codex's configured model could not be read"}}
	}
	projected, _ := json.Marshal(reply)
	return projected
}

func (s *codexSession) Deliver(frame OutputFrame) {
	if frame.Stream != streamStdout {
		return
	}
	s.conn.deliver(frame.Data)
}

// Handshake runs the owned sequence and returns the ONE nomination this launch is
// entitled to: the correlated root response to its own thread/start or the EXACT
// thread/resume it asked for.
func (s *codexSession) Handshake(ctx context.Context) (DriverHandshake, error) {
	if _, err := s.conn.call(ctx, codexMethodInitialize, codexInitializeParams{
		ClientInfo:   codexClientInfo{Name: s.cfg.ClientName, Version: s.cfg.ClientVersion},
		Capabilities: codexInitializeCapabilities{ExperimentalAPI: false},
	}, s.cfg.CallTimeout); err != nil {
		return DriverHandshake{}, codexHandshakeErr("initialize", err)
	}
	// The documented handshake completes with this notification; nothing is sent
	// before it, so no method can be attempted on a half-initialized peer.
	if err := s.conn.notify(ctx, codexMethodInitialized, nil); err != nil {
		return DriverHandshake{}, codexHandshakeErr("initialized", err)
	}

	state := AuthStateUnknown
	if raw, err := s.conn.call(ctx, codexMethodAccountRead, codexAccountReadParams{RefreshToken: false}, s.cfg.CallTimeout); err != nil {
		// A readiness we could not read stays UNKNOWN. It is not "ready", and it is
		// not a launch failure either: the process and the conversation are separate
		// planes from authentication.
		s.warn("sessions: could not read the provider account status; authentication readiness stays unknown")
	} else {
		state = codexAuthStateFrom(raw)
	}
	s.setAuthState(state)

	var raw json.RawMessage
	var err error
	cwd := codexOptionalString(s.cfg.WorkDir)
	model := codexOptionalString(s.cfg.Model)
	providerID := codexBoundProviderID(s.cfg.BoundProvider)
	modelProvider := codexOptionalString(providerID)
	if model == nil && providerID != "" && (codexDriver{}).LaunchTerms().BoundModelRequired && strings.TrimSpace(s.cfg.ResumeConversationID) == "" {
		// Bound catalogs cannot discover a default. Let the native tool resolve
		// its profile layers, then carry that configured model explicitly. Resume
		// keeps the stored conversation's model when none was selected here.
		config, err := s.conn.call(ctx, codexMethodConfigRead, codexConfigReadParams{
			Cwd: cwd, IncludeLayers: false,
		}, s.cfg.CallTimeout)
		if err != nil {
			return DriverHandshake{}, codexHandshakeErr("profile model read", err)
		}
		var reply codexConfigReadResponse
		if err := json.Unmarshal(config, &reply); err != nil {
			return DriverHandshake{}, &runErr{http.StatusBadGateway, "Codex's configured model could not be read"}
		}
		model = codexOptionalString(reply.Config.Model)
		if model == nil {
			return DriverHandshake{}, &runErr{http.StatusConflict, "Choose a model in New session, pass --model, or set one in its Codex profile configuration before starting it"}
		}
	}
	if resume := strings.TrimSpace(s.cfg.ResumeConversationID); resume != "" {
		raw, err = s.conn.call(ctx, codexMethodThreadResume, codexThreadResumeParams{
			ServiceTier: codexOptionalString(s.cfg.ServiceTier),
			ThreadID:    resume, ExcludeTurns: true, Cwd: cwd, ApprovalPolicy: s.policy.approval(), Sandbox: s.policy.sandbox(), Model: model, ModelProvider: modelProvider,
		}, s.cfg.CallTimeout)
		if err != nil {
			// REFUSE. A resume that failed is not an invitation to start a different
			// conversation: that would silently hand the operator a new thread under
			// the name of the one they asked to continue.
			return DriverHandshake{}, refusalWithCause(&runErr{
				http.StatusConflict,
				"the provider could not resume the stored conversation for this session; refusing to start a different one",
			}, err)
		}
	} else {
		raw, err = s.conn.call(ctx, codexMethodThreadStart, codexThreadStartParams{
			ServiceTier: codexOptionalString(s.cfg.ServiceTier),
			Cwd:         cwd, ApprovalPolicy: s.policy.approval(), Sandbox: s.policy.sandbox(), Model: model, ModelProvider: modelProvider,
		}, s.cfg.CallTimeout)
		if err != nil {
			return DriverHandshake{}, codexHandshakeErr("thread/start", err)
		}
	}
	var resp codexThreadResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return DriverHandshake{}, &runErr{http.StatusBadGateway, "the provider's conversation response could not be read"}
	}
	if providerID != "" && resp.ModelProvider != providerID {
		return DriverHandshake{}, &runErr{http.StatusConflict, "Codex did not confirm this session's bound provider; refusing to send input"}
	}
	id := strings.TrimSpace(resp.Thread.ID)
	if s.cfg.ServiceTier != "" && (resp.ServiceTier == nil || *resp.ServiceTier != s.cfg.ServiceTier) {
		return DriverHandshake{}, &runErr{http.StatusConflict, "Codex did not apply the requested service tier; refusing to send input"}
	}
	if id == "" {
		return DriverHandshake{}, &runErr{http.StatusBadGateway, "the provider's conversation response carried no thread id"}
	}
	if codexIsSubagentThread(resp.Thread) {
		// A subagent/forked thread is somebody else's conversation. Binding it would
		// give this run authority over a process tree it does not own.
		return DriverHandshake{}, &runErr{http.StatusBadGateway, "the provider nominated a subagent conversation; refusing to bind it to this session"}
	}
	if resume := strings.TrimSpace(s.cfg.ResumeConversationID); resume != "" && id != resume {
		return DriverHandshake{}, &runErr{
			http.StatusConflict,
			"the provider resumed a different conversation than the one stored for this session; refusing it",
		}
	}
	s.mu.Lock()
	s.threadID = id
	s.model, s.modelProvider = modelRefValue(resp.Model), modelRefValue(resp.ModelProvider)
	if s.cfg.BoundProvider.Kind == ProviderKindOpenAI {
		// Codex names the alias the engine configured (confirmed above). A record of
		// OpenAI's own kind is priced as OpenAI, at any https base_url (a proxy in
		// front of OpenAI bills OpenAI's prices); a compatible or local server is an
		// openai_compatible or ollama record and keeps the alias, which no price
		// table carries.
		s.modelProvider = ProviderKindOpenAI
	}
	earlier := s.earlierUsage
	s.earlierUsage = nil
	s.mu.Unlock()
	if earlier != nil && s.cfg.OnUsage != nil {
		s.cfg.OnUsage(s.usageReport(*earlier), false)
	}
	return DriverHandshake{ConversationID: id, AuthState: state, ToolMode: resp.toolMode()}, nil
}

// Input starts a turn when the conversation is idle, or STEERS the active one.
// It never opens a second concurrent turn on the same conversation.
//
// ⛔ THE TURN IS PUBLISHED FROM THE PUMP, NOT FROM HERE. The response to
// turn/start authorizes the very requests the provider may send on the next line
// of the same stream, so the turn it establishes has to be recorded before that
// line is judged. `callInOrder` runs the hook on the pump goroutine, in stream
// order; this goroutine then only reports the outcome. Recording it here instead
// was the measured false-refusal: ten of ten valid same-turn approvals canceled.
func (s *codexSession) Input(ctx context.Context, text string) (bool, error) {
	return s.InputImages(ctx, text, nil)
}

// InputImages is Input for a turn that carries images, which the app-server takes as
// image blocks beside the text (imageInputSession).
func (s *codexSession) InputImages(ctx context.Context, text string, images []turnImage) (bool, error) {
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return false, badRequest("input text is required for a provider-driven session")
	}
	s.mu.Lock()
	thread, turn := s.threadID, s.turnID
	s.mu.Unlock()
	if thread == "" {
		return false, conflictErr("the provider conversation is not bound yet")
	}
	input := make([]codexUserInput, 0, len(images)+1)
	for _, img := range images {
		input = append(input, codexUserInput{Type: "image", URL: "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data)})
	}
	if strings.TrimSpace(text) != "" {
		input = append(input, codexUserInput{Type: "text", Text: text})
	}
	// Resolve /name against this child's current enabled skills. Never accept
	// a path from the console or fall back to plain text when discovery fails.
	if words := strings.Fields(text); len(words) > 0 && strings.HasPrefix(words[0], "/") {
		name := strings.TrimPrefix(words[0], "/")
		if validToolCommandName(name) && !strings.Contains(name, "/") {
			commands, _, err := s.commandCatalog(ctx)
			if err != nil {
				return false, err
			}
			for _, command := range commands {
				if command.Name != name {
					continue
				}
				if command.codexSkillPath == "" {
					return false, &runErr{http.StatusBadGateway, "Codex did not report the skill's path"}
				}
				input = append(input, codexUserInput{Type: "skill", Name: name, Path: command.codexSkillPath})
				break
			}
		}
	}
	// Before the request: the turn's usage can be read before its answer is.
	s.mu.Lock()
	s.turnSent = true
	s.mu.Unlock()
	if turn == "" {
		s.mu.Lock()
		turnModel := s.nextModel
		turnEffort := s.nextEffort
		if turnEffort == "" {
			turnEffort = s.cfg.Effort
		}
		s.mu.Unlock()
		raw, err := s.conn.callInOrder(ctx, codexMethodTurnStart, codexTurnStartParams{
			ThreadID: thread, Input: input, Model: codexOptionalString(turnModel), Effort: codexOptionalString(turnEffort),
		}, s.cfg.CallTimeout, func(result json.RawMessage) {
			if turnModel != "" {
				s.mu.Lock()
				s.model = modelRefValue(turnModel)
				s.mu.Unlock()
			}
			var started codexTurnStartResponse
			if json.Unmarshal(result, &started) == nil && started.Turn.ID != "" {
				s.setActiveTurn(started.Turn.ID, started.Turn.Status)
			}
		})
		// From the moment the request was written the frame has crossed: whatever
		// happens next, the caller cannot be told nothing was attempted.
		if err != nil {
			return true, codexTurnErr("start", err)
		}
		var resp codexTurnStartResponse
		if err := json.Unmarshal(raw, &resp); err != nil || resp.Turn.ID == "" {
			return true, &runErr{http.StatusBadGateway, "the provider's turn response carried no turn id"}
		}
		return true, nil
	}
	_, err := s.conn.callInOrder(ctx, codexMethodTurnSteer, codexTurnSteerParams{
		ThreadID: thread, ExpectedTurnID: turn, Input: input,
	}, s.cfg.CallTimeout, func(result json.RawMessage) {
		var steered codexTurnSteerResponse
		if json.Unmarshal(result, &steered) == nil && steered.TurnID != "" {
			s.setActiveTurn(steered.TurnID, "")
		}
	})
	if err != nil {
		// The provider refused to steer (the turn moved on, or it is not steerable).
		// That is a conflict on THIS input, not a reason to open a second turn.
		return true, codexTurnErr("steer", err)
	}
	return true, nil
}

func (s *codexSession) LiveSettingsCapabilities() LiveSettingsCapabilities {
	return LiveSettingsCapabilities{Model: true, Effort: true}
}

// ApplyLiveSettings updates the model and/or reasoning effort applied to the next Codex
// turn/start without restarting the app-server process. s.model is updated only when the
// next turn starts so any in-flight turn stays metered on the model it ran under.
func (s *codexSession) ApplyLiveSettings(_ context.Context, req LiveSettingsRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.threadID == "" {
		return conflictErr("the provider conversation is not bound yet")
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		s.nextModel = model
	}
	if effort := strings.TrimSpace(req.Effort); effort != "" {
		s.nextEffort = effort
	}
	return nil
}

// Interrupt cancels the ACTIVE turn and leaves the owned process alive. Pending
// approvals are canceled with THEIR OWN method's codec first, so the child is
// never left waiting on a request whose turn no longer exists.
//
// ⛔ THE TWO GUARDS BELOW ARE THE ONLY PRE-EFFECT ANSWERS, and that is why they
// return false. From cancelPendingApprovals onwards bytes may already be on the
// child's stdin — each canceled approval is a response frame written before the
// interrupt request is — so no later failure may be reported as "nothing was
// attempted". Over-reporting the attempt is the safe direction: it records an
// ambiguity for something that may have been clean, where the opposite would
// record a clean refusal for something that may have landed.
func (s *codexSession) Interrupt(ctx context.Context) (bool, error) {
	s.mu.Lock()
	thread, turn := s.threadID, s.turnID
	s.mu.Unlock()
	if thread == "" {
		return false, conflictErr("the provider conversation is not bound yet")
	}
	if turn == "" {
		return false, conflictErr("there is no active provider turn to interrupt")
	}
	s.cancelPendingApprovals(ctx)
	if _, err := s.conn.call(ctx, codexMethodTurnInterrupt, codexTurnInterruptParams{
		ThreadID: thread, TurnID: turn,
	}, s.cfg.CallTimeout); err != nil {
		return true, codexTurnErr("interrupt", err)
	}
	s.clearTurn(turn)
	return true, nil
}

// Shutdown is the BOUNDED graceful half of a terminal stop: cancel an in-flight
// turn and unsubscribe from the thread. It does not, and cannot, end the process
// — the process group teardown does that, and it is the caller's next act.
func (s *codexSession) Shutdown(ctx context.Context) {
	s.mu.Lock()
	thread, turn := s.threadID, s.turnID
	s.mu.Unlock()
	if thread == "" {
		return
	}
	s.cancelPendingApprovals(ctx)
	if turn != "" {
		if _, err := s.conn.call(ctx, codexMethodTurnInterrupt, codexTurnInterruptParams{
			ThreadID: thread, TurnID: turn,
		}, s.cfg.CallTimeout); err == nil {
			s.clearTurn(turn)
		}
	}
	// thread/unsubscribe releases the subscription; the standalone probe showed it
	// does NOT kill the OS process, which is exactly why the teardown still runs.
	_, _ = s.conn.call(ctx, codexMethodThreadUnsubscribe, codexThreadUnsubscribeParams{ThreadID: thread}, s.cfg.CallTimeout)
}

func (s *codexSession) AuthState() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authState == "" {
		return AuthStateUnknown
	}
	return s.authState
}

func (s *codexSession) ActiveTurn() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnID
}

func (s *codexSession) ConversationID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.threadID
}

func (s *codexSession) Close(err error) {
	s.mu.Lock()
	s.closed = true
	pending := s.pending
	s.pending = map[string]*codexServerRequest{}
	s.mu.Unlock()
	for _, req := range pending {
		req.stop()
	}
	s.conn.close(err)
}

// onNotification handles the notifications that move the TURN and AUTHENTICATION
// planes. Nothing here may nominate a conversation: a notification is addressed to
// nobody in particular, and a subagent or another client produces the same shape.
func (s *codexSession) onNotification(method string, params json.RawMessage) {
	switch method {
	case "turn/plan/updated":
		s.observeActivityPlan(params)
	case "skills/changed":
		if s.cfg.OnCommandsChanged != nil {
			s.cfg.OnCommandsChanged()
		}
	case "item/started":
		s.observeApprovalItem(params)
	case "item/completed":
		var item struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Item     struct {
				ID string `json:"id"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &item) == nil {
			s.mu.Lock()
			if item.ThreadID == s.threadID && item.TurnID == s.turnID {
				delete(s.approvalFacts, item.Item.ID)
			}
			s.mu.Unlock()
		}
	case codexNotifyTurnStarted:
		// A turn no input of ours asked for, which Codex begins while a goal goes on, is
		// this conversation's running turn too: the session works, an interrupt has a turn
		// to end, and what it spends is this launch's.
		var n codexTurnCompletedNotification
		if err := json.Unmarshal(params, &n); err != nil || n.Turn.ID == "" || s.foreignConversation(n.ThreadID) {
			return
		}
		s.mu.Lock()
		s.turnSent = true
		s.mu.Unlock()
		s.setActiveTurn(n.Turn.ID, n.Turn.Status)
	case codexNotifyTurnCompleted:
		var n codexTurnCompletedNotification
		if err := json.Unmarshal(params, &n); err != nil {
			return
		}
		if s.foreignConversation(n.ThreadID) {
			return // a turn of another conversation completes nothing of ours
		}
		// A completed turn ends the TURN, not the run and not the process: the same
		// owned child accepts another input immediately.
		s.clearTurn(n.Turn.ID)
		s.reportTurnLimit(params)
	case codexNotifyRateLimits:
		s.observeRateLimits(params)
	case codexNotifyTokenUsage:
		s.observeTokenUsage(params)
	case codexNotifyAuthRecoveryStarted:
		// The provider says it is recovering its model-provider authentication, so
		// whatever `account/read` answered at launch is no longer true. Readiness is
		// an OBSERVATION and it is revocable: a launch-time "ready" that could never
		// go back would be the "a home path is proof of an account" mistake with a
		// timestamp on it.
		var n codexAuthRecoveryNotification
		if err := json.Unmarshal(params, &n); err != nil || s.foreignConversation(n.ThreadID) {
			return
		}
		s.reportAuthState(AuthStateRequired)
	case codexNotifyAuthRecoveryCompleted:
		var n codexAuthRecoveryNotification
		if err := json.Unmarshal(params, &n); err != nil || s.foreignConversation(n.ThreadID) {
			return
		}
		// Recovery COMPLETED is not the same statement as "authenticated": it says the
		// attempt finished. Ask again rather than assume, off the pump goroutine so a
		// notification never blocks the stream it arrived on.
		go s.refreshAuthState()
	}
}

// codexTokenUsageNotification is thread/tokenUsage/updated: Codex's running total
// for the thread. Only the counts are read. Input counts the cached part
// (measured: totalTokens = inputTokens + outputTokens), output counts reasoning.
type codexTokenUsageNotification struct {
	ThreadID   string `json:"threadId"`
	TurnID     string `json:"turnId"`
	TokenUsage struct {
		Total struct {
			InputTokens           int64 `json:"inputTokens"`
			CachedInputTokens     int64 `json:"cachedInputTokens"`
			CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
			OutputTokens          int64 `json:"outputTokens"`
		} `json:"total"`
	} `json:"tokenUsage"`
}

// observeTokenUsage hands this conversation's running total to the runtime, under
// the model the thread answer named.
func (s *codexSession) observeTokenUsage(params json.RawMessage) {
	var n codexTokenUsageNotification
	if err := json.Unmarshal(params, &n); err != nil || n.ThreadID == "" {
		// Said once: a report whose shape changed would otherwise leave every
		// session reading "the tool reported nothing".
		s.mu.Lock()
		first := !s.usageUnreadSaid
		s.usageUnreadSaid = true
		s.mu.Unlock()
		if first {
			s.warn("sessions: a Codex usage report could not be read; this session's tokens and cost are not recorded from it", "run_ref", s.cfg.RunRef)
		}
		return
	}
	if s.cfg.OnUsage == nil {
		return
	}
	t := n.TokenUsage.Total
	u := modelUsage{
		InputTokens:         max(0, t.InputTokens-t.CachedInputTokens-t.CacheWriteInputTokens),
		CacheReadTokens:     max(0, t.CachedInputTokens),
		CacheCreationTokens: max(0, t.CacheWriteInputTokens),
		OutputTokens:        max(0, t.OutputTokens),
	}
	if u.empty() {
		return
	}
	s.mu.Lock()
	if s.threadID == "" {
		// A resumed thread reports its earlier total right after the thread/resume
		// answer, which can be before the handshake has bound the thread and read
		// its model. Only the exact conversation being resumed is kept, for the
		// handshake to hand over.
		if n.ThreadID == strings.TrimSpace(s.cfg.ResumeConversationID) {
			s.earlierUsage = &u
			if n.TurnID != "" {
				s.priorTurns = append(s.priorTurns, n.TurnID)
			}
		}
		s.mu.Unlock()
		return
	}
	if n.ThreadID != s.threadID {
		s.mu.Unlock()
		return // another thread's total (a subagent's) is not this run's
	}
	own := s.turnSent && !slices.Contains(s.priorTurns, n.TurnID)
	if !s.turnSent && n.TurnID != "" && !slices.Contains(s.priorTurns, n.TurnID) {
		s.priorTurns = append(s.priorTurns, n.TurnID)
		if len(s.priorTurns) > codexFinishedTurnMemory {
			s.priorTurns = s.priorTurns[len(s.priorTurns)-codexFinishedTurnMemory:]
		}
	}
	s.mu.Unlock()
	s.cfg.OnUsage(s.usageReport(u), own)
}

// usageReport is a thread total as the usage the runtime credits, under the
// thread's model (no model named: credited as "not reported").
func (s *codexSession) usageReport(u modelUsage) resultUsage {
	s.mu.Lock()
	model, provider := s.model, s.modelProvider
	s.mu.Unlock()
	if model == "" {
		return resultUsage{Fallback: u, Reported: true, Provider: provider}
	}
	return resultUsage{Models: map[string]modelUsage{model: u}, Reported: true, Provider: provider}
}

// codexAuthRecoveryNotification is the shared shape of the two recovery
// notifications. Only the conversation is read: the message is provider text and
// never reaches a row, a log or an API answer.
type codexAuthRecoveryNotification struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

func (s *codexSession) foreignConversation(threadID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return threadID != s.threadID
}

// refreshAuthState re-reads the LOCAL account status and republishes readiness.
func (s *codexSession) refreshAuthState() {
	ctx, cancel := context.WithTimeout(context.Background(), s.callTimeout())
	defer cancel()
	raw, err := s.conn.call(ctx, codexMethodAccountRead, codexAccountReadParams{RefreshToken: false}, s.callTimeout())
	if err != nil {
		// We could not ask. That is not "ready" and it is not "required" either.
		s.reportAuthState(AuthStateUnknown)
		return
	}
	s.reportAuthState(codexAuthStateFrom(raw))
}

func (s *codexSession) callTimeout() time.Duration {
	if s.cfg.CallTimeout > 0 {
		return s.cfg.CallTimeout
	}
	return defaultDriverCallTimeout
}

// setAuthState records the handshake's readiness, the input gate, and publishes it.
func (s *codexSession) setAuthState(state string) {
	s.mu.Lock()
	s.authState = state
	s.mu.Unlock()
	s.reportAuthState(state)
}

// reportAuthState publishes a readiness CHANGE to the runtime, which persists it
// on the run row, without moving the input gate. Only a change is published: a
// re-read that confirms what the row already says is not news.
func (s *codexSession) reportAuthState(state string) {
	s.mu.Lock()
	changed := s.reportedAuth != state
	s.reportedAuth = state
	s.mu.Unlock()
	if changed && s.cfg.OnAuthState != nil {
		s.cfg.OnAuthState(state)
	}
}

func (s *codexSession) setActiveTurn(id, status string) {
	if status == "completed" || status == "interrupted" || status == "failed" {
		return // already finished when we read the response
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, done := range s.finished {
		if done == id {
			return // it already ended; a response that names it does not resurrect it
		}
	}
	s.turnID = id
}

// clearTurn ends a turn and REMEMBERS that it ended.
//
// Remembering is the load-bearing half. A turn id is unique and a finished turn
// can never become the active one again, but the response that names it is read
// on the CALLER's goroutine while the notification that ends it arrives on the
// pump — so a start (or a steer) can record an id the pump has already retired,
// in either order. Clearing alone fixed one ordering and left the other: a
// completion between a steer's response and the caller writing it back
// re-activated a turn that was over, and every later input became a steer on a
// turn the provider no longer had.
func (s *codexSession) clearTurn(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || s.turnID == id {
		s.turnID = ""
		s.approvalFacts = nil
	}
	if id == "" {
		return
	}
	for _, done := range s.finished {
		if done == id {
			return
		}
	}
	s.finished = append(s.finished, id)
	if len(s.finished) > codexFinishedTurnMemory {
		s.finished = s.finished[len(s.finished)-codexFinishedTurnMemory:]
	}
}

func (s *codexSession) warn(msg string, args ...any) {
	if s.cfg.Warn != nil {
		s.cfg.Warn(msg, args...)
	}
}

// codexAuthStateFrom maps the account/read answer onto the readiness plane.
//
//   - an account object ⇒ ready (saved ChatGPT OAuth, or an API-key account);
//   - no account and requiresOpenaiAuth ⇒ required (the empty-home probe's answer);
//   - no account and NOT requiresOpenaiAuth ⇒ ready, which is the legitimate
//     answer of an explicitly authorized custom provider. It is only reachable
//     under a profile whose authentication source was authorized, so "the server
//     says no OpenAI auth is needed" is a statement about a configuration
//     somebody chose, not an ambient default.
func codexAuthStateFrom(raw json.RawMessage) string {
	var resp codexAccountReadResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return AuthStateUnknown
	}
	if len(resp.Account) > 0 && string(resp.Account) != "null" {
		return AuthStateReady
	}
	if resp.RequiresOpenaiAuth {
		return AuthStateRequired
	}
	return AuthStateReady
}

// codexIsSubagentThread reports a thread that belongs to a spawned subagent.
func codexIsSubagentThread(t codexThread) bool {
	return (t.ParentThreadID != nil && strings.TrimSpace(*t.ParentThreadID) != "") ||
		(t.AgentRole != nil && strings.TrimSpace(*t.AgentRole) != "")
}

func codexOptionalString(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return &v
}

// codexHandshakeErr keeps provider text out of the API answer: an app-server
// error message can echo a path or an argument, and this one crosses to a client.
func codexHandshakeErr(step string, err error) error {
	var re *runErr
	if errors.As(err, &re) {
		return re
	}
	if errors.Is(err, errRPCClosed) {
		return refusalWithCause(&runErr{http.StatusBadGateway, "the owned provider process ended during " + step}, err)
	}
	return refusalWithCause(&runErr{http.StatusBadGateway, "the provider refused " + step + " for this launch" + toolReasonInLog}, err)
}

func codexTurnErr(step string, err error) error {
	var re *runErr
	if errors.As(err, &re) {
		return re
	}
	if errors.Is(err, errRPCClosed) {
		return &runErr{http.StatusConflict, "the owned provider process is no longer accepting input"}
	}
	return conflictErr("the provider refused to " + step + " a turn on this conversation")
}
