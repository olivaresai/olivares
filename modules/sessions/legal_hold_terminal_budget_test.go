// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// The terminal histories at rest share one disk budget, and the oldest past it go
// (terminal_history.go). What a legal hold covers is not the server's to remove: these tests put a
// held history past the budget, beside one that nothing covers.

// restingHistory keeps 10 KiB of output of a terminal that ended age ago, as the server leaves
// it on its disk, and returns the terminal's id and the file.
func restingHistory(t *testing.T, root string, tenant model.TenantID, hdr terminalHistoryHeader, age time.Duration) (id, path string) {
	t.Helper()
	id = strings.ReplaceAll(model.NewID().String(), "-", "")
	ended := time.Now().Add(-age)
	hdr.Kind, hdr.Started = model.ActorUser, ended
	if err := writeTerminalHistory(root, tenant, id, hdr, bytes.Repeat([]byte("x"), 10<<10)); err != nil {
		t.Fatal(err)
	}
	path, err := runDirUnder(root, tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, ended, ended); err != nil {
		t.Fatal(err)
	}
	return id, path
}

// atRest reports whether the history at path is on the disk.
func atRest(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// budgetOfTwoHistories makes the disk budget one that two histories of restingHistory fill. It is
// set once they are laid out, and it is the package's: no test that uses it is parallel.
func budgetOfTwoHistories(t *testing.T) {
	t.Helper()
	old := terminalHistoryDiskCap
	terminalHistoryDiskCap = 25 << 10
	t.Cleanup(func() { terminalHistoryDiskCap = old })
}

// openTerminal is a terminal of m that runs in folder and has printed something.
func openTerminal(m *Module, tenant model.TenantID, folder string) *terminal {
	term := &terminal{
		m: m, id: strings.ReplaceAll(model.NewID().String(), "-", ""), tenant: tenant, folderRef: folder,
		who: terminalWho{Actor: "user:" + model.NewID().String(), Kind: model.ActorUser}, started: time.Now(),
		changed: make(chan struct{}), doneCh: make(chan struct{}),
	}
	term.append([]byte("make test\n"))
	return term
}

// budgetPasses are the two moments the server brings the histories at rest back within their
// budget. Each returns once done says that it happened, or fails the test.
var budgetPasses = []struct {
	name string
	run  func(t *testing.T, m *Module, tenant model.TenantID, done func() bool)
}{
	{"while a terminal prints", func(t *testing.T, m *Module, tenant model.TenantID, done func() bool) {
		stop := openTerminal(m, tenant, "ws-open").flushEvery(time.Millisecond)
		defer stop()
		for end := time.Now().Add(testHangBound); !done(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the histories at rest were never brought within their budget")
			}
		}
	}},
	{"when the server starts", func(t *testing.T, m *Module, _ model.TenantID, done func() bool) {
		m.restoreTerminals()
		if !done() {
			t.Fatal("the start did not bring the histories at rest within their budget")
		}
	}},
}

// A history past the disk budget stays while a hold covers its folder, its session, its person or
// the whole organization, and the older one of an organization without a hold still goes.
func TestTheTerminalHistoryBudgetKeepsWhatALegalHoldCovers(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		m := env.h.m
		for i, held := range []struct {
			name string
			by   func(t *testing.T, tenant model.TenantID) (terminalHistoryHeader, holdtest.Hold)
		}{
			{"its folder", func(*testing.T, model.TenantID) (terminalHistoryHeader, holdtest.Hold) {
				return terminalHistoryHeader{FolderRef: "ws-held"}, holdtest.Subject(holdSubjectFolder, "ws-held")
			}},
			{"its session", func(t *testing.T, tenant model.TenantID) (terminalHistoryHeader, holdtest.Hold) {
				run, claim := "run-held", "osn_"+model.NewID().String()
				seedStoppedRunWithWorkspace(t, env.h.st, tenant, run, workAPICreateWorkspace(t, env.h, tenant, "budget"), "", claim)
				return terminalHistoryHeader{FolderRef: "ws-a", Session: run}, holdtest.Subject(holdSubjectSession, claim)
			}},
			{"its person", func(*testing.T, model.TenantID) (terminalHistoryHeader, holdtest.Hold) {
				person := model.NewID().String()
				return terminalHistoryHeader{FolderRef: "ws-a", Actor: "user:" + person}, holdtest.Subject(holdSubjectUser, person)
			}},
			{"the organization", func(*testing.T, model.TenantID) (terminalHistoryHeader, holdtest.Hold) {
				return terminalHistoryHeader{FolderRef: "ws-a"}, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}
			}},
		} {
			for j, pass := range budgetPasses {
				t.Run(held.name+" is held, "+pass.name, func(t *testing.T) {
					suffix := string(rune('a'+i)) + string(rune('a'+j))
					tenant, open := env.h.createOrg(env.admin, "budget-held-"+suffix), env.h.createOrg(env.admin, "budget-open-"+suffix)
					hdr, hold := held.by(t, tenant)
					if err := holdtest.Place(context.Background(), env.h.st, tenant, hold); err != nil {
						t.Fatal(err)
					}
					root := t.TempDir()
					WithTerminalHistoryRoot(root)(m)
					plain := terminalHistoryHeader{FolderRef: "ws-open"}
					_, newest := restingHistory(t, root, open, plain, time.Minute)
					_, second := restingHistory(t, root, open, plain, 2*time.Minute)
					heldID, kept := restingHistory(t, root, tenant, hdr, 3*time.Minute)
					_, gone := restingHistory(t, root, open, plain, 4*time.Minute)
					budgetOfTwoHistories(t)

					pass.run(t, m, open, func() bool { return !atRest(gone) })
					if !atRest(kept) {
						t.Error("the disk budget removed a history that a legal hold covers")
					}
					if !atRest(newest) || !atRest(second) {
						t.Error("the disk budget removed a history that fits in it")
					}
					if m.terminals.get(heldID) != nil {
						t.Error("the history kept past the budget was read back: it stays at rest")
					}
					m.terminals.closeAll("shutdown")
					m.terminals.reopen()
				})
			}
		}
	})
}

// silentHolds is a hold gate that cannot answer.
type silentHolds struct{ asked atomic.Int32 }

func (g *silentHolds) Check(context.Context, model.TenantID, string, string) (bool, error) {
	g.asked.Add(1)
	return false, errors.New("the holds cannot be read")
}

// A hold that cannot be ruled out keeps the history as a hold does.
func TestTheTerminalHistoryBudgetKeepsWhatItCannotCheck(t *testing.T) {
	for _, pass := range budgetPasses {
		t.Run(pass.name, func(t *testing.T) {
			env := newHoldWindowEnv(t, false)
			m, holds := env.h.m, &silentHolds{}
			m.holdGate = holds
			root := t.TempDir()
			WithTerminalHistoryRoot(root)(m)
			hdr := terminalHistoryHeader{FolderRef: "ws-open"}
			var all []string
			for i := range 4 {
				_, path := restingHistory(t, root, env.tenant, hdr, time.Duration(i+1)*time.Minute)
				all = append(all, path)
			}
			budgetOfTwoHistories(t)

			pass.run(t, m, env.tenant, func() bool { return holds.asked.Load() > 0 || !atRest(all[3]) })
			for i, path := range all {
				if !atRest(path) {
					t.Errorf("history %d of 4 was removed although the holds could not be asked", i+1)
				}
			}
		})
	}
}

// A terminal that ends under a hold keeps its last output, which it writes under the disposition
// barrier it holds. No other history is removed there: a second barrier inside the first could wait
// for a hold placement that waits for the first.
func TestATerminalThatEndsUnderAHoldRemovesNoOtherHistory(t *testing.T) {
	env := newHoldWindowEnv(t, false)
	m := env.h.m
	root := t.TempDir()
	WithTerminalHistoryRoot(root)(m)
	if err := holdtest.Place(context.Background(), env.h.st, env.tenant, holdtest.Subject(holdSubjectFolder, "ws-held")); err != nil {
		t.Fatal(err)
	}
	restingHistory(t, root, env.tenant, terminalHistoryHeader{FolderRef: "ws-open"}, time.Minute)
	restingHistory(t, root, env.tenant, terminalHistoryHeader{FolderRef: "ws-open"}, 2*time.Minute)
	_, older := restingHistory(t, root, env.tenant, terminalHistoryHeader{FolderRef: "ws-held"}, 3*time.Minute)
	budgetOfTwoHistories(t)
	var barriers atomic.Int32
	hook := func(op, point string) {
		if op == "terminal-history" && point == "enter" {
			barriers.Add(1)
		}
	}
	holdWindowTestHook.Store(&hook)
	t.Cleanup(func() { holdWindowTestHook.Store(nil) })

	term := openTerminal(m, env.tenant, "ws-held")
	m.terminals.forget(term)
	path, err := runDirUnder(root, env.tenant, term.id)
	if err != nil {
		t.Fatal(err)
	}
	if last, err := os.ReadFile(path); err != nil || !bytes.HasSuffix(last, []byte("make test\n")) {
		t.Errorf("the last output of a held terminal is not at rest: %q, %v", last, err)
	}
	if !atRest(older) {
		t.Error("a terminal that ended under a hold removed an older history of the held folder")
	}
	if n := barriers.Load(); n != 1 {
		t.Errorf("the end of one terminal took the disposition barrier %d times, want once", n)
	}
}
