// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestWorkitemModelCoverageWorkError(t *testing.T) {
	t.Parallel()

	rootCause := errors.New("db unreachable")

	cases := []struct {
		name        string
		err         error
		wantNil     bool
		wantStatus  int
		wantCode    string
		wantVerdict AssessmentVerdict
		wantMsg     string
		wantCause   error
	}{
		{
			name:        "broken error",
			err:         broken(400, "invalid_field"),
			wantStatus:  400,
			wantCode:    "invalid_field",
			wantVerdict: VerdictBroken,
			wantMsg:     "invalid_field",
		},
		{
			name:        "unknown error with cause",
			err:         unknown("store_unavailable", rootCause),
			wantStatus:  503,
			wantCode:    "store_unavailable",
			wantVerdict: VerdictUnknown,
			wantMsg:     "store_unavailable: db unreachable",
			wantCause:   rootCause,
		},
		{
			name:        "unknown error without cause",
			err:         unknown("resolver_absent", nil),
			wantStatus:  503,
			wantCode:    "resolver_absent",
			wantVerdict: VerdictUnknown,
			wantMsg:     "resolver_absent",
		},
		{
			name:        "wrapped work error unwraps via asWorkError",
			err:         fmt.Errorf("outer: %w", broken(409, "stale_version")),
			wantStatus:  409,
			wantCode:    "stale_version",
			wantVerdict: VerdictBroken,
			wantMsg:     "stale_version",
		},
		{
			name:    "plain error is not a workError",
			err:     errors.New("plain"),
			wantNil: true,
		},
		{
			name:    "nil error returns nil",
			err:     nil,
			wantNil: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			we := asWorkError(tc.err)
			if tc.wantNil {
				if we != nil {
					t.Fatalf("asWorkError(%v) = %+v, want nil", tc.err, we)
				}
				return
			}
			if we == nil {
				t.Fatalf("asWorkError(%v) = nil, want non-nil", tc.err)
			}
			if we.status != tc.wantStatus || we.code != tc.wantCode || we.verdict != tc.wantVerdict {
				t.Fatalf("workError = (status=%d code=%q verdict=%q), want (status=%d code=%q verdict=%q)",
					we.status, we.code, we.verdict, tc.wantStatus, tc.wantCode, tc.wantVerdict)
			}
			if we.Error() != tc.wantMsg {
				t.Fatalf("workError.Error() = %q, want %q", we.Error(), tc.wantMsg)
			}
			if !errors.Is(we.Unwrap(), tc.wantCause) {
				t.Fatalf("workError.Unwrap() = %v, want %v", we.Unwrap(), tc.wantCause)
			}
		})
	}
}

func TestWorkitemModelCoverageBoundedToken(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		value string
		limit int
		want  bool
	}{
		{name: "single letter", value: "a", limit: 1, want: true},
		{name: "single digit", value: "0", limit: 1, want: true},
		{name: "mixed allowed punctuation", value: "work_item.v1-ok", limit: 32, want: true},
		{name: "empty rejected", value: "", limit: 10, want: false},
		{name: "exceeds limit", value: "abcd", limit: 3, want: false},
		{name: "zero limit", value: "a", limit: 0, want: false},
		{name: "leading hyphen", value: "-abc", limit: 10, want: false},
		{name: "leading underscore", value: "_abc", limit: 10, want: false},
		{name: "leading dot", value: ".abc", limit: 10, want: false},
		{name: "uppercase rejected", value: "Abc", limit: 10, want: false},
		{name: "space rejected", value: "a b", limit: 10, want: false},
		{name: "invalid utf8 rejected", value: "a\xffb", limit: 10, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := boundedToken(tc.value, tc.limit); got != tc.want {
				t.Fatalf("boundedToken(%q, %d) = %v, want %v", tc.value, tc.limit, got, tc.want)
			}
		})
	}
}

func TestWorkitemModelCoverageBoundedText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		value   string
		minimum int
		limit   int
		want    bool
	}{
		{name: "empty allowed when min is zero", value: "", minimum: 0, limit: 10, want: true},
		{name: "empty rejected when min is one", value: "", minimum: 1, limit: 10, want: false},
		{name: "exact minimum", value: "ab", minimum: 2, limit: 4, want: true},
		{name: "exact limit", value: "abcd", minimum: 2, limit: 4, want: true},
		{name: "over limit", value: "abcde", minimum: 2, limit: 4, want: false},
		{name: "valid multibyte utf8 within byte limit", value: "caf\u00e9", minimum: 1, limit: 5, want: true},
		{name: "valid multibyte utf8 over byte limit", value: "caf\u00e9", minimum: 1, limit: 4, want: false},
		{name: "invalid utf8 rejected", value: "ok\xfe", minimum: 1, limit: 10, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := boundedText(tc.value, tc.minimum, tc.limit); got != tc.want {
				t.Fatalf("boundedText(%q, %d, %d) = %v, want %v", tc.value, tc.minimum, tc.limit, got, tc.want)
			}
		})
	}
}

func TestWorkitemModelCoverageCanonicalJSON(t *testing.T) {
	t.Parallel()

	t.Run("valid inputs produce deterministic unescaped JSON without trailing newline", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			in   any
			want string
		}{
			{
				name: "lexical key ordering and no html escaping",
				in: map[string]any{
					"z": "a < b & c > d",
					"a": 42,
					"m": []any{-7, 0, "ok"},
				},
				want: `{"a":42,"m":[-7,0,"ok"],"z":"a < b & c > d"}`,
			},
			{
				name: "struct with nested context refs",
				in: ContextRef{
					Kind: "commit",
					Ref:  "abc123",
					Hash: "sha256:00",
				},
				want: `{"hash":"sha256:00","kind":"commit","ref":"abc123"}`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got, err := canonicalJSON(tc.in)
				if err != nil {
					t.Fatalf("canonicalJSON(%#v) err = %v", tc.in, err)
				}
				if string(got) != tc.want {
					t.Fatalf("canonicalJSON() = %q, want %q", string(got), tc.want)
				}
				if bytes.HasSuffix(got, []byte{'\n'}) {
					t.Fatalf("canonicalJSON() unexpectedly kept trailing newline: %q", string(got))
				}
			})
		}
	})

	t.Run("rejects fractional numbers and unmarshalable values", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			in   any
		}{
			{name: "top-level float", in: 1.5},
			{name: "nested float in map", in: map[string]any{"nested": map[string]any{"ratio": 0.25}}},
			{name: "nested float in slice", in: []any{1, 2.75}},
			{name: "unmarshalable func", in: func() {}},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if got, err := canonicalJSON(tc.in); err == nil {
					t.Fatalf("canonicalJSON(%#v) = %q, want error", tc.in, string(got))
				}
			})
		}
	})

	t.Run("rejectFractionalNumbers directly handles json.Number edge cases", func(t *testing.T) {
		t.Parallel()
		if err := rejectFractionalNumbers(json.Number("9223372036854775807")); err != nil {
			t.Fatalf("max int64 rejected: %v", err)
		}
		if err := rejectFractionalNumbers(json.Number("9223372036854775808")); err == nil {
			t.Fatalf("int64 overflow should be rejected")
		}
		if err := rejectFractionalNumbers(json.Number("1.0")); err == nil {
			t.Fatalf("decimal notation 1.0 should be rejected")
		}
	})
}

func TestWorkitemModelCoverageHashBytesAndSetOf(t *testing.T) {
	t.Parallel()

	for _, input := range [][]byte{nil, {}, []byte("olivares-workitem")} {
		want := sha256.Sum256(input)
		got := hashBytes(input)
		if !bytes.Equal(got, want[:]) {
			t.Fatalf("hashBytes(%q) = %x, want %x", input, got, want)
		}
	}

	empty := setOf()
	if len(empty) != 0 {
		t.Fatalf("setOf() len = %d, want 0", len(empty))
	}
	s := setOf("alpha", "beta", "alpha")
	if len(s) != 2 || !s["alpha"] || !s["beta"] || s["gamma"] {
		t.Fatalf("unexpected setOf result: %+v", s)
	}

	for _, status := range []string{"completed", "failed", "canceled"} {
		if !terminalWorkStatuses[status] {
			t.Fatalf("terminalWorkStatuses missing %q", status)
		}
	}
	for _, status := range []string{"open", "in_progress", "blocked", "cancelled"} { //nolint:misspell // intentional UK-spelling negative test
		if terminalWorkStatuses[status] {
			t.Fatalf("terminalWorkStatuses unexpectedly contains %q", status)
		}
	}
}

func TestWorkitemModelCoverageJSONWireRedaction(t *testing.T) {
	t.Parallel()

	// AssessmentVerdict constants are distinct non-empty sentinels.
	verdicts := setOf(string(VerdictClean), string(VerdictBroken), string(VerdictUnknown))
	if len(verdicts) != 3 {
		t.Fatalf("AssessmentVerdict constants must be distinct: %+v", verdicts)
	}

	// WorkPrincipal never serializes any authenticated state.
	rawPrincipal, err := json.Marshal(WorkPrincipal{
		ActorKind:         "agent",
		ActorRef:          "agent-1",
		Actor:             "agent:agent-1",
		Admin:             true,
		SessionID:         "osn_" + model.NewID().String(),
		SessionRunRef:     model.NewID().String(),
		SessionFence:      7,
		PurposeRestricted: true,
	})
	if err != nil {
		t.Fatalf("marshal WorkPrincipal: %v", err)
	}
	if string(rawPrincipal) != "{}" {
		t.Fatalf("WorkPrincipal marshaled as %s, want {}", string(rawPrincipal))
	}

	// CommandResult omits transport-only Replayed metadata.
	rawResult, err := json.Marshal(CommandResult{
		Verdict:    VerdictClean,
		Code:       "ok",
		CommandID:  model.NewID(),
		ResultKind: "work_item",
		EventID:    model.NewID(),
		EventSeq:   1,
		OwnerEpoch: 2,
		PlanHash:   "abc",
		AuditSeq:   3,
		Replayed:   true,
	})
	if err != nil {
		t.Fatalf("marshal CommandResult: %v", err)
	}
	if strings.Contains(strings.ToLower(string(rawResult)), "replayed") {
		t.Fatalf("CommandResult leaked Replayed into JSON: %s", string(rawResult))
	}

	// WorkCommand omits server-filled route metadata fields.
	rawCmd, err := json.Marshal(WorkCommand{
		Command:          "work_item.create",
		Title:            "Ship coverage tests",
		ExpectedVersion:  99,
		IdempotencyKey:   "idem-secret-key",
		ExpectedPlanHash: "plan-secret-hash",
		CommandScope:     "rest.work.create",
		HTTPMethod:       "POST",
	})
	if err != nil {
		t.Fatalf("marshal WorkCommand: %v", err)
	}
	for _, forbidden := range []string{"idem-secret-key", "plan-secret-hash", "rest.work.create", "POST", "expected_version"} {
		if strings.Contains(string(rawCmd), forbidden) {
			t.Fatalf("WorkCommand leaked server-only metadata %q in JSON: %s", forbidden, string(rawCmd))
		}
	}
}

func TestWorkitemModelCoverageOutboxClaimPolicyFunc(t *testing.T) {
	t.Parallel()

	families := setOf(
		string(WorkEventFamilyWork),
		string(WorkEventFamilyCommunication),
		string(WorkEventFamilyProtocol),
		string(WorkEventFamilyUnknown),
	)
	if len(families) != 4 {
		t.Fatalf("WorkEventFamily constants must be distinct: %+v", families)
	}

	sentinelErr := errors.New("policy cannot look")
	wantCandidate := WorkOutboxCandidate{
		TenantID:      model.NewTenantID(),
		WorkspaceID:   model.NewID(),
		EventID:       model.NewID(),
		AggregateKind: "work_item",
		AggregateID:   model.NewID(),
		Sequence:      4,
		Type:          "work.item.created",
		Family:        WorkEventFamilyWork,
	}

	cases := []struct {
		name      string
		allow     bool
		err       error
		wantAllow bool
		wantErr   error
	}{
		{name: "allows candidate", allow: true, wantAllow: true},
		{name: "skips candidate", allow: false, wantAllow: false},
		{name: "propagates policy error", allow: false, err: sentinelErr, wantAllow: false, wantErr: sentinelErr},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var seen WorkOutboxCandidate
			var policy WorkOutboxClaimPolicy = WorkOutboxClaimPolicyFunc(func(_ context.Context, c WorkOutboxCandidate) (bool, error) {
				seen = c
				return tc.allow, tc.err
			})
			got, err := policy.AllowWorkOutboxClaim(context.Background(), wantCandidate)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("AllowWorkOutboxClaim err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.wantAllow {
				t.Fatalf("AllowWorkOutboxClaim = %v, want %v", got, tc.wantAllow)
			}
			if seen != wantCandidate {
				t.Fatalf("policy saw candidate %+v, want %+v", seen, wantCandidate)
			}
		})
	}
}
