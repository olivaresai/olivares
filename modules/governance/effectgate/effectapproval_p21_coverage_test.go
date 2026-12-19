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

type p21Bridge struct {
	status       string
	boundHash    string
	openErr      error
	consumeGrant bool
	consumeRepl  bool
	consumeErr   error
	gotConsumer  string
}

func (b *p21Bridge) GateOnceForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	if b.openErr != nil {
		return "", "", "", b.openErr
	}
	return "ref-once", b.status, b.boundHash, nil
}

func (b *p21Bridge) GateUnspentForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	if b.openErr != nil {
		return "", "", "", b.openErr
	}
	return "ref-unspent", b.status, b.boundHash, nil
}

func (b *p21Bridge) StatusScoped(context.Context, model.TenantID, string, string, string, string, string) (string, string, error) {
	if b.openErr != nil {
		return "", "", b.openErr
	}
	return b.status, b.boundHash, nil
}

func (b *p21Bridge) ConsumeApproval(_ context.Context, _ model.TenantID, _, consumerID, _ string) (bool, bool, error) {
	b.gotConsumer = consumerID
	return b.consumeGrant, b.consumeRepl, b.consumeErr
}

type p21Queue struct {
	reqApproval  governance.Approval
	reqErr       error
	waitApproval governance.Approval
	waitErr      error
	consumeRes   governance.ApprovalConsumption
	consumeErr   error
	cancelCalls  int
}

func (q *p21Queue) Request(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest) (governance.Approval, error) {
	return q.reqApproval, q.reqErr
}

func (q *p21Queue) Wait(context.Context, model.TenantID, string) (governance.Approval, error) {
	return q.waitApproval, q.waitErr
}

func (q *p21Queue) Cancel(context.Context, model.TenantID, auth.Principal, string) (governance.Approval, error) {
	q.cancelCalls++
	return governance.Approval{ID: q.reqApproval.ID, Status: "canceled"}, nil
}

func (q *p21Queue) Consume(context.Context, model.TenantID, string, string, string) (governance.ApprovalConsumption, error) {
	return q.consumeRes, q.consumeErr
}

type p21AllowanceQueue struct {
	p21Queue
	reuseRef string
	reuseErr error
}

func (q *p21AllowanceQueue) ReuseSessionAllowance(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest, string) (string, error) {
	return q.reuseRef, q.reuseErr
}

func TestGateOutcomesAndErrorsP21(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("bridge failure")

	t.Run("open error sets Failed=Open", func(t *testing.T) {
		t.Parallel()
		ans, err := Gate(context.Background(), &p21Bridge{openErr: sentinel}, GatedEffect{Action: "tool.call"})
		if !errors.Is(err, sentinel) || ans.Failed != Open || ans.Outcome != Refused {
			t.Fatalf("Gate() = (%+v, %v), want Failed=Open", ans, err)
		}
	})

	t.Run("pending returns Pending", func(t *testing.T) {
		t.Parallel()
		ans, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusPending, boundHash: "h1"}, GatedEffect{})
		if err != nil || ans.Outcome != Pending || ans.Spent || ans.BoundHash != "h1" {
			t.Fatalf("Gate(pending) = (%+v, %v)", ans, err)
		}
	})

	t.Run("break glass sets Spent only for SpendOnce", func(t *testing.T) {
		t.Parallel()
		ansOnce, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusBreakGlass}, GatedEffect{Spend: SpendOnce})
		if err != nil || ansOnce.Outcome != Allowed || !ansOnce.Spent {
			t.Fatalf("Gate(break_glass SpendOnce) = (%+v, %v)", ansOnce, err)
		}
		ansReuse, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusBreakGlass}, GatedEffect{Spend: ReuseInWindow})
		if err != nil || ansReuse.Outcome != Allowed || ansReuse.Spent {
			t.Fatalf("Gate(break_glass ReuseInWindow) = (%+v, %v)", ansReuse, err)
		}
	})

	t.Run("approved SpendOnce mints consumer and maps spend outcomes", func(t *testing.T) {
		t.Parallel()
		b := &p21Bridge{status: governance.GateStatusApproved, consumeGrant: true}
		ans, err := Gate(context.Background(), b, GatedEffect{Spend: SpendOnce})
		if err != nil || ans.Outcome != Allowed || !ans.Spent {
			t.Fatalf("Gate(approved granted) = (%+v, %v)", ans, err)
		}
		if !strings.HasPrefix(b.gotConsumer, singleUseConsumerPrefix) {
			t.Errorf("expected minted single-use consumer, got %q", b.gotConsumer)
		}

		ansReplay, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusApproved, consumeRepl: true}, GatedEffect{Consumer: "c1"})
		if err != nil || ansReplay.Outcome != Replay || ansReplay.Spent {
			t.Fatalf("Gate(replay) = (%+v, %v)", ansReplay, err)
		}

		ansUnspendable, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusApproved}, GatedEffect{Consumer: "c1"})
		if err != nil || ansUnspendable.Outcome != Unspendable || ansUnspendable.Spent {
			t.Fatalf("Gate(unspendable) = (%+v, %v)", ansUnspendable, err)
		}

		ansErr, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusApproved, consumeErr: sentinel}, GatedEffect{Consumer: "c1"})
		if !errors.Is(err, sentinel) || ansErr.Failed != Spend {
			t.Fatalf("Gate(consume err) = (%+v, %v), want Failed=Spend", ansErr, err)
		}
	})

	t.Run("rejected status stays Refused", func(t *testing.T) {
		t.Parallel()
		ans, err := Gate(context.Background(), &p21Bridge{status: governance.GateStatusRejected}, GatedEffect{Ref: "ap-1"})
		if err != nil || ans.Outcome != Refused || ans.Status != governance.GateStatusRejected {
			t.Fatalf("Gate(rejected) = (%+v, %v)", ans, err)
		}
	})
}

func TestHoldLifecycleAndHelpersP21(t *testing.T) {
	t.Parallel()

	baseReq := governance.ApprovalRequest{
		SessionRef:  "sess-1",
		Action:      "tool.exec",
		SubjectKind: "tool",
		SubjectRef:  "bash",
	}
	matchingApproval := governance.Approval{
		ID:          "ap-100",
		SessionRef:  "sess-1",
		Action:      "tool.exec",
		SubjectKind: "tool",
		SubjectRef:  "bash",
		Status:      governance.GateStatusApproved,
		Review:      &governance.ApprovalReview{SelectedOption: "allow_once"},
	}

	t.Run("session allowance reuse short-circuits queue", func(t *testing.T) {
		t.Parallel()
		q := &p21AllowanceQueue{reuseRef: "allow-ref-1"}
		req := baseReq
		req.SessionAllowanceKey = "k-1"
		ans, err := Hold(context.Background(), q, HeldEffect{Request: req, Consumer: "c1"})
		if err != nil || ans.Outcome != Allowed || ans.Ref != "allow-ref-1" || ans.Status != governance.GateStatusApproved {
			t.Fatalf("Hold(allowance hit) = (%+v, %v)", ans, err)
		}
	})

	t.Run("session allowance recheck failure returns Failed=Recheck", func(t *testing.T) {
		t.Parallel()
		recheckErr := errors.New("authority revoked")
		q := &p21AllowanceQueue{reuseRef: "allow-ref-1"}
		req := baseReq
		req.SessionAllowanceKey = "k-1"
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: req,
			Recheck: func(context.Context) error { return recheckErr },
		})
		if !errors.Is(err, recheckErr) || ans.Failed != Recheck {
			t.Fatalf("Hold(allowance recheck err) = (%+v, %v)", ans, err)
		}
	})

	t.Run("shown false withdraws request and returns Unshown", func(t *testing.T) {
		t.Parallel()
		q := &p21Queue{reqApproval: governance.Approval{ID: "ap-unshown", Status: governance.GateStatusPending}}
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: baseReq,
			Shown:   func(governance.Approval) bool { return false },
		})
		if err != nil || ans.Outcome != Unshown || q.cancelCalls != 1 {
			t.Fatalf("Hold(unshown) = (%+v, %v) cancels=%d", ans, err, q.cancelCalls)
		}
	})

	t.Run("foreign answer returns Foreign without consuming", func(t *testing.T) {
		t.Parallel()
		foreign := matchingApproval
		foreign.Action = "other.action"
		q := &p21Queue{
			reqApproval:  governance.Approval{ID: "ap-100", Status: governance.GateStatusPending},
			waitApproval: foreign,
		}
		ans, err := Hold(context.Background(), q, HeldEffect{Request: baseReq})
		if err != nil || ans.Outcome != Foreign || ans.SelectedOption != "allow_once" {
			t.Fatalf("Hold(foreign) = (%+v, %v)", ans, err)
		}
	})

	t.Run("approved full path records SelectedOption and Spent", func(t *testing.T) {
		t.Parallel()
		q := &p21Queue{
			reqApproval:  governance.Approval{ID: "ap-100", Status: governance.GateStatusPending},
			waitApproval: matchingApproval,
			consumeRes:   governance.ApprovalConsumption{Granted: true},
		}
		ended := false
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Minute))
		defer cancel()
		ans, err := Hold(ctx, q, HeldEffect{
			Request:  baseReq,
			Consumer: "c1",
			Wait: func(context.Context, auth.Principal, string, time.Time) (func(), error) {
				return func() { ended = true }, nil
			},
			Recheck: func(context.Context) error { return nil },
		})
		if err != nil || ans.Outcome != Allowed || !ans.Spent || ans.SelectedOption != "allow_once" || !ended || q.cancelCalls != 0 {
			t.Fatalf("Hold(approved) = (%+v, %v) ended=%v cancels=%d", ans, err, ended, q.cancelCalls)
		}
	})

	t.Run("registerEffectWait chooses earlier of ctx deadline and policy expiry", func(t *testing.T) {
		t.Parallel()
		if _, err := registerEffectWait(context.Background(), HeldEffect{}, governance.Approval{}); err == nil {
			t.Fatal("expected error when neither context deadline nor request expiry is bounded")
		}
		if _, err := registerEffectWait(context.Background(), HeldEffect{}, governance.Approval{ExpiresAt: "not-a-timestamp"}); err == nil {
			t.Fatal("expected error for malformed ExpiresAt")
		}
		early := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
		late := early.Add(time.Hour)
		ctx, cancel := context.WithDeadline(context.Background(), late)
		defer cancel()
		var gotUntil time.Time
		_, err := registerEffectWait(ctx, HeldEffect{
			Wait: func(_ context.Context, _ auth.Principal, _ string, until time.Time) (func(), error) {
				gotUntil = until
				return func() {}, nil
			},
		}, governance.Approval{ID: "ap-1", ExpiresAt: model.NewTimestamp(early).String()})
		if err != nil || !gotUntil.Equal(early) {
			t.Fatalf("registerEffectWait until = (%v, %v), want %v", gotUntil, err, early)
		}
	})

	t.Run("withCause, spendOutcome, NewSingleUseConsumerID", func(t *testing.T) {
		t.Parallel()
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		baseErr := errors.New("driver interrupted")
		joined := withCause(cctx, baseErr)
		if !errors.Is(joined, baseErr) || !errors.Is(joined, context.Canceled) {
			t.Fatalf("withCause = %v, want both baseErr and context.Canceled", joined)
		}

		if o, sp := spendOutcome(true, false); o != Allowed || !sp {
			t.Errorf("spendOutcome(true,false) = (%v, %v)", o, sp)
		}
		if o, sp := spendOutcome(false, true); o != Replay || sp {
			t.Errorf("spendOutcome(false,true) = (%v, %v)", o, sp)
		}
		if o, sp := spendOutcome(false, false); o != Unspendable || sp {
			t.Errorf("spendOutcome(false,false) = (%v, %v)", o, sp)
		}

		id1 := NewSingleUseConsumerID()
		id2 := NewSingleUseConsumerID()
		if !strings.HasPrefix(id1, singleUseConsumerPrefix) || id1 == id2 {
			t.Fatalf("NewSingleUseConsumerID produced non-unique or malformed ids: %q vs %q", id1, id2)
		}
	})
}
