// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

func TestResolveRateLimitStoreCoverage(t *testing.T) {
	cases := []struct {
		name       string
		envVal     string
		engine     store.Engine
		wantPG     bool
		wantErrSub string
	}{
		{
			name:   "unset with sqlite selects in-process",
			envVal: "",
			engine: store.EngineSQLite,
			wantPG: false,
		},
		{
			name:   "unset with postgres selects in-process",
			envVal: "",
			engine: store.EnginePostgres,
			wantPG: false,
		},
		{
			name:   "explicit in-process with sqlite",
			envVal: "in-process",
			engine: store.EngineSQLite,
			wantPG: false,
		},
		{
			name:   "trimmed mixed-case in-process with postgres",
			envVal: "  IN-PROCESS \t",
			engine: store.EnginePostgres,
			wantPG: false,
		},
		{
			name:   "postgres with postgres engine succeeds",
			envVal: "postgres",
			engine: store.EnginePostgres,
			wantPG: true,
		},
		{
			name:   "trimmed mixed-case postgres with postgres engine succeeds",
			envVal: "  PoStGrEs\n",
			engine: store.EnginePostgres,
			wantPG: true,
		},
		{
			name:       "postgres with sqlite engine fails closed",
			envVal:     "postgres",
			engine:     store.EngineSQLite,
			wantErrSub: "requires --engine postgres",
		},
		{
			name:       "postgres with empty engine fails closed",
			envVal:     "postgres",
			engine:     "",
			wantErrSub: "requires --engine postgres",
		},
		{
			name:       "unknown backend value fails closed",
			envVal:     "redis",
			engine:     store.EnginePostgres,
			wantErrSub: "unknown value",
		},
		{
			name:       "another unknown backend value fails closed",
			envVal:     "memory",
			engine:     store.EngineSQLite,
			wantErrSub: "unknown value",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string {
				if key == envRateLimitStore {
					return tc.envVal
				}
				return ""
			}
			got, err := resolveRateLimitStore(getenv, tc.engine)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("resolveRateLimitStore() error = nil, want substring %q", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("resolveRateLimitStore() error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				if got {
					t.Fatal("resolveRateLimitStore() returned true on error")
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveRateLimitStore() unexpected error = %v", err)
			}
			if got != tc.wantPG {
				t.Fatalf("resolveRateLimitStore() = %v, want %v", got, tc.wantPG)
			}
		})
	}
}
