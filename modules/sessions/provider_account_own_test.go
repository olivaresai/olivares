// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/skillset"
)

// TestMemberCreatesOwnAccountOnceAndStrangersDoNotSeeIt: a person makes their own account of
// a tool once (a second ask answers the same account), a colleague neither reads nor lists
// it, an administrator sees it without its home, and the retirement pass reads its owner as
// a person rather than as unknown metadata.
func TestMemberCreatesOwnAccountOnceAndStrangersDoNotSeeIt(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ana := h.userToken(root, tenant, "ana@arnela.test", auth.RoleEditor)
	luis := h.userToken(root, tenant, "luis@arnela.test", auth.RoleEditor)
	marta := h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ana, luis, marta)
	viewer := h.viewerToken(root, tenant, "vera@arnela.test")
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"
	mine := map[string]any{"driver": acctHomeDriver}

	first := h.doJSON("POST", base+"/mine", ana, mine, hdr)
	if first.code != http.StatusCreated {
		t.Fatalf("Ana's first own account = %d %s, want 201", first.code, first.raw)
	}
	ref, _ := first.body["account_ref"].(string)
	owner, _ := first.body["owner_id"].(string)
	if ref == "" || owner == "" {
		t.Fatalf("Ana's own account names no reference or owner: %s", first.raw)
	}
	if again := h.doJSON("POST", base+"/mine", ana, mine, hdr); again.code != http.StatusOK || again.body["account_ref"] != ref {
		t.Fatalf("Ana's second ask = %d %s, want 200 with %s", again.code, again.raw, ref)
	}
	if other := h.doJSON("POST", base+"/mine", luis, mine, hdr); other.code != http.StatusCreated || other.body["account_ref"] == ref {
		t.Fatalf("Luis's own account = %d %s, want 201 with an account of his own", other.code, other.raw)
	}
	if r := h.doJSON("POST", base+"/mine", viewer, mine, hdr); r.code != http.StatusForbidden {
		t.Fatalf("a viewer's own account = %d %s, want 403", r.code, r.raw)
	}

	// The colleague: the same 404 as an unknown reference, on the account and on the profile,
	// and no row in either list.
	for _, path := range []string{base + "/" + ref, "/v1/m/sessions/provider-profiles/" + ref} {
		if r := h.do("GET", path, luis, hdr); r.code != http.StatusNotFound {
			t.Fatalf("Luis reads %s = %d %s, want 404", path, r.code, r.raw)
		}
	}
	for _, path := range []string{base, "/v1/m/sessions/provider-profiles"} {
		r := h.do("GET", path, luis, hdr)
		if r.code != http.StatusOK || listed(r, ref) {
			t.Fatalf("Luis lists %s = %d %s, want 200 without %s", path, r.code, r.raw, ref)
		}
	}

	// The owner sees all of it; the administrator sees it as metadata, without its home.
	if r := h.do("GET", base+"/"+ref, ana, hdr); r.code != http.StatusOK || r.body["home_relative"] == "" {
		t.Fatalf("Ana reads her account = %d %s, want 200 with its home", r.code, r.raw)
	}
	r := h.do("GET", base+"/"+ref, marta, hdr)
	if r.code != http.StatusOK || r.body["home_relative"] != "" || r.body["owner_id"] != owner {
		t.Fatalf("the administrator reads Ana's account = %d %s, want 200 naming Ana and no home", r.code, r.raw)
	}
	if r := h.do("GET", base, marta, hdr); r.code != http.StatusOK || !listed(r, ref) {
		t.Fatalf("the administrator lists accounts = %d %s, want Ana's among them", r.code, r.raw)
	}

	var unknown []string
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
		var err error
		unknown, err = providerAccountRetirementUnknowns(context.Background(), sc)
		return err
	}); err != nil || len(unknown) != 0 {
		t.Fatalf("retirement pass over a person's own account = %v, %v; want no unknown kind", unknown, err)
	}
}

// TestAnotherPersonsOwnAccountLeaksNowhere: Ana's own account reaches Luis through no other
// door: naming it to resolve, the detected skills of its home, a model read in its home,
// failover onto it, its usage read by an administrator, a create replaying its retry key,
// and the source bindings on it. Ana keeps each one she had.
func TestAnotherPersonsOwnAccountLeaksNowhere(t *testing.T) {
	ctx := context.Background()
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ana := h.userToken(root, tenant, "ana@arnela.test", auth.RoleEditor)
	luis := h.userToken(root, tenant, "luis@arnela.test", auth.RoleEditor)
	marta := h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ana, luis, marta)
	hdr := tenantHdr(tenant)
	mine := func(token string) map[string]any {
		r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", token, map[string]any{"driver": acctHomeDriver}, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("own account = %d %s", r.code, r.raw)
		}
		return r.body
	}
	own := mine(ana)
	ref, anaID := own["account_ref"].(string), model.ID(own["owner_id"].(string))
	luisID := model.ID(mine(luis)["owner_id"].(string))
	asPerson := func(id model.ID) api.ModuleContext {
		return api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: id, CredID: model.NewID()}}
	}

	// 1. Resolve naming Ana's account.
	if r := h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", luis, map[string]any{"driver": acctHomeDriver, "account": ref}, hdr); r.code != http.StatusNotFound {
		t.Errorf("1. Luis resolves Ana's account = %d %s, want 404", r.code, r.raw)
	}

	// 2. A skill in Ana's home is detected for Ana only.
	skill := filepath.Join(acctRow(t, m, tenant, ref).String(colPPConfigHome), "skills", "research")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: research\ndescription: Review sources.\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	detectedIn := func(id model.ID) bool {
		// A principal built here has no session for the route authorizer to read, so the
		// tenant-wide profile read above the owner rule is left out of this question.
		authorizer := m.WorkAuthorizer
		m.WorkAuthorizer = nil
		defer func() { m.WorkAuthorizer = authorizer }()
		got, err := m.DetectSkills(ctx, asPerson(id), skillset.ParseDetectedSkill)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(got, func(s skillset.DetectedSkill) bool { return s.ProfileRef == ref })
	}
	if !detectedIn(anaID) || detectedIn(luisID) {
		t.Errorf("2. a skill in Ana's home: Ana %v, Luis %v; want Ana only", detectedIn(anaID), detectedIn(luisID))
	}

	// 3. The model read never runs the tool in a person's own home.
	prof, err := m.GetProfile(ctx, tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ModelProfileHomes(tenant, prof); err == nil {
		t.Error("3. the model read answers Ana's own home, want a refusal")
	}

	// 4. Failover from a used-up shared account never lands on a person's own account.
	shared := h.doJSON("POST", "/v1/m/sessions/provider-accounts", marta, map[string]any{"driver": acctHomeDriver, "name": "shared"}, hdr)
	if shared.code != http.StatusCreated {
		t.Fatalf("shared account = %d %s", shared.code, shared.raw)
	}
	sharedRef := shared.body["account_ref"].(string)
	now := time.Now()
	later := now.Add(time.Hour)
	m.rt.AccountUsage = func(_ context.Context, _ model.TenantID, _ string, account string, _ bool) []AccountUsage {
		if account == sharedRef {
			return []AccountUsage{{Window: "seven_day", Label: "Weekly", Utilization: 100, ResetsAt: &later, ObservedAt: now}}
		}
		return []AccountUsage{{Window: "seven_day", Label: "Weekly", Utilization: 10, ObservedAt: now}}
	}
	if got, err := m.accountWithRoom(ctx, tenant, acctHomeDriver, testEnvRef, acctRow(t, m, tenant, sharedRef), now); err == nil && got.String(colPPOwnerRef) != "" {
		t.Errorf("4. failover from the shared account chose %s, a person's own account", got.String(colPPRef))
	}

	// 6. Usage: the owner reads it, the administrator reads the account without it.
	if r := h.do("GET", "/v1/m/sessions/provider-accounts/"+ref, ana, hdr); r.body["usage"] == nil {
		t.Errorf("6. Ana reads her account without its usage: %s", r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/provider-accounts/"+ref, marta, hdr); r.code != http.StatusOK || r.body["usage"] != nil {
		t.Errorf("6. the administrator reads Ana's usage = %d %s, want 200 without usage", r.code, r.raw)
	}

	// 7. The own-account retry keys are the server's: a create naming one is refused.
	if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts", luis, map[string]any{"driver": acctHomeDriver, "idempotency_key": "own-0123456789abcdef"}, hdr); r.code != http.StatusUnprocessableEntity {
		t.Errorf("7. a create with an own- retry key = %d %s, want 422", r.code, r.raw)
	}

	// 8. A source binding on Ana's account is listed to Ana only.
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerBindingKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colPBRef: bindingRefPrefix + model.NewID().String(), colPBSourceID: model.NewID().String(), colPBSourceRev: int64(1),
			colPBSourceName: "seeded", colPBEnvRef: testEnvRef, colPBSelector: "seeded", colPBProfileID: ref,
			colPBDriver: acctHomeDriver, colPBState: BindingActive, colPBBoundAt: model.NewTimestamp(now).String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]bool{ana: true, luis: false} {
		r := h.do("GET", "/v1/m/sessions/provider-source-bindings", who, hdr)
		if r.code != http.StatusOK || listed(r, ref) != want {
			t.Errorf("8. bindings list = %d %s, want Ana's binding listed %v", r.code, r.raw, want)
		}
	}
}

// listed reports whether a list answer holds an item whose account_ref or profile_ref is ref.
func listed(r resp, ref string) bool {
	items, _ := r.body["items"].([]any)
	for _, item := range items {
		row, _ := item.(map[string]any)
		if row["account_ref"] == ref || row["profile_ref"] == ref {
			return true
		}
	}
	return false
}

// A person makes their own account of a tool without anyone assigning them an organization
// login of it: the account is theirs (EDITIONS P1). The tool is still the organization's to
// assign, so one withdrawn from them is not reached through an account of their own, and an
// assignment that cannot be read makes nothing: the refused asks leave no account behind.
func TestOwnAccountAsksTheToolNotAnOrganizationLogin(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ana := h.userToken(root, tenant, "ana@arnela.test", auth.RoleEditor)
	luis := h.userToken(root, tenant, "luis@arnela.test", auth.RoleEditor)
	access := &fakeProfileAccess{}
	m.rt.ProfileAccess = access
	hdr := tenantHdr(tenant)
	mine := map[string]any{"driver": acctHomeDriver}

	if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", ana, mine, hdr); r.code != http.StatusCreated {
		t.Fatalf("Ana's own account, nobody assigned her a login = %d %s, want 201", r.code, r.raw)
	}
	access.deny("tool:" + acctHomeDriver)
	if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", luis, mine, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Luis's own account of a withdrawn tool = %d %s, want 403", r.code, r.raw)
	}
	access.deny()
	access.setErr(context.DeadlineExceeded)
	if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", luis, mine, hdr); r.code != http.StatusServiceUnavailable {
		t.Fatalf("Luis's own account with the assignment unreadable = %d %s, want 503", r.code, r.raw)
	}
	access.setErr(nil)
	if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", luis, mine, hdr); r.code != http.StatusCreated {
		t.Fatalf("Luis's own account once the tool is his again = %d %s, want 201 (nothing was made before)", r.code, r.raw)
	}
}
