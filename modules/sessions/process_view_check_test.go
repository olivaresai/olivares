// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The remedy of a refused check names the exact setting of the deployment: the unit's
// property, the container profile's file and rule, the appliance's policy.
func TestTheProcessViewRemedyNamesTheSettingOfEachDeployment(t *testing.T) {
	const clone = "confine: this host does not give a child a private view of processes: fork/exec /usr/bin/olivares: operation not permitted"
	const proc = "confine: this host does not give a child a private view of processes: exit status 126: mount a /proc of the namespace: operation not permitted"
	const apparmor = "confine: this host does not give a child a private view of processes: exit status 126: make the mount namespace private: permission denied"
	const module = "confine: this host does not give a child a private view of processes: exit status 126: mount a /proc of the namespace: permission denied"
	for _, c := range []struct{ deployment, refusal, names string }{
		{DeploymentUnit, clone, "RestrictNamespaces=user net mnt pid ipc uts"},
		{DeploymentUnit, proc, "ProtectKernelTunables=false and ProtectKernelLogs=false"},
		{DeploymentContainer, clone, "olivares-sessions.json"},
		{DeploymentContainer, clone, "CLONE_NEWPID and CLONE_NEWIPC"},
		{DeploymentContainer, proc, "systempaths=unconfined"},
		{DeploymentContainer, apparmor, "olivares-sessions.conf"},
		{DeploymentContainer, module, "olivares-sessions.conf"},
		{DeploymentContainer, module, "SELinux"},
		{DeploymentUnit, module, "ausearch --input-logs -m avc -c olivares"},
		{DeploymentAppliance, clone, "olivares_t"},
		{DeploymentAppliance, module, "olivares-selinux 1.0.0-46"},
		{DeploymentAppliance, module, "PVIEW-01 to PVIEW-09"},
		{DeploymentAppliance, module, "ausearch --input-logs -m avc -c olivares"},
		{DeploymentHost, clone, "PID and IPC namespaces"},
	} {
		if remedy := processViewRemedy(c.deployment, c.refusal); !strings.Contains(remedy, c.names) {
			t.Errorf("the remedy of a %s for %q is %q, want it to name %q", c.deployment, c.refusal, remedy, c.names)
		}
	}
}

// The engine's check is recorded in its data directory, with what it was refused and the
// remedy, for `olivares doctor` to report; a later check that finds the view replaces it.
func TestTheEnginesProcessViewCheckIsRecordedInItsDataDirectory(t *testing.T) {
	savedCheck, savedDir, savedLast := processViewUnavailable, processViewCheckDir.Load(), lastProcessViewCheck.Load()
	t.Cleanup(func() {
		processViewUnavailable = savedCheck
		processViewCheckDir.Store(savedDir)
		lastProcessViewCheck.Store(savedLast)
	})
	dir := t.TempDir()
	read := func() ProcessViewCheck {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, ProcessViewCheckFile))
		if err != nil {
			t.Fatal(err)
		}
		check, err := ReadProcessViewCheck(raw)
		if err != nil {
			t.Fatal(err)
		}
		return check
	}
	processViewUnavailable = func() error { return errors.New("fork/exec /usr/bin/olivares: operation not permitted") }
	if got := CheckProcessView(dir); got.Available || got.Remedy == "" {
		t.Fatalf("the check = %+v, want a refusal with its remedy", got)
	}
	if got := read(); got.Available || !strings.Contains(got.Refusal, "operation not permitted") || got.Remedy == "" || got.Deployment == "" || got.CheckedAt.IsZero() {
		t.Fatalf("the record = %+v, want the refusal, the deployment and the remedy", got)
	}
	processViewUnavailable = func() error { return nil }
	CheckProcessView(dir)
	if got := read(); !got.Available || got.Refusal != "" || got.Remedy != "" {
		t.Fatalf("the record after a check that found the view = %+v, want it available", got)
	}
}

// TestAContainerWithoutTheSessionProfileRecordsWhatASessionReads: in a container the view needs
// systempaths=unconfined, so Docker's masked paths are open to every process there and only the
// image's session AppArmor profile, in enforce mode, refuses them. The engine's record says so
// when that profile does not confine it, and says nothing more where it does or where the
// deployment is not a container.
func TestAContainerWithoutTheSessionProfileRecordsWhatASessionReads(t *testing.T) {
	savedCheck, savedDir, savedLast := processViewUnavailable, processViewCheckDir.Load(), lastProcessViewCheck.Load()
	savedDeployment, savedLabel := deploymentOfEngine, engineAppArmorLabel
	t.Cleanup(func() {
		processViewUnavailable = savedCheck
		processViewCheckDir.Store(savedDir)
		lastProcessViewCheck.Store(savedLast)
		deploymentOfEngine, engineAppArmorLabel = savedDeployment, savedLabel
	})
	available := func() error { return nil }
	refused := func() error {
		return errors.New("exit status 126: make the mount namespace private: permission denied")
	}
	for _, c := range []struct {
		deployment, label string
		check             func() error
		exposed           bool
	}{
		{DeploymentContainer, "unconfined", available, true},
		{DeploymentContainer, "", available, true},
		{DeploymentContainer, "olivares-sessions (complain)", available, true},
		{DeploymentContainer, "my-profile (enforce)", available, true},
		{DeploymentContainer, "olivares-sessions (enforce)", available, false},
		{DeploymentContainer, "unconfined", refused, false},
		{DeploymentUnit, "unconfined", available, false},
		{DeploymentAppliance, "system_u:system_r:olivares_t:s0", available, false},
	} {
		deployment, label := c.deployment, c.label
		deploymentOfEngine = func() string { return deployment }
		engineAppArmorLabel = func() string { return label }
		processViewUnavailable = c.check
		dir := t.TempDir()
		got := CheckProcessView(dir)
		raw, err := os.ReadFile(filepath.Join(dir, ProcessViewCheckFile))
		if err != nil {
			t.Fatal(err)
		}
		recorded, err := ReadProcessViewCheck(raw)
		if err != nil {
			t.Fatal(err)
		}
		if recorded.Exposure != got.Exposure {
			t.Errorf("%s, label %q: recorded exposure %q, the check said %q", deployment, label, recorded.Exposure, got.Exposure)
		}
		switch {
		case c.exposed && (!strings.Contains(got.Exposure, "/proc/interrupts") || !strings.Contains(got.Exposure, "/sys/firmware") || !strings.Contains(got.Exposure, "apparmor=olivares-sessions")):
			t.Errorf("%s, label %q: exposure %q, want what a session reads and the profile to select", deployment, label, got.Exposure)
		case !c.exposed && got.Exposure != "":
			t.Errorf("%s, label %q, available %v: exposure %q, want none", deployment, label, got.Available, got.Exposure)
		}
	}
}
