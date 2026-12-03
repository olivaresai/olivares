// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A companion (a managed MCP server of the session) starts later than the session. Its
// start asks the folder rule itself, as every other use of the session's folder does: the
// folder is judged at that moment and the process is started on the folder that was judged.

// companionFolder is a live session in a registered folder: the folder's registration and
// root, and the session's companion as the MCP gateway asks for it.
type companionFolder struct {
	m           *Module
	tenant      model.TenantID
	ref, root   string
	companionOf func() RuntimeCompanion
}

func companionInAFolder(t *testing.T) companionFolder {
	t.Helper()
	f, p, _ := newSessionPeersFixture(t, false)
	live, ok := f.h.m.rt.getLive(f.tenant, f.run)
	if !ok || live.workspaceRef == "" || live.companion.Dir == "" {
		t.Fatal("the fixture's session is not live in a registered folder")
	}
	return companionFolder{m: f.h.m, tenant: f.tenant, ref: live.workspaceRef, root: live.companion.Dir, companionOf: func() RuntimeCompanion {
		t.Helper()
		companion, err := f.h.m.RuntimeCompanion(t.Context(), f.tenant, p)
		if err != nil {
			t.Fatalf("the session's companion: %v", err)
		}
		return companion
	}}
}

func TestCompanionStartIsRefusedWhenTheFolderNowHoldsServerData(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, m *Module, folder string)
		want   string // in the refusal
	}{
		"a protected path of the server now lies in the folder": {
			change: func(t *testing.T, m *Module, folder string) {
				WithConfinement([]string{filepath.Join(folder, "engine-data")}, false)(m)
			},
			want: "where this server keeps its own data",
		},
		"the folder's root is now a link to the server's data directory": {
			change: func(t *testing.T, m *Module, folder string) {
				data := t.TempDir()
				WithConfinement([]string{data}, false)(m)
				if err := os.Rename(folder, folder+".real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(data, folder); err != nil {
					t.Fatal(err)
				}
			},
			want: folderRootMoved.msg,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := companionInAFolder(t)
			runner := c.m.rt.Runner.(*fakeRunner)
			started := func() int {
				runner.mu.Lock()
				defer runner.mu.Unlock()
				return len(runner.specs)
			}
			before := started()
			tc.change(t, c.m, c.root) // after the session started

			companion := c.companionOf()
			spec := companion.LaunchSpec
			spec.Program = "/bin/true"
			proc, err := companion.Runner.Launch(t.Context(), spec)
			if proc != nil || started() != before {
				t.Fatalf("a companion was started in a folder that is refused now (err %v)", err)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the companion's start was refused with %v, want the folder reason %q", err, tc.want)
			}
		})
	}
}

// A folder that was disabled, or removed from the registered folders, after the session began
// is refused at the companion's start with the folder's own sentence: nothing is started and
// nothing in the folder is looked into.
func TestCompanionStartIsRefusedInAFolderDisabledOrRemovedSinceTheSessionBegan(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, c companionFolder)
		want   string
	}{
		"disabled": {
			change: func(t *testing.T, c companionFolder) {
				setSnapshotRegistration(t, c.m, c.tenant, c.ref, colWsState, wsDisabled)
			},
			want: conflictErr("workspace is disabled").Error(),
		},
		"removed": {
			change: func(t *testing.T, c companionFolder) {
				if err := c.m.Data.Mutate(context.Background(), c.tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(workspaceKind)
					if err != nil {
						return err
					}
					rec, err := findWorkspaceRec(context.Background(), repo, c.ref)
					if err != nil {
						return err
					}
					id, err := model.ParseID(rec.String(model.ColID))
					if err != nil {
						return err
					}
					return repo.Delete(context.Background(), id)
				}); err != nil {
					t.Fatal(err)
				}
			},
			want: badRequest("workspace_ref is not a registered workspace").Error(),
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := companionInAFolder(t)
			companion := c.companionOf() // asked for while the folder is still active
			runner := &handedRunner{fake: true}
			inner := companion.Runner.(companionRunner)
			inner.runner = runner
			tc.change(t, c) // after the session began
			spec := companion.LaunchSpec
			spec.Program = "/bin/true"
			resolved := false
			spec.ResolveInFolder = func(*LaunchSpec) error { resolved = true; return nil }
			proc, err := inner.Launch(t.Context(), spec)
			if proc != nil || runner.asked != 0 || resolved {
				t.Fatalf("a companion was started (or its folder looked into) in a folder %s since the session began: asked=%d resolved=%v err=%v", name, runner.asked, resolved, err)
			}
			if err == nil || err.Error() != tc.want {
				t.Fatalf("the companion's start was refused with %v, want the folder reason %q", err, tc.want)
			}
		})
	}
}

// keepingRunner keeps the folder handles a companion's start hands it and starts a process double.
type keepingRunner struct{ files []*os.File }

func (r *keepingRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if spec.ConfinementFolder != nil {
		r.files = append(r.files, spec.ConfinementFolder)
	}
	r.files = append(r.files, spec.ConfinementFiles...)
	return (&fakeRunner{}).Launch(ctx, spec)
}

// The handles a companion's start opens (the folder's and its read-only folders') are its own,
// and it closes them once the runner has returned.
func TestCompanionStartClosesTheHandlesItHeld(t *testing.T) {
	c := companionInAFolder(t)
	m := c.m
	WithConfinement([]string{t.TempDir()}, false)(m)
	tools, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.patchWorkspace(t.Context(), c.tenant, c.ref, nil, &[]string{tools}, nil, nil, false, nil, nil, nil, actorU, actorKindU, nil); err != nil {
		t.Fatalf("grant the folder a read-only folder: %v", err)
	}
	runner := &keepingRunner{}
	m.rt.Runner = runner
	companion := c.companionOf()
	spec := companion.LaunchSpec
	spec.Program = "/bin/true"
	spec.Confinement = m.ConfinementPolicy([]string{spec.Dir}, nil)
	if _, err := companion.Runner.Launch(t.Context(), spec); err != nil {
		t.Fatalf("the companion's start: %v", err)
	}
	if len(runner.files) != 2 {
		t.Fatalf("the runner was handed %d handles, want the folder's and one read-only folder's", len(runner.files))
	}
	for _, f := range runner.files {
		if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("the handle of %s is still open after the start returned (Stat: %v)", f.Name(), err)
		}
	}
}

// handedRunner records what a companion's start hands the runner, changes the folder's path
// at that moment (after the judgement, before the process exists) and starts the process:
// the real one, or with fake a process double.
type handedRunner struct {
	swap     func()
	fake     bool
	asked    int
	folder   bool
	dir      string
	program  string
	pending  bool     // the launch still carried its ResolveInFolder
	readOnly []string // the read-only folders whose handle was open when the runner was asked
}

func (r *handedRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.asked++
	r.folder, r.dir, r.readOnly = spec.ConfinementFolder != nil, spec.Dir, nil
	r.program, r.pending = spec.Program, spec.ResolveInFolder != nil
	for _, file := range spec.ConfinementFiles {
		if _, err := file.Stat(); err == nil {
			r.readOnly = append(r.readOnly, file.Name())
		}
	}
	if r.swap != nil {
		r.swap()
	}
	if r.fake {
		return (&fakeRunner{}).Launch(ctx, spec)
	}
	return NewProcRunner().Launch(ctx, spec)
}

// The read-only folders of the session's folder are granted through handles too. A companion's
// start opens them itself, from the folder's registration as it is then, and never reuses the
// handles of the session's own launch, which that launch closed.
func TestCompanionStartHoldsItsOwnReadOnlyFolderHandles(t *testing.T) {
	c := companionInAFolder(t)
	m := c.m
	WithConfinement([]string{t.TempDir()}, false)(m)
	tools, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// After the session started: its own launch held no handle of this folder.
	if _, err := m.patchWorkspace(t.Context(), c.tenant, c.ref, nil, &[]string{tools}, nil, nil, false, nil, nil, nil, actorU, actorKindU, nil); err != nil {
		t.Fatalf("grant the folder a read-only folder: %v", err)
	}
	runner := &handedRunner{fake: true}
	m.rt.Runner = runner
	companion := c.companionOf()
	if len(companion.ConfinementFiles) != 0 {
		t.Fatalf("the companion carries %d handles of the session's own launch", len(companion.ConfinementFiles))
	}
	spec := companion.LaunchSpec
	spec.Program = "/bin/true"
	spec.Confinement = m.ConfinementPolicy([]string{spec.Dir}, []string{"/bin/true"})
	if _, err := companion.Runner.Launch(t.Context(), spec); err != nil {
		t.Fatalf("the companion's start: %v", err)
	}
	if len(runner.readOnly) != 1 || runner.readOnly[0] != tools {
		t.Fatalf("the companion's start handed the runner open read-only folder handles %v, want the one of %s", runner.readOnly, tools)
	}
}

func TestCompanionStartsOnTheFolderThatWasJudged(t *testing.T) {
	confine.RequireLandlock(t, 0)
	c := companionInAFolder(t)
	m, folder := c.m, c.root
	WithConfinement([]string{t.TempDir()}, false)(m)
	replacement := t.TempDir()
	for dir, note := range map[string]string{folder: "note-of-the-judged-folder", replacement: "note-of-the-replacement"} {
		if err := os.WriteFile(filepath.Join(dir, "note"), []byte(note), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runner := &handedRunner{}
	m.rt.Runner = runner
	// The companion's launch as the MCP gateway builds it: the session's folder is its one
	// writable directory, and it must be confined.
	start := func() (string, error) {
		companion := c.companionOf()
		spec := companion.LaunchSpec
		spec.Program, spec.Args = "/bin/sh", []string{"-c", `cat note 2>/dev/null; echo x > planted 2>/dev/null; true`}
		spec.Confinement = m.ConfinementPolicy([]string{spec.Dir}, []string{"/bin/sh"})
		spec.ConfinementRequired = true
		spec.NetworkPolicy = nil // the folder is what is asked here, not the server's network
		proc, err := companion.Runner.Launch(context.Background(), spec)
		if err != nil {
			return "", err
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		_, _ = proc.Wait()
		return out.String(), nil
	}

	said, err := start()
	if err != nil {
		t.Fatalf("a companion of a session in a registered folder did not start: %v", err)
	}
	if !runner.folder || runner.dir != folder {
		t.Errorf("the companion's start handed the runner folder handle=%v dir=%q, want the held folder at %q", runner.folder, runner.dir, folder)
	}
	if !strings.Contains(said, "note-of-the-judged-folder") {
		t.Errorf("the companion did not work in the session's folder: %q", said)
	}

	// The path is replaced between the judgement and the start. The process is started through
	// the handle of the folder that was judged, which the confinement refuses once it is no
	// longer where its name says: the companion never works in what the name leads to now.
	runner.swap = func() {
		if err := os.Rename(folder, folder+".real"); err != nil {
			t.Errorf("swap: %v", err)
		}
		if err := os.Symlink(replacement, folder); err != nil {
			t.Errorf("swap: %v", err)
		}
	}
	said, err = start()
	t.Logf("the companion's start once the path was replaced: %q, %v", said, err)
	if !runner.folder {
		t.Error("the companion's start handed the runner no folder handle")
	}
	if strings.Contains(said, "note-of-the-replacement") {
		t.Errorf("the companion read the replacement's note: %q", said)
	}
	if _, err := os.Lstat(filepath.Join(replacement, "planted")); err == nil {
		t.Error("the companion wrote into the replacement")
	}
}

// A companion's launch names files in the session's folder: a managed MCP server's command
// and file arguments. The start completes the launch itself (LaunchSpec.ResolveInFolder),
// after it has judged the folder and on the folder it holds, so no name in the folder is
// looked up before the judgement and none in a folder that is refused.
func TestCompanionStartCompletesItsLaunchOnTheFolderItHolds(t *testing.T) {
	c := companionInAFolder(t)
	m := c.m
	WithConfinement([]string{t.TempDir()}, false)(m)
	runner := &handedRunner{fake: true}
	m.rt.Runner = runner
	completed, heldAt := 0, ""
	var refuse error
	start := func(via Runner) error {
		spec := c.companionOf().LaunchSpec
		spec.Confinement = m.ConfinementPolicy([]string{spec.Dir}, nil)
		spec.ResolveInFolder = func(held *LaunchSpec) error {
			completed++
			heldAt = ""
			if held.ConfinementFolder != nil {
				if _, err := held.ConfinementFolder.Stat(); err == nil {
					heldAt = held.ConfinementFolder.Name()
				}
			}
			held.Program = "/bin/true"
			return refuse
		}
		if via == nil {
			via = c.companionOf().Runner
		}
		_, err := via.Launch(t.Context(), spec)
		return err
	}

	if err := start(nil); err != nil {
		t.Fatalf("the companion's start: %v", err)
	}
	if completed != 1 || heldAt != c.root {
		t.Fatalf("the launch was completed %d times with the open folder handle of %q, want once with the held folder %q", completed, heldAt, c.root)
	}
	if runner.asked != 1 || runner.program != "/bin/true" || runner.pending || !runner.folder {
		t.Fatalf("the runner was asked %d times for program %q (still to complete: %v, folder handle: %v), want once for the completed launch on the held folder", runner.asked, runner.program, runner.pending, runner.folder)
	}

	// What completes the launch refuses it: nothing is started.
	refuse = conflictErr("the command is not one this server may start")
	if err := start(nil); err == nil || err.Error() != refuse.Error() || runner.asked != 1 {
		t.Fatalf("a launch that could not be completed: err %v, the runner was asked %d times, want the refusal and no start", err, runner.asked)
	}
	refuse = nil

	// A session with no registered folder has none to judge or hold: its launch is completed as it is.
	if err := start(companionRunner{m: m, tenant: c.tenant, runner: runner}); err != nil {
		t.Fatalf("the start of a companion outside a registered folder: %v", err)
	}
	if completed != 3 || heldAt != "" || runner.asked != 2 || runner.folder {
		t.Fatalf("outside a registered folder the launch was completed %d times (folder %q) and the runner asked %d times (folder handle: %v), want one more of each and no folder", completed, heldAt, runner.asked, runner.folder)
	}

	// The folder is refused now: it is not looked into, and nothing is started.
	if err := os.Rename(c.root, c.root+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), c.root); err != nil {
		t.Fatal(err)
	}
	err := start(nil)
	if err == nil || err.Error() != folderRootMoved.Error() {
		t.Fatalf("the start in a folder whose root is a link now was answered %v, want the folder reason %q", err, folderRootMoved.Error())
	}
	if completed != 3 || runner.asked != 2 {
		t.Fatalf("a refused folder was looked into (%d completions, want 3) or a process was started in it (%d starts, want 2)", completed, runner.asked)
	}
}
