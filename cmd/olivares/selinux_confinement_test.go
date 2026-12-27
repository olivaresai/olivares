// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions"
)

// selinuxHost is a fake host: the files it has, by path, and the policy packages present.
type selinuxHost struct {
	files    map[string]string
	packages map[string]bool
}

func (h selinuxHost) readFile(path string) ([]byte, error) {
	if body, ok := h.files[path]; ok {
		return []byte(body), nil
	}
	return nil, fs.ErrNotExist
}

func (h selinuxHost) stat(path string) (fs.FileInfo, error) {
	if h.packages[path] {
		return nil, nil
	}
	return nil, fs.ErrNotExist
}

const (
	cilPackage = "/usr/share/selinux/packages/targeted/olivares.cil.bz2"
	ppPackage  = "/usr/share/selinux/packages/targeted/olivares.pp.bz2"
)

// The engine is unconfined only where SELinux enforces, the policy package is installed, and the engine's own context is
// another type than olivares_t: Fedora 43 with the 1.0.0 package ran it in unconfined_service_t on an enforcing host.
func TestProbeSELinuxSelfNamesAnEngineSELinuxShouldConfine(t *testing.T) {
	t.Parallel()
	const unconfined = "system_u:system_r:unconfined_service_t:s0"
	const confined = "system_u:system_r:olivares_t:s0"
	for _, tc := range []struct {
		name    string
		host    selinuxHost
		want    selinuxSelf
		comment string
	}{
		{"SELinux off", selinuxHost{files: map[string]string{}}, selinuxSelf{}, "no /sys/fs/selinux"},
		{"permissive", selinuxHost{files: map[string]string{selinuxEnforcePath: "0", "/proc/self/attr/current": unconfined + "\x00"}, packages: map[string]bool{cilPackage: true}},
			selinuxSelf{Context: unconfined}, "permissive confines nothing"},
		{"enforcing, no policy package", selinuxHost{files: map[string]string{selinuxEnforcePath: "1", "/proc/self/attr/current": unconfined}},
			selinuxSelf{Context: unconfined}, "an archive install never had the policy"},
		{"enforcing, CIL package, unconfined", selinuxHost{files: map[string]string{selinuxEnforcePath: "1\n", "/proc/self/attr/current": unconfined + "\x00"}, packages: map[string]bool{cilPackage: true}},
			selinuxSelf{Context: unconfined, Unconfined: true}, "the refused module"},
		{"enforcing, 1.0.0's package, unconfined", selinuxHost{files: map[string]string{selinuxEnforcePath: "1", "/proc/self/attr/current": unconfined}, packages: map[string]bool{ppPackage: true}},
			selinuxSelf{Context: unconfined, Unconfined: true}, "Fedora 43 with 1.0.0"},
		{"enforcing, confined", selinuxHost{files: map[string]string{selinuxEnforcePath: "1", "/proc/self/attr/current": confined + "\x00"}, packages: map[string]bool{cilPackage: true}},
			selinuxSelf{Context: confined}, "the policy works"},
	} {
		if got := probeSELinuxSelf(tc.host.readFile, tc.host.stat); got != tc.want {
			t.Errorf("%s (%s): probeSELinuxSelf = %+v, want %+v", tc.name, tc.comment, got, tc.want)
		}
	}
}

// Doctor fails an engine that SELinux should confine and does not, from the engine's own record, and names the step.
func TestDoctorFailsAnEngineOutsideItsSELinuxDomain(t *testing.T) {
	o, deps := doctorFixture(t)
	host := selinuxHost{files: map[string]string{selinuxEnforcePath: "1"}, packages: map[string]bool{cilPackage: true}}
	realRead := deps.readFile
	deps.readFile = func(path string) ([]byte, error) {
		if body, err := host.readFile(path); err == nil {
			return body, nil
		}
		if path == selinuxEnforcePath {
			return nil, fs.ErrNotExist
		}
		return realRead(path)
	}
	realStat := deps.stat
	deps.stat = func(path string) (fs.FileInfo, error) {
		if strings.HasPrefix(path, "/usr/share/selinux/") {
			return host.stat(path)
		}
		return realStat(path)
	}
	record := func(context string, unconfined bool) {
		t.Helper()
		state := consoleState{Version: consoleStateVersion, SELinux: context, SELinuxUnconfined: unconfined}
		if err := writeConsoleState(o.dataDir, state); err != nil {
			t.Fatal(err)
		}
	}
	run := func() (doctorCheck, int) {
		t.Helper()
		report, code, err := runDoctor(t.Context(), o, deps)
		if err != nil {
			t.Fatal(err)
		}
		return doctorCheckByName(report, "selinux-confinement"), code
	}

	record("system_u:system_r:unconfined_service_t:s0", true)
	check, code := run()
	if check.Status != "fail" || code != exitcode.Err || !strings.Contains(check.Detail, "unconfined_service_t") ||
		!strings.Contains(check.Remediation, "sudo dnf reinstall olivares-selinux") || !strings.Contains(check.Remediation, "sudo systemctl restart olivares") {
		t.Fatalf("selinux-confinement for an unconfined engine = %+v (exit %d), want a failure that names the step", check, code)
	}

	record("system_u:system_r:olivares_t:s0", false)
	if check, _ := run(); check.Status != "pass" || !strings.Contains(check.Detail, "olivares_t") {
		t.Fatalf("selinux-confinement for a confined engine = %+v, want pass", check)
	}

	record("", false)
	if check, _ := run(); check.Status != "unknown" || !strings.Contains(check.Remediation, "restart the engine") {
		t.Fatalf("selinux-confinement for a record without a context = %+v, want unknown with a restart", check)
	}

	delete(host.files, selinuxEnforcePath)
	if check, _ := run(); check.Status != "not_applicable" {
		t.Fatalf("selinux-confinement where SELinux is off = %+v, want not_applicable", check)
	}
	host.files[selinuxEnforcePath] = "1"
	delete(host.packages, cilPackage)
	if check, _ := run(); check.Status != "not_applicable" || !strings.Contains(check.Detail, "olivares-selinux") {
		t.Fatalf("selinux-confinement without the policy package = %+v, want not_applicable", check)
	}
}

// first-boot, the first command a package install names, repeats the engine's block when the engine was unconfined.
func TestFirstBootSaysWhenSELinuxDoesNotConfineTheEngine(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, true)
	state, err := readConsoleState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.SELinux, state.SELinuxUnconfined = "system_u:system_r:unconfined_service_t:s0", true
	if err := writeConsoleState(dir, state); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	report := out.String()
	for _, want := range []string{"=== SELINUX CONFINEMENT ABSENT ===", "unconfined_service_t:s0, not in olivares_t", "sudo dnf reinstall olivares-selinux"} {
		if !strings.Contains(report, want) {
			t.Errorf("first-boot does not say %q:\n%s", want, report)
		}
	}

	state.SELinux, state.SELinuxUnconfined = "system_u:system_r:olivares_t:s0", false
	if err := writeConsoleState(dir, state); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	if strings.Contains(out.String(), "SELINUX CONFINEMENT ABSENT") {
		t.Errorf("first-boot named an absent confinement for a confined engine:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, consoleStateFile)); errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the record is gone")
	}
}

// The advice says what the engine does while it runs outside olivares_t (it starts no session), and gives each
// package manager the documented route: openSUSE installs the verified local file, which no repository serves.
func TestTheUnconfinedAdviceSaysSessionsAreRefusedAndHowToReinstall(t *testing.T) {
	t.Parallel()
	advice := selinuxUnconfinedAdvice("system_u:system_r:unconfined_service_t:s0")
	for _, want := range []string{
		"starts no session until it runs in olivares_t",
		"sudo dnf reinstall olivares-selinux",
		"sudo zypper install -f --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm",
		"sudo systemctl restart olivares",
	} {
		if !strings.Contains(advice, want) {
			t.Errorf("the advice does not say %q:\n%s", want, advice)
		}
	}
	for _, stale := range []string{"zypper install -f olivares-selinux", "each session keeps its Landlock confinement"} {
		if strings.Contains(advice, stale) {
			t.Errorf("the advice still says %q:\n%s", stale, advice)
		}
	}
	if selinuxPolicyPackages[0] != cilPackage || selinuxPolicyPackages[1] != ppPackage {
		t.Errorf("the policy packages the engine looks for = %v", selinuxPolicyPackages)
	}
}

// An update can leave the previous policy package under this engine (rpm -U --nodeps, a tarball over a package
// install, a repository that pins the policy package): the engine then starts no session, and doctor fails, naming the
// release found (rpm's, where the package records none), the one this engine needs and the command.
func TestDoctorNamesAnOlderSELinuxPolicyPackage(t *testing.T) {
	host := selinuxHost{files: map[string]string{selinuxEnforcePath: "1"}, packages: map[string]bool{cilPackage: true}}
	var asked []string
	deps := doctorDeps{readFile: host.readFile, stat: host.stat,
		runOutput: func(_ context.Context, name string, args ...string) (int, []byte, error) {
			asked = append(asked, name+" "+strings.Join(args, " "))
			return 0, []byte("1.0.0-52.el10"), nil
		}}
	check := func(want, says string) {
		t.Helper()
		c := doctorSELinuxPolicy(t.Context(), deps)
		if c.Name != "selinux-policy" || c.Status != want || !strings.Contains(c.Detail, says) {
			t.Fatalf("selinux-policy = %+v, want %s saying %q", c, want, says)
		}
	}

	check("fail", "olivares-selinux 1.0.0-52.el10 and this engine needs olivares-selinux "+coreconfine.SELinuxPolicyFloor)
	if len(asked) != 1 || asked[0] != "rpm -q --qf %{VERSION}-%{RELEASE} olivares-selinux" {
		t.Fatalf("doctor asked %q, want rpm's release of olivares-selinux", asked)
	}
	check("fail", "sudo dnf upgrade olivares-selinux")

	host.files[coreconfine.SELinuxPolicyReleaseFile] = "1.0.0-56.el10\n"
	check("fail", "olivares-selinux 1.0.0-56.el10 and this engine needs")
	host.files[coreconfine.SELinuxPolicyReleaseFile] = coreconfine.SELinuxPolicyFloor + ".el10\n"
	check("pass", "olivares-selinux "+coreconfine.SELinuxPolicyFloor+".el10 is installed")

	delete(host.packages, cilPackage)
	check("not_applicable", "not installed")
	host.packages[cilPackage] = true
	host.files[selinuxEnforcePath] = "0"
	check("not_applicable", "permissive")
}

// A provider profile's HOME an administrator named with mkdir keeps its path's SELinux type, and SELinux refuses every
// session on it (measured on AlmaLinux 10.2 enforcing: /srv/named-oc, var_t, 503). olivares doctor names each such HOME
// and the command that labels it, where SELinux enforces the product's policy.
func TestDoctorNamesANamedHomeSELinuxRefuses(t *testing.T) {
	host := selinuxHost{files: map[string]string{selinuxEnforcePath: "1"}, packages: map[string]bool{cilPackage: true}}
	deps := doctorDeps{readFile: host.readFile, stat: host.stat}
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, coreStoreFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var homes []sessions.NamedHomeLabel
	old := doctorNamedHomes
	doctorNamedHomes = func(context.Context, string) ([]sessions.NamedHomeLabel, error) { return homes, nil }
	t.Cleanup(func() { doctorNamedHomes = old })

	if c := doctorSELinuxNamedHomes(t.Context(), deps, dataDir); c.Status != "pass" {
		t.Fatalf("selinux-named-homes with none = %+v, want pass", c)
	}
	homes = []sessions.NamedHomeLabel{{Profile: "ppf_a", Home: "/srv/named-oc", Type: "var_t", Command: sessions.SharedHomeLabelCommand("/srv/named-oc")},
		{Profile: "ppf_b", Home: "/srv/named-own", Type: "var_t", Command: sessions.HomeLabelCommand("/srv/named-own")}}
	c := doctorSELinuxNamedHomes(t.Context(), deps, dataDir)
	if c.Status != "fail" || !strings.Contains(c.Detail, "/srv/named-oc has the SELinux type var_t") ||
		!strings.Contains(c.Remediation, `sudo semanage fcontext -a -e /var/lib/olivares/named-homes '/srv/named-oc' && sudo restorecon -RF '/srv/named-oc'`) ||
		!strings.Contains(c.Remediation, `sudo semanage fcontext -a -t olivares_tool_home_t '/srv/named-own(/.*)?' && sudo restorecon -RF '/srv/named-own'`) {
		t.Fatalf("selinux-named-homes = %+v, want a failure naming the HOME, its type and the command", c)
	}
	// The HOME of another service, or a person's own home directory, is named and gets no command.
	homes = []sessions.NamedHomeLabel{{Profile: "ppf_c", Home: "/home/ana", Type: "user_home_dir_t", Taken: true}}
	if c := doctorSELinuxNamedHomes(t.Context(), deps, dataDir); c.Status != "fail" || strings.Contains(c.Remediation, "sudo") ||
		!strings.Contains(c.Remediation, "the SELinux type of /home/ana belongs to another service or to the system") {
		t.Fatalf("selinux-named-homes of a person's home directory = %+v, want no command", c)
	}
	host.files[selinuxEnforcePath] = "0"
	if c := doctorSELinuxNamedHomes(t.Context(), deps, dataDir); c.Status != "not_applicable" {
		t.Fatalf("selinux-named-homes where SELinux is permissive = %+v, want not_applicable", c)
	}
}
