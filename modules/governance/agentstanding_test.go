// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// The module answers for the agents behind the credentials core/auth admits.
var _ auth.AgentLifecycleChecker = (*governance.Module)(nil)

// Why nothing may act as an agent that people retired, or that is quarantined, and what a guardian
// rule writes in the row of an identity it quarantines.
const (
	offboarded  = "is offboarded"
	quarantined = "is quarantined"
	byRule      = "guardian rule 'contain' quarantine (exfil_attempt)"
)

// An agent may act while its lifecycle says nothing against it. Blocked, quarantined, offboarded or
// left without its sponsor it may not, and no credential is issued to it either.
func TestAgentStandingStopsAnAgentThatMayNotAct(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	for _, tc := range []struct {
		name, stopped string
		change        func(ref, sponsor string)
	}{
		{"active", "", func(string, string) {}},
		{"blocked", "is blocked by enforcement policy", func(ref, _ string) { blockWorkAgent(t, h, tenant, tok, ref) }},
		{"quarantined", quarantined, func(ref, _ string) {
			editLifecycle(t, h, tenant, ref, model.Record{"quarantine": byRule})
		}},
		{"offboarded", offboarded, func(ref, _ string) { offboardWorkAgent(t, h, tenant, tok, ref) }},
		{"orphaned", "is orphaned (sponsor disabled or missing)", func(ref, sponsor string) {
			h.setIdentityDisabled(tenant, sponsor, true)
			materializeWorkOrphan(t, h, tenant, tok, ref)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref, sponsor := "agent:standing:"+tc.name, "human:standing:"+tc.name
			h.seedIdentity(tenant, sponsor, "user", "okta", "human", false)
			registerWorkAgent(t, h, tenant, tok, ref, sponsor)
			tc.change(ref, sponsor)
			registered, stopped, err := h.gov.AgentStanding(ctx, tenant, ref, nil)
			if err != nil || !registered || stopped != tc.stopped {
				t.Errorf("standing = registered %v, stopped %q, %v; want registered and stopped %q", registered, stopped, err, tc.stopped)
			}
			err = h.gov.CheckAgentForExchange(ctx, tenant, ref, sponsor)
			if (err != nil) != (tc.stopped != "") || (err != nil && !strings.Contains(err.Error(), tc.stopped)) {
				t.Errorf("a new credential for its sponsor = %v, want what the standing says: %q", err, tc.stopped)
			}
			// What only runs under its name stops when the agent was retired or quarantined, not
			// for a block that the lifecycle set by itself or for its sponsor.
			decided := ""
			if tc.stopped == offboarded || tc.stopped == quarantined {
				decided = tc.stopped
			}
			if why, err := h.gov.AgentStopped(ctx, tenant, ref); err != nil || why != decided {
				t.Errorf("the agent is stopped for %q, %v; want %q", why, err, decided)
			}
		})
	}
}

// Offboarding is refused on its own: a row that an older release, or a later edit of its
// policy, left without the block is still an offboarded agent.
func TestAnOffboardedAgentIsStoppedWithoutTheBlock(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	const ref, sponsor = "agent:standing:unblocked", "human:standing:unblocked"
	h.seedIdentity(tenant, sponsor, "user", "okta", "human", false)
	registerWorkAgent(t, h, tenant, tok, ref, sponsor)
	for _, state := range []string{"soft_deleted", "finalized"} {
		editLifecycle(t, h, tenant, ref, model.Record{"offboard_state": state, "enforcement": "monitor"})
		if _, stopped, err := h.gov.AgentStanding(ctx, tenant, ref, nil); err != nil || stopped != offboarded {
			t.Errorf("standing of a %s agent = stopped %q, %v; want it stopped", state, stopped, err)
		}
		if err := h.gov.CheckAgentForExchange(ctx, tenant, ref, sponsor); err == nil {
			t.Errorf("a %s agent was given a new credential", state)
		}
	}
}

// A reference that is no agent is not one because it has a lifecycle row, and a retired one is
// stopped whatever it is. A reference with no row, or of another tenant, is unknown.
func TestAgentStandingOfAReferenceThatIsNoAgent(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	const account, sponsor = "vault:standing:account", "human:standing:account"
	h.seedIdentity(tenant, sponsor, "user", "okta", "human", false)
	registerWorkAgent(t, h, tenant, tok, account, sponsor)
	editLifecycle(t, h, tenant, account, model.Record{"kind": ""})
	standing := func(tenant model.TenantID, ref, want string) {
		t.Helper()
		registered, stopped, err := h.gov.AgentStanding(ctx, tenant, ref, nil)
		if err != nil || registered || stopped != want {
			t.Errorf("standing of %q = registered %v, stopped %q, %v; want it unregistered and stopped %q", ref, registered, stopped, err, want)
		}
		if why, err := h.gov.AgentStopped(ctx, tenant, ref); err != nil || why != want {
			t.Errorf("%q is stopped for %q, %v; want %q", ref, why, err, want)
		}
	}
	standing(tenant, account, "")
	standing(tenant, "a name of a run", "")
	editLifecycle(t, h, tenant, account, model.Record{"enforcement": "blocked"})
	standing(tenant, account, "")
	editLifecycle(t, h, tenant, account, model.Record{"offboard_state": "soft_deleted"})
	standing(tenant, account, offboarded)
	standing(h.createOrg("", "standing-other"), account, "")
}

// A credential made for people of whom none sponsors the agent does not act as it. The
// credential of the former sponsor stops when the agent is given another one.
func TestAgentStandingForAFormerSponsorsCredential(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	const ref, former, sponsor = "agent:standing:handed", "human:standing:former", "human:standing:next"
	h.seedIdentity(tenant, former, "user", "okta", "human", false)
	h.seedIdentity(tenant, sponsor, "user", "okta", "human", false)
	registerWorkAgent(t, h, tenant, tok, ref, former)
	const another = auth.AgentOfAnotherSponsor
	standing := func(when string, heldBy []string, want string) {
		t.Helper()
		registered, stopped, err := h.gov.AgentStanding(ctx, tenant, ref, heldBy)
		if err != nil || !registered || stopped != want {
			t.Errorf("%s: standing for %q = registered %v, stopped %q, %v; want stopped %q", when, heldBy, registered, stopped, err, want)
		}
	}
	standing("before", []string{former, ""}, "")
	standing("before", []string{"", former}, "")
	standing("before", []string{sponsor, ""}, another)
	standing("before", []string{"", ""}, another)
	standing("before", nil, "")
	editLifecycle(t, h, tenant, ref, model.Record{"sponsor_ref": sponsor})
	standing("after", []string{former, ""}, another)
	standing("after", []string{sponsor, ""}, "")
	// A row that names no sponsor is the agent of nobody, not of people without a name.
	editLifecycle(t, h, tenant, ref, model.Record{"sponsor_ref": ""})
	standing("without a sponsor", []string{"", ""}, another)
}

// An LDAP directory names a person by DN, and the account they sign in with by the id that stays
// when the entry is renamed. The person sponsors the agent by either name. Nobody else does, and
// a name that two persons of the roster share is no name.
func TestAgentStandingForASponsorOfTwoNames(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	const (
		ref, sponsor, colleague = "agent:standing:ldap", "uid=ana,ou=people,dc=acme,dc=test", "uid=eve,ou=people,dc=acme,dc=test"
		theirs, alsoTheirs      = "entryUUID:6b1f0f6e-3c55-4a8e-9a53-0f5f8a0c1d11", "objectGUID:0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
		another                 = auth.AgentOfAnotherSponsor
	)
	person := func(accounts string) map[string]any {
		return map[string]any{"principal_type": "human", "attr_account_refs": accounts}
	}
	h.seedIdentityMeta(tenant, sponsor, person(theirs+" "+alsoTheirs))
	h.seedIdentityMeta(tenant, colleague, person("entryUUID:11111111-2222-4333-8444-555555555555"))
	registerWorkAgent(t, h, tenant, tok, ref, sponsor)
	standing := func(want string, heldBy ...string) {
		t.Helper()
		registered, stopped, err := h.gov.AgentStanding(ctx, tenant, ref, heldBy)
		if err != nil || !registered || stopped != want {
			t.Errorf("standing for %q = registered %v, stopped %q, %v; want stopped %q", heldBy, registered, stopped, err, want)
		}
	}
	standing("", sponsor)
	standing("", theirs, "")
	standing("", "", alsoTheirs)
	if err := h.gov.CheckAgentForExchange(ctx, tenant, ref, theirs); err != nil {
		t.Errorf("a credential for the sponsor's account = %v", err)
	}
	standing(another, colleague)
	standing(another, "entryUUID:11111111-2222-4333-8444-555555555555")
	standing(another, "", "")
	standing(another, "entryUUID:")
	standing(another, theirs+" "+alsoTheirs)
	h.seedIdentityMeta(tenant, sponsor, person(theirs))
	standing(another, theirs)
}

// The name an agent runs under stops with the identity it is bound to, once that is retired or
// quarantined, whatever else a server of an earlier release wrote in the row. A block of the
// identity for its credential's age stays what the tenant's hook policy decides about.
func TestTheNameOfAStoppedIdentityIsStopped(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	const name, identity, sponsor = "night-reports", "vault:standing:reports", "human:standing:reports"
	const stale, retired = "stale credential (critical — immediate block)", "offboarded (soft-delete)"
	h.seedIdentity(tenant, sponsor, "user", "okta", "human", false)
	h.seedIdentity(tenant, identity, "machine", "vault", "machine", false)
	h.bindAgentIdentity(tenant, h.createAgent(tenant, name, name).ID, h.identityID(tenant, identity))
	registerWorkAgent(t, h, tenant, tok, identity, sponsor)
	for _, tc := range []struct {
		name    string
		row     model.Record
		blocked string // why the identity is blocked, "" when it is not
		stopped string
	}{
		{"managed", nil, "", ""},
		{"stale", model.Record{"enforcement": "blocked", "enforcement_reason": stale}, stale, ""},
		{"quarantined", model.Record{"enforcement": "blocked", "enforcement_reason": byRule, "quarantine": byRule}, byRule, quarantined},
		{"quarantined, before the column", model.Record{"enforcement": "blocked", "enforcement_reason": byRule}, byRule, quarantined},
		{"quarantined, then rotated by an earlier release", model.Record{"quarantine": byRule}, byRule, quarantined},
		{"quarantined, then stale for an earlier release", model.Record{"enforcement": "blocked", "enforcement_reason": stale, "quarantine": byRule}, byRule, quarantined},
		{"retired", model.Record{"offboard_state": "soft_deleted", "enforcement": "blocked", "enforcement_reason": retired}, retired, offboarded},
		{"retired in quarantine", model.Record{"offboard_state": "soft_deleted", "enforcement": "blocked", "enforcement_reason": retired, "quarantine": byRule}, retired, offboarded},
		{"finalized", model.Record{"offboard_state": "finalized", "enforcement": "blocked", "enforcement_reason": retired}, retired, offboarded},
		{"managed again", nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := model.Record{"offboard_state": "none", "enforcement": "monitor", "enforcement_reason": nil, "quarantine": nil}
			maps.Copy(row, tc.row)
			editLifecycle(t, h, tenant, identity, row)
			for _, ref := range []string{name, identity} {
				if blocked, why, err := h.gov.NHIEnforcementForAgentRef(ctx, tenant, ref); err != nil || blocked != (tc.blocked != "") || why != tc.blocked {
					t.Errorf("%s is blocked %v for %q, %v; want %q", ref, blocked, why, err, tc.blocked)
				}
				if why, err := h.gov.AgentStopped(ctx, tenant, ref); err != nil || why != tc.stopped {
					t.Errorf("%s is stopped for %q, %v; want %q", ref, why, err, tc.stopped)
				}
			}
			if blocked, why, err := h.gov.NHIEnforcement(ctx, tenant, identity); err != nil || blocked != (tc.blocked != "") || why != tc.blocked {
				t.Errorf("the identity is blocked %v for %q, %v; want %q", blocked, why, err, tc.blocked)
			}
			if registered, stopped, err := h.gov.AgentStanding(ctx, tenant, name, nil); err != nil || registered || stopped != tc.stopped {
				t.Errorf("the name is registered %v, stopped %q, %v; want it stopped %q", registered, stopped, err, tc.stopped)
			}
		})
	}
	for _, unknown := range []string{"", "a name of a run"} {
		if why, err := h.gov.AgentStopped(ctx, tenant, unknown); err != nil || why != "" {
			t.Errorf("%q is stopped for %q, %v", unknown, why, err)
		}
	}
}

// An agent registered under a name that is bound to another identity gets no credential once
// that identity is retired or quarantined, as it can use none it holds.
func TestAnAgentOfAStoppedIdentityGetsNoCredential(t *testing.T) {
	h := newHarness(t)
	tenant, tok := h.nhiTenant()
	ctx := context.Background()
	const agent, identity, sponsor = "agent:standing:bound", "vault:standing:bound", "human:standing:bound"
	h.seedIdentity(tenant, sponsor, "user", "okta", "human", false)
	h.seedIdentity(tenant, identity, "machine", "vault", "machine", false)
	h.bindAgentIdentity(tenant, h.createAgent(tenant, agent, agent).ID, h.identityID(tenant, identity))
	registerWorkAgent(t, h, tenant, tok, agent, sponsor)
	registerWorkAgent(t, h, tenant, tok, identity, sponsor)
	for _, tc := range []struct {
		stopped    string
		stop, undo model.Record
	}{
		{quarantined, model.Record{"quarantine": byRule}, model.Record{"quarantine": nil}},
		{offboarded, model.Record{"offboard_state": "soft_deleted", "enforcement": "blocked"}, model.Record{"offboard_state": "none", "enforcement": "monitor"}},
	} {
		if err := h.gov.CheckAgentForExchange(ctx, tenant, agent, sponsor); err != nil {
			t.Fatalf("a credential while the identity may act = %v", err)
		}
		editLifecycle(t, h, tenant, identity, tc.stop)
		if err := h.gov.CheckAgentForExchange(ctx, tenant, agent, sponsor); err == nil || !strings.Contains(err.Error(), tc.stopped) {
			t.Errorf("a credential once its identity %s = %v, want it refused", tc.stopped, err)
		}
		if registered, stopped, err := h.gov.AgentStanding(ctx, tenant, agent, []string{sponsor}); err != nil || !registered || stopped != tc.stopped {
			t.Errorf("standing = registered %v, stopped %q, %v; want it stopped %q", registered, stopped, err, tc.stopped)
		}
		editLifecycle(t, h, tenant, identity, tc.undo)
	}
}

// A lifecycle that cannot be read is an error, never an answer about the agent.
func TestAgentStandingWithoutTheLifecycleIsAnError(t *testing.T) {
	registered, stopped, err := governance.New().AgentStanding(context.Background(), model.NewTenantID(), "agent:standing:unwired", nil)
	if err == nil || registered || stopped != "" {
		t.Errorf("standing with no store = registered %v, stopped %q, %v; want an error alone", registered, stopped, err)
	}
	if why, err := governance.New().AgentStopped(context.Background(), model.NewTenantID(), "agent:standing:unwired"); err == nil || why != "" {
		t.Errorf("stopped with no store = %q, %v; want an error alone", why, err)
	}
}

// editLifecycle writes fields of ref's stored lifecycle row, as an older release may have
// left them.
func editLifecycle(t *testing.T, h *harness, tenant model.TenantID, ref string, fields model.Record) {
	t.Helper()
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("governance.nhi_lifecycle")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: "identity_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return store.ErrNotFound
		}
		for column, value := range fields {
			rows[0][column] = value
		}
		_, err = repo.Update(ctx, rows[0])
		return err
	}); err != nil {
		t.Fatalf("edit the lifecycle row of %s: %v", ref, err)
	}
}
