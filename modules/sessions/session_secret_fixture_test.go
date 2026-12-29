// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The fixtures the tests of granted secrets, credentials, registry tokens and vault items
// share with the tests of a secret attached at launch (session_secret_env_test.go, Engineer).

// secretCanary is a stored secret's value no output, row or record may carry.
const secretCanary = "ghp_LEAKCANARY_session_secret_0123456789"

var githubSecretEnv = []SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: "env/github"}}

// stepUpMet are the questions of a launch whose caller met the step-up of giving a secret.
var stepUpMet = callerAsks{secretStepUp: func() error { return nil }}

func secretEnvParams(refs []SecretEnvRef, mayUse bool) CreateRunParams {
	return CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
		Actor: actorU, ActorKind: actorKindU,
		SecretEnv: append([]SecretEnvRef(nil), refs...), MayUseSecretEnv: mayUse, asks: stepUpMet,
	}
}

func specEnvValue(spec LaunchSpec, name string) (string, bool) {
	for _, e := range spec.Env {
		if e.Name == name {
			return e.Value, true
		}
	}
	return "", false
}

func runEventDetails(t *testing.T, m *Module, tenant model.TenantID, runRef string) []string {
	t.Helper()
	var details []string
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		records, _, err := repo.List(context.Background(), model.Query{
			Filters: []model.Filter{eq(colEvRunRef, runRef)}, Limit: 100,
		})
		for _, ev := range records {
			details = append(details, ev.String(colEvEvent)+": "+ev.String(colEvDetail))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return details
}
