// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// workControlProc exposes deterministic hooks at the two external-effect seams.
// Hooks are one-shot so a cleanup Stop cannot repeat the test's injected race.
type workControlProc struct {
	*fakeProc
	mu          sync.Mutex
	afterSend   func()
	beforeStop  func()
	sendErr     error
	lastSendErr error
	stopCalls   int
}

func (p *workControlProc) Send(ctx context.Context, line []byte) error {
	err := p.fakeProc.Send(ctx, line)
	if err == nil {
		p.mu.Lock()
		hook := p.afterSend
		p.afterSend = nil
		err = p.sendErr
		p.sendErr = nil
		p.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	p.mu.Lock()
	p.lastSendErr = err
	p.mu.Unlock()
	return err
}

// lastSendError reports what the most recent Send returned, so a caller can
// tell a send that only answered late from one that failed after its write.
func (p *workControlProc) lastSendError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastSendErr
}

func (p *workControlProc) Stop(ctx context.Context) error {
	p.mu.Lock()
	p.stopCalls++
	hook := p.beforeStop
	p.beforeStop = nil
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	return p.fakeProc.Stop(ctx)
}

func (p *workControlProc) setAfterSend(hook func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.afterSend = hook
}

func (p *workControlProc) setSendErrorAfterWrite(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sendErr = err
}

type workControlRunner struct {
	mu   sync.Mutex
	proc *workControlProc
}

func (r *workControlRunner) Launch(context.Context, LaunchSpec) (Process, error) {
	p := newWorkControlProc()
	r.mu.Lock()
	r.proc = p
	r.mu.Unlock()
	return p, nil
}

func (r *workControlRunner) lastProc(t *testing.T) *workControlProc {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.proc == nil {
		t.Fatal("work-control runner was never launched")
	}
	return r.proc
}

func countNamedRunEvents(
	t *testing.T,
	st store.Store,
	tenant model.TenantID,
	runRef string,
	name string,
) int {
	t.Helper()
	count := 0
	for _, event := range listRunEvents(t, st, tenant, runRef) {
		if event.Event == name {
			count++
		}
	}
	return count
}

type afterNthViewData struct {
	inner api.ModuleData
	after int
	hook  func()

	mu      sync.Mutex
	views   int
	didFire bool
}

func (d *afterNthViewData) View(
	ctx context.Context,
	tenant model.TenantID,
	fn func(store.Scope) error,
) error {
	err := d.inner.View(ctx, tenant, fn)
	d.mu.Lock()
	d.views++
	fire := !d.didFire && d.views == d.after
	if fire {
		d.didFire = true
	}
	hook := d.hook
	d.mu.Unlock()
	if fire && hook != nil {
		hook()
	}
	return err
}

func (d *afterNthViewData) Mutate(
	ctx context.Context,
	tenant model.TenantID,
	fn func(store.Scope) error,
) error {
	return d.inner.Mutate(ctx, tenant, fn)
}

func (d *afterNthViewData) fired() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.didFire
}

type failNthMutateData struct {
	inner  api.ModuleData
	failAt int
	err    error

	mu    sync.Mutex
	calls int
}

func (d *failNthMutateData) View(
	ctx context.Context,
	tenant model.TenantID,
	fn func(store.Scope) error,
) error {
	return d.inner.View(ctx, tenant, fn)
}

func (d *failNthMutateData) Mutate(
	ctx context.Context,
	tenant model.TenantID,
	fn func(store.Scope) error,
) error {
	d.mu.Lock()
	d.calls++
	fail := d.calls == d.failAt
	d.mu.Unlock()
	if fail {
		return d.err
	}
	return d.inner.Mutate(ctx, tenant, fn)
}

const fakeTurnDriverKey = "faketurn"

type fakeTurnDriver struct{ session *fakeTurnSession }

func (d fakeTurnDriver) Key() string { return fakeTurnDriverKey }

func (d fakeTurnDriver) ConfigHomeEnv() string { return "FAKETURN_HOME" }

func (d fakeTurnDriver) DefaultProgram() string { return "faketurn" }

func (d fakeTurnDriver) LaunchArgs(DriverLaunch) []string { return []string{"--app-server"} }

func (d fakeTurnDriver) OpenSession(cfg DriverSessionConfig) DriverSession {
	d.session.cfg = cfg
	return d.session
}

// fakeTurnSession is a DriverSession whose Input and Interrupt are programmable.
// Its defaults are the HONEST ones — a turn starts, an interrupt ends it and
// reports that a frame crossed — so a test that overrides nothing is a positive
// control rather than a stub.
type fakeTurnSession struct {
	cfg DriverSessionConfig

	mu             sync.Mutex
	turn           string
	inputs         int
	interrupts     int
	interruptHook  func()
	interruptFrame *bool  // nil ⇒ the default (a frame crossed)
	interruptErr   error  // nil ⇒ the interrupt succeeded
	conversation   string // nominated at handshake
}

func newFakeTurnSession() *fakeTurnSession {
	return &fakeTurnSession{conversation: "fake-conversation-" + model.NewID().String()[:8]}
}

func (s *fakeTurnSession) Deliver(OutputFrame) {}

func (s *fakeTurnSession) Handshake(context.Context) (DriverHandshake, error) {
	return DriverHandshake{ConversationID: s.conversation, AuthState: AuthStateReady}, nil
}

func (s *fakeTurnSession) Input(_ context.Context, text string) (bool, error) {
	if text == "" {
		return false, badRequest("input text is required for a provider-driven session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inputs++
	s.turn = "turn-" + model.NewID().String()[:8]
	return true, nil
}

func (s *fakeTurnSession) Interrupt(context.Context) (bool, error) {
	s.mu.Lock()
	if s.turn == "" {
		s.mu.Unlock()
		// The same pre-effect refusal the Codex driver makes, and the same answer:
		// nothing was attempted.
		return false, conflictErr("there is no active provider turn to interrupt")
	}
	s.interrupts++
	hook, frame, err := s.interruptHook, s.interruptFrame, s.interruptErr
	if err == nil {
		s.turn = ""
	}
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	attempted := true
	if frame != nil {
		attempted = *frame
	}
	return attempted, err
}

func (s *fakeTurnSession) Shutdown(context.Context) {}

func (s *fakeTurnSession) AuthState() string { return AuthStateReady }

func (s *fakeTurnSession) ConversationID() string { return s.conversation }

func (s *fakeTurnSession) Close(error) {}

func (s *fakeTurnSession) ActiveTurn() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turn
}

func (s *fakeTurnSession) counts() (inputs, interrupts int) { //nolint:unused // used by modules/sessions/communication_ack_service_test.go (//go:build enterprise)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inputs, s.interrupts
}

type inspectingWorkLaunchRunner struct {
	inner  *fakeRunner
	before func() error
}

func (r *inspectingWorkLaunchRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if r.before != nil {
		if err := r.before(); err != nil {
			return nil, err
		}
	}
	return r.inner.Launch(ctx, spec)
}

func profileCount(t *testing.T, m *Module, tenant model.TenantID) int { //nolint:unused // used by modules/sessions/runtime_work_launch_profile_access_test.go (//go:build enterprise)
	t.Helper()
	profiles, _, err := m.ListProfiles(context.Background(), tenant, "", model.Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return len(profiles)
}

func newWorkControlProc() *workControlProc {
	return &workControlProc{
		fakeProc: &fakeProc{out: make(chan OutputFrame, 16), stopped: make(chan struct{})},
	}
}
