// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestTheRemovalEndsByItselfWhenARunsExitWasNeverObserved: a run whose exit was
// never observed (its engine lost the handle) does not hold a person's removal with no end.
// The removal establishes, from the identity the run recorded of its process, whether that
// process exists on this node: when it does not, the run's ledger records «exit not observed;
// no process found» and the removal goes on in the same pass; when it still runs, the pass
// ends it and holds, and the next pass completes. Either way the login home is removed, the
// session's record is kept and the account stays retired. A run whose identity is of
// another launch keeps holding: the identity is read only for the launch it was taken for.
func TestTheRemovalEndsByItselfWhenARunsExitWasNeverObserved(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			for _, c := range []struct {
				name               string
				alive, otherLaunch bool
			}{{name: "gone"}, {name: "still running", alive: true}, {name: "another launch", alive: true, otherLaunch: true}} {
				t.Run(c.name, func(t *testing.T) {
					ctx := context.Background()
					m, st, tenant, req, ref, home := unobservedExitRemoval(t, be, "unobserved-exit-"+strings.ReplaceAll(c.name, " ", "-"))
					defer st.Close()
					child := exec.Command("sleep", "300")
					child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
					if err := child.Start(); err != nil {
						t.Fatal(err)
					}
					exited := make(chan error, 1)
					go func() { exited <- child.Wait() }()
					t.Cleanup(func() {
						_ = syscall.Kill(-child.Process.Pid, syscall.SIGKILL)
						<-exited
					})
					id, ok := localProcessIdentity(testEnvRef, child.Process.Pid)
					if !ok {
						t.Fatal("no identity for a running process")
					}
					launch := model.NewID()
					id.launch = launch.String()
					if c.otherLaunch {
						id.launch = model.NewID().String()
					}
					if !c.alive {
						_ = child.Process.Kill()
						<-exited
						exited <- nil
					}
					seedProfileRunRows(t, st, tenant, ref, "run-lost")
					accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-lost", colRunLauncherUserID, req.User.String())
					seedRunLedger(t, st, tenant, "run-lost", id.String(),
						ledgerEntry{event: "stopped", observation: obsHandleLostUnconfirmed, launch: launch})

					got, err := m.RetirementStep().RetireUser(ctx, req)
					if err != nil {
						t.Fatal(err)
					}
					if c.alive || c.otherLaunch {
						if len(got.Blocking) != 1 || !strings.HasPrefix(got.Blocking[0], string(runKind)+":") {
							t.Fatalf("a run whose process may still run must hold this pass: %v", got.Blocking)
						}
						if _, err := os.Stat(home); err != nil {
							t.Fatalf("the home was removed while the run's process may still run: %v", err)
						}
					}
					if c.otherLaunch {
						if slices.ContainsFunc(listRunEvents(t, st, tenant, "run-lost"), func(e runEventDTO) bool { return e.Event == runEventProcessNotFound }) {
							t.Fatal("an identity of another launch settled the run")
						}
						// The control process runs until the test ends it: any exit within a
						// short wait is the removal's signal, reaped or not.
						select {
						case err := <-exited:
							exited <- err
							t.Fatalf("a process of another launch was ended: %v", err)
						case <-time.After(time.Second):
						}
						return
					}
					if c.alive {
						select {
						case <-exited:
							exited <- nil
						case <-time.After(10 * time.Second):
							t.Fatal("the removal did not end the run's process")
						}
						if got, err = m.RetirementStep().RetireUser(ctx, req); err != nil {
							t.Fatal(err)
						}
					}
					if len(got.Blocking) != 0 {
						t.Errorf("a run whose process is gone holds the removal: %v", got.Blocking)
					}
					if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("the person's login home is still on disk: %v", err)
					}
					if row := acctRow(t, m, tenant, ref); row.String(colPPState) != ProfileRetired {
						t.Errorf("the person's own account = %q, want retired", row.String(colPPState))
					}
					events := listRunEvents(t, st, tenant, "run-lost")
					found := slices.IndexFunc(events, func(e runEventDTO) bool { return e.Event == runEventProcessNotFound })
					if found < 0 {
						t.Fatalf("the run's ledger does not record the absence: %+v", events)
					}
					if e := events[found]; e.TerminalObservation != obsProcessNotFound || e.Detail != processNotFoundDetail ||
						e.RetiredRuntimeLaunchID != launch.String() || e.FromState != stateStopped || e.ToState != stateStopped {
						t.Errorf("the absence is recorded as %+v", e)
					}
					// The session's record is kept and reads settled for everyone.
					rec := runRecord(t, st, tenant, "run-lost")
					if rec.String(colState) != stateStopped || rec.Int(colLastEventSeq) != events[found].Seq {
						t.Errorf("the run's record after the removal: state %q, last event %d", rec.String(colState), rec.Int(colLastEventSeq))
					}
					// A further pass records nothing again.
					if again, err := m.RetirementStep().RetireUser(ctx, req); err != nil || len(again.Blocking) != 0 {
						t.Errorf("a repeated pass = %+v, %v", again, err)
					}
					if n := len(listRunEvents(t, st, tenant, "run-lost")); n != len(events) {
						t.Errorf("a repeated pass appended %d events", n-len(events))
					}
				})
			}
		})
	}
}
