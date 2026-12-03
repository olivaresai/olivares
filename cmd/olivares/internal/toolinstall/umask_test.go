//go:build unix

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
)

// The server installs tools under its unit's UMask (packaging/systemd/olivares.service sets
// 0027); a person's shell runs under 0022 or 0077. The modes on disk and the receipt's
// inventory must agree under every one of them, or the first listing after a fresh install
// calls it damaged (Antigravity on a WSL2 host: "antigravity files do not match the receipt
// inventory").

// withUmask sets the process umask until the test ends. None of the tests that use it is
// parallel: the umask is the whole process's, and the package's parallel tests start only
// after the sequential ones have ended.
func withUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

// requireTrueReceipt checks what the next reader sees after an install: every directory the
// installer made is 0755, the receipt records each member at the mode it has on disk, the
// release lists as installed, Detect calls it registered (a tool of the engine's table), and a
// second install (of the approved plan, when the tool needs one) revalidates it.
func requireTrueReceipt(t *testing.T, eng *Engine, req RequestV2, approved *PlanV2, rec *ReceiptV2) {
	t.Helper()
	release := rec.Destination.ReleaseDir
	for _, dir := range []string{req.DestRoot, filepath.Dir(release)} {
		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o755 {
			t.Errorf("%s is %v, want 0755", dir, fi.Mode().Perm())
		}
	}
	if err := filepath.WalkDir(release, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.Mode().Perm() != 0o755 {
			t.Errorf("%s is %v, want 0755", path, fi.Mode().Perm())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(release, ReceiptFile))
	if err != nil {
		t.Fatal(err)
	}
	var written ReceiptV2
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	if len(written.Payload.Members) == 0 {
		t.Fatal("the receipt records no members")
	}
	for _, m := range written.Payload.Members {
		fi, err := os.Lstat(filepath.Join(release, filepath.FromSlash(m.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if uint32(fi.Mode().Perm()) != m.Mode {
			t.Errorf("the receipt records %s at %o; the disk holds %o", m.Path, m.Mode, fi.Mode().Perm())
		}
	}
	inv, err := eng.List(context.Background(), req.DestRoot)
	if err != nil || len(inv.Installed) != 1 || inv.Installed[0].State != StateInstalled {
		t.Fatalf("list: %+v %v", inv, err)
	}
	// A catalog-declared tool is not in the engine's tool table, so Detect does not take it:
	// the listing above is its read.
	if req.Declaration == nil {
		candidates, err := eng.Detect(context.Background(), DetectOptions{Driver: req.Driver, Root: req.DestRoot, NoAuthObservation: true})
		if err != nil {
			t.Fatal(err)
		}
		registered := false
		for _, c := range candidates {
			if c.Origin == "managed" {
				registered = c.Match == MatchRegistered
				if !registered {
					t.Errorf("detect: the managed release is %s: %s", c.Match, c.Note)
				}
			}
		}
		if !registered {
			t.Errorf("detect: no registered managed release in %+v", candidates)
		}
	}
	if _, _, err := eng.InstallV2(context.Background(), req, approved, io.Discard); err != nil {
		t.Fatalf("second install (revalidation): %v", err)
	}
}

var restrictiveUmasks = map[string]int{"umask 0027": 0o027, "umask 0077": 0o077}

func TestRegistryInstallKeepsItsReceiptTrueUnderARestrictiveUmask(t *testing.T) {
	archives := map[string]func(t *testing.T) ([]byte, string, string){
		// Antigravity's shape: a zip with an executable beside data and a directory.
		"zip": func(t *testing.T) ([]byte, string, string) {
			return regFxZip(t, regFxMembers()), "agent.zip", "./agent"
		},
		// Nested directories, as Kiro's tarball ships its command.
		"tar.gz": func(t *testing.T) ([]byte, string, string) {
			return regFxTarGz(t, []regFxMember{
				{name: "./pkg/", typ: tar.TypeDir, mode: 0o700},
				{name: "./pkg/bin/", typ: tar.TypeDir, mode: 0o755},
				{name: "./pkg/bin/agent", body: "#!/bin/sh\necho 'acp-test " + regFxVersion + "'\n", mode: 0o755},
				{name: "./pkg/share/deep/notes.txt", body: "notes\n", mode: 0o600},
			}), "agent.tar.gz", "./pkg/bin/agent"
		},
	}
	for umask, mask := range restrictiveUmasks {
		for kind, archive := range archives {
			t.Run(umask+"/"+kind, func(t *testing.T) {
				withUmask(t, mask)
				s := newTLSMap(t)
				body, name, cmd := archive(t)
				regFxUse(t, s, name, body, cmd)
				eng, root := regFxEngine(t, s)
				req := regFxRequest(root, ChannelLatest)
				rec, _, err := eng.InstallV2(context.Background(), req, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				requireTrueReceipt(t, eng, req, nil, rec)
			})
		}
	}
}

func TestRegistryNPMInstallKeepsItsReceiptTrueUnderARestrictiveUmask(t *testing.T) {
	for umask, mask := range restrictiveUmasks {
		t.Run(umask, func(t *testing.T) {
			withUmask(t, mask)
			fx := npmFxUse(t)
			// A stand-in node that answers the probe with the selected release.
			bin := filepath.Join(toolinstalltest.ExecCapableDir(t), "bin")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\necho "+regFxVersion+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			dirs := registryNPMNodeDirs
			t.Cleanup(func() { registryNPMNodeDirs = dirs })
			registryNPMNodeDirs = []string{bin}
			eng, root := regFxEngine(t, fx.s)
			req := regFxRequest(root, ChannelLatest)
			rec, _, err := eng.InstallV2(context.Background(), req, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			requireTrueReceipt(t, eng, req, nil, rec)
		})
	}
}

func TestCursorInstallKeepsItsReceiptTrueUnderARestrictiveUmask(t *testing.T) {
	for umask, mask := range restrictiveUmasks {
		t.Run(umask, func(t *testing.T) {
			withUmask(t, mask)
			s, _ := cursorFxServe(t, cursorFxMembers(cursorFxVersion))
			eng, root := cursorFxEngine(t, s)
			req := cursorFxRequest(root)
			rec, _, err := eng.InstallV2(context.Background(), req, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			requireTrueReceipt(t, eng, req, nil, rec)
		})
	}
}

func TestReleaseArchiveInstallKeepsItsReceiptTrueUnderARestrictiveUmask(t *testing.T) {
	for umask, mask := range restrictiveUmasks {
		for _, driver := range []string{DriverOpenCode, DriverOllama, DriverCodex} {
			t.Run(umask+"/"+driver, func(t *testing.T) {
				withUmask(t, mask)
				engine, req, _ := archiveEngine(t, driver, archiveFixture(t, driver, nil), false)
				rec, _, err := engine.InstallV2(context.Background(), req, nil, io.Discard)
				if err != nil {
					t.Fatal(err)
				}
				requireTrueReceipt(t, engine, req, nil, rec)
			})
		}
	}
}

// Grok's layout gets its final modes after its inventory is taken: the receipt must still
// record the modes the disk holds.
func TestGrokInstallKeepsItsReceiptTrueUnderARestrictiveUmask(t *testing.T) {
	for umask, mask := range restrictiveUmasks {
		t.Run(umask, func(t *testing.T) {
			withUmask(t, mask)
			s := newTLSMap(t)
			s.put("/latest", []byte(grokFxVersion+"\n"))
			s.put("/grok-"+grokFxVersion+"-linux-x86_64", toolinstalltest.VersionReporter("Grok", grokFxVersion, ""))
			eng, _, root := grokEngine(t, s)
			req := RequestV2{Driver: DriverGrok, Version: ChannelLatest, Platform: PlatformV2{OS: "linux", Arch: "amd64"}, DestRoot: root, Source: s.url()}
			rec, _, err := eng.InstallV2(context.Background(), req, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			requireTrueReceipt(t, eng, req, nil, rec)
		})
	}
}

// rewriteReceiptModes sets the recorded mode of the named members in an installed receipt.
func rewriteReceiptModes(t *testing.T, release string, modes map[string]uint32) {
	t.Helper()
	regFxRewriteReceipt(t, release, func(doc map[string]any) {
		for _, m := range doc["payload"].(map[string]any)["members"].([]any) {
			member := m.(map[string]any)
			if mode, ok := modes[member["path"].(string)]; ok {
				member["mode"] = mode
			}
		}
	})
}

// An installer before this fix, run by the service under UMask=0027 (or a shell under 0077),
// recorded the layout's directories at 0750 (0700) and then set them to 0755. Such a release
// is the one that was installed: it lists as installed and revalidates, so it can be used,
// removed and replaced. Only that record is read that way: a layout directory whose mode on
// disk is not its final mode, a recorded mode the final mode does not cover, or a directory
// outside the layout recorded at another mode is still damage.
func TestReceiptWrittenUnderARestrictiveUmaskStillVerifies(t *testing.T) {
	installs := map[string]func(t *testing.T) (*Engine, RequestV2, string, string){
		"registry": func(t *testing.T) (*Engine, RequestV2, string, string) {
			s := newTLSMap(t)
			regFxUse(t, s, "agent.zip", regFxZip(t, regFxMembers()), "./agent")
			eng, root := regFxEngine(t, s)
			return eng, regFxRequest(root, ChannelLatest), regFxRelease(root), "lib/agent/share"
		},
		"cursor": func(t *testing.T) (*Engine, RequestV2, string, string) {
			s, _ := cursorFxServe(t, cursorFxMembers(cursorFxVersion))
			eng, root := cursorFxEngine(t, s)
			return eng, cursorFxRequest(root), filepath.Join(root, "cursor", cursorFxVersion+"-linux-x64"), "lib/agent/node_modules"
		},
	}
	listState := func(t *testing.T, eng *Engine, root string) string {
		t.Helper()
		inv, err := eng.List(context.Background(), root)
		if err != nil || len(inv.Installed) != 1 {
			t.Fatalf("list: %+v %v", inv, err)
		}
		return inv.Installed[0].State
	}
	for name, install := range installs {
		for legacy, mode := range map[string]uint32{"0750": 0o750, "0700": 0o700} {
			t.Run(name+"/recorded "+legacy, func(t *testing.T) {
				withUmask(t, 0o022)
				eng, req, release, _ := install(t)
				if _, _, err := eng.InstallV2(context.Background(), req, nil, nil); err != nil {
					t.Fatal(err)
				}
				rewriteReceiptModes(t, release, map[string]uint32{"bin": mode, "lib": mode, "lib/agent": mode})
				if state := listState(t, eng, req.DestRoot); state != StateInstalled {
					t.Fatalf("a receipt of the earlier installer lists as %s", state)
				}
				if _, _, err := eng.InstallV2(context.Background(), req, nil, nil); err != nil {
					t.Fatalf("revalidation of a receipt of the earlier installer: %v", err)
				}
			})
		}
		damage := map[string]func(t *testing.T, release, nested string){
			"a layout directory changed on disk": func(t *testing.T, release, _ string) {
				rewriteReceiptModes(t, release, map[string]uint32{"lib/agent": 0o750})
				if err := os.Chmod(filepath.Join(release, "lib", "agent"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			"a recorded mode the final mode does not cover": func(t *testing.T, release, _ string) {
				rewriteReceiptModes(t, release, map[string]uint32{"lib": 0o775})
			},
			"a recorded mode without the owner's access": func(t *testing.T, release, _ string) {
				rewriteReceiptModes(t, release, map[string]uint32{"lib": 0o055})
			},
			"a directory outside the layout": func(t *testing.T, release, nested string) {
				rewriteReceiptModes(t, release, map[string]uint32{nested: 0o750})
			},
		}
		for what, change := range damage {
			t.Run(name+"/"+what, func(t *testing.T) {
				withUmask(t, 0o022)
				eng, req, release, nested := install(t)
				if _, _, err := eng.InstallV2(context.Background(), req, nil, nil); err != nil {
					t.Fatal(err)
				}
				change(t, release, nested)
				if state := listState(t, eng, req.DestRoot); state != StateDamaged {
					t.Fatalf("%s lists as %s, want damaged", what, state)
				}
				if _, _, err := eng.InstallV2(context.Background(), req, nil, nil); KindOf(err) != KindDamaged {
					t.Fatalf("revalidation: %v, want damaged", err)
				}
			})
		}
	}
}
