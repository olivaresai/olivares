// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cliruntimetest

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
)

type p49Driver struct {
	kind       string
	launchSeq  atomic.Int64
	generation atomic.Int64
}

func p49NewDriver(kind string) *p49Driver {
	return &p49Driver{kind: kind}
}

func (d *p49Driver) Kind() string            { return d.kind }
func (d *p49Driver) OfficialProgram() string { return cliruntime.OfficialProgram(d.kind) }

func (d *p49Driver) Launch(_ context.Context, req cliruntime.LaunchRequest) (cliruntime.Session, error) {
	id := d.launchSeq.Add(1)
	conv := req.ResumeID
	if conv == "" {
		conv = "p49-conv-" + strconv.FormatInt(id, 10)
	}
	gen := d.generation.Add(1)
	s := p49NewSession(d.kind, conv, gen, 51000+int(id))
	s.appendFrame(cliruntime.StreamStdout, []byte(`{"type":"system","subtype":"init","session_id":"`+conv+`"}`))
	s.appendFrame(cliruntime.StreamStderr, []byte("p49-ready kind="+d.kind))
	return s, nil
}

type p49ResumerDriver struct {
	*p49Driver
	resumeCount atomic.Int64
}

func p49NewResumerDriver(kind string) *p49ResumerDriver {
	return &p49ResumerDriver{p49Driver: p49NewDriver(kind)}
}

func (d *p49ResumerDriver) Resume(ctx context.Context, req cliruntime.ResumeRequest) (cliruntime.Session, error) {
	if req.ConversationID == "" {
		return nil, cliruntime.ErrResumeRequired
	}
	d.resumeCount.Add(1)
	req.ResumeID = req.ConversationID
	return d.Launch(ctx, req.LaunchRequest)
}

type p49Subscriber struct {
	ch      chan cliruntime.Frame
	fromSeq int64
	closed  bool
}

type p49Session struct {
	kind   string
	ref    string
	conv   string
	gen    int64
	pid    int
	waitCh chan struct{}

	mu     sync.Mutex
	frames []cliruntime.Frame
	subs   map[*p49Subscriber]struct{}
	gone   bool
	result cliruntime.Result
	echo   int
}

func p49NewSession(kind, conv string, gen int64, pid int) *p49Session {
	return &p49Session{
		kind:   kind,
		ref:    fmt.Sprintf("%s-gen-%d", conv, gen),
		conv:   conv,
		gen:    gen,
		pid:    pid,
		waitCh: make(chan struct{}),
		subs:   make(map[*p49Subscriber]struct{}),
		result: cliruntime.Result{Generation: gen},
	}
}

func (s *p49Session) Ref() string            { return s.ref }
func (s *p49Session) ConversationID() string { return s.conv }
func (s *p49Session) Generation() int64      { return s.gen }
func (s *p49Session) PID() int               { return s.pid }

func (s *p49Session) appendFrame(stream string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone {
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	f := cliruntime.Frame{
		Seq:    int64(len(s.frames) + 1),
		Stream: stream,
		Data:   cp,
		At:     time.Now().UTC(),
	}
	s.frames = append(s.frames, f)
	for sub := range s.subs {
		if f.Seq >= sub.fromSeq && !sub.closed {
			select {
			case sub.ch <- f:
			default:
			}
		}
	}
}

func (s *p49Session) Send(ctx context.Context, line []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.gone {
		s.mu.Unlock()
		return cliruntime.ErrProcessGone
	}
	s.echo++
	n := s.echo
	s.mu.Unlock()

	s.appendFrame(cliruntime.StreamStdout, []byte(`{"type":"assistant","n":`+strconv.Itoa(n)+`,"len":`+strconv.Itoa(len(line))+`}`))
	s.appendFrame(cliruntime.StreamStderr, []byte("p49-stderr-"+strconv.Itoa(n)))
	return nil
}

func (s *p49Session) Attach(fromSeq int64) (<-chan cliruntime.Frame, func()) {
	sub := &p49Subscriber{
		ch:      make(chan cliruntime.Frame, 64),
		fromSeq: fromSeq,
	}
	s.mu.Lock()
	for _, f := range s.frames {
		if f.Seq >= fromSeq {
			sub.ch <- f
		}
	}
	if s.gone {
		sub.closed = true
		close(sub.ch)
	} else {
		s.subs[sub] = struct{}{}
	}
	s.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.subs, sub)
			if !sub.closed {
				sub.closed = true
				close(sub.ch)
			}
		})
	}
	return sub.ch, cancel
}

func (s *p49Session) Reconnect(fromSeq int64) (<-chan cliruntime.Frame, func(), error) {
	s.mu.Lock()
	gone := s.gone
	s.mu.Unlock()
	if gone {
		return nil, func() {}, cliruntime.ErrProcessGone
	}
	ch, cancel := s.Attach(fromSeq)
	return ch, cancel, nil
}

func (s *p49Session) Stop(_ context.Context) (cliruntime.Result, error) {
	s.mu.Lock()
	if !s.gone {
		s.gone = true
		s.result = cliruntime.Result{
			ExitCode:      0,
			ProcessExited: true,
			Generation:    s.gen,
		}
		for sub := range s.subs {
			if !sub.closed {
				sub.closed = true
				close(sub.ch)
			}
			delete(s.subs, sub)
		}
		close(s.waitCh)
	}
	res := s.result
	s.mu.Unlock()
	return res, nil
}

func (s *p49Session) Wait() (cliruntime.Result, error) {
	<-s.waitCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result, nil
}

func TestRunConformanceFullResumerP49(t *testing.T) {
	drv := p49NewResumerDriver(cliruntime.KindClaude)
	RunConformance(t, drv)
	if drv.resumeCount.Load() != 1 {
		t.Fatalf("expected Resume to be invoked once by conformance battery, got %d", drv.resumeCount.Load())
	}
}

func TestRunConformanceDriverOnlyNoResumeP49(t *testing.T) {
	drv := p49NewDriver(cliruntime.KindCodex)
	if _, ok := any(drv).(cliruntime.Resumer); ok {
		t.Fatal("p49Driver must not implement cliruntime.Resumer")
	}
	RunConformance(t, drv)
	if drv.launchSeq.Load() < 6 {
		t.Fatalf("expected at least 6 launches across base conformance subtests, got %d", drv.launchSeq.Load())
	}
}

func TestRunConformanceGrokKindP49(t *testing.T) {
	drv := p49NewResumerDriver(cliruntime.KindGrok)
	RunConformance(t, drv)
	if drv.generation.Load() < 8 {
		t.Fatalf("expected at least 8 generations across full conformance battery, got %d", drv.generation.Load())
	}
}

func TestWaitFrameMatchesAndClosesP49(t *testing.T) {
	ch := make(chan cliruntime.Frame, 4)
	ch <- cliruntime.Frame{Seq: 1, Stream: cliruntime.StreamStderr, Data: []byte("ignore")}
	ch <- cliruntime.Frame{Seq: 2, Stream: cliruntime.StreamStdout, Data: []byte("target")}
	close(ch)

	if !waitFrame(t, ch, time.Second, func(f cliruntime.Frame) bool {
		return f.Stream == cliruntime.StreamStdout && string(f.Data) == "target"
	}) {
		t.Fatal("waitFrame did not match expected stdout frame")
	}

	if waitFrame(t, ch, time.Second, func(cliruntime.Frame) bool { return true }) {
		t.Fatal("waitFrame returned true on drained closed channel")
	}

	openCh := make(chan cliruntime.Frame)
	if waitFrame(t, openCh, 20*time.Millisecond, func(cliruntime.Frame) bool { return true }) {
		t.Fatal("waitFrame returned true on silent channel before timeout")
	}
}

func TestConformanceHelpersConcurrentAttachP49(t *testing.T) {
	drv := p49NewDriver(cliruntime.KindClaude)
	conformAttachCursor(t, drv)
	conformReconnect(t, drv)
	conformProcessLoss(t, drv)
	conformStopExit(t, drv)

	ctx := context.Background()
	s, err := drv.Launch(ctx, cliruntime.LaunchRequest{})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer func() { _, _ = s.Stop(ctx) }()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ch, unsub := s.Attach(1)
			defer unsub()
			_ = s.Send(ctx, []byte("msg-"+strconv.Itoa(idx)))
			_ = waitFrame(t, ch, time.Second, func(f cliruntime.Frame) bool {
				return f.Seq >= 3
			})
		}(i)
	}
	wg.Wait()
}
