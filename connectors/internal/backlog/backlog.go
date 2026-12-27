// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package backlog keeps what a listening source is told until its engine takes it.
//
// A tool call waits for its hook, a request for the filter of its proxy and a session for its
// exporter, while the engine can be a server that a collector lost hours ago. None of them
// waits for it: an observation is queued, one that finds the queue full is dropped, and the
// engine is told how many those were when it takes observations again.
package backlog

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

const (
	// capacity is how many observations wait. A full queue takes some tens of megabytes.
	capacity = 1 << 16
	// lossEvery is how often the engine is told what was dropped since the last time.
	lossEvery = time.Minute
	// closeGrace is how long Close goes on with an engine that is slow or gone.
	closeGrace = 5 * time.Second
)

// Sink is an sdk.Sink whose Emit never waits. One goroutine hands the queue over in order, so
// the engine gets one call at a time.
type Sink struct {
	engine sdk.Sink
	source string
	queue  chan model.Observation
	lost   atomic.Int64

	stop   chan struct{} // closed by Close
	done   chan struct{} // closed when nothing more is handed over
	grace  time.Duration
	giveUp context.CancelFunc
}

var _ sdk.Sink = (*Sink)(nil)

// New returns the Sink of the named source. It hands over to engine until Close.
func New(engine sdk.Sink, source string) *Sink {
	return start(engine, source, capacity, lossEvery, closeGrace)
}

func start(engine sdk.Sink, source string, size int, tellEvery, grace time.Duration) *Sink {
	// Not the context of Gather: what is queued when the source stops is still handed over.
	ctx, giveUp := context.WithCancel(context.Background())
	s := &Sink{
		engine: engine,
		source: source,
		queue:  make(chan model.Observation, size),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
		grace:  grace,
		giveUp: giveUp,
	}
	go s.handOver(ctx, tellEvery)
	return s
}

// Emit queues obs, or counts it as lost when the queue is full. It returns at once and never
// fails, also after Close: a server that shuts down does not end a handler that outlives its
// grace.
func (s *Sink) Emit(_ context.Context, obs model.Observation) error {
	select {
	case s.queue <- obs:
	default:
		s.lost.Add(1)
	}
	return nil
}

// Close hands over what is queued and ends the Sink. When the engine still takes nothing after
// a few seconds, the rest is dropped.
func (s *Sink) Close() {
	close(s.stop)
	patience := time.AfterFunc(s.grace, s.giveUp)
	defer patience.Stop()
	<-s.done
	s.giveUp()
}

func (s *Sink) handOver(ctx context.Context, tellEvery time.Duration) {
	defer close(s.done)
	tell := time.NewTicker(tellEvery)
	defer tell.Stop()
	for {
		select {
		case obs := <-s.queue:
			_ = s.engine.Emit(ctx, obs)
		case <-tell.C:
			s.tellLoss(ctx)
		case <-s.stop:
			for len(s.queue) > 0 {
				_ = s.engine.Emit(ctx, <-s.queue)
			}
			s.tellLoss(ctx)
			return
		}
	}
}

// tellLoss reports what was dropped since the last report, as a source reports on itself. The
// security view keeps findings from high severity up, and a gap that nobody sees looks like an
// agent that did nothing.
func (s *Sink) tellLoss(ctx context.Context) {
	n := s.lost.Swap(0)
	if n == 0 {
		return
	}
	at := time.Now().UTC()
	_ = s.engine.Emit(ctx, model.FindingReport{
		Kind:        "self_audit",
		Severity:    model.SeverityHigh,
		SubjectKind: "connector",
		SubjectRef:  s.source,
		Title:       fmt.Sprintf("%d observation(s) lost: the server did not take them in time and the source's queue was full", n),
		DetailHash:  redact.Hash(fmt.Sprintf("backlog|%s|%d|%s", s.source, n, at)),
		OccurredAt:  at,
	})
}
