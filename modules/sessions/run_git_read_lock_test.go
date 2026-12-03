// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// readControlBound is how long an interrupt or an input may wait for the run's control
// lock while a Git read of the same run is in flight.
const readControlBound = 200 * time.Millisecond

// controlsProceed asserts that an interrupt and an input for the run take the control
// lock within readControlBound. Their answers (a stopped run refuses both) do not
// matter here; a wait that ran into its deadline does.
func controlsProceed(t *testing.T, m *Module, tenant model.TenantID, runRef string) {
	t.Helper()
	for _, control := range []struct {
		name string
		do   func(ctx context.Context) error
	}{
		{"interrupt", func(ctx context.Context) error {
			_, err := m.interruptRun(ctx, tenant, runRef, "tester", "user")
			return err
		}},
		{"input", func(ctx context.Context) error {
			return m.sendInput(ctx, tenant, runRef, []byte("next turn\n"))
		}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		start := time.Now()
		err := control.do(ctx)
		took := time.Since(start)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) || took > readControlBound {
			t.Errorf("%s waited %v behind a Git read (err %v); want the control lock within %v", control.name, took, err, readControlBound)
		}
	}
}

// readLockFixture is a stopped run whose folder is a registered Git repository.
func readLockFixture(t *testing.T, org string) (*Module, *harness, string, model.TenantID) {
	t.Helper()
	repo := gitRepoFixture(t)
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, org)
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "read-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	return m, h, admin, tenant
}

// A Git status read in flight (the console's GET /runs/{ref}/git) does not hold the
// run's control lock: an interrupt and an input of the same run proceed.
func TestRunGitStatusReadDoesNotHoldControlLock(t *testing.T) {
	m, h, admin, tenant := readLockFixture(t, "git-read-lock")
	entered, unblock := make(chan struct{}), make(chan struct{})
	prev := runGitStatusRead
	runGitStatusRead = func(g sessionGit, ctx context.Context) (runGitStatus, error) {
		close(entered)
		<-unblock // a slow git status: the read stays in flight until the controls are measured
		return runGitStatus{}, errFolderNotGit
	}
	t.Cleanup(func() { runGitStatusRead = prev })
	done := make(chan int, 1)
	go func() {
		done <- h.do("GET", "/v1/m/sessions/runs/read-run/git", admin, tenantHdr(tenant)).code
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the Git status read never started")
	}
	controlsProceed(t, m, tenant, "read-run")
	close(unblock)
	if code := <-done; code != http.StatusOK {
		t.Fatalf("Git status read = %d, want 200", code)
	}
}

// The folder-diff reads' opener holds no control lock while a read is in flight.
func TestRunFolderDiffReadDoesNotHoldControlLock(t *testing.T) {
	m, _, _, tenant := readLockFixture(t, "diff-read-lock")
	_, release, err := m.openFolderGit(context.Background(), tenant, "read-run")
	if err != nil {
		t.Fatalf("open the folder's Git: %v", err)
	}
	defer release()
	controlsProceed(t, m, tenant, "read-run")
}
