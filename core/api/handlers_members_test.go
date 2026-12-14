// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestListMembersRosterAuthzAndIsolation covers the console members-grid seam
// (GET /v1/members) at the HTTP boundary: it is tenant-scoped, gated by the
// admin-tier user:read, never leaks another tenant's members, and carries the
// role but no secret.
func TestListMembersRosterAuthzAndIsolation(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "acme")
	tenantB := h.createOrg(admin, "globex")

	mkUser := func(email, pass, role string, tenant model.TenantID) string {
		r := h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": pass, "tenant": tenant.String(), "role": role}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create user %s = %d %s", email, r.code, r.raw)
		}
		lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": pass}, nil)
		if lr.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, lr.code, lr.raw)
		}
		return lr.body["token"].(string)
	}

	// tenant A: an admin (holds user:read) and an editor (does not).
	boss := mkUser("boss@acme.com", "bosspass1234", auth.RoleAdmin, tenantA)
	hand := mkUser("hand@acme.com", "handpass1234", auth.RoleEditor, tenantA)
	// tenant B: an owner that A must never see.
	mkUser("chief@globex.com", "chiefpass1234", auth.RoleOwner, tenantB)

	// The admin sees A's full roster (boss + hand), with roles and no secret.
	r := h.do("GET", "/v1/members", boss, nil, tenantHdr(tenantA))
	if r.code != http.StatusOK {
		t.Fatalf("admin roster = %d %s", r.code, r.raw)
	}
	items := r.body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("A roster = %d members, want 2: %s", len(items), r.raw)
	}
	roles := map[string]string{}
	for _, it := range items {
		m := it.(map[string]any)
		if m["email"] == "chief@globex.com" {
			t.Fatalf("tenant leak: A roster contains a globex member: %s", r.raw)
		}
		if _, leaked := m["password_hash"]; leaked {
			t.Fatalf("roster leaked a password hash: %s", r.raw)
		}
		if _, leaked := m["password"]; leaked {
			t.Fatalf("roster leaked a password: %s", r.raw)
		}
		roles[m["email"].(string)] = m["role"].(string)
	}
	if roles["boss@acme.com"] != auth.RoleAdmin {
		t.Errorf("boss role = %q, want admin", roles["boss@acme.com"])
	}
	if roles["hand@acme.com"] != auth.RoleEditor {
		t.Errorf("hand role = %q, want editor", roles["hand@acme.com"])
	}

	// The editor lacks user:read — the roster is admin-tier.
	if e := h.do("GET", "/v1/members", hand, nil, tenantHdr(tenantA)); e.code != http.StatusForbidden {
		t.Fatalf("editor roster = %d, want 403", e.code)
	}

	// A's admin is not a member of B — forbidden, not a cross-tenant read.
	if x := h.do("GET", "/v1/members", boss, nil, tenantHdr(tenantB)); x.code != http.StatusForbidden {
		t.Fatalf("A admin in B = %d, want 403", x.code)
	}

	// The superadmin listing B sees only B's member, never A's.
	if b := h.do("GET", "/v1/members", admin, nil, tenantHdr(tenantB)); b.code != http.StatusOK {
		t.Fatalf("superadmin roster B = %d %s", b.code, b.raw)
	} else {
		bitems := b.body["items"].([]any)
		for _, it := range bitems {
			if em := it.(map[string]any)["email"]; em == "boss@acme.com" || em == "hand@acme.com" {
				t.Fatalf("tenant B roster leaked an acme member: %s", b.raw)
			}
		}
	}

	// Unauthenticated is rejected before any read.
	if u := h.do("GET", "/v1/members", "", nil, tenantHdr(tenantA)); u.code != http.StatusUnauthorized {
		t.Fatalf("no-auth roster = %d, want 401", u.code)
	}
}

func TestPeopleRosterBeyondOneThousand(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "people")
	reader := roleToken(t, h, admin, "manager@example.org", auth.RoleAdmin, tenant)
	actor := h.principalOf(reader).Actor()
	ctx := t.Context()
	var suspended model.ID
	for i := 1; i <= 1000; i++ {
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			u, err := as.Users().Create(ctx, model.User{Email: fmt.Sprintf("member%d@example.org", i), Status: model.StatusActive})
			if err != nil {
				return err
			}
			if _, err = as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: tenant, Role: auth.RoleViewer}); err != nil {
				return err
			}
			suspended = u.ID
			return nil
		}); err != nil {
			t.Fatalf("create member %d: %v", i, err)
		}
	}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.TenantExclusions().Create(ctx, model.TenantExclusion{UserID: suspended, TargetTenantID: tenant, Kind: model.ExclusionSuspend, CreatedBy: actor})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Read the same ordinary roster as People, without requesting enrollment data.
	seen, cursors := map[string]string{}, map[string]bool{}
	path := "/v1/members?limit=1000"
	for {
		r := h.do(http.MethodGet, path, reader, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("People roster = %d %s", r.code, r.raw)
		}
		for _, item := range r.body["items"].([]any) {
			row := item.(map[string]any)
			id := row["user_id"].(string)
			if _, exists := seen[id]; exists {
				t.Fatalf("repeated member %s", id)
			}
			seen[id] = row["status"].(string)
		}
		if !r.body["has_more"].(bool) {
			break
		}
		cursor, _ := r.body["cursor"].(string)
		if cursor == "" || cursors[cursor] {
			t.Fatalf("unusable roster cursor %q", cursor)
		}
		cursors[cursor] = true
		path = "/v1/members?limit=1000&cursor=" + url.QueryEscape(cursor)
	}
	active := 0
	for _, status := range seen {
		if status == string(model.StatusActive) {
			active++
		}
	}
	if len(seen) != 1001 || active != 1000 || seen[suspended.String()] != "suspended" {
		t.Fatalf("People roster: %d members, %d active, last member %q", len(seen), active, seen[suspended.String()])
	}
}

func TestMemberSecondFactorsBounded(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "factors")
	other := h.createOrg(admin, "other-factors")
	ctx := context.Background()
	wants := map[string]bool{}
	for _, tc := range []struct {
		name   string
		factor string
		status model.LifecycleStatus
		tenant model.TenantID
	}{
		{"totp", "totp", model.StatusActive, tenant},
		{"passkey", "passkey", model.StatusActive, tenant},
		{"none", "", model.StatusActive, tenant},
		{"inactive", "", model.StatusInactive, tenant},
		{"pending", "pending", model.StatusActive, tenant},
		{"foreign", "passkey", model.StatusActive, other},
	} {
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			u, err := as.Users().Create(ctx, model.User{Email: tc.name + "@example.com", Status: tc.status})
			if err != nil {
				return err
			}
			if _, err = as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: tc.tenant, Role: auth.RoleViewer}); err != nil {
				return err
			}
			if tc.factor == "totp" || tc.factor == "pending" {
				c := model.TOTPCredential{AccountID: u.ID, SeedSealed: "sealed-fixture", Algorithm: "SHA1", Digits: 6, Period: 30}
				if tc.factor == "totp" {
					now := (model.SystemClock{}).Now()
					c.ConfirmedAt = &now
				}
				if _, err = as.TOTPCredentials().Create(ctx, c); err != nil {
					return err
				}
			}
			if tc.factor == "passkey" {
				if _, err = as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{UserID: u.ID, CredentialID: u.ID.String(), Credential: []byte(`{}`)}); err != nil {
					return err
				}
			}
			if tc.tenant == tenant {
				wants[u.ID.String()] = tc.factor == "totp" || tc.factor == "passkey"
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 4; page++ {
		r := h.do("GET", "/v1/members?include_second_factors=true&limit=2&cursor="+url.QueryEscape(cursor), admin, nil, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("roster = %d %s", r.code, r.raw)
		}
		items := r.body["items"].([]any)
		if len(items) > 2 {
			t.Fatalf("unbounded page: %d", len(items))
		}
		for _, item := range items {
			m := item.(map[string]any)
			id := m["user_id"].(string)
			want, ok := wants[id]
			if !ok || seen[id] {
				t.Fatalf("unexpected or repeated member: %s", id)
			}
			if got, ok := m["second_factor_enrolled"].(bool); !ok || got != want {
				t.Errorf("enrollment for %s = %v, want %v", id, m["second_factor_enrolled"], want)
			}
			for _, key := range []string{"seed_sealed", "seed_hint", "credential", "recovery_codes", "otpauth_uri"} {
				if _, ok := m[key]; ok {
					t.Errorf("secret field %s", key)
				}
			}
			seen[id] = true
		}
		if r.body["has_more"] == false {
			break
		}
		cursor, _ = r.body["cursor"].(string)
		if cursor == "" {
			t.Fatal("missing cursor")
		}
	}
	if len(seen) != len(wants) {
		t.Fatalf("read %d members, want %d", len(seen), len(wants))
	}
}

// TestListMembersCarriesSessionsAndLastActive: the People table's «sessions» and «last
// active» columns come from the roster itself. A member who signed in holds live sessions
// and a last-active time; one who never did carries zero and no time (never invented); and
// another tenant's people are not in the read at all.
func TestListMembersCarriesSessionsAndLastActive(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "acme-activity")
	tenantB := h.createOrg(admin, "globex-activity")
	mk := func(email, pass, role string, tenant model.TenantID, login bool) string {
		r := h.do("POST", "/v1/users", admin, map[string]any{"email": email, "password": pass, "tenant": tenant.String(), "role": role}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create user %s = %d %s", email, r.code, r.raw)
		}
		if !login {
			return ""
		}
		lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": pass}, nil)
		if lr.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", email, lr.code, lr.raw)
		}
		return lr.body["token"].(string)
	}
	boss := mk("boss@acme-activity.com", "bosspass1234", auth.RoleAdmin, tenantA, true)
	mk("idle@acme-activity.com", "idlepass1234", auth.RoleViewer, tenantA, false)
	mk("chief@globex-activity.com", "chiefpass1234", auth.RoleOwner, tenantB, true)

	r := h.do("GET", "/v1/members", boss, nil, tenantHdr(tenantA))
	if r.code != http.StatusOK {
		t.Fatalf("roster = %d %s", r.code, r.raw)
	}
	byEmail := map[string]map[string]any{}
	for _, it := range r.body["items"].([]any) {
		m := it.(map[string]any)
		byEmail[m["email"].(string)] = m
	}
	if len(byEmail) != 2 {
		t.Fatalf("roster = %d members, want 2: %s", len(byEmail), r.raw)
	}
	bossRow := byEmail["boss@acme-activity.com"]
	if n, _ := bossRow["active_sessions"].(float64); n != 1 {
		t.Errorf("boss active_sessions = %v, want 1: %s", bossRow["active_sessions"], r.raw)
	}
	at, _ := bossRow["last_active_at"].(string)
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil || time.Since(parsed) > time.Minute {
		t.Errorf("boss last_active_at = %q (%v), want a time just now", at, err)
	}
	idle := byEmail["idle@acme-activity.com"]
	if n, ok := idle["active_sessions"].(float64); !ok || n != 0 {
		t.Errorf("idle active_sessions = %v, want 0 present: %s", idle["active_sessions"], r.raw)
	}
	if _, has := idle["last_active_at"]; has {
		t.Errorf("idle has a last_active_at, never signed in: %s", r.raw)
	}

	// The paginated read (which adds the enrollment flag) carries them too.
	p := h.do("GET", "/v1/members?include_second_factors=true&limit=10", boss, nil, tenantHdr(tenantA))
	if p.code != http.StatusOK {
		t.Fatalf("paged roster = %d %s", p.code, p.raw)
	}
	for _, it := range p.body["items"].([]any) {
		if _, ok := it.(map[string]any)["active_sessions"]; !ok {
			t.Fatalf("paged member lacks active_sessions: %s", p.raw)
		}
	}
}

// A membership the deployment's administrator grants into an organization (directly or
// by onboarding), changes or removes is on that organization's own ledger as well as the system chain: its
// administrator reads who was added, by whom, and the stored event names the role.
// Another organization's ledger gains nothing, both chains still verify, and the
// posture's checked count covers the new events.
func TestADeploymentMembershipActIsOnTheOrganizationsLedger(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			source := harnessStoreSource{open: defaultHarnessStore}
			if backend == "postgres" {
				source = harnessStoreSource{borrowed: openFirstBootPostgres(t, true)}
			}
			h := newHarnessOptsFromStoreSource(t, source, nil)
			admin := h.adminLogin()
			acme := h.createOrg(admin, "ledger-acme")
			globex := h.createOrg(admin, "ledger-globex")
			root, err := h.authr.Authenticate(ctx, admin)
			if err != nil {
				t.Fatal(err)
			}
			rootActor, err := root.AttributableActor()
			if err != nil {
				t.Fatal(err)
			}
			_, acmeAdmin := h.authzMember(admin, "admin@ledger-acme.test", "acmeadmin123", auth.RoleAdmin, acme)
			_, globexAdmin := h.authzMember(admin, "admin@ledger-globex.test", "globexadmin1", auth.RoleAdmin, globex)

			chain := func(tenant model.TenantID) []model.AuditEvent {
				t.Helper()
				var out []model.AuditEvent
				// The canonical walk carries each event's stored metadata, which the
				// plain walk leaves for its callers to re-parse.
				if err := h.st.View(ctx, tenant, func(sc store.Scope) error {
					walker, ok := sc.Audit().(store.CanonicalWalker)
					if !ok {
						return errors.New("audit lacks canonical metadata")
					}
					return walker.WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, _ []byte) error {
						if meta != "" {
							if err := json.Unmarshal([]byte(meta), &e.Meta); err != nil {
								return err
							}
						}
						out = append(out, e)
						return nil
					})
				}); err != nil {
					t.Fatal(err)
				}
				return out
			}
			// The organization's administrator reads its ledger through the route; the
			// posture and the verification read the same chain.
			readOwn := func(token string, tenant model.TenantID) []map[string]any {
				t.Helper()
				r := h.do("GET", "/v1/audit?limit=1000", token, nil, tenantHdr(tenant))
				if r.code != http.StatusOK {
					t.Fatalf("ledger read = %d %s", r.code, r.raw)
				}
				var items []map[string]any
				for _, it := range r.body["items"].([]any) {
					items = append(items, it.(map[string]any))
				}
				events := chain(tenant)
				posture := h.do("GET", "/v1/security/posture", token, nil, tenantHdr(tenant))
				audit, _ := posture.body["audit"].(map[string]any)
				if posture.code != http.StatusOK || audit["chain_ok"] != true || audit["checked"] != float64(len(events)) {
					t.Fatalf("posture = %d %s, want chain_ok and checked=%d", posture.code, posture.raw, len(events))
				}
				verify := h.do("GET", "/v1/audit/verify", token, nil, tenantHdr(tenant))
				vchain, _ := verify.body["chain"].(map[string]any)
				if verify.code != http.StatusOK || verify.body["ok"] != true || vchain["ok"] != true || vchain["checked"] != float64(len(events)) {
					t.Fatalf("verify = %d %s, want a structurally sound chain of %d", verify.code, verify.raw, len(events))
				}
				return items
			}
			acts := func(items []map[string]any, user string) []string {
				var out []string
				for _, it := range items {
					if it["target_id"] == user {
						out = append(out, it["action"].(string)+" by "+it["actor"].(string))
					}
				}
				return out
			}
			storedRole := func(tenant model.TenantID, action, user string) any {
				t.Helper()
				var seen []string
				for _, e := range chain(tenant) {
					if e.Action == action && e.TargetID.String() == user {
						if role := e.Meta["role"]; role != nil {
							return role
						}
						seen = append(seen, fmt.Sprintf("seq %d meta %v", e.Seq, e.Meta))
					}
				}
				t.Fatalf("no stored %s for %s with a role (matching events: %v)", action, user, seen)
				return nil
			}

			globexBefore := len(chain(globex))
			created := h.do("POST", "/v1/users", admin, map[string]any{
				"email": "new@ledger-acme.test", "password": "newmemberpass1", "tenant": acme.String(), "role": auth.RoleViewer,
			}, nil)
			if created.code != http.StatusCreated {
				t.Fatalf("create = %d %s", created.code, created.raw)
			}
			person := created.body["id"].(string)
			membership, _ := created.body["membership"].(map[string]any)
			membershipID, _ := membership["id"].(string)
			if got := acts(readOwn(acmeAdmin, acme), person); !reflect.DeepEqual(got, []string{"membership.grant by " + rootActor}) {
				t.Fatalf("after the grant the organization's ledger shows %v", got)
			}
			if role := storedRole(acme, "membership.grant", person); role != auth.RoleViewer {
				t.Fatalf("stored grant role = %v, want %s", role, auth.RoleViewer)
			}

			changed := h.do("POST", "/v1/memberships", admin, map[string]any{"user_id": person, "tenant": acme.String(), "role": auth.RoleEditor}, nil)
			if changed.code != http.StatusCreated {
				t.Fatalf("role change = %d %s", changed.code, changed.raw)
			}
			want := []string{"membership.grant by " + rootActor, "membership.role_change by " + rootActor}
			if got := acts(readOwn(acmeAdmin, acme), person); !reflect.DeepEqual(got, want) {
				t.Fatalf("after the role change the organization's ledger shows %v, want %v", got, want)
			}
			if role := storedRole(acme, "membership.role_change", person); role != auth.RoleEditor {
				t.Fatalf("stored role change = %v, want %s", role, auth.RoleEditor)
			}

			removed := h.do("DELETE", "/v1/members/"+person, admin, nil, tenantHdr(acme))
			if removed.code < 200 || removed.code > 299 {
				t.Fatalf("remove = %d %s", removed.code, removed.raw)
			}
			want = append(want, "scim.user.deprovision by "+rootActor)
			if got := acts(readOwn(acmeAdmin, acme), person); !reflect.DeepEqual(got, want) {
				t.Fatalf("after the removal the organization's ledger shows %v, want %v", got, want)
			}

			// Onboarding grants a membership too: the organization reads it on its own ledger.
			h.elevate(admin)
			onboarded := h.do("POST", "/v1/onboard", admin, map[string]any{
				"email": "onboarded@ledger-acme.test", "password": "onboardedpass1", "mode": "password", "role": auth.RoleViewer,
			}, tenantHdr(acme))
			if onboarded.code != http.StatusCreated {
				t.Fatalf("onboard = %d %s", onboarded.code, onboarded.raw)
			}
			newcomer := onboarded.body["user"].(map[string]any)["id"].(string)
			if got := acts(readOwn(acmeAdmin, acme), newcomer); !reflect.DeepEqual(got, []string{"membership.grant by " + rootActor}) {
				t.Fatalf("after onboarding the organization's ledger shows %v", got)
			}
			if role := storedRole(acme, "membership.grant", newcomer); role != auth.RoleViewer {
				t.Fatalf("stored onboarding grant role = %v, want %s", role, auth.RoleViewer)
			}

			// A person the organization's identity provider signs in for the first time joins
			// it (SSO just-in-time): the organization reads that join on its own ledger too, and
			// the person's own sign-in after it.
			if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
				_, e := as.FederationConfigs().Create(ctx, model.FederationConfig{
					TargetTenantID: acme, Alias: "default", Protocol: auth.ProtocolOIDC, Status: model.StatusActive,
					OIDCIssuer: "https://idp.ledger-acme.test", OIDCClientSecretSealed: "sealed", ClaimedDomains: []string{"ledger-acme.test"},
				})
				return e
			}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.authr.CompleteSSO(ctx, auth.FederatedIdentity{Email: "joined@ledger-acme.test", Subject: "sub-joined"}, "10.0.0.9", acme, false); err != nil {
				t.Fatalf("first SSO sign-in: %v", err)
			}
			var joinedID string
			if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
				users, _, e := as.Users().List(ctx, model.Query{Filters: []model.Filter{{Column: "email", Op: model.OpEq, Value: "joined@ledger-acme.test"}}, Limit: 1})
				if e == nil && len(users) == 1 {
					joinedID = users[0].ID.String()
				}
				return e
			}); err != nil || joinedID == "" {
				t.Fatalf("the SSO join left no account: %v", err)
			}
			if got := acts(readOwn(acmeAdmin, acme), joinedID); !reflect.DeepEqual(got, []string{"sso.user.join by system", "sso.login by user:" + joinedID}) {
				t.Fatalf("after the SSO join the organization's ledger shows %v", got)
			}
			if role := storedRole(acme, "sso.user.join", joinedID); role != auth.RoleViewer {
				t.Fatalf("stored SSO join role = %v, want %s", role, auth.RoleViewer)
			}

			// Nothing of acme reaches globex: its chain only grew by its own reads, and
			// its administrator cannot read acme's ledger.
			for _, e := range chain(globex)[globexBefore:] {
				if e.TargetID.String() == person || e.TargetID.String() == newcomer || e.TargetID.String() == joinedID || !strings.HasPrefix(e.Action, "audit.") {
					t.Fatalf("globex's ledger gained %s on %s", e.Action, e.TargetID)
				}
			}
			if got := acts(readOwn(globexAdmin, globex), person); len(got) != 0 {
				t.Fatalf("another organization's ledger shows %v", got)
			}
			if r := h.do("GET", "/v1/audit?limit=1000", globexAdmin, nil, tenantHdr(acme)); r.code == http.StatusOK || strings.Contains(r.raw, person) {
				t.Fatalf("another organization's administrator read acme's ledger: %d %s", r.code, r.raw)
			}
			// The deployment's own record stays where it was.
			system := h.do("GET", "/v1/audit/system?limit=1000", admin, nil, nil)
			if system.code != http.StatusOK {
				t.Fatalf("system ledger = %d %s", system.code, system.raw)
			}
			wantSystem := []string{"membership.grant by " + rootActor, "membership.role_change by " + rootActor}
			if got := acts(itemsOf(system), membershipID); !reflect.DeepEqual(got, wantSystem) {
				t.Fatalf("system ledger for membership %s = %v, want %v", membershipID, got, wantSystem)
			}
			if got := acts(itemsOf(system), person); !slices.Contains(got, "membership.offboard by "+rootActor) {
				t.Fatalf("system ledger for %s = %v, want its membership.offboard", person, got)
			}
		})
	}
}

func itemsOf(r resp) []map[string]any {
	var items []map[string]any
	list, _ := r.body["items"].([]any)
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			items = append(items, m)
		}
	}
	return items
}

// The organization's ledger list shows the role of a membership act, from the signed
// event's metadata, and nothing else of any event's metadata: a removal's cause and what
// the organization replaces, or an actor's local provenance, are never returned.
func TestTheLedgerListShowsOnlyTheRoleOfAMembershipAct(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	acme := h.createOrg(admin, "role-acme")
	_, acmeAdmin := h.authzMember(admin, "admin@role-acme.test", "acmeadmin123", auth.RoleAdmin, acme)
	created := h.do("POST", "/v1/users", admin, map[string]any{
		"email": "new@role-acme.test", "password": "newmemberpass1", "tenant": acme.String(), "role": auth.RoleViewer,
	}, nil)
	if created.code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.code, created.raw)
	}
	person := created.body["id"].(string)
	if r := h.do("POST", "/v1/memberships", admin, map[string]any{"user_id": person, "tenant": acme.String(), "role": auth.RoleEditor}, nil); r.code != http.StatusCreated {
		t.Fatalf("role change = %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/members/"+person, admin, nil, tenantHdr(acme)); r.code < 200 || r.code > 299 {
		t.Fatalf("remove = %d %s", r.code, r.raw)
	}
	list := h.do("GET", "/v1/audit?limit=1000", acmeAdmin, nil, tenantHdr(acme))
	if list.code != http.StatusOK {
		t.Fatalf("ledger read = %d %s", list.code, list.raw)
	}
	roles := map[string]any{}
	for _, it := range itemsOf(list) {
		md, has := it["metadata"]
		action := it["action"].(string)
		if strings.HasPrefix(action, "membership.") {
			if it["target_id"] == person {
				roles[action] = md
			} else if m, _ := md.(map[string]any); has && (len(m) != 1 || m["role"] == nil) {
				t.Errorf("%s returned metadata %v; a membership act shows its role only", action, md)
			}
			continue
		}
		if has {
			t.Errorf("%s returned metadata %v; only a membership act's role is shown", action, md)
		}
	}
	want := map[string]any{
		"membership.grant":       map[string]any{"role": auth.RoleViewer},
		"membership.role_change": map[string]any{"role": auth.RoleEditor},
	}
	if !reflect.DeepEqual(roles, want) {
		t.Fatalf("membership acts on the organization's ledger = %v, want %v", roles, want)
	}
	// The removal's own stored metadata (its cause) exists and is not returned.
	var removal model.AuditEvent
	if err := h.st.View(context.Background(), acme, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("audit lacks canonical metadata")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action == "scim.user.deprovision" && e.TargetID.String() == person && meta != "" {
				if err := json.Unmarshal([]byte(meta), &e.Meta); err != nil {
					return err
				}
				removal = e
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if removal.Meta["cause"] == nil {
		t.Fatalf("fixture: the removal stored no cause: %+v", removal.Meta)
	}
	for _, it := range itemsOf(list) {
		if it["action"] == "scim.user.deprovision" && it["metadata"] != nil {
			t.Fatalf("the removal returned its metadata: %v", it["metadata"])
		}
	}
	// The deployment's own list follows the same allow-list.
	system := h.do("GET", "/v1/audit/system?limit=1000", admin, nil, nil)
	for _, it := range itemsOf(system) {
		if md, has := it["metadata"]; has {
			if _, membership := map[string]bool{"membership.grant": true, "membership.role_change": true, "membership.update": true, "membership.readmit": true}[it["action"].(string)]; !membership {
				t.Errorf("system %s returned metadata %v", it["action"], md)
			}
		}
	}
}

func TestPendingLocalInviteIsNotSSOOnly(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "invite-roster")
	h.elevate(admin)

	inv := h.do("POST", "/v1/onboard", admin, map[string]any{
		"email":    "pending@invite-roster.example",
		"role":     auth.RoleEditor,
		"mode":     "invite",
		"delivery": "link",
	}, tenantHdr(tenant))
	if inv.code != http.StatusCreated {
		t.Fatalf("onboard invite = %d %s, want 201", inv.code, inv.raw)
	}

	if err := h.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
		u, err := as.Users().Create(t.Context(), model.User{
			Email:      "sso@invite-roster.example",
			Status:     model.StatusActive,
			ExternalID: "idp-sub-1",
			SsoSubject: "https://idp.example\x1fidp-sub-1",
		})
		if err != nil {
			return err
		}
		_, err = as.Memberships().Create(t.Context(), model.Membership{
			UserID:         u.ID,
			TargetTenantID: tenant,
			Role:           auth.RoleEditor,
		})
		return err
	}); err != nil {
		t.Fatalf("seed sso user: %v", err)
	}

	roster := h.do("GET", "/v1/members", admin, nil, tenantHdr(tenant))
	if roster.code != http.StatusOK {
		t.Fatalf("GET /v1/members = %d %s", roster.code, roster.raw)
	}
	byEmail := map[string]map[string]any{}
	for _, raw := range roster.body["items"].([]any) {
		m := raw.(map[string]any)
		byEmail[m["email"].(string)] = m
	}
	pending, ok := byEmail["pending@invite-roster.example"]
	if !ok {
		t.Fatalf("pending invite missing from roster: %s", roster.raw)
	}
	if pending["sso_only"] != false {
		t.Errorf("pending local invite sso_only = %v, want false", pending["sso_only"])
	}
	ssoUser, ok := byEmail["sso@invite-roster.example"]
	if !ok {
		t.Fatalf("sso user missing from roster: %s", roster.raw)
	}
	if ssoUser["sso_only"] != true {
		t.Errorf("federated sso user sso_only = %v, want true", ssoUser["sso_only"])
	}
}
