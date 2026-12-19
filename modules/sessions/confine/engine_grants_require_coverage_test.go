// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeRequireT struct {
	helpers int
	skipped string
	fataled string
}

func (f *fakeRequireT) Helper() { f.helpers++ }
func (f *fakeRequireT) Skipf(format string, args ...any) {
	f.skipped = fmt.Sprintf(format, args...)
}
func (f *fakeRequireT) Fatalf(format string, args ...any) {
	f.fataled = fmt.Sprintf(format, args...)
}

func TestEngineGrantsAndSessionLimitsCoverage(t *testing.T) {
	t.Parallel()
	if got := SessionLimits(); !strings.Contains(got, "nice +10") || !strings.Contains(got, "64 GiB") {
		t.Errorf("SessionLimits() = %q", got)
	}

	// System binary under /usr/bin does not add duplicate custom directory.
	readSys, dev := EngineGrants("/usr/bin/git")
	if dev != "/dev/null" {
		t.Errorf("device = %q, want /dev/null", dev)
	}
	if !slices.Contains(readSys, "/usr") || !slices.Contains(readSys, "/etc/ld.so.cache") {
		t.Errorf("EngineGrants(/usr/bin/git) missing expected base grants: %v", readSys)
	}
	if slices.Contains(readSys, "/usr/bin") {
		t.Errorf("EngineGrants(/usr/bin/git) should not add /usr/bin when /usr is already granted: %v", readSys)
	}

	// Program installed outside system dirs adds its own directory.
	customDir := t.TempDir()
	customProg := filepath.Join(customDir, "git")
	readCustom, _ := EngineGrants(customProg)
	if !slices.Contains(readCustom, customDir) {
		t.Errorf("EngineGrants(%q) missing %q in %v", customProg, customDir, readCustom)
	}

	// Nix store program collapses to /nix/store rather than the package subdir.
	readNix, _ := EngineGrants("/nix/store/abc123-git/bin/git")
	if !slices.Contains(readNix, "/nix/store") {
		t.Errorf("EngineGrants(nix) missing /nix/store in %v", readNix)
	}
	if slices.Contains(readNix, "/nix/store/abc123-git/bin") {
		t.Errorf("EngineGrants(nix) should collapse to /nix/store, got %v", readNix)
	}
}

func TestPathToolsAndHomeSecretOverlapCoverage(t *testing.T) {
	pt := PathTools{
		Dirs:    []ReadFile{{Path: "/opt/tool/bin"}, {Path: "/opt/other/bin"}},
		Refused: []string{"/home/u/.ssh (secret)", "/ (root)"},
	}
	ro := pt.ReadOnly()
	if len(ro) != 2 || ro[0] != "/opt/tool/bin" || ro[1] != "/opt/other/bin" {
		t.Errorf("ReadOnly() = %v", ro)
	}
	if !strings.Contains(pt.Reason(), "/home/u/.ssh (secret)") || !strings.Contains(pt.Reason(), "/ (root)") {
		t.Errorf("Reason() = %q", pt.Reason())
	}
	if (PathTools{}).Reason() != "" {
		t.Error("empty PathTools.Reason() should be empty")
	}

	// Non-absolute path returns false.
	if HomeSecretOverlap("relative/.ssh") {
		t.Error("HomeSecretOverlap on relative path should be false")
	}

	// Override pathToolHomes to a controlled temp home directory.
	fakeHome := t.TempDir()
	origHomes := pathToolHomes
	pathToolHomes = func() []string { return []string{fakeHome} }
	t.Cleanup(func() { pathToolHomes = origHomes })

	if !HomeSecretOverlap(filepath.Join(fakeHome, ".ssh")) {
		t.Error("exact secret dir should overlap")
	}
	if !HomeSecretOverlap(filepath.Join(fakeHome, ".ssh", "keys")) {
		t.Error("child inside secret dir should overlap")
	}
	if !HomeSecretOverlap(fakeHome) {
		t.Error("ancestor holding secret dir should overlap")
	}
	if !HomeSecretOverlap(filepath.Join(fakeHome, ".local")) {
		t.Error(".local holds .local/share/keyrings and should overlap")
	}
	if HomeSecretOverlap(filepath.Join(fakeHome, "projects", "app")) {
		t.Error("unrelated project dir under home should not overlap")
	}
	if HomeSecretOverlap(t.TempDir()) {
		t.Error("unrelated temp dir outside home should not overlap")
	}
}

func TestRequireHelpersCoverage(t *testing.T) {
	// Case 1: satisfied (no skip, no fatal).
	t.Setenv(RequireConfinementEnv, "")
	ft := &fakeRequireT{}
	requireHost(ft, State{Mode: ModeLandlock, ABI: 3}, 3)
	if ft.skipped != "" || ft.fataled != "" {
		t.Errorf("satisfied requireHost produced skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	requireView(ft, nil)
	if ft.skipped != "" || ft.fataled != "" {
		t.Errorf("satisfied requireView produced skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	RequireConfined(ft, nil)
	if ft.skipped != "" || ft.fataled != "" {
		t.Errorf("satisfied RequireConfined produced skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	// Case 2: unsatisfied without env var -> Skipf.
	ft = &fakeRequireT{}
	requireHost(ft, State{Mode: ModeNone, Reason: "no landlock"}, 0)
	if ft.skipped == "" || ft.fataled != "" {
		t.Errorf("unsatisfied requireHost without env: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	requireHost(ft, State{Mode: ModeLandlock, ABI: 1}, 3)
	if !strings.Contains(ft.skipped, "ABI 3") || ft.fataled != "" {
		t.Errorf("low ABI requireHost without env: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	requireView(ft, errors.New("no userns"))
	if ft.skipped == "" || ft.fataled != "" {
		t.Errorf("unsatisfied requireView without env: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	RequireConfined(ft, errors.New("unconfined"))
	if ft.skipped == "" || ft.fataled != "" {
		t.Errorf("unsatisfied RequireConfined without env: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	// Case 3: unsatisfied with OLIVARES_TEST_REQUIRE_CONFINEMENT=1 -> Fatalf.
	t.Setenv(RequireConfinementEnv, "1")
	ft = &fakeRequireT{}
	requireHost(ft, State{Mode: ModeNone, Reason: "no landlock"}, 3)
	if ft.fataled == "" || ft.skipped != "" {
		t.Errorf("unsatisfied requireHost with env=1: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	requireView(ft, errors.New("no userns"))
	if ft.fataled == "" || ft.skipped != "" {
		t.Errorf("unsatisfied requireView with env=1: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}

	ft = &fakeRequireT{}
	RequireConfined(ft, errors.New("unconfined"))
	if ft.fataled == "" || ft.skipped != "" {
		t.Errorf("unsatisfied RequireConfined with env=1: skip=%q fatal=%q", ft.skipped, ft.fataled)
	}
}
