// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
	"time"
)

func TestManagedStopAdmissionTimeoutCoverage(t *testing.T) {
	cases := []struct {
		name       string
		envVal     string
		want       time.Duration
		wantErrSub string
	}{
		{
			name:   "unset uses default",
			envVal: "",
			want:   defaultManagedStopAdmissionTimeout,
		},
		{
			name:   "whitespace-only uses default",
			envVal: "  \t\n ",
			want:   defaultManagedStopAdmissionTimeout,
		},
		{
			name:   "valid seconds duration",
			envVal: "5s",
			want:   5 * time.Second,
		},
		{
			name:   "trimmed milliseconds duration",
			envVal: "  250ms\n",
			want:   250 * time.Millisecond,
		},
		{
			name:   "compound minutes and seconds duration",
			envVal: "1m30s",
			want:   90 * time.Second,
		},
		{
			name:       "zero duration rejected",
			envVal:     "0s",
			wantErrSub: "must be a positive duration",
		},
		{
			name:       "negative duration rejected",
			envVal:     "-5s",
			wantErrSub: "must be a positive duration",
		},
		{
			name:       "unparseable string rejected",
			envVal:     "not-a-duration",
			wantErrSub: "is not a duration",
		},
		{
			name:       "missing duration unit rejected",
			envVal:     "10",
			wantErrSub: "is not a duration",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string {
				if key == envManagedStopAdmissionTimeout {
					return tc.envVal
				}
				return ""
			}
			got, err := managedStopAdmissionTimeout(getenv)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("managedStopAdmissionTimeout() error = nil, want substring %q", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("managedStopAdmissionTimeout() error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				if got != 0 {
					t.Fatalf("managedStopAdmissionTimeout() duration = %v on error, want 0", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("managedStopAdmissionTimeout() unexpected error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("managedStopAdmissionTimeout() = %v, want %v", got, tc.want)
			}
		})
	}
}
