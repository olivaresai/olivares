// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"os"
	"strings"
	"syscall"
)

// What confines the engine itself decides what it can give a child: its systemd unit, its container's
// seccomp and AppArmor profiles, the appliance's policy, its host. A refusal names the setting of
// that deployment, so the person who reads it can act on it.

// The deployments a remedy is written for.
const (
	DeploymentUnit      = "systemd unit"
	DeploymentContainer = "container"
	DeploymentAppliance = "appliance"
	DeploymentHost      = "host"
)

// applianceImageFile is the file the Server appliance's image carries (the engine reads it for
// its disaster-recovery page too).
const applianceImageFile = "/etc/olivares-appliance/image"

// EngineDeployment says how this engine runs, from what its own process can see: the
// appliance's image marker or the label its policy gives the engine, a container runtime's
// marker, the invocation systemd names for a unit. Anything else is a host started by hand.
func EngineDeployment() string {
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

// HostRemedy names, for a deployment, the setting that allows what a child was refused. refusal is
// the failure of the check or of the launch, with the kernel's answer; each was measured under the
// confinement it names:
//   - the process that cannot be started in its namespaces ("fork/exec"): EPERM from the unit's
//     RestrictNamespaces or the container's seccomp profile, EACCES from a security module of the
//     host (AppArmor, where a container's profile gives no user namespace), or ENOSPC where the
//     host's limit of namespaces is reached or is 0, whatever the deployment;
//   - the /proc of the child's own, which the kernel refuses (EPERM) while the engine's own /proc is
//     partly covered, as a unit's ProtectKernel lines and a container's masked paths cover it;
//   - a mount that a security module of the host refuses (EACCES): AppArmor under Docker's default
//     profile, which refuses the first mount call, or SELinux, which may refuse a container only the
//     remount of one mount ("make the mount at").
func HostRemedy(deployment, refusal string) string {
	clone := strings.Contains(refusal, "fork/exec")
	module := strings.Contains(refusal, "permission denied")
	proc := !clone && !module && strings.Contains(refusal, "mount a /proc")
	if clone && strings.Contains(refusal, syscall.ENOSPC.Error()) {
		return "the host has no namespace left to give: read its limits with sysctl user.max_user_namespaces user.max_mnt_namespaces user.max_pid_namespaces user.max_ipc_namespaces user.max_uts_namespaces, on the container's host for a container; raise one that is 0 or used up to more than it reads now (for one that is 0: sudo sysctl -w user.max_user_namespaces=15000) and keep it in a file of /etc/sysctl.d"
	}
	switch deployment {
	case DeploymentUnit:
		switch {
		case module:
			return "a security module of this host (SELinux or AppArmor) refuses the engine the namespaces of a child or a mount in them: read the refusal (ausearch --input-logs -m avc -c olivares, or the kernel log for AppArmor) and allow the engine's domain or profile user namespaces and the proc, tmpfs and devpts mounts"
		case clone:
			return "set RestrictNamespaces=user net mnt pid ipc uts in the engine's systemd unit (the unit of this version has it; an older unit or a local override that says \"user net mnt\" refuses the PID and IPC namespaces): systemctl edit olivares, then systemctl restart olivares"
		case proc:
			return "the engine's systemd unit covers entries of /proc, and the kernel then refuses a child a /proc of its own: the unit of this version sets neither ProtectKernelTunables= nor ProtectKernelLogs=, so an older unit or a local override does; set ProtectKernelTunables=false and ProtectKernelLogs=false (systemctl edit olivares), then systemctl restart olivares"
		}
		return "the engine's systemd unit refuses a mount the view makes in the child's own namespaces: the unit needs SystemCallFilter=mount and RestrictNamespaces=user net mnt pid ipc uts; compare a local override (systemctl cat olivares) with the packaged unit, then systemctl restart olivares"
	case DeploymentContainer:
		switch {
		case clone && !module:
			return "start the container with the seccomp profile of this version, /usr/share/olivares/olivares-sessions.json in the image: docker run --rm --entrypoint cat <this image> /usr/share/olivares/olivares-sessions.json >olivares-sessions.json, then --security-opt seccomp=olivares-sessions.json with docker run, security_opt with Compose, securityContext.seccompProfile on Kubernetes (INSTALL.md shows the commands). Its clone rule allows CLONE_NEWPID and CLONE_NEWIPC, which an older copy of the file and Docker's default profile refuse"
		case module && !clone && strings.HasPrefix(refusal, "make the mount at "):
			return "a security module of the container's host (SELinux) refuses this container that mount, and its seccomp profile refuses the call that needs no such leave: start the container with --read-only (read_only: true in Compose), which mounts what the container engine puts under /etc and /run read-only by itself, without systempaths=unconfined, which leaves mounts under /sys that SELinux refuses, and mount a volume of your own that is named here read-only, or put it on the container storage's file system"
		case proc:
			return "Docker covers parts of the container's /proc, and the kernel then refuses a child a /proc of its own: start the container with --security-opt systempaths=unconfined (in Compose, add systempaths=unconfined to security_opt)"
		}
		return "a security module of the container's host refuses this container the namespaces of a session or the mounts in them. Where that host has AppArmor, load the image's profile there: docker run --rm --entrypoint cat <this image> /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor && test -s olivares-sessions.apparmor && sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions && sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions; then start the container with it: --security-opt apparmor=olivares-sessions with docker run, OLIVARES_APPARMOR_PROFILE=olivares-sessions with Compose, securityContext.appArmorProfile {type: Localhost, localhostProfile: olivares-sessions} on Kubernetes (INSTALL.md shows the commands). A container that SELinux confines is not supported for a server of two or more people in this version"
	case DeploymentAppliance:
		return "the appliance allows the view from olivares-selinux 1.0.0-46, whose policy rows PVIEW-01 to PVIEW-09 let olivares_t mount a session's /proc, /dev/shm and /dev/pts, with the unit of this version (RestrictNamespaces=user net mnt pid ipc uts, no ProtectKernelTunables= or ProtectKernelLogs=): compare rpm -q olivares-selinux, update the appliance, and read a refusal with ausearch --input-logs -m avc -c olivares"
	}
	return "allow the engine unprivileged user, mount, PID and IPC namespaces and the /proc, tmpfs and devpts mounts in them (on Ubuntu, the AppArmor profile the package installs)"
}
