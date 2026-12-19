// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package runtime

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	goplugin "github.com/hashicorp/go-plugin"

	"github.com/olivaresai/olivares/sdk"
)

type p14StubOutputConnector struct {
	desc        sdk.Descriptor
	openErr     error
	notifyErr   error
	closeErr    error
	openedCfg   sdk.Config
	openCalls   int
	notifyCalls int
	closeCalls  int
}

func (s *p14StubOutputConnector) Descriptor() sdk.Descriptor {
	return s.desc
}

func (s *p14StubOutputConnector) Open(_ context.Context, cfg sdk.Config) error {
	s.openCalls++
	s.openedCfg = cfg
	return s.openErr
}

func (s *p14StubOutputConnector) Notify(_ context.Context, _ sdk.Notification) error {
	s.notifyCalls++
	return s.notifyErr
}

func (s *p14StubOutputConnector) Close(_ context.Context) error {
	s.closeCalls++
	return s.closeErr
}

func p14NewTestRuntime() *Runtime {
	return New(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

func TestSupervisedOutputDescriptorOpenAndCloseP14(t *testing.T) {
	t.Parallel()

	wantDesc := sdk.Descriptor{
		Name:       "p14-output-test",
		Version:    "1.0.0",
		APIVersion: sdk.APIVersion,
		Type:       sdk.TypeOutput,
	}

	t.Run("descriptor open success and close without reap", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		stub := &p14StubOutputConnector{desc: wantDesc}
		firstClient := &goplugin.Client{}
		out := &supervisedOutput{
			rt:     rt,
			first:  firstClient,
			conn:   stub,
			client: firstClient,
		}

		if got := out.Descriptor(); got.Name != wantDesc.Name || got.Type != wantDesc.Type {
			t.Fatalf("Descriptor() = %+v, want %+v", got, wantDesc)
		}

		cfg := sdk.Config{Settings: map[string]string{"endpoint": "https://example.invalid/hook"}}
		if err := out.Open(context.Background(), cfg); err != nil {
			t.Fatalf("Open() unexpected error: %v", err)
		}
		if stub.openCalls != 1 {
			t.Fatalf("openCalls = %d, want 1", stub.openCalls)
		}
		if out.cfg.Get("endpoint") != cfg.Get("endpoint") {
			t.Fatalf("stored cfg = %v, want %v", out.cfg, cfg)
		}

		if out.stoppedOrClosed() {
			t.Fatalf("stoppedOrClosed() = true before Close, want false")
		}

		if err := out.Close(context.Background()); err != nil {
			t.Fatalf("Close() unexpected error: %v", err)
		}
		if stub.closeCalls != 1 {
			t.Fatalf("closeCalls = %d, want 1", stub.closeCalls)
		}
		if !out.stoppedOrClosed() {
			t.Fatalf("stoppedOrClosed() = false after Close, want true")
		}
	})

	t.Run("open error does not overwrite saved config", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		openErr := errors.New("bad settings")
		stub := &p14StubOutputConnector{desc: wantDesc, openErr: openErr}
		out := &supervisedOutput{
			rt:   rt,
			conn: stub,
			cfg:  sdk.Config{Settings: map[string]string{"kept": "yes"}},
		}

		err := out.Open(context.Background(), sdk.Config{Settings: map[string]string{"kept": "no"}})
		if !errors.Is(err, openErr) {
			t.Fatalf("Open() error = %v, want %v", err, openErr)
		}
		if out.cfg.Get("kept") != "yes" {
			t.Fatalf("saved cfg mutated on failed Open: %v", out.cfg)
		}
	})

	t.Run("close propagates connector error", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		closeErr := errors.New("close failed")
		stub := &p14StubOutputConnector{desc: wantDesc, closeErr: closeErr}
		out := &supervisedOutput{
			rt:   rt,
			conn: stub,
		}

		if err := out.Close(context.Background()); !errors.Is(err, closeErr) {
			t.Fatalf("Close() error = %v, want %v", err, closeErr)
		}
		if !out.closed {
			t.Fatalf("closed = false after Close error, want true")
		}
	})
}

func TestSupervisedOutputStoppedOrClosedP14(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		rtStopped bool
		closed    bool
		want      bool
	}{
		{name: "active runtime and open output", rtStopped: false, closed: false, want: false},
		{name: "stopped runtime", rtStopped: true, closed: false, want: true},
		{name: "closed output", rtStopped: false, closed: true, want: true},
		{name: "both stopped and closed", rtStopped: true, closed: true, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rt := p14NewTestRuntime()
			rt.stopped = tc.rtStopped
			out := &supervisedOutput{rt: rt, closed: tc.closed}
			if got := out.stoppedOrClosed(); got != tc.want {
				t.Fatalf("stoppedOrClosed() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSupervisedOutputNotifyAndRestartGuardsP14(t *testing.T) {
	t.Parallel()

	t.Run("successful notify does not attempt restart", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		stub := &p14StubOutputConnector{}
		out := &supervisedOutput{rt: rt, conn: stub}

		if err := out.Notify(context.Background(), sdk.Notification{Title: "ok"}); err != nil {
			t.Fatalf("Notify() unexpected error: %v", err)
		}
		if stub.notifyCalls != 1 {
			t.Fatalf("notifyCalls = %d, want 1", stub.notifyCalls)
		}
	})

	t.Run("restart skipped when restart mutex already locked", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		deliverErr := errors.New("delivery failed")
		stub := &p14StubOutputConnector{notifyErr: deliverErr}
		out := &supervisedOutput{rt: rt, conn: stub}
		out.restartMu.Lock()
		defer out.restartMu.Unlock()

		err := out.Notify(context.Background(), sdk.Notification{Title: "retry"})
		if !errors.Is(err, deliverErr) {
			t.Fatalf("Notify() error = %v, want %v", err, deliverErr)
		}
	})

	t.Run("restart skipped when closed or runtime stopped", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		rt.stopped = true
		deliverErr := errors.New("delivery failed while stopped")
		stub := &p14StubOutputConnector{notifyErr: deliverErr}
		out := &supervisedOutput{rt: rt, conn: stub}

		err := out.Notify(context.Background(), sdk.Notification{Title: "stopped"})
		if !errors.Is(err, deliverErr) {
			t.Fatalf("Notify() error = %v, want %v", err, deliverErr)
		}
	})

	t.Run("restart skipped when connector already replaced", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		failedStub := &p14StubOutputConnector{}
		currentStub := &p14StubOutputConnector{}
		out := &supervisedOutput{rt: rt, conn: currentStub}

		if err := out.restartIfDead(context.Background(), failedStub, nil); err != nil {
			t.Fatalf("restartIfDead() unexpected error: %v", err)
		}
	})

	t.Run("restart skipped during backoff window", func(t *testing.T) {
		t.Parallel()
		rt := p14NewTestRuntime()
		deliverErr := errors.New("temporary failure")
		stub := &p14StubOutputConnector{notifyErr: deliverErr}
		out := &supervisedOutput{
			rt:        rt,
			conn:      stub,
			notBefore: time.Now().Add(time.Hour),
		}

		err := out.Notify(context.Background(), sdk.Notification{Title: "backoff"})
		if !errors.Is(err, deliverErr) {
			t.Fatalf("Notify() error = %v, want %v", err, deliverErr)
		}
	})
}
