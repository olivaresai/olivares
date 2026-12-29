// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// Provider AUTHENTICATION source and readiness (CORRECTED-CONTRACT §5).
//
// Two things are kept apart here that are easy to conflate, and conflating them
// is what the ratified clauses exist to stop:
//
//   - the SOURCE is an authorization: which of two explicitly authorized ways
//     this profile's child obtains its provider identity. It is non-secret, it is
//     resolved and persisted BEFORE the launch intent, the gates and the
//     reservation, and it travels in the K4 dispatch digest so the same dispatch
//     key with another source is a conflict rather than a replay.
//   - the READINESS is an observation: what the provider itself answered when
//     asked. A home path and an injected value are not proof of an authenticated
//     account, and a later provider authentication error invalidates it.
//
// They are NOT a fallback chain. A profile authorized for its own account home is
// never required to receive an injected key, and a managed mint failure DENIES
// that launch instead of quietly opening the account home. And the existing
// Claude WIF bearer is never reinterpreted as another provider's token: a managed
// launch resolves a PROVIDER-COMPATIBLE credential through that driver's own
// governed adapter, or it is refused with the adapter named.

// The two authorized authentication sources. Empty is the stored pre-source
// state and is only honored on the historical Claude path, whose
// behavior it preserves exactly.
const (
	// AuthSourceAccountHome uses the saved account login inside the profile's own
	// homes. Only the owned official child ever opens them; Olivares does not
	// parse, copy, log or persist the contents of an auth file.
	AuthSourceAccountHome = "provider_account_home"
	// AuthSourceManagedInjection resolves a provider-compatible credential through
	// that driver's governed adapter. Mint, expiry or adapter failure denies the
	// launch.
	AuthSourceManagedInjection = "managed_injection"
)

// Authentication readiness, reported separately from process, conversation and
// turn state.
const (
	AuthStateUnknown  = "unknown"
	AuthStateRequired = "required"
	AuthStateReady    = "ready"
)

// validAuthSource reports whether s is one of the two authorized sources.
func validAuthSource(s string) bool {
	return s == AuthSourceAccountHome || s == AuthSourceManagedInjection
}

// normalizeAuthSource validates an operator-supplied authentication source.
// Empty stays empty: it is the absence of an authorization, not a default.
func normalizeAuthSource(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || validAuthSource(s) {
		return s, nil
	}
	return "", badRequest("auth_source must be " + AuthSourceAccountHome + " or " + AuthSourceManagedInjection)
}

// ProviderCredentialRequest scopes a managed mint to one launch. References only.
//
// Deprecated: no engine composition wires a managed-injection adapter; a managed launch
// takes its credential from a provider record. It still works and is kept until a later
// release removes it.
type ProviderCredentialRequest struct {
	Driver     string
	Tenant     model.TenantID
	RunRef     string
	ProfileRef string
}

// ProviderCredential is a SHORT-LIVED, provider-compatible credential produced by
// a governed adapter. Env is the exact environment the provider's own CLI reads;
// it is held in memory for the launch and never persisted. ID and Scheme are the
// only non-sensitive parts and the only ones that reach a row.
//
// Deprecated: no engine composition wires a managed-injection adapter; a managed launch
// takes its credential from a provider record. It still works and is kept until a later
// release removes it.
type ProviderCredential struct {
	ID       string
	Scheme   string
	NotAfter time.Time
	Env      []EnvVar
}

// Expired mirrors Credential.Expired: a zero NotAfter is treated as expired.
func (c ProviderCredential) Expired(now time.Time) bool {
	return c.NotAfter.IsZero() || !now.Before(c.NotAfter)
}

// ProviderCredentialSource is the governed managed-injection adapter for ONE
// driver. There is no default: an unconfigured driver refuses its managed
// launches by name rather than borrowing another provider's issuer.
//
// Deprecated: no engine composition wires a managed-injection adapter; a managed launch
// takes its credential from a provider record. It still works and is kept until a later
// release removes it.
type ProviderCredentialSource interface {
	Mint(context.Context, ProviderCredentialRequest) (ProviderCredential, error)
}

// ProviderCredentialSourceFunc adapts a function to a ProviderCredentialSource.
//
// Deprecated: no engine composition wires a managed-injection adapter; a managed launch
// takes its credential from a provider record. It still works and is kept until a later
// release removes it.
type ProviderCredentialSourceFunc func(context.Context, ProviderCredentialRequest) (ProviderCredential, error)

// Mint calls the wrapped function.
func (f ProviderCredentialSourceFunc) Mint(ctx context.Context, req ProviderCredentialRequest) (ProviderCredential, error) {
	return f(ctx, req)
}

var errServiceProviderNative = &runErr{http.StatusUnprocessableEntity,
	"This provider is for API use; native sessions cannot use it yet."}

// ---------------------------------------------------------------------------
// Provider approval authority.
// ---------------------------------------------------------------------------

// ProviderApprovalOption is one selectable choice offered by an interactive
// provider permission prompt (such as Antigravity interaction_* options).
type ProviderApprovalOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ProviderApprovalRequest describes one approval from an owned provider child.
// Commands and paths are bounded; patches and file contents are excluded.
// Effective facts are process-only PDP input; only reviewed projections may be retained.
// The driver's codec decides the wire shape, this seam decides authority.
type ProviderApprovalRequest struct {
	Driver         string
	RunRef         string
	SessionRef     string
	Principal      auth.Principal
	ProfileRef     string
	ConversationID string
	TurnID         string
	// Method is the exact provider method, so an authority can refuse a surface it
	// does not understand instead of answering a generic "approval".
	Method string
	// Kind is the codec family the answer will be encoded with.
	Kind string
	// SessionScopeAllowed is supplied by the driver codec, never by provider prose.
	// False means the method cannot grant permission bounded to this session.
	SessionScopeAllowed bool
	// ToolKind is the kind of tool an ACP agent says is asking (toolCall.kind: read,
	// search, edit, execute, ...), set by the agent's own code for its built-in tools.
	ToolKind string
	// SessionTool names the tool of the session MCP server the request is for, set by the
	// driver codec only from what the agent's own code builds for such a call (acpSessionTool):
	// never from the call's arguments, which the model writes. "" for any other tool.
	SessionTool string
	// Requested names the permission entries the provider asked for. Grants are
	// intersected with it: an authority cannot widen a request it was shown.
	Requested []string
	// Bounded, redacted policy and human-review facts. File contents are excluded.
	CommandLine     string
	FilePaths       []string
	FactsComplete   bool
	SecurityWarning string                   `json:"security_warning,omitempty"`
	Question        string                   `json:"question,omitempty"`
	Options         []ProviderApprovalOption `json:"options,omitempty"`
	// Effective facts preserve the owned child's input before display redaction.
	// Never serialize or execute these copies; the provider owns execution.
	EffectiveCommandLine string   `json:"-"`
	EffectiveFilePaths   []string `json:"-"`
	// WorkspaceDir is the run's folder on this host. The engine sets it from the session's scope,
	// never the driver; no reviewer sees it and it is no part of the question.
	WorkspaceDir string `json:"-"`
	// BridgeAttached is true when the session run has an active external thread bridge.
	BridgeAttached bool `json:"bridge_attached,omitempty"`
	// ConsoleOnly forces human confirmation in the Olivares Web Console or CLI (never
	// via inbound thread text) for destructive/high-risk approvals on bridged sessions.
	ConsoleOnly bool `json:"console_only,omitempty"`
}

// ProviderApprovalDecision is an authority's verdict. Granted is intersected with
// the request; SessionScope is honored only when the authority set it explicitly.
type ProviderApprovalDecision struct {
	Allow          bool
	Granted        []string
	SelectedOption string
	SessionScope   bool
	Reason         string
	// Approval is the reference of the human approval that allowed the request,
	// when one did, and Approvers the persons whose decisions approved it, read
	// from its decision trail.
	Approval  string
	Approvers []string
	// Refused marks a refusal the server made (the live session policy, its
	// review of the command, the unwired default), never a person's: the person
	// is told it was the server, and why (publishPolicyRefusal), because the tool
	// itself words every refused request as the user's.
	Refused bool
}

// ProviderApprovalGate authorizes one provider approval request. The default is
// DENY-CLOSED: with no authority wired, every approval is refused with the
// method's own refusal codec — a refusal the provider understands, never a hang
// and never a grant.
type ProviderApprovalGate interface {
	Approve(context.Context, model.TenantID, ProviderApprovalRequest) (ProviderApprovalDecision, error)
}

// denyProviderApprovalGate is the unwired default.
type denyProviderApprovalGate struct{}

func (denyProviderApprovalGate) Approve(context.Context, model.TenantID, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
	return ProviderApprovalDecision{Reason: "no provider approval authority is wired", Refused: true}, nil
}

// ---------------------------------------------------------------------------
// Launch-time resolution.
// ---------------------------------------------------------------------------

// launchAuthSource is the authorization this launch runs under. A legacy Claude
// profile that predates authentication sources still names none.
func launchAuthSource(p CreateRunParams) string {
	return p.ProviderHome.AuthSource
}

// launchProviderRecordRef is the PROVIDER RECORD this launch was resolved against
// ("" when the profile names none, which is every profile that predates v26.10).
func launchProviderRecordRef(p CreateRunParams) string {
	return p.ProviderHome.ProviderRecordRef
}

// requireAuthSourceForDriver refuses, deny-closed, a launch of a driver that has
// no explicitly authorized authentication source. The historical Claude path is
// exempt BY NAME and only when the profile names no source: that exemption is
// what preserves the shipped behavior, and it must not be reachable by a driver
// that never had it.
func requireAuthSourceForDriver(driver, source string) error {
	if validAuthSource(source) {
		return nil
	}
	if driver == providerDriverClaude && source == "" {
		return nil
	}
	return &runErr{
		http.StatusUnprocessableEntity,
		"this provider profile has no authorized authentication source; set auth_source to " +
			AuthSourceAccountHome + " or " + AuthSourceManagedInjection + " before launching driver " + driver,
	}
}

// mintLaunchAuthority resolves the SHORT-LIVED material this launch's authorized
// source produces. It returns the (non-secret) credential stamp for the run row
// and the provider-compatible environment the child receives.
//
// The four cases are deliberately explicit rather than a chain:
//
//   - Claude, no source: exactly the historical path (the WIF/file bearer).
//   - Claude, managed_injection: the SAME governed Claude issuer — the existing
//     WIF exchange IS Claude's managed adapter, so this is a name for what already
//     happens, not a second issuer.
//   - any driver, provider_account_home: NOTHING is injected. The child opens the
//     home it was explicitly authorized for; the native tool checks its sign-in.
//   - any other driver, managed_injection: that driver's OWN governed adapter, or
//     a refusal that names the missing adapter. The Claude bearer is never reused.
func (m *Module) mintLaunchAuthority(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	p CreateRunParams,
) (Credential, []EnvVar, error) {
	driver := launchDriverKey(p)
	source := launchAuthSource(p)
	if err := requireAuthSourceForDriver(driver, source); err != nil {
		return Credential{}, nil, err
	}
	// Gemini CLI can approve a tool from its own settings, which the session's
	// live policy never sees. Recheck the home on every create and resume.
	if driver == providerDriverGemini {
		if err := geminiHomeRefusal(p.ProviderHome); err != nil {
			return Credential{}, nil, err
		}
	}
	// Cursor CLI approves a tool from its own config or a hook the same way.
	if driver == providerDriverCursor {
		if err := cursorHomeRefusal(p.ProviderHome); err != nil {
			return Credential{}, nil, err
		}
	}
	if driver == providerDriverAntigravity {
		if err := antigravityHomeRefusal(p.ProviderHome); err != nil {
			return Credential{}, nil, err
		}
	}
	// OpenCode would otherwise install its own plugin SDK inside the session's first turn
	// and lose an approval answered meanwhile (driver_opencode_home.go).
	if driver == providerDriverOpenCode {
		if err := prepareOpenCodeConfigHomes(p.ProviderHome); err != nil {
			m.warnf("sessions: an OpenCode session did not start: its configuration folder could not be prepared",
				"run_ref", runRef, "error", err.Error())
			return Credential{}, nil, openCodeHomeRefusal(err)
		}
	}
	if source == AuthSourceAccountHome {
		if driver != providerDriverOpenCode && p.ProviderHome != nil && p.ProviderHome.ProfileID != "" {
			// The profile was admitted by its assignment before the launch got here: its re-read
			// is the launch's configuration (launchConfig).
			profile, err := m.GetProfile(launchConfig(ctx), tenant, p.ProviderHome.ProfileID)
			if err != nil {
				return Credential{}, nil, err
			}
			if err := m.requireAccountLogin(launchConfig(ctx), tenant, profile); err != nil && !bringsGoogleCredentials(p, err) {
				return Credential{}, nil, err
			}
		}
		// OpenCode otherwise selects its hosted provider even from an empty home.
		// Recheck the exact profile on create and resume, outside store transactions.
		if driver == providerDriverOpenCode {
			if m.ProfileLogin == nil || p.ProviderHome == nil || p.ProviderHome.ProfileID == "" {
				return Credential{}, nil, &runErr{http.StatusServiceUnavailable, "the sign-in status of this OpenCode profile cannot be checked on this node"}
			}
			installed, signedIn, err := m.ProfileLogin(ctx, tenant, driver, p.ProviderHome.ProfileID)
			if err != nil {
				return Credential{}, nil, &runErr{http.StatusServiceUnavailable, "the sign-in status of this OpenCode profile could not be read on this node"}
			}
			if !installed {
				return Credential{}, nil, &codedRunErr{conflictErr("Install OpenCode first, under AI tools."), resolveCodeToolNotInstalled}
			}
			if !signedIn {
				tool, _ := resolveToolFor(driver)
				return Credential{}, nil, tool.nothingToRunOn()
			}
		}
		// The authorized account home is the credential. Requiring an injected key
		// on top of it is exactly the conflation §5.1 forbids.
		return Credential{}, nil, nil
	}
	if ref := launchProviderRecordRef(p); ref != "" {
		// A person's own record runs under their own account only: refused before the key
		// is opened under any other profile (provider_record_owner.go).
		// Who owns the key is read with the engine's authority (launchConfig); the refusal is
		// the same rule for every launcher.
		if err := m.refuseForeignOwnedLaunch(launchConfig(ctx), tenant, ref, p.ProviderHome); err != nil {
			return Credential{}, nil, err
		}
		if p.Transport == TransportRemoteControl {
			// ⛔ REMOTE-CONTROL IS NOT A TRANSPORT A REGISTERED CREDENTIAL CAN SERVE,
			// and this is a refusal rather than a silent skip.
			//
			// The historical path mints NOTHING for remote-control on purpose: that
			// transport relays the session through the operator's own subscription
			// OAuth, which this module does not issue (createRun's own comment says
			// so). Injecting a registered key would change which identity the session
			// runs as. Skipping the injection quietly would be worse in a different
			// way — the operator bound a credential and it was not used, and nothing
			// said so.
			//
			// So the combination is refused with both halves named, the same answer
			// this plane gives to every other conflict it cannot rank.
			return Credential{}, nil, &runErr{
				http.StatusUnprocessableEntity,
				"remote-control runs under the provider's own subscription login, so a profile bound to a registered provider cannot launch under it; launch with stream-json, or unbind the provider from this profile",
			}
		}
		// The operator NAMED a credential for this profile, so that credential
		// is the answer for every driver — including Claude, whose historical
		// host-wide source is below and stays exactly as it was for every profile
		// that names no record.
		//
		// Most-specific-wins, and it is not a preference: a record is bound to ONE
		// profile by an authorized operator, while the host variables are a
		// deployment-wide default. Reading the default over the explicit selection
		// is the silent account change the profile plane exists to prevent.
		// The key is opened for this session and the person launching it, as its
		// attached secrets are: the record of use never reads it as the engine's.
		var reachFor func(ProviderRecord) ProviderReach
		if p.asks.providerReach != nil {
			reachFor = func(rec ProviderRecord) ProviderReach { return p.asks.providerReach(ctx, rec) }
		}
		return m.mintFromProviderRecordWithReach(auth.WithSecretUse(ctx, launchSecretUse(&p, runRef)), tenant, driver, ref, reachFor, p.Model)
	}
	if driver == providerDriverClaude {
		cred, err := m.maybeMint(ctx, tenant, runRef, p.Transport)
		return cred, nil, err
	}
	profileRef := ""
	if p.ProviderHome != nil {
		profileRef = p.ProviderHome.ProfileID
	}
	src, ok := m.rt.providerCreds[driver]
	if !ok || src == nil {
		return Credential{}, nil, &runErr{
			http.StatusServiceUnavailable,
			"managed credential injection is not available for driver " + driver +
				": no governed provider credential adapter is configured (the launch is denied; it does not fall back to the profile's account home)",
		}
	}
	pc, err := src.Mint(ctx, ProviderCredentialRequest{
		Driver: driver, Tenant: tenant, RunRef: runRef, ProfileRef: profileRef,
	})
	if err != nil {
		return Credential{}, nil, &runErr{
			http.StatusForbidden,
			"the governed credential adapter for driver " + driver + " refused this launch (no fallback to the profile's account home)",
		}
	}
	if pc.Expired(m.now()) {
		return Credential{}, nil, &runErr{
			http.StatusForbidden,
			"the governed credential adapter for driver " + driver + " returned an expired credential",
		}
	}
	if err := validateProviderCredentialEnv(driver, pc.Env); err != nil {
		return Credential{}, nil, err
	}
	// Only the non-sensitive stamp lands on the row; Env stays in LaunchSpec.
	return Credential{ID: pc.ID, Scheme: pc.Scheme, NotAfter: pc.NotAfter}, pc.Env, nil
}

// mintFromProviderRecord resolves the credential of a NAMED provider record and
// returns the environment the child receives.
//
// ⛔ THERE IS NO FALLBACK HERE, AND THAT IS THE DESIGN. Every failure below denies
// the launch: a revoked record, a kind this driver cannot read, a vault that cannot
// open the value. Falling through to the host-wide credential would run the session
// on an account the operator did not select for it — the exact failure the profile
// plane's §5 was written to prevent, arriving through a door that did not exist
// when §5 was written.
// localModelProbeTimeout bounds the launch's look at a local model endpoint.
const localModelProbeTimeout = 3 * time.Second

// localModelAnswers refuses a launch on a local model provider whose endpoint does not
// answer: with the product's Ollama stopped, an OpenCode turn failed with the
// tool's raw connection errors and nothing said Ollama was stopped. One look at the
// endpoint, the one a provider test makes; a node with no probe wired launches as before.
//
// review on 58f72367: that look reads the whole catalog, and a slow listing is not a
// stopped server. A failed look refuses the launch only when the endpoint clearly cannot
// serve it (localEndpointFault); slowness, a timeout or any other failure launches as before.
//
// The look returns what the endpoint lists now, with listed true when it answered: the
// model picker reads the endpoint live, so the launch offers the tool the same list and
// a model pulled after the provider's last test starts. A look that does not answer
// leaves listed false, and the launch keeps the list that test stored.
func (m *Module) localModelAnswers(ctx context.Context, rec ProviderRecord, reach ProviderReach) (models []string, listed bool, err error) {
	if m.rt.ProviderProbe == nil {
		return nil, false, nil
	}
	pctx, cancel := context.WithTimeout(ctx, localModelProbeTimeout)
	defer cancel()
	res, perr := m.rt.ProviderProbe.Probe(pctx, ProviderProbeRequest{Kind: rec.Kind, BaseURL: rec.BaseURL, Reach: reach})
	if perr == nil {
		return localModelNames(res.Models), true, nil
	}
	if errors.Is(perr, ErrProviderRefused) {
		return nil, false, nil
	}
	if fault := localEndpointFault(ctx, rec.BaseURL, "start it (olivares tool start ollama, or AI tools › Ollama › Start)"); fault != "" {
		return nil, false, &runErr{http.StatusConflict, "the local model provider " + strconv.Quote(rec.DisplayName) + fault}
	}
	return nil, false, nil
}

// launchLocalModels is the list a launch on a local endpoint offers the tool: what the
// endpoint lists now when it answered, else what the provider's last test stored.
func launchLocalModels(stored []string, live []string, listed bool) []string {
	if listed {
		return live
	}
	return localModelNames(stored)
}

// localEndpointFault says why a local model endpoint clearly cannot serve a launch, as the
// rest of a sentence that starts with the provider's name, or "". It is clearly down when
// its name does not resolve, or a TCP connection to it is refused or has no route; start
// then says how to start it. A connection that is accepted, or one that only times out, is
// not "down". In air-gap mode an address outside the list is not connected to: the session's
// proxy would refuse every call to it, so the launch names the setting instead.
func localEndpointFault(ctx context.Context, baseURL, start string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[bool]string{true: "443", false: "80"}[u.Scheme == "https"]
	}
	ctx, cancel := context.WithTimeout(ctx, localEndpointDialTimeout)
	defer cancel()
	conn, err := airgap.GuardDialer((&net.Dialer{}).DialContext)(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err == nil {
		_ = conn.Close()
		return ""
	}
	at := strings.TrimRight(baseURL, "/")
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound,
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return " does not answer at " + at + ": " + start + ", then start the session again"
	case dnsErr == nil && errors.Is(err, airgap.ErrAirgapEgressBlocked):
		return " is at " + at + ", an address that air-gap mode does not allow: add its IP address to " + airgap.EnvAirgapAllowCIDRs +
			" and restart the server, then start the session again"
	}
	return ""
}

// localEndpointDialTimeout bounds that connection attempt.
const localEndpointDialTimeout = time.Second

// onThisServer says why endpoint is this server itself (egress.GrantRefused), or "". A name
// that does not resolve is not known to be: the session's proxy refuses it with its own words.
func (m *Module) onThisServer(ctx context.Context, endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	lookup := net.DefaultResolver.LookupIP
	if m.egressResolver != nil {
		lookup = m.egressResolver.LookupIP
	}
	ctx, cancel := context.WithTimeout(ctx, secretHostLookupTimeout)
	defer cancel()
	ips, err := lookup(ctx, "ip", u.Hostname())
	if err != nil {
		return ""
	}
	return egress.GrantRefused(ips)
}

func (m *Module) mintFromProviderRecord(
	ctx context.Context,
	tenant model.TenantID,
	driver, ref string,
	launchModel ...string,
) (Credential, []EnvVar, error) {
	return m.mintFromProviderRecordWithReach(ctx, tenant, driver, ref, nil, launchModel...)
}

func (m *Module) mintFromProviderRecordWithReach(
	ctx context.Context,
	tenant model.TenantID,
	driver, ref string,
	reachFor func(ProviderRecord) ProviderReach,
	launchModel ...string,
) (Credential, []EnvVar, error) {
	reachOf := func(rec ProviderRecord) ProviderReach {
		if reachFor != nil {
			return reachFor(rec)
		}
		return ProviderReachOf(rec)
	}
	requestedModel := ""
	if len(launchModel) > 0 {
		requestedModel = strings.TrimSpace(launchModel[0])
	}
	// The engine mints the session's token from the key; the key and its record stay in the
	// server and are read with the engine's authority (launchConfig).
	rec, err := m.GetProviderRecord(launchConfig(ctx), tenant, ref)
	if err != nil {
		return Credential{}, nil, err
	}
	if rec.State == ProviderRecordDisabled {
		return Credential{}, nil, &runErr{
			http.StatusConflict,
			"the provider this profile is bound to is disabled; enable it or bind an active provider before launching",
		}
	}
	if rec.State != ProviderRecordActive {
		return Credential{}, nil, &runErr{
			http.StatusConflict,
			"the provider this profile is bound to is revoked; bind an active provider before launching",
		}
	}
	if !modelprovider.NativeService(rec.Service) {
		return Credential{}, nil, errServiceProviderNative
	}
	var presetAuth modelprovider.AuthScheme
	if rec.Service != "" {
		row, _ := modelprovider.LookupPreset(rec.Service)
		if rec.Kind != row.Kind || (!row.Local && rec.BaseURL != row.BaseURL) {
			return Credential{}, nil, badRequest("preset " + row.Ref + " requires its documented kind and endpoint")
		}
		if driver == providerDriverClaude {
			presetAuth = row.Auth
		}
	}
	if !recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, driver) {
		// Re-checked HERE and not only when the binding was written: a driver's
		// operability and a record's kind are read at different times, and a check
		// that only runs at write time is a check that expires.
		name := rec.DisplayName
		if name == "" {
			name = rec.Kind
		}
		return Credential{}, nil, &runErr{http.StatusUnprocessableEntity, recordDriverRefusal(driver, name, rec.Kind, rec.BaseURL, rec.Service)}
	}
	if rec.ProbeState == ProbeRefused {
		// Codex launched on an OpenAI key the provider test had refused never
		// started its first turn (80 s and more, the process alive). The last test is
		// the provider's own answer about this key; a launch on it is refused with the
		// words the console's readiness uses. Unreachable or never tested is no verdict.
		name := rec.DisplayName
		if name == "" {
			name = rec.Kind
		}
		return Credential{}, nil, &runErr{http.StatusConflict, "The API key " + name + " was refused. Replace it under Providers."}
	}
	if driver == providerDriverClaude && m.rt.baseURL != "" {
		// Two endpoints were configured for one launch: the deployment's inference
		// gateway and this record's own. Neither is wrong and this layer cannot rank
		// them, so the conflict is REFUSED rather than ordered — the same answer
		// validateGateEnv gives when a gate and a profile both claim a
		// variable. Ordering it silently would route a session through a gateway the
		// operator thought they had bypassed, or the reverse.
		//
		// ⛔ SCOPED TO THE CLAUDE DRIVER, AND THAT IS NOT A HEDGE. `m.rt.baseURL` is
		// wired from OLIVARES_SESSION_RUNTIME_BASE_URL and injected as
		// ANTHROPIC_BASE_URL by the frame-driven bridge — it is an Anthropic variable
		// and it reaches no other driver. Refusing a codex or grok launch for a
		// collision that cannot occur would be a rule that OVER-blocks, and an
		// over-blocking rule costs an operator a launch for a conflict that does not
		// exist just as surely as an under-blocking one costs them a wrong identity.
		//
		// A record with NO base_url is the same conflict: the key is
		// held to its vendor's own API, and the launch would send it through the gateway
		// by inheritance. Routing a key through the gateway is a choice made on the
		// record, never one a launch inherits.
		return Credential{}, nil, &runErr{
			http.StatusConflict,
			"this node sends Claude Code sessions through its deployment inference gateway, and a session on a key from Providers reaches only that provider's own address; launch without the key, or remove the gateway from this node",
		}
	}
	endpoint, ok := recordEndpoint(rec)
	if !ok {
		name := rec.DisplayName
		if name == "" {
			name = rec.Kind
		}
		return Credential{}, nil, &runErr{http.StatusConflict,
			"the provider " + strconv.Quote(name) + " has no address this session can be held to; set its base_url in Providers"}
	}
	// The caller is asked, as the connection test asks: an administrator's own record of a
	// local model server may be on this server, another person's own record never is. A launch
	// with no caller to ask has the reach of the record alone, so a person's own record is off
	// this server there too.
	reach := reachOf(rec)
	bound := BoundProvider{Kind: rec.Kind, Endpoint: endpoint, OffServer: reach.Owned && !reach.Internal}
	if bound.OffServer && localModelServer(rec) {
		// Before anything below connects to the address. The session's proxy decides again on
		// the addresses it pins.
		if why := m.onThisServer(ctx, endpoint); why != "" {
			name := rec.DisplayName
			if name == "" {
				name = rec.Kind
			}
			return Credential{}, nil, &runErr{http.StatusConflict,
				"the provider " + strconv.Quote(name) + " does not start a session: " + why + ", and " + egress.OffServerRule}
		}
	}
	if driver == providerDriverOpenCode {
		if path, present := openCodeManagedConfigPresent(); present {
			// OpenCode merges the host's managed configuration after the launch's own, so
			// that file, not this record, would decide where the key and the prompt go.
			// It is the administrator's to keep; the session does not
			// start on top of it.
			return Credential{}, nil, &runErr{http.StatusConflict,
				"OpenCode has a managed configuration on this host (" + path + ") that a session on a provider from Providers cannot be held against; remove the file, or use OpenCode's own sign-in"}
		}
	}
	if rec.Kind == ProviderKindOllama {
		live, listed, err := m.localModelAnswers(ctx, rec, reach)
		if err != nil {
			return Credential{}, nil, err
		}
		models := launchLocalModels(rec.Models, live, listed)
		if driver == providerDriverOpenCode && len(models) == 0 {
			// OpenCode is pointed at the local endpoint only (driver_opencode.go). With
			// no model listed it would fall back to its own hosted default and send the
			// prompt off this server; the launch is refused instead (first-hour check).
			return Credential{}, nil, &runErr{
				http.StatusConflict,
				"the local model provider " + strconv.Quote(rec.DisplayName) + " lists no model; download a model in Ollama, then test the provider in Providers so its models are read",
			}
		}
		var env []EnvVar
		if driver == "qwen-code" {
			env = []EnvVar{
				{Name: "OPENAI_API_KEY", Value: "ollama"},
				{Name: "OPENAI_BASE_URL", Value: endpoint},
				{Name: "OPENAI_MODEL", Value: qwenBoundModel(rec, models, requestedModel)},
			}
		}
		return Credential{localModelEndpoint: endpoint, localModels: models, bound: bound}, env, nil
	}

	// OpenCode on a local OpenAI-compatible server is pointed at that server only, like a
	// local Ollama: the models the server lists when the launch looks at it are the only
	// ones it is offered, or those its last test stored when that look gets no list. A
	// preset catalog vendor (OpenRouter, DeepSeek, Mistral, Moonshot, Z.ai) is not a
	// local server: OpenCode's own native provider for it carries its own model
	// catalog, the same as a plain Anthropic, OpenAI or xAI key.
	_, preset := modelprovider.LookupPresetByEndpoint(rec.Kind, endpoint)
	localServer := driver == providerDriverOpenCode && rec.Kind == ProviderKindOpenAICompatible && !preset
	if localServer {
		if fault := localEndpointFault(ctx, rec.BaseURL, "start it"); fault != "" {
			return Credential{}, nil, &runErr{http.StatusConflict, "the local model server " + strconv.Quote(rec.DisplayName) + fault}
		}
	}

	// A tool the session proxy cannot hold the key for is refused before the key is opened
	// (provider_key_held.go): it never runs on the key in its environment.
	if err := heldKeyRefusal(driver, rec.Kind); err != nil {
		return Credential{}, nil, err
	}
	var key []byte
	if rec.SecretRef != "" {
		if m.rt.ProviderVault == nil {
			return Credential{}, nil, &runErr{http.StatusServiceUnavailable,
				"this provider profile names a registered provider, and no sealed credential vault is wired on this node to open it (the launch is denied; it does not fall back to a host credential)"}
		}
		var err error
		key, err = m.rt.ProviderVault.Open(ctx, tenant, rec.SecretRef)
		if err != nil {
			return Credential{}, nil, openFailure(err)
		}
	}
	// A local server that was started again has a new key, and its old address can be taken by
	// another process: the server must still accept the key this launch is about to hand over.
	// Only a clear refusal stops the launch; a slow answer launches on the stored list. The
	// same look reads what the server lists now (launchLocalModels).
	var localModels []string
	if localServer {
		var live []string
		listed := false
		if m.rt.ProviderProbe != nil {
			pctx, cancel := context.WithTimeout(ctx, localModelProbeTimeout)
			res, perr := m.rt.ProviderProbe.Probe(pctx, ProviderProbeRequest{Kind: rec.Kind, BaseURL: rec.BaseURL, APIKey: string(key), Reach: reachOf(rec)})
			cancel()
			if errors.Is(perr, ErrProviderRefused) {
				clear(key)
				return Credential{}, nil, &runErr{http.StatusConflict, "the local model server " + strconv.Quote(rec.DisplayName) + " refused its key at " +
					strings.TrimRight(rec.BaseURL, "/") + ": it was started again since, or something else holds that address; start it again, then start the session again"}
			}
			live, listed = localModelNames(res.Models), perr == nil
		}
		if localModels = launchLocalModels(rec.Models, live, listed); len(localModels) == 0 {
			clear(key)
			return Credential{}, nil, &runErr{http.StatusConflict, "the local model server " + strconv.Quote(rec.DisplayName) +
				" lists no model; start it with a model, then test the provider in Providers so its models are read"}
		}
	}

	baseURL := rec.BaseURL
	if driver == providerDriverClaude {
		// Claude Code is told its endpoint by name, the vendor's own API included, so
		// nothing else it reads can route it (claudeBoundProviderEnv).
		baseURL = endpoint
		if err := CheckClaudeQuietHostPolicy(); err != nil {
			return Credential{}, nil, &runErr{http.StatusConflict, err.Error()}
		}
	}
	// THE ORGANIZATION'S KEY STAYS IN THE SERVER. The child holds a token of its
	// own where its tool reads the key; the key goes to the session proxy, which puts it in
	// place of the token on this record's endpoint only (childSpec, egress.Policy.ProviderKey).
	// A tool the proxy cannot do that for refuses here: there is no path, setting or fallback
	// that hands a child the key.
	cred := Credential{bound: bound, localModels: localModels}
	value := ""
	if len(key) > 0 {
		token, err := providerSessionToken()
		if err != nil {
			clear(key)
			return Credential{}, nil, &runErr{http.StatusServiceUnavailable,
				"a session token for the provider key could not be made on this node; the session does not start"}
		}
		cred.heldKey, cred.sessionToken, value = key, token, token
	} else if rec.SecretRef == "" {
		// Keyless local HTTP OpenAI-compatible runtime (vLLM, llama.cpp, LM Studio):
		// give SDKs a non-empty placeholder token pinned by CredentialSHA256.
		value = "local"
	}
	env := providerRecordEnv(rec.Kind, baseURL, value, presetAuth)
	if len(env) == 0 {
		clear(key)
		return Credential{}, nil, &runErr{
			http.StatusUnprocessableEntity,
			"the provider bound to this profile has a kind this node cannot turn into a credential environment",
		}
	}
	if err := validateRecordCredentialEnv(rec.Kind, env, presetAuth); err != nil {
		clear(key)
		return Credential{}, nil, err
	}
	// These model names come only from the closed preset row and the validated
	// saved default. They are not credential-adapter authority.
	if driver == providerDriverClaude {
		env = append(env, providerPresetModelEnv(rec)...)
	}
	boundModel := ""
	switch driver {
	case "qwen-code":
		boundModel = qwenBoundModel(rec, localModels, requestedModel)
	case "glm-agent", "mistral-vibe":
		boundModel = boundProviderModel(rec, localModels, requestedModel)
	case "kimi-code":
		// Kimi Code runs on a key only for a model it is told by name (KIMI_MODEL_NAME);
		// without one it answers that the session needs its own sign-in.
		if boundModel = boundProviderModel(rec, localModels, requestedModel); boundModel == "" && value != "" {
			clear(key)
			return Credential{}, nil, &runErr{http.StatusConflict, "Kimi Code runs on a key from Providers only for a model it is told by name, and the provider " +
				strconv.Quote(rec.DisplayName) + " names none. Set the provider's default model in Providers, or choose a model for the session"}
		}
	}
	env = appendDriverCredentialAliases(driver, rec.Kind, endpoint, value, boundModel, env)
	if err := validateExplicitEnv(env); err != nil {
		clear(key)
		return Credential{}, nil, err
	}
	// Nothing about the value reaches the run row. The record ref already travels in
	// the launch snapshot and the K4 digest, so "which credential authorized this
	// session" is answerable without a credential stamp of its own. The non-secret
	// launch authority (kind and endpoint) goes beside the token to the driver.
	return cred, env, nil
}

// qwenBoundModel picks the OPENAI_MODEL value Qwen Code requires alongside
// OPENAI_API_KEY and OPENAI_BASE_URL when authenticating via its openai method:
// the bound provider's model (boundProviderModel), then a kind-appropriate fallback.
func qwenBoundModel(rec ProviderRecord, localModels []string, launchModel string) string {
	if m := boundProviderModel(rec, localModels, launchModel); m != "" {
		return m
	}
	if rec.Kind == ProviderKindOpenAI {
		return providerCodingModels[ProviderKindOpenAI]
	}
	return "qwen3.5-plus"
}

// boundProviderModel is the model a session bound to rec runs on: the explicit launch
// model first, then the provider's saved default, then the discovered model list;
// empty when none names one.
func boundProviderModel(rec ProviderRecord, localModels []string, launchModel string) string {
	if launchModel != "" {
		return launchModel
	}
	if rec.DefaultModel != nil {
		if m := strings.TrimSpace(*rec.DefaultModel); m != "" {
			return m
		}
	}
	if len(localModels) > 0 {
		return localModels[0]
	}
	if m := initialProviderModel(rec.Kind, rec.Service, rec.Models); m != "" {
		return m
	}
	if usable := localModelNames(rec.Models); len(usable) > 0 {
		return usable[0]
	}
	return ""
}

// appendDriverCredentialAliases supplies the tool-native environment aliases of an ACP
// agent bound to a provider record, carrying the exact same session token and endpoint
// that providerRecordEnv produced so the session proxy holds and swaps the organization's
// key identically across headers. model is the session's bound model, for the tools that
// read it from their environment (Qwen Code's OPENAI_MODEL, GLM Agent's ACP_GLM_MODEL,
// Kimi Code's KIMI_MODEL_NAME). kind is the provider record's kind.
func appendDriverCredentialAliases(driver, kind, endpoint, token, model string, env []EnvVar) []EnvVar {
	if token == "" {
		return env
	}
	switch driver {
	case "mistral-vibe":
		env = append(env, EnvVar{Name: "MISTRAL_API_KEY", Value: token})
		env = append(env, vibeProviderEnv(endpoint, model)...)
	case "glm-agent":
		env = append(env, EnvVar{Name: "Z_AI_API_KEY", Value: token})
		if endpoint != "" {
			env = append(env, EnvVar{Name: "ACP_GLM_BASE_URL", Value: endpoint})
		}
		// GLM Agent starts on ACP_GLM_MODEL and offers it beside its own GLM list, so a
		// session on the provider's model is not refused as one the tool does not offer.
		if model != "" {
			env = append(env, EnvVar{Name: "ACP_GLM_MODEL", Value: model})
		}
	case "kimi-code":
		env = append(env,
			EnvVar{Name: "KIMI_API_KEY", Value: token},
			EnvVar{Name: "MOONSHOT_API_KEY", Value: token},
		)
		if endpoint != "" {
			env = append(env, EnvVar{Name: "KIMI_BASE_URL", Value: endpoint})
		}
		// Kimi Code 2.7 configures a provider from its environment only through the
		// KIMI_MODEL_* group: the model's name, its key, the protocol (anthropic for an
		// Anthropic-compatible key, openai for chat completions) and the endpoint. Without
		// it the tool finds no provider and refuses the session as not signed in.
		if model != "" {
			providerType := "openai"
			if kind == ProviderKindAnthropic {
				providerType = "anthropic"
			}
			env = append(env,
				EnvVar{Name: "KIMI_MODEL_NAME", Value: model},
				EnvVar{Name: "KIMI_MODEL_API_KEY", Value: token},
				EnvVar{Name: "KIMI_MODEL_PROVIDER_TYPE", Value: providerType},
			)
			if endpoint != "" {
				env = append(env, EnvVar{Name: "KIMI_MODEL_BASE_URL", Value: endpoint})
			}
		}
	case "qwen-code":
		env = append(env, EnvVar{Name: "DASHSCOPE_API_KEY", Value: token})
		if model != "" {
			env = append(env, EnvVar{Name: "OPENAI_MODEL", Value: model})
		}
	}
	return env
}

// vibeSessionProvider names the provider a Mistral Vibe session runs on.
const vibeSessionProvider = "olivares"

// vibeProviderEnv points Mistral Vibe 3.1.1 at the bound endpoint and model. It reads no
// endpoint from its environment but through its VIBE_* configuration layer, which is above
// the user's and the project's config.toml and parses lists and maps as JSON: one provider
// of the OpenAI style on the endpoint, keyed by the session token in MISTRAL_API_KEY, and
// the model on it as the active one. Without a model nothing is set, and the tool keeps
// its own default model on its own provider.
func vibeProviderEnv(endpoint, model string) []EnvVar {
	if endpoint == "" || model == "" {
		return nil
	}
	providers, _ := json.Marshal([]map[string]string{{"name": vibeSessionProvider, "api_base": endpoint,
		"api_key_env_var": "MISTRAL_API_KEY", "api_style": "openai", "backend": "generic"}})
	models, _ := json.Marshal(map[string]map[string]string{model: {"name": model, "provider": vibeSessionProvider, "alias": model}})
	return []EnvVar{
		{Name: "VIBE_PROVIDERS", Value: string(providers)},
		{Name: "VIBE_MODELS", Value: string(models)},
		{Name: "VIBE_ACTIVE_MODEL", Value: model},
	}
}

// ProviderApprovalDisposition is the live policy verdict before human review.
// Only Ask may enter the approval queue; unknown verdicts deny closed.
type ProviderApprovalDisposition string

const (
	ProviderApprovalAllow ProviderApprovalDisposition = "allow"
	ProviderApprovalDeny  ProviderApprovalDisposition = "deny"
	ProviderApprovalAsk   ProviderApprovalDisposition = "ask"
)

type ProviderApprovalPolicyDecision struct {
	Disposition ProviderApprovalDisposition
	Granted     []string
	Reason      string
}
type ProviderApprovalPolicy func(context.Context, model.TenantID, ProviderApprovalRequest) (ProviderApprovalPolicyDecision, error)

// WithProviderApprovalPolicy binds the live PDP and its decision audit. The policy
// owns recording its verdict; the existing driver rechecks turn and launch authority
// after this decision, including after a queued human decision.
func WithProviderApprovalPolicy(policy ProviderApprovalPolicy) Option {
	return func(m *Module) { m.rt.ProviderApprovalPolicy = policy }
}

// WithProviderApprovalPrincipalResolver connects the one engine session credential
// service to approval requests. Composition adapts SessionCredentials.ResolveRun;
// this consumer does not mint credentials or retain bearer material.
func WithProviderApprovalPrincipalResolver(resolve func(context.Context, model.TenantID, string) (auth.Principal, auth.SessionScope, error)) Option {
	return func(m *Module) { m.rt.ProviderApprovalPrincipal = resolve }
}

func (m *Module) authorizeProviderApproval(ctx context.Context, tenant model.TenantID, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
	req.WorkspaceDir = "" // the session's own, below
	resolvePrincipal := func() error {
		if m.rt.ProviderApprovalPrincipal == nil {
			return nil
		}
		principal, scope, err := m.rt.ProviderApprovalPrincipal(ctx, tenant, req.RunRef)
		if err != nil {
			return err
		}
		sessionRef := scope.SessionRef
		if sessionRef == "" || principal.SessionIdentity != sessionRef || (req.SessionRef != "" && req.SessionRef != sessionRef) {
			return errors.New("session approval identity is unavailable")
		}
		req.Principal, req.SessionRef, req.WorkspaceDir = principal, sessionRef, scope.HostFolderPath
		return nil
	}
	if err := resolvePrincipal(); err != nil {
		return ProviderApprovalDecision{}, err
	}
	if err := m.DecorateBridgeApproval(ctx, tenant, &req); err != nil {
		return ProviderApprovalDecision{}, err
	}

	if m.rt.ProviderApprovalPolicy != nil {
		verdict, err := m.rt.ProviderApprovalPolicy(ctx, tenant, req)
		if err != nil {
			return ProviderApprovalDecision{}, err
		}
		switch verdict.Disposition {
		case ProviderApprovalAllow:
			return ProviderApprovalDecision{Allow: true, Granted: append([]string(nil), verdict.Granted...), Reason: verdict.Reason}, nil
		case ProviderApprovalAsk:
		default:
			return ProviderApprovalDecision{Reason: verdict.Reason, Refused: true}, nil
		}
	}
	decision, err := m.rt.ApprovalGate.Approve(ctx, tenant, req)
	if err != nil || !decision.Allow {
		return decision, err
	}
	// A human decision cannot override authority or a live policy that changed
	// while waiting. Ask here means this same approved question, never a new wait.
	if err := resolvePrincipal(); err != nil {
		return ProviderApprovalDecision{}, err
	}
	if err := m.DecorateBridgeApproval(ctx, tenant, &req); err != nil {
		return ProviderApprovalDecision{}, err
	}
	if m.rt.ProviderApprovalPolicy != nil {
		verdict, err := m.rt.ProviderApprovalPolicy(ctx, tenant, req)
		if err != nil {
			return ProviderApprovalDecision{}, err
		}
		switch verdict.Disposition {
		case ProviderApprovalAsk:
		case ProviderApprovalAllow:
			granted := make([]string, 0, len(decision.Granted))
			for _, humanGrant := range decision.Granted {
				for _, liveGrant := range verdict.Granted {
					if humanGrant == liveGrant {
						granted = append(granted, humanGrant)
						break
					}
				}
			}
			decision.Granted = granted
		default:
			return ProviderApprovalDecision{Reason: verdict.Reason, Refused: true}, nil
		}
	}
	return decision, nil
}

// localModelNames is the record's probed model list without blanks or repeats, in
// the provider's order.
func localModelNames(models []string) []string {
	out := make([]string, 0, len(models))
	seen := map[string]bool{}
	for _, name := range models {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}
