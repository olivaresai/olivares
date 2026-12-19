// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package exitcode

import (
	"errors"
	"fmt"
	"testing"
)

func TestExitCodeContractConstants(t *testing.T) {
	cases := []struct {
		name string
		got  int
		want int
	}{
		{name: "OK", got: OK, want: 0},
		{name: "Err", got: Err, want: 1},
		{name: "Usage", got: Usage, want: 2},
		{name: "Auth", got: Auth, want: 3},
		{name: "NotFound", got: NotFound, want: 4},
		{name: "Conflict", got: Conflict, want: 5},
		{name: "Server", got: Server, want: 6},
		{name: "Degraded", got: Degraded, want: 7},
		{name: "Indeterminate", got: Indeterminate, want: 8},
		{name: "Edition", got: Edition, want: 9},
		{name: "SessionFailed", got: SessionFailed, want: 10},
		{name: "ApprovalRequired", got: ApprovalRequired, want: 11},
		{name: "RunTimeout", got: RunTimeout, want: 12},
		{name: "CostCap", got: CostCap, want: 13},
		{name: "SessionLimit", got: SessionLimit, want: 14},
		{name: "Refused", got: Refused, want: 15},
	}

	seen := make(map[int]string, len(cases))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("constant %s = %d, want %d", tc.name, tc.got, tc.want)
			}
			if prev, dup := seen[tc.got]; dup {
				t.Fatalf("duplicate exit code %d shared by %s and %s", tc.got, prev, tc.name)
			}
			seen[tc.got] = tc.name
		})
	}
}

func TestNewFromHasAndSilent(t *testing.T) {
	sentinel := errors.New("boom")

	cases := []struct {
		name       string
		err        error
		wantCode   int
		wantHas    bool
		wantSilent bool
		wantMsg    string
		wantTarget error
	}{
		{
			name:       "nil error",
			err:        nil,
			wantCode:   Err,
			wantHas:    false,
			wantSilent: false,
			wantMsg:    "",
		},
		{
			name:       "plain unclassified error",
			err:        sentinel,
			wantCode:   Err,
			wantHas:    false,
			wantSilent: false,
			wantMsg:    "boom",
			wantTarget: sentinel,
		},
		{
			name:       "classified generic Err distinguishes Has from unclassified",
			err:        New(Err, sentinel),
			wantCode:   Err,
			wantHas:    true,
			wantSilent: false,
			wantMsg:    "boom",
			wantTarget: sentinel,
		},
		{
			name:       "classified Usage error",
			err:        New(Usage, sentinel),
			wantCode:   Usage,
			wantHas:    true,
			wantSilent: false,
			wantMsg:    "boom",
			wantTarget: sentinel,
		},
		{
			name:       "silent coded exit with nil cause",
			err:        New(Degraded, nil),
			wantCode:   Degraded,
			wantHas:    true,
			wantSilent: true,
			wantMsg:    "",
		},
		{
			name:       "wrapped coded error preserves code and cause",
			err:        fmt.Errorf("outer context: %w", New(Auth, sentinel)),
			wantCode:   Auth,
			wantHas:    true,
			wantSilent: false,
			wantMsg:    "outer context: boom",
			wantTarget: sentinel,
		},
		{
			name:       "wrapped silent coded error stays silent",
			err:        fmt.Errorf("status: %w", New(Indeterminate, nil)),
			wantCode:   Indeterminate,
			wantHas:    true,
			wantSilent: true,
			wantMsg:    "status: ",
		},
		{
			name:       "joined errors find embedded coded error",
			err:        errors.Join(errors.New("plain"), New(Conflict, sentinel)),
			wantCode:   Conflict,
			wantHas:    true,
			wantSilent: false,
			wantMsg:    "plain\nboom",
			wantTarget: sentinel,
		},
		{
			name:       "outer coded error wins over inner coded error",
			err:        New(Refused, New(Server, sentinel)),
			wantCode:   Refused,
			wantHas:    true,
			wantSilent: false,
			wantMsg:    "boom",
			wantTarget: sentinel,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := From(tc.err); got != tc.wantCode {
				t.Errorf("From() = %d, want %d", got, tc.wantCode)
			}
			if got := Has(tc.err); got != tc.wantHas {
				t.Errorf("Has() = %t, want %t", got, tc.wantHas)
			}
			if got := Silent(tc.err); got != tc.wantSilent {
				t.Errorf("Silent() = %t, want %t", got, tc.wantSilent)
			}
			if tc.err != nil && tc.err.Error() != tc.wantMsg {
				t.Errorf("Error() = %q, want %q", tc.err.Error(), tc.wantMsg)
			}
			if tc.wantTarget != nil && !errors.Is(tc.err, tc.wantTarget) {
				t.Errorf("errors.Is(%v, %v) = false, want true", tc.err, tc.wantTarget)
			}
		})
	}
}

func TestOrPrecedence(t *testing.T) {
	sentinel := errors.New("bad pin")

	cases := []struct {
		name     string
		fallback int
		in       error
		wantNil  bool
		wantCode int
		wantHas  bool
	}{
		{
			name:     "nil remains nil",
			fallback: Server,
			in:       nil,
			wantNil:  true,
		},
		{
			name:     "unclassified error takes fallback",
			fallback: Server,
			in:       sentinel,
			wantCode: Server,
			wantHas:  true,
		},
		{
			name:     "pre-classified Usage is not overridden by Server fallback",
			fallback: Server,
			in:       New(Usage, sentinel),
			wantCode: Usage,
			wantHas:  true,
		},
		{
			name:     "wrapped pre-classified Usage is not overridden",
			fallback: Server,
			in:       fmt.Errorf("transport: %w", New(Usage, sentinel)),
			wantCode: Usage,
			wantHas:  true,
		},
		{
			name:     "explicitly classified Err is preserved over different fallback",
			fallback: NotFound,
			in:       New(Err, sentinel),
			wantCode: Err,
			wantHas:  true,
		},
		{
			name:     "silent coded error is preserved untouched",
			fallback: Server,
			in:       New(Degraded, nil),
			wantCode: Degraded,
			wantHas:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Or(tc.fallback, tc.in)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("Or() = %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("Or() = nil, want non-nil")
			}
			if code := From(got); code != tc.wantCode {
				t.Errorf("From(Or()) = %d, want %d", code, tc.wantCode)
			}
			if has := Has(got); has != tc.wantHas {
				t.Errorf("Has(Or()) = %t, want %t", has, tc.wantHas)
			}
			if tc.in != nil && !errors.Is(got, tc.in) {
				t.Errorf("Or() broke error chain: %v does not wrap %v", got, tc.in)
			}
		})
	}
}
