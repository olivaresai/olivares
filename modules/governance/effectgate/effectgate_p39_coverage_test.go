// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package effectgate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

type p39StubBridge struct {
	ref          string
	status       string
	boundHash    string
	openErr      error
	granted      bool
	replay       bool
	consumeErr   error
	consumeCalls int
	lastConsumer string
}

func (b *p39StubBridge) GateOnceForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	return b.ref, b.status, b.boundHash, b.openErr
}

func (b *p39StubBridge) GateUnspentForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	return b.ref, b.status, b.boundHash, b.openErr
}

func (b *p39StubBridge) StatusScoped(context.Context, model.TenantID, string, string, string, string, string) (string, string, error) {
	return b.status, b.boundHash, b.openErr
}

func (b *p39StubBridge) ConsumeApproval(_ context.Context, _ model.TenantID, _, consumerID, _ string) (bool, bool, error) {
	b.consumeCalls++
	b.lastConsumer = consumerID
	return b.granted, b.replay, b.consumeErr
}

type p39StubQueue struct {
	reqResp     governance.Approval
	reqErr      error
	waitResp    governance.Approval
	waitErr     error
	consumeResp governance.ApprovalConsumption
	consumeErr  error
	cancelCalls int
	reqCalls    int
	waitCalls   int
	consumeCnt  int
}

func (q *p39StubQueue) Request(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest) (governance.Approval, error) {
	q.reqCalls++
	return q.reqResp, q.reqErr
}

func (q *p39StubQueue) Wait(context.Context, model.TenantID, string) (governance.Approval, error) {
	q.waitCalls++
	return q.waitResp, q.waitErr
}

func (q *p39StubQueue) Cancel(context.Context, model.TenantID, auth.Principal, string) (governance.Approval, error) {
	q.cancelCalls++
	return governance.Approval{ID: q.reqResp.ID, Status: governance.GateStatusExpired}, nil
}

func (q *p39StubQueue) Consume(context.Context, model.TenantID, string, string, string) (governance.ApprovalConsumption, error) {
	q.consumeCnt++
	return q.consumeResp, q.consumeErr
}

type p39AllowanceQueue struct {
	p39StubQueue
	reuseRef   string
	reuseErr   error
	reuseCalls int
}

func (q *p39AllowanceQueue) ReuseSessionAllowance(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest, string) (string, error) {
	q.reuseCalls++
	return q.reuseRef, q.reuseErr
}

func TestGateStatusAndSpendOutcomesP39(t *testing.T) {
	cases := []struct {
		name        string
		bridge      p39StubBridge
		effect      GatedEffect
		wantOutcome Outcome
		wantSpent   bool
		wantConsume int
	}{
		{
			name:        "pending",
			bridge:      p39StubBridge{ref: "ap-1", status: governance.GateStatusPending, boundHash: "h1"},
			effect:      GatedEffect{Consumer: "c1"},
			wantOutcome: Pending,
		},
		{
			name:        "break-glass spend once",
			bridge:      p39StubBridge{ref: "bg-1", status: governance.GateStatusBreakGlass},
			effect:      GatedEffect{Spend: SpendOnce},
			wantOutcome: Allowed,
			wantSpent:   true,
		},
		{
			name:        "break-glass reuse in window",
			bridge:      p39StubBridge{ref: "bg-2", status: governance.GateStatusBreakGlass},
			effect:      GatedEffect{Spend: ReuseInWindow},
			wantOutcome: Allowed,
			wantSpent:   false,
		},
		{
			name:        "approved reuse in window skips consume",
			bridge:      p39StubBridge{ref: "ap-2", status: governance.GateStatusApproved},
			effect:      GatedEffect{Spend: ReuseInWindow},
			wantOutcome: Allowed,
			wantSpent:   false,
			wantConsume: 0,
		},
		{
			name:        "approved spend granted",
			bridge:      p39StubBridge{ref: "ap-3", status: governance.GateStatusApproved, granted: true},
			effect:      GatedEffect{Spend: SpendOnce, Consumer: "c1"},
			wantOutcome: Allowed,
			wantSpent:   true,
			wantConsume: 1,
		},
		{
			name:        "approved spend replay",
			bridge:      p39StubBridge{ref: "ap-4", status: governance.GateStatusApproved, replay: true},
			effect:      GatedEffect{Spend: SpendOnce, Consumer: "c1"},
			wantOutcome: Replay,
			wantSpent:   false,
			wantConsume: 1,
		},
		{
			name:        "approved unspendable",
			bridge:      p39StubBridge{ref: "ap-5", status: governance.GateStatusApproved, granted: false, replay: false},
			effect:      GatedEffect{Spend: SpendOnce, Consumer: "c1"},
			wantOutcome: Unspendable,
			wantSpent:   false,
			wantConsume: 1,
		},
		{
			name:        "rejected",
			bridge:      p39StubBridge{ref: "ap-6", status: governance.GateStatusRejected},
			effect:      GatedEffect{Consumer: "c1"},
			wantOutcome: Refused,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.bridge
			ans, err := Gate(context.Background(), &b, tc.effect)
			if err != nil {
				t.Fatalf("Gate error = %v", err)
			}
			if ans.Outcome != tc.wantOutcome || ans.Spent != tc.wantSpent || b.consumeCalls != tc.wantConsume {
				t.Fatalf("ans=%+v consumeCalls=%d, want outcome=%v spent=%v consume=%d",
					ans, b.consumeCalls, tc.wantOutcome, tc.wantSpent, tc.wantConsume)
			}
		})
	}
}

func TestGateErrorStepsAndSingleUseConsumerIDP39(t *testing.T) {
	openErr := errors.New("bridge down")
	ans, err := Gate(context.Background(), &p39StubBridge{openErr: openErr}, GatedEffect{Ref: "ap-1"})
	if !errors.Is(err, openErr) || ans.Failed != Open {
		t.Fatalf("open error: ans=%+v err=%v", ans, err)
	}

	spendErr := errors.New("consume failed")
	b := &p39StubBridge{ref: "ap-2", status: governance.GateStatusApproved, consumeErr: spendErr}
	ans, err = Gate(context.Background(), b, GatedEffect{Spend: SpendOnce})
	if !errors.Is(err, spendErr) || ans.Failed != Spend {
		t.Fatalf("spend error: ans=%+v err=%v", ans, err)
	}
	if !strings.HasPrefix(b.lastConsumer, singleUseConsumerPrefix) {
		t.Fatalf("expected generated single-use consumer id, got %q", b.lastConsumer)
	}

	id1 := NewSingleUseConsumerID()
	id2 := NewSingleUseConsumerID()
	if id1 == id2 || !strings.HasPrefix(id1, singleUseConsumerPrefix) || !strings.HasPrefix(id2, singleUseConsumerPrefix) {
		t.Fatalf("NewSingleUseConsumerID produced invalid or duplicate IDs: %q, %q", id1, id2)
	}
}

func TestHoldSuccessForeignUnshownAndRejectedP39(t *testing.T) {
	req := governance.ApprovalRequest{
		SessionRef:  "sess-1",
		Action:      "tool.exec",
		SubjectKind: "tool",
		SubjectRef:  "bash",
	}

	// Full approved flow with SelectedOption propagation.
	q := &p39StubQueue{
		reqResp: governance.Approval{ID: "ap-10", Status: governance.GateStatusPending},
		waitResp: governance.Approval{
			ID:          "ap-10",
			Status:      governance.GateStatusApproved,
			SessionRef:  req.SessionRef,
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
			Review:      &governance.ApprovalReview{SelectedOption: "allow_once"},
		},
		consumeResp: governance.ApprovalConsumption{Granted: true},
	}
	ans, err := Hold(context.Background(), q, HeldEffect{Request: req, Consumer: "c1"})
	if err != nil || ans.Outcome != Allowed || !ans.Spent || ans.SelectedOption != "allow_once" || q.cancelCalls != 0 {
		t.Fatalf("approved Hold = (%+v, %v) cancels=%d", ans, err, q.cancelCalls)
	}

	// Shown returning false returns Unshown and withdraws request.
	qUnshown := &p39StubQueue{reqResp: governance.Approval{ID: "ap-11", Status: governance.GateStatusPending}}
	ans, err = Hold(context.Background(), qUnshown, HeldEffect{
		Request: req,
		Shown:   func(governance.Approval) bool { return false },
	})
	if err != nil || ans.Outcome != Unshown || qUnshown.cancelCalls != 1 || qUnshown.waitCalls != 0 {
		t.Fatalf("unshown Hold = (%+v, %v) cancels=%d waits=%d", ans, err, qUnshown.cancelCalls, qUnshown.waitCalls)
	}

	// Mismatched answer returns Foreign without consuming.
	qForeign := &p39StubQueue{
		reqResp: governance.Approval{ID: "ap-12", Status: governance.GateStatusPending},
		waitResp: governance.Approval{
			ID:          "ap-12",
			Status:      governance.GateStatusApproved,
			SessionRef:  "other-session",
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
		},
	}
	ans, err = Hold(context.Background(), qForeign, HeldEffect{Request: req})
	if err != nil || ans.Outcome != Foreign || qForeign.consumeCnt != 0 {
		t.Fatalf("foreign Hold = (%+v, %v) consume=%d", ans, err, qForeign.consumeCnt)
	}

	// Rejected answer returns Refused without consuming.
	qRej := &p39StubQueue{
		reqResp: governance.Approval{ID: "ap-13", Status: governance.GateStatusPending},
		waitResp: governance.Approval{
			ID:          "ap-13",
			Status:      governance.GateStatusRejected,
			SessionRef:  req.SessionRef,
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
		},
	}
	ans, err = Hold(context.Background(), qRej, HeldEffect{Request: req})
	if err != nil || ans.Outcome != Refused || ans.Status != governance.GateStatusRejected || qRej.consumeCnt != 0 {
		t.Fatalf("rejected Hold = (%+v, %v) consume=%d", ans, err, qRej.consumeCnt)
	}
}

func TestHoldSessionAllowanceReuseAndRecheckP39(t *testing.T) {
	req := governance.ApprovalRequest{
		SessionAllowanceKey: "allow-key-1",
		SessionRef:          "sess-1",
		Action:              "tool.exec",
		SubjectKind:         "tool",
		SubjectRef:          "bash",
	}

	// Successful session-allowance reuse skips Request and Wait.
	aq := &p39AllowanceQueue{reuseRef: "allow-ref-1"}
	ans, err := Hold(context.Background(), aq, HeldEffect{Request: req, Consumer: "c1"})
	if err != nil || ans.Outcome != Allowed || ans.Ref != "allow-ref-1" || aq.reqCalls != 0 || aq.reuseCalls != 1 {
		t.Fatalf("reuse Hold = (%+v, %v) reqCalls=%d reuseCalls=%d", ans, err, aq.reqCalls, aq.reuseCalls)
	}

	// Recheck failure before reuse returns Failed=Recheck.
	recheckErr := errors.New("authority revoked")
	aq2 := &p39AllowanceQueue{reuseRef: "allow-ref-2"}
	ans, err = Hold(context.Background(), aq2, HeldEffect{
		Request: req,
		Recheck: func(context.Context) error { return recheckErr },
	})
	if !errors.Is(err, recheckErr) || ans.Failed != Recheck || aq2.reuseCalls != 0 {
		t.Fatalf("recheck-before-reuse = (%+v, %v) reuseCalls=%d", ans, err, aq2.reuseCalls)
	}

	// Reuse error returns Failed=Open.
	reuseErr := errors.New("allowance store error")
	aq3 := &p39AllowanceQueue{reuseErr: reuseErr}
	ans, err = Hold(context.Background(), aq3, HeldEffect{Request: req})
	if !errors.Is(err, reuseErr) || ans.Failed != Open {
		t.Fatalf("reuse error = (%+v, %v)", ans, err)
	}

	// Recheck failure after Wait returns Failed=Recheck without consuming.
	qPost := &p39StubQueue{
		reqResp: governance.Approval{ID: "ap-20", Status: governance.GateStatusPending},
		waitResp: governance.Approval{
			ID:          "ap-20",
			Status:      governance.GateStatusApproved,
			SessionRef:  req.SessionRef,
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
		},
	}
	ans, err = Hold(context.Background(), qPost, HeldEffect{
		Request: governance.ApprovalRequest{
			SessionRef:  req.SessionRef,
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
		},
		Recheck: func(context.Context) error { return recheckErr },
	})
	if !errors.Is(err, recheckErr) || ans.Failed != Recheck || qPost.consumeCnt != 0 {
		t.Fatalf("post-wait recheck = (%+v, %v) consume=%d", ans, err, qPost.consumeCnt)
	}
}

func TestHoldRegisterWaitBoundsAndWithdrawP39(t *testing.T) {
	req := governance.ApprovalRequest{
		SessionRef:  "sess-1",
		Action:      "tool.exec",
		SubjectKind: "tool",
		SubjectRef:  "bash",
	}

	// Unbounded context + no ExpiresAt fails at Register and withdraws.
	q1 := &p39StubQueue{reqResp: governance.Approval{ID: "ap-30", Status: governance.GateStatusPending}}
	ans, err := Hold(context.Background(), q1, HeldEffect{
		Request: req,
		Wait: func(context.Context, auth.Principal, string, time.Time) (func(), error) {
			return func() {}, nil
		},
	})
	if err == nil || ans.Failed != Register || q1.cancelCalls != 1 {
		t.Fatalf("unbounded register = (%+v, %v) cancels=%d", ans, err, q1.cancelCalls)
	}

	// Invalid ExpiresAt fails at Register and withdraws.
	q2 := &p39StubQueue{reqResp: governance.Approval{ID: "ap-31", Status: governance.GateStatusPending, ExpiresAt: "not-a-timestamp"}}
	ans, err = Hold(context.Background(), q2, HeldEffect{
		Request: req,
		Wait: func(context.Context, auth.Principal, string, time.Time) (func(), error) {
			return func() {}, nil
		},
	})
	if err == nil || ans.Failed != Register || q2.cancelCalls != 1 {
		t.Fatalf("bad expires_at register = (%+v, %v) cancels=%d", ans, err, q2.cancelCalls)
	}

	// ExpiresAt earlier than ctx deadline is chosen and endWait is invoked.
	early := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithDeadline(context.Background(), early.Add(time.Hour))
	defer cancel()
	var gotUntil time.Time
	endCalled := false
	q3 := &p39StubQueue{
		reqResp: governance.Approval{
			ID:        "ap-32",
			Status:    governance.GateStatusPending,
			ExpiresAt: model.NewTimestamp(early).String(),
		},
		waitResp: governance.Approval{
			ID:          "ap-32",
			Status:      governance.GateStatusApproved,
			SessionRef:  req.SessionRef,
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
		},
		consumeResp: governance.ApprovalConsumption{Granted: true},
	}
	ans, err = Hold(ctx, q3, HeldEffect{
		Request: req,
		Wait: func(_ context.Context, _ auth.Principal, _ string, until time.Time) (func(), error) {
			gotUntil = until
			return func() { endCalled = true }, nil
		},
	})
	if err != nil || ans.Outcome != Allowed || !endCalled || !gotUntil.Equal(early) {
		t.Fatalf("bounded wait = (%+v, %v) endCalled=%v gotUntil=%v want=%v", ans, err, endCalled, gotUntil, early)
	}
}
