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
}

// The deployments a remedy is written for.
const (
	DeploymentUnit      = "systemd unit"
	DeploymentContainer = "container"
	DeploymentAppliance = "appliance"
	DeploymentHost      = "host"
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
	deploymentOfEngine  = engineDeployment
	engineAppArmorLabel = appArmorLabel
)

// CheckProcessView makes the check in this process and records it: in memory for the reason of
// a refusal, and in dataDir (when named) for `olivares doctor`. The composition root calls it
// when the engine starts.
func CheckProcessView(dataDir string) ProcessViewCheck {
	if dataDir != "" {
		processViewCheckDir.Store(&dataDir)
	}
	return recordProcessView(processViewUnavailable())
}

// recordProcessView records the outcome of a check or of a launch's own attempt.
func recordProcessView(err error) ProcessViewCheck {
	check := ProcessViewCheck{CheckedAt: time.Now().UTC(), Available: err == nil, Deployment: deploymentOfEngine()}
	if err != nil {
		check.Refusal = err.Error()
		check.Remedy = processViewRemedy(check.Deployment, check.Refusal)
	}
	check.Exposure = containerExposure(check.Deployment, check.Available, engineAppArmorLabel())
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
	return check
}

// ReadProcessViewCheck decodes the record an engine left in its data directory.
func ReadProcessViewCheck(raw []byte) (ProcessViewCheck, error) {
	var check ProcessViewCheck
	err := json.Unmarshal(raw, &check)
	return check, err
}

// applianceImageFile is the file the Server appliance's image carries (the engine reads it for
// its disaster-recovery page too).
const applianceImageFile = "/etc/olivares-appliance/image"

// engineDeployment says how this engine runs, from what its own process can see: the
// appliance's image marker or the label its policy gives the engine, a container runtime's
// marker, the invocation systemd names for a unit. Anything else is a host started by hand.
func engineDeployment() string {
	if info, err := os.Stat(applianceImageFile); err == nil && info.Mode().IsRegular() {
		return DeploymentAppliance
	}
	if label, err := os.ReadFile("/proc/self/attr/current"); err == nil && strings.Contains(string(label), ":olivares_t:") {
		return DeploymentAppliance
	}
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return DeploymentContainer
		}
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return DeploymentContainer
	}
	if os.Getenv("INVOCATION_ID") != "" {
		return DeploymentUnit
	}
	return DeploymentHost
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

// processViewRemedy names, for a deployment, the setting that allows what the check was
// refused. The check fails at its first refusal, and each was measured under the confinement
// it names. The process that cannot be started in its namespaces: the clone, EPERM from the
// unit's RestrictNamespaces or the container's seccomp profile. The /proc of the child's own,
// which the kernel refuses (EPERM) while the engine's own /proc is partly covered, as a unit's
// ProtectKernel lines and a container's masked paths cover it. And a mount that a security
// module of the host refuses (EACCES): AppArmor under Docker's default profile, or SELinux.
func processViewRemedy(deployment, refusal string) string {
	clone := strings.Contains(refusal, "fork/exec")
	module := !clone && strings.Contains(refusal, "permission denied")
	proc := !clone && !module && strings.Contains(refusal, "mount a /proc")
	switch deployment {
	case DeploymentUnit:
		switch {
		case clone:
			return "set RestrictNamespaces=user net mnt pid ipc uts in the engine's systemd unit (the unit of this version has it; an older unit or a local override that says \"user net mnt\" refuses the PID and IPC namespaces): systemctl edit olivares, then systemctl restart olivares"
		case proc:
			return "the engine's systemd unit covers entries of /proc, and the kernel then refuses a child a /proc of its own: the unit of this version sets neither ProtectKernelTunables= nor ProtectKernelLogs=, so an older unit or a local override does; set ProtectKernelTunables=false and ProtectKernelLogs=false (systemctl edit olivares), then systemctl restart olivares"
		case module:
			return "a security module of this host (SELinux or AppArmor) refuses the engine a mount of the view in the child's own namespaces: read the refusal (ausearch --input-logs -m avc -c olivares, or the kernel log for AppArmor) and allow the engine's domain or profile the proc, tmpfs and devpts mounts"
		}
		return "the engine's systemd unit refuses a mount the view makes in the child's own namespaces: the unit needs SystemCallFilter=mount and RestrictNamespaces=user net mnt pid ipc uts; compare a local override (systemctl cat olivares) with the packaged unit, then systemctl restart olivares"
	case DeploymentContainer:
		switch {
		case clone:
			return "start the container with the seccomp profile of this version, /usr/share/olivares/olivares-sessions.json in the image (--security-opt seccomp=olivares-sessions.json, or Compose's security_opt): its clone rule allows CLONE_NEWPID and CLONE_NEWIPC, which an older copy of the file and Docker's default profile refuse"
		case proc:
			return "Docker covers parts of the container's /proc, and the kernel then refuses a child a /proc of its own: start the container with --security-opt systempaths=unconfined (in Compose, add systempaths=unconfined to security_opt)"
		}
		return "a security module of the container's host refuses the mounts of the view in this container. On an AppArmor host, load and select the image's AppArmor profile, /usr/share/olivares/olivares-sessions.conf (--security-opt apparmor=olivares-sessions; INSTALL.md shows the commands). A container that SELinux confines is not supported for a server of two or more people in this version"
	case DeploymentAppliance:
		return "the appliance allows the view from olivares-selinux 1.0.0-46, whose policy rows PVIEW-01 to PVIEW-09 let olivares_t mount a session's /proc, /dev/shm and /dev/pts, with the unit of this version (RestrictNamespaces=user net mnt pid ipc uts, no ProtectKernelTunables= or ProtectKernelLogs=): compare rpm -q olivares-selinux, update the appliance, and read a refusal with ausearch --input-logs -m avc -c olivares"
	}
	return "allow the engine unprivileged user, mount, PID and IPC namespaces and the /proc, tmpfs and devpts mounts in them (on Ubuntu, the AppArmor profile the package installs)"
}
