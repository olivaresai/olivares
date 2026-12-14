//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
)

// bootWalkEngine starts the Community build on a new data directory.
func bootWalkEngine(t *testing.T) *engine {
	t.Helper()
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// Row 6. In the Community build the MCP gateway's verifier keeps the pins an organization
// stored under Olivares AI Business: a call whose fingerprint differs from its tool's pin is
// refused, with what is stored and the two ways out, until an administrator lifts the pins; a
// tool with no pin, and a call that matches, go through. It pins nothing itself.
func TestStoredToolPinsRefuseAChangedToolUntilLifted(t *testing.T) {
	if _, ok := gatewayPinVerifier(nil).(*storedToolPins); !ok {
		t.Fatal("the Community gateway has no verifier for the stored pins: a changed tool would be called unverified")
	}
	eng := bootWalkEngine(t)
	ctx := context.Background()
	_, tenant, _ := walkSetupOrg(t, eng, nil)
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(toolPinKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colTPTool: "github__create_issue", colTPFingerprint: "fp-pinned",
			colTPPinnedAt: model.NewTimestamp(time.Now()).String(), colTPPinCount: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	lifted := false
	pins := &storedToolPins{}
	pins.bind(eng.store, func(context.Context, model.TenantID, string) (bool, error) { return !lifted, nil })
	server := tenant.String()

	if stored, err := pins.PinStored(ctx, server, "github__create_issue"); err != nil || !stored {
		t.Fatalf("PinStored(pinned) = %t, %v", stored, err)
	}
	if stored, err := pins.PinStored(ctx, server, "github__list_issues"); err != nil || stored {
		t.Fatalf("PinStored(unpinned) = %t, %v", stored, err)
	}
	if ok, _, err := pins.Verify(ctx, server, "github__create_issue", "fp-pinned"); err != nil || !ok {
		t.Fatalf("a call matching its pin = %t, %v; want allowed", ok, err)
	}
	if ok, reason, err := pins.Verify(ctx, server, "github__create_issue", "fp-changed"); err != nil || ok {
		t.Fatalf("a call whose definition changed = %t (%s), %v; want refused", ok, reason, err)
	}
	if got := pins.PinRefusalMessage(); got != auth.StoredRestrictionRefusal(auth.ControlToolPins) {
		t.Fatalf("the refusal a caller reads = %q", got)
	}
	if err := pins.RecordPin(ctx, server, "github__list_issues", "fp"); err == nil {
		t.Fatal("this build pinned a tool; it pins nothing")
	}
	lifted = true
	if ok, _, err := pins.Verify(ctx, server, "github__create_issue", "fp-changed"); err != nil || !ok {
		t.Fatalf("a changed tool after the lift = %t, %v; want allowed", ok, err)
	}
	// The pin stays stored: installing Olivares AI Business finds it.
	if items, err := storedToolPinItems(ctx, eng.store, tenant); err != nil || len(items) != 1 || items[0].Name != "fp-pinned" {
		t.Fatalf("stored pins after the lift = %v, %v", items, err)
	}
}

// Row 7. An approval policy or a DLP ruleset assigned under Olivares AI Business to a person,
// a role or a department keeps applying in the Community build in the only form it can: the
// people it reaches are refused the decision it governs; the administrators, and the people
// no assignment reaches, keep the tenant-wide policies. A person this decision cannot see is
// refused wherever an assignment names a role or a department. An administrator's lift ends
// it for what is stored.
func TestStoredDepartmentPoliciesRefuseThePeopleTheyReach(t *testing.T) {
	eng := bootWalkEngine(t)
	ctx := context.Background()
	const eve, ana, vic = "eve@conservas.test", "ana@conservas.test", "vic@conservas.test"
	_, tenant, ids := walkSetupOrg(t, eng, map[string]string{eve: "editor", ana: "admin", vic: "viewer"})
	eveID, err := model.ParseID(ids[eve])
	if err != nil {
		t.Fatal(err)
	}
	// The first binding names eve, so the write pins that account's authority as the console's does.
	mutate := func(fn func(store.Scope) error) error { return eng.store.Mutate(ctx, tenant, fn) }
	if err := auth.RestrictingWrite(ctx, eng.authr, tenant, []model.ID{eveID}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext(schemasourcescope.BindingKind)
		if err != nil {
			return err
		}
		for _, b := range []struct{ source, ref, tree, scope string }{
			{schemasourcescope.SourceApprovalPolicy, "pol-two-approvers", schemasourcescope.ScopeUser, ids[eve]},
			{schemasourcescope.SourceDLPRuleset, "dlp-strict", schemasourcescope.ScopeRole, auth.RoleEditor},
			{schemasourcescope.SourceApprovalPolicy, "pol-finance", schemasourcescope.ScopeWorkspace, "finance"},
		} {
			if _, err := repo.Create(ctx, model.Record{
				schemasourcescope.ColSourceType: b.source, schemasourcescope.ColSourceRef: b.ref,
				schemasourcescope.ColScopeTree: b.tree, schemasourcescope.ColScopeRef: b.scope,
				schemasourcescope.ColEnabled: true, schemasourcescope.ColCreatedBy: "user:" + ids[ana],
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	principal := func(email string) auth.Principal {
		t.Helper()
		token, _, err := eng.authr.Login(ctx, email, walkPassword, "fixture")
		if err != nil {
			t.Fatalf("login %s: %v", email, err)
		}
		p, err := eng.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	people := map[string]auth.Principal{eve: principal(eve), ana: principal(ana), vic: principal(vic)}
	decide := func(email, source string, known bool) error {
		var out error
		if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
			rows, _, err := departmentPolicyAssignments(ctx, sc, source)
			if err != nil {
				return err
			}
			out = departmentPolicyReaches(ctx, sc, rows, ids[email], people[email], known)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	refused := func(err error) bool { return errors.Is(err, auth.ErrStoredRestriction) }
	for _, c := range []struct {
		who, source string
		known, want bool
	}{
		{eve, schemasourcescope.SourceApprovalPolicy, true, true}, // assigned to her
		{eve, schemasourcescope.SourceDLPRuleset, true, true},     // assigned to her role
		{vic, schemasourcescope.SourceApprovalPolicy, true, false},
		{vic, schemasourcescope.SourceDLPRuleset, true, false},
		{ana, schemasourcescope.SourceApprovalPolicy, true, false}, // an administrator
		{ana, schemasourcescope.SourceDLPRuleset, true, false},
		{vic, schemasourcescope.SourceApprovalPolicy, false, true}, // cannot tell: a department assignment
	} {
		if got := refused(decide(c.who, c.source, c.known)); got != c.want {
			t.Errorf("%s, %s, known %t: refused %t, want %t", c.who, c.source, c.known, got, c.want)
		}
	}
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		if err := departmentPolicyRefusal(ctx, sc, "", schemasourcescope.SourceApprovalPolicy); err != nil {
			t.Errorf("a decision for nobody = %v; want the tenant-wide policies", err)
		}
		if err := departmentPolicyRefusal(ctx, sc, ids[eve], schemasourcescope.SourceApprovalPolicy); !refused(err) {
			t.Errorf("eve's approval decision = %v; want the stored refusal", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// The administrator lifts the assignments: nobody is refused, and they stay stored.
	token, _, err := eng.authr.Login(ctx, ana, walkPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	code, _, raw := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/m/sessions/restrictions/department-policies/lift", token, tenant.String(), map[string]any{"confirm": true})
	if code != http.StatusOK {
		t.Fatalf("lift = %d %s", code, raw)
	}
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		if err := departmentPolicyRefusal(ctx, sc, ids[eve], schemasourcescope.SourceApprovalPolicy); err != nil {
			t.Errorf("eve's approval decision after the lift = %v; want the tenant-wide policies", err)
		}
		_, items, err := departmentPolicyAssignments(ctx, sc, "")
		if err != nil || len(items) != 3 {
			t.Errorf("stored assignments after the lift = %v, %v; want the three kept", items, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Row 5. A Conjur or Vault binding in OLIVARES_NHI_ACTUATORS_CONFIG is not dropped: the
// Community start refuses it, naming the file, why this build cannot honor it, and the two
// ways out (install the edition, or remove the bindings).
func TestCommunityRefusesToStartOverNHIActuatorBindings(t *testing.T) {
	if err := validateNHIActuatorsConfig(nhiActuatorsConfig{}); err != nil {
		t.Fatalf("no binding = %v; want the start", err)
	}
	err := validateNHIActuatorsConfig(nhiActuatorsConfig{Tenants: []nhiActuatorTenant{{Tenant: "acme"}}})
	if !errors.Is(err, errIdentityRequiresBusiness) {
		t.Fatalf("a binding = %v; want the start refused", err)
	}
	for _, want := range []string{"OLIVARES_NHI_ACTUATORS_CONFIG", "rotates and disables none", "install Olivares AI Business", "remove the bindings"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}
