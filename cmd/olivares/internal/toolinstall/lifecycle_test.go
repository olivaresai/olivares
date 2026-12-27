// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
)

func TestRemoveReleaseRequiresAdmissionAndKeepsOtherVersions(t *testing.T) {
	f := newFixture(t)
	f.publish(fxVersion)
	r, _, err := f.install(fxVersion)
	if err != nil {
		t.Fatal(err)
	}
	f.publish(fxVersion2)
	other, _, err := f.install(fxVersion2)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := f.engine.InstalledVersion(t.Context(), f.root, "claude", fxVersion)
	if err != nil || selected.Executable != r.Destination.Executable || selected.SHA256 != r.Artifact.SHA256 {
		t.Fatalf("exact release = %+v %v", selected, err)
	}
	if _, err := f.engine.InstalledVersion(t.Context(), f.root, "claude", "latest"); err == nil {
		t.Fatal("channel admitted as a pin")
	}
	blocked := errors.New("tool_in_use: session running")
	_, err = f.engine.Remove(context.Background(), f.root, "claude", fxVersion, func(in Installed) (func(), error) {
		if in.SHA256 != r.Artifact.SHA256 {
			t.Fatal("removal did not identify verified bytes")
		}
		return nil, blocked
	})
	if !errors.Is(err, blocked) {
		t.Fatalf("in-use refusal = %v", err)
	}
	if _, err := os.Stat(r.Destination.Executable); err != nil {
		t.Fatal("refusal removed the binary", err)
	}
	released := false
	got, err := f.engine.Remove(context.Background(), f.root, "claude", fxVersion, func(in Installed) (func(), error) {
		return func() { released = true }, nil
	})
	if err != nil || got.Version != fxVersion || !released {
		t.Fatalf("remove = %+v %v, released=%v", got, err, released)
	}
	if _, err := os.Stat(r.Destination.Executable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed binary remains: %v", err)
	}
	if _, err := os.Stat(other.Destination.Executable); err != nil {
		t.Fatal("other version removed", err)
	}
	for _, v := range []string{"", "..", "latest", fxVersion} {
		if _, err := f.engine.Remove(context.Background(), f.root, "claude", v, func(Installed) (func(), error) { return func() {}, nil }); err == nil {
			t.Fatalf("unsafe or absent version %q admitted", v)
		}
	}
}

// The last installed release comes first, whatever its number: it is the one a session starts
// that no version selection covers. Releases installed at the same moment go by their number.
func TestInstalledReleasesPutsTheLastInstalledFirst(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	f.engine.now = func() time.Time { return at }
	const sameMoment = "2.1.260"
	for _, step := range []struct {
		version string
		after   time.Duration
	}{{fxVersion2, 0}, {fxVersion, time.Hour}, {sameMoment, 0}} {
		at = at.Add(step.after)
		f.publish(step.version)
		if _, _, err := f.install(step.version); err != nil {
			t.Fatal(err)
		}
	}
	releases, err := f.engine.InstalledReleases(t.Context(), f.root, "claude")
	var order []string
	for _, in := range releases {
		order = append(order, in.Version)
	}
	if want := []string{fxVersion, sameMoment, fxVersion2}; err != nil || !slices.Equal(order, want) {
		t.Fatalf("releases = %v (%v), want %v", order, err, want)
	}
	if latest, ok, err := f.engine.LatestInstalled(t.Context(), f.root, "claude"); err != nil || !ok || latest.Version != fxVersion {
		t.Fatalf("latest = %+v %v %v, want %s", latest, ok, err, fxVersion)
	}
	if none, err := f.engine.InstalledReleases(t.Context(), f.root, "codex"); err != nil || len(none) != 0 {
		t.Fatalf("releases of a tool that is not installed = %+v (%v)", none, err)
	}
}

// Codex ships as a static musl binary on glibc Linux hosts (PlatformV2For),
// so resolving and removing an installed Codex version must accept its static
// musl receipt while still refusing an absent version with KindConflict.
func TestRemoveCodexStaticMuslReleaseOnGlibcHost(t *testing.T) {
	pinLoaders(t, true, false)
	s := newTLSMap(t)
	publishCodexPackage(t, s, codexFxVersion)
	dir := toolinstalltest.ExecCapableDir(t)
	root := filepath.Join(dir, "tools")
	c := NewCodex(CodexOptions{
		BaseURL:     s.url(),
		Client:      s.client(),
		Verifier:    HashMatchingVerifier{},
		ProbeBudget: 5 * time.Second,
		ProbeGrace:  500 * time.Millisecond,
	})
	cat, err := NewCapabilityCatalog(NewCatalog(), c)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngineWithCapabilities(cat, EngineOptions{InstallerVersion: "test"})
	plat, _, err := PlatformV2For(DriverCodex, HostPlatform())
	if err != nil {
		t.Fatal(err)
	}
	req := RequestV2{
		Driver:   DriverCodex,
		Version:  codexFxVersion,
		Platform: plat,
		DestRoot: root,
		Source:   s.url(),
	}
	rec, _, err := eng.InstallV2(t.Context(), req, nil, nil)
	if err != nil {
		t.Fatalf("install codex: %v", err)
	}
	selected, err := eng.InstalledVersion(t.Context(), root, DriverCodex, codexFxVersion)
	if err != nil {
		t.Fatalf("InstalledVersion(codex %s) = %v, want verified release", codexFxVersion, err)
	}
	if selected.Executable != rec.Destination.Executable {
		t.Fatalf("executable = %q, want %q", selected.Executable, rec.Destination.Executable)
	}
	released := false
	removed, err := eng.Remove(t.Context(), root, DriverCodex, codexFxVersion, func(Installed) (func(), error) {
		return func() { released = true }, nil
	})
	if err != nil || removed.Version != codexFxVersion || !released {
		t.Fatalf("Remove(codex %s) = %+v %v (released=%v)", codexFxVersion, removed, err, released)
	}
	if _, err := os.Stat(rec.Destination.Executable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed codex binary remains: %v", err)
	}
	// An absent version must still return the same KindConflict refusal.
	if _, err := eng.Remove(t.Context(), root, DriverCodex, "9.9.9", func(Installed) (func(), error) {
		return func() {}, nil
	}); KindOf(err) != KindConflict {
		t.Fatalf("Remove(absent codex) = %v (kind=%v), want KindConflict", err, KindOf(err))
	}
}

// Dynamic builds (OpenCode, Claude Code) must refuse receipts built for a
// different libc than the host: musl receipts on a glibc host and glibc
// receipts on a musl host both fail InstalledVersion and Remove with
// KindConflict, while matching hosts resolve cleanly.
func TestInstalledVersionRefusesMismatchedHostLibc(t *testing.T) {
	cases := []struct {
		name             string
		installGlibc     bool
		installMusl      bool
		receiptLibc      string
		mismatchGlibc    bool
		mismatchMusl     bool
		mismatchHostDesc string
	}{
		{"musl receipt on glibc host", false, true, "musl", true, false, "glibc"},
		{"glibc receipt on musl host", true, false, "glibc", false, true, "musl"},
	}

	for _, tc := range cases {
		t.Run("opencode/"+tc.name, func(t *testing.T) {
			pinLoaders(t, tc.installGlibc, tc.installMusl)
			eng, req, _ := archiveEngine(t, DriverOpenCode, archiveFixture(t, DriverOpenCode, nil), false)
			plat, _, err := PlatformV2For(DriverOpenCode, HostPlatform())
			if err != nil {
				t.Fatalf("PlatformV2For(opencode): %v", err)
			}
			if plat.Libc != tc.receiptLibc {
				t.Fatalf("PlatformV2For libc = %q, want %q", plat.Libc, tc.receiptLibc)
			}
			req.Platform = plat
			req.DestRoot = filepath.Join(toolinstalltest.ExecCapableDir(t), "tools")
			rec, _, err := eng.InstallV2(t.Context(), req, nil, nil)
			if err != nil {
				t.Fatalf("InstallV2(opencode %s): %v", tc.receiptLibc, err)
			}
			if _, err := eng.InstalledVersion(t.Context(), req.DestRoot, DriverOpenCode, rec.Version); err != nil {
				t.Fatalf("InstalledVersion on matching %s host = %v, want nil", tc.receiptLibc, err)
			}

			pinLoaders(t, tc.mismatchGlibc, tc.mismatchMusl)
			if got, err := eng.InstalledVersion(t.Context(), req.DestRoot, DriverOpenCode, rec.Version); KindOf(err) != KindConflict {
				t.Fatalf("InstalledVersion(opencode %s on %s host) = %+v, err=%v (kind=%v), want KindConflict",
					tc.receiptLibc, tc.mismatchHostDesc, got, err, KindOf(err))
			}
			if got, err := eng.Remove(t.Context(), req.DestRoot, DriverOpenCode, rec.Version, func(Installed) (func(), error) {
				t.Fatal("Remove admitted a mismatched-libc opencode receipt")
				return func() {}, nil
			}); KindOf(err) != KindConflict {
				t.Fatalf("Remove(opencode %s on %s host) = %+v, err=%v (kind=%v), want KindConflict",
					tc.receiptLibc, tc.mismatchHostDesc, got, err, KindOf(err))
			}
			if _, err := os.Stat(rec.Destination.Executable); err != nil {
				t.Fatalf("refused Remove deleted opencode binary: %v", err)
			}
		})

		t.Run("claude/"+tc.name, func(t *testing.T) {
			pinLoaders(t, tc.installGlibc, tc.installMusl)
			f := newFixture(t)
			host := HostPlatform()
			if host.Libc != tc.receiptLibc {
				t.Fatalf("HostPlatform().Libc = %q, want %q", host.Libc, tc.receiptLibc)
			}
			vendorKey, err := claudePlatformKey(host)
			if err != nil {
				t.Fatalf("claudePlatformKey(%s): %v", host, err)
			}
			f.srv.Publish(t, f.key, fxVersion, map[string][]byte{
				vendorKey: toolinstalltest.Executable(fxVersion, f.marker),
			})
			req := Request{
				Driver:   "claude",
				Version:  fxVersion,
				Platform: host,
				DestRoot: f.root,
				Source:   f.srv.URL,
			}
			rec, _, err := f.engine.Install(t.Context(), req, nil, nil)
			if err != nil {
				t.Fatalf("Install(claude %s): %v", tc.receiptLibc, err)
			}
			if _, err := f.engine.InstalledVersion(t.Context(), f.root, "claude", fxVersion); err != nil {
				t.Fatalf("InstalledVersion on matching %s host = %v, want nil", tc.receiptLibc, err)
			}

			pinLoaders(t, tc.mismatchGlibc, tc.mismatchMusl)
			if got, err := f.engine.InstalledVersion(t.Context(), f.root, "claude", fxVersion); KindOf(err) != KindConflict {
				t.Fatalf("InstalledVersion(claude %s on %s host) = %+v, err=%v (kind=%v), want KindConflict",
					tc.receiptLibc, tc.mismatchHostDesc, got, err, KindOf(err))
			}
			if got, err := f.engine.Remove(t.Context(), f.root, "claude", fxVersion, func(Installed) (func(), error) {
				t.Fatal("Remove admitted a mismatched-libc claude receipt")
				return func() {}, nil
			}); KindOf(err) != KindConflict {
				t.Fatalf("Remove(claude %s on %s host) = %+v, err=%v (kind=%v), want KindConflict",
					tc.receiptLibc, tc.mismatchHostDesc, got, err, KindOf(err))
			}
			if _, err := os.Stat(rec.Destination.Executable); err != nil {
				t.Fatalf("refused Remove deleted claude binary: %v", err)
			}
		})
	}
}
