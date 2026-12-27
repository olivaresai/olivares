// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestARefusedStartNamesTheSettingOfTheEnginesDeployment: where the engine cannot give a
// confined child the private view of processes, the refusal of a start on a server of two or
// more people says what the engine was refused and names the setting of its own deployment
// that allows it, so an administrator can act on the sentence. Each case is a refusal measured
// under the confinement it names: the unit's RestrictNamespaces and the container's seccomp
// profile refuse the clone into a PID and an IPC namespace, a unit or a container that covers
// entries of its /proc makes the kernel refuse the child's own /proc, and Docker's default
// AppArmor profile refuses the first mount, or the clone itself where AppArmor governs user
// namespaces and the profile gives none. The child is never started, in any of them.
func TestARefusedStartNamesTheSettingOfTheEnginesDeployment(t *testing.T) {
	requireIsolationHost(t)
	inContainer := false
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			inContainer = true // this test's own engine is in one, whatever its environment says
		}
	}
	const (
		clone    = "fork/exec /usr/bin/olivares: operation not permitted"
		userns   = "fork/exec /usr/bin/olivares: permission denied"
		procfs   = "exit status 126: mount a /proc of the namespace: operation not permitted"
		apparmor = "exit status 126: make the mount namespace private: permission denied"
	)
	for _, c := range []struct {
		name             string
		unit             bool // a systemd unit; otherwise a container
		refused, setting string
	}{
		{"a unit that restricts the namespaces", true, clone, "RestrictNamespaces=user net mnt pid ipc uts"},
		{"a unit that covers entries of /proc", true, procfs, "ProtectKernelTunables"},
		{"a container with another seccomp profile", false, clone, "olivares-sessions.json"},
		{"a container whose AppArmor profile gives no user namespace", false, userns, "--security-opt apparmor=olivares-sessions"},
		{"a container whose /proc Docker covers", false, procfs, "--security-opt systempaths=unconfined"},
		{"a container under Docker's default AppArmor profile", false, apparmor, "--security-opt apparmor=olivares-sessions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if inContainer && c.unit {
				t.Skip("this test runs in a container, so its engine's deployment is the container")
			}
			// The engine reads its deployment from what its own process sees: systemd names a
			// unit's invocation, a container platform its service host.
			t.Setenv("INVOCATION_ID", "")
			t.Setenv("KUBERNETES_SERVICE_HOST", "")
			if c.unit {
				t.Setenv("INVOCATION_ID", "0123456789abcdef0123456789abcdef")
			} else {
				t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
			}
			saved := privateProcesses
			privateProcesses = func(*exec.Cmd) error {
				return fmt.Errorf("%w: %s", confine.ErrProcessViewUnavailable, c.refused)
			}
			t.Cleanup(func() { privateProcesses = saved })
			serverOfPeople(t, nil, 2)
			folder := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
				Program: "/bin/sh", Args: []string{"-c", ": > ran"}, Dir: folder, WaitDelay: time.Second,
				Confinement: &confine.Policy{ReadWrite: []string{folder}},
			})
			if err == nil {
				for range proc.Output() {
				}
				_, _ = proc.Wait()
			}
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "private view of processes") {
				t.Fatalf("a start without the view on a server of two people = %v, want the 502 that names it", err)
			}
			if _, statErr := os.Stat(filepath.Join(folder, "ran")); statErr == nil {
				t.Error("the child ran without the private view of processes")
			}
			what := c.refused[strings.LastIndex(c.refused, ": ")+2:]
			if !strings.Contains(re.msg, what) || !strings.Contains(re.msg, c.setting) {
				t.Errorf("the refusal %q, want what the engine was refused (%s) and the setting of its deployment (%s)", re.msg, what, c.setting)
			}
		})
	}
}

// TestARefusedFolderMountNamesTheSettingOfTheContainer: from the second person on, a server that
// cannot hide one person's folder from another's programs starts no terminal and no other child
// that must be confined. The refusal says what the host refused and names the option of the
// container that allows it: a person whose terminal stopped when another was added had no way out.
func TestARefusedFolderMountNamesTheSettingOfTheContainer(t *testing.T) {
	requireLandlockOrSkip(t)
	savedWrap, savedDeployment := wrapMounts, deploymentOfEngine
	t.Cleanup(func() { wrapMounts, deploymentOfEngine = savedWrap, savedDeployment })
	deploymentOfEngine = func() string { return DeploymentContainer }
	serverOfPeople(t, nil, 2)
	for _, c := range []struct{ name, refused, option string }{
		{"Docker's default AppArmor profile", "exit status 126: make the mount namespace private: permission denied", "--security-opt apparmor=olivares-sessions"},
		{"an AppArmor profile that gives no user namespace", "fork/exec /proc/self/exe: permission denied", "--security-opt apparmor=olivares-sessions"},
		{"another seccomp profile", "fork/exec /proc/self/exe: operation not permitted", "--security-opt seccomp=olivares-sessions.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wrapMounts = func(cmd *exec.Cmd, m confine.Mounts) error {
				if len(m.Isolate) > 0 {
					return fmt.Errorf("%w: %s", confine.ErrMountsUnavailable, c.refused)
				}
				return savedWrap(cmd, m)
			}
			people := t.TempDir()
			folder := filepath.Join(people, "ana")
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			_, _, _, _, err := (&procRunner{}).command(t.Context(), &LaunchSpec{
				Program: "/bin/true", Dir: folder, Confinement: &confine.Policy{ReadWrite: []string{folder}}, ConfinementRequired: true,
				ConfinementMounts: confine.Mounts{Isolate: []confine.DirIsolate{{Root: people, Keep: folder}}},
			})
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "isolate personal folders") {
				t.Fatalf("the child of a server of two people = %v, want the 502 that names the folders", err)
			}
			if !strings.Contains(re.msg, c.refused) || !strings.Contains(re.msg, c.option) {
				t.Errorf("the refusal %q, want what the host refused (%s) and the container's option (%s)", re.msg, c.refused, c.option)
			}
		})
	}
}
