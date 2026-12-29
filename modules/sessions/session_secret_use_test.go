// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// useVault is the production vault's shape: it records a use refused at a launch, and it
// is told who each opening is for.
type useVault struct {
	*fakeVault
	refused []string
	opened  []auth.SecretUse
	// openedNames is the secret each opening of opened was for, in the same order.
	openedNames []string
	refuses     []auth.SecretUse
}

func (v *useVault) Open(ctx context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	v.opened = append(v.opened, auth.SecretUseFrom(ctx, auth.SecretUseEngine))
	v.openedNames = append(v.openedNames, locator)
	return v.fakeVault.Open(ctx, tenant, locator)
}

// openingsOf is the uses of every opening of the secret name, and of every other secret.
func (v *useVault) openingsOf(name string) (of, others []auth.SecretUse) {
	for i, use := range v.opened {
		if v.openedNames[i] == name {
			of = append(of, use)
		} else {
			others = append(others, use)
		}
	}
	return of, others
}

func (v *useVault) RefuseUse(_ context.Context, tenant model.TenantID, name string, use auth.SecretUse, reason string) error {
	v.refused = append(v.refused, tenant.String()+"|"+name+"|"+reason)
	v.refuses = append(v.refuses, use)
	return nil
}

// A launch names, for every secret it opens, the person whose credential started it and
// the session; a launch whose person no grant covers is refused, and each refused secret
// reaches the record with the person, the session and «no grant».
func TestLaunchNamesThePersonAndSessionOfEachSecretUse(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	person := model.NewID()
	v := &useVault{fakeVault: newFakeVault()}
	v.values[tenant.String()+"|env/deploy"] = "a-long-enough-fixture-value"
	m := &Module{Dependencies: &Dependencies{}, rt: &runtimeState{Dependencies: &Dependencies{ProviderVault: v}}}
	p := &CreateRunParams{SecretEnv: []SecretEnvRef{{Env: "DEPLOY_TOKEN", Secret: "env/deploy"}}, MayUseSecretEnv: true, asks: stepUpMet,
		queuedCredential: auth.QueuedCredential{UserID: person}}

	if err := m.refuseSecretEnv(context.Background(), tenant, p, "run-1"); err != nil {
		t.Fatalf("an administrator's attach was refused: %v", err)
	}
	if _, err := m.resolveSecretEnv(context.Background(), tenant, p.SecretEnv, launchSecretUse(p, "run-1")); err != nil {
		t.Fatal(err)
	}
	want := auth.SecretUse{Kind: auth.SecretUseSession, Person: person, Session: "run-1"}
	if len(v.opened) != 1 || v.opened[0] != want {
		t.Fatalf("the vault was told %+v, want %+v", v.opened, want)
	}

	p.MayUseSecretEnv = false
	if err := m.refuseSecretEnv(context.Background(), tenant, p, "run-2"); err == nil {
		t.Fatal("a person no grant covers was handed a secret")
	}
	want.Session = "run-2"
	if len(v.refused) != 1 || v.refused[0] != tenant.String()+"|env/deploy|"+auth.SecretRefusedNoGrant || v.refuses[0] != want {
		t.Fatalf("refusals recorded = %v %+v", v.refused, v.refuses)
	}

	// A resume by a person's token carries no queued credential: the person is read
	// from the run's actor.
	resumed := &CreateRunParams{Actor: "user:" + person.String(), ActorKind: model.ActorUser}
	if got := launchSecretUse(resumed, "run-3"); got.Person != person || got.Session != "run-3" {
		t.Fatalf("resume use = %+v", got)
	}
}

// A launch's use names the departments its caller belongs to, read from the same standing
// the launch's department standards come from, so the record says which department used
// a secret. A caller in no department, a build with no standards wired, and a standing that
// cannot be read (a resume, which does not read it otherwise) name none.
func TestALaunchNamesItsCallersDepartmentInEachSecretUse(t *testing.T) {
	person := model.NewID()
	launch := func(standing func() (launchStanding, error)) *CreateRunParams {
		return &CreateRunParams{queuedCredential: auth.QueuedCredential{UserID: person}, asks: callerAsks{standing: standing}}
	}
	inDepartments := func(departments ...string) func() (launchStanding, error) {
		return func() (launchStanding, error) { return launchStanding{departments: departments}, nil }
	}
	for _, tc := range []struct {
		name string
		p    *CreateRunParams
		want string
	}{
		{"one department", launch(inDepartments("finance")), "finance"},
		{"two departments", launch(inDepartments("finance", "finance-emea")), "finance,finance-emea"},
		{"no department", launch(inDepartments()), ""},
		{"no standards wired", launch(nil), ""},
		{"standing unreadable", launch(func() (launchStanding, error) { return launchStanding{}, errors.New("store down") }), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := launchSecretUse(tc.p, "run-1")
			if got.Department != tc.want || got.Person != person || got.Session != "run-1" || got.Kind != auth.SecretUseSession {
				t.Fatalf("use = %+v, want department %q for the person and the session", got, tc.want)
			}
		})
	}
}
