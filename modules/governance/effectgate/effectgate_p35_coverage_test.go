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

type p35Bridge struct {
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

func (b *p35Bridge) GateOnceForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	return b.ref, b.status, b.boundHash, b.openErr
}

func (b *p35Bridge) GateUnspentForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	return b.ref, b.status, b.boundHash, b.openErr
}

func (b *p35Bridge) StatusScoped(context.Context, model.TenantID, string, string, string, string, string) (string, string, error) {
	return b.status, b.boundHash, b.openErr
}

func (b *p35Bridge) ConsumeApproval(_ context.Context, _ model.TenantID, _ string, consumerID, _ string) (bool, bool, error) {
	b.consumeCalls++
	b.lastConsumer = consumerID
	return b.granted, b.replay, b.consumeErr
}

type p35Queue struct {
	reqResp     governance.Approval
	reqErr      error
	waitResp    governance.Approval
	waitErr     error
	consumeResp governance.ApprovalConsumption
	consumeErr  error
	cancelCalls int
	reqCalls    int
}

func (q *p35Queue) Request(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest) (governance.Approval, error) {
	q.reqCalls++
	return q.reqResp, q.reqErr
}

func (q *p35Queue) Wait(context.Context, model.TenantID, string) (governance.Approval, error) {
	return q.waitResp, q.waitErr
}

func (q *p35Queue) Cancel(context.Context, model.TenantID, auth.Principal, string) (governance.Approval, error) {
	q.cancelCalls++
	return governance.Approval{ID: q.reqResp.ID, Status: "canceled"}, nil
}

func (q *p35Queue) Consume(context.Context, model.TenantID, string, string, string) (governance.ApprovalConsumption, error) {
	return q.consumeResp, q.consumeErr
}

type p35AllowanceQueue struct {
	p35Queue
	reuseRef string
	reuseErr error
}

func (q *p35AllowanceQueue) ReuseSessionAllowance(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest, string) (string, error) {
	return q.reuseRef, q.reuseErr
}

func TestGateOutcomesPendingBreakGlassAndSpendP35(t *testing.T) {
	ctx := context.Background()

	// Pending returns Pending without consuming.
	bPending := &p35Bridge{ref: "ap-p", status: governance.GateStatusPending, boundHash: "h1"}
	ans, err := Gate(ctx, bPending, GatedEffect{})
	if err != nil || ans.Outcome != Pending || ans.Spent || bPending.consumeCalls != 0 {
		t.Fatalf("pending = (%+v, %v), consumeCalls=%d", ans, err, bPending.consumeCalls)
	}

	// BreakGlass authorizes without calling ConsumeApproval; Spent reflects SpendOnce.
	bBG := &p35Bridge{ref: "breakglass:bg-1", status: governance.GateStatusBreakGlass}
	ans, err = Gate(ctx, bBG, GatedEffect{Spend: SpendOnce})
	if err != nil || ans.Outcome != Allowed || !ans.Spent || bBG.consumeCalls != 0 {
		t.Fatalf("breakglass SpendOnce = (%+v, %v), consumeCalls=%d", ans, err, bBG.consumeCalls)
	}
	ans, err = Gate(ctx, bBG, GatedEffect{Spend: ReuseInWindow})
	if err != nil || ans.Outcome != Allowed || ans.Spent {
		t.Fatalf("breakglass ReuseInWindow = (%+v, %v)", ans, err)
	}

	// Approved with ReuseInWindow skips ConsumeApproval.
	bReuse := &p35Bridge{ref: "ap-r", status: governance.GateStatusApproved}
	ans, err = Gate(ctx, bReuse, GatedEffect{Spend: ReuseInWindow})
	if err != nil || ans.Outcome != Allowed || ans.Spent || bReuse.consumeCalls != 0 {
		t.Fatalf("approved ReuseInWindow = (%+v, %v), consumeCalls=%d", ans, err, bReuse.consumeCalls)
	}

	// Approved with Replay and Unspendable outcomes.
	bReplay := &p35Bridge{ref: "ap-rep", status: governance.GateStatusApproved, granted: false, replay: true}
	ans, err = Gate(ctx, bReplay, GatedEffect{Consumer: "c1"})
	if err != nil || ans.Outcome != Replay || ans.Spent || bReplay.lastConsumer != "c1" {
		t.Fatalf("replay = (%+v, %v), lastConsumer=%q", ans, err, bReplay.lastConsumer)
	}

	bUnspend := &p35Bridge{ref: "ap-un", status: governance.GateStatusApproved, granted: false, replay: false}
	ans, err = Gate(ctx, bUnspend, GatedEffect{})
	if err != nil || ans.Outcome != Unspendable || ans.Spent || !strings.HasPrefix(bUnspend.lastConsumer, singleUseConsumerPrefix) {
		t.Fatalf("unspendable = (%+v, %v), lastConsumer=%q", ans, err, bUnspend.lastConsumer)
	}

	// Rejected status leaves zero Outcome (Refused).
	bRej := &p35Bridge{ref: "ap-rej", status: governance.GateStatusRejected}
	ans, err = Gate(ctx, bRej, GatedEffect{})
	if err != nil || ans.Outcome != Refused || ans.Status != governance.GateStatusRejected {
		t.Fatalf("rejected = (%+v, %v)", ans, err)
	}
}

func TestGateErrorsAtOpenAndSpendP35(t *testing.T) {
	openErr := errors.New("bridge unavailable")
	bOpen := &p35Bridge{openErr: openErr}
	ans, err := Gate(context.Background(), bOpen, GatedEffect{Ref: "ap-1"})
	if !errors.Is(err, openErr) || ans.Failed != Open || ans.Outcome != Refused {
		t.Fatalf("open error = (%+v, %v)", ans, err)
	}

	spendErr := errors.New("consume failed")
	bSpend := &p35Bridge{ref: "ap-2", status: governance.GateStatusApproved, consumeErr: spendErr}
	ans, err = Gate(context.Background(), bSpend, GatedEffect{Consumer: "c2"})
	if !errors.Is(err, spendErr) || ans.Failed != Spend || ans.Ref != "ap-2" {
		t.Fatalf("spend error = (%+v, %v)", ans, err)
	}
}

func TestHoldSessionAllowanceReuseAndRecheckP35(t *testing.T) {
	ctx := context.Background()
	req := governance.ApprovalRequest{
		SessionRef:          "sess-1",
		Action:              "tool.run",
		SubjectKind:         "tool",
		SubjectRef:          "bash",
		SessionAllowanceKey: "allow-key-1",
	}

	// Recheck fails before ReuseSessionAllowance is even called.
	recheckErr := errors.New("revoked")
	q := &p35AllowanceQueue{reuseRef: "allow-ref-1"}
	ans, err := Hold(ctx, q, HeldEffect{
		Request: req,
		Recheck: func(context.Context) error { return recheckErr },
	})
	if !errors.Is(err, recheckErr) || ans.Failed != Recheck || q.reqCalls != 0 {
		t.Fatalf("allowance recheck err = (%+v, %v), reqCalls=%d", ans, err, q.reqCalls)
	}

	// ReuseSessionAllowance returns an error -> Failed: Open.
	reuseErr := errors.New("store read error")
	qErr := &p35AllowanceQueue{reuseErr: reuseErr}
	ans, err = Hold(ctx, qErr, HeldEffect{Request: req})
	if !errors.Is(err, reuseErr) || ans.Failed != Open || qErr.reqCalls != 0 {
		t.Fatalf("allowance error = (%+v, %v)", ans, err)
	}

	// ReuseSessionAllowance succeeds -> Allowed without opening a new Request.
	qHit := &p35AllowanceQueue{reuseRef: "allow-ref-9"}
	ans, err = Hold(ctx, qHit, HeldEffect{Request: req})
	if err != nil || ans.Outcome != Allowed || ans.Ref != "allow-ref-9" || ans.Status != governance.GateStatusApproved || qHit.reqCalls != 0 {
		t.Fatalf("allowance hit = (%+v, %v), reqCalls=%d", ans, err, qHit.reqCalls)
	}
}

func TestHoldUnshownForeignRejectedAndConsumeP35(t *testing.T) {
	ctx := context.Background()
	req := governance.ApprovalRequest{
		SessionRef:  "sess-1",
		Action:      "tool.run",
		SubjectKind: "tool",
		SubjectRef:  "exec",
	}
	baseAppr := governance.Approval{
		ID:          "ap-10",
		Status:      governance.GateStatusApproved,
		SessionRef:  req.SessionRef,
		Action:      req.Action,
		SubjectKind: req.SubjectKind,
		SubjectRef:  req.SubjectRef,
		Review:      &governance.ApprovalReview{SelectedOption: "opt-allow-once"},
	}

	// Unshown withdraws the pending request.
	qUnshown := &p35Queue{reqResp: governance.Approval{ID: "ap-u", Status: governance.GateStatusPending}}
	ans, err := Hold(ctx, qUnshown, HeldEffect{
		Request: req,
		Shown:   func(governance.Approval) bool { return false },
	})
	if err != nil || ans.Outcome != Unshown || qUnshown.cancelCalls != 1 {
		t.Fatalf("unshown = (%+v, %v), cancels=%d", ans, err, qUnshown.cancelCalls)
	}

	// Foreign answer (mismatched SubjectRef) returns Foreign without withdrawing.
	foreignAppr := baseAppr
	foreignAppr.SubjectRef = "other-tool"
	qForeign := &p35Queue{reqResp: governance.Approval{ID: "ap-f", Status: governance.GateStatusPending}, waitResp: foreignAppr}
	ans, err = Hold(ctx, qForeign, HeldEffect{Request: req})
	if err != nil || ans.Outcome != Foreign || ans.SelectedOption != "opt-allow-once" || qForeign.cancelCalls != 0 {
		t.Fatalf("foreign = (%+v, %v), cancels=%d", ans, err, qForeign.cancelCalls)
	}

	// Rejected answer returns Refused without consuming.
	rejAppr := baseAppr
	rejAppr.Status = governance.GateStatusRejected
	qRej := &p35Queue{reqResp: governance.Approval{ID: "ap-r", Status: governance.GateStatusPending}, waitResp: rejAppr}
	ans, err = Hold(ctx, qRej, HeldEffect{Request: req})
	if err != nil || ans.Outcome != Refused || ans.Status != governance.GateStatusRejected {
		t.Fatalf("rejected = (%+v, %v)", ans, err)
	}

	// Approved + Consume granted returns Allowed and Spent=true.
	qOK := &p35Queue{
		reqResp:     governance.Approval{ID: "ap-10", Status: governance.GateStatusPending},
		waitResp:    baseAppr,
		consumeResp: governance.ApprovalConsumption{Granted: true, Replay: false},
	}
	ans, err = Hold(ctx, qOK, HeldEffect{Request: req, Consumer: "c-10"})
	if err != nil || ans.Outcome != Allowed || !ans.Spent || ans.SelectedOption != "opt-allow-once" {
		t.Fatalf("approved consume = (%+v, %v)", ans, err)
	}
}

func TestHoldRegisterWaitDeadlineAndConsumerIDP35(t *testing.T) {
	req := governance.ApprovalRequest{
		SessionRef:  "sess-2",
		Action:      "tool.run",
		SubjectKind: "tool",
		SubjectRef:  "exec",
	}

	// Unbounded context + empty ExpiresAt fails at Register and withdraws the request.
	qUnbounded := &p35Queue{reqResp: governance.Approval{ID: "ap-nb", Status: governance.GateStatusPending}}
	ans, err := Hold(context.Background(), qUnbounded, HeldEffect{
		Request: req,
		Wait:    func(context.Context, auth.Principal, string, time.Time) (func(), error) { return func() {}, nil },
	})
	if err == nil || ans.Failed != Register || qUnbounded.cancelCalls != 1 {
		t.Fatalf("unbounded register = (%+v, %v), cancels=%d", ans, err, qUnbounded.cancelCalls)
	}

	// Earlier request ExpiresAt clamps the projected deadline passed to Wait.
	early := time.Now().UTC().Add(30 * time.Second).Truncate(time.Second)
	lateCtx, cancel := context.WithDeadline(context.Background(), early.Add(10*time.Minute))
	defer cancel()
	var gotUntil time.Time
	endCalled := false
	qClamped := &p35Queue{
		reqResp: governance.Approval{
			ID:        "ap-clamped",
			Status:    governance.GateStatusPending,
			ExpiresAt: model.NewTimestamp(early).String(),
		},
		waitResp: governance.Approval{
			ID:          "ap-clamped",
			Status:      governance.GateStatusApproved,
			SessionRef:  req.SessionRef,
			Action:      req.Action,
			SubjectKind: req.SubjectKind,
			SubjectRef:  req.SubjectRef,
		},
		consumeResp: governance.ApprovalConsumption{Granted: true},
	}
	ans, err = Hold(lateCtx, qClamped, HeldEffect{
		Request: req,
		Wait: func(_ context.Context, _ auth.Principal, _ string, until time.Time) (func(), error) {
			gotUntil = until
			return func() { endCalled = true }, nil
		},
	})
	if err != nil || ans.Outcome != Allowed || !endCalled || !gotUntil.Equal(early) {
		t.Fatalf("clamped wait = (%+v, %v), endCalled=%v gotUntil=%v want=%v", ans, err, endCalled, gotUntil, early)
	}

	id1 := NewSingleUseConsumerID()
	id2 := NewSingleUseConsumerID()
	if !strings.HasPrefix(id1, singleUseConsumerPrefix) || id1 == id2 {
		t.Fatalf("NewSingleUseConsumerID produced invalid or duplicate IDs: %q, %q", id1, id2)
	}
}
