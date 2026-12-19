// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package event_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/event"
)

func TestGovernanceConstants(t *testing.T) {
	t.Parallel()

	if event.TypeApprovalRequested != "approval.requested" {
		t.Errorf("TypeApprovalRequested = %q, want approval.requested", event.TypeApprovalRequested)
	}
	if event.TypeApprovalResolved != "approval.resolved" {
		t.Errorf("TypeApprovalResolved = %q, want approval.resolved", event.TypeApprovalResolved)
	}
	if event.TypePolicyChanged != "policy.changed" {
		t.Errorf("TypePolicyChanged = %q, want policy.changed", event.TypePolicyChanged)
	}

	opCases := []struct {
		name string
		got  string
		want string
	}{
		{"created", event.PolicyOpCreated, "created"},
		{"updated", event.PolicyOpUpdated, "updated"},
		{"deleted", event.PolicyOpDeleted, "deleted"},
	}
	for _, tc := range opCases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("op = %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestGovernanceJSONOmitZeroTimes(t *testing.T) {
	t.Parallel()

	when := time.Date(2026, 10, 12, 9, 15, 0, 0, time.UTC)

	t.Run("approval_request_zero_times_omitted", func(t *testing.T) {
		raw, err := json.Marshal(event.ApprovalRequest{
			ApprovalID:        "ap-1",
			Action:            "agent.delete",
			SubjectKind:       "agent",
			RiskTier:          "high",
			RequiredApprovals: 2,
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		text := string(raw)
		if strings.Contains(text, "ExpiresAt") || strings.Contains(text, "EscalateAt") {
			t.Errorf("zero timestamps should be omitted: %s", text)
		}
	})

	t.Run("approval_request_nonzero_times_preserved", func(t *testing.T) {
		in := event.ApprovalRequest{
			ApprovalID:        "ap-2",
			Action:            "agent.rotate",
			SubjectKind:       "agent",
			RiskTier:          "critical",
			RequiredApprovals: 2,
			PolicyRef:         "pol-9",
			ExpiresAt:         when.Add(time.Hour),
			EscalateAt:        when.Add(30 * time.Minute),
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out event.ApprovalRequest
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !out.ExpiresAt.Equal(in.ExpiresAt) || !out.EscalateAt.Equal(in.EscalateAt) {
			t.Fatalf("round-trip timestamps mismatch: got %+v, want %+v", out, in)
		}
	})

	t.Run("approval_resolution_zero_decided_at_omitted", func(t *testing.T) {
		raw, err := json.Marshal(event.ApprovalResolution{
			ApprovalID: "ap-3",
			Outcome:    "canceled",
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(raw), "DecidedAt") {
			t.Errorf("zero DecidedAt should be omitted: %s", raw)
		}
	})

	t.Run("policy_change_json_round_trip", func(t *testing.T) {
		in := event.PolicyChange{
			PolicyID: "pol-1",
			Kind:     "approval",
			Op:       event.PolicyOpDeleted,
			Enabled:  false,
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out event.PolicyChange
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out != in {
			t.Fatalf("PolicyChange mismatch: got %+v, want %+v", out, in)
		}
	})
}

func TestGovernanceAccessorsEdgeCasesTable(t *testing.T) {
	t.Parallel()

	reqVal := event.ApprovalRequest{ApprovalID: "ap-1", Action: "rotate"}
	resVal := event.ApprovalResolution{ApprovalID: "ap-1", Outcome: "approved", ApproveCount: 1}
	polVal := event.PolicyChange{PolicyID: "pol-1", Kind: "abac", Op: event.PolicyOpCreated, Enabled: true}

	t.Run("approval_request_of", func(t *testing.T) {
		cases := []struct {
			name   string
			ev     event.Event
			wantOK bool
		}{
			{"value_payload", event.Event{Type: event.TypeApprovalRequested, Payload: reqVal}, true},
			{"pointer_payload", event.Event{Type: event.TypeApprovalRequested, Payload: &reqVal}, true},
			{"nil_payload", event.Event{Type: event.TypeApprovalRequested, Payload: nil}, false},
			{"wrong_event_type", event.Event{Type: event.TypeApprovalResolved, Payload: reqVal}, false},
			{"string_payload", event.Event{Type: event.TypeApprovalRequested, Payload: "bad"}, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := event.ApprovalRequestOf(tc.ev)
				if ok != tc.wantOK {
					t.Fatalf("ApprovalRequestOf() ok = %v, want %v", ok, tc.wantOK)
				}
				if ok && got != reqVal {
					t.Errorf("ApprovalRequestOf() = %+v, want %+v", got, reqVal)
				}
			})
		}
	})

	t.Run("approval_resolution_of", func(t *testing.T) {
		cases := []struct {
			name   string
			ev     event.Event
			wantOK bool
		}{
			{"value_payload", event.Event{Type: event.TypeApprovalResolved, Payload: resVal}, true},
			{"pointer_payload", event.Event{Type: event.TypeApprovalResolved, Payload: &resVal}, true},
			{"nil_payload", event.Event{Type: event.TypeApprovalResolved, Payload: nil}, false},
			{"wrong_event_type", event.Event{Type: event.TypePolicyChanged, Payload: resVal}, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := event.ApprovalResolutionOf(tc.ev)
				if ok != tc.wantOK {
					t.Fatalf("ApprovalResolutionOf() ok = %v, want %v", ok, tc.wantOK)
				}
				if ok && got != resVal {
					t.Errorf("ApprovalResolutionOf() = %+v, want %+v", got, resVal)
				}
			})
		}
	})

	t.Run("policy_change_of", func(t *testing.T) {
		cases := []struct {
			name   string
			ev     event.Event
			wantOK bool
		}{
			{"value_payload", event.Event{Type: event.TypePolicyChanged, Payload: polVal}, true},
			{"pointer_payload", event.Event{Type: event.TypePolicyChanged, Payload: &polVal}, true},
			{"nil_payload", event.Event{Type: event.TypePolicyChanged, Payload: nil}, false},
			{"wrong_event_type", event.Event{Type: event.TypeApprovalRequested, Payload: polVal}, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := event.PolicyChangeOf(tc.ev)
				if ok != tc.wantOK {
					t.Fatalf("PolicyChangeOf() ok = %v, want %v", ok, tc.wantOK)
				}
				if ok && got != polVal {
					t.Errorf("PolicyChangeOf() = %+v, want %+v", got, polVal)
				}
			})
		}
	})
}
