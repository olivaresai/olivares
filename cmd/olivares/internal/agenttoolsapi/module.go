// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package agenttoolsapi exposes the host installer through the authenticated module seam.
package agenttoolsapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

const maxRetained = 1000

// Plan exposes the original approval document and a small console summary.
type Plan struct {
	Digest        string `json:"digest"`
	Driver        string `json:"driver"`
	Version       string `json:"version"`
	Verification  string `json:"verification"`
	Executable    string `json:"executable"`
	Document      any    `json:"document"`
	v1            *toolinstall.Plan
	v2            *toolinstall.PlanV2
	requested     string
	tenant        model.TenantID
	catalogTenant model.TenantID
	expires       time.Time
}

// Job is an immutable snapshot when returned to the caller. Receipt is the engine's receipt.
type Job struct {
	ID         model.ID `json:"id"`
	Digest     string   `json:"plan_digest"`
	Driver     string   `json:"driver"`
	Version    string   `json:"version"`
	State      string   `json:"state"`
	Progress   string   `json:"progress"`
	Error      string   `json:"error,omitempty"`
	AuditError string   `json:"audit_error,omitempty"`
	Receipt    any      `json:"receipt,omitempty"`
	// Kind is "update" for a tool its own installer updated in place (tool_update.go), which
	// has no plan and no receipt; Owner, FromVersion and Command then say what ran.
	Kind        string    `json:"kind,omitempty"`
	Owner       string    `json:"owner,omitempty"`
	FromVersion string    `json:"from_version,omitempty"`
	Command     string    `json:"command,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
type savedJob struct {
	Job
	Tenant model.TenantID `json:"tenant_id"`
}

type Module struct {
	//nolint:unused // carries toolDeclaration in declared_enterprise.go (//go:build enterprise)
	declarationResolver
	engine     *toolinstall.Engine
	root       string
	readOnly   bool
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	mu         sync.Mutex
	installing sync.Mutex // admits one install request at a time (install)
	plans      map[string]*Plan
	jobs       map[model.ID]*savedJob
	files      *os.Root
	active     bool
	sessions   *sessions.Module
	// groups are the process groups this module started and has not yet killed, by name, so a
	// bounded close (CloseWithin) can end them when their own stop grace outlasts the bound.
	groups map[int]string

	// resolveProgram and signIns serve the tool sign-in (signin.go).
	resolveProgram func(driver string) string
	// releases are the --version lines read from tool programs (tool_release.go).
	releases toolReleases
	// loginHome says where a tenant's own login of a tool lives (SetLoginHome);
	// nil refuses every sign-in and status read.
	loginHome LoginHomeFunc
	// serverLoginOpen says the engine user's own login of a tool may serve this
	// organization (SetServerLoginOpen); nil means it never does.
	serverLoginOpen func(context.Context, model.TenantID) bool
	// personOwned says an account is a person's own login (SetPersonOwned), which these
	// operator routes neither read nor sign in; nil means no account is.
	personOwned   func(context.Context, model.TenantID, string) (bool, error)
	sharedAccount func(context.Context, model.TenantID, string) (bool, error)
	signInEdition func() string
	signIns       map[model.ID]*SignIn
	statusReads   map[statusSelection]*statusRead
	// providerEntries caches each tool instance's snapshot (providers.go); probeSlots
	// bounds how many instances are probed at once, however many readers ask.
	providerEntries map[string]*providerEntry
	quotaTelemetry  map[string]cachedQuotaTelemetry
	probeSlots      chan struct{}
	// signedIn is told the tenant of each sign-in the tool confirmed (OnSignedIn).
	signedIn func(model.TenantID)
	// accountSignedIn is told the tenant and the account of each named account's sign-in the
	// tool confirmed (OnAccountSignedIn).
	accountSignedIn func(model.TenantID, string)
	// signedInAt says when the product last confirmed a named account's sign-in
	// (SetSignedInAt); nil means it never does.
	signedInAt func(context.Context, model.TenantID, string) (time.Time, bool)
	// ollama is the local model service this engine runs (ollama.go).
	ollama ollamaService
	// modelServers are the local OpenAI-compatible servers it runs (modelserver.go); lookPath
	// finds their programs on the engine's PATH (exec.LookPath unless a test sets it).
	modelServers modelServers
	lookPath     func(string) (string, error)
	// childCommand builds every child this module starts (SetChildCommand / SetTrackedChildCommand).
	childCommand TrackedChildCommand
	// hostAdministrator: the children are a command's that an administrator runs on the host with
	// their own rights (LocalLoginStatus); they keep the host's network.
	hostAdministrator bool
	// newest caches each installed tool's newest official release (newest_release.go),
	// under mu; the inventory read reports it and never fills it. resolveNewest asks a
	// release channel (resolveNewestOfficial unless a test sets it); newestRefresh admits
	// one refresh at a time.
	newest        map[string]newestRelease
	resolveNewest func(context.Context, string) (string, error)
	newestRefresh sync.Mutex
	// googleTransport carries the check of Antigravity's Vertex AI sign-in; nil is the
	// engine's own (http.DefaultTransport). Tests set it.
	googleTransport http.RoundTripper
}

var _ api.Module = (*Module)(nil)

// New owns its job journal and cancellation. The caller closes it at shutdown.
func New(ctx context.Context, engine *toolinstall.Engine, root string, readOnly bool) (*Module, error) {
	if engine == nil || !filepath.IsAbs(root) {
		return nil, errors.New("agent tools require an engine and absolute tools root")
	}
	ctx, cancel := context.WithCancel(ctx)
	m := &Module{engine: engine, root: root, readOnly: readOnly, ctx: ctx, cancel: cancel, plans: map[string]*Plan{}, jobs: map[model.ID]*savedJob{}, probeSlots: make(chan struct{}, maxConcurrentProbes)}
	dir := root + ".jobs"
	if !readOnly {
		if err := os.MkdirAll(dir, 0700); err != nil {
			cancel()
			return nil, err
		}
		// Retain a newly created journal directory before any job effect.
		parent, err := os.Open(filepath.Dir(dir))
		if err != nil {
			cancel()
			return nil, err
		}
		syncErr := parent.Sync()
		closeErr := parent.Close()
		if syncErr != nil {
			cancel()
			return nil, syncErr
		}
		if closeErr != nil {
			cancel()
			return nil, closeErr
		}
	}
	files, err := os.OpenRoot(dir)
	if readOnly && errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		cancel()
		return nil, err
	}
	m.files = files
	if err = m.recover(); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}
func (m *Module) Close() {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	if m.files != nil {
		m.files.Close()
	}
}

func (*Module) APINamespace() string           { return "agenttools" }
func (*Module) Permissions() []auth.Permission { return nil }

// Global credentials have no tenant-scoped witness. The system door uses the
// same deployment authority as console secrets without relaxing that evidence.
func (m *Module) APIRoutes(reg api.RouteRegistrar) {
	door, ok := reg.(api.SystemRouteRegistrar)
	if !ok {
		panic("agenttools requires system-scope module registration")
	}
	door.HandleSystem("GET", "/inventory", m.handleInventory)
	door.HandleSystem("DELETE", "/releases", m.handleRemove)
	door.HandleSystem("GET", "/pins", m.handlePins)
	door.HandleSystem("PUT", "/pins", m.handlePin)
	door.HandleSystem("GET", "/detect", m.handleDetect)
	door.HandleSystem("POST", "/plans", m.handlePlan)
	door.HandleSystem("POST", "/installs", m.handleInstall)
	door.HandleSystem("GET", "/jobs/{id}", m.handleJob)
	door.HandleSystem("GET", "/updates", m.handleUpdateOwner)
	door.HandleSystem("POST", "/updates", m.handleUpdate)
	// The console polls the provider snapshots: a read that changes nothing and audits itself
	// unless it is a background read. Its allowed admission records no decision per poll.
	if poll, ok := reg.(api.SystemPollRouteRegistrar); ok {
		poll.HandleSystemPoll("/providers", m.handleProviders)
	} else {
		door.HandleSystem("GET", "/providers", m.handleProviders)
	}
	door.HandleSystem("GET", "/sign-in", m.handleSignInStatus)
	door.HandleSystem("POST", "/sign-in", m.handleSignInStart)
	door.HandleSystem("GET", "/sign-in/{id}", m.handleSignInGet)
	door.HandleSystem("POST", "/sign-in/{id}/code", m.handleSignInCode)
	door.HandleSystem("DELETE", "/sign-in/{id}", m.handleSignInCancel)
	door.HandleSystem("GET", "/ollama", m.handleOllamaStatus)
	door.HandleSystem("POST", "/ollama/start", m.handleOllamaStart)
	door.HandleSystem("POST", "/ollama/stop", m.handleOllamaStop)
	door.HandleSystem("POST", "/ollama/pulls", m.handleOllamaPull)
	door.HandleSystem("GET", "/ollama/pulls/{id}", m.handleOllamaPullGet)
	door.HandleSystem("DELETE", "/ollama/pulls/{id}", m.handleOllamaPullCancel)
	door.HandleSystem("DELETE", "/ollama/models", m.handleOllamaModelRemove)
	door.HandleSystem("GET", "/model-servers", m.handleModelServers)
	door.HandleSystem("POST", "/model-servers/{kind}/start", m.handleModelServerStart)
	door.HandleSystem("POST", "/model-servers/{kind}/stop", m.handleModelServerStop)
}

// handleInventory lists managed host tools, release integrity, verification
// policies and the five most recently updated installation jobs. System admin only.
func (m *Module) handleInventory(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, m.inventory)(w, r, mc)
}

// handleDetect discovers host executables without reading provider credential homes.
// An explicit detected path requires the administrative step-up before bounded version execution;
// observations and selected probes require a retained audit event.
func (m *Module) handleDetect(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, m.detect)(w, r, mc)
}

// handlePlan resolves an official release and returns the digest-bound version,
// verification policy and destination for system administrator review before install.
func (m *Module) handlePlan(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, m.plan)(w, r, mc)
}

// handleInstall starts one audited host installation from an approved plan behind
// the administrative step-up. The request UUID deduplicates retries; progress and
// results persist in a job.
func (m *Module) handleInstall(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(true, m.install)(w, r, mc)
}

// handleJob returns bounded installation progress, state, errors and the verified
// receipt to a system administrator. Interrupted jobs are reported, never replayed.
func (m *Module) handleJob(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, m.job)(w, r, mc)
}

// guard admits a system administrator session; stepUp additionally demands the
// deployment's administrative step-up policy (auth.StepUpSatisfied).
func (m *Module) guard(stepUp bool, h api.ModuleHandler) api.ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		w.Header().Set("Cache-Control", "no-store")
		if !mc.Principal.Superadmin || mc.Principal.Kind != auth.KindUser {
			fail(w, 403, "forbidden", "A system administrator session is required.")
			return
		}
		if stepUp && !auth.StepUpSatisfied(r.Context(), mc.Principal) {
			stepUpFail(w, r, mc.Principal, "Complete the administrative step-up this deployment requires before installing tools.")
			return
		}
		if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
			fail(w, 403, "forbidden", "Host tools require deployment-wide authority.")
			return
		}
		h(w, r, mc)
	}
}
func audit(ctx context.Context, mc api.ModuleContext, action string, id model.ID, meta map[string]any) error {
	if mc.Data == nil {
		return errors.New("audit store unavailable")
	}
	return mc.Data.Mutate(ctx, func(sc store.Scope) error {
		ev, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(), Action: "agenttools." + action, TargetKind: "agenttools.job", TargetID: id, Meta: meta})
		if err == nil && ev.Seq == 0 {
			return errors.New("audit event was not retained")
		}
		return err
	})
}

type toolPresence struct {
	Program string `json:"program"`
	Present bool   `json:"present"`
}

// launchPrograms reads the launch program resolver once per session tool: the
// executable each new session runs, and the unmanaged tools' published presence
// field (Gemini's predates its installer). It never runs a tool.
func (m *Module) launchPrograms() (map[string]string, map[string]toolPresence) {
	programs, presence := map[string]string{}, map[string]toolPresence{}
	for _, facts := range driverfacts.All() {
		if !facts.Session {
			continue
		}
		program, err := exec.LookPath(m.program(facts.Key))
		if err == nil {
			programs[facts.Key] = program
		}
		if facts.Installer == "" || facts.Key == "gemini-cli" {
			presence[facts.Key] = toolPresence{Program: facts.Program, Present: err == nil}
		}
	}
	return programs, presence
}

// hasInstall reports whether this server already has driver: a managed install
// the inventory lists as installed, or its program on the engine's PATH. A read that
// fails answers false, so a tool not offered is not installed on a guess.
func (m *Module) hasInstall(ctx context.Context, driver string) bool {
	if _, err := exec.LookPath(m.program(driver)); err == nil {
		return true
	}
	inv, err := m.engine.List(ctx, m.root)
	if err != nil || inv == nil {
		return false
	}
	for _, it := range inv.Installed {
		if it.Driver == driver && it.State == "installed" {
			return true
		}
	}
	return false
}

func (m *Module) inventory(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := audit(r.Context(), mc, "inventory", "", nil); err != nil {
		unavailable(w)
		return
	}
	inv, err := m.engine.List(r.Context(), m.root)
	if err != nil {
		if errors.Is(r.Context().Err(), context.Canceled) {
			fail(w, http.StatusRequestTimeout, "request_abandoned", "The inventory request was canceled.")
			return
		}
		if errors.Is(r.Context().Err(), context.DeadlineExceeded) {
			fail(w, http.StatusServiceUnavailable, "unavailable", "The inventory request timed out. Try again.")
			return
		}
		installerError(w, err)
		return
	}
	m.mu.Lock()
	recent := make([]Job, 0, len(m.jobs))
	for _, job := range m.jobs {
		recent = append(recent, Job{ID: job.ID, Driver: job.Driver, Version: job.Version, State: job.State, Kind: job.Kind, UpdatedAt: job.UpdatedAt})
	}
	m.mu.Unlock()
	sort.Slice(recent, func(i, j int) bool { return recent[i].UpdatedAt.After(recent[j].UpdatedAt) })
	if len(recent) > 5 {
		recent = recent[:5]
	}
	programs, presence := m.launchPrograms()
	write(w, 200, map[string]any{"drivers": m.engine.DriverKeys(), "presence": presence, "launch_programs": programs, "verification_levels": m.engine.VerificationLevels(), "platform": toolinstall.HostPlatform(), "inventory": inv, "read_only": m.readOnly, "jobs": recent, "newest_releases": m.newestReleases()})
}
func (m *Module) detect(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	driver := r.URL.Query().Get("driver")
	selected := r.URL.Query().Get("probe_path")
	if selected != "" {
		if !auth.StepUpSatisfied(r.Context(), mc.Principal) {
			stepUpFail(w, r, mc.Principal, "Complete the administrative step-up this deployment requires before probing this host executable.")
			return
		}
		if m.readOnly {
			fail(w, 409, "read_only", "This server cannot execute an unregistered host tool.")
			return
		}
		if !filepath.IsAbs(selected) || filepath.Clean(selected) != selected || len(selected) > 4096 {
			fail(w, 400, "bad_request", "Select an exact detected executable path.")
			return
		}
	}
	if _, err := m.engine.Capability(driver); err != nil {
		installerError(w, err)
		return
	}
	if err := audit(r.Context(), mc, "detect", "", map[string]any{"driver": driver, "probe_path": selected}); err != nil {
		unavailable(w)
		return
	}
	home, _ := os.UserHomeDir()
	// A selected path executes alone. Discovery must not spend its deadline
	// probing unrelated registered releases, or run those releases twice.
	opts := toolinstall.DetectOptions{Driver: driver, Root: m.root, PathEnv: os.Getenv("PATH"), Home: home, NoAuthObservation: true, Probe: selected == ""}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	candidates, err := m.engine.Detect(ctx, opts)
	if err != nil && candidates == nil {
		installerError(w, err)
		return
	}
	if selected != "" {
		found := false
		for _, candidate := range candidates {
			if candidate.Path == selected || candidate.Resolved == selected {
				found = true
				break
			}
		}
		if !found {
			fail(w, 400, "bad_request", "Select a path returned by this driver's host detection.")
			return
		}
		opts.ProbePaths = []string{selected}
		candidates, err = m.engine.Detect(ctx, opts)
		if err != nil && candidates == nil {
			installerError(w, err)
			return
		}
	}
	if candidates == nil {
		candidates = []toolinstall.Candidate{}
	}
	result := map[string]any{"candidates": candidates}
	if err != nil {
		result["probe_error"] = "One or more selected probes failed. Inspect each candidate's reason."
	}
	write(w, 200, result)
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := api.DecodeRequestBody(w, r, v, api.RequestBodySpec{MaxBytes: 4096}); err != nil {
		fail(w, 400, "bad_request", api.RequestBodyErrorMessage(err, "Provide a valid request with only the supported fields."))
		return false
	}
	return true
}
func (m *Module) plan(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in struct {
		Driver  string `json:"driver"`
		Version string `json:"version"`
		From    string `json:"from,omitempty"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Version == "" || len(in.Version) > 128 {
		fail(w, 400, "bad_request", "Choose a release version or vendor channel.")
		return
	}
	var declaration *toolinstall.ToolDeclaration
	var catalogTenant model.TenantID
	var capab toolinstall.ProviderCapability
	var err error
	if in.From != "" {
		if in.Driver != "" {
			fail(w, 400, "bad_request", "Choose either an official tool or a catalog source.")
			return
		}
		var ok bool
		catalogTenant, ok = tenantOf(r.Header.Get("X-Olivares-Tenant"))
		if !ok {
			fail(w, 400, "bad_request", "Select the organization whose Catalog admitted this source.")
			return
		}
		declaration, err = m.declaration(r.Context(), mc, catalogTenant, in.From, in.Version)
		if err == nil {
			in.Driver = declaration.Driver()
			in.Version = declaration.Version
			capab = toolinstall.ProviderCapabilityV2
		}
	} else {
		if facts, ok := driverfacts.Lookup(in.Driver); ok && facts.NotOffered != "" && !m.hasInstall(r.Context(), in.Driver) {
			// Not offered: not installed anew. An install this server already has still
			// updates, so it keeps getting the fixes of its own release line.
			fail(w, 400, toolinstall.KindUnsupportedProvider, facts.Name+" is not offered by this release: "+facts.NotOffered)
			return
		}
		capab, err = m.engine.Capability(in.Driver)
	}
	if err != nil {
		installerError(w, err)
		return
	}
	if err = audit(r.Context(), mc, "plan", "", map[string]any{"driver": in.Driver, "version": in.Version}); err != nil {
		unavailable(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	p := &Plan{Driver: in.Driver, requested: in.Version, tenant: mc.Tenant, catalogTenant: catalogTenant, expires: time.Now().Add(10 * time.Minute)}
	if capab == toolinstall.ProviderCapabilityV1 {
		p.v1, err = m.engine.Plan(ctx, toolinstall.Request{Driver: in.Driver, Version: in.Version, Platform: toolinstall.HostPlatform(), DestRoot: m.root})
		if err == nil {
			p.Digest = p.v1.Digest
			p.Version = p.v1.Version
			p.Executable = p.v1.Destination.Executable
			p.Verification = "openpgp"
			p.Document = p.v1
		}
	} else {
		var platform toolinstall.PlatformV2
		var pe error
		if declaration != nil {
			host := toolinstall.HostPlatform()
			platform = toolinstall.PlatformV2{OS: host.OS, Arch: host.Arch}
		} else {
			platform, _, pe = toolinstall.PlatformV2For(in.Driver, toolinstall.HostPlatform())
		}
		if pe != nil {
			installerError(w, pe)
			return
		}
		p.v2, err = m.engine.PlanV2(ctx, toolinstall.RequestV2{Driver: in.Driver, Version: in.Version, Platform: platform, DestRoot: m.root, Declaration: declaration})
		if err == nil {
			p.Digest = p.v2.Digest
			p.Version = p.v2.Selection.Version
			p.Executable = p.v2.Selection.Destination.Executable
			p.Verification = p.v2.Selection.Verification.Kind
			p.Document = p.v2
		}
	}
	if err != nil {
		installerError(w, err)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, old := range m.plans {
		if time.Now().After(old.expires) {
			delete(m.plans, key)
		}
	}
	if len(m.plans) >= maxRetained {
		fail(w, 429, "rate_limited", "Too many pending plans. Wait for a plan to expire.")
		return
	}
	// A digest is not a tenant identifier: the same selection may be approved in two tenants.
	key := mc.Tenant.String() + ":" + p.Digest
	if !p.catalogTenant.IsZero() {
		key += ":" + p.catalogTenant.String()
	}
	m.plans[key] = p
	write(w, 200, p)
}
func (m *Module) install(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.readOnly {
		fail(w, 503, "read_only", "Tool installation is disabled on this read-only server.")
		return
	}
	var in struct {
		Digest string   `json:"plan_digest"`
		ID     model.ID `json:"request_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	id, err := model.ParseID(string(in.ID))
	if err != nil || id != in.ID || id.IsZero() {
		fail(w, 400, "bad_request", "A canonical nonzero request ID is required.")
		return
	}
	// One request is admitted at a time. m.mu guards only the maps: the sign-in
	// output and every status read take it, so no audit, catalog read or journal
	// fsync runs under it.
	m.installing.Lock()
	defer m.installing.Unlock()
	m.mu.Lock()
	old := m.jobs[id]
	var replay Job
	if old != nil {
		replay = old.Job
	}
	p := m.plans[mc.Tenant.String()+":"+in.Digest]
	if p == nil {
		if tenant, ok := tenantOf(r.Header.Get("X-Olivares-Tenant")); ok {
			p = m.plans[mc.Tenant.String()+":"+in.Digest+":"+tenant.String()]
		}
	}
	m.mu.Unlock()
	if old != nil {
		if old.Tenant != mc.Tenant {
			fail(w, 404, "not_found", "Job not found.")
			return
		}
		if replay.Digest != in.Digest {
			fail(w, 409, "conflict", "This request ID already identifies a different plan.")
			return
		}
		if err = audit(r.Context(), mc, "install.replay", id, nil); err != nil {
			unavailable(w)
			return
		}
		write(w, 202, replay)
		return
	}
	if p == nil || time.Now().After(p.expires) {
		fail(w, 409, "plan_expired", "Preview the installation again before installing.")
		return
	}
	if p.v2 != nil && p.v2.Selection.Tool != nil {
		d, err := m.declaration(r.Context(), mc, p.catalogTenant, p.v2.Selection.Tool.SourceURL, p.Version)
		if err != nil {
			installerError(w, err)
			return
		}
		if *d != *p.v2.Selection.Tool {
			fail(w, 409, "plan_changed", "The catalog declaration changed. Review a new plan.")
			return
		}
	}
	m.mu.Lock()
	busy, full := m.active, len(m.jobs) >= maxRetained
	m.mu.Unlock()
	if busy {
		fail(w, 409, "install_busy", "Another host tool installation is running.")
		return
	}
	if full {
		fail(w, 409, "journal_full", "The tool job journal is full. Archive it before another installation.")
		return
	}
	j := &savedJob{Tenant: mc.Tenant, Job: Job{ID: id, Digest: p.Digest, Driver: p.Driver, Version: p.Version, State: "running", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}}
	if err = audit(r.Context(), mc, "install.requested", id, map[string]any{"driver": p.Driver, "version": p.Version, "plan_digest": p.Digest}); err != nil {
		unavailable(w)
		return
	}
	if err = m.save(j); err != nil {
		unavailable(w)
		return
	}
	accepted := j.Job
	m.mu.Lock()
	m.jobs[id] = j
	m.active = true
	m.wg.Add(1)
	m.mu.Unlock()
	go m.run(j, p, mc)
	w.Header().Set("Location", "/v1/m/agenttools/jobs/"+id.String())
	write(w, 202, accepted)
}
func (m *Module) job(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	m.mu.Lock()
	j := m.jobs[id]
	var snapshot Job
	if j != nil {
		snapshot = j.Job
	}
	m.mu.Unlock()
	if j == nil || j.Tenant != mc.Tenant {
		fail(w, 404, "not_found", "Job not found.")
		return
	}
	if err := audit(r.Context(), mc, "job.read", id, nil); err != nil {
		unavailable(w)
		return
	}
	write(w, 200, snapshot)
}
func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, code, message string) {
	write(w, status, api.ErrorBody(code, message))
}

// stepUpFail refuses a failed administrative step-up: the stable freshness code
// when the account's rights data is stale, else the ordinary step-up message.
func stepUpFail(w http.ResponseWriter, r *http.Request, p auth.Principal, message string) {
	err := auth.StepUpRefusal(r.Context(), p)
	if errors.Is(err, auth.ErrRightsDataStale) {
		fail(w, 403, "rights_data_stale", err.Error())
		return
	}
	if api.WriteStepUpPolicyUnavailable(w, err) {
		return
	}
	fail(w, 403, "step_up_required", message)
}
func unavailable(w http.ResponseWriter) {
	fail(w, 503, "unavailable", "Tool operation storage or audit is unavailable. No new installation was started.")
}
func installerError(w http.ResponseWriter, err error) {
	if toolinstall.KindOf(err) == toolinstall.KindEditionRequired {
		refusal := api.NewEditionRequired(license.EditionBusiness, "catalog", "Catalog declared tool installation")
		write(w, http.StatusForbidden, api.EditionRefusalBody(refusal))
		return
	}
	code := string(toolinstall.KindOf(err))
	status := 422
	switch toolinstall.KindOf(err) {
	case toolinstall.KindInvalidRequest, toolinstall.KindUnsupportedProvider, toolinstall.KindUnsupportedPlatform:
		status = 400
	case toolinstall.KindPlanChanged, toolinstall.KindLocked, toolinstall.KindConflict, toolinstall.KindUnadmitted:
		status = 409
	case toolinstall.KindTransport:
		status = 502
	}
	if code == "" {
		code = "tool_install_failed"
	}
	fail(w, status, code, fmt.Sprint(err))
}
