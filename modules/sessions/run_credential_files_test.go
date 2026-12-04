// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// No secret of a run is left on disk (CS-03): a run's GitHub read token
// and its package registry token are 0600 files under <data>/run/<run ref> for the life of
// the run. They go when the run ends, and the next start of the engine removes what a
// killed engine left before any session is restored.

const runTokenEngineEnv = "OLIVARES_TEST_RUN_TOKEN_ENGINE"

// runCredentialHarness is a module whose runs get both kinds of credential file under
// dataDir: the read token of git_read and the npm configuration of the profile's registries.
func runCredentialHarness(t *testing.T, dataDir, repoURL string) (*Module, model.TenantID, *fakeRunner, *fakeGitRead) {
	t.Helper()
	return runCredentialHarnessAt(t, ":memory:", dataDir, repoURL)
}

func runCredentialHarnessAt(t *testing.T, dsn, dataDir, repoURL string) (*Module, model.TenantID, *fakeRunner, *fakeGitRead) {
	t.Helper()
	vault := newFakeVault()
	fr := &fakeRunner{}
	m, _, tenant, _ := newRuntimeHarnessAt(t, dsn, WithRunner(fr), WithCredentialSource(staticCred()), WithProviderSecretVault(vault),
		WithClaudeHookPEP(dataDir, "/bin/true"), WithLaunchGate(&spyGate{inner: LaunchDecision{Allowed: true}}))
	stopModuleAtCleanup(t, m)
	vault.values[tenant.String()+"|env/npm-acme"] = registryCanary
	src := newFakeGitRead(repoURL)
	m.GitRead, m.GitReadDataDir = src, dataDir
	declareRegistries(t, m, tenant, []SessionRegistry{acmeRegistry}, nil)
	return m, tenant, fr, src
}

// runCredentialFiles are the credential files and broker directories of one run.
func runCredentialFiles(dataDir, runRef string) []string {
	var found []string
	for _, pattern := range []string{"git-credential-*", "npmrc-*", "cred-*"} {
		matches, _ := filepath.Glob(filepath.Join(dataDir, "run", runRef, pattern))
		found = append(found, matches...)
	}
	return found
}

// TestRunCredentialFilesAreRemovedAtRunEnd: whether the person stops the session or its
// tool exits by itself, the run's read token and registry token files are gone.
func TestRunCredentialFilesAreRemovedAtRunEnd(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"stopped", "exited"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			dataDir := t.TempDir()
			m, tenant, fr, src := runCredentialHarness(t, dataDir, "https://github.com/acme/widgets.git")
			dto, err := createProfiledTestRun(t, m, ctx, tenant, gitReadParams(true))
			if err != nil {
				t.Fatalf("launch with git_read on a profile with registries: %v", err)
			}
			if got := runCredentialFiles(dataDir, dto.RunRef); len(got) != 2 {
				t.Fatalf("credential files while the run is live = %v, want the read token and the npm configuration", got)
			}
			switch end {
			case "stopped":
				if _, err := m.stopRun(ctx, tenant, dto.RunRef, actorU, actorKindU); err != nil {
					t.Fatal(err)
				}
			case "exited":
				fr.lastProc().finish(0)
			}
			src.awaitRelease(t)
			waitFor(t, "the run's credential files removed", func() bool { return len(runCredentialFiles(dataDir, dto.RunRef)) == 0 })
		})
	}
}

// TestNoRunTokenSurvivesEngineKill: an engine killed with signal 9 runs none of its
// cleanup, so its live run's token files stay on disk. The next engine on the same data
// directory removes them, and the broker directory beside them, before it restores any
// session.
func TestNoRunTokenSurvivesEngineKill(t *testing.T) {
	if dataDir := os.Getenv(runTokenEngineEnv); dataDir != "" {
		// The engine: it launches a run with both tokens, says so, and waits to be killed.
		m, tenant, _, _ := runCredentialHarnessAt(t, filepath.Join(dataDir, "engine.db"), dataDir, "https://github.com/acme/widgets.git")
		dto, err := createProfiledTestRun(t, m, context.Background(), tenant, gitReadParams(true))
		if err != nil {
			t.Fatalf("launch: %v", err)
		}
		fmt.Println("launched " + dto.RunRef)
		time.Sleep(testHangBound)
		t.Fatal("the engine was not killed")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	child := exec.Command(self, "-test.run=^TestNoRunTokenSurvivesEngineKill$", "-test.count=1")
	child.Env = append(os.Environ(), runTokenEngineEnv+"="+dataDir)
	var engineLog strings.Builder
	child.Stderr = &engineLog
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	launched := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if ref, ok := strings.CutPrefix(scanner.Text(), "launched "); ok {
				launched <- ref
			}
		}
		close(launched)
	}()
	var runRef string
	select {
	case ref, ok := <-launched:
		if !ok {
			_ = child.Wait()
			t.Fatalf("the engine did not launch its run:\n%s", engineLog.String())
		}
		runRef = ref
	case <-time.After(testHangBound):
		t.Fatalf("the engine did not launch its run in time:\n%s", engineLog.String())
	}
	if got := runCredentialFiles(dataDir, runRef); len(got) != 2 {
		t.Fatalf("credential files while the run is live = %v, want the read token and the npm configuration", got)
	}
	if err := child.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	left := runCredentialFiles(dataDir, runRef)
	if len(left) != 2 {
		t.Fatalf("after the kill: %v, want both token files still there (a killed engine cleans nothing)", left)
	}
	// The Business credential broker keeps a run's sockets and short-lived certificates in a
	// cred-* directory of the same run directory; it goes the same way.
	broker := filepath.Join(dataDir, "run", runRef, "cred-1234")
	if err := os.MkdirAll(broker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broker, "deploy.cert"), []byte("broker-certificate"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The next engine names its children's temporary root, as boot does: the lock it holds is
	// that root's, the one every engine on this data directory holds while it serves, and opens
	// the killed engine's store so the sweep can bind the run's account to its row before removing it.
	confine.UseChildTempRoot(filepath.Join(dataDir, "tool-tmp"))
	t.Cleanup(func() { confine.UseChildTempRoot("") })
	m := New(WithSessionWorkspaceRoot(t.TempDir()), confinedAsBoot(t), WithRunner(&fakeRunner{}),
		WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()),
		WithClaudeHookPEP(dataDir, "/bin/true"), WithLaunchGate(&spyGate{inner: LaunchDecision{Allowed: true}}))
	st, err := engine.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dataDir, "engine.db"), Debug: true}, m.RegisterSchema)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m.UseData(api.NewModuleData(st))
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	bindStoreStanding(m, st)
	m.GitRead, m.GitReadDataDir = newFakeGitRead("https://github.com/acme/widgets.git"), dataDir
	stopModuleAtCleanup(t, m)
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("the next engine's start: %v", err)
	}
	if got := runCredentialFiles(dataDir, runRef); len(got) != 0 {
		t.Fatalf("after the next start, the killed engine's run still has %v on disk", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "run")); err != nil {
		t.Fatalf("the runs directory itself must stay: %v", err)
	}
}
