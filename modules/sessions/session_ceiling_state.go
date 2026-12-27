// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// A native session runs under its memory and task ceilings in a systemd scope of its own,
// which the user manager of the engine's account makes (applySessionScope). Whether it can
// depends on the host and on how the engine runs, so the engine asks once when it starts, and
// every launch says again what it found: the console's posture shows the last answer, and the
// engine records it where `olivares doctor` reads it, with the step that gives the ceilings.
// A session never runs without them in silence.

// The states of a native session's memory and task ceilings on this node.
const (
	// CeilingsUnknown: nothing has asked yet since the engine started.
	CeilingsUnknown = "unknown"
	// CeilingsApplied: a session runs in a systemd scope of its own that carries them.
	CeilingsApplied = "applied"
	// CeilingsMissing: a session runs without them on this host (systemd refuses its scope, or
	// the host has no systemd and the engine runs in no container); the reason says why and the
	// remedy what gives them.
	CeilingsMissing = "missing"
	// CeilingsShared: the engine runs in a container, shown by a signal the reason names, with
	// no systemd: sessions have no ceilings of their own and share the container's limits.
	CeilingsShared = "shared"
	// CeilingsOff: the engine is configured with no memory and no task ceiling.
	CeilingsOff = "off"
)

// SessionCeilingsFile is the record's name in the engine's data directory.
const SessionCeilingsFile = "session-ceilings.json"

// SessionCeilings is what the engine last found about a native session's memory and task
// ceilings on this node.
type SessionCeilings struct {
	CheckedAt time.Time `json:"checked_at"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	Remedy    string    `json:"remedy,omitempty"`
	// Server is the host whose engine checked: servers that share a data directory share the record.
	Server string `json:"server,omitempty"`
}

var (
	lastCeilings atomic.Pointer[SessionCeilings]
	ceilingsDir  atomic.Pointer[string]
)

// applySessionScope puts cmd in a systemd scope that carries the ceilings (sessionScope) and
// records what it found. It returns "" when the scope is in place, when no ceiling was asked
// for and when the host has no systemd, else the reason for the run's confinement reason. A
// launch that asks for no ceiling (a terminal, a setup command) says nothing about the node
// and records nothing.
func applySessionScope(cmd *exec.Cmd, memoryMax, tasksMax string, hidden bool) string {
	reason, _ := applySessionScopeState(cmd, memoryMax, tasksMax, hidden)
	return reason
}

// applySessionScopeState is applySessionScope that also says whether cmd now starts the scope chain, which a launch
// starts in the engine's own SELinux domain (startSession).
func applySessionScopeState(cmd *exec.Cmd, memoryMax, tasksMax string, hidden bool) (reason string, scoped bool) {
	state, why := sessionScope(cmd, memoryMax, tasksMax, hidden)
	if state == CeilingsOff {
		return "", false
	}
	observeCeilings(state, why)
	switch state {
	case CeilingsMissing:
		return "the session runs without its memory and task ceilings: " + why, false
	case CeilingsShared:
		return "the session has no memory and task ceilings of its own: " + why, false
	}
	return "", true
}

// noCeilingsConfigured is the run's reason for a session the server configures no ceiling for.
const noCeilingsConfigured = "no memory or task ceilings are configured for sessions on this server"

// sessionScopeReason is the run's confinement reason about the ceilings, given what applying the
// scope found: a session the server configures no ceiling for says so, so a session that runs
// without them always says why.
func sessionScopeReason(spec LaunchSpec, applied string) string {
	if applied == "" && spec.NoCeilings && spec.MemoryMax == "" && spec.TasksMax == "" {
		return noCeilingsConfigured
	}
	return applied
}

// observeCeilings records what a check or a launch found: in memory for the console, and in
// the data directory (once the engine named it) for doctor. It returns the record.
func observeCeilings(state, reason string) SessionCeilings {
	c := SessionCeilings{CheckedAt: time.Now().UTC(), State: state, Reason: reason, Remedy: ceilingsRemedy(state, reason), Server: engineNode()}
	lastCeilings.Store(&c)
	if dir := ceilingsDir.Load(); dir != nil {
		// A record that cannot be written is not a reason to refuse or to start anything.
		if raw, err := json.MarshalIndent(c, "", "  "); err == nil {
			_ = writeCeilingsRecord(*dir, append(raw, '\n'))
		}
	}
	return c
}

// writeCeilingsRecord writes the record beside its name and renames it into place, so a reader
// never sees half of it; each write has a temporary file of its own, so two launches that record
// at once never interleave in one.
func writeCeilingsRecord(dir string, raw []byte) error {
	f, err := os.CreateTemp(dir, SessionCeilingsFile+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err = f.Write(raw); err == nil {
		err = f.Chmod(0o640)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, SessionCeilingsFile))
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// CeilingsNoSystemd reports whether a missing-ceilings reason reflects a host
// without systemd (such as OpenRC on Alpine Linux or a non-systemd init),
// rather than a broken systemd scope or missing user manager on a systemd host.
func CeilingsNoSystemd(reason string) bool {
	return strings.Contains(reason, "OpenRC") ||
		strings.Contains(reason, "no systemd and no control groups") ||
		strings.Contains(reason, "no systemd-run") ||
		strings.Contains(reason, "systemd is not running")
}

// ceilingsRemedy is the step that gives a session its ceilings, for what was found.
func ceilingsRemedy(state, reason string) string {
	account, uid := "<account>", "<uid>"
	if u, err := user.Current(); err == nil {
		account, uid = u.Username, u.Uid
	}
	switch {
	case state == CeilingsShared:
		return "give the engine's container its own limits, which every session shares: docker run --memory and --pids-limit, Compose's mem_limit and pids_limit, or the pod's resources.limits"
	case state != CeilingsMissing:
		return ""
	case strings.Contains(reason, "OpenRC"):
		return "a session gets no ceilings of its own under OpenRC; cap the engine's service, which every session shares, with rc_cgroup_settings in /etc/conf.d/olivares (memory.max and pids.max, one per line; rc_cgroup_mode unified or hybrid in /etc/rc.conf), or run the engine under systemd for each session's own"
	case strings.Contains(reason, "no systemd and no control groups"):
		return "a session cannot get memory and task ceilings here; run the server on Linux with systemd (a Linux host, or WSL 2) for them"
	case strings.Contains(reason, "no systemd-run") || strings.Contains(reason, "systemd is not running"):
		return "run the engine on a host with systemd (the deb and rpm packages' unit gives each session its scope), or cap the engine's service with the limits its init applies, which every session shares"
	case strings.Contains(reason, "no env"):
		return "install env (coreutils), which systemd-run's scope needs, then restart the engine"
	case strings.Contains(reason, "no user manager"):
		return "give the engine's account " + account + " a user manager that outlives a sign-in: sudo loginctl enable-linger " + account + " (the packages do it for the account they create), then restart the engine"
	case strings.Contains(reason, "cannot be kept away from its user manager"):
		return "a session must be kept away from the user manager that makes its scope: the session-confinement check names what this host lacks"
	default:
		return "the user manager of " + account + " refused the scope: read its log (journalctl _UID=" + uid + " --since -10min) and its state (sudo -u " + account + " XDG_RUNTIME_DIR=/run/user/" + uid + " systemctl --user status)"
	}
}

// Ceilings reports what the engine last found about a native session's memory and task
// ceilings on this node. It reads a recorded value: it starts nothing.
func (m *Module) Ceilings() SessionCeilings {
	if c := lastCeilings.Load(); c != nil {
		return *c
	}
	return SessionCeilings{State: CeilingsUnknown}
}

// CheckCeilings asks, once when the engine starts, whether a native session gets its memory
// and task ceilings here, with the ceilings this engine is configured with: it asks the user
// manager for a scope as a launch does, records the answer for the console and, in dataDir,
// for `olivares doctor`, and returns it. The composition root calls it.
func (m *Module) CheckCeilings(dataDir string) SessionCeilings {
	if dataDir != "" {
		ceilingsDir.Store(&dataDir)
	}
	// The command is only rewritten, never started: the scope's own probe is the question.
	probe := exec.Command("/bin/true") // #nosec G204 -- a fixed program that is never started
	return observeCeilings(sessionScope(probe, m.rt.limits.MemoryMax, m.rt.limits.TasksMax, true))
}

// ReadSessionCeilings decodes the record an engine left in its data directory.
func ReadSessionCeilings(raw []byte) (SessionCeilings, error) {
	var c SessionCeilings
	err := json.Unmarshal(raw, &c)
	return c, err
}
