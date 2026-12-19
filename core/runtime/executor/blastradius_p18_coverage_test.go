// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"strings"
	"testing"
)

func TestDefaultBlastRadiusPolicyP18(t *testing.T) {
	t.Parallel()

	p := DefaultBlastRadiusPolicy()
	if p.MaxApplyDestructive != 0 {
		t.Fatalf("MaxApplyDestructive = %d, want 0", p.MaxApplyDestructive)
	}
	if !p.AllowDestroy {
		t.Fatalf("AllowDestroy = false, want true")
	}
	if p.MaxDestroyItems != 0 {
		t.Fatalf("MaxDestroyItems = %d, want 0 (unlimited)", p.MaxDestroyItems)
	}
}

func TestDestructiveCountP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		diff Diff
		want int
	}{
		{
			name: "empty diff",
			diff: Diff{},
			want: 0,
		},
		{
			name: "non-destructive creates and updates",
			diff: Diff{
				Creates: []ChangeItem{{Action: "create", Ref: "a"}},
				Updates: []ChangeItem{{Action: "update", Ref: "b"}},
			},
			want: 0,
		},
		{
			name: "deletes always count even if Destructive flag is false",
			diff: Diff{
				Deletes: []ChangeItem{{Action: "delete", Ref: "c"}, {Action: "delete", Ref: "d"}},
			},
			want: 2,
		},
		{
			name: "mix of deletes and destructive create/update replaces",
			diff: Diff{
				Creates: []ChangeItem{{Action: "create", Ref: "c1", Destructive: true}, {Action: "create", Ref: "c2"}},
				Updates: []ChangeItem{{Action: "replace", Ref: "u1", Destructive: true}, {Action: "update", Ref: "u2"}},
				Deletes: []ChangeItem{{Action: "delete", Ref: "d1"}},
			},
			want: 3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := destructiveCount(tc.diff); got != tc.want {
				t.Fatalf("destructiveCount = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestBlastRadiusPolicyDecideP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		policy      BlastRadiusPolicy
		diff        Diff
		intent      Intent
		wantAllowed bool
		wantSub     string
	}{
		{
			name:        "apply additive allowed under default policy",
			policy:      DefaultBlastRadiusPolicy(),
			diff:        NewDiff([]ChangeItem{{Action: "create", Ref: "svc"}}, nil, nil, true, "", ""),
			intent:      IntentApply,
			wantAllowed: true,
			wantSub:     "apply within blast-radius (additive, 1 change(s))",
		},
		{
			name:        "apply with delete blocked under default policy",
			policy:      DefaultBlastRadiusPolicy(),
			diff:        NewDiff(nil, nil, []ChangeItem{{Action: "delete", Ref: "svc"}}, false, "", ""),
			intent:      IntentApply,
			wantAllowed: false,
			wantSub:     "apply contains 1 destructive change(s)",
		},
		{
			name:        "apply with destructive update blocked when exceeding threshold",
			policy:      BlastRadiusPolicy{MaxApplyDestructive: 1, AllowDestroy: true},
			diff:        NewDiff(nil, []ChangeItem{{Action: "replace", Destructive: true}, {Action: "replace", Destructive: true}}, nil, false, "", ""),
			intent:      IntentApply,
			wantAllowed: false,
			wantSub:     "apply contains 2 destructive change(s)",
		},
		{
			name:        "apply with destructive changes allowed at exact threshold",
			policy:      BlastRadiusPolicy{MaxApplyDestructive: 2, AllowDestroy: true},
			diff:        NewDiff(nil, []ChangeItem{{Action: "replace", Destructive: true}}, []ChangeItem{{Action: "delete"}}, false, "", ""),
			intent:      IntentApply,
			wantAllowed: true,
			wantSub:     "apply within blast-radius (destructive, 2 change(s))",
		},
		{
			name:        "destroy allowed when AllowDestroy true and unlimited cap",
			policy:      DefaultBlastRadiusPolicy(),
			diff:        NewDiff(nil, nil, []ChangeItem{{Action: "delete"}, {Action: "delete"}, {Action: "delete"}}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: true,
			wantSub:     "approved teardown of 3 resource(s)",
		},
		{
			name:        "destroy blocked when AllowDestroy false",
			policy:      BlastRadiusPolicy{AllowDestroy: false},
			diff:        NewDiff(nil, nil, []ChangeItem{{Action: "delete"}}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: false,
			wantSub:     "AllowDestroy=false",
		},
		{
			name:        "destroy blocked when deletes exceed MaxDestroyItems",
			policy:      BlastRadiusPolicy{AllowDestroy: true, MaxDestroyItems: 2},
			diff:        NewDiff(nil, nil, []ChangeItem{{Action: "delete"}, {Action: "delete"}, {Action: "delete"}}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: false,
			wantSub:     "exceeds the blast-radius cap of 2",
		},
		{
			name:        "destroy allowed at exact MaxDestroyItems",
			policy:      BlastRadiusPolicy{AllowDestroy: true, MaxDestroyItems: 2},
			diff:        NewDiff(nil, nil, []ChangeItem{{Action: "delete"}, {Action: "delete"}}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: true,
			wantSub:     "approved teardown of 2 resource(s)",
		},
		{
			name:        "rollback always allowed even with destructive items and AllowDestroy false",
			policy:      BlastRadiusPolicy{MaxApplyDestructive: 0, AllowDestroy: false, MaxDestroyItems: 1},
			diff:        NewDiff(nil, nil, []ChangeItem{{Action: "delete"}, {Action: "delete"}}, false, "", ""),
			intent:      IntentRollback,
			wantAllowed: true,
			wantSub:     "rollback (recovery action) permitted",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.policy.Decide(tc.diff, tc.intent)
			if got.Allowed != tc.wantAllowed {
				t.Fatalf("Decide().Allowed = %v, want %v (reason=%q)", got.Allowed, tc.wantAllowed, got.Reason)
			}
			if !strings.Contains(got.Reason, tc.wantSub) {
				t.Fatalf("Decide().Reason = %q, want substring %q", got.Reason, tc.wantSub)
			}
		})
	}
}
