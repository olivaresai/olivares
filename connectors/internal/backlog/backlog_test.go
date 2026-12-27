// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package backlog

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

// engine takes nothing until it is open, like a server that a collector has lost.
type engine struct {
	open chan struct{}

	mu    sync.Mutex
	taken []model.Observation
}

func newEngine() *engine { return &engine{open: make(chan struct{})} }

func (e *engine) Emit(ctx context.Context, obs model.Observation) error {
	select {
	case <-e.open:
	case <-ctx.Done():
		return ctx.Err()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.taken = append(e.taken, obs)
	return nil
}

// got returns the edges that arrived, by number, and the findings.
func (e *engine) got(t *testing.T) (edges []int, findings []model.FindingReport) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, obs := range e.taken {
		switch o := obs.(type) {
		case model.FindingReport:
			findings = append(findings, o)
		case model.EdgeObservation:
			var n int
			if _, err := fmt.Sscanf(o.ResourceRef, "edge-%d", &n); err != nil {
				t.Fatalf("unexpected edge %q", o.ResourceRef)
			}
			edges = append(edges, n)
		}
	}
	return edges, findings
}

// report emits n numbered edges, and fails when one of them has to wait.
func report(t *testing.T, s *Sink, n int) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range n {
			if err := s.Emit(context.Background(), model.EdgeObservation{ResourceRef: fmt.Sprintf("edge-%d", i)}); err != nil {
				t.Errorf("Emit %d: %v", i, err)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Emit waited for an engine that takes nothing")
	}
}

func checkLoss(t *testing.T, findings []model.FindingReport, lost int) {
	t.Helper()
	if len(findings) != 1 {
		t.Fatalf("findings = %+v, want the one that tells the loss", findings)
	}
	f := findings[0]
	if want := fmt.Sprintf("%d observation(s) lost", lost); !strings.HasPrefix(f.Title, want) {
		t.Errorf("title = %q, want it to begin %q", f.Title, want)
	}
	if f.Kind != "self_audit" || f.Severity != model.SeverityHigh || f.SubjectKind != "connector" || f.SubjectRef != "olivares.test" {
		t.Errorf("loss = %+v, want a high self_audit finding of the connector olivares.test", f)
	}
}

func TestEmitDropsWhatDoesNotFitAndCloseTellsIt(t *testing.T) {
	e := newEngine()
	s := start(e, "olivares.test", 4, time.Hour, time.Minute)
	report(t, s, 10)
	close(e.open)
	s.Close()

	edges, findings := e.got(t)
	// The first four fit in the queue. One more does once the first is on its way to the engine,
	// and by then any number of the others may have been dropped.
	n := len(edges)
	if n < 4 || n > 5 || !slices.Equal(edges[:4], []int{0, 1, 2, 3}) || edges[n-1] < n-1 {
		t.Fatalf("edges = %v, want the first four and at most one later one, in order", edges)
	}
	checkLoss(t, findings, 10-len(edges))
}

func TestLossIsToldOnceWhileTheSourceRuns(t *testing.T) {
	e := newEngine()
	s := start(e, "olivares.test", 4, 10*time.Millisecond, time.Minute)
	report(t, s, 10)
	close(e.open)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, findings := e.got(t); len(findings) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the loss was not told while the source ran")
		}
	}
	s.Close()
	edges, findings := e.got(t)
	checkLoss(t, findings, 10-len(edges))
}

func TestCloseHandsOverTheQueueAndTellsNoLoss(t *testing.T) {
	e := newEngine()
	s := New(e, "olivares.test")
	report(t, s, 5000)
	close(e.open)
	s.Close()
	edges, findings := e.got(t)
	if len(edges) != 5000 || len(findings) != 0 {
		t.Errorf("got %d edges and findings %+v, want all 5000 edges and no finding", len(edges), findings)
	}
	report(t, s, 1) // a handler that outlived the shutdown
}

func TestCloseGivesUpOnAnEngineThatTakesNothing(t *testing.T) {
	s := start(newEngine(), "olivares.test", 4, time.Hour, 20*time.Millisecond)
	report(t, s, 10)
	closed := make(chan struct{})
	go func() { defer close(closed); s.Close() }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close waits for an engine that takes nothing")
	}
}
