// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// forbidNetworkSessions stores an active rule that refuses principal, a Cedar scope, every session
// with network access. It is a durable authored revision as an upgraded installation would carry
// it; authoring is Business, but stored-policy enforcement is shared by every edition.
func forbidNetworkSessions(t *testing.T, st store.Store, gov *governance.Module, tenant model.TenantID, principal string) {
	t.Helper()
	ctx := context.Background()
	source := `forbid (` + principal + `, action == Action::"sessions:run:write", resource) when { resource.kind == "session.launch" && resource.network == "true" };`
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("governance.policy_revision")
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{"surface": "cedar", "revision": int64(1), "content": source, "author": "fixture", "validated": true, "active": true, "note": ""})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := gov.ReloadActivePDP(ctx, tenant); err != nil {
		t.Fatal(err)
	}
}

// Exercise the engine's exact RequestEvaluator + ScopedGrants composition and the real
// create/resume child-preparation path. Only the external process is a test runner. The profile
// declares no host besides its provider: the session gets the network all the same, so a rule
// against network access refuses it.
func TestAuthoredNetworkForbidReachesComposedLaunchAndResumes(t *testing.T) {
	for _, operation := range []string{"launch", "resume", "engine resume"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			f := newAccountHomeAuthorityFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, true)
			admin := f.adminLogin()
			tenant := f.createOrg(admin, "network-policy")
			token := f.member(t, admin, tenant, "finance@network.test", "")
			person, err := f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			group := authtest.Group(t, f.st, tenant, "Finance", "", person.UserID)
			person, err = f.authr.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			if len(person.GroupsIn(tenant)) == 0 {
				t.Fatal("fixture is not a Finance member")
			}
			gov := governance.New()
			gov.UseData(api.NewModuleData(f.st))
			az := auth.NewAuthorizer(gov.RequestEvaluator(), auth.WithScopedGrants(gov.ScopedGrants()))
			WithWorkAuthorizer(az)(f.m)
			runner := &fakeRunner{initSID: "network-composed"}
			WithRunner(runner)(f.m)
			WithCredentialSource(staticCred())(f.m)
			WithSessionWorkspaceRoot(t.TempDir())(f.m)
			f.m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
			bindStoreStanding(f.m, f.st)
			profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
			f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", token).withProfiles(profile)
			launch := func() (runDTO, error) {
				return f.m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile, Actor: person.Actor(), ActorKind: model.ActorUser, asks: f.m.principalAsks(ctx, tenant, person)})
			}
			// Establish all launch preconditions before installing the authored forbid.
			initial, err := launch()
			if err != nil {
				t.Fatalf("control launch: %v", err)
			}
			if launchCount(runner) != 1 {
				t.Fatal("control did not launch its child")
			}
			if operation != "launch" {
				if _, err := f.m.stopRun(ctx, tenant, initial.RunRef, person.Actor(), model.ActorUser); err != nil {
					t.Fatal(err)
				}
				if operation == "engine resume" {
					if err := mutateRunForWorkTest(f.m, tenant, initial.RunRef, func(rec model.Record) { rec[colReason] = engineStoppedReason }); err != nil {
						t.Fatal(err)
					}
				}
			}
			forbidNetworkSessions(t, f.st, gov, tenant, `principal in Group::"`+group.Group.ID.String()+`"`)
			// Admission lacks launch attributes and remains allowed. The late question must
			// consume the authored deny without replacing that admission with a new grant.
			if decision := az.Authorize(ctx, auth.Request{Principal: person, Tenant: tenant, Permission: permRunWrite, Resource: auth.ResourceFor(permRunWrite)}); !decision.Allow {
				t.Fatalf("ordinary admission changed: %+v", decision)
			}
			switch operation {
			case "launch":
				_, err = launch()
			case "resume":
				_, err = f.m.resumeRunInternal(ctx, tenant, initial.RunRef, person.Actor(), model.ActorUser, "", false, f.m.principalAsks(ctx, tenant, person))
			case "engine resume":
				_, err = f.m.resumeRunInternal(withEngineResume(ctx, person), tenant, initial.RunRef, person.Actor(), model.ActorUser, "", false, callerAsks{})
			}
			var refusal *runErr
			if !errors.As(err, &refusal) || refusal.status != http.StatusForbidden || !strings.Contains(refusal.Error(), "network access") {
				t.Errorf("authored deny bypassed on %s: %v; want network 403", operation, err)
			}
			if got := launchCount(runner); got != 1 {
				t.Errorf("authored deny started a child on %s: launches=%d, want 1", operation, got)
			}
		})
	}
}
