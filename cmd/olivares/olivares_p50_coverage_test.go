// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/governance"
)

type p50ShipPolicy struct {
	policy string
	err    error
	calls  int
}

func (p *p50ShipPolicy) ReviewPublication(context.Context, model.TenantID, governance.Publication) (governance.PublicationReview, error) {
	p.calls++
	return governance.PublicationReview{Policy: p.policy}, p.err
}

type p50ShipBridge struct {
	ref          string
	status       string
	gateErr      error
	gateCalls    int
	granted      bool
	replay       bool
	consumeErr   error
	consumeCalls int
}

func (b *p50ShipBridge) GateUnspentForChange(context.Context, model.TenantID, string, string, string, string, string, string, approvalcore.Change) (string, string, string, error) {
	b.gateCalls++
	return b.ref, b.status, "", b.gateErr
}

func (b *p50ShipBridge) ConsumeApproval(context.Context, model.TenantID, string, string, string) (bool, bool, error) {
	b.consumeCalls++
	return b.granted, b.replay, b.consumeErr
}

func TestExactRefValidationP50(t *testing.T) {
	cmd := &cobra.Command{
		Use:     "test <provider-ref>",
		Example: "  # Test a provider\n  olivares provider test prv_123",
	}
	validator := exactRef("provider-ref")

	if err := validator(cmd, nil); err == nil {
		t.Fatal("expected error for 0 args")
	}
	if err := validator(cmd, []string{"prv_1", "prv_2"}); err == nil {
		t.Fatal("expected error for 2 args")
	}

	for _, blank := range []string{"", "   ", "\t\n"} {
		err := validator(cmd, []string{blank})
		if err == nil {
			t.Fatalf("expected error for blank ref %q", blank)
		}
		if code := exitcode.From(err); code != exitcode.Usage {
			t.Errorf("blank ref %q exitcode = %d, want %d", blank, code, exitcode.Usage)
		}
		if !strings.Contains(err.Error(), "olivares provider test prv_123") {
			t.Errorf("blank ref error %q missing example hint", err.Error())
		}
	}

	for _, padded := range []string{" prv_1", "prv_1 ", "\tprv_1", "prv_1\n"} {
		err := validator(cmd, []string{padded})
		if err == nil {
			t.Fatalf("expected error for padded ref %q", padded)
		}
		if code := exitcode.From(err); code != exitcode.Usage {
			t.Errorf("padded ref %q exitcode = %d, want %d", padded, code, exitcode.Usage)
		}
	}

	if err := validator(cmd, []string{"prv_exact_123"}); err != nil {
		t.Fatalf("valid ref rejected: %v", err)
	}
}

func TestExampleHintExtractionP50(t *testing.T) {
	cmdWithComment := &cobra.Command{
		Example: "\n  # Comment line\n  # olivares session stop run_42\n  olivares session list",
	}
	if got := exampleHint(cmdWithComment); got != ": olivares session stop run_42" {
		t.Fatalf("exampleHint(commented) = %q, want %q", got, ": olivares session stop run_42")
	}

	cmdWithPlain := &cobra.Command{
		Example: "  not-olivares-cmd\n  olivares provider test prv_9",
	}
	if got := exampleHint(cmdWithPlain); got != ": olivares provider test prv_9" {
		t.Fatalf("exampleHint(plain) = %q, want %q", got, ": olivares provider test prv_9")
	}

	cmdNoMatch := &cobra.Command{Example: "  # just a note"}
	if got := exampleHint(cmdNoMatch); got != " it with the reference the engine issued" {
		t.Fatalf("exampleHint(no match) = %q", got)
	}

	cmdEmpty := &cobra.Command{}
	if got := exampleHint(cmdEmpty); got != " it with the reference the engine issued" {
		t.Fatalf("exampleHint(empty) = %q", got)
	}
}

func TestShipGateAuthorizeWithoutPolicyAndWithRequireApprovalP50(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tnt_p50_ship")

	// No policy and RequireApproval=false grants immediately without touching bridge.
	bridge1 := &p50ShipBridge{}
	gate1 := shipGate{policy: &p50ShipPolicy{}, bridge: bridge1}
	dec, err := gate1.Authorize(ctx, tenant, gitpublish.GateRequest{Action: "gitpublish.push"})
	if err != nil {
		t.Fatalf("Authorize without policy failed: %v", err)
	}
	if dec.State != gitpublish.GateGranted || bridge1.gateCalls != 0 {
		t.Fatalf("got dec=%+v bridgeCalls=%d, want GateGranted with 0 bridge calls", dec, bridge1.gateCalls)
	}

	// Policy lookup error propagates without calling bridge.
	policyErr := errors.New("p50 policy store unavailable")
	bridge2 := &p50ShipBridge{}
	gate2 := shipGate{policy: &p50ShipPolicy{err: policyErr}, bridge: bridge2}
	if _, err := gate2.Authorize(ctx, tenant, gitpublish.GateRequest{Action: "gitpublish.push"}); !errors.Is(err, policyErr) {
		t.Fatalf("expected policyErr, got %v", err)
	}
	if bridge2.gateCalls != 0 {
		t.Fatalf("bridge was called %d times after policy error", bridge2.gateCalls)
	}

	// RequireApproval=true consults bridge even when policy is empty.
	bridge3 := &p50ShipBridge{ref: "apr_req_1", status: nbPending}
	gate3 := shipGate{policy: &p50ShipPolicy{}, bridge: bridge3}
	dec3, err := gate3.Authorize(ctx, tenant, gitpublish.GateRequest{Action: "gitpublish.push", RequireApproval: true})
	if err != nil {
		t.Fatalf("Authorize with RequireApproval failed: %v", err)
	}
	if dec3.State != gitpublish.GatePending || dec3.Ref != "apr_req_1" || bridge3.gateCalls != 1 {
		t.Fatalf("unexpected RequireApproval decision: dec=%+v calls=%d", dec3, bridge3.gateCalls)
	}
}

func TestShipGateAuthorizePendingAndApprovedConsumeP50(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tnt_p50_ship")
	req := gitpublish.GateRequest{Action: "gitpublish.merge", ConsumerID: "op_1"}

	// Pending returns GatePending and never consumes.
	bPending := &p50ShipBridge{ref: "apr_pend", status: nbPending}
	dec, err := (shipGate{policy: &p50ShipPolicy{policy: "pol_1"}, bridge: bPending}).Authorize(ctx, tenant, req)
	if err != nil || dec.State != gitpublish.GatePending || dec.Ref != "apr_pend" || bPending.consumeCalls != 0 {
		t.Fatalf("pending case: dec=%+v err=%v consumeCalls=%d", dec, err, bPending.consumeCalls)
	}

	// Approved + granted + !replay returns GateGranted.
	bGrant := &p50ShipBridge{ref: "apr_ok", status: nbApproved, granted: true, replay: false}
	dec, err = (shipGate{policy: &p50ShipPolicy{policy: "pol_1"}, bridge: bGrant}).Authorize(ctx, tenant, req)
	if err != nil || dec.State != gitpublish.GateGranted || dec.Ref != "apr_ok" || bGrant.consumeCalls != 1 {
		t.Fatalf("approved grant case: dec=%+v err=%v consumeCalls=%d", dec, err, bGrant.consumeCalls)
	}

	// Approved + replay=true denies.
	bReplay := &p50ShipBridge{ref: "apr_rep", status: nbApproved, granted: true, replay: true}
	dec, err = (shipGate{policy: &p50ShipPolicy{policy: "pol_1"}, bridge: bReplay}).Authorize(ctx, tenant, req)
	if err != nil || dec.State != gitpublish.GateDenied || dec.Ref != "apr_rep" {
		t.Fatalf("replay case: dec=%+v err=%v", dec, err)
	}

	// Approved + ConsumeApproval error propagates.
	consumeErr := errors.New("p50 consume conflict")
	bErr := &p50ShipBridge{ref: "apr_err", status: nbApproved, consumeErr: consumeErr}
	if _, err := (shipGate{policy: &p50ShipPolicy{policy: "pol_1"}, bridge: bErr}).Authorize(ctx, tenant, req); !errors.Is(err, consumeErr) {
		t.Fatalf("consumeErr case: got %v, want %v", err, consumeErr)
	}
}

func TestShipGateAuthorizeNonApprovedStatusesAndBridgeErrorP50(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tnt_p50_ship")
	req := gitpublish.GateRequest{Action: "gitpublish.pull_request"}

	for _, status := range []string{"rejected", "canceled", "expired", ""} {
		bridge := &p50ShipBridge{ref: "apr_deny_" + status, status: status}
		dec, err := (shipGate{policy: &p50ShipPolicy{policy: "pol_1"}, bridge: bridge}).Authorize(ctx, tenant, req)
		if err != nil {
			t.Fatalf("status %q returned unexpected error: %v", status, err)
		}
		if dec.State != gitpublish.GateDenied || bridge.consumeCalls != 0 {
			t.Errorf("status %q: got dec=%+v consumeCalls=%d, want GateDenied with 0 consume calls", status, dec, bridge.consumeCalls)
		}
	}

	gateErr := errors.New("p50 bridge unavailable")
	bridgeErr := &p50ShipBridge{gateErr: gateErr}
	if _, err := (shipGate{policy: &p50ShipPolicy{policy: "pol_1"}, bridge: bridgeErr}).Authorize(ctx, tenant, req); !errors.Is(err, gateErr) {
		t.Fatalf("gateErr case: got %v, want %v", err, gateErr)
	}
}
