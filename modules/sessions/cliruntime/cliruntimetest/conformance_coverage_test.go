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

func TestWaitFrameMatchClosedAndTimeout(t *testing.T) {
	ch := make(chan cliruntime.Frame, 2)
	ch <- cliruntime.Frame{Seq: 1, Stream: cliruntime.StreamStderr, Data: []byte("err")}
	ch <- cliruntime.Frame{Seq: 2, Stream: cliruntime.StreamStdout, Data: []byte("ok")}
	if !waitFrame(t, ch, time.Second, func(f cliruntime.Frame) bool {
		return f.Stream == cliruntime.StreamStdout
	}) {
		t.Fatal("waitFrame() = false for matching frame, want true")
	}

	closedCh := make(chan cliruntime.Frame)
	close(closedCh)
	if waitFrame(t, closedCh, time.Second, func(cliruntime.Frame) bool { return true }) {
		t.Fatal("waitFrame() = true on closed channel, want false")
	}

	emptyCh := make(chan cliruntime.Frame)
	if waitFrame(t, emptyCh, 15*time.Millisecond, func(cliruntime.Frame) bool { return true }) {
		t.Fatal("waitFrame() = true on timeout, want false")
	}
}

type fakeConformanceDriver struct {
	seq atomic.Int64
	gen atomic.Int64
}

func (d *fakeConformanceDriver) Kind() string { return cliruntime.KindClaude }

func (d *fakeConformanceDriver) OfficialProgram() string {
	return cliruntime.OfficialProgram(cliruntime.KindClaude)
}

func (d *fakeConformanceDriver) Launch(_ context.Context, req cliruntime.LaunchRequest) (cliruntime.Session, error) {
	id := d.seq.Add(1)
	conv := req.ResumeID
	if conv == "" {
		conv = "conv-" + strconv.FormatInt(id, 10)
	}
	gen := d.gen.Add(1)
	s := &fakeConformanceSession{
		ref:    fmt.Sprintf("%s-gen-%d", conv, gen),
		conv:   conv,
		gen:    gen,
		pid:    30000 + int(id),
		notify: make(chan struct{}),
		waitCh: make(chan struct{}),
		result: cliruntime.Result{Generation: gen},
	}
	s.appendFrame(cliruntime.StreamStdout, []byte(`{"type":"system","session_id":"`+conv+`"}`))
	s.appendFrame(cliruntime.StreamStderr, []byte("ready"))
	return s, nil
}

func (d *fakeConformanceDriver) Resume(ctx context.Context, req cliruntime.ResumeRequest) (cliruntime.Session, error) {
	if req.ConversationID == "" {
		return nil, cliruntime.ErrResumeRequired
	}
	req.ResumeID = req.ConversationID
	return d.Launch(ctx, req.LaunchRequest)
}

type fakeConformanceSession struct {
	ref    string
	conv   string
	gen    int64
	pid    int
	mu     sync.Mutex
	frames []cliruntime.Frame
	notify chan struct{}
	gone   bool
	result cliruntime.Result
	waitCh chan struct{}
	echo   int
}

func (s *fakeConformanceSession) Ref() string            { return s.ref }
func (s *fakeConformanceSession) ConversationID() string { return s.conv }
func (s *fakeConformanceSession) Generation() int64      { return s.gen }
func (s *fakeConformanceSession) PID() int               { return s.pid }

func (s *fakeConformanceSession) appendFrame(stream string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := int64(len(s.frames) + 1)
	s.frames = append(s.frames, cliruntime.Frame{
		Seq:    seq,
		Stream: stream,
		Data:   data,
		At:     time.Now(),
	})
	close(s.notify)
	s.notify = make(chan struct{})
}

func (s *fakeConformanceSession) Send(ctx context.Context, _ []byte) error {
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

	s.appendFrame(cliruntime.StreamStdout, []byte("stdout-"+strconv.Itoa(n)))
	s.appendFrame(cliruntime.StreamStderr, []byte("stderr-"+strconv.Itoa(n)))
	return nil
}

func (s *fakeConformanceSession) Attach(fromSeq int64) (<-chan cliruntime.Frame, func()) {
	out := make(chan cliruntime.Frame, 16)
	stop := make(chan struct{})
	var once sync.Once
	cancel := func() { once.Do(func() { close(stop) }) }

	go func() {
		defer close(out)
		next := fromSeq
		if next < 1 {
			next = 1
		}
		for {
			s.mu.Lock()
			var batch []cliruntime.Frame
			for _, f := range s.frames {
				if f.Seq >= next {
					batch = append(batch, f)
				}
			}
			gone := s.gone
			ch := s.notify
			s.mu.Unlock()

			for _, f := range batch {
				select {
				case out <- f:
					next = f.Seq + 1
				case <-stop:
					return
				}
			}
			if gone {
				return
			}
			select {
			case <-ch:
			case <-stop:
				return
			}
		}
	}()
	return out, cancel
}

func (s *fakeConformanceSession) Reconnect(fromSeq int64) (<-chan cliruntime.Frame, func(), error) {
	s.mu.Lock()
	gone := s.gone
	s.mu.Unlock()
	if gone {
		return nil, func() {}, cliruntime.ErrProcessGone
	}
	ch, cancel := s.Attach(fromSeq)
	return ch, cancel, nil
}

func (s *fakeConformanceSession) Stop(context.Context) (cliruntime.Result, error) {
	s.mu.Lock()
	if !s.gone {
		s.gone = true
		s.result = cliruntime.Result{ExitCode: 0, ProcessExited: true, Generation: s.gen}
		close(s.notify)
		s.notify = make(chan struct{})
		close(s.waitCh)
	}
	res := s.result
	s.mu.Unlock()
	return res, nil
}

func (s *fakeConformanceSession) Wait() (cliruntime.Result, error) {
	<-s.waitCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result, nil
}

func TestRunConformanceWithInMemoryResumerDriver(t *testing.T) {
	RunConformance(t, &fakeConformanceDriver{})
}
