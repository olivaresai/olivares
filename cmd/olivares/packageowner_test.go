// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// ownedPaths makes the package manager answer that a package (dpkg's olivares) owns each of
// paths, symlinks resolved, and that no package owns any other file.
func ownedPaths(t *testing.T, paths ...string) {
	t.Helper()
	owned := map[string]bool{}
	clean := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	for _, p := range paths {
		owned[clean(p)] = true
	}
	old := packageOwnerOf
	t.Cleanup(func() { packageOwnerOf = old })
	packageOwnerOf = func(p string) pkgOwnership {
		if owned[clean(p)] {
			return pkgOwnership{Manager: "dpkg", Package: "olivares"}
		}
		return pkgOwnership{}
	}
}

// unknownOwnership makes every question about ownership go unanswered, for why.
func unknownOwnership(t *testing.T, why string) {
	t.Helper()
	old := packageOwnerOf
	t.Cleanup(func() { packageOwnerOf = old })
	packageOwnerOf = func(string) pkgOwnership { return pkgOwnership{Unknown: why} }
}

func TestPackageManagerAnswersAreRead(t *testing.T) {
	const path = "/usr/bin/olivares"
	for _, tc := range []struct {
		name     string
		owner    func(path, stdout string, exit int) (string, bool)
		stdout   string
		exit     int
		pkg      string
		notOwned bool
	}{
		{"dpkg owner", dpkgOwner, "olivares: /usr/bin/olivares\n", 0, "olivares", false},
		{"dpkg owner after a diversion line", dpkgOwner, "diversion by foo from: /usr/bin/olivares\nolivares-business: /usr/bin/olivares\n", 0, "olivares-business", false},
		{"dpkg two owners", dpkgOwner, "olivares, olivares-business: /usr/bin/olivares\n", 0, "olivares", false},
		{"dpkg nobody", dpkgOwner, "dpkg-query: no path found matching pattern /usr/bin/olivares\n", 1, "", true},
		{"dpkg another path only", dpkgOwner, "olivares: /usr/bin/olivares-helper\n", 0, "", false},
		{"dpkg failure", dpkgOwner, "dpkg-query: error: cannot open database\n", 2, "", false},
		{"rpm owner", rpmOwner, "olivares-business\n", 0, "olivares-business", false},
		{"rpm nobody", rpmOwner, "file /usr/bin/olivares is not owned by any package\n", 1, "", true},
		{"rpm failure", rpmOwner, "error: rpmdb: open failed\n", 1, "", false},
		{"apk owner", apkOwner, "/usr/bin/olivares is owned by olivares-1.0.0-r0\n", 0, "olivares", false},
		{"apk owner without a release number, as our package", apkOwner, "/usr/bin/olivares is owned by olivares-1.0.5\n", 0, "olivares", false},
		{"apk licensed owner without a release number", apkOwner, "/usr/bin/olivares is owned by olivares-business-1.0.5\n", 0, "olivares-business", false},
		{"apk licensed owner", apkOwner, "/usr/bin/olivares is owned by olivares-business-1.0.5-r2\n", 0, "olivares-business", false},
		{"apk owner without a version", apkOwner, "/usr/bin/olivares is owned by olivares\n", 0, "", false},
		{"apk nobody", apkOwner, "ERROR: /usr/bin/olivares: Could not find owner package\n", 1, "", true},
		{"pacman owner", pacmanOwner, "olivares-bin\n", 0, "olivares-bin", false},
		{"pacman nobody", pacmanOwner, "error: No package owns /usr/bin/olivares\n", 1, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg, notOwned := tc.owner(path, tc.stdout, tc.exit)
			if pkg != tc.pkg || notOwned != tc.notOwned {
				t.Fatalf("got (%q, notOwned=%v), want (%q, %v)", pkg, notOwned, tc.pkg, tc.notOwned)
			}
		})
	}
}

// fakePackageManagers stands in the programs present and what each answers.
func fakePackageManagers(t *testing.T, present map[string]func(args []string) (string, int, error), confined string) *[]string {
	t.Helper()
	oldFind, oldRun, oldConfined := findPackageManager, runPackageQuery, confinedDomain
	t.Cleanup(func() { findPackageManager, runPackageQuery, confinedDomain = oldFind, oldRun, oldConfined })
	var ran []string
	findPackageManager = func(prog string) string {
		if _, ok := present[prog]; ok {
			return "/usr/bin/" + prog
		}
		return ""
	}
	runPackageQuery = func(prog string, args []string) (string, int, error) {
		name := filepath.Base(prog)
		ran = append(ran, name)
		return present[name](args)
	}
	confinedDomain = func() string { return confined }
	return &ran
}

func TestOwnershipIsAskedOfEveryPackageManagerPresent(t *testing.T) {
	nobody := func(out string) func([]string) (string, int, error) {
		return func([]string) (string, int, error) { return out, 1, nil }
	}
	t.Run("no package manager: nobody owns it", func(t *testing.T) {
		fakePackageManagers(t, nil, "")
		if got := askPackageManagers("/usr/bin/olivares"); got.Owned() || got.Unknown != "" {
			t.Fatalf("got %+v, want not owned and known", got)
		}
	})
	t.Run("dpkg says nobody, rpm says olivares", func(t *testing.T) {
		ran := fakePackageManagers(t, map[string]func([]string) (string, int, error){
			"dpkg-query": nobody("dpkg-query: no path found matching pattern /usr/bin/olivares"),
			"rpm":        func([]string) (string, int, error) { return "olivares\n", 0, nil },
		}, "")
		got := askPackageManagers("/usr/bin/olivares")
		if got.Manager != "rpm" || got.Package != "olivares" {
			t.Fatalf("got %+v, want rpm's olivares", got)
		}
		if strings.Join(*ran, ",") != "dpkg-query,rpm" {
			t.Fatalf("asked %v, want dpkg-query then rpm", *ran)
		}
	})
	t.Run("the archive install: dpkg answers that nobody owns /usr/bin/olivares", func(t *testing.T) {
		fakePackageManagers(t, map[string]func([]string) (string, int, error){
			"dpkg-query": nobody("dpkg-query: no path found matching pattern /usr/bin/olivares"),
		}, "")
		if got := askPackageManagers("/usr/bin/olivares"); got.Owned() || got.Unknown != "" {
			t.Fatalf("got %+v, want not owned: the path is not the answer", got)
		}
	})
	t.Run("a manager that cannot answer leaves it unknown", func(t *testing.T) {
		fakePackageManagers(t, map[string]func([]string) (string, int, error){
			"rpm": func([]string) (string, int, error) { return "", -1, errors.New("no answer in 10s") },
		}, "")
		got := askPackageManagers("/usr/bin/olivares")
		if got.Owned() || !strings.Contains(got.Unknown, "rpm did not answer: no answer in 10s") {
			t.Fatalf("got %+v, want unknown naming rpm", got)
		}
	})
	t.Run("confined in olivares_t: nothing is run, the answer is unknown", func(t *testing.T) {
		ran := fakePackageManagers(t, map[string]func([]string) (string, int, error){
			"rpm": func([]string) (string, int, error) { t.Fatal("rpm was run from olivares_t"); return "", 0, nil },
		}, "olivares_t")
		got := askPackageManagers("/usr/bin/olivares")
		if got.Owned() || !strings.Contains(got.Unknown, "SELinux olivares_t, which may not run rpm") || len(*ran) != 0 {
			t.Fatalf("got %+v after running %v, want unknown and nothing run", got, *ran)
		}
	})
}

// The engine confined in olivares_t cannot ask rpm: it says so and names the command that asks,
// never a guess from the path, and offers no button.
func TestAnUnknownOwnerIsSaidNotGuessed(t *testing.T) {
	oldIn, oldAppliance, oldWSL := inContainer, isApplianceInstall, isWSLInstall
	t.Cleanup(func() { inContainer, isApplianceInstall, isWSLInstall = oldIn, oldAppliance, oldWSL })
	inContainer = func() bool { return false }
	isApplianceInstall = func() bool { return false }
	isWSLInstall = func() bool { return false }
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	const why = "this process runs confined in SELinux olivares_t, which may not run rpm"
	unknownOwnership(t, why)

	if got := installKind(); got != installUnknown {
		t.Fatalf("installKind() = %q, want %q", got, installUnknown)
	}
	step := switchStepFor(installUnknown, "/var/lib/olivares")
	if step.Command != "sudo olivares license status --data-dir /var/lib/olivares" || step.ConsoleAction ||
		!strings.Contains(step.Then, why) || strings.Contains(step.Then, "OLIVARES_UPGRADE_TOKEN") {
		t.Fatalf("step = %+v, want the license status command, the reason, no button and no token note", step)
	}

	err := refuseReplacingPackageFile("/usr/bin/olivares", &upgradeOptions{enterprise: true, edition: "engineer"}, true)
	if err == nil || exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), why) ||
		!strings.Contains(err.Error(), "pass --target /usr/bin/olivares") {
		t.Fatalf("err = %v, want a usage refusal naming the reason and --target", err)
	}
}
