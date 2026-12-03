// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type watchFakeHost struct {
	*fakeHost
	mu       sync.Mutex
	observed map[int]gp.PullRequestObservation
}

func (w *watchFakeHost) ObservePullRequest(_ context.Context, _ gp.Token, number int) (gp.PullRequestObservation, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	obs, ok := w.observed[number]
	if !ok {
		return gp.PullRequestObservation{}, gp.ErrItemNotFound
	}
	return obs, nil
}

func (w *watchFakeHost) setPR(number int, obs gp.PullRequestObservation) {
	w.mu.Lock()
	defer w.mu.Unlock()
	obs.Number = number
	w.observed[number] = obs
}

type fakeSessionRuns struct {
	mu      sync.Mutex
	owners  map[string]model.ID
	deleted map[string]bool
}

func (f *fakeSessionRuns) ReadRunWorkspacePath(_ context.Context, _ model.TenantID, _ model.ID, run string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleted[run] || f.owners[run].IsZero() {
		return "", store.ErrNotFound
	}
	return "/srv/work/" + run, nil
}

func (f *fakeSessionRuns) ReachesRun(_ context.Context, _ model.TenantID, _ model.ID, run string, person model.ID, _ func(context.Context) (bool, error)) (model.ID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	owner := f.owners[run]
	if f.deleted[run] || owner.IsZero() || owner != person {
		return "", store.ErrNotFound
	}
	return owner, nil
}

func (f *fakeSessionRuns) exists(_ context.Context, _ model.TenantID, _ model.ID, run string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.deleted[run] && !f.owners[run].IsZero(), nil
}

type watchFakeCustody struct {
	*fakeCustody
	watchHost *watchFakeHost
}

func (c *watchFakeCustody) OpenHost(ctx context.Context, tn model.TenantID, cb CredentialBinding, rb RepositoryBinding) (gp.Host, error) {
	_, err := c.fakeCustody.OpenHost(ctx, tn, cb, rb)
	return c.watchHost, err
}

func newWatchHarness(t *testing.T) (*harness, *watchFakeHost, *fakeSessionRuns, string) {
	t.Helper()
	h := newHarness(t)
	wh := &watchFakeHost{fakeHost: h.host, observed: map[int]gp.PullRequestObservation{}}
	h.custody.repoName = "acme/widgets"
	h.custody.webBase = "https://github.com"
	h.m.UseCustody(&watchFakeCustody{fakeCustody: h.custody, watchHost: wh})
	runRef := model.NewID().String()
	runs := &fakeSessionRuns{
		owners:  map[string]model.ID{runRef: userA},
		deleted: map[string]bool{},
	}
	h.m.UseSessions(runs)
	return h, wh, runs, runRef
}

func TestPRLinkUnlinkAndStackOrder(t *testing.T) {
	ctx := context.Background()
	h, wh, _, runRef := newWatchHarness(t)
	// Deliberately number the PRs out of stack order:
	// #12 (bottom): main <- feat/a
	// #9  (middle): feat/a <- feat/b
	// #15 (top):    feat/b <- feat/c
	wh.setPR(12, gp.PullRequestObservation{Title: "Layer 1", State: "open", HeadRef: "feat/a", BaseRef: "main", HeadSHA: shaBase, ChecksState: gp.ChecksPassed})
	wh.setPR(9, gp.PullRequestObservation{Title: "Layer 2", State: "open", Draft: true, HeadRef: "feat/b", BaseRef: "feat/a", HeadSHA: shaCommit, ChecksState: gp.ChecksPending})
	wh.setPR(15, gp.PullRequestObservation{Title: "Layer 3", State: "merged", HeadRef: "feat/c", BaseRef: "feat/b", HeadSHA: shaMerged, ChecksState: gp.ChecksPassed})

	res, err := h.m.LinkPullRequests(ctx, h.user(), h.ws, runRef, []PRRefInput{
		{URL: "https://github.com/acme/widgets/pull/15"},
		{URL: "https://github.com/acme/widgets/pull/9"},
		{Target: h.target.ID, Number: 12},
		{URL: "https://evil.example.com/other/repo/pull/1"},
	}, true)
	if err != nil {
		t.Fatalf("LinkPullRequests: %v", err)
	}
	if !reflect.DeepEqual(res.InvalidURLs, []string{"https://evil.example.com/other/repo/pull/1"}) {
		t.Fatalf("invalid_urls = %v, want the unapproved host URL", res.InvalidURLs)
	}
	gotNums := []int{res.Linked[0].Number, res.Linked[1].Number, res.Linked[2].Number}
	if !reflect.DeepEqual(gotNums, []int{12, 9, 15}) {
		t.Fatalf("stack order = %v, want bottom-to-top [12 9 15]", gotNums)
	}

	// Filter open includes draft (#9) and open (#12), excluding merged (#15).
	openList, err := h.m.ListSessionPullRequests(ctx, h.user(), h.ws, runRef, []string{"open"})
	if err != nil || len(openList) != 2 {
		t.Fatalf("open list = %+v (%v), want 2 open/draft PRs", openList, err)
	}

	// Cross-user (userB != sameLauncher) is refused.
	userB := h.caller(auth.KindUser, model.NewID(), model.NewID(), 1)
	if _, err := h.m.ListSessionPullRequests(ctx, userB, h.ws, runRef, nil); codeOf(err) != "not_found" {
		t.Fatalf("cross-user list err = %v, want not_found", err)
	}

	// Unlink merged PRs leaves the 2 open ones.
	removed, wasLinked, err := h.m.UnlinkPullRequests(ctx, h.user(), h.ws, runRef, nil, []string{"merged"})
	if err != nil || removed != 1 || !wasLinked {
		t.Fatalf("unlink merged = %d %t %v", removed, wasLinked, err)
	}
	remaining, err := h.m.ListSessionPullRequests(ctx, h.user(), h.ws, runRef, nil)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("remaining after unlink = %+v (%v)", remaining, err)
	}
	h.balanced()
}

func TestPRWatchAutoWakesDeduplicatesPersistsAcrossPushesAndHonorsEmergencyStop(t *testing.T) {
	ctx := context.Background()
	h, wh, runs, runRef := newWatchHarness(t)

	var (
		mu        sync.Mutex
		wakes     [][]PRWatchEvent
		stoppedS7 bool
	)
	h.m.UsePRWatch(PRWatchHooks{
		IsEmergencyStopped: func(context.Context, model.TenantID, string) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return stoppedS7, nil
		},
		RunExists: runs.exists,
		WakeSession: func(_ context.Context, _ model.TenantID, _ model.ID, gotRun string, events []PRWatchEvent) error {
			if gotRun != runRef {
				t.Errorf("woke wrong run %q, want %q", gotRun, runRef)
			}
			mu.Lock()
			wakes = append(wakes, events)
			mu.Unlock()
			return nil
		},
	})

	// Initial PR state: checks pending, 1 existing old comment that must NOT trigger wakeup.
	wh.setPR(42, gp.PullRequestObservation{
		Title:          "Feat W2B",
		State:          "open",
		HeadRef:        "olivares/w2b",
		BaseRef:        "main",
		HeadSHA:        shaBase,
		MergeableKnown: true,
		Conflict:       false,
		ChecksState:    gp.ChecksPending,
		Comments:       []gp.PullRequestComment{{ID: "ic:1", Author: "old", BodyExcerpt: "old comment"}},
	})

	watched, err := h.m.WatchPullRequest(ctx, h.user(), h.ws, runRef, PRRefInput{URL: "https://github.com/acme/widgets/pull/42"}, nil)
	if err != nil || !watched.Watching {
		t.Fatalf("WatchPullRequest = %+v, %v", watched, err)
	}

	// Sweep while still pending -> 0 wakeups.
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 0 {
		t.Fatalf("unexpected wakeup while pending: %+v", wakes)
	}

	// Transition 1: CI check fails -> wakes once, second sweep is deduplicated.
	wh.setPR(42, gp.PullRequestObservation{
		Title:          "Feat W2B",
		State:          "open",
		HeadRef:        "olivares/w2b",
		BaseRef:        "main",
		HeadSHA:        shaBase,
		MergeableKnown: true,
		ChecksState:    gp.ChecksFailed,
		FailedChecks:   []string{"unit-tests"},
		Comments:       []gp.PullRequestComment{{ID: "ic:1", Author: "old", BodyExcerpt: "old comment"}},
	})
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 || len(wakes[0]) != 1 || wakes[0][0].Kind != PRWatchEventCheckFailed {
		t.Fatalf("after check failure wakes = %+v", wakes)
	}
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 {
		t.Fatalf("duplicate check_failed fired on same SHA: %+v", wakes)
	}

	// Engage S7 emergency stop while a new push (shaCommit) passes checks + adds review + merge conflict:
	// sweep must pause without losing any of the transitions!
	mu.Lock()
	stoppedS7 = true
	mu.Unlock()
	wh.setPR(42, gp.PullRequestObservation{
		Title:          "Feat W2B",
		State:          "open",
		HeadRef:        "olivares/w2b",
		BaseRef:        "main",
		HeadSHA:        shaCommit,
		MergeableKnown: true,
		Conflict:       true,
		ChecksState:    gp.ChecksPassed,
		Reviews:        []gp.PullRequestReview{{ID: "rv:10", Author: "fran", State: "APPROVED", SubmittedAt: time.Now()}},
		Comments: []gp.PullRequestComment{
			{ID: "ic:1", Author: "old", BodyExcerpt: "old comment"},
			{ID: "ic:2", Author: "fran", BodyExcerpt: "Rebase main and merge"},
		},
	})
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 {
		t.Fatalf("wakeup fired during S7 emergency stop: %+v", wakes)
	}

	// Lift S7 emergency stop -> all 4 new transitions on shaCommit deliver in one wakeup batch!
	mu.Lock()
	stoppedS7 = false
	mu.Unlock()
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 2 {
		t.Fatalf("expected wakeup after S7 lift, got %d batches", len(wakes))
	}
	var gotKinds []string
	for _, ev := range wakes[1] {
		gotKinds = append(gotKinds, ev.Kind)
	}
	wantKinds := []string{
		PRWatchEventChecksPassed,
		PRWatchEventMergeConflict,
		PRWatchEventReviewOrComment,
		PRWatchEventReviewOrComment,
	}
	if !reflect.DeepEqual(gotKinds, wantKinds) {
		t.Fatalf("wakeup event kinds = %v, want %v", gotKinds, wantKinds)
	}

	// Deleting the session run cleans up the watch row on the next sweep.
	runs.mu.Lock()
	runs.deleted[runRef] = true
	runs.mu.Unlock()
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := h.m.data.View(ctx, h.tenant, func(sc store.Scope) error {
		recs, lerr := listAll(ctx, sc, kindPRWatch, eq("watching", true))
		remaining = len(recs)
		return lerr
	}); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("deleted run kept %d active PR watches", remaining)
	}
	h.balanced()
}

func TestPRUnwatchStopsFurtherWakeupsWhileKeepingLink(t *testing.T) {
	ctx := context.Background()
	h, wh, runs, runRef := newWatchHarness(t)
	wokeCount := 0
	h.m.UsePRWatch(PRWatchHooks{
		RunExists: runs.exists,
		WakeSession: func(context.Context, model.TenantID, model.ID, string, []PRWatchEvent) error {
			wokeCount++
			return nil
		},
	})
	wh.setPR(5, gp.PullRequestObservation{Title: "Quick fix", State: "open", HeadRef: "olivares/fix", BaseRef: "main", HeadSHA: shaBase, ChecksState: gp.ChecksPending})
	if _, err := h.m.WatchPullRequest(ctx, h.user(), h.ws, runRef, PRRefInput{Target: h.target.ID, Number: 5}, nil); err != nil {
		t.Fatal(err)
	}
	wasWatching, err := h.m.UnwatchPullRequest(ctx, h.user(), h.ws, runRef, PRRefInput{Target: h.target.ID, Number: 5}, false)
	if err != nil || !wasWatching {
		t.Fatalf("UnwatchPullRequest = %t, %v", wasWatching, err)
	}
	wh.setPR(5, gp.PullRequestObservation{Title: "Quick fix", State: "open", HeadRef: "olivares/fix", BaseRef: "main", HeadSHA: shaBase, ChecksState: gp.ChecksFailed, FailedChecks: []string{"lint"}})
	if err := h.m.SweepWatchedPullRequests(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if wokeCount != 0 {
		t.Fatalf("unwatched PR still woke session %d times", wokeCount)
	}
	list, err := h.m.ListSessionPullRequests(ctx, h.user(), h.ws, runRef, nil)
	if err != nil || len(list) != 1 || list[0].Watching {
		t.Fatalf("unwatched PR link state = %+v (%v)", list, err)
	}
	h.balanced()
}
