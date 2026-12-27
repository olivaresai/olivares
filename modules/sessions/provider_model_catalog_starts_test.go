// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// heldCatalogRunner counts the reads of Claude Code's model list (each begins with its sign-in
// status) and holds the first one until release closes, so every start asked for meanwhile
// finds it running.
type heldCatalogRunner struct {
	launchSpeedRunner
	entered chan struct{} // closes when the first read launched its tool
	release chan struct{}

	mu    sync.Mutex
	reads int
}

func (r *heldCatalogRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if len(spec.Args) > 0 && spec.Args[0] == "auth" {
		r.mu.Lock()
		r.reads++
		first := r.reads == 1
		r.mu.Unlock()
		if first {
			close(r.entered)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-r.release:
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.launchSpeedRunner.Launch(ctx, spec)
}

func (r *heldCatalogRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

// fastModeStarts asks for n fast-mode sessions of one account home with no model list cached:
// the first under ctx, the others once its read of the list runs. The read is released after the
// others had a second to reach it. It returns each start's error, the first start's first.
func fastModeStarts(ctx context.Context, t *testing.T, signed bool, n int, meanwhile func()) (errs []error, reads int) {
	t.Helper()
	r := &heldCatalogRunner{
		launchSpeedRunner: launchSpeedRunner{fakeRunner: &fakeRunner{initSID: "fast-together"}, catalog: &catalogToolPeer{
			t: t, signed: signed, claudeModels: []map[string]any{{"value": "default", "supportsFastMode": true}}}},
		entered: make(chan struct{}), release: make(chan struct{}),
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(r))
	m.UseExecutionEnvironmentRef(testEnvRef)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	enabled := true
	errs = make([]error, n)
	var done sync.WaitGroup
	start := func(ctx context.Context, i int) {
		done.Go(func() {
			_, errs[i] = m.createRun(ctx, tenant, CreateRunParams{ProviderProfileRef: prof.Ref, FastMode: &enabled,
				Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser})
		})
	}
	start(ctx, 0)
	<-r.entered
	for i := 1; i < n; i++ {
		start(context.Background(), i)
	}
	time.Sleep(time.Second)
	meanwhile()
	close(r.release)
	done.Wait()
	return errs, r.count()
}

// Fast-mode starts asked for together after the engine started, or after the list was dropped,
// read Claude Code's model list once between them, whoever they are for.
func TestFastModeStartsTogetherReadTheModelListOnce(t *testing.T) {
	errs, reads := fastModeStarts(context.Background(), t, true, 8, func() {})
	for i, err := range errs {
		if err != nil {
			t.Errorf("start %d: %v", i, err)
		}
	}
	if reads != 1 {
		t.Fatalf("8 starts read the model list %d times, want once", reads)
	}
}

// A read the tool fails answers every start that waited for it: they do not each ask again, one
// behind the other.
func TestFastModeStartsShareAFailedModelListRead(t *testing.T) {
	errs, reads := fastModeStarts(context.Background(), t, false, 8, func() {})
	for i, err := range errs {
		var refusal *runErr
		if !errors.As(err, &refusal) || refusal.status != http.StatusServiceUnavailable {
			t.Errorf("start %d answered %v, want 503", i, err)
		}
	}
	// A start that reached the list only after the read ended asks for itself.
	if reads >= 8 {
		t.Fatalf("8 starts repeated a failed read %d times", reads)
	}
}

// The start that reads for the others may be given up: its end is its own, and another reads.
func TestAGivenUpFastModeStartDoesNotFailTheOthers(t *testing.T) {
	ctx, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	errs, reads := fastModeStarts(ctx, t, true, 8, giveUp)
	if errs[0] == nil {
		t.Error("the start that was given up answered as started")
	}
	for i, err := range errs[1:] {
		if err != nil {
			t.Errorf("start %d: %v", i+1, err)
		}
	}
	if reads != 2 {
		t.Fatalf("the model list was read %d times, want once given up and once for the others", reads)
	}
}
