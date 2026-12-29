// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/hostcmd"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// How a tool is updated from here (ToolUpdate.UpdateWith).
const (
	updateWithInstall = "install" // the verified installer: POST /plans, then POST /installs
	updateWithOwner   = "owner"   // the installer that owns it: POST /updates
	updateWithNone    = "none"    // not from here; Reason says why
)

// jobKindUpdate is Job.Kind of an update its own installer ran.
const jobKindUpdate = "update"

// updateTimeout bounds one owner's update command, download included.
const updateTimeout = 20 * time.Minute

// ToolUpdate says who installed the program sessions run, and how it is updated.
type ToolUpdate struct {
	Driver    string `json:"driver"`
	Installed bool   `json:"installed"`
	// Owner is olivares, npm, homebrew, vendor or unknown; "" when nothing is installed.
	Owner           string `json:"owner"`
	UpdateWith      string `json:"update_with"`
	Program         string `json:"program,omitempty"`
	ResolvedProgram string `json:"resolved_program,omitempty"`
	Package         string `json:"package,omitempty"`
	Version         string `json:"version,omitempty"`
	// Command is what updates it, for a terminal on the server.
	Command string `json:"command,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Pinned  bool   `json:"pinned"`
	// LiveSessions counts the running sessions that use this program. An update in place
	// waits until there is none; the verified installer places the new release beside it.
	LiveSessions int `json:"live_sessions"`
}

// handleUpdateOwner proves which installer owns a tool's executable and says how it is updated, without changing anything.
func (m *Module) handleUpdateOwner(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		driver := r.URL.Query().Get("driver")
		if !updatable(driver) {
			fail(w, 400, "bad_request", "Choose an agent tool.")
			return
		}
		if err := audit(r.Context(), mc, "update.read", "", map[string]any{"driver": driver}); err != nil {
			unavailable(w)
			return
		}
		state, _, err := m.toolUpdate(r.Context(), driver)
		if err != nil {
			installerError(w, err)
			return
		}
		write(w, 200, state)
	})(w, r, mc)
}

// handleUpdate updates a tool in place with the installer that owns it, and succeeds only when its version changed.
func (m *Module) handleUpdate(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(true, m.update)(w, r, mc)
}

// updatable reports a tool this server installs or runs sessions of.
func updatable(driver string) bool {
	facts, ok := driverfacts.Lookup(driver)
	return ok && (facts.Session || facts.Installer != "")
}

// toolUpdate reads who owns driver's executable: the program sessions run, or, when they
// find none, a copy a known installer left in the vendor's usual places, so that updating
// it never puts a second copy beside it.
func (m *Module) toolUpdate(ctx context.Context, driver string) (ToolUpdate, toolinstall.Owner, error) {
	state := ToolUpdate{Driver: driver, UpdateWith: updateWithNone}
	facts, _ := driverfacts.Lookup(driver)
	home, _ := os.UserHomeDir()
	program := m.program(driver)
	owner, err := toolinstall.Owner{}, error(nil)
	if _, lookErr := exec.LookPath(program); program != "" && lookErr == nil {
		if owner, err = m.engine.OwnerOf(ctx, m.root, driver, program, home); err != nil {
			return state, owner, err
		}
	} else if paths, pathsErr := m.engine.ProviderDefaultPaths(driver, home); pathsErr == nil {
		for _, path := range paths {
			if found, ownErr := m.engine.OwnerOf(ctx, m.root, driver, path, home); ownErr == nil && found.Kind != toolinstall.OwnerUnknown {
				owner = found
				break
			}
		}
	}
	pinnedHere := m.sessions != nil && m.sessions.ToolPinnedByDeployment(driver)
	state.Pinned = pinnedHere || owner.Pinned
	const pinnedReason = "The server's configuration pins this tool's executable. Change or remove that setting to update it."
	if owner.Path == "" {
		switch {
		case pinnedHere:
			state.Reason = pinnedReason
		case facts.Installer == "" || facts.NotOffered != "":
			state.Reason = facts.Name + " is not installed on this server."
		default:
			state.UpdateWith = updateWithInstall
		}
		return state, owner, nil
	}
	state.Installed, state.Program, state.ResolvedProgram = true, owner.Path, owner.Resolved
	state.Owner, state.Package, state.Version = owner.Kind, owner.Package, owner.Version
	if owner.Kind == toolinstall.OwnerUnknown {
		state.Owner = "unknown"
	}
	if len(owner.Command) > 0 {
		state.Command = hostcmd.Words(owner.Command...)
	}
	if m.sessions != nil {
		state.LiveSessions = len(m.sessions.LiveToolSessions(owner.Resolved))
	}
	switch {
	case owner.Kind == toolinstall.OwnerOlivares: // its verified receipt names the release
	case owner.Kind == toolinstall.OwnerUnknown || owner.Refused != "" || m.readOnly:
		// Reading who owns a program never runs one nobody vouches for, nor anything on a
		// read-only server: its version is what another read of the same file left, if any.
		if info, err := os.Stat(owner.Path); err == nil {
			line, _ := m.releases.known(owner.Path, info)
			state.Version = versionIn(driver, line)
		}
	default:
		state.Version = versionIn(driver, m.reportedVersion(ctx, driver, owner.Resolved))
	}
	switch vendor := facts.VendorInstall; {
	case pinnedHere:
		state.Reason = pinnedReason
	case owner.Kind == toolinstall.OwnerOlivares:
		state.UpdateWith = updateWithInstall
	case owner.Refused != "":
		state.Reason = owner.Refused
	case owner.Pinned:
		state.Reason = "Homebrew pins " + owner.Package + ". Run brew unpin first."
	case m.readOnly:
		state.Reason = "Tool changes are disabled on this read-only server."
	case owner.Kind == toolinstall.OwnerVendor && vendor.Below != "" && driverfacts.AtLeast(state.Version, vendor.Below):
		state.Reason = "This release of " + facts.Name + " is not updated from here. Run the command on the server."
	case state.Version == "":
		state.Reason = facts.Name + " does not report its version, so an update could not be checked. Run the command on the server."
	default:
		state.UpdateWith = updateWithOwner
	}
	return state, owner, nil
}

// versionIn is the version line, a tool's --version output, names.
func versionIn(driver, line string) string {
	if v := toolinstall.ReportedVersion(driver, line); v != "" {
		return v
	}
	return oneLine(line, 64)
}

func (m *Module) update(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.lifecycleWritable(w) {
		return
	}
	var in struct {
		Driver string   `json:"driver"`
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
	if !updatable(in.Driver) {
		fail(w, 400, "bad_request", "Choose an agent tool.")
		return
	}
	// One request is admitted at a time, as an installation is.
	m.installing.Lock()
	defer m.installing.Unlock()
	m.mu.Lock()
	old, busy, full := m.jobs[id], m.active, len(m.jobs) >= maxRetained
	var replay Job
	if old != nil {
		replay = old.Job
	}
	m.mu.Unlock()
	if old != nil {
		switch {
		case old.Tenant != mc.Tenant:
			fail(w, 404, "not_found", "Job not found.")
		case replay.Kind != jobKindUpdate || replay.Driver != in.Driver:
			fail(w, 409, "conflict", "This request ID already identifies a different job.")
		case audit(r.Context(), mc, "update.replay", id, nil) != nil:
			unavailable(w)
		default:
			write(w, 202, replay)
		}
		return
	}
	if busy {
		fail(w, 409, "install_busy", "Another host tool installation is running.")
		return
	}
	if full {
		fail(w, 409, "journal_full", "The tool job journal is full. Archive it before another installation.")
		return
	}
	state, owner, err := m.toolUpdate(r.Context(), in.Driver)
	if err != nil {
		installerError(w, err)
		return
	}
	meta := map[string]any{"driver": in.Driver, "owner": state.Owner, "package": state.Package, "from_version": state.Version, "command": state.Command}
	if err := audit(r.Context(), mc, "update.requested", id, meta); err != nil {
		unavailable(w)
		return
	}
	name := toolLabel(in.Driver)
	switch state.UpdateWith {
	case updateWithOwner:
	case updateWithInstall:
		fail(w, 409, "conflict", "Olivares AI installs "+name+" itself. Plan and install its new release instead.")
		return
	default:
		if !state.Installed {
			fail(w, 409, "tool_not_installed", state.Reason)
			return
		}
		fail(w, 409, "conflict", name+" was not updated. "+state.Reason)
		return
	}
	release, err := m.sessions.HoldToolForUpdate(in.Driver, owner.Resolved)
	if errors.Is(err, sessions.ErrToolInUse) {
		fail(w, 409, "tool_in_use", name+" was not updated, and its running sessions were not touched. "+err.Error())
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	now := time.Now().UTC()
	j := &savedJob{Tenant: mc.Tenant, Job: Job{ID: id, Kind: jobKindUpdate, Driver: in.Driver, Owner: state.Owner, Version: state.Version,
		FromVersion: state.Version, Command: state.Command, State: "running", CreatedAt: now, UpdatedAt: now}}
	if err := m.save(j); err != nil {
		release()
		unavailable(w)
		return
	}
	accepted := j.Job
	m.mu.Lock()
	m.jobs[id] = j
	m.active = true
	m.wg.Add(1)
	m.mu.Unlock()
	go m.runUpdate(j, owner, mc, release)
	w.Header().Set("Location", "/v1/m/agenttools/jobs/"+id.String())
	write(w, 202, accepted)
}

func toolLabel(driver string) string {
	if facts, ok := driverfacts.Lookup(driver); ok {
		return facts.Name
	}
	return driver
}

// runUpdate runs the owner's one command and reads the version again. The job succeeds only
// when the same owner's tool now reports another version.
func (m *Module) runUpdate(j *savedJob, owner toolinstall.Owner, mc api.ModuleContext, release func()) {
	defer m.wg.Done()
	release = sync.OnceFunc(release)
	defer release()
	ctx, cancel := context.WithTimeout(m.ctx, updateTimeout)
	defer cancel()
	runErr := m.runOwner(ctx, j, owner)
	after, sameOwner := "", false
	if m.ctx.Err() == nil {
		readCtx, done := context.WithTimeout(m.ctx, time.Minute)
		if state, now, err := m.toolUpdate(readCtx, j.Driver); err == nil {
			after, sameOwner = state.Version, now.Kind == owner.Kind && now.Package == owner.Package
		}
		done()
	}
	m.mu.Lock()
	outcome := *j
	m.mu.Unlock()
	name, from := toolLabel(j.Driver), outcome.FromVersion
	outcome.State = "failed"
	if after != "" {
		outcome.Version = after
	}
	switch {
	case m.ctx.Err() != nil:
		outcome.State, outcome.Error = "interrupted", "The server stopped during the update. Read the tool's version before retrying."
	case after == "":
		outcome.Error = fmt.Sprintf("%s was at %s before the update and does not answer now. Read the output, then run its installer on the server.", name, from)
	case !sameOwner:
		outcome.Error = fmt.Sprintf("%s is no longer the one its installer had put there. It reports %s.", name, after)
	case after == from && runErr != nil:
		outcome.Error = fmt.Sprintf("The update failed (%v). %s is still at %s.", runErr, name, from)
	case after == from:
		outcome.Error = fmt.Sprintf("The update ended and %s is still at %s. It may already be the newest release its installer offers.", name, from)
	case runErr != nil:
		outcome.Error = fmt.Sprintf("The update did not end well (%v), and %s now reports %s; it was at %s.", runErr, name, after, from)
	default:
		outcome.State = "succeeded"
	}
	release() // a session may start as soon as the job reads ended
	m.settle(j, outcome, mc, jobKindUpdate, map[string]any{"driver": outcome.Driver, "owner": outcome.Owner, "package": owner.Package,
		"from_version": from, "version": outcome.Version, "command": outcome.Command})
}

// runOwner runs the owner's command confined: it writes the directories that installer
// owns and a temporary directory of its own, and nothing else on the server. On a host without
// Landlock the composition's child command refuses it when the server has two or more people;
// with one, npm, brew or the vendor's updater runs with the engine's rights, as a signed
// install's tool does (toolinstall.RefuseUnconfinedUnsigned refuses the unsigned ones).
func (m *Module) runOwner(ctx context.Context, j *savedJob, owner toolinstall.Owner) error {
	if err := toolinstall.RefuseUnconfinedUnsigned(m.engine.VerificationLevels()[j.Driver], j.Driver, hostConfinement()); err != nil {
		return err
	}
	tmp, err := confine.ChildTempDir()
	if err != nil {
		return fmt.Errorf("the update's temporary directory: %w", err)
	}
	defer confine.RemoveChildTemp(tmp)
	home := owner.Home
	if home == "" {
		home = tmp
	}
	env := []string{"HOME=" + home, "PATH=" + filepath.Dir(owner.Command[0]) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1", "BROWSER=true", "TMPDIR=" + tmp,
		"NPM_CONFIG_CACHE=" + filepath.Join(tmp, "npm"), "HOMEBREW_CACHE=" + filepath.Join(tmp, "homebrew"), "HOMEBREW_TEMP=" + tmp}
	env = append(env, owner.Env...)
	if owner.EmptyConfigHome != "" {
		config := filepath.Join(tmp, "config")
		if err := os.Mkdir(config, 0o700); err != nil {
			return err
		}
		env = append(env, owner.EmptyConfigHome+"="+config)
	}
	env = append(env, hostNetworkEnv()...)
	if owner.Home != "" {
		// Only an existing directory can be granted; the vendor's installer made most of them.
		for _, dir := range owner.Writable {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return fmt.Errorf("prepare the tool's directory: %w", err)
			}
		}
	}
	if m.root != "" {
		ctx = confine.WithManagedToolsRoot(ctx, m.root)
	}
	cmd, done, err := m.build()(ctx, append([]string{tmp}, owner.Writable...), owner.Readable, owner.Command[0], owner.Command[1:]...)
	if err != nil {
		return err
	}
	if done != nil {
		defer done()
	}
	cmd.Env, cmd.Dir = env, tmp
	configureSignInChildProcess(cmd)
	cmd.WaitDelay = 5 * time.Second
	out := updateOutput{m, j}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("it did not end within %s", updateTimeout)
		}
		return err
	}
	return nil
}

// updateOutput keeps the end of the owner's own output on the job. It is journaled once,
// with the outcome: an installer writes many small pieces.
type updateOutput struct {
	m *Module
	j *savedJob
}

func (o updateOutput) Write(b []byte) (int, error) {
	text := strings.ToValidUTF8(ansiEscape.ReplaceAllString(string(b), ""), "")
	o.m.mu.Lock()
	defer o.m.mu.Unlock()
	o.j.Progress += text
	if over := len(o.j.Progress) - 16<<10; over > 0 {
		o.j.Progress = strings.ToValidUTF8(o.j.Progress[over:], "")
	}
	o.j.UpdatedAt = time.Now().UTC()
	return len(b), nil
}
