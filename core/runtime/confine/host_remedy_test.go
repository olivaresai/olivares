// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"strings"
	"testing"
)

// The remedy of a refusal names the exact setting of the deployment: the unit's property, the
// container profile's file and option, the appliance's policy.
func TestTheHostRemedyNamesTheSettingOfEachDeployment(t *testing.T) {
	const (
		view      = "confine: this host does not give a child a private view of processes: "
		clone     = view + "fork/exec /usr/bin/olivares: operation not permitted"
		userns    = view + "fork/exec /usr/bin/olivares: permission denied"
		proc      = view + "exit status 126: mount a /proc of the namespace: operation not permitted"
		apparmor  = view + "exit status 126: make the mount namespace private: permission denied"
		module    = view + "exit status 126: mount a /proc of the namespace: permission denied"
		remount   = "make the mount at /etc/hosts read-only: permission denied"
		exhausted = "fork/exec /usr/bin/olivares: no space left on device"
	)
	for _, c := range []struct{ deployment, refusal, names string }{
		{DeploymentContainer, remount, "--read-only"},
		{DeploymentContainer, remount, "SELinux"},
		{DeploymentUnit, clone, "RestrictNamespaces=user net mnt pid ipc uts"},
		{DeploymentUnit, userns, "ausearch --input-logs -m avc -c olivares"},
		{DeploymentUnit, proc, "ProtectKernelTunables=false and ProtectKernelLogs=false"},
		{DeploymentContainer, clone, "olivares-sessions.json"},
		{DeploymentContainer, clone, "CLONE_NEWPID and CLONE_NEWIPC"},
		{DeploymentContainer, userns, "olivares-sessions.conf"},
		{DeploymentContainer, userns, "--security-opt apparmor=olivares-sessions"},
		{DeploymentContainer, userns, "OLIVARES_APPARMOR_PROFILE=olivares-sessions"},
		{DeploymentContainer, proc, "systempaths=unconfined"},
		{DeploymentContainer, apparmor, "olivares-sessions.conf"},
		{DeploymentContainer, module, "olivares-sessions.conf"},
		{DeploymentContainer, module, "SELinux"},
		{DeploymentContainer, exhausted, "user.max_user_namespaces"},
		{DeploymentUnit, module, "ausearch --input-logs -m avc -c olivares"},
		{DeploymentAppliance, clone, "olivares_t"},
		{DeploymentAppliance, module, "olivares-selinux 1.0.0-46"},
		{DeploymentAppliance, module, "PVIEW-01 to PVIEW-09"},
		{DeploymentAppliance, module, "ausearch --input-logs -m avc -c olivares"},
		{DeploymentHost, clone, "PID and IPC namespaces"},
	} {
		if remedy := HostRemedy(c.deployment, c.refusal); !strings.Contains(remedy, c.names) {
			t.Errorf("the remedy of a %s for %q is %q, want it to name %q", c.deployment, c.refusal, remedy, c.names)
		}
	}
}
