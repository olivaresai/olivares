// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package effectgate

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

type covBridge struct {
	openRef      string
	openStatus   string
	openHash     string
	openErr      error
	statusVal    string
	statusHash   string
	statusErr    error
	consumeGrant bool
	consumeRepl  bool
	consumeErr   error

	consumedConsumer string
	consumeCalls     int
}

func (b *covBridge) GateOnceForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	return b.openRef, b.openStatus, b.openHash, b.openErr
}

func (b *covBridge) GateUnspentForSession(context.Context, model.TenantID, string, string, string, string, string, string, string) (string, string, string, error) {
	return b.openRef, b.openStatus, b.openHash, b.openErr
}

func (b *covBridge) StatusScoped(context.Context, model.TenantID, string, string, string, string, string) (string, string, error) {
	return b.statusVal, b.statusHash, b.statusErr
}

func (b *covBridge) ConsumeApproval(_ context.Context, _ model.TenantID, _, consumerID, _ string) (bool, bool, error) {
	b.consumeCalls++
	b.consumedConsumer = consumerID
	return b.consumeGrant, b.consumeRepl, b.consumeErr
}

func TestGateOutcomesAndErrors(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("bridge failure")

	cases := []struct {
		name        string
		bridge      *covBridge
		effect      GatedEffect
		wantOutcome Outcome
		wantSpent   bool
		wantFailed  Step
		wantErr     error
		wantConsume int
	}{
		{
			name:       "open_error",
			bridge:     &covBridge{openErr: sentinel},
			effect:     GatedEffect{Action: "act"},
			wantFailed: Open,
			wantErr:    sentinel,
		},
		{
			name:       "status_scoped_error",
			bridge:     &covBridge{statusErr: sentinel},
			effect:     GatedEffect{Ref: "ap-9"},
			wantFailed: Open,
			wantErr:    sentinel,
		},
		{
			name:        "pending",
			bridge:      &covBridge{openRef: "ap-1", openStatus: governance.GateStatusPending},
			effect:      GatedEffect{},
			wantOutcome: Pending,
		},
		{
			name:        "break_glass_spend_once",
			bridge:      &covBridge{openRef: "bg-1", openStatus: governance.GateStatusBreakGlass},
			effect:      GatedEffect{Spend: SpendOnce},
			wantOutcome: Allowed,
			wantSpent:   true,
		},
		{
			name:        "break_glass_reuse_in_window",
			bridge:      &covBridge{openRef: "bg-2", openStatus: governance.GateStatusBreakGlass},
			effect:      GatedEffect{Spend: ReuseInWindow},
			wantOutcome: Allowed,
			wantSpent:   false,
		},
		{
			name:        "approved_reuse_in_window_skips_consume",
			bridge:      &covBridge{openRef: "ap-2", openStatus: governance.GateStatusApproved},
			effect:      GatedEffect{Spend: ReuseInWindow},
			wantOutcome: Allowed,
			wantSpent:   false,
			wantConsume: 0,
		},
		{
			name:        "approved_consume_error",
			bridge:      &covBridge{openRef: "ap-3", openStatus: governance.GateStatusApproved, consumeErr: sentinel},
			effect:      GatedEffect{Spend: SpendOnce, Consumer: "c-1"},
			wantFailed:  Spend,
			wantErr:     sentinel,
			wantConsume: 1,
		},
		{
			name:        "approved_replay",
			bridge:      &covBridge{openRef: "ap-4", openStatus: governance.GateStatusApproved, consumeRepl: true},
			effect:      GatedEffect{Spend: SpendOnce, Consumer: "c-1"},
			wantOutcome: Replay,
			wantSpent:   false,
			wantConsume: 1,
		},
		{
			name:        "approved_unspendable",
			bridge:      &covBridge{openRef: "ap-5", openStatus: governance.GateStatusApproved, consumeGrant: false, consumeRepl: false},
			effect:      GatedEffect{Spend: SpendOnce, Consumer: "c-1"},
			wantOutcome: Unspendable,
			wantSpent:   false,
			wantConsume: 1,
		},
		{
			name:        "rejected_status_refuses",
			bridge:      &covBridge{openRef: "ap-6", openStatus: governance.GateStatusRejected},
			effect:      GatedEffect{},
			wantOutcome: Refused,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ans, err := Gate(context.Background(), tc.bridge, tc.effect)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if ans.Outcome != tc.wantOutcome || ans.Spent != tc.wantSpent || ans.Failed != tc.wantFailed {
				t.Fatalf("answer = %+v, want outcome=%v spent=%v failed=%v", ans, tc.wantOutcome, tc.wantSpent, tc.wantFailed)
			}
			if tc.bridge.consumeCalls != tc.wantConsume {
				t.Fatalf("consumeCalls = %d, want %d", tc.bridge.consumeCalls, tc.wantConsume)
			}
		})
	}

	// Empty consumer on SpendOnce mints a fresh singleuse- consumer ID.
	b := &covBridge{openRef: "ap-mint", openStatus: governance.GateStatusApproved, consumeGrant: true}
	ans, err := Gate(context.Background(), b, GatedEffect{Spend: SpendOnce})
	if err != nil || ans.Outcome != Allowed || !ans.Spent {
		t.Fatalf("Gate mint consumer = %+v, %v", ans, err)
	}
	if !strings.HasPrefix(b.consumedConsumer, singleUseConsumerPrefix) {
		t.Fatalf("minted consumer = %q, want prefix %q", b.consumedConsumer, singleUseConsumerPrefix)
	}
}

type covQueue struct {
	reqOut     governance.Approval
	reqErr     error
	waitOut    governance.Approval
	waitErr    error
	cancelOut  governance.Approval
	cancelErr  error
	consumeOut governance.ApprovalConsumption
	consumeErr error

	reqCalls     int
	cancelCalls  int
	consumeCalls int
}

func (q *covQueue) Request(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest) (governance.Approval, error) {
	q.reqCalls++
	return q.reqOut, q.reqErr
}

func (q *covQueue) Wait(context.Context, model.TenantID, string) (governance.Approval, error) {
	return q.waitOut, q.waitErr
}

func (q *covQueue) Cancel(context.Context, model.TenantID, auth.Principal, string) (governance.Approval, error) {
	q.cancelCalls++
	return q.cancelOut, q.cancelErr
}

func (q *covQueue) Consume(context.Context, model.TenantID, string, string, string) (governance.ApprovalConsumption, error) {
	q.consumeCalls++
	return q.consumeOut, q.consumeErr
}

type covAllowanceQueue struct {
	covQueue
	reuseRef string
	reuseErr error
}

func (q *covAllowanceQueue) ReuseSessionAllowance(context.Context, model.TenantID, auth.Principal, governance.ApprovalRequest, string) (string, error) {
	return q.reuseRef, q.reuseErr
}

func TestHoldSessionAllowancePaths(t *testing.T) {
	t.Parallel()

	recheckErr := errors.New("recheck failed")
	reuseErr := errors.New("reuse failed")

	t.Run("recheck_error_blocks_reuse", func(t *testing.T) {
		q := &covAllowanceQueue{reuseRef: "allow-1"}
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: governance.ApprovalRequest{SessionAllowanceKey: "k1"},
			Recheck: func(context.Context) error { return recheckErr },
		})
		if !errors.Is(err, recheckErr) || ans.Failed != Recheck || q.reqCalls != 0 {
			t.Fatalf("got ans=%+v err=%v reqCalls=%d", ans, err, q.reqCalls)
		}
	})

	t.Run("reuse_error_fails_open", func(t *testing.T) {
		q := &covAllowanceQueue{reuseErr: reuseErr}
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: governance.ApprovalRequest{SessionAllowanceKey: "k1"},
		})
		if !errors.Is(err, reuseErr) || ans.Failed != Open || q.reqCalls != 0 {
			t.Fatalf("got ans=%+v err=%v reqCalls=%d", ans, err, q.reqCalls)
		}
	})

	t.Run("reuse_hit_allows_without_opening_request", func(t *testing.T) {
		q := &covAllowanceQueue{reuseRef: "allow-9"}
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: governance.ApprovalRequest{SessionAllowanceKey: "k1"},
		})
		if err != nil || ans.Outcome != Allowed || ans.Ref != "allow-9" || ans.Status != governance.GateStatusApproved || q.reqCalls != 0 {
			t.Fatalf("got ans=%+v err=%v reqCalls=%d", ans, err, q.reqCalls)
		}
	})

	t.Run("reuse_miss_falls_through_to_request", func(t *testing.T) {
		req := governance.ApprovalRequest{
			SessionAllowanceKey: "k1",
			SessionRef:          "s1",
			Action:              "a1",
			SubjectKind:         "tool",
			SubjectRef:          "sub1",
		}
		q := &covAllowanceQueue{
			covQueue: covQueue{
				reqOut:     governance.Approval{ID: "ap-1", Status: governance.GateStatusPending},
				waitOut:    governance.Approval{ID: "ap-1", Status: governance.GateStatusApproved, SessionRef: "s1", Action: "a1", SubjectKind: "tool", SubjectRef: "sub1"},
				consumeOut: governance.ApprovalConsumption{Granted: true},
			},
		}
		ans, err := Hold(context.Background(), q, HeldEffect{Request: req})
		if err != nil || ans.Outcome != Allowed || !ans.Spent || q.reqCalls != 1 {
			t.Fatalf("got ans=%+v err=%v reqCalls=%d", ans, err, q.reqCalls)
		}
	})
}

func TestHoldFlowBranches(t *testing.T) {
	t.Parallel()

	baseReq := governance.ApprovalRequest{
		SessionRef:  "sess-1",
		Action:      "tool.exec",
		SubjectKind: "tool",
		SubjectRef:  "sub-1",
	}
	matchingApproved := governance.Approval{
		ID:          "ap-1",
		Status:      governance.GateStatusApproved,
		SessionRef:  "sess-1",
		Action:      "tool.exec",
		SubjectKind: "tool",
		SubjectRef:  "sub-1",
		Review:      &governance.ApprovalReview{SelectedOption: "allow_once"},
	}

	t.Run("request_error", func(t *testing.T) {
		reqErr := errors.New("queue down")
		q := &covQueue{reqErr: reqErr}
		ans, err := Hold(context.Background(), q, HeldEffect{Request: baseReq})
		if !errors.Is(err, reqErr) || ans.Failed != Open {
			t.Fatalf("got ans=%+v err=%v", ans, err)
		}
	})

	t.Run("unshown_withdraws_request", func(t *testing.T) {
		q := &covQueue{
			reqOut:    governance.Approval{ID: "ap-1", Status: governance.GateStatusPending},
			cancelErr: errors.New("cancel failed"),
		}
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: baseReq,
			Shown:   func(governance.Approval) bool { return false },
			Log:     logger,
		})
		if err != nil || ans.Outcome != Unshown || q.cancelCalls != 1 {
			t.Fatalf("got ans=%+v err=%v cancelCalls=%d", ans, err, q.cancelCalls)
		}
	})

	t.Run("foreign_answer_refused_without_spend_or_cancel", func(t *testing.T) {
		foreign := matchingApproved
		foreign.SubjectRef = "other-subject"
		q := &covQueue{
			reqOut:  governance.Approval{ID: "ap-1", Status: governance.GateStatusPending},
			waitOut: foreign,
		}
		ans, err := Hold(context.Background(), q, HeldEffect{Request: baseReq})
		if err != nil || ans.Outcome != Foreign || ans.SelectedOption != "allow_once" || q.consumeCalls != 0 || q.cancelCalls != 0 {
			t.Fatalf("got ans=%+v err=%v consume=%d cancel=%d", ans, err, q.consumeCalls, q.cancelCalls)
		}
	})

	t.Run("rejected_answer_refuses_without_spend", func(t *testing.T) {
		rejected := matchingApproved
		rejected.Status = governance.GateStatusRejected
		q := &covQueue{
			reqOut:  governance.Approval{ID: "ap-1", Status: governance.GateStatusPending},
			waitOut: rejected,
		}
		ans, err := Hold(context.Background(), q, HeldEffect{Request: baseReq})
		if err != nil || ans.Outcome != Refused || ans.Status != governance.GateStatusRejected || q.consumeCalls != 0 {
			t.Fatalf("got ans=%+v err=%v consume=%d", ans, err, q.consumeCalls)
		}
	})

	t.Run("recheck_error_after_approval", func(t *testing.T) {
		recheckErr := errors.New("authority revoked")
		q := &covQueue{
			reqOut:  governance.Approval{ID: "ap-1", Status: governance.GateStatusPending},
			waitOut: matchingApproved,
		}
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: baseReq,
			Recheck: func(context.Context) error { return recheckErr },
		})
		if !errors.Is(err, recheckErr) || ans.Failed != Recheck || q.consumeCalls != 0 {
			t.Fatalf("got ans=%+v err=%v consume=%d", ans, err, q.consumeCalls)
		}
	})

	t.Run("consume_error_marks_spend_failed", func(t *testing.T) {
		spendErr := errors.New("db error")
		q := &covQueue{
			reqOut:     governance.Approval{ID: "ap-1", Status: governance.GateStatusPending},
			waitOut:    matchingApproved,
			consumeErr: spendErr,
		}
		ans, err := Hold(context.Background(), q, HeldEffect{Request: baseReq})
		if !errors.Is(err, spendErr) || ans.Failed != Spend {
			t.Fatalf("got ans=%+v err=%v", ans, err)
		}
	})

	t.Run("wait_registration_and_cleanup", func(t *testing.T) {
		expiry := time.Now().UTC().Add(30 * time.Second).Truncate(time.Second)
		ctxDeadline := expiry.Add(time.Minute)
		ctx, cancel := context.WithDeadline(context.Background(), ctxDeadline)
		defer cancel()

		var gotUntil time.Time
		endCalled := false
		q := &covQueue{
			reqOut:     governance.Approval{ID: "ap-1", Status: governance.GateStatusPending, ExpiresAt: model.NewTimestamp(expiry).String()},
			waitOut:    matchingApproved,
			consumeOut: governance.ApprovalConsumption{Granted: true},
		}
		ans, err := Hold(ctx, q, HeldEffect{
			Request: baseReq,
			Wait: func(_ context.Context, _ auth.Principal, _ string, until time.Time) (func(), error) {
				gotUntil = until
				return func() { endCalled = true }, nil
			},
		})
		if err != nil || ans.Outcome != Allowed || !ans.Spent || ans.SelectedOption != "allow_once" {
			t.Fatalf("got ans=%+v err=%v", ans, err)
		}
		if !endCalled {
			t.Error("endWait callback was not invoked")
		}
		if !gotUntil.Equal(expiry) {
			t.Errorf("registered until = %v, want earlier expiry %v", gotUntil, expiry)
		}
	})

	t.Run("wait_registration_errors_withdraw", func(t *testing.T) {
		// Unbounded context and empty ExpiresAt.
		q := &covQueue{reqOut: governance.Approval{ID: "ap-1", Status: governance.GateStatusPending}}
		ans, err := Hold(context.Background(), q, HeldEffect{
			Request: baseReq,
			Wait: func(context.Context, auth.Principal, string, time.Time) (func(), error) {
				return func() {}, nil
			},
		})
		if err == nil || ans.Failed != Register || q.cancelCalls != 1 {
			t.Fatalf("unbounded wait: ans=%+v err=%v cancel=%d", ans, err, q.cancelCalls)
		}

		// Malformed ExpiresAt timestamp.
		q2 := &covQueue{reqOut: governance.Approval{ID: "ap-2", Status: governance.GateStatusPending, ExpiresAt: "not-a-timestamp"}}
		ans2, err2 := Hold(context.Background(), q2, HeldEffect{
			Request: baseReq,
			Wait: func(context.Context, auth.Principal, string, time.Time) (func(), error) {
				return func() {}, nil
			},
		})
		if err2 == nil || ans2.Failed != Register || q2.cancelCalls != 1 {
			t.Fatalf("bad expires_at: ans=%+v err=%v cancel=%d", ans2, err2, q2.cancelCalls)
		}
	})
}

func TestPureHelpersSpendOutcomeWithCauseAndConsumerID(t *testing.T) {
	t.Parallel()

	outcomeCases := []struct {
		granted, replay bool
		wantOutcome     Outcome
		wantSpent       bool
	}{
		{true, false, Allowed, true},
		{false, true, Replay, false},
		{true, true, Replay, false},
		{false, false, Unspendable, false},
	}
	for _, tc := range outcomeCases {
		gotOut, gotSpent := spendOutcome(tc.granted, tc.replay)
		if gotOut != tc.wantOutcome || gotSpent != tc.wantSpent {
			t.Errorf("spendOutcome(%v, %v) = (%v, %v), want (%v, %v)",
				tc.granted, tc.replay, gotOut, gotSpent, tc.wantOutcome, tc.wantSpent)
		}
	}

	baseErr := errors.New("driver interrupted")
	if got := withCause(context.Background(), baseErr); got != baseErr {
		t.Errorf("withCause(active ctx) = %v, want %v", got, baseErr)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	joined := withCause(canceledCtx, baseErr)
	if !errors.Is(joined, baseErr) || !errors.Is(joined, context.Canceled) {
		t.Errorf("withCause(canceled ctx) = %v, want both baseErr and context.Canceled", joined)
	}
	if already := withCause(canceledCtx, context.Canceled); already != context.Canceled {
		t.Errorf("withCause(already wrapped) = %v, want exact context.Canceled", already)
	}

	id1 := NewSingleUseConsumerID()
	id2 := NewSingleUseConsumerID()
	if !strings.HasPrefix(id1, singleUseConsumerPrefix) || len(id1) != len(singleUseConsumerPrefix)+48 {
		t.Errorf("NewSingleUseConsumerID() = %q (len=%d), unexpected shape", id1, len(id1))
	}
	if id1 == id2 {
		t.Errorf("NewSingleUseConsumerID() produced duplicate IDs: %q", id1)
	}
}
