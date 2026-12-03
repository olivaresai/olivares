// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"io/fs"
	"os/exec"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The command the installer prints when it stops on a host that restricts user namespaces is
// the one doctor names: the same profile, file and loading, for the same binary path. Both
// refuse a path a profile cannot name exactly.
func TestAppArmorStepIsTheInstallersCommand(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	// install.sh offers the step only for a path root alone can change: the paths are in a
	// directory that is root's alone on a standard host.
	if err := rootAlonePath("/usr/local/bin/olivares"); err != nil {
		t.Skipf("this host's /usr/local/bin is not root's alone: %v", err)
	}
	nonASCIIPath := "/usr/local/bin/olivares-josé" // language-data: non-ASCII binary path fixture
	for _, path := range []string{
		"/usr/local/bin/olivares",
		"/usr/local/bin/olivares engine",
		nonASCIIPath,
	} {
		want, err := apparmorUsernsStep(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out, err := exec.Command(sh, "../../scripts/install.sh", "--apparmor-step", path).Output()
		if err != nil {
			t.Fatalf("%s: install.sh --apparmor-step: %v", path, err)
		}
		if got := strings.TrimSuffix(string(out), "\n"); got != want {
			t.Errorf("%s:\n install.sh prints %q\n doctor names     %q", path, got, want)
		}
	}
	for _, path := range []string{
		"relative/olivares", `/usr/local/bin/o'brien`, `/usr/local/bin/"x"`, `/usr/local/bin/back\slash`,
		"/usr/local/bin/oli*", "/usr/local/bin/olivares?", "/usr/local/bin/[ab]", "/usr/local/bin/o{a,b}",
		"/usr/local/bin/x^y", "/usr/local/bin/new\nline", "/usr/local/bin/tab\tbed",
	} {
		if _, err := apparmorUsernsStep(path); err == nil {
			t.Errorf("%q: doctor names a command for a path a profile cannot name exactly", path)
		}
		if err := exec.Command(sh, "../../scripts/install.sh", "--apparmor-step", path).Run(); err == nil {
			t.Errorf("%q: install.sh prints a command for a path a profile cannot name exactly", path)
		}
	}
}

// On a host whose AppArmor restricts unprivileged user namespaces, a binary outside the .deb
// cannot keep a session away from the user manager, and doctor names the way out: the .deb,
// or, for a binary only root can change, the one root command for its path. A binary its own
// account can overwrite is never offered one.
func TestDoctorNamesTheAppArmorStepWhereUserNamespacesAreRestricted(t *testing.T) {
	const self = "/home/tester/.local/bin/olivares"
	step, err := apparmorUsernsStep(self)
	if err != nil {
		t.Fatal(err)
	}
	deps := doctorDeps{
		confinement:       func() confine.State { return confine.State{Mode: confine.ModeLandlock, ABI: 4} },
		userBusUnhideable: func() error { return errors.New("this host does not allow unprivileged user and mount namespaces") },
		executable:        func() (string, error) { return self, nil },
		rootAlone: func(path string) error {
			if strings.HasPrefix(path, "/home/") {
				return errors.New("/home/tester/.local/bin can be changed by an account other than root")
			}
			return nil
		},
		goos: "linux",
	}
	for _, c := range []struct {
		name, sysctl string
		want, not    []string
	}{
		{"restricted", "1\n", []string{"kernel.apparmor_restrict_unprivileged_userns=1", ".deb", "/usr/local/bin",
			"No AppArmor profile is offered for " + self, "can be changed by an account other than root"}, []string{step, "apparmor_parser"}},
		{"not restricted", "0\n", []string{"loginctl disable-linger"}, []string{"apparmor_parser"}},
		{"no AppArmor switch", "", []string{"loginctl disable-linger"}, []string{"apparmor_parser"}},
	} {
		deps.readFile = func(name string) ([]byte, error) {
			if name == apparmorUsernsRestriction && c.sysctl != "" {
				return []byte(c.sysctl), nil
			}
			return nil, fs.ErrNotExist
		}
		got := doctorSessionConfinement(deps, "")
		if got.Status != "fail" {
			t.Errorf("%s: status %q, want fail", c.name, got.Status)
		}
		for _, w := range c.want {
			if !strings.Contains(got.Remediation, w) {
				t.Errorf("%s: the remediation does not say %q:\n%s", c.name, w, got.Remediation)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got.Remediation, w) {
				t.Errorf("%s: the remediation says %q:\n%s", c.name, w, got.Remediation)
			}
		}
	}
	deps.readFile = func(name string) ([]byte, error) { return []byte("1\n"), nil }
	// A binary only root can change: the one root command for its path.
	const rooted = "/usr/local/bin/olivares"
	rootStep, err := apparmorUsernsStep(rooted)
	if err != nil {
		t.Fatal(err)
	}
	deps.executable = func() (string, error) { return rooted, nil }
	if got := doctorSessionConfinement(deps, ""); !strings.Contains(got.Remediation, rootStep) {
		t.Errorf("a binary only root can change: the remediation does not name its root command:\n%s", got.Remediation)
	}
	// The .deb's binary has its profile already: doctor names loading it.
	deps.executable = func() (string, error) { return debBinary, nil }
	if got := doctorSessionConfinement(deps, ""); !strings.Contains(got.Remediation, "apparmor_parser -r /etc/apparmor.d/usr.bin.olivares") {
		t.Errorf("the .deb's binary: the remediation does not name its own profile:\n%s", got.Remediation)
	}
}
