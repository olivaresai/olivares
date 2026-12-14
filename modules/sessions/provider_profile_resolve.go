// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ONE RULE FOR A NEW SESSION'S PROFILE (Root, 2026-10-01; acceptance, first-hour check/028).
//
// "Which profile does a new session use" was web code in the console (first-hour
// api.ts) and a different rule in the CLI, so the CLI said "Not logged in" where the
// console worked. The rule lives here now, and both clients ask for it:
//
//  1. The tool is not installed on this node: refused, with the step.
//  2. It is signed in with its own login: the profile that uses that login.
//  3. Otherwise a record in Providers it can use, in one fixed order: the driver's
//     own vendor kind, then a local model if the driver can use one, then any other
//     compatible key; the oldest first within a kind. The profile is a managed
//     credential bound to that record.
//  4. Otherwise the login the tool already has for the engine's user, where the node
//     allows it (ServerToolLogin): a record the person chose comes before a login nobody
//     gave the product, unless its provider refused it.
//  5. Neither: refused, with one sentence that names the tool and what to add.
//
// A matching active profile is reused (the oldest), otherwise one is created with
// the server's own homes and no tool list: the engine's default surface applies
// (effectiveTools), so no profile stores a policy nobody chose. The lookup and the
// create run in ONE transaction under the per-tenant account-home lock, so two
// concurrent resolves leave one profile. Finding a profile that exists reads
// first and takes no lock.

// Why a profile was resolved.
const (
	ResolveOwnLogin = "own_login"
	ResolveAPIKey   = "api_key"
	// ResolveAccount: the caller named the account, so the rule did not choose.
	ResolveAccount = "account"
)

// ToolLoginStatus reports, for this node, whether a driver's tool is installed and
// signed in with its own login. It is the engine's sign-in status (the agent tools
// module), late-bound by the composition.
type ToolLoginStatus func(ctx context.Context, tenant model.TenantID, driver string) (installed, signedIn bool, err error)

// ProfileLoginStatus asks the native tool about the selected profile's own home.
// An empty profile reference has the same meaning as ToolLoginStatus.
type ProfileLoginStatus func(ctx context.Context, tenant model.TenantID, driver, profileRef string) (installed, signedIn bool, err error)

// ServerToolLoginHome is the configuration home of the engine user's own login when
// a new session of this tool and organization runs on it, and otherwise why that login
// cannot run one, when the tool's answers show why. Both are empty for any other case.
type ServerToolLoginHome func(ctx context.Context, tenant model.TenantID, driver string) (configHome, unusable string)

// ServerLoginPolicy says whether the engine user's own tool login may serve this
// organization: the node's only account, with its only membership. A nil policy, or an
// answer it cannot give, closes it.
type ServerLoginPolicy func(ctx context.Context, tenant model.TenantID) bool

// ResolvedProfile is the profile a new session uses, and why.
type ResolvedProfile struct {
	Profile  ProviderProfile
	Reason   string
	Provider *ProviderRecord // set when Reason is ResolveAPIKey
	Created  bool
}

// resolveTool is what the rule says about one driver, in the person's words.
type resolveTool struct {
	name      string // the tool's own name
	ownKind   string // the vendor's provider kind ("" when the tool has none)
	keyPhrase string // what to add in Providers
	signsIn   bool   // whether the tool has its own login the engine relays
	bindable  bool   // whether a provider from Providers can be bound to the tool
}

func resolveToolFor(driver string) (resolveTool, bool) {
	facts, ok := driverfacts.Lookup(driver)
	return resolveTool{name: facts.Name, ownKind: facts.OwnKind, keyPhrase: facts.KeyPhrase, signsIn: facts.SignIn != "", bindable: len(facts.Bindings) > 0}, ok && facts.Session
}

// Stable readiness codes distinguish an unusable tool from an operational
// refusal, without reading the tool's sentence.
const (
	resolveCodeToolNotInstalled = "tool_not_installed"
	resolveCodeNothingToRunOn   = "nothing_to_run_on"
	resolveCodeSignInUnreadable = "tool_signin_unreadable"
)

// toolRunsHere refuses a tool this node cannot start a session of: its sign-in status cannot
// be read (503), it is not installed, or it is Grok Build without its sandbox (409
// tool_not_installed). Otherwise it says whether the tenant's own login of it is signed in.
// Whatever a session would run on, the tenant's login or a person's own key, it is asked first.
func (m *Module) toolRunsHere(ctx context.Context, tenant model.TenantID, driver string, tool resolveTool) (signedIn bool, err error) {
	if m.ToolLogin == nil {
		return false, &codedRunErr{&runErr{http.StatusServiceUnavailable,
			"this node cannot tell whether " + tool.name + " is signed in, so it cannot choose a profile for it"}, resolveCodeSignInUnreadable}
	}
	installed, signedIn, err := m.ToolLogin(ctx, tenant, driver)
	if err != nil {
		return false, &codedRunErr{&runErr{http.StatusServiceUnavailable,
			"the sign-in status of " + tool.name + " could not be read on this node"}, resolveCodeSignInUnreadable}
	}
	if !installed {
		if facts, _ := driverfacts.Lookup(driver); facts.NotOffered != "" {
			return false, &codedRunErr{conflictErr(tool.name + " is not installed here, and this release does not offer it: " + facts.NotOffered), resolveCodeToolNotInstalled}
		}
		return false, &codedRunErr{conflictErr("Install " + tool.name + " first, under AI tools."), resolveCodeToolNotInstalled}
	}
	if driver == providerDriverGrok && grokSandboxUnavailable(PresetAsk) {
		// A new session starts on the ask preset, which runs Grok's sandbox.
		return false, &codedRunErr{conflictErr(grokSandboxMissing + "."), resolveCodeToolNotInstalled}
	}
	return signedIn, nil
}

// codedRunErr is a runErr with the stable code its route declares for it. It
// unwraps to the runErr, so its status is read the same way everywhere.
type codedRunErr struct {
	*runErr
	code string
}

func (e *codedRunErr) Unwrap() error { return e.runErr }

// detailedRunErr wraps a codedRunErr with structured string fields added to the JSON error
// envelope (for example folder_selinux_denied's folder, selinux_type, required_type, command and
// action fields) without altering codedRunErr's positional literal shape for errorCodeCensus.
type detailedRunErr struct {
	*codedRunErr
	fields map[string]string
}

func (e *detailedRunErr) Unwrap() error { return e.codedRunErr }

// addonRunErr is the add-on refusal as a run error: the coded 403 addon_requires_license,
// and the body core/api answers it with, which names the edition that includes the add-on
// (error.edition) and the add-on (error.capability).
type addonRunErr struct {
	*codedRunErr
	body map[string]any
}

func (e *addonRunErr) Unwrap() error { return e.codedRunErr }

// addonRefusalRunErr is the run error for refusal, a license's add-on refusal.
func addonRefusalRunErr(refusal error) *addonRunErr {
	body := api.AddonRefusalBody(refusal)
	msg := body["error"].(map[string]string)["message"]
	return &addonRunErr{&codedRunErr{&runErr{http.StatusForbidden, msg}, "addon_requires_license"}, body}
}

func (tool resolveTool) nothingToRunOn() error {
	if !tool.bindable {
		if tool.signsIn {
			return &codedRunErr{conflictErr(tool.name + " is not signed in. Sign it in under AI tools; no provider from Providers can be bound to it."), resolveCodeNothingToRunOn}
		}
		// No key or model from Providers can reach this tool: it runs on the key or
		// login its own profile holds, and the profile is named.
		return &codedRunErr{conflictErr(tool.name + " has nothing to run on from here: no provider from Providers can be bound to it. " +
			"Create a profile for it and start the session with --profile."), resolveCodeNothingToRunOn}
	}
	if !tool.signsIn {
		return &codedRunErr{conflictErr(tool.name + " has nothing to run on yet. Add a key or a local model (Ollama) in Providers."),
			resolveCodeNothingToRunOn}
	}
	return &codedRunErr{conflictErr(tool.name + " is not signed in and Providers has nothing it can use. " +
		"Sign it in under AI tools, or add " + tool.keyPhrase + " in Providers."), resolveCodeNothingToRunOn}
}

// resolveSkips is a record the rule never picks by itself for a tool, though a profile
// may still name it: a local Ollama for Codex. Codex 0.160 sends additional_tools, which
// the Ollama the product installs (0.35) rejects, so every turn failed while the
// console said "Codex is ready". OpenCode is the local default; Codex is
// refused with its sign-in or OpenAI-key sentence.
func resolveSkips(driver, kind string) bool {
	return driver == providerDriverCodex && kind == ProviderKindOllama
}

// pickRecord applies the fixed order to the active records nobody owns, oldest first: the
// tenant's rule never chooses a person's own key.
func pickRecord(driver string, tool resolveTool, records []ProviderRecord) *ProviderRecord {
	return pickRecordOf(driver, tool, records, "")
}

// pickRecordOf applies the fixed order to the active records owned by owner ("" for the
// records nobody owns), oldest first.
func pickRecordOf(driver string, tool resolveTool, records []ProviderRecord, owner string) *ProviderRecord {
	rank := func(kind string) int {
		switch {
		case tool.ownKind != "" && kind == tool.ownKind:
			return 0
		case kind == ProviderKindOllama:
			return 1
		case driver == providerDriverOpenCode && kind == ProviderKindOpenAICompatible:
			// A server at a local address, or a vendor key at its catalog address (never the
			// governed DeepSeek row), binds to OpenCode, and neither could before. A tenant
			// that already had one and later added a key keeps getting the key.
			return 3
		default:
			return 2
		}
	}
	var usable []ProviderRecord
	for _, rec := range records {
		// A person's own record (the engine's key one person adopted) is nobody else's to
		// run on: the tenant's rule never chooses it (provider_record_owner.go).
		if rec.State == ProviderRecordActive && rec.OwnerAccountRef == "" && rec.OwnerRef == owner && recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, driver) && !resolveSkips(driver, rec.Kind) {
			usable = append(usable, rec)
		}
	}
	// A key whose last provider test was refused comes after every other option
	// (Root on first-hour check): it is the answer only when nothing else can run the tool,
	// and the launch then says the key was refused.
	refused := func(rec ProviderRecord) bool { return rec.ProbeState == ProbeRefused }
	sort.SliceStable(usable, func(a, b int) bool {
		if refused(usable[a]) != refused(usable[b]) {
			return !refused(usable[a])
		}
		return rank(usable[a].Kind) < rank(usable[b].Kind)
	})
	if len(usable) == 0 {
		return nil
	}
	return &usable[0]
}

// resolveChoice is the rule's answer before any profile is read or made: the
// tool, why, and the credential source with its record.
type resolveChoice struct {
	driver    string
	tool      resolveTool
	source    string
	recordRef string
	// serverHome is the engine user's own tool home when the tool is signed in there and not
	// in the organization's home: the session runs on it (ServerToolLogin).
	serverHome string
	out        ResolvedProfile
}

// resolveDriver is the opening every resolve shares: the driver as typed, made a
// key, and the tool it names. The tools a session can run are the driver facts'.
func resolveDriver(driverIn string) (string, resolveTool, error) {
	driver := strings.ToLower(strings.TrimSpace(driverIn))
	tool, ok := resolveToolFor(driver)
	if !ok {
		return "", resolveTool{}, badRequest("driver must be " + driverfacts.JoinList(driverfacts.SessionKeys(), "or"))
	}
	return driver, tool, nil
}

// chooseProfileSourceFor applies steps 1-5 of the rule narrowed to the organization provider
// records allowRecord admits for the caller. It reads the tool's sign-in status and the active
// records and writes nothing, so a page can show the answer (PreviewProfile) without making a
// profile by being viewed. When allowRecord is non-nil and refuses every compatible organization
// record with ErrProfileNotAssigned, it returns ErrProfileNotAssigned rather than picking an
// inaccessible record or reporting nothingToRunOn.
func (m *Module) chooseProfileSourceFor(ctx context.Context, tenant model.TenantID, driverIn string, allowRecord func(ProviderRecord) error) (resolveChoice, error) {
	driver, tool, err := resolveDriver(driverIn)
	if err != nil {
		return resolveChoice{}, err
	}
	signedIn, err := m.toolRunsHere(ctx, tenant, driver, tool)
	if err != nil {
		return resolveChoice{}, err
	}
	c := resolveChoice{driver: driver, tool: tool, source: AuthSourceAccountHome, out: ResolvedProfile{Reason: ResolveOwnLogin}}
	var unusable string
	if tool.signsIn && m.ServerToolLogin != nil {
		c.serverHome, unusable = m.ServerToolLogin(ctx, tenant, driver)
	}
	if signedIn && tool.signsIn && c.serverHome == "" {
		return c, nil
	}
	records, _, err := m.ListProviderRecords(ctx, tenant, ProviderRecordActive, "",
		model.Query{Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return resolveChoice{}, err
	}
	var deniedCompatible bool
	if allowRecord != nil {
		accessible := make([]ProviderRecord, 0, len(records))
		for _, rec := range records {
			if rec.State == ProviderRecordActive && rec.OwnerAccountRef == "" && rec.OwnerRef == "" &&
				recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, driver) && !resolveSkips(driver, rec.Kind) {
				if aerr := allowRecord(rec); errors.Is(aerr, ErrProfileNotAssigned) {
					deniedCompatible = true
					continue
				} else if aerr != nil {
					return resolveChoice{}, aerr
				}
			}
			accessible = append(accessible, rec)
		}
		records = accessible
	}
	rec := pickRecord(driver, tool, records)
	if c.serverHome != "" && (rec == nil || rec.ProbeState == ProbeRefused) {
		return c, nil
	}
	if rec == nil {
		if deniedCompatible {
			return resolveChoice{}, ErrProfileNotAssigned
		}
		if driver == providerDriverOpenCode && len(records) > 0 {
			facts, _ := driverfacts.Lookup(driver)
			return resolveChoice{}, &codedRunErr{conflictErr(facts.BindingDescription + "."), resolveCodeNothingToRunOn}
		}
		if unusable != "" {
			return resolveChoice{}, &codedRunErr{conflictErr(unusable), resolveCodeNothingToRunOn}
		}
		return resolveChoice{}, tool.nothingToRunOn()
	}
	c.source, c.recordRef, c.serverHome = AuthSourceManagedInjection, rec.Ref, ""
	c.out.Reason, c.out.Provider = ResolveAPIKey, rec
	return c, nil
}

// PreviewProfile is the rule's answer without its write: why, for a key which
// record, and the profile ResolveProfile would reuse. Profile is empty when the launch
// would create one (it declares no programs or registries), and Created is false; a
// refusal is the one ResolveProfile would give. It is what a page shows before the
// person starts a session.
func (m *Module) PreviewProfile(ctx context.Context, tenant model.TenantID, driver string) (ResolvedProfile, error) {
	return m.previewProfileFor(ctx, tenant, driver, nil)
}

// PreviewProfileFor is PreviewProfile scoped, under Business, to the provider records mc may
// access.
func (m *Module) PreviewProfileFor(ctx context.Context, mc api.ModuleContext, driver string) (ResolvedProfile, error) {
	return m.previewProfileFor(ctx, mc.Tenant, driver, m.grantedRecordsFor(ctx, mc))
}

// grantedRecordsFor is the record filter of the Business rule: a provider no person owns
// reaches only the people it was assigned to (grantedProvider), so the rule picks among the
// keys the caller reaches. Below Business it is nil and the rule picks as it always has; the
// refusals that follow (requireRecordShare, checkProviderAssignment) answer for the key.
func (m *Module) grantedRecordsFor(ctx context.Context, mc api.ModuleContext) func(ProviderRecord) error {
	if !m.providersGranted(ctx, mc.Tenant) {
		return nil
	}
	return func(rec ProviderRecord) error {
		return m.requireRecordAccess(ctx, mc, rec.Ref)
	}
}

func (m *Module) previewProfileFor(ctx context.Context, tenant model.TenantID, driver string, allowRecord func(ProviderRecord) error) (ResolvedProfile, error) {
	if m.Data == nil {
		return ResolvedProfile{}, errNoData
	}
	c, err := m.chooseProfileSourceFor(ctx, tenant, driver, allowRecord)
	if err != nil {
		return ResolvedProfile{}, err
	}
	// Read without creating anything, not even the own-login folder: with no
	// environment or no folder yet no profile can match, and the launch creates one
	// (or refuses with its own error).
	env, err := m.localEnvironment()
	if err != nil {
		return c.out, nil
	}
	loginHome := ""
	if c.source == AuthSourceAccountHome {
		raw := c.serverHome
		if raw == "" {
			var ok bool
			if _, raw, ok = m.OwnToolLoginHomes(tenant, c.driver); !ok {
				return c.out, nil
			}
		}
		if _, err := os.Stat(raw); errors.Is(err, os.ErrNotExist) {
			return c.out, nil
		}
		if loginHome, err = canonicalHome("config_home", raw); err != nil {
			return ResolvedProfile{}, err
		}
	}
	found, err := m.findChosenProfile(ctx, tenant, c, env, loginHome)
	if err != nil {
		return ResolvedProfile{}, err
	}
	if found != nil {
		c.out.Profile = profileFromRecord(found)
	}
	return c.out, nil
}

// resolveCodeKeyRefused: the rule's only answer is a key its provider refused at the
// last connection test (pickRecord puts such a key after every other option).
const resolveCodeKeyRefused = "key_refused"

// ToolReadiness is one tool's answer to "can a new session start on it now": what it
// would run on (the preview), or the code and the one sentence that say why not.
type ToolReadiness struct {
	Driver        string
	Ready         bool
	Reason        string          // ResolveOwnLogin or ResolveAPIKey; "" when nothing was found
	Provider      *ProviderRecord // the key or local model, also when it was refused
	ModelRequired bool            // the tool cannot start on that key without a model
	Code          string          // set when not ready
	Message       string          // set when not ready
	// providerDenied marks a tool whose only compatible organization providers were
	// inaccessible to the caller; withOwnKeys may still satisfy it with the caller's own
	// key before withUsableKey drops any remaining denied entry.
	providerDenied bool
}

// ToolsReadiness answers, for every tool a session can run, whether a new session can
// start on it now and, when not, why in one sentence (acceptance, acceptance): the preview's
// rule plus the verdict of the key it picked. The console and the CLI render this one
// answer; a refusal is part of the answer, not an error. The tools are asked at once:
// each asks its own program for its sign-in.
func (m *Module) ToolsReadiness(ctx context.Context, tenant model.TenantID) ([]ToolReadiness, error) {
	return m.toolsReadinessFor(ctx, tenant, nil)
}

// ToolsReadinessFor is ToolsReadiness scoped, under Business, to the provider records mc may
// access.
func (m *Module) ToolsReadinessFor(ctx context.Context, mc api.ModuleContext) ([]ToolReadiness, error) {
	return m.toolsReadinessFor(ctx, mc.Tenant, m.grantedRecordsFor(ctx, mc))
}

func (m *Module) toolsReadinessFor(ctx context.Context, tenant model.TenantID, allowRecord func(ProviderRecord) error) ([]ToolReadiness, error) {
	var drivers []string
	for _, f := range driverfacts.All() {
		if f.Session {
			drivers = append(drivers, f.Key)
		}
	}
	out := make([]ToolReadiness, len(drivers))
	errs := make([]error, len(drivers))
	var wg sync.WaitGroup
	for i, driver := range drivers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A panic here is outside the request's own recovery: it fails this read, and
			// the log says which tool and where.
			defer func() {
				if p := recover(); p != nil {
					if m.log != nil {
						m.log.Error("sessions: tool readiness panicked", "driver", driver, "panic", p, "stack", string(debug.Stack()))
					}
					errs[i] = errors.New("the readiness of " + driver + " could not be read")
				}
			}()
			out[i], errs[i] = m.toolReadinessFor(ctx, tenant, driver, allowRecord)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	// A tool this release offers no more is listed only where it is installed: telling
	// someone to install it would send them to a place that does not offer it.
	kept := out[:0]
	for _, t := range out {
		if facts, _ := driverfacts.Lookup(t.Driver); facts.NotOffered != "" && t.Code == resolveCodeToolNotInstalled {
			continue
		}
		kept = append(kept, t)
	}
	return kept, nil
}

func (m *Module) toolReadiness(ctx context.Context, tenant model.TenantID, driver string) (ToolReadiness, error) {
	return m.toolReadinessFor(ctx, tenant, driver, nil)
}

func (m *Module) toolReadinessFor(ctx context.Context, tenant model.TenantID, driver string, allowRecord func(ProviderRecord) error) (ToolReadiness, error) {
	out := ToolReadiness{Driver: driver}
	if m.Data == nil {
		return out, errNoData
	}
	c, err := m.chooseProfileSourceFor(ctx, tenant, driver, allowRecord)
	if errors.Is(err, ErrProfileNotAssigned) {
		out.Code = resolveCodeNothingToRunOn
		out.providerDenied = true
		return out, nil
	}
	var coded *codedRunErr
	if errors.As(err, &coded) {
		out.Code, out.Message = coded.code, coded.msg
		return out, nil
	}
	if err != nil {
		return out, err
	}
	got := c.out
	terms, _ := m.LaunchTermsFor(driver)
	out.Reason, out.Provider = got.Reason, got.Provider
	out.ModelRequired = got.Provider != nil && terms.BoundModelRequired
	if got.Provider != nil && got.Provider.ProbeState == ProbeRefused {
		tool, _ := resolveToolFor(driver)
		label := got.Provider.DisplayName
		if label == "" {
			label = got.Provider.Kind
		}
		out.Code = resolveCodeKeyRefused
		out.Message = tool.name + " would run on the API key " + label +
			", which its provider refused at the last test. Replace it in Providers, or add another key."
		return out, nil
	}
	out.Ready = true
	return out, nil
}

// DefaultToolLoginHome keeps OpenCode's and Cursor's native login with the profile
// that automatic resolution reuses. Both store authentication below HOME. Earlier
// profiles may have a separate immutable user home; signing in does not move that
// identity or copy its credentials.
func (m *Module) DefaultToolLoginHome(ctx context.Context, tenant model.TenantID, driver string) (home, configDir string, err error) {
	home, configDir, ok := ToolLoginHome(m.toolLoginsRoot, tenant, driver)
	if !ok {
		return "", "", badRequest("this tool has no login home on this node")
	}
	if driver != providerDriverOpenCode && driver != providerDriverCursor {
		return home, configDir, nil
	}
	if m.Data == nil {
		return "", "", errNoData
	}
	env, err := m.localEnvironment()
	if err != nil {
		return "", "", err
	}
	configDir, err = m.ownLoginConfigHome(tenant, driver)
	if err != nil {
		return "", "", err
	}
	if configDir, err = canonicalHome("config_home", configDir); err != nil {
		return "", "", err
	}
	var matched *ProviderProfile
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		row, err := findResolvedProfile(ctx, repo, resolveChoice{driver: driver, source: AuthSourceAccountHome}, env, configDir)
		if err != nil || row == nil {
			return err
		}
		p := profileFromRecord(row)
		matched = &p
		return nil
	})
	if err != nil || matched == nil {
		return home, configDir, err
	}
	snap, err := m.snapshotForLaunch(tenant, *matched, env)
	if err != nil {
		return home, configDir, err
	}
	return snap.UserHome, snap.ConfigHome, nil
}

// Both default native login and automatic resolution select the same oldest
// active profile on this environment and authentication source.
func findResolvedProfile(ctx context.Context, repo store.GenericRepo, c resolveChoice, env, loginHome string) (model.Record, error) {
	rows, _, err := repo.List(ctx, model.Query{
		Filters: []model.Filter{eq(colPPDriver, c.driver), eq(colPPState, ProfileActive), eq(colPPEnvRef, env), eq(colPPAuthSource, c.source)},
		Sort:    []model.Sort{{Column: model.ColCreatedAt}},
		Limit:   200,
	})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		// An own-login profile carrying a key is never the answer.
		if row.String(colPPProviderRecordRef) == c.recordRef &&
			(loginHome == "" || row.String(colPPConfigHome) == loginHome) {
			return row, nil
		}
	}
	return nil, nil
}

// ResolveProfile answers which profile a new session of this driver uses on this
// node, reusing or creating it (see the rule above).
func (m *Module) ResolveProfile(ctx context.Context, tenant model.TenantID, driverIn string) (ResolvedProfile, error) {
	return m.resolveProfileFor(ctx, tenant, driverIn, nil)
}

func (m *Module) resolveProfileFor(ctx context.Context, tenant model.TenantID, driverIn string, allowRecord func(ProviderRecord) error) (ResolvedProfile, error) {
	if m.Data == nil {
		return ResolvedProfile{}, errNoData
	}
	c, err := m.chooseProfileSourceFor(ctx, tenant, driverIn, allowRecord)
	if err != nil {
		return ResolvedProfile{}, err
	}
	driver, tool, source, recordRef, out := c.driver, c.tool, c.source, c.recordRef, c.out
	env, err := m.localEnvironment()
	if err != nil {
		return ResolvedProfile{}, err
	}
	// The own login is the product's (ToolLoginHome): an own-login profile with any
	// other configuration home is never the answer (first-hour check — profiles made before
	// that pointed at the engine user's own ~/.claude).
	loginHome := ""
	if source == AuthSourceAccountHome {
		raw := c.serverHome
		if raw == "" {
			if raw, err = m.ownLoginConfigHome(tenant, driver); err != nil {
				return ResolvedProfile{}, err
			}
		}
		if loginHome, err = canonicalHome("config_home", raw); err != nil {
			return ResolvedProfile{}, err
		}
	}
	// The profile that already exists is the usual answer: find it in a read
	// transaction, and take the write lock below only to create one.
	found, err := m.findChosenProfile(ctx, tenant, c, env, loginHome)
	if err != nil {
		return ResolvedProfile{}, err
	}
	if found != nil {
		out.Profile = profileFromRecord(found)
		return out, nil
	}
	// The tenant's rule never picks a person's own key (pickRecord), so this write names
	// nobody; a profile on one would name its owner, and pins them (mutateNamingOwner).
	keyOwnerBefore, err := m.recordPerson(ctx, tenant, recordRef)
	if err != nil {
		return ResolvedProfile{}, err
	}
	err = m.mutateNamingOwner(ctx, tenant, keyOwnerBefore, func(sc store.Scope) error {
		repo, _, err := accountHomeAdmission(ctx, sc, tenant) // the per-tenant lock
		if err != nil {
			return err
		}
		// Looked up again under the lock: a concurrent resolve may have made it.
		existing, err := findResolvedProfile(ctx, repo, c, env, loginHome)
		if err != nil {
			return err
		}
		if existing != nil {
			out.Profile = profileFromRecord(existing)
			return nil
		}
		name := tool.name
		if c.serverHome != "" {
			name = tool.name + " (this server's login)"
		}
		if out.Provider != nil {
			label := out.Provider.DisplayName
			if label == "" {
				label = out.Provider.Kind
			}
			name = tool.name + " (" + label + ")"
		}
		row, err := m.serverHomedProfileRow(tenant, env, driver, source, recordRef, c.serverHome, name)
		if err != nil {
			return err
		}
		keyOwner, err := validateRecordBinding(ctx, sc, driver, recordRef)
		if err != nil {
			return err
		}
		if keyOwner != keyOwnerBefore {
			return errKeyOwnerMoved
		}
		// The tenant's rule never chooses a person's own key (pickRecord); a profile made on
		// one is that person's own all the same.
		setIf(row, colPPOwnerRef, keyOwner)
		created, err := repo.Create(ctx, row)
		if err != nil {
			return err
		}
		out.Profile, out.Created = profileFromRecord(created), true
		return nil
	})
	if errors.Is(err, store.ErrConflict) {
		// Another active profile already holds this tool's login folder (for
		// example one registered by hand): the rule does not take it over.
		return ResolvedProfile{}, ErrProfileHomeTaken
	}
	if err != nil {
		return ResolvedProfile{}, err
	}
	return out, nil
}

// findChosenProfile reads the profile ResolveProfile reuses for a choice on this
// environment and canonical own-login home (nil when it would create one).
func (m *Module) findChosenProfile(ctx context.Context, tenant model.TenantID, c resolveChoice, env, loginHome string) (found model.Record, err error) {
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		found, err = findResolvedProfile(ctx, repo, c, env, loginHome)
		return err
	})
	if err == nil && found != nil {
		// Refuse before polling usage or considering failover in a stored login's home.
		if principal, ok := api.RequestPrincipal(ctx); ok {
			if denied := m.seatAccess(ctx, api.ModuleContext{Tenant: tenant, Principal: principal})(profileFromRecord(found)); denied != nil {
				return nil, ErrProfileNotFound
			}
		}
	}
	if err != nil || found == nil || c.source != AuthSourceAccountHome || m.rt.AccountUsage == nil {
		return found, err
	}
	return m.accountWithRoom(ctx, tenant, c.driver, env, found, time.Now())
}

// resolveCodeAtLimit: every account the tool could start on is at a plan limit its own
// tool reported, and none has reset yet.
const resolveCodeAtLimit = "accounts_at_limit"

// usedUpUntil reads the usage the tool last reported for an account, without waiting
// for it: known is false when it reported none (cold, not signed in, a key), full is
// true while a window is used up, and until is when the last used-up window lifts
// (zero when the tool named no reset).
func (m *Module) usedUpUntil(ctx context.Context, tenant model.TenantID, driver, ref string, now time.Time) (until time.Time, known, full bool) {
	for _, u := range m.rt.AccountUsage(ctx, tenant, driver, ref, false) {
		known = true
		if u.Credit != nil || u.Utilization < 100 || (u.ResetsAt != nil && !u.ResetsAt.After(now)) {
			continue
		}
		full = true
		if u.ResetsAt != nil && u.ResetsAt.After(until) {
			until = *u.ResetsAt
		}
	}
	return until, known, full
}

// accountWithRoom is the own-login profile the rule found, unless its tool reported a
// plan window used up that has not reset: a session started there fails at once ("You've
// hit your weekly limit"). Then it is the oldest other active account of the tool on this
// environment whose tool reports room, as the account list shows it. When every account
// is known to be used up, the refusal names the first reset. An account the tool has
// not reported on yet is not judged, so the rule stays as it was.
func (m *Module) accountWithRoom(ctx context.Context, tenant model.TenantID, driver, env string, found model.Record, now time.Time) (model.Record, error) {
	foundRef := found.String(colPPRef)
	until, _, full := m.usedUpUntil(ctx, tenant, driver, foundRef, now)
	if !full {
		return found, nil
	}
	var rows []model.Record
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rows, _, err = repo.List(ctx, model.Query{
			// A person's own login is never the failover of another session, so the read
			// itself leaves it out: two hundred of them ahead of a shared account with room
			// would hide that account behind the limit (dev row 5).
			Filters: []model.Filter{eq(colPPDriver, driver), eq(colPPState, ProfileActive), eq(colPPEnvRef, env),
				eq(colPPAuthSource, AuthSourceAccountHome), {Column: colPPAccountName, Op: model.OpNotNull},
				{Column: colPPOwnerRef, Op: model.OpIsNull}},
			Sort:  []model.Sort{{Column: model.ColCreatedAt}},
			Limit: 200,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	first, firstName := until, found.String(colPPAccountName)
	unjudged := false
	for _, row := range rows {
		// The read left out every row with an owner; the row found is not its own failover.
		if row.String(colPPRef) == foundRef || row.String(colPPOwnerRef) != "" {
			continue
		}
		at, known, used := m.usedUpUntil(ctx, tenant, driver, row.String(colPPRef), now)
		switch {
		case !known:
			unjudged = true
		case !used:
			return row, nil
		case !at.IsZero() && (first.IsZero() || at.Before(first)):
			first, firstName = at, row.String(colPPAccountName)
		}
	}
	if unjudged {
		return found, nil
	}
	tool, _ := resolveToolFor(driver)
	msg := "Every " + tool.name + " account is at its plan limit"
	if !first.IsZero() {
		if firstName == "" {
			firstName = "its own login"
		}
		msg += "; the first to reset is " + firstName + ", at " + first.UTC().Format("2006-01-02 15:04") + " UTC"
	}
	return nil, &codedRunErr{conflictErr(msg + ". Start the session then, or add an account."), resolveCodeAtLimit}
}

// ResolveAccountProfile answers a request that names its account (a name, or a
// profile reference): that account's profile, and nothing else. The rule above
// does not run: the caller chose, so there is no fallback to another profile,
// nothing is created. A named account's own login must be ready; the default
// login never qualifies it. The launch checks it again before spawning.
func (m *Module) ResolveAccountProfile(ctx context.Context, tenant model.TenantID, driverIn, account string) (ResolvedProfile, error) {
	return m.resolveAccountProfile(ctx, tenant, driverIn, account, nil)
}

// resolveAccountProfile is ResolveAccountProfile for a caller the assignments apply to:
// mayUse is asked as soon as the account is found, before its driver, environment, state
// or sign-in is judged, so a caller who may not use it learns nothing of them.
func (m *Module) resolveAccountProfile(ctx context.Context, tenant model.TenantID, driverIn, account string, mayUse func(ProviderProfile) error) (ResolvedProfile, error) {
	if m.Data == nil {
		return ResolvedProfile{}, errNoData
	}
	driver, tool, err := resolveDriver(driverIn)
	if err != nil {
		return ResolvedProfile{}, err
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ResolvedProfile{}, err
	}
	var rec model.Record
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		if validProfileRef(account) {
			found, err := findProfileRec(ctx, sc, account)
			rec = found
			if errors.Is(err, ErrProfileNotFound) {
				return ErrAccountNotFound
			}
			return err
		}
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colPPEnvRef, env), eq(colPPAccountName, account)}, Limit: 1})
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			return ErrAccountNotFound
		}
		rec = recs[0]
		return nil
	})
	if err != nil {
		return ResolvedProfile{}, err
	}
	profile := profileFromRecord(rec)
	if mayUse != nil {
		if err := mayUse(profile); err != nil {
			return ResolvedProfile{}, err
		}
	}
	switch {
	case profile.Driver != driver:
		return ResolvedProfile{}, conflictErr("this account is a " + profile.Driver + " account, not a " + tool.name + " one")
	case profile.EnvironmentRef != env:
		return ResolvedProfile{}, ErrProfileForeignEnvironment
	case profile.State == ProfileRetired:
		return ResolvedProfile{}, ErrProfileRetired
	case profile.State == ProfileDisabled:
		return ResolvedProfile{}, ErrProfileDisabled
	}
	if err := m.requireAccountLogin(ctx, tenant, profile); err != nil {
		return ResolvedProfile{}, err
	}
	return ResolvedProfile{Profile: profile, Reason: ResolveAccount}, nil
}

// requireAccountLogin reads a named account's native status outside store
// transactions. Unnamed/default profiles retain their existing launch behavior.
func (m *Module) requireAccountLogin(ctx context.Context, tenant model.TenantID, profile ProviderProfile) error {
	tool, ok := resolveToolFor(profile.Driver)
	if !ok || !tool.signsIn || profile.AccountName == "" || profile.AuthSource != AuthSourceAccountHome {
		return nil
	}
	if m.ProfileLogin == nil {
		return &codedRunErr{&runErr{http.StatusServiceUnavailable,
			"the sign-in status of this " + tool.name + " profile cannot be checked on this node"}, resolveCodeSignInUnreadable}
	}
	installed, signedIn, err := m.ProfileLogin(ctx, tenant, profile.Driver, profile.Ref)
	if err != nil {
		return &codedRunErr{&runErr{http.StatusServiceUnavailable,
			"the sign-in status of this " + tool.name + " profile could not be read on this node"}, resolveCodeSignInUnreadable}
	}
	if !installed {
		return &codedRunErr{conflictErr("Install " + tool.name + " first, under AI tools."), resolveCodeToolNotInstalled}
	}
	if !signedIn {
		return &codedRunErr{conflictErr(tool.name + " profile " + profile.AccountName +
			" is not signed in. Sign it in under AI tools."), resolveCodeNothingToRunOn}
	}
	return nil
}

// serverHomedProfileRow is a new profile row whose homes the server makes: the
// tool's own login folder (account home) or the profile's own folders (managed).
// serverHome, when set, is the login folder: the engine user's own, with a HOME the
// product makes for this profile.
func (m *Module) serverHomedProfileRow(tenant model.TenantID, env, driver, source, recordRef, serverHome, displayName string) (model.Record, error) {
	ref := newProfileRef()
	var configHome, userHome string
	var err error
	if serverHome != "" {
		if m.profileHomesRoot == "" {
			return nil, &runErr{http.StatusUnprocessableEntity, "this node has no directory for a profile's own home; name config_home and user_home"}
		}
		configHome, userHome = serverHome, filepath.Join(m.profileHomesRoot, ref)
		if err = os.MkdirAll(userHome, 0o700); err != nil {
			return nil, &runErr{http.StatusUnprocessableEntity, "the profile's home directory could not be created on this execution environment"}
		}
	} else if source == AuthSourceAccountHome {
		configHome, userHome, err = m.standardAccountHomes(tenant, driver, ref)
	} else {
		configHome, userHome, err = m.managedProfileHomes(driver, ref)
	}
	if err != nil {
		return nil, err
	}
	if configHome, err = canonicalHome("config_home", configHome); err != nil {
		return nil, err
	}
	if userHome, err = canonicalHome("user_home", userHome); err != nil {
		return nil, err
	}
	if err := m.rejectManagedRegistration(configHome, userHome); err != nil {
		return nil, err
	}
	name, err := validDisplayName(displayName)
	if err != nil {
		return nil, err
	}
	return model.Record{
		colPPRef:               ref,
		colPPDriver:            driver,
		colPPEnvRef:            env,
		colPPConfigHome:        configHome,
		colPPUserHome:          userHome,
		colPPDisplayName:       name,
		colPPState:             ProfileActive,
		colPPHomeSlot:          activeHomeSlot(env, driver, configHome),
		colPPAuthSource:        source,
		colPPProviderRecordRef: recordRef,
	}, nil
}

// toolBinaryInstalled reports whether driver's executable is present on this node without
// running any subprocess.
func (m *Module) toolBinaryInstalled(driver string) bool {
	if m.rt.driverPrograms[driver] != "" {
		return true
	}
	if driver == providerDriverClaude && m.rt.programPinned && m.rt.program != "" {
		return true
	}
	return m.rt.ProgramResolver != nil && m.rt.ProgramResolver(driver) != ""
}

// ensureManagedProfileForRecord reuses or creates the canonical managed_injection profile
// for (driver, rec) on this node's execution environment.
func (m *Module) ensureManagedProfileForRecord(ctx context.Context, tenant model.TenantID, env, driver string, rec ProviderRecord) error {
	tool, ok := resolveToolFor(driver)
	if !ok {
		return nil
	}
	c := resolveChoice{driver: driver, tool: tool, source: AuthSourceManagedInjection, recordRef: rec.Ref}
	found, err := m.findChosenProfile(ctx, tenant, c, env, "")
	if err != nil || found != nil {
		return err
	}
	err = m.mutateNamingOwner(ctx, tenant, "", func(sc store.Scope) error {
		repo, _, err := accountHomeAdmission(ctx, sc, tenant)
		if err != nil {
			return err
		}
		existing, err := findResolvedProfile(ctx, repo, c, env, "")
		if err != nil || existing != nil {
			return err
		}
		label := rec.DisplayName
		if label == "" {
			label = rec.Kind
		}
		row, err := m.serverHomedProfileRow(tenant, env, driver, AuthSourceManagedInjection, rec.Ref, "", tool.name+" ("+label+")")
		if err != nil {
			return err
		}
		keyOwner, err := validateRecordBinding(ctx, sc, driver, rec.Ref)
		if err != nil {
			return err
		}
		if keyOwner != "" {
			return nil
		}
		_, err = repo.Create(ctx, row)
		return err
	})
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

// PrepareAssignedProviderProfiles prepares canonical managed_injection profiles on an
// assigned organization provider key (prv_...) for every compatible session tool currently
// installed on this node, so department members and confined developers can start a session
// immediately without holding sessions:profile:write.
func (m *Module) PrepareAssignedProviderProfiles(ctx context.Context, tenant model.TenantID, providerRef string) error {
	if m.Data == nil || !validProviderRecordRef(providerRef) {
		return nil
	}
	read := launchConfig(ctx)
	env, err := m.localEnvironment()
	if err != nil {
		return nil
	}
	rec, err := m.GetProviderRecord(read, tenant, providerRef)
	if err != nil {
		if errors.Is(err, ErrProviderRecordNotFound) {
			return nil
		}
		return err
	}
	if rec.State != ProviderRecordActive || rec.OwnerAccountRef != "" || rec.OwnerRef != "" {
		return nil
	}
	for _, f := range driverfacts.All() {
		if !f.Session || !recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, f.Key) || resolveSkips(f.Key, rec.Kind) {
			continue
		}
		if !m.toolBinaryInstalled(f.Key) {
			continue
		}
		if err := m.ensureManagedProfileForRecord(read, tenant, env, f.Key, rec); err != nil {
			m.warnf("sessions: could not prepare profile for assigned provider", "tenant", tenant.String(), "provider", providerRef, "driver", f.Key, "err", redactErr(err))
		}
	}
	return nil
}

// PrepareAssignedToolProfiles prepares canonical managed_injection profiles for driver on
// every organization provider key that carries an active allow assignment in any tenant.
func (m *Module) PrepareAssignedToolProfiles(ctx context.Context, driver string) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil || m.rt.AssignedProviderRecords == nil || !m.toolBinaryInstalled(driver) {
		return
	}
	read := launchConfig(ctx)
	env, err := m.localEnvironment()
	if err != nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(read)
	if err != nil {
		return
	}
	for _, tenant := range tenants {
		refs, err := m.rt.AssignedProviderRecords(read, tenant)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			rec, err := m.GetProviderRecord(read, tenant, ref)
			if err != nil || rec.State != ProviderRecordActive || rec.OwnerAccountRef != "" || rec.OwnerRef != "" {
				continue
			}
			if !recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, driver) || resolveSkips(driver, rec.Kind) {
				continue
			}
			if err := m.ensureManagedProfileForRecord(read, tenant, env, driver, rec); err != nil {
				m.warnf("sessions: could not prepare profile after tool install", "tenant", tenant.String(), "provider", ref, "driver", driver, "err", redactErr(err))
			}
		}
	}
}

// reconcileAssignedProviderProfiles runs at startup so an upgraded data directory whose
// assigned organization provider keys have no profiles yet gets canonical profiles prepared
// for every installed compatible tool immediately.
func (m *Module) reconcileAssignedProviderProfiles(ctx context.Context) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil || m.rt.AssignedProviderRecords == nil {
		return
	}
	read := launchConfig(ctx)
	tenants, err := m.rt.ApprovalRecoveryTenants(read)
	if err != nil {
		return
	}
	for _, tenant := range tenants {
		refs, err := m.rt.AssignedProviderRecords(read, tenant)
		if err != nil {
			m.warnf("sessions: could not list assigned providers at startup", "tenant", tenant.String(), "err", redactErr(err))
			continue
		}
		for _, ref := range refs {
			if err := m.PrepareAssignedProviderProfiles(read, tenant, ref); err != nil {
				m.warnf("sessions: could not reconcile assigned provider profiles at startup", "tenant", tenant.String(), "provider", ref, "err", redactErr(err))
			}
		}
	}
}
