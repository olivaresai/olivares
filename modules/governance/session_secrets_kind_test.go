// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// A secret is of one of two kinds (COURSE.md journey 9), and a secret registered here is
// the one agents use: every answer that names one says so with the value the secret list
// uses (api.SecretKindAgentsUse), to the administrator who registers and grants it and to
// the person it was granted to.
func TestSessionSecretAnswersSayTheirKind(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	registered := f.do("PUT", secretsPath, f.admin, map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": secretHost})
	if registered.code != http.StatusOK {
		t.Fatalf("register env/facturas = %d %s", registered.code, registered.raw)
	}
	if registered.body["kind"] != api.SecretKindAgentsUse {
		t.Errorf("the answer to registering env/facturas says kind %v, want %s", registered.body["kind"], api.SecretKindAgentsUse)
	}
	id, _ := registered.body["id"].(string)
	granted := f.grant(id, "user", f.ivan)
	if granted.code != http.StatusOK {
		t.Fatalf("grant to Ivan = %d %s", granted.code, granted.raw)
	}
	if granted.body["kind"] != api.SecretKindAgentsUse {
		t.Errorf("the answer to granting it says kind %v, want %s", granted.body["kind"], api.SecretKindAgentsUse)
	}
	for who, token := range map[string]string{"the administrator": f.admin, "Ivan, its grantee": f.ivanToken} {
		one := f.do("GET", secretsPath+"/"+id, token, nil)
		if one.code != http.StatusOK || one.body["kind"] != api.SecretKindAgentsUse {
			t.Errorf("%s reads it = %d %s, want kind %s", who, one.code, one.raw, api.SecretKindAgentsUse)
		}
		list := items(f.do("GET", secretsPath, token, nil))
		if len(list) != 1 || list[0].(map[string]any)["kind"] != api.SecretKindAgentsUse {
			t.Errorf("%s's list = %+v, want the one secret of kind %s", who, list, api.SecretKindAgentsUse)
		}
	}
}
