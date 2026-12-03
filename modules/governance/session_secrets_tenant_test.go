// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// A secret that agents use stays in its organization (dev, tenant isolation). In another
// organization its administrator and its people find it in no list, and its id answers 404
// there to a read, a grant, a revoke and a removal, the same as an id that does not exist;
// none of them changes it. The other organization's administrator and a person of it who
// name the first in the tenant header read nothing of it and write nothing, also after the
// first organization's administrator wrote a grant naming that person's id, and the person
// is handed nothing in their own organization.
func TestSessionSecretStaysInItsOrganization(t *testing.T) {
	f := newSecretFixture(t, license.EditionBusiness)
	id := f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("grant to Ivan = %d %s", r.code, r.raw)
	}

	other := f.h.createOrg(f.root, "secret-grants-other")
	_, otherAdmin := f.h.roleUser(f.root, other, "marta@secret-grants-other.test", auth.RoleAdmin)
	anaID, ana := f.h.roleUser(f.root, other, "ana@secret-grants-other.test", auth.RoleViewer)
	there := func(method, path, token string, body any) resp {
		t.Helper()
		return f.h.do(method, path, token, body, tenantHdr(other))
	}
	names := func(raw string) bool { return strings.Contains(raw, id) || strings.Contains(raw, "env/facturas") }
	sameAsMissing := func(what string, hidden, absent resp) {
		t.Helper()
		if hidden.code != http.StatusNotFound || absent.code != http.StatusNotFound || fmt.Sprint(hidden.body["error"]) != fmt.Sprint(absent.body["error"]) {
			t.Errorf("%s: the other organization's secret = %d %s; an id that does not exist = %d %s; want the same 404", what, hidden.code, hidden.raw, absent.code, absent.raw)
		}
	}
	missing := model.NewID().String()

	// In the other organization: no list names it, and its id is an id that does not exist.
	for who, token := range map[string]string{"the other organization's administrator": otherAdmin, "a person of the other organization": ana} {
		if r := there("GET", secretsPath, token, nil); r.code != http.StatusOK || names(r.raw) {
			t.Errorf("%s lists = %d %s, want 200 without the secret", who, r.code, r.raw)
		}
		sameAsMissing(who+" reads it", there("GET", secretsPath+"/"+id, token, nil), there("GET", secretsPath+"/"+missing, token, nil))
	}
	grantAna := map[string]any{"subject_kind": "user", "subject_ref": anaID}
	revokeIvan := map[string]any{"subject_kind": "user", "subject_ref": f.ivan}
	sameAsMissing("the other administrator grants it",
		there("PUT", secretsPath+"/"+id+"/grants", otherAdmin, grantAna), there("PUT", secretsPath+"/"+missing+"/grants", otherAdmin, grantAna))
	sameAsMissing("the other administrator revokes its grant",
		there("DELETE", secretsPath+"/"+id+"/grants", otherAdmin, revokeIvan), there("DELETE", secretsPath+"/"+missing+"/grants", otherAdmin, revokeIvan))
	sameAsMissing("the other administrator removes it",
		there("DELETE", secretsPath+"/"+id, otherAdmin, nil), there("DELETE", secretsPath+"/"+missing, otherAdmin, nil))

	// The other organization's administrator and its viewer name this one in the tenant
	// header: nothing read, nothing written. The administrator holds the secrets'
	// administration in her own organization, so a refused write here is the tenant's
	// refusal and not her role's.
	crossers := []struct{ who, token string }{
		{"the other organization's administrator", otherAdmin},
		{"a person of the other organization", ana},
	}
	crossing := func(stage string) {
		t.Helper()
		for _, c := range crossers {
			if r := f.do("GET", secretsPath, c.token, nil); names(r.raw) {
				t.Errorf("%s: %s naming this organization lists = %d %s, want nothing of the secret", stage, c.who, r.code, r.raw)
			}
			if r := f.do("GET", secretsPath+"/"+id, c.token, nil); r.code == http.StatusOK || names(r.raw) {
				t.Errorf("%s: %s naming this organization reads the secret = %d %s, want a refusal", stage, c.who, r.code, r.raw)
			}
			for what, r := range map[string]resp{
				"grants it to Ana":     f.do("PUT", secretsPath+"/"+id+"/grants", c.token, grantAna),
				"revokes Ivan's grant": f.do("DELETE", secretsPath+"/"+id+"/grants", c.token, revokeIvan),
				"removes it":           f.do("DELETE", secretsPath+"/"+id, c.token, nil),
				"registers one":        f.do("PUT", secretsPath, c.token, map[string]any{"secret": "env/facturas", "env": "OTHER_TOKEN", "host": secretHost}),
			} {
				if r.code != http.StatusForbidden && r.code != http.StatusNotFound {
					t.Errorf("%s: %s naming this organization %s = %d %s, want 403 or 404", stage, c.who, what, r.code, r.raw)
				}
			}
		}
	}
	crossing("before any grant names Ana")
	// The first organization's administrator names Ana's id in a grant. However the route
	// answers, she is not a member here, and nothing of the secret reaches her.
	r := f.grant(id, "user", anaID)
	t.Logf("a grant in this organization naming a person of another one answers %d %s", r.code, r.raw)
	crossing("after a grant names Ana")
	authz := auth.NewAuthorizer(f.h.gov.RequestEvaluator(), auth.WithScopedGrants(f.h.gov.ScopedGrants()))
	door := func(ctx context.Context, q auth.Request) (bool, auth.DecisionExplanation) {
		decision, why := authz.AuthorizeExplanation(ctx, q)
		return decision.Allow, why
	}
	granted, err := f.h.gov.SessionSecretsGrantedTo(context.Background(), other, f.h.principalOf(ana), door)
	if err != nil {
		t.Fatalf("SessionSecretsGrantedTo in her own organization: %v", err)
	}
	if len(granted) != 0 {
		t.Errorf("in her own organization a person of another one is handed %+v, want nothing", granted)
	}

	// Nothing the other organization asked changed the secret: still registered, still
	// granted to Ivan, and handed to him.
	read := f.do("GET", secretsPath+"/"+id, f.admin, nil)
	if read.code != http.StatusOK || !strings.Contains(read.raw, f.ivan) {
		t.Errorf("the administrator reads the secret = %d %s, want it with Ivan's grant", read.code, read.raw)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 || got[0] != (governance.SessionSecretGrant{ID: id, Secret: "env/facturas", Env: "FACTURAS_TOKEN", Host: secretHost}) {
		t.Errorf("after the other organization's attempts Ivan is handed %+v, want env/facturas", got)
	}
}
