// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestSessionCostSinkPublishUnavailableCoverage(t *testing.T) {
	cases := []struct {
		name string
		sink *sessionCostSink
	}{
		{
			name: "nil sink receiver",
			sink: nil,
		},
		{
			name: "nil credentials and nil sessions",
			sink: &sessionCostSink{},
		},
		{
			name: "non-nil credentials with nil sessions",
			sink: &sessionCostSink{credentials: &auth.SessionCredentials{}},
		},
		{
			name: "nil credentials with non-nil sessions",
			sink: &sessionCostSink{sessions: &sessions.Module{}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.sink.PublishSessionCost(context.Background(), model.TenantID("tenant-1"), sessions.SessionCostSample{})
			if err == nil {
				t.Fatal("PublishSessionCost() = nil, want unavailable error")
			}
			if !strings.Contains(err.Error(), "unavailable") {
				t.Errorf("PublishSessionCost() = %q, want substring %q", err.Error(), "unavailable")
			}
		})
	}
}

func TestSessionCostActorCoverage(t *testing.T) {
	userID := model.ID("user-123")
	credID := model.ID("cred-456")

	cases := []struct {
		name      string
		agentRef  string
		principal auth.Principal
		want      string
	}{
		{
			name:      "explicit agent identity takes precedence over user principal",
			agentRef:  "agent:ops-bot",
			principal: auth.Principal{Kind: auth.KindUser, UserID: userID},
			want:      "agent:ops-bot",
		},
		{
			name:      "empty agent ref falls back to user principal actor",
			agentRef:  "",
			principal: auth.Principal{Kind: auth.KindUser, UserID: userID},
			want:      "user:" + userID.String(),
		},
		{
			name:      "empty agent ref falls back to token principal actor",
			agentRef:  "",
			principal: auth.Principal{Kind: auth.KindToken, CredID: credID},
			want:      "token:" + credID.String(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionCostActor(tc.agentRef, tc.principal); got != tc.want {
				t.Errorf("sessionCostActor(%q, ...) = %q, want %q", tc.agentRef, got, tc.want)
			}
		})
	}
}

func TestSessionListPriceCoverage(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		modelRef string
		tokens   sessions.TurnTokens
		wantOK   bool
	}{
		{
			name:     "unknown provider and model returns false",
			provider: "unknown-provider",
			modelRef: "unknown-model-xyz",
			tokens:   sessions.TurnTokens{UncachedInput: 1000, Output: 500},
			wantOK:   false,
		},
		{
			name:     "empty provider and model returns false",
			provider: "",
			modelRef: "",
			tokens:   sessions.TurnTokens{},
			wantOK:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cost, ok := sessionListPrice(tc.provider, tc.modelRef, tc.tokens)
			if ok != tc.wantOK {
				t.Errorf("sessionListPrice(%q, %q, ...) ok = %v, want %v", tc.provider, tc.modelRef, ok, tc.wantOK)
			}
			if !tc.wantOK && cost != 0 {
				t.Errorf("sessionListPrice(%q, %q, ...) cost = %d, want 0 when ok=false", tc.provider, tc.modelRef, cost)
			}
		})
	}
}
