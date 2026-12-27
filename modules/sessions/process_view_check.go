// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Whether a confined child can get a private view of processes depends on what confines the
// engine itself: its systemd unit, its container's seccomp profile, the appliance's policy. A
// command started from a shell is under none of them, so only the engine's own check answers
// for the engine. The engine makes it when it starts, on its first start of a child on a server
// of two or more people, and at every refusal, and records the result where `olivares doctor`
// reads it. A refusal carries the same record: what the kernel refused, and the setting of
// this deployment that allows it.

// ProcessViewCheck is one check by the engine, in its own context.
type ProcessViewCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	// Available says a confined child gets the view here.
	Available bool `json:"available"`
	// Refusal is what the check was refused, as the kernel said it; empty when Available.
	Refusal string `json:"refusal,omitempty"`
	// Deployment is how this engine runs: DeploymentUnit, DeploymentContainer,
	// DeploymentAppliance or DeploymentHost.
	Deployment string `json:"deployment"`
	// Remedy names the setting of that deployment that allows the view; empty when Available.
	Remedy string `json:"remedy,omitempty"`
	// Exposure says what a session reads here that the deployment used to cover, and what
	// covers it again: a container that gives the view without the image's session AppArmor
	// profile (containerExposure). Empty when there is nothing to say.
	Exposure string `json:"exposure,omitempty"`
	// SessionMounts is the engine's check of a confined child's read-only mounts, made when it
	// started (CheckSessionMounts).
	SessionMounts *SessionMountsCheck `json:"session_mounts,omitempty"`
	// Server is the host whose engine checked: servers that share a data directory share the record.
	Server string `json:"server,omitempty"`
}

// The deployments a remedy is written for (coreconfine.HostRemedy).
const (
	DeploymentUnit      = coreconfine.DeploymentUnit
	DeploymentContainer = coreconfine.DeploymentContainer
	DeploymentAppliance = coreconfine.DeploymentAppliance
	DeploymentHost      = coreconfine.DeploymentHost
)

// ProcessViewCheckFile is the record's name in the engine's data directory.
const ProcessViewCheckFile = "process-view.json"

var (
	processViewCheckDir  atomic.Pointer[string]
	lastProcessViewCheck atomic.Pointer[ProcessViewCheck]
	sawSeveralPeople     atomic.Bool
)

// processViewUnavailable is the engine's check; a test replaces it.
var processViewUnavailable = confine.ProcessViewUnavailable

// deploymentOfEngine and engineAppArmorLabel say how this engine runs and under which AppArmor
// profile; a test replaces them.
var (
	deploymentOfEngine  = coreconfine.EngineDeployment
	engineAppArmorLabel = appArmorLabel
)

// CheckProcessView makes the check in this process and records it: in memory for the reason of
// a refusal, and in dataDir for `olivares doctor`. The composition root calls it when the engine
// starts, and with no dataDir in a command that only opens the engine's data: such a command runs
// outside what confines the engine, so its answer is not the engine's and is not written.
func CheckProcessView(dataDir string) ProcessViewCheck {
	if dataDir == "" {
		processViewCheckDir.Store(nil)
	} else {
		processViewCheckDir.Store(&dataDir)
	}
	return recordProcessView(processViewUnavailable())
}

// ProcessView is the engine's last check, for the security posture; ok is false where the engine
// has not checked.
func ProcessView() (check ProcessViewCheck, ok bool) {
	last := lastProcessViewCheck.Load()
	if last == nil {
		return ProcessViewCheck{}, false
	}
	return *last, true
}

// recordProcessView records the outcome of a check or of a launch's own attempt.
func recordProcessView(err error) ProcessViewCheck {
	check := ProcessViewCheck{CheckedAt: time.Now().UTC(), Available: err == nil, Deployment: deploymentOfEngine(), Server: engineNode()}
	if err != nil {
		check.Refusal = err.Error()
		check.Remedy = coreconfine.HostRemedy(check.Deployment, check.Refusal)
	}
	if mounts, ok := SessionMounts(); ok {
		check.SessionMounts = &mounts
	}
	check.Exposure = containerExposure(check.Deployment, check.Available, engineAppArmorLabel())
	keepProcessView(check)
	return check
}

// keepProcessView keeps check in memory and, where the engine named one, in its data directory.
func keepProcessView(check ProcessViewCheck) {
	lastProcessViewCheck.Store(&check)
	if dir := processViewCheckDir.Load(); dir != nil {
		// Written beside its name and renamed, so a reader never sees half of it. A record
		// that cannot be written is not a reason to refuse or to start anything.
		if raw, err := json.MarshalIndent(check, "", "  "); err == nil {
			tmp := filepath.Join(*dir, ProcessViewCheckFile+".tmp")
			if os.WriteFile(tmp, append(raw, '\n'), 0o640) == nil {
				_ = os.Rename(tmp, filepath.Join(*dir, ProcessViewCheckFile))
			}
		}
	}
}

// ReadProcessViewCheck decodes the record an engine left in its data directory.
func ReadProcessViewCheck(raw []byte) (ProcessViewCheck, error) {
	var check ProcessViewCheck
	err := json.Unmarshal(raw, &check)
	return check, err
}

// toAllow names the setting of this engine's deployment that allows what the host refused a child,
// for the end of a refusal that says what that was.
func toAllow(refused error) string {
	return "; to allow it: " + coreconfine.HostRemedy(deploymentOfEngine(), refused.Error())
}

// sessionAppArmorProfile is the AppArmor profile the image ships for the engine's container
// (deploy/apparmor/olivares-sessions.conf), which Compose and the documented docker run select.
const sessionAppArmorProfile = "olivares-sessions"

// appArmorLabel is this process's AppArmor label as the kernel gives it to the process itself
// ("olivares-sessions (enforce)", "unconfined"), or "" where AppArmor gives none. The file is
// AppArmor's own (kernel 5.8 on; every kernel with the Landlock sessions need has it), so a
// label of another security module is never read as AppArmor's.
func appArmorLabel() string {
	raw, err := os.ReadFile("/proc/self/attr/apparmor/current")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
}

// containerExposure is what a session reads in a container that gives the view without the
// image's session AppArmor profile in enforce mode. There the view needs systempaths=unconfined
// (the kernel refuses a session a /proc of its own while Docker's masks cover entries of the
// container's), so the paths Docker masks are open to every process of the container, and only
// that profile refuses them in Docker's place; without it the files' owner and mode are all
// that is left. The paths are the ones measured readable that way (SECURITY.md).
func containerExposure(deployment string, available bool, label string) string {
	if deployment != DeploymentContainer || !available || label == sessionAppArmorProfile+" (enforce)" {
		return ""
	}
	shown := label
	if shown == "" {
		shown = "none, this host gives the container no AppArmor"
	}
	return "this container gives a session its own view of processes with systempaths=unconfined but runs without the image's session AppArmor profile in enforce mode (its AppArmor label: " + shown + "), so every session, terminal and SFTP session here reads what Docker would mask: /proc/acpi, /proc/interrupts, /proc/keys (its own keys), /proc/latency_stats, /proc/scsi and /sys/firmware (SECURITY.md); on an AppArmor 4 host, load the image's profile and select it with --security-opt apparmor=olivares-sessions (INSTALL.md shows the commands)"
}
