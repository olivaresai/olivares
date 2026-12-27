// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// personsTree makes <root>/.persons/<tenant>/<user>/profile-homes/<profile>/.claude and returns
// the persons directory, the profile home and its configuration home.
func personsTree(t *testing.T) (persons, home, config string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	persons = filepath.Join(root, ".persons")
	home = filepath.Join(persons, "t1", "u1", "profile-homes", "ppf_1")
	config = filepath.Join(home, ".claude")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	return persons, home, config
}

// selinuxStandIn makes the engine look confined under an enforcing policy whose answers are
// deny for the directories refused.
func selinuxStandIn(t *testing.T, refused func(path string, through bool) error) {
	t.Helper()
	dir := t.TempDir()
	enforce, attr := filepath.Join(dir, "enforce"), filepath.Join(dir, "current")
	if err := os.WriteFile(enforce, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attr, []byte("system_u:system_r:olivares_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldEnforce, oldAttr, oldAccess := selinuxEnforceFile, selinuxCurrentAttrFile, toolHomeAccess
	selinuxEnforceFile, selinuxCurrentAttrFile = enforce, attr
	toolHomeAccess = func(domain, path string, through bool) error {
		if domain != toolSELinuxDomain {
			t.Errorf("asked for domain %q, want %q", domain, toolSELinuxDomain)
		}
		return refused(path, through)
	}
	t.Cleanup(func() { selinuxEnforceFile, selinuxCurrentAttrFile, toolHomeAccess = oldEnforce, oldAttr, oldAccess })
}

// A launch whose tool the policy keeps out of its configuration home is refused before it starts,
// naming the directory; the same launch with the persons tree covered (the tool passes the
// covering filesystem, not the tree) goes on.
func TestALaunchWhoseToolCannotReachItsHomeIsRefusedAtStart(t *testing.T) {
	persons, home, config := personsTree(t)
	snap := &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: home, ConfigHome: config}
	selinuxStandIn(t, func(path string, through bool) error {
		if path == persons {
			return errors.New("olivares_tool_t may not search it (type olivares_person_dir_t)")
		}
		return nil
	})
	spec := LaunchSpec{Confinement: &confine.Policy{}}
	err := toolHomeLaunchRefusal(spec, snap)
	var refused *runErr
	if !errors.As(err, &refused) || refused.status != http.StatusServiceUnavailable ||
		!strings.Contains(refused.msg, "Claude Code could not reach its configuration home "+config) || !strings.Contains(refused.msg, persons) {
		t.Fatalf("refusal = %v, want 503 naming %s and %s", err, config, persons)
	}

	spec.ConfinementMounts.Isolate = []confine.DirIsolate{{Root: persons, Keep: home}}
	if err := toolHomeLaunchRefusal(spec, snap); err != nil {
		t.Fatalf("with the persons tree covered: %v", err)
	}
}

// The home itself must be usable, not only passed through.
func TestALaunchWhoseToolHomeIsNotWritableIsRefused(t *testing.T) {
	persons, home, config := personsTree(t)
	snap := &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: home, ConfigHome: config}
	selinuxStandIn(t, func(path string, through bool) error {
		if path == config && !through {
			return errors.New("olivares_tool_t may not write, add_name it (type olivares_person_dir_t)")
		}
		return nil
	})
	spec := LaunchSpec{Confinement: &confine.Policy{}, ConfinementMounts: confine.Mounts{Isolate: []confine.DirIsolate{{Root: persons, Keep: home}}}}
	if err := toolHomeLaunchRefusal(spec, snap); err == nil || !strings.Contains(err.Error(), "may not write") {
		t.Fatalf("refusal = %v, want the home's own refusal", err)
	}
}

// Off an enforcing host, in a container and on a remote node the check does not ask.
func TestToolHomeCheckAsksOnlyForANativeLaunchUnderEnforcingSELinux(t *testing.T) {
	_, home, config := personsTree(t)
	snap := &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: home, ConfigHome: config}
	selinuxStandIn(t, func(string, bool) error { return errors.New("refused") })
	for name, spec := range map[string]LaunchSpec{
		"container":      {Confinement: &confine.Policy{}, Isolation: IsolationContainer},
		"remote node":    {Confinement: &confine.Policy{}, RunOn: "node-1"},
		"no confinement": {},
	} {
		if err := toolHomeLaunchRefusal(spec, snap); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := os.WriteFile(selinuxEnforceFile, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := toolHomeLaunchRefusal(LaunchSpec{Confinement: &confine.Policy{}}, snap); err != nil {
		t.Errorf("permissive: %v", err)
	}
}

// A person's terminal is checked the same way, in the terminal's own domain, on its HOME; the
// refusal gives the command that brings the labels back on the directory that keeps it out.
func TestATerminalWhoseShellCannotReachItsHomeIsRefused(t *testing.T) {
	persons, home, _ := personsTree(t)
	selinuxStandIn(t, func(string, bool) error { return nil })
	var asked []string
	toolHomeAccess = func(domain, path string, through bool) error {
		asked = append(asked, domain)
		if path == persons {
			return errors.New("olivares_terminal_t may not search it (type olivares_person_dir_t)")
		}
		return nil
	}
	spec := LaunchSpec{Confinement: &confine.Policy{}, ConfinementExecDomain: confine.TerminalDomain}
	err := terminalHomeLaunchRefusal(spec, home)
	var refused *runErr
	if !errors.As(err, &refused) || refused.status != http.StatusServiceUnavailable ||
		!strings.Contains(refused.msg, "the terminal was not started") || !strings.Contains(refused.msg, "restorecon -RF "+persons) {
		t.Fatalf("refusal = %v, want 503 with restorecon -RF %s", err, persons)
	}
	if len(asked) == 0 || asked[0] != confine.TerminalDomain {
		t.Fatalf("asked for domains %q, want %s", asked, confine.TerminalDomain)
	}
	if err := terminalHomeLaunchRefusal(LaunchSpec{Confinement: &confine.Policy{}}, home); err != nil {
		t.Fatalf("a shell in no named domain: %v", err)
	}
}

// toolHomeCheckLog captures the server log at warning level, forgets every reason it gave and
// the last record, records in a data directory of its own, and returns the log and that directory.
func toolHomeCheckLog(t *testing.T) (*bytes.Buffer, string) {
	t.Helper()
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))
	data := t.TempDir()
	reset := func() {
		toolHomeCheckMu.Lock()
		toolHomeCheckDir, lastToolHomeCheck, toolHomeCheckLogged = "", nil, map[string]bool{}
		toolHomeCheckMu.Unlock()
	}
	reset()
	toolHomeCheckMu.Lock()
	toolHomeCheckDir = data
	toolHomeCheckMu.Unlock()
	t.Cleanup(func() { slog.SetDefault(previous); reset() })
	return &logged, data
}

// A CHECK THAT CANNOT LOOK NEVER REFUSES A LAUNCH.
//
// The start check is a diagnostic: SELinux itself refuses what its policy refuses. Wherever the
// check cannot ask the loaded policy, the session and the terminal start, the server log says once
// (at warning level) why the check did not look and the step that makes it look, and the record
// olivares doctor reads says the same. After `dnf upgrade olivares`, the policy package can stay at
// 1.0.1, which does not let the engine ask: every native session and terminal was refused with 503.
func TestALaunchGoesOnWhenTheStartCheckCannotLook(t *testing.T) {
	denied := &fs.PathError{Op: "open", Path: "/sys/fs/selinux/access", Err: syscall.EACCES}
	for _, c := range []struct {
		name string
		// host makes the host of the case once selinuxStandIn made an enforcing one with the
		// engine in its domain.
		host           func(t *testing.T, dir string)
		reason, remedy string
	}{
		{"the engine may not ask the question (a policy package older than the server)", func(t *testing.T, _ string) {
			toolHomeAccess = func(string, string, bool) error { return fmt.Errorf("%w: %v", errSELinuxCannotLook, denied) }
		}, "open /sys/fs/selinux/access: permission denied", "sudo dnf upgrade olivares-selinux"},
		{"the kernel's interface is absent", func(t *testing.T, _ string) {
			toolHomeAccess = func(string, string, bool) error {
				return fmt.Errorf("%w: open /sys/fs/selinux/class/dir/index: no such file or directory", errSELinuxCannotLook)
			}
		}, "class/dir/index: no such file or directory", "sudo dnf upgrade olivares-selinux"},
		{"a directory's label cannot be read", func(t *testing.T, _ string) {
			toolHomeAccess = func(string, string, bool) error {
				return fmt.Errorf("%w: /x: permission denied", errSELinuxLabelUnread)
			}
		}, "label could not be read", "restorecon -RF"},
		{"SELinux is permissive", func(t *testing.T, _ string) {
			if err := os.WriteFile(selinuxEnforceFile, []byte("0"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "SELinux is permissive on this host", "sudo setenforce 1"},
		{"SELinux is disabled on a host with the policy package", func(t *testing.T, dir string) {
			selinuxEnforceFile = filepath.Join(dir, "no-selinuxfs", "enforce")
			pkg := filepath.Join(dir, "olivares.cil")
			if err := os.WriteFile(pkg, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			selinuxPolicyPackages = []string{pkg}
		}, "SELinux is disabled on this host", "SELINUX=enforcing in /etc/selinux/config"},
		{"the engine runs in a container", func(t *testing.T, _ string) {
			if err := os.WriteFile(selinuxCurrentAttrFile, []byte("system_u:system_r:container_t:s0\x00"), 0o600); err != nil {
				t.Fatal(err)
			}
			deploymentOfEngine = func() string { return DeploymentContainer }
		}, "the engine runs in a container", "nothing to repair for a container"},
		{"the engine runs outside its domain on a host with the policy package", func(t *testing.T, dir string) {
			if err := os.WriteFile(selinuxCurrentAttrFile, []byte("system_u:system_r:unconfined_service_t:s0\x00"), 0o600); err != nil {
				t.Fatal(err)
			}
			pkg := filepath.Join(dir, "olivares.cil")
			if err := os.WriteFile(pkg, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			selinuxPolicyPackages = []string{pkg}
		}, "the engine runs outside its SELinux domain olivares_t", "sudo olivares doctor"},
		{"SELinux enforces without the policy package", func(t *testing.T, _ string) {
			if err := os.WriteFile(selinuxCurrentAttrFile, []byte("system_u:system_r:unconfined_service_t:s0\x00"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "the policy package olivares-selinux is not installed", "sudo dnf install olivares-selinux"},
	} {
		t.Run(c.name, func(t *testing.T) {
			persons, home, config := personsTree(t)
			selinuxStandIn(t, func(string, bool) error { return nil })
			oldPackages, oldDeployment := selinuxPolicyPackages, deploymentOfEngine
			selinuxPolicyPackages, deploymentOfEngine = []string{filepath.Join(t.TempDir(), "none")}, func() string { return DeploymentUnit }
			t.Cleanup(func() { selinuxPolicyPackages, deploymentOfEngine = oldPackages, oldDeployment })
			logged, data := toolHomeCheckLog(t)
			c.host(t, t.TempDir())

			snap := &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: home, ConfigHome: config}
			spec := LaunchSpec{Confinement: &confine.Policy{}, ConfinementMounts: confine.Mounts{Isolate: []confine.DirIsolate{{Root: persons, Keep: home}}}}
			for i := 0; i < 2; i++ {
				if err := toolHomeLaunchRefusal(spec, snap); err != nil {
					t.Fatalf("launch %d was refused although the check could not look: %v", i+1, err)
				}
				terminal := spec
				terminal.ConfinementExecDomain = confine.TerminalDomain
				if err := terminalHomeLaunchRefusal(terminal, home); err != nil {
					t.Fatalf("terminal %d was refused although the check could not look: %v", i+1, err)
				}
			}
			out := logged.String()
			if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, c.reason) || !strings.Contains(out, c.remedy) {
				t.Fatalf("server log = %q, want one warning naming %q and %q", out, c.reason, c.remedy)
			}
			raw, err := os.ReadFile(filepath.Join(data, ToolHomeCheckFile))
			if err != nil {
				t.Fatalf("the record doctor reads: %v", err)
			}
			got, err := ReadToolHomeCheck(raw)
			if err != nil || got.State != ToolHomeCheckCannotLook || !strings.Contains(got.Reason, c.reason) || !strings.Contains(got.Remedy, c.remedy) || got.Server != engineNode() {
				t.Fatalf("record = %+v (%v), want %s naming %q and %q", got, err, ToolHomeCheckCannotLook, c.reason, c.remedy)
			}
		})
	}
}

// The engine says once when it starts whether the check can look: on a host where SELinux
// enforces and the policy answers, it asks before each launch and says nothing at warning level;
// on a host with no SELinux and no policy package there is nothing to ask and nothing to warn of.
func TestTheStartCheckSaysAtTheEnginesStartWhetherItCanLook(t *testing.T) {
	selinuxStandIn(t, func(string, bool) error { return nil })
	oldPackages := selinuxPolicyPackages
	selinuxPolicyPackages = []string{filepath.Join(t.TempDir(), "none")}
	t.Cleanup(func() { selinuxPolicyPackages = oldPackages })

	logged, data := toolHomeCheckLog(t)
	if c := CheckToolHomeLookout(data); c.State != ToolHomeCheckAsks {
		t.Fatalf("enforcing, the policy answers: %+v, want %s", c, ToolHomeCheckAsks)
	}
	toolHomeAccess = func(string, string, bool) error { return fmt.Errorf("%w: permission denied", errSELinuxCannotLook) }
	if c := CheckToolHomeLookout(data); c.State != ToolHomeCheckCannotLook || !strings.Contains(c.Remedy, "dnf upgrade olivares-selinux") {
		t.Fatalf("enforcing, the policy cannot be asked: %+v", c)
	}
	if strings.Count(logged.String(), "level=WARN") != 1 {
		t.Fatalf("server log = %q, want one warning", logged.String())
	}

	selinuxEnforceFile = filepath.Join(t.TempDir(), "enforce")
	logged.Reset()
	if c := CheckToolHomeLookout(data); c.State != ToolHomeCheckNotApplicable {
		t.Fatalf("no SELinux and no policy package: %+v, want %s", c, ToolHomeCheckNotApplicable)
	}
	if logged.Len() != 0 {
		t.Fatalf("a host without SELinux logged %q", logged.String())
	}
}
