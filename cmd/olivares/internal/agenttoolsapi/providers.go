// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A provider instance is a tool plus its own configuration directory:
// the default login of the user running the engine (~/.claude, CODEX_HOME), and the
// login a tenant made through Olivares (tool-logins). The snapshot is what the tool
// itself reports through its read-only commands and protocol calls, never a
// credential file and never a token in argv. Hooks and MCP are off for every probe.

// providerRefresh is how often one instance may be probed again: a request inside it
// is answered from the last snapshot.
const providerRefresh = time.Minute

// maxConcurrentProbes is how many instances are probed at once: a list of many accounts
// starts one probe each, and every probe starts several tool processes.
const maxConcurrentProbes = 4

// Snapshot states.
const (
	stateReady        = "ready"
	stateNotSignedIn  = "not_signed_in"
	stateNotInstalled = "not_installed"
	stateUnknown      = "unknown" // the tool reports no sign-in state (Grok Build)
	stateError        = "error"
)

// ProviderLimit is one usage window the tool reports for a plan login. A window the tool
// gave no percent for is not listed: absent is unknown, never 0. Window is the stable name
// (five_hour, seven_day, seven_day:<model>) that an account's usage carries; this response
// keeps its published shape, so it stays out of it.
type ProviderLimit struct {
	Window         string     `json:"-"`
	Pace           string     `json:"pace,omitempty"`
	ElapsedPercent float64    `json:"elapsed_percent,omitempty"`
	Label          string     `json:"label"`
	Percent        float64    `json:"percent"`
	ResetsAt       *time.Time `json:"resets_at,omitempty"`
	Severity       string     `json:"severity,omitempty"`
}

// ProviderModel is one model the tool offers this login.
type ProviderModel struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// ProviderSnapshot is everything known about one tool instance. Plan and method are
// the tool's raw values (claudeConsolePlan for a Console account, which has no plan);
// Email is masked. A stale snapshot is the last good one, with
// Error naming the command that failed and what it said.
type ProviderSnapshot struct {
	Instance    string                  `json:"instance"`
	Driver      string                  `json:"driver"`
	Default     bool                    `json:"default"`
	ConfigDir   string                  `json:"config_dir"`
	State       string                  `json:"state"`
	Installed   bool                    `json:"installed"`
	Version     string                  `json:"version,omitempty"`
	AuthMethod  string                  `json:"auth_method,omitempty"`
	Plan        string                  `json:"plan,omitempty"`
	Email       string                  `json:"email,omitempty"`
	Limits      []ProviderLimit         `json:"limits"`
	Credits     *sessions.AccountCredit `json:"credits,omitempty"`
	Models      []ProviderModel         `json:"models"`
	Notes       []string                `json:"notes,omitempty"`
	NextCommand string                  `json:"next_command,omitempty"`
	CheckedAt   time.Time               `json:"checked_at"`
	Source      string                  `json:"source"`
	Stale       bool                    `json:"stale,omitempty"`
	Error       string                  `json:"error,omitempty"`

	// checking: the tool's status command did not answer in time, so the sign-in state is
	// unknown (a note says so); the next read probes again. Never sent to a client.
	checking bool
}

// providerInstance says where and how one instance is probed. err is why its
// environment could not be built.
type providerInstance struct {
	id, driver, configDir string
	own                   bool
	env                   []string
	err                   error
}

// providerEntry is one instance's last answer, protected by Module.mu.
// done lets concurrent readers share a probe without blocking background reads.
type providerEntry struct {
	done      chan struct{}
	snap      ProviderSnapshot
	have      bool
	lastErr   error
	attempted time.Time
}

func providerKey(driver, configDir string) string { return driver + "\x00" + configDir }

// forgetProviders drops a tool's snapshots: its login just changed.
func (m *Module) forgetProviders(driver string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.providerEntries {
		if strings.HasPrefix(key, driver+"\x00") {
			delete(m.providerEntries, key)
		}
	}
}

// ownLogin is the environment of the default instance: the engine user's own home
// and the tool's configuration variable only if the engine itself has it set. It is
// the only place the product reads a login nobody gave it, and only to report it.
func ownLogin(driver string) (env []string, configDir string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	facts, _ := driverfacts.Lookup(driver)
	env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1"}
	names := []string{facts.ConfigHomeEnv}
	if driver == "opencode" {
		names = append(names, "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME")
	}
	for _, name := range names {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	env = append(env, hostNetworkEnv()...)
	configDir = os.Getenv(facts.ConfigHomeEnv)
	if driver == "gemini-cli" && configDir != "" {
		configDir = filepath.Join(configDir, ".gemini")
	}
	if configDir != "" && strings.HasPrefix(facts.ConfigHomeEnv, "XDG_") {
		// An XDG base directory (Muse Code's XDG_DATA_HOME) holds the tool's own folder; it is
		// not the tool's configuration home itself.
		configDir = filepath.Join(configDir, filepath.Base(facts.ConfigDir))
	}
	if configDir == "" {
		configDir = filepath.Join(home, facts.ConfigDir)
	}
	return env, configDir, nil
}

// maskEmail keeps the first letter and the domain.
func maskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return "***"
	}
	first, _ := utf8.DecodeRuneInString(local)
	return string(first) + "***@" + domain
}

// handleProviders reports one snapshot per tool instance on this node. tenant_id
// adds the logins that organization made through Olivares.
func (m *Module) handleProviders(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		var tenant model.TenantID
		if raw := r.URL.Query().Get("tenant_id"); raw != "" {
			t, ok := tenantOf(raw)
			if !ok {
				fail(w, 400, "bad_request", "tenant_id must name an organization.")
				return
			}
			tenant = t
		}
		background := r.URL.Query().Get("background")
		// A background read returns the shared snapshot and changes nothing, so a console
		// polling it writes no ledger event. Every other read keeps its audit, including a
		// read served from the cache and one whose option is rejected below.
		if background != "true" {
			if err := audit(r.Context(), mc, "providers", "", nil); err != nil {
				unavailable(w)
				return
			}
		}
		if background != "" && background != "true" && background != "false" {
			fail(w, 400, "bad_request", "background must be true or false.")
			return
		}
		snaps, refreshing, err := m.providerSnapshotsRead(r.Context(), tenant, background == "true")
		if err != nil {
			loginHomeError(w, err)
			return
		}
		body := map[string]any{"providers": snaps}
		if background == "true" {
			body["refreshing"] = refreshing
		}
		write(w, 200, body)
	})(w, r, mc)
}

// Background reads return completed snapshots immediately. A cold instance is
// omitted until its native answer arrives; refreshing tells the console to poll.
func (m *Module) providerSnapshotsRead(ctx context.Context, tenant model.TenantID, background bool) ([]ProviderSnapshot, bool, error) {
	instances, err := m.providerInstances(ctx, tenant)
	if err != nil {
		return nil, false, err
	}
	snaps := make([]ProviderSnapshot, len(instances))
	pending := make([]bool, len(instances))
	var wg sync.WaitGroup
	for i, in := range instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snaps[i], pending[i] = m.providerSnapshotRead(ctx, in, background)
		}()
	}
	wg.Wait()
	out := make([]ProviderSnapshot, 0, len(snaps))
	refreshing := false
	for i, snap := range snaps {
		refreshing = refreshing || pending[i]
		if snap.Instance == "" {
			continue
		}
		// A login made through Olivares is listed only when it is signed in (Grok
		// Build, which reports no state, only when its session file exists); the
		// default instance is always listed.
		if instances[i].own || snap.State == stateReady || snap.State == stateUnknown {
			out = append(out, snap)
		}
	}
	return out, refreshing, ctx.Err()
}

// providerInstances lists the engine user's own login of each tool and, for a
// tenant, the login that organization made through Olivares. A tenant this node
// does not serve is an error, as it is for a sign-in status read.
func (m *Module) providerInstances(ctx context.Context, tenant model.TenantID) ([]providerInstance, error) {
	var out []providerInstance
	for _, facts := range driverfacts.All() {
		if facts.SignIn == "" {
			continue
		}
		own := providerInstance{id: facts.Key, driver: facts.Key, own: true}
		own.env, own.configDir, own.err = ownLogin(facts.Key)
		out = append(out, own)
		if tenant.IsZero() {
			continue
		}
		env, configDir, err := m.toolEnv(ctx, tenant, facts.Key, "")
		if err != nil {
			return nil, err
		}
		if configDir != own.configDir {
			out = append(out, providerInstance{id: driverfacts.OlivaresLoginInstance(facts.Key), driver: facts.Key, configDir: configDir, env: env})
		}
	}
	return out, nil
}

// providerSnapshotRead starts at most one probe per directory per refresh window.
// Synchronous callers wait for that probe; background callers get the last answer.
// An entry is a probe of a directory, not of a reader: the account of a launch on the
// organization's own login and its `<tool>/olivares` instance share one, so each caller's
// snapshot is named for that caller (Instance, Default) on the way out, whoever refreshed it.
func (m *Module) providerSnapshotRead(ctx context.Context, in providerInstance, background bool) (ProviderSnapshot, bool) {
	named := func(s ProviderSnapshot) ProviderSnapshot {
		if s.Instance != "" {
			s.Instance, s.Default = in.id, in.own
		}
		return s
	}
	key := providerKey(in.driver, in.configDir)
	m.mu.Lock()
	if m.providerEntries == nil {
		m.providerEntries = map[string]*providerEntry{}
	}
	e := m.providerEntries[key]
	if e == nil {
		e = &providerEntry{}
		m.providerEntries[key] = e
	}
	if m.ctx.Err() == nil && (e.attempted.IsZero() || time.Since(e.attempted) >= providerRefresh && e.done == nil) {
		e.attempted = time.Now()
		e.done = make(chan struct{})
		if e.have {
			e.snap.Stale = true
		}
		m.wg.Add(1)
		go m.refreshProvider(in, e)
	}
	done, snap := e.done, e.snap
	m.mu.Unlock()
	if done == nil {
		return named(snap), false
	}
	if background {
		return named(snap), true
	}
	select {
	case <-ctx.Done():
		return named(snap), true
	case <-done:
		m.mu.Lock()
		defer m.mu.Unlock()
		return named(e.snap), false
	}
}

func (m *Module) refreshProvider(in providerInstance, e *providerEntry) {
	defer m.wg.Done()
	if m.probeSlots != nil {
		select {
		case m.probeSlots <- struct{}{}:
			defer func() { <-m.probeSlots }()
		case <-m.ctx.Done():
		}
	}
	ctx, cancel := context.WithTimeout(m.ctx, providerProbeTimeout)
	defer cancel()
	snap, err := m.probeProvider(ctx, in)
	m.mu.Lock()
	defer m.mu.Unlock()
	e.lastErr = err
	switch {
	case err == nil && snap.checking && e.have:
		e.snap.Stale = true // the last answer stands until the tool answers again
	case err == nil:
		e.snap, e.have = snap, !snap.checking
	case e.have:
		e.snap.Stale, e.snap.Error = true, signInReason(err.Error(), "")
	default:
		snap.State, snap.Error = stateError, signInReason(err.Error(), "")
		e.snap = snap
	}
	if snap.checking || isTransientProbeErr(err) {
		// A probe that did not answer in time is unknown, never a failure kept for the
		// refresh window: the next read probes again.
		e.attempted = time.Time{}
	}
	close(e.done)
	e.done = nil
}

// LimitResetsAt is when the used-up usage windows of one instance lift: the latest reset
// among its windows at 100 percent, from the last answer the instance gave. It waits for
// no probe: a login that has not answered yet reports none, and a refresh that is due
// starts in the background, as for any background read. The caller decides whether the
// time is still ahead.
func (m *Module) LimitResetsAt(ctx context.Context, tenant model.TenantID, instance string) (time.Time, bool) {
	snaps, _, err := m.providerSnapshotsRead(ctx, tenant, true)
	if err != nil {
		return time.Time{}, false
	}
	var latest time.Time
	for _, snap := range snaps {
		if snap.Instance != instance {
			continue
		}
		for _, l := range snap.Limits {
			if l.Percent >= 100 && l.ResetsAt != nil && l.ResetsAt.After(latest) {
				latest = *l.ResetsAt
			}
		}
	}
	return latest, !latest.IsZero()
}

// AccountUsage is the usage windows of one provider account's own home, as its tool last
// reported them (the sessions module's account read). It shares the instance cache with the
// tenant's login when both name one directory, so a read starts at most one probe per
// refresh window. Without wait a cold account answers nothing now and a probe starts for
// the next read. Only Claude Code and Codex report plan windows; any other tool, an
// account not signed in, and an answer the tool did not give return nil: unknown.
func (m *Module) AccountUsage(ctx context.Context, tenant model.TenantID, driver, accountRef string, wait bool) []sessions.AccountUsage {
	snap, ok := m.accountSnapshot(ctx, tenant, driver, accountRef, wait)
	if !ok {
		return nil
	}
	out := make([]sessions.AccountUsage, 0, len(snap.Limits))
	for _, l := range snap.Limits {
		out = append(out, sessions.AccountUsage{Window: l.Window, Label: l.Label, Utilization: l.Percent, ResetsAt: l.ResetsAt, ObservedAt: snap.CheckedAt})
	}
	if snap.Credits != nil {
		out = append(out, sessions.AccountUsage{Window: "credits", Label: "Credits", Credit: snap.Credits, ObservedAt: snap.CheckedAt})
	}
	return out
}

// AccountPlan is the plan (the tool's raw value: max, promax) its tool last reported for one
// provider account's own home, from the same probe and cache as AccountUsage. Empty is unknown.
func (m *Module) AccountPlan(ctx context.Context, tenant model.TenantID, driver, accountRef string, wait bool) string {
	snap, ok := m.accountSnapshot(ctx, tenant, driver, accountRef, wait)
	if !ok {
		return ""
	}
	return snap.Plan
}

// accountSnapshot is the last good snapshot of one account's home, for the tools that
// report or cache plan window telemetry (Claude Code, Codex, Antigravity, Grok, and Cursor).
// A refresh that failed keeps the last answer with its error: that is no report, so unknown.
func (m *Module) accountSnapshot(ctx context.Context, tenant model.TenantID, driver, accountRef string, wait bool) (ProviderSnapshot, bool) {
	switch driver {
	case "claude", "codex", "antigravity", "grok", "cursor":
	default:
		return ProviderSnapshot{}, false
	}
	env, configDir, err := m.toolEnv(ctx, tenant, driver, accountRef)
	if err != nil {
		return ProviderSnapshot{}, false
	}
	if driver == "antigravity" || driver == "grok" {
		return m.nonSpawningAccountQuotaSnapshot(driver, configDir, accountRef, env)
	}
	snap, _ := m.providerSnapshotRead(ctx, providerInstance{id: accountRef, driver: driver, configDir: configDir, env: env}, !wait)
	return snap, snap.State == stateReady && snap.Error == ""
}
