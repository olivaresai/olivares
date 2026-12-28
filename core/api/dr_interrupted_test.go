// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A scheduled backup the server's stop, or its end without warning, cut short: its outcome is
// recorded, it runs again once, and no two nodes run it.

// drDue is an instant at which the default schedule (02:00 every day) is due; drAfter is d later.
var drDue = time.Date(2026, 10, 28, 2, 1, 0, 0, time.UTC)

func drAfter(d time.Duration) time.Time { return drDue.Add(d) }

// drNode is a server over st whose backups call during(ctx) in their middle, after the store's
// snapshot and before the bundle is published.
func drNode(t *testing.T, dir string, st store.Store, during func(context.Context)) *harness {
	t.Helper()
	return newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: st}, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite",
			TreeSources: func(ctx context.Context, _ string, _ []dr.KeyRef, _ *dr.LicenseCustody) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
				during(ctx)
				return nil, nil, dr.Masking{}, nil
			}}
	})
}

func drBundles(t *testing.T, dir string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, "backups", "*.drbundle"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// wantLastRun reads the schedule as the console and `olivares dr status` do.
func wantLastRun(t *testing.T, h *harness, admin, status, reason, says string) {
	t.Helper()
	r := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("GET schedule = %d %s", r.code, r.raw)
	}
	gotReason, _ := r.body["last_run_failure_reason"].(string)
	gotError, _ := r.body["last_run_error"].(string)
	if r.body["last_run_status"] != status || gotReason != reason || !strings.Contains(gotError, says) || (says == "" && gotError != "") {
		t.Fatalf("last run = %v, reason %q, error %q; want %s, reason %q, error naming %q", r.body["last_run_status"], gotReason, gotError, status, reason, says)
	}
}

// wantRun evaluates the schedule at now and says whether a backup must have completed.
func wantRun(t *testing.T, h *harness, now time.Time, want bool) {
	t.Helper()
	ran, err := h.srv.RunDueScheduledBackup(context.Background(), now)
	if err != nil || ran != want {
		t.Fatalf("schedule at %s: ran %v, error %v; want ran %v", now.Format(time.RFC3339), ran, err, want)
	}
}

func TestAScheduledBackupThatAStopCutShortRunsAgainOnce(t *testing.T) {
	dir := t.TempDir()
	st := openDRStore(t, dir)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stopped := drNode(t, dir, st, func(context.Context) { stop() })
	admin := stopped.adminLogin()
	if ran, err := stopped.srv.RunDueScheduledBackup(ctx, drDue); err == nil || ran {
		t.Fatalf("a backup the stop cut short: ran %v, error %v; want an error", ran, err)
	}
	if got := drBundles(t, dir); len(got) != 0 {
		t.Fatalf("a backup the stop cut short left %v", got)
	}

	var runs atomic.Int32
	next := drNode(t, dir, st, func(context.Context) { runs.Add(1) })
	wantLastRun(t, next, admin, "failed", "interrupted", "it runs again once")
	wantRun(t, next, drAfter(9*time.Minute), true)
	wantLastRun(t, next, admin, "completed", "", "")
	wantRun(t, next, drAfter(10*time.Minute), false)
	if got := drBundles(t, dir); len(got) != 1 || runs.Load() != 1 {
		t.Fatalf("after the start: %d runs and bundles %v, want one of each", runs.Load(), got)
	}
}

// A backup that ends the server each time (one that uses up its memory) must not do it at every
// start: the second try is the last one until the next scheduled time, which gets its own.
func TestAScheduledBackupCutShortTwiceWaitsForItsNextTime(t *testing.T) {
	dir := t.TempDir()
	st := openDRStore(t, dir)
	var runs atomic.Int32
	stopping := func() (*harness, func(now time.Time)) {
		ctx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		h := drNode(t, dir, st, func(context.Context) { runs.Add(1); stop() })
		return h, func(now time.Time) {
			t.Helper()
			if ran, err := h.srv.RunDueScheduledBackup(ctx, now); err == nil || ran {
				t.Fatalf("a backup the stop cut short: ran %v, error %v; want an error", ran, err)
			}
		}
	}
	first, cutShort := stopping()
	admin := first.adminLogin()
	cutShort(drDue)
	second, cutShort := stopping()
	cutShort(drAfter(5 * time.Minute))
	wantLastRun(t, second, admin, "failed", "interrupted", "the next one runs at its scheduled time")

	third, cutShort := stopping()
	wantRun(t, third, drAfter(10*time.Minute), false)
	if got := runs.Load(); got != 2 {
		t.Fatalf("the interrupted backup started %d times, want 2", got)
	}
	cutShort(drAfter(24 * time.Hour))
	wantLastRun(t, third, admin, "failed", "interrupted", "it runs again once")
}

const drKilledServerDir = "OLIVARES_TEST_DR_KILLED_SERVER_DIR"

func TestAScheduledBackupOfAKilledServerIsRecognizedAndRunsAgainOnce(t *testing.T) {
	if dir := os.Getenv(drKilledServerDir); dir != "" {
		// The server that is killed: its backup stops here until the process ends.
		h := drNode(t, dir, openDRStore(t, dir), func(context.Context) {
			if err := os.WriteFile(filepath.Join(dir, "in-backup"), nil, 0o600); err != nil {
				t.Error(err)
			}
			time.Sleep(10 * time.Minute)
		})
		_, err := h.srv.RunDueScheduledBackup(context.Background(), drDue)
		t.Fatalf("the backup of the server to kill ended: %v", err)
	}

	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), drKilledServerDir+"="+dir)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-ended })
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "in-backup")); err == nil {
			break
		}
		select {
		case <-ended:
			t.Fatalf("the server to kill ended by itself:\n%s", out.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the server to kill did not reach the middle of its backup")
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-ended

	var runs atomic.Int32
	h := drNode(t, dir, openDRStore(t, dir), func(context.Context) { runs.Add(1) })
	admin := h.adminLogin()
	wantLastRun(t, h, admin, "running", "", "")
	// The first pass of the server's start.
	if err := h.srv.SeedDefaultBackupSchedule(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantLastRun(t, h, admin, "failed", "interrupted", "ended without warning")
	wantRun(t, h, drAfter(9*time.Minute), false) // not yet: drInterruptedSettle
	h.srv.InterruptedRunsSettledForTest()
	wantRun(t, h, drAfter(10*time.Minute), true)
	wantLastRun(t, h, admin, "completed", "", "")
	wantRun(t, h, drAfter(11*time.Minute), false)
	if got := drBundles(t, dir); len(got) != 1 || runs.Load() != 1 {
		t.Fatalf("after the start: %d runs and bundles %v, want one of each", runs.Load(), got)
	}
}

// drClusterNode is one node's view of a store that two share: only the leader writes, and the
// store itself knows who leads (fenced) before the node's own memory does (leader).
type drClusterNode struct {
	store.Store
	flippableElector
	fenced atomic.Bool
}

var errDRStandby = errors.New("standby")

func (n *drClusterNode) Leader() store.LeaderElector { return n }

func (n *drClusterNode) FencedEpoch(context.Context) (uint64, error) {
	if n.fenced.Load() || !n.Active() {
		return 0, errDRStandby
	}
	return 1, nil
}

func (n *drClusterNode) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if !n.Active() {
		return errDRStandby
	}
	return n.Store.Mutate(ctx, tenant, fn)
}

func TestTwoNodesNeverRunTheSameScheduledBackup(t *testing.T) {
	dir := t.TempDir()
	st := openDRStore(t, dir)
	oldLeader, newLeader := &drClusterNode{Store: st}, &drClusterNode{Store: st}
	oldLeader.leader.Store(true)

	var canceled, runs atomic.Int32
	a := drNode(t, dir, oldLeader, func(ctx context.Context) {
		oldLeader.leader.Store(false) // its session with the database is gone, the process is not
		select {
		case <-ctx.Done():
			canceled.Add(1)
		case <-time.After(20 * time.Second):
		}
	})
	b := drNode(t, dir, newLeader, func(context.Context) { runs.Add(1) })
	if ran, err := a.srv.RunDueScheduledBackup(context.Background(), drDue); err == nil || ran {
		t.Fatalf("the node that lost its leadership: ran %v, error %v; want an error", ran, err)
	}
	if canceled.Load() != 1 {
		t.Fatal("the node that lost its leadership went on with the backup")
	}
	if got := drBundles(t, dir); len(got) != 0 {
		t.Fatalf("the node that lost its leadership published %v", got)
	}

	newLeader.leader.Store(true)
	admin := b.adminLogin()
	wantRun(t, b, drAfter(time.Minute), false) // it finds the run and gives the other node time to end it
	wantLastRun(t, b, admin, "failed", "interrupted", "it runs again once")
	b.srv.InterruptedRunsSettledForTest()
	wantRun(t, b, drAfter(2*time.Minute), true)
	wantRun(t, b, drAfter(3*time.Minute), false)
	if got := drBundles(t, dir); len(got) != 1 || runs.Load() != 1 {
		t.Fatalf("the new leader: %d runs and bundles %v, want one of each", runs.Load(), got)
	}
}

// A node that was frozen during its backup wakes up believing it leads. The database says
// otherwise, and is asked before the bundle is published.
func TestAFrozenNodePublishesNoScheduledBackup(t *testing.T) {
	dir := t.TempDir()
	node := &drClusterNode{Store: openDRStore(t, dir)}
	node.leader.Store(true)
	h := drNode(t, dir, node, func(context.Context) { node.fenced.Store(true) })
	if ran, err := h.srv.RunDueScheduledBackup(context.Background(), drDue); err == nil || ran || !strings.Contains(err.Error(), errDRStandby.Error()) {
		t.Fatalf("a frozen node: ran %v, error %v; want the store's refusal", ran, err)
	}
	if got := drBundles(t, dir); len(got) != 0 {
		t.Fatalf("a frozen node published %v", got)
	}
	if got := drSystemLedger(t, h, "dr.backup.created"); len(got) != 0 {
		t.Fatalf("a frozen node recorded a backup it did not publish: %+v", got)
	}
}
