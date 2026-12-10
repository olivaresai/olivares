// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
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
