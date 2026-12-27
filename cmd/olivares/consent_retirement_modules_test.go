// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// publishCedar publishes a Cedar policy source for tenant.
func (e *consentEstate) publishCedar(tenant model.TenantID, source string) {
	testsupport.SeedCedar(e.t, e.eng.store, tenant, source, e.eng.nhiEnforcer)
}

// blockingRefs returns the ids a retirement record lists as blocking it.
func blockingRefs(rec model.TenantExclusion) string { return rec.BlockingRefs }

// wantBlocked fails unless the account's record in tenant is blocked and lists
// every fragment.
func (e *consentEstate) wantBlocked(t *testing.T, user model.ID, tenant model.TenantID, fragments ...string) {
	t.Helper()
	rec, found := e.record(user, tenant)
	if !found || rec.RetirementState != model.RetirementBlocked {
		t.Errorf("the retirement record = %+v (found %t), want blocked", rec, found)
		return
	}
	for _, f := range fragments {
		if !strings.Contains(blockingRefs(rec), f) {
			t.Errorf("the blocked record lists %q, want it to name %q", blockingRefs(rec), f)
		}
	}
}

// wantRetired fails unless the account's record in tenant is retired.
func (e *consentEstate) wantRetired(t *testing.T, user model.ID, tenant model.TenantID) {
	t.Helper()
	if rec, found := e.record(user, tenant); !found || rec.RetirementState != model.RetirementRetired {
		t.Errorf("the retirement record = %+v (found %t), want retired", rec, found)
	}
}

// TestAnAuthoredCedarGrantBlocksReadmissionUntilRevised: an authored permit that
// names the account blocks its retirement until the tenant revises the policy.
func TestAnAuthoredCedarGrantBlocksReadmissionUntilRevised(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		e.requireRetirementCompletion(t, "revising an authored grant requires a blocked verdict and later readmission")
		const email = "cedar-permit@consent.test"
		user := e.onboard(e.tT, email, "viewer")
		e.publishCedar(e.tT, `permit(principal in User::"`+user.String()+`", action, resource);`)
		e.deprovision(e.tT, user)
		e.runPump()
		e.wantBlocked(t, user, e.tT, "policy")
		if r := e.readmit(e.tT, email, "viewer"); r.code != http.StatusConflict {
			t.Errorf("re-admission while an authored permit names the account = %d %s, want 409", r.code, r.raw)
		}
		if sess, code := e.tryLogin(email, consentMemberPassword); code == http.StatusOK {
			if got := e.actsIn(sess, e.tT); got != http.StatusForbidden {
				t.Errorf("the blocked account acting through the permit = %d, want 403", got)
			}
		}
		e.publishCedar(e.tT, `permit(principal in Role::"viewer", action == Action::"agent:read", resource);`)
		e.runPump()
		e.wantRetired(t, user, e.tT)
		if r := e.readmit(e.tT, email, "viewer"); r.code != http.StatusCreated {
			t.Errorf("re-admission after the revision = %d %s, want 201", r.code, r.raw)
		}
		sess, code := e.tryLogin(email, consentReadmitPassword)
		if code != http.StatusOK {
			t.Fatalf("the re-admitted account cannot sign in: %d", code)
		}
		if got := e.do("POST", "/v1/agents", sess, e.tT, map[string]any{"name": "permit-agent", "kind": "claude-code"}).code; got != http.StatusForbidden {
			t.Errorf("a write the revoked permit allowed = %d, want 403", got)
		}
	})
}

// provisionExternal onboards an address with an external id into the tenant and returns the
// account id.
func (e *consentEstate) provisionExternal(tenant model.TenantID, email, externalID string) string {
	e.t.Helper()
	id := e.onboard(tenant, email, auth.RoleViewer)
	authtest.EditUser(e.t, e.eng.store, id, func(u *model.User) { u.ExternalID = externalID })
	return id.String()
}

// rosterHuman writes a human identity with externalID into tenant's roster. accounts are the
// external ids the person's account may carry when it is not externalID.
func (e *consentEstate) rosterHuman(tenant model.TenantID, externalID string, accounts ...string) {
	e.t.Helper()
	ctx := context.Background()
	meta := map[string]any{"principal_type": "human"}
	if len(accounts) > 0 {
		meta["attr_account_refs"] = strings.Join(accounts, " ")
	}
	if err := e.eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, err := sc.Identities().Create(ctx, model.Identity{
			Name: externalID, Kind: "human", ExternalID: externalID,
			Metadata: meta,
		})
		return err
	}); err != nil {
		e.t.Fatalf("roster identity: %v", err)
	}
}

// TestAPermitNamingTheUsersCredentialBlocksRetirement: a permit naming one of
// the account's credentials blocks its retirement like one naming the account.

// participantSteps is a workflow graph that names who in one participant role
// only: as the work's owner, as the target of an assignment, or as the
// recipient of a message. Every other participant is other.
func participantSteps(t *testing.T, role string, who, other model.ID) []map[string]any {
	t.Helper()
	owner := other
	if role == "work owner" {
		owner = who
	}
	var steps []map[string]any
	if err := json.Unmarshal([]byte(workCreateSteps(t, owner)), &steps); err != nil {
		t.Fatal(err)
	}
	participant := map[string]any{"kind": "user", "ref": who.String()}
	switch role {
	case "work owner":
	case "assign target":
		steps = append(steps, map[string]any{
			"ref": "assign", "kind": "work-assign", "depends_on": []string{"create"},
			"config": map[string]any{
				"work_item_step_ref": "create", "expected_owner_epoch": 1, "target": participant, "require_ack": false,
			},
		})
	case "message recipient":
		steps = append(steps, map[string]any{
			"ref": "message", "kind": "work-message", "depends_on": []string{"create"},
			"config": map[string]any{
				"work_item_step_ref": "create", "channel_id": model.NewID().String(), "recipient": participant,
				"body": "please review",
			},
		})
	default:
		t.Fatalf("no participant role %q", role)
	}
	return steps
}

// TestAWorkflowNamingTheUserBlocksReadmissionUntilEdited: a workflow whose steps
// name the account, as the work's owner, as an assignment's target or as a
// message's recipient, each alone, blocks its retirement until the tenant edits
// the steps, and no workflow naming it in that role can be created while it
// retires.
func TestAWorkflowNamingTheUserBlocksReadmissionUntilEdited(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		e.requireRetirementCompletion(t, "editing workflow participants requires a blocked verdict and later completion")
		heir := e.onboard(e.tT, "workflow-heir@consent.test", "viewer")
		for i, role := range []string{"work owner", "assign target", "message recipient"} {
			t.Run(role, func(t *testing.T) {
				e := e.forSubtest(t)
				email := fmt.Sprintf("workflow-%d@consent.test", i)
				user := e.onboard(e.tT, email, "viewer")
				wfID := e.createRetirementWorkflow(e.tT, fmt.Sprintf("names-%d", i), participantSteps(t, role, user, heir), user, heir).String()
				e.deprovision(e.tT, user)
				late := e.do("POST", "/v1/m/orchestration/workflows", e.admin, e.tT, map[string]any{
					"name": fmt.Sprintf("late-%d", i), "steps": participantSteps(t, role, user, heir),
				})
				if editionOrchestrationAvailable {
					if late.code != http.StatusConflict || late.errorCode() != "subject_retirement_active" {
						t.Errorf("a workflow naming the retiring account as %s = %d %s, want 409 subject_retirement_active", role, late.code, late.raw)
					}
				} else if late.code != http.StatusNotImplemented || late.body["error"] != "orchestration_unavailable" {
					t.Errorf("Community workflow creation = %d %s, want 501 orchestration_unavailable", late.code, late.raw)
				}
				e.runPump()
				e.wantBlocked(t, user, e.tT, wfID)
				if r := e.readmit(e.tT, email, "viewer"); r.code != http.StatusConflict {
					t.Errorf("re-admission while a workflow names the account as %s = %d %s, want 409", role, r.code, r.raw)
				}
				stored := e.rowColumn(e.tT, "orchestration.workflow", model.ID(wfID), "steps")
				steps := participantSteps(t, role, heir, heir)
				edited := e.do("PUT", "/v1/m/orchestration/workflows/"+wfID+"/steps", e.admin, e.tT, map[string]any{"steps": steps})
				if editionOrchestrationAvailable {
					if edited.code != http.StatusOK {
						t.Fatalf("edit the steps = %d %s", edited.code, edited.raw)
					}
				} else {
					if edited.code != http.StatusNotImplemented || edited.body["error"] != "orchestration_unavailable" {
						t.Fatalf("Community workflow edit = %d %s, want 501 orchestration_unavailable", edited.code, edited.raw)
					}
					if got := e.rowColumn(e.tT, "orchestration.workflow", model.ID(wfID), "steps"); got != stored {
						t.Fatal("the refused edit changed the stored graph")
					}
					// Community has no authoring route. Model a resolved retained
					// graph through the guarded fixture seam before running retirement.
					b, err := json.Marshal(steps)
					if err != nil {
						t.Fatal(err)
					}
					ctx := context.Background()
					mutate := func(fn func(store.Scope) error) error { return e.eng.store.Mutate(ctx, e.tT, fn) }
					if err := auth.FencedWrite(ctx, e.eng.authr, e.tT, []model.ID{heir}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
						repo, err := sc.Ext("orchestration.workflow")
						if err != nil {
							return err
						}
						rec, err := repo.Get(ctx, model.ID(wfID))
						if err != nil {
							return err
						}
						rec["steps"] = string(b)
						_, err = repo.Update(ctx, rec)
						return err
					}); err != nil {
						t.Fatalf("resolve the stored workflow: %v", err)
					}
				}
				e.runPump()
				e.wantRetired(t, user, e.tT)
			})
		}
	})
}

// publishManaged publishes content on a managed surface of tenant.
func (e *consentEstate) publishManaged(tenant model.TenantID, surface, content string) consentResp {
	e.t.Helper()
	return e.do("POST", "/v1/m/claude-policy/"+surface+"/publish", e.admin, tenant, map[string]any{"content": content})
}

// managedNaming is a valid document of a managed surface that names alias in a
// value no type fixes.
func managedNaming(surface, alias string) string {
	switch surface {
	case "managed-settings":
		return `{"x-policy-owner":"` + alias + `"}`
	case "hooks":
		return `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"notify ` + alias + `"}]}]}}`
	case "managed-mcp":
		return `{"allowedMcpServers":[{"serverName":"` + alias + `"}]}`
	case "sandbox":
		return `{"network":{"allowedDomains":["` + alias + `"]}}`
	}
	return ""
}

// inertStep is a declared module's step that finds nothing and removes nothing.
type inertStep struct{ module string }

// Module implements auth.RetirementStep.
func (s inertStep) Module() string { return s.module }

// RetireUser implements auth.RetirementStep.
func (s inertStep) RetireUser(context.Context, auth.RetirementRequest) (auth.RetirementOutcome, error) {
	return auth.RetirementOutcome{}, nil
}

// TestNHISponsorshipBlocksReadmissionUntilReassigned proves durable sponsorship
// remains an obligation after directory inventory moves editions.
func TestNHISponsorshipBlocksReadmissionUntilReassigned(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		e.requireRetirementCompletion(t, "reassigning sponsorship requires a blocked verdict and later completion")
		const email = "sponsor@consent.test"
		user := model.ID(e.provisionExternal(e.tT, email, "ext-sponsor"))
		heir := model.ID(e.provisionExternal(e.tT, "sponsor-heir@consent.test", "ext-sponsor-heir"))
		e.rosterHuman(e.tT, "ext-sponsor")
		e.rosterHuman(e.tT, "ext-sponsor-heir")
		id := e.seedFenced(e.tT, "governance.nhi_lifecycle", nhiRecord("agent-sponsor", "sponsor_ref", "ext-sponsor"), user)
		e.deprovision(e.tT, user)
		e.runPump()
		e.wantBlocked(t, user, e.tT, "agent-sponsor")
		if r := e.readmit(e.tT, email, "viewer"); r.code != http.StatusConflict {
			t.Errorf("re-admission while the account sponsors an agent = %d %s, want 409", r.code, r.raw)
		}
		ctx := context.Background()
		refs := e.authorityRefs(heir)
		if err := e.eng.store.Mutate(ctx, e.tT, func(sc store.Scope) error {
			fact, err := directoryEpochFact(ctx, sc)
			if err != nil {
				return err
			}
			locker, ok := sc.(store.DirectoryAuthoritySnapshotLocker)
			if !ok {
				return fmt.Errorf("scope has no directory authority barrier")
			}
			if err := locker.LockDirectoryAuthoritySnapshot(ctx, store.AuthoritySnapshotBundle{Facts: []store.AuthorizationFactRef{fact}, UserAuthorities: refs}); err != nil {
				return err
			}
			repo, err := sc.Ext("governance.nhi_lifecycle")
			if err != nil {
				return err
			}
			rec, err := repo.Get(ctx, id)
			if err != nil {
				return err
			}
			rec["sponsor_ref"] = "ext-sponsor-heir"
			_, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatalf("reassign durable sponsorship: %v", err)
		}
		e.runPump()
		e.wantRetired(t, user, e.tT)
	})
}

// TestASponsorTheDirectoryNamesOtherwiseBlocksRetirement: an LDAP directory names a person by DN,
// and their account carries another external id. What the person sponsors or owns holds the removal
// of that account all the same, and of no other account.
func TestASponsorTheDirectoryNamesOtherwiseBlocksRetirement(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		e.requireRetirementCompletion(t, "an account that is held needs one that is not to compare with")
		const (
			dn, account             = "uid=ana,ou=people,dc=consent,dc=test", "entryUUID:6b1f0f6e-3c55-4a8e-9a53-0f5f8a0c1d11"
			otherDN, anotherAccount = "uid=eve,ou=people,dc=consent,dc=test", "entryUUID:11111111-2222-4333-8444-555555555555"
		)
		user := model.ID(e.provisionExternal(e.tT, "ana@consent.test", account))
		other := model.ID(e.provisionExternal(e.tT, "eve@consent.test", anotherAccount))
		e.rosterHuman(e.tT, dn, "objectGUID:0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9", account)
		e.rosterHuman(e.tT, otherDN, anotherAccount)
		e.seedFenced(e.tT, "governance.nhi_lifecycle", nhiRecord("agent-sponsored", "sponsor_ref", dn), user)
		e.seedFenced(e.tT, "governance.nhi_lifecycle", nhiRecord("account-owned", "owner_ref", dn), user)
		e.deprovision(e.tT, user)
		e.deprovision(e.tT, other)
		e.runPump()
		e.wantBlocked(t, user, e.tT, "agent-sponsored", "account-owned")
		e.wantRetired(t, other, e.tT)
	})
}
