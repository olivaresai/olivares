// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCarvingSkipsDanglingSymlinksWithoutWeakeningNamedGrants(t *testing.T) {
	state := Probe()
	if state.Mode != ModeLandlock || state.ABI < 3 {
		t.Fatal("this named native regression needs Landlock ABI 3 or later")
	}
	t.Logf("native Landlock ABI %d", state.ABI)
	t.Run("held directory path stays strict", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "held-link")
		if err := os.Symlink("missing-directory", link); err != nil {
			t.Fatal(err)
		}
		file, err := OpenDirectory(link)
		if file != nil {
			_ = file.Close()
			t.Fatal("dangling held directory returned a handle")
		}
		if err == nil {
			t.Fatal("dangling held directory was accepted")
		}
	})
	for _, tc := range []struct {
		name                                   string
		held, named, loop, unreachable, starts bool
	}{
		{name: "carved dangling without handles", starts: true},
		{name: "carved dangling with held handle", held: true, starts: true},
		{name: "ordinary named missing path skipped", named: true, starts: true},
		{name: "carved symlink loop still refused", loop: true},
		// /etc/grub2-efi.cfg on an AlmaLinux UEFI host points into /boot/efi, which only root may search: the engine
		// cannot resolve it, and neither can a tool, so the carve has nothing to grant.
		{name: "carved symlink to an unreachable target skipped", unreachable: true, starts: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			visible := filepath.Join(root, "visible")
			secret := filepath.Join(root, "protected-canary")
			missing := filepath.Join(root, "vconsole.conf")
			if err := os.WriteFile(visible, []byte("visible-fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(secret, []byte("protected-fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			target := "default/keyboard"
			if tc.loop {
				target = "vconsole.conf"
			}
			if tc.unreachable {
				if os.Geteuid() == 0 {
					t.Fatal("this case needs a non-root test user: root searches a mode-0 directory")
				}
				locked := filepath.Join(root, "locked")
				if err := os.Mkdir(locked, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(locked, "grub.cfg"), []byte("unreachable-fixture"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(locked, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
				target = "locked/grub.cfg"
			}
			if err := os.Symlink(target, missing); err != nil {
				t.Fatal(err)
			}
			policy := Policy{ReadOnly: []string{"/bin", "/lib", "/lib64", root}, Protect: []string{secret}, Devices: []Device{{Path: "/dev/null", Write: true}}}
			if tc.named {
				policy.ReadOnly = []string{"/bin", "/lib", "/lib64", visible, missing}
			}
			if tc.held {
				held, err := OpenDirectory(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = held.Close() })
				policy.SealedFiles = []*os.File{held}
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `
/bin/cat "$1" || exit 2
if /bin/cat "$2" >/dev/null 2>&1; then echo protected-leak; exit 3; fi
if /bin/cat "$3" >/dev/null 2>&1; then echo missing-target-readable; exit 4; fi
printf '\nchild-ran'
`, "sh", visible, secret, missing)
			if _, err := Wrap(cmd, policy); err != nil {
				t.Fatal(err)
			}
			out, err := cmd.CombinedOutput()
			if tc.starts {
				if err != nil || string(out) != "visible-fixture\nchild-ran" {
					t.Fatalf("owned dangling carve prevented child/read/protected denial: %v: %s", err, out)
				}
			} else {
				exit, ok := err.(*exec.ExitError)
				if !ok || exit.ExitCode() != 126 || strings.Contains(string(out), "child-ran") || !strings.Contains(string(out), "without symlinks") {
					t.Fatalf("symlink-loop grant was not refused before execution: %v: %s", err, out)
				}
			}
			if content, err := os.ReadFile(secret); err != nil || string(content) != "protected-fixture" {
				t.Fatal("protected fixture changed")
			}
		})
	}
}

func TestNamedSymlinkOutsideProtectCannotGrantIntoProtect(t *testing.T) {
	state := Probe()
	if state.Mode != ModeLandlock {
		t.Fatal("Landlock is required for this regression test")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	runDir := filepath.Join(data, "run", "other-session")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(runDir, "git-token")
	if err := os.WriteFile(secret, []byte("secret-git-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideLink := filepath.Join(root, "evil-home-link")
	if err := os.Symlink(filepath.Join(data, "run"), outsideLink); err != nil {
		t.Fatal(err)
	}
	policy := Policy{
		ReadWrite: []string{outsideLink},
		ReadOnly:  []string{"/bin", "/lib", "/lib64", "/usr"},
		Protect:   []string{data},
		Devices:   []Device{{Path: "/dev/null", Write: true}},
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `
if /bin/cat "$1" >/dev/null 2>&1; then echo leaked-protected-token; exit 3; fi
echo blocked-ok
`, "sh", secret)
	if _, err := Wrap(cmd, policy); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "blocked-ok") || strings.Contains(string(out), "leaked-protected-token") {
		t.Fatalf("named symlink outside Protect punched into Protect: err=%v out=%q", err, out)
	}
}

func TestNamedSymlinkInsideProtectCannotGrantIntoOrOutOfProtect(t *testing.T) {
	state := Probe()
	if state.Mode != ModeLandlock {
		t.Fatal("Landlock is required for this regression test")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	runDir := filepath.Join(data, "run", "other-session")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	gitToken := filepath.Join(runDir, "git-token")
	if err := os.WriteFile(gitToken, []byte("secret-git-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbFile := filepath.Join(data, "olivares.db")
	if err := os.WriteFile(dbFile, []byte("secret-database-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideVictimDir := filepath.Join(root, "outside-victim")
	if err := os.MkdirAll(outsideVictimDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideSecret := filepath.Join(outsideVictimDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("outside-victim-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataAlias := filepath.Join(root, "data-alias")
	if err := os.Symlink(data, dataAlias); err != nil {
		t.Fatal(err)
	}

	// Probe 1: <data>/profile-homes/ppf_1/.claude -> ../../run
	ppf1 := filepath.Join(data, "profile-homes", "ppf_1")
	if err := os.MkdirAll(ppf1, 0o700); err != nil {
		t.Fatal(err)
	}
	ppf1Claude := filepath.Join(ppf1, ".claude")
	if err := os.Symlink("../../run", ppf1Claude); err != nil {
		t.Fatal(err)
	}

	// Probe 2: <data>/profile-homes/ppf_2/.claude -> ../../olivares.db
	ppf2 := filepath.Join(data, "profile-homes", "ppf_2")
	if err := os.MkdirAll(ppf2, 0o700); err != nil {
		t.Fatal(err)
	}
	ppf2Claude := filepath.Join(ppf2, ".claude")
	if err := os.Symlink("../../olivares.db", ppf2Claude); err != nil {
		t.Fatal(err)
	}

	// Probe 3: <data>/workspaces/ws/sublink/other-session where sublink -> ../../run
	wsDir := filepath.Join(data, "workspaces", "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../run", filepath.Join(wsDir, "sublink")); err != nil {
		t.Fatal(err)
	}
	wsTarget := filepath.Join(wsDir, "sublink", "other-session")

	// Probe 5: inside-Protect symlink pointing outside Protect
	ppf3 := filepath.Join(data, "profile-homes", "ppf_3")
	if err := os.MkdirAll(ppf3, 0o700); err != nil {
		t.Fatal(err)
	}
	ppf3Claude := filepath.Join(ppf3, ".claude")
	if err := os.Symlink(outsideVictimDir, ppf3Claude); err != nil {
		t.Fatal(err)
	}

	// Positive control: real directory inside Protect (no symlink below Protect), reached both
	// directly and through a symlinked Protect alias.
	realHome := filepath.Join(data, "profile-homes", "ppf_clean", ".claude")
	if err := os.MkdirAll(realHome, 0o700); err != nil {
		t.Fatal(err)
	}
	realOwnFile := filepath.Join(realHome, "own.txt")
	if err := os.WriteFile(realOwnFile, []byte("own-ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		protect  []string
		rw       []string
		probe    string
		wantRead bool
	}{
		{
			name:    "profile-home symlink into run",
			protect: []string{data},
			rw:      []string{ppf1Claude},
			probe:   gitToken,
		},
		{
			name:    "profile-home symlink into database file",
			protect: []string{data},
			rw:      []string{ppf2Claude},
			probe:   dbFile,
		},
		{
			name:    "intermediate symlink inside Protect into run",
			protect: []string{data},
			rw:      []string{wsTarget},
			probe:   gitToken,
		},
		{
			name:    "symlinked Protect alias with symlink below Protect into run",
			protect: []string{dataAlias},
			rw:      []string{filepath.Join(dataAlias, "profile-homes", "ppf_1", ".claude")},
			probe:   gitToken,
		},
		{
			name:    "symlink inside Protect redirecting outside Protect",
			protect: []string{data},
			rw:      []string{ppf3Claude},
			probe:   outsideSecret,
		},
		{
			name:     "canonical path inside Protect stays granted",
			protect:  []string{data},
			rw:       []string{realHome},
			probe:    realOwnFile,
			wantRead: true,
		},
		{
			name:     "path under symlinked Protect alias without symlink below Protect stays granted",
			protect:  []string{dataAlias},
			rw:       []string{filepath.Join(dataAlias, "profile-homes", "ppf_clean", ".claude")},
			probe:    realOwnFile,
			wantRead: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := Policy{
				ReadWrite: tc.rw,
				ReadOnly:  []string{"/bin", "/lib", "/lib64", "/usr"},
				Protect:   tc.protect,
				Devices:   []Device{{Path: "/dev/null", Write: true}},
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `
if /bin/cat "$1" >/dev/null 2>&1; then echo READ_OK; else echo READ_DENIED; fi
`, "sh", tc.probe)
			if _, err := Wrap(cmd, policy); err != nil {
				t.Fatal(err)
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("confined child failed: err=%v out=%q", err, out)
			}
			gotRead := strings.Contains(string(out), "READ_OK")
			if gotRead != tc.wantRead {
				t.Fatalf("probe %s: gotRead=%v wantRead=%v (out=%q)", tc.probe, gotRead, tc.wantRead, out)
			}
		})
	}
}
