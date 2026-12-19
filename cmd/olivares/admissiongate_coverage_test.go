// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"reflect"
	"strings"
	"testing"

	coreadmission "github.com/olivaresai/olivares/core/admission"
)

func TestModuleActivityRunsCoverage(t *testing.T) {
	tests := []struct {
		name     string
		activity *moduleActivity
		module   string
		want     bool
	}{
		{name: "nil receiver defaults to running", activity: nil, module: "finops", want: true},
		{name: "unbound callback defaults to running", activity: &moduleActivity{}, module: "finops", want: true},
		{
			name: "bound callback allows matching module",
			activity: &moduleActivity{active: func(m string) bool {
				return m == "finops"
			}},
			module: "finops",
			want:   true,
		},
		{
			name: "bound callback disables non-matching module",
			activity: &moduleActivity{active: func(m string) bool {
				return m == "finops"
			}},
			module: "voice",
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.activity.runs(tc.module); got != tc.want {
				t.Fatalf("runs(%q) = %v, want %v", tc.module, got, tc.want)
			}
		})
	}
}

func TestModuleSetBindActivityCoverage(t *testing.T) {
	tests := []struct {
		name        string
		withHolder  bool
		activeFn    func(string) bool
		checkModule string
		wantRuns    bool
	}{
		{
			name:        "nil activity holder is a safe no-op",
			withHolder:  false,
			activeFn:    func(string) bool { return false },
			checkModule: "finops",
			wantRuns:    true,
		},
		{
			name:        "binds predicate returning false",
			withHolder:  true,
			activeFn:    func(m string) bool { return m == "governance" },
			checkModule: "finops",
			wantRuns:    false,
		},
		{
			name:        "binds predicate returning true",
			withHolder:  true,
			activeFn:    func(m string) bool { return m == "finops" },
			checkModule: "finops",
			wantRuns:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var set moduleSet
			if tc.withHolder {
				set.activity = &moduleActivity{}
			}
			set.bindActivity(tc.activeFn)
			if got := set.activity.runs(tc.checkModule); got != tc.wantRuns {
				t.Fatalf("set.activity.runs(%q) = %v, want %v", tc.checkModule, got, tc.wantRuns)
			}
		})
	}
}

func TestEngineGateAdmissionCoverage(t *testing.T) {
	tests := []struct {
		name      string
		scope     string
		keyPrefix string
		dims      coreadmission.SpendDims
	}{
		{
			name:      "session launch gate",
			scope:     "session_launch",
			keyPrefix: "launch",
			dims: coreadmission.SpendDims{
				ProviderRef: "anthropic",
				ModelRef:    "claude-sonnet",
				AgentRef:    "agent-1",
				SessionRef:  "sess-1",
			},
		},
		{
			name:      "model route gate",
			scope:     "model_route",
			keyPrefix: "route",
			dims: coreadmission.SpendDims{
				ProviderRef:  "openai",
				WorkspaceRef: "ws-1",
				Team:         "platform",
				Project:      "core",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			first := engineGateAdmission(tc.scope, tc.keyPrefix, tc.dims)
			second := engineGateAdmission(tc.scope, tc.keyPrefix, tc.dims)

			if first.Scope != tc.scope {
				t.Fatalf("Scope = %q, want %q", first.Scope, tc.scope)
			}
			if !reflect.DeepEqual(first.Dims, tc.dims) {
				t.Fatalf("Dims = %+v, want %+v", first.Dims, tc.dims)
			}
			if first.EstimateMicroUSD != engineGateNoEstimate || engineGateNoEstimate != 0 {
				t.Fatalf("EstimateMicroUSD = %d, want 0", first.EstimateMicroUSD)
			}
			if first.Unreachable != engineReserveUnreachable || engineReserveUnreachable != coreadmission.UnreachableDeny {
				t.Fatalf("Unreachable = %q, want %q", first.Unreachable, coreadmission.UnreachableDeny)
			}
			wantPrefix := tc.keyPrefix + "/"
			if !strings.HasPrefix(first.IdempotencyKey, wantPrefix) || len(first.IdempotencyKey) <= len(wantPrefix) {
				t.Fatalf("IdempotencyKey = %q, want prefix %q with non-empty id", first.IdempotencyKey, wantPrefix)
			}
			if first.IdempotencyKey == second.IdempotencyKey {
				t.Fatalf("consecutive calls reused IdempotencyKey %q", first.IdempotencyKey)
			}
		})
	}
}
