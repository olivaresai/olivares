// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCredentialModeStringAndExpiredP15(t *testing.T) {
	t.Parallel()

	modeTests := []struct {
		mode Mode
		want string
	}{
		{ModeRead, "read"},
		{ModeWrite, "write"},
		{Mode(99), "read"},
	}
	for _, tc := range modeTests {
		if got := tc.mode.String(); got != tc.want {
			t.Fatalf("Mode(%d).String() = %q, want %q", tc.mode, got, tc.want)
		}
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	expTests := []struct {
		name     string
		notAfter time.Time
		want     bool
	}{
		{"zero notAfter fails closed", time.Time{}, true},
		{"past expiry", now.Add(-time.Second), true},
		{"exact boundary is expired", now, true},
		{"future expiry", now.Add(time.Second), false},
	}
	for _, tc := range expTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := Credential{NotAfter: tc.notAfter}
			if got := c.Expired(now); got != tc.want {
				t.Fatalf("Expired() = %v, want %v", got, tc.want)
			}
		})
	}

	if (Credential{}).Bearer() {
		t.Fatalf("empty Credential.Bearer() = true, want false")
	}
	if !(Credential{Token: "tok"}).Bearer() {
		t.Fatalf("Credential with token Bearer() = false, want true")
	}
}

func TestDenyCredentialSourceAndMintFuncP15(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	req := MintRequest{Environment: "prod", Target: "app", Runtime: "docker", Mode: ModeWrite}

	cred, err := (DenyCredentialSource{}).Mint(ctx, req)
	if !errors.Is(err, ErrNoCredentialSource) {
		t.Fatalf("DenyCredentialSource.Mint err = %v, want ErrNoCredentialSource", err)
	}
	if cred.ID != "" || cred.Token != "" {
		t.Fatalf("DenyCredentialSource.Mint returned non-zero credential: %+v", cred)
	}

	wantExp := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	var seenReq MintRequest
	fn := MintFunc(func(_ context.Context, r MintRequest) (Credential, error) {
		seenReq = r
		return Credential{ID: "svid-1", Token: "short-lived", NotAfter: wantExp, Scheme: "mock"}, nil
	})
	got, err := fn.Mint(ctx, req)
	if err != nil {
		t.Fatalf("MintFunc.Mint unexpected err: %v", err)
	}
	if seenReq != req {
		t.Fatalf("MintFunc received %+v, want %+v", seenReq, req)
	}
	if got.ID != "svid-1" || !got.Bearer() || !got.NotAfter.Equal(wantExp) {
		t.Fatalf("unexpected minted credential: %+v", got)
	}

	boom := errors.New("attestation denied")
	errFn := MintFunc(func(context.Context, MintRequest) (Credential, error) {
		return Credential{}, boom
	})
	if _, err := errFn.Mint(ctx, req); !errors.Is(err, boom) {
		t.Fatalf("MintFunc err = %v, want %v", err, boom)
	}
}

func TestBlastRadiusClassifyAndDiffHelpersP15(t *testing.T) {
	t.Parallel()

	strTests := []struct {
		br   BlastRadius
		want string
	}{
		{BlastReadOnly, "read-only"},
		{BlastAdditive, "additive"},
		{BlastMutating, "mutating"},
		{BlastDestructive, "destructive"},
		{BlastRadius(42), "unknown"},
	}
	for _, tc := range strTests {
		if got := tc.br.String(); got != tc.want {
			t.Fatalf("BlastRadius(%d).String() = %q, want %q", tc.br, got, tc.want)
		}
	}

	c1 := ChangeItem{Action: "create", Kind: "container", Ref: "c1"}
	u1 := ChangeItem{Action: "update", Kind: "container", Ref: "u1"}
	uDest := ChangeItem{Action: "replace", Kind: "container", Ref: "u2", Destructive: true}
	d1 := ChangeItem{Action: "delete", Kind: "container", Ref: "d1"}

	diffTests := []struct {
		name            string
		creates         []ChangeItem
		updates         []ChangeItem
		deletes         []ChangeItem
		wantBR          BlastRadius
		wantEmpty       bool
		wantCount       int
		wantDestructive int
	}{
		{"empty", nil, nil, nil, BlastReadOnly, true, 0, 0},
		{"creates only", []ChangeItem{c1}, nil, nil, BlastAdditive, false, 1, 0},
		{"updates present", []ChangeItem{c1}, []ChangeItem{u1}, nil, BlastMutating, false, 2, 0},
		{"destructive update", nil, []ChangeItem{uDest}, nil, BlastDestructive, false, 1, 1},
		{"deletes present", []ChangeItem{c1}, []ChangeItem{u1}, []ChangeItem{d1}, BlastDestructive, false, 3, 1},
		{"delete plus destructive update", nil, []ChangeItem{uDest}, []ChangeItem{d1}, BlastDestructive, false, 2, 2},
	}
	for _, tc := range diffTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := NewDiff(tc.creates, tc.updates, tc.deletes, true, "hint", "summary")
			if d.BlastRadius != tc.wantBR {
				t.Fatalf("BlastRadius = %v, want %v", d.BlastRadius, tc.wantBR)
			}
			if d.Empty() != tc.wantEmpty {
				t.Fatalf("Empty() = %v, want %v", d.Empty(), tc.wantEmpty)
			}
			if d.Count() != tc.wantCount {
				t.Fatalf("Count() = %d, want %d", d.Count(), tc.wantCount)
			}
			if got := destructiveCount(d); got != tc.wantDestructive {
				t.Fatalf("destructiveCount() = %d, want %d", got, tc.wantDestructive)
			}
			items := d.Items()
			if len(items) != tc.wantCount {
				t.Fatalf("len(Items()) = %d, want %d", len(items), tc.wantCount)
			}
		})
	}

	ordered := NewDiff([]ChangeItem{c1}, []ChangeItem{u1}, []ChangeItem{d1}, true, "", "").Items()
	if ordered[0].Ref != "c1" || ordered[1].Ref != "u1" || ordered[2].Ref != "d1" {
		t.Fatalf("Items() order = %+v, want [c1, u1, d1]", ordered)
	}
}

func TestBlastRadiusPolicyDecideEdgeCasesP15(t *testing.T) {
	t.Parallel()

	def := DefaultBlastRadiusPolicy()
	if def.MaxApplyDestructive != 0 || !def.AllowDestroy || def.MaxDestroyItems != 0 {
		t.Fatalf("unexpected DefaultBlastRadiusPolicy(): %+v", def)
	}

	d1 := ChangeItem{Action: "delete", Ref: "r1"}
	d2 := ChangeItem{Action: "delete", Ref: "r2"}
	uDest := ChangeItem{Action: "replace", Ref: "r3", Destructive: true}
	c1 := ChangeItem{Action: "create", Ref: "r4"}

	tests := []struct {
		name        string
		policy      BlastRadiusPolicy
		diff        Diff
		intent      Intent
		wantAllowed bool
		wantSub     string
	}{
		{
			name:        "default blocks destructive apply",
			policy:      def,
			diff:        NewDiff(nil, []ChangeItem{uDest}, nil, false, "", ""),
			intent:      IntentApply,
			wantAllowed: false,
			wantSub:     "set blast_radius.max_apply_destructive to 1 or more",
		},
		{
			name:        "raised threshold allows matching destructive apply",
			policy:      BlastRadiusPolicy{MaxApplyDestructive: 2, AllowDestroy: true},
			diff:        NewDiff(nil, []ChangeItem{uDest}, []ChangeItem{d1}, false, "", ""),
			intent:      IntentApply,
			wantAllowed: true,
			wantSub:     "within blast-radius",
		},
		{
			name:        "default allows additive apply",
			policy:      def,
			diff:        NewDiff([]ChangeItem{c1}, nil, nil, true, "", ""),
			intent:      IntentApply,
			wantAllowed: true,
			wantSub:     "additive",
		},
		{
			name:        "destroy disallowed when AllowDestroy false",
			policy:      BlastRadiusPolicy{AllowDestroy: false},
			diff:        NewDiff(nil, nil, []ChangeItem{d1}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: false,
			wantSub:     "AllowDestroy=false",
		},
		{
			name:        "destroy allowed at exact MaxDestroyItems cap",
			policy:      BlastRadiusPolicy{AllowDestroy: true, MaxDestroyItems: 2},
			diff:        NewDiff(nil, nil, []ChangeItem{d1, d2}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: true,
			wantSub:     "approved teardown",
		},
		{
			name:        "destroy blocked above MaxDestroyItems cap",
			policy:      BlastRadiusPolicy{AllowDestroy: true, MaxDestroyItems: 1},
			diff:        NewDiff(nil, nil, []ChangeItem{d1, d2}, false, "", ""),
			intent:      IntentDestroy,
			wantAllowed: false,
			wantSub:     "exceeds the blast-radius cap",
		},
		{
			name:        "rollback always allowed even with deletes",
			policy:      BlastRadiusPolicy{AllowDestroy: false, MaxApplyDestructive: 0},
			diff:        NewDiff(nil, nil, []ChangeItem{d1, d2}, true, "", ""),
			intent:      IntentRollback,
			wantAllowed: true,
			wantSub:     "rollback",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dec := tc.policy.Decide(tc.diff, tc.intent)
			if dec.Allowed != tc.wantAllowed {
				t.Fatalf("Allowed = %v (reason=%q), want %v", dec.Allowed, dec.Reason, tc.wantAllowed)
			}
			if !strings.Contains(dec.Reason, tc.wantSub) {
				t.Fatalf("Reason = %q, want substring %q", dec.Reason, tc.wantSub)
			}
		})
	}
}

func TestExecRunnerMissingBinaryAndCanceledContextP15(t *testing.T) {
	t.Parallel()

	r := &execRunner{}
	_, code, err := r.run(context.Background(), "", nil, "/nonexistent-p15-binary-for-unit-test")
	if err == nil || code != -1 {
		t.Fatalf("missing binary: code=%d err=%v, want code=-1 and error", code, err)
	}
	if !strings.Contains(err.Error(), "cannot execute") {
		t.Fatalf("missing binary err = %q, want 'cannot execute'", err.Error())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, code, err = r.run(ctx, "", nil, "/nonexistent-p15-binary-for-unit-test")
	if err == nil || code != -1 {
		t.Fatalf("canceled ctx: code=%d err=%v, want code=-1 and error", code, err)
	}
	if !strings.Contains(err.Error(), "did not complete") {
		t.Fatalf("canceled ctx err = %q, want 'did not complete'", err.Error())
	}
}
