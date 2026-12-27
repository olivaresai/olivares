// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// fakePersonLimits is the spend-limit store as the apps gateway's admin API answers it: limits
// keyed by scope and period, the most specific governing (a person's own, then a group's,
// then the organization's), the one a person set for themself apart from the one set for them
// (which of the two governs is the store's own test, modules/finops), and a spend so far per
// person and period.
type fakePersonLimits struct {
	mu       sync.Mutex
	limits   map[model.ID]coreadmission.SpendLimit
	spend    map[string]string // "<actor>|<period>"
	asked    []coreadmission.SpendLimitEffectiveOptions
	upserted []coreadmission.SpendLimitSpec
	actors   []string
	// read, when set, is the read of the organization's policies every call of the real store
	// makes, on the context it was called with.
	read func(context.Context) error
}

func (f *fakePersonLimits) reads(ctx context.Context) error {
	if f.read == nil {
		return nil
	}
	return f.read(ctx)
}

func newFakePersonLimits() *fakePersonLimits {
	return &fakePersonLimits{limits: map[model.ID]coreadmission.SpendLimit{}, spend: map[string]string{}}
}

func (f *fakePersonLimits) put(scope coreadmission.SpendLimitScope, period string, amount *string) model.ID {
	id := model.NewID()
	f.limits[id] = coreadmission.SpendLimit{Type: "spend_limit", ID: "spl_" + id.String(), Scope: scope, Amount: amount, Currency: "USD", Period: period,
		CreatedAt: "2026-11-28T10:00:00Z", UpdatedAt: "2026-11-28T10:00:00Z"}
	return id
}

func (f *fakePersonLimits) SpendLimitUpsert(ctx context.Context, _ model.TenantID, in coreadmission.SpendLimitSpec, actor string) (coreadmission.SpendLimit, bool, error) {
	if err := f.reads(ctx); err != nil {
		return coreadmission.SpendLimit{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.Period != "daily" && in.Period != "weekly" && in.Period != "monthly" {
		return coreadmission.SpendLimit{}, false, fmt.Errorf("%w: period must be daily, weekly, or monthly", coreadmission.ErrInvalidSpendLimit)
	}
	f.upserted, f.actors = append(f.upserted, in), append(f.actors, actor)
	for id, l := range f.limits {
		if l.Scope == in.Scope && l.Period == in.Period && l.SelfSet == in.SelfSet {
			l.Amount = in.Amount
			f.limits[id] = l
			return l, false, nil
		}
	}
	id := f.put(in.Scope, in.Period, in.Amount)
	l := f.limits[id]
	l.SelfSet = in.SelfSet
	f.limits[id] = l
	return l, true, nil
}

func (f *fakePersonLimits) SpendLimitGet(ctx context.Context, _ model.TenantID, id model.ID) (coreadmission.SpendLimit, error) {
	if err := f.reads(ctx); err != nil {
		return coreadmission.SpendLimit{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.limits[id]; ok {
		return l, nil
	}
	return coreadmission.SpendLimit{}, store.ErrNotFound
}

func (f *fakePersonLimits) SpendLimitDelete(ctx context.Context, _ model.TenantID, id model.ID, actor string) error {
	if err := f.reads(ctx); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.limits[id]; !ok {
		return store.ErrNotFound
	}
	delete(f.limits, id)
	f.actors = append(f.actors, actor)
	return nil
}

func (f *fakePersonLimits) SpendLimitEffective(ctx context.Context, _ model.TenantID, opts coreadmission.SpendLimitEffectiveOptions) (coreadmission.SpendLimitEffectiveResult, error) {
	if err := f.reads(ctx); err != nil {
		return coreadmission.SpendLimitEffectiveResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, opts)
	periods, err := coreadmission.ValidateEffectiveOptions(opts)
	if err != nil {
		return coreadmission.SpendLimitEffectiveResult{}, err
	}
	actors := opts.UserIDs
	if len(actors) == 0 {
		for _, l := range f.limits {
			if l.Scope.Type == "user" && !slices.Contains(actors, l.Scope.UserID) {
				actors = append(actors, l.Scope.UserID)
			}
		}
		slices.Sort(actors)
	}
	var out coreadmission.SpendLimitEffectiveResult
	for _, actor := range actors {
		for _, period := range periods {
			row := coreadmission.SpendLimitEffectiveRow{Scope: coreadmission.SpendLimitScope{Type: "user", UserID: actor}, Currency: "USD", Period: period, PeriodToDateSpend: "0"}
			if s, ok := f.spend[actor+"|"+period]; ok {
				row.PeriodToDateSpend = s
			}
			var org *coreadmission.SpendLimit
			for _, l := range f.limits {
				if l.Period != period {
					continue
				}
				if l.Scope.Type == "user" && l.Scope.UserID == actor && l.SelfSet {
					row.SelfSet = &l
					continue
				}
				if l.Scope.Type == "user" && l.Scope.UserID == actor {
					row.Amount, row.SpendLimitID, row.Source = l.Amount, &l.ID, &coreadmission.SpendLimitSource{Type: "user"}
					org = nil
					continue
				}
				if l.Scope.Type == "organization" {
					org = &l
				}
			}
			if org != nil && row.Source == nil {
				row.Amount, row.SpendLimitID, row.Source = org.Amount, &org.ID, &coreadmission.SpendLimitSource{Type: "organization"}
			}
			if row.SelfSet != nil && row.Source == nil {
				row.Amount, row.SpendLimitID, row.Source = row.SelfSet.Amount, &row.SelfSet.ID, &coreadmission.SpendLimitSource{Type: "user"}
			}
			out.Data = append(out.Data, row)
		}
	}
	return out, nil
}

func cents(v string) *string { return &v }

// personLimitHarness is Marta, an administrator, and Ivan, an editor, in one organization, on
// a sessions module whose limits are the fake store's.
func personLimitHarness(t *testing.T) (m *Module, h *harness, tenant model.TenantID, limits *fakePersonLimits, martaID, marta, ivanID, ivan string) {
	t.Helper()
	m = New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	limits = newFakePersonLimits()
	m.rt.PersonLimits = limits
	h = newHarness(t, m, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	root := h.adminLogin()
	tenant = h.createOrg(root, "acme")
	person := func(email, role string) (id, token string) {
		t.Helper()
		r := h.doJSON("POST", "/v1/users", root, map[string]any{"email": email, "password": "limits-person-pass1", "tenant": tenant.String(), "role": role}, nil)
		id, _ = r.body["id"].(string)
		if r.code != http.StatusCreated || id == "" {
			t.Fatalf("user %s = %d %s", email, r.code, r.raw)
		}
		r = h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "limits-person-pass1"}, nil)
		token, _ = r.body["token"].(string)
		if r.code != http.StatusOK || token == "" {
			t.Fatalf("login %s = %d %s", email, r.code, r.raw)
		}
		return id, token
	}
	martaID, marta = person("limits-marta@test.io", auth.RoleAdmin)
	ivanID, ivan = person("limits-ivan@test.io", auth.RoleEditor)
	return m, h, tenant, limits, martaID, marta, ivanID, ivan
}

func limitItems(t *testing.T, r resp) []map[string]any {
	t.Helper()
	if r.code != http.StatusOK {
		t.Fatalf("GET /usage/limits = %d %s", r.code, r.raw)
	}
	raw, _ := r.body["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		out = append(out, it.(map[string]any))
	}
	return out
}

func wantEditionRefusal(t *testing.T, r resp, edition, capability string) {
	t.Helper()
	e, _ := r.body["error"].(map[string]any)
	msg, _ := e["message"].(string)
	if r.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != edition || e["capability"] != capability {
		t.Fatalf("= %d %s; want 403 edition_required naming %s and %s", r.code, r.raw, edition, capability)
	}
	if want := "Olivares AI " + strings.ToUpper(edition[:1]) + edition[1:]; !strings.Contains(msg, want) {
		t.Fatalf("message %q does not name %s", msg, want)
	}
}

// A person reads their own limits, with what they spent; another person's are the
// administrator's read, and their spend so far is their cost, Business's.
func TestPersonLimits_OwnForEveryoneOthersForTheAdministratorAndTheirSpendAtBusiness(t *testing.T) {
	m, h, tenant, limits, martaID, marta, ivanID, ivan := personLimitHarness(t)
	limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + ivanID}, "monthly", cents("5000"))
	limits.put(coreadmission.SpendLimitScope{Type: "organization"}, "monthly", cents("20000"))
	limits.spend["user:"+ivanID+"|monthly"] = "1234"
	limits.spend["user:"+martaID+"|monthly"] = "99"
	hdr := tenantHdr(tenant)

	// Ivan, no user_id: his own, his own limit governing, and his spend.
	own := limitItems(t, h.do("GET", "/v1/m/sessions/usage/limits?period=monthly", ivan, hdr))
	if len(own) != 1 || own[0]["user_id"] != ivanID || own[0]["amount"] != "5000" || own[0]["source"] != "user" || own[0]["period_to_date_spend"] != "1234" {
		t.Fatalf("Ivan's own limits = %v; want his monthly 5000 of his own, 1234 spent", own)
	}
	if got := limits.asked[len(limits.asked)-1].UserIDs; !slices.Equal(got, []string{"user:" + ivanID}) {
		t.Fatalf("the store was asked for %v; want Ivan alone", got)
	}
	// Ivan may not read Marta's.
	if r := h.do("GET", "/v1/m/sessions/usage/limits?user_id="+martaID, ivan, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Ivan reads Marta's limits = %d %s; want 403", r.code, r.raw)
	}
	// Marta at Engineer: Ivan's limit, and no spend of his; her own spend stays hers.
	rows := limitItems(t, h.do("GET", "/v1/m/sessions/usage/limits?period=monthly&user_id="+ivanID+"&user_id="+martaID, marta, hdr))
	if len(rows) != 2 {
		t.Fatalf("Marta reads Ivan and herself = %v; want two rows", rows)
	}
	for _, row := range rows {
		switch row["user_id"] {
		case ivanID:
			if row["amount"] != "5000" || row["source"] != "user" || row["period_to_date_spend"] != nil {
				t.Errorf("Ivan's row for an Engineer administrator = %v; want his limit and no spend (his cost is Business's)", row)
			}
		case martaID:
			if row["amount"] != "20000" || row["source"] != "organization" || row["period_to_date_spend"] != "99" {
				t.Errorf("Marta's own row = %v; want the organization's 20000 and her 99 spent", row)
			}
		default:
			t.Errorf("unexpected row %v", row)
		}
	}
	// At Business, the cost of others is the administrator's too.
	m.rt.CostOfOthers = func() error { return nil }
	rows = limitItems(t, h.do("GET", "/v1/m/sessions/usage/limits?period=monthly&user_id="+ivanID, marta, hdr))
	if len(rows) != 1 || rows[0]["period_to_date_spend"] != "1234" {
		t.Fatalf("Ivan's row for a Business administrator = %v; want 1234 spent", rows)
	}
	// An administrator who names nobody reads every person the store knows.
	everyone := limitItems(t, h.do("GET", "/v1/m/sessions/usage/limits?period=monthly", marta, hdr))
	if len(everyone) != 1 || everyone[0]["user_id"] != ivanID {
		t.Fatalf("Marta, nobody named = %v; want Ivan, the one person with a limit of his own", everyone)
	}
	// A value that is not a person's id, and a period the store does not know, are refused.
	if r := h.do("GET", "/v1/m/sessions/usage/limits?user_id=user:"+ivanID, marta, hdr); r.code != http.StatusBadRequest {
		t.Errorf("user_id as an actor ref = %d %s; want 400", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/usage/limits?period=yearly", marta, hdr); r.code != http.StatusBadRequest {
		t.Errorf("period=yearly = %d %s; want 400", r.code, r.raw)
	}
}

// An administrator sets their own limit at Engineer and another person's at Business, refused
// by the edition with its name.
func TestPersonLimits_SetOwnAtEngineerAndAnothersAtBusiness(t *testing.T) {
	m, h, tenant, limits, martaID, marta, ivanID, _ := personLimitHarness(t)
	hdr := tenantHdr(tenant)
	set := func(token, person, period string, amount any) resp {
		return h.doJSON("PUT", "/v1/m/sessions/usage/limits", token, map[string]any{"user_id": person, "period": period, "amount": amount}, hdr)
	}
	// Marta sets her own.
	r := set(marta, martaID, "weekly", "2500")
	if r.code != http.StatusOK || r.body["user_id"] != martaID || r.body["period"] != "weekly" || r.body["amount"] != "2500" || !strings.HasPrefix(r.body["id"].(string), "spl_") {
		t.Fatalf("Marta sets her own weekly limit = %d %s", r.code, r.raw)
	}
	if got := limits.upserted[0]; got.Scope.Type != "user" || got.Scope.UserID != "user:"+martaID || got.SelfSet {
		t.Fatalf("the store was given %+v; want Marta as a person, set by an administrator", got)
	}
	if limits.actors[0] != "user:"+martaID {
		t.Fatalf("the change was recorded as %q; want Marta", limits.actors[0])
	}
	// Ivan's: no seam (Community) and a seam that refuses (Engineer) both name Business.
	wantEditionRefusal(t, set(marta, ivanID, "monthly", "5000"), license.EditionBusiness, "spend-limits-for-others")
	m.rt.SpendLimitsForOthers = func() error {
		return api.NewEditionRequired(license.EditionBusiness, "spend-limits-for-others", "A spend limit for other people")
	}
	wantEditionRefusal(t, set(marta, ivanID, "monthly", "5000"), license.EditionBusiness, "spend-limits-for-others")
	if len(limits.upserted) != 1 {
		t.Fatalf("a refused limit reached the store: %v", limits.upserted)
	}
	// Business: set, then replaced, and null is no cap.
	m.rt.SpendLimitsForOthers = func() error { return nil }
	if r := set(marta, ivanID, "monthly", "5000"); r.code != http.StatusOK || r.body["amount"] != "5000" {
		t.Fatalf("Marta sets Ivan's limit at Business = %d %s", r.code, r.raw)
	}
	if r := set(marta, ivanID, "monthly", nil); r.code != http.StatusOK || r.body["amount"] != nil {
		t.Fatalf("Marta lifts Ivan's cap = %d %s", r.code, r.raw)
	}
	// What is not a limit is refused before the store.
	for name, body := range map[string]map[string]any{
		"no amount":      {"user_id": ivanID, "period": "monthly"},
		"number amount":  {"user_id": ivanID, "period": "monthly", "amount": 5000},
		"actor ref":      {"user_id": "user:" + ivanID, "period": "monthly", "amount": "1"},
		"unknown field":  {"user_id": ivanID, "period": "monthly", "amount": "1", "scope": "organization"},
		"unknown period": {"user_id": ivanID, "period": "yearly", "amount": "1"},
	} {
		if r := h.doJSON("PUT", "/v1/m/sessions/usage/limits", marta, body, hdr); r.code != http.StatusBadRequest {
			t.Errorf("%s = %d %s; want 400", name, r.code, r.raw)
		}
	}
}

// Everyone sets, changes and removes the limit of their own at Engineer, whatever their role,
// and no other: it is kept apart from the one an administrator set for them, which they can
// neither change nor remove. Before it, only an administrator could (every other role 403).
func TestPersonLimits_EveryoneManagesTheirOwnAndNoOther(t *testing.T) {
	m, h, tenant, limits, martaID, marta, ivanID, ivan := personLimitHarness(t)
	m.rt.SpendLimitsForOthers = func() error { return nil } // Business: the edition refuses nothing here
	hdr := tenantHdr(tenant)
	r := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	root, _ := r.body["token"].(string)
	person := func(email, role string) (id, token string) {
		t.Helper()
		r := h.doJSON("POST", "/v1/users", root, map[string]any{"email": email, "password": "limits-person-pass1", "tenant": tenant.String(), "role": role}, nil)
		if id, _ = r.body["id"].(string); r.code != http.StatusCreated || id == "" {
			t.Fatalf("user %s = %d %s", email, r.code, r.raw)
		}
		r = h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "limits-person-pass1"}, nil)
		if token, _ = r.body["token"].(string); r.code != http.StatusOK || token == "" {
			t.Fatalf("login %s = %d %s", email, r.code, r.raw)
		}
		return id, token
	}
	memberID, member := person("limits-olga@test.io", auth.RoleMember)
	viewerID, viewer := person("limits-vera@test.io", auth.RoleViewer)
	set := func(token, person string, amount any) resp {
		return h.doJSON("PUT", "/v1/m/sessions/usage/limits", token, map[string]any{"user_id": person, "period": "monthly", "amount": amount}, hdr)
	}
	mine := func(token string) map[string]any {
		t.Helper()
		rows := limitItems(t, h.do("GET", "/v1/m/sessions/usage/limits?period=monthly", token, hdr))
		if len(rows) != 1 {
			t.Fatalf("own limits = %v; want one row", rows)
		}
		return rows[0]
	}
	for _, p := range []struct{ name, id, token string }{{"Ivan, an editor", ivanID, ivan}, {"Olga, a member", memberID, member}, {"Vera, a viewer", viewerID, viewer}} {
		r := set(p.token, p.id, "5000")
		id, _ := r.body["id"].(string)
		if r.code != http.StatusOK || r.body["user_id"] != p.id || r.body["amount"] != "5000" || !strings.HasPrefix(id, "spl_") {
			t.Fatalf("%s, sets their own limit = %d %s", p.name, r.code, r.raw)
		}
		if got := limits.upserted[len(limits.upserted)-1]; !got.SelfSet || got.Scope.UserID != "user:"+p.id || limits.actors[len(limits.actors)-1] != "user:"+p.id {
			t.Fatalf("%s: the store was given %+v; want their own, set by themself", p.name, got)
		}
		if r = set(p.token, p.id, "2500"); r.code != http.StatusOK || r.body["id"] != id || r.body["amount"] != "2500" {
			t.Fatalf("%s, changes it = %d %s; want the same limit at 2500", p.name, r.code, r.raw)
		}
		if row := mine(p.token); row["amount"] != "2500" || row["source"] != "user" || row["self_limit"].(map[string]any)["id"] != id {
			t.Fatalf("%s, reads it = %v", p.name, row)
		}
		// Nobody else's, in any edition: the role refuses before the edition is asked.
		if r = set(p.token, martaID, "1"); r.code != http.StatusForbidden || strings.Contains(r.raw, "edition_required") {
			t.Fatalf("%s, sets Marta's limit = %d %s; want 403 forbidden", p.name, r.code, r.raw)
		}
	}

	// An administrator's limit for Ivan stands beside his own: he changes his, never theirs.
	r = set(marta, ivanID, "1000")
	set1000, _ := r.body["id"].(string)
	if r.code != http.StatusOK || limits.upserted[len(limits.upserted)-1].SelfSet {
		t.Fatalf("Marta sets Ivan's limit = %d %s", r.code, r.raw)
	}
	own, _ := mine(ivan)["self_limit"].(map[string]any)
	if own == nil || own["amount"] != "2500" || own["id"] == set1000 {
		t.Fatalf("Ivan's own limit beside Marta's = %v; want his 2500", own)
	}
	if r = set(ivan, ivanID, nil); r.code != http.StatusOK || r.body["id"] != own["id"] {
		t.Fatalf("Ivan lifts his own = %d %s; want his own limit changed, not Marta's", r.code, r.raw)
	}
	if row := mine(ivan); row["amount"] != "1000" || row["spend_limit_id"] != set1000 {
		t.Fatalf("Ivan's limit after lifting his own = %v; want Marta's 1000", row)
	}
	del := func(token, id string) resp { return h.do("DELETE", "/v1/m/sessions/usage/limits/"+id, token, hdr) }
	if r = del(ivan, set1000); r.code != http.StatusForbidden || !strings.Contains(r.raw, "administrator set this limit") {
		t.Fatalf("Ivan removes Marta's limit for him = %d %s; want 403", r.code, r.raw)
	}
	if r = del(member, own["id"].(string)); r.code != http.StatusNotFound {
		t.Fatalf("Olga removes Ivan's limit = %d %s; want 404", r.code, r.raw)
	}
	if r = del(ivan, own["id"].(string)); r.code != http.StatusOK || r.body["user_id"] != ivanID {
		t.Fatalf("Ivan removes his own = %d %s", r.code, r.raw)
	}
	if row := mine(ivan); row["self_limit"] != nil || row["amount"] != "1000" {
		t.Fatalf("Ivan's limits after = %v; want Marta's alone", row)
	}
	// An administrator removes the one a person set for themself, as any other.
	if r = del(marta, mine(viewer)["self_limit"].(map[string]any)["id"].(string)); r.code != http.StatusOK || r.body["user_id"] != viewerID {
		t.Fatalf("Marta removes Vera's own limit = %d %s", r.code, r.raw)
	}
}

// personOfSales is a person placed in the department Sales, which it creates, with role there.
func personOfSales(t *testing.T, m *Module, h *harness, tenant model.TenantID, email, role string) (id, token string) {
	t.Helper()
	var sales model.ID
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: "Sales", Slug: "sales", Status: model.StatusActive})
		sales = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	root, _ := r.body["token"].(string)
	r = h.doJSON("POST", "/v1/users", root, map[string]any{"email": email, "password": "limits-person-pass1",
		"tenant": tenant.String(), "role": role, "workspace_id": sales.String()}, nil)
	id, _ = r.body["id"].(string)
	if r.code != http.StatusCreated || id == "" {
		t.Fatalf("%s, of Sales = %d %s", email, r.code, r.raw)
	}
	r = h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "limits-person-pass1"}, nil)
	token, _ = r.body["token"].(string)
	return id, token
}

// A person confined to a department reads, sets and removes their own limit as anyone else
// does: the limits are the organization's, which they may not read, so the store is asked with
// the engine's authority. Before it, each of the three failed for every one of them.
func TestPersonLimits_APersonOfADepartmentManagesTheirOwn(t *testing.T) {
	m, h, tenant, limits, martaID, _, _, _ := personLimitHarness(t)
	limits.read = func(ctx context.Context) error {
		return m.Data.View(ctx, tenant, func(sc store.Scope) error {
			_, _, err := sc.Policies().List(ctx, model.Query{Limit: 1})
			return err
		})
	}
	saraID, sara := personOfSales(t, m, h, tenant, "limits-sara@test.io", auth.RoleEditor)
	hdr := tenantHdr(tenant)
	r := h.doJSON("PUT", "/v1/m/sessions/usage/limits", sara, map[string]any{"user_id": saraID, "period": "monthly", "amount": "5000"}, hdr)
	id, _ := r.body["id"].(string)
	if r.code != http.StatusOK || r.body["amount"] != "5000" || !limits.upserted[len(limits.upserted)-1].SelfSet {
		t.Fatalf("Sara sets her own limit = %d %s", r.code, r.raw)
	}
	if rows := limitItems(t, h.do("GET", "/v1/m/sessions/usage/limits?period=monthly", sara, hdr)); len(rows) != 1 || rows[0]["user_id"] != saraID || rows[0]["amount"] != "5000" {
		t.Fatalf("Sara reads her limits = %v; want her own 5000", rows)
	}
	if r = h.do("GET", "/v1/m/sessions/usage/limits?user_id="+martaID, sara, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Sara reads Marta's limits = %d %s; want 403", r.code, r.raw)
	}
	martas := limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + martaID}, "monthly", cents("9000"))
	if r = h.do("DELETE", "/v1/m/sessions/usage/limits/spl_"+martas.String(), sara, hdr); r.code != http.StatusNotFound {
		t.Fatalf("Sara removes Marta's limit = %d %s; want 404", r.code, r.raw)
	}
	if r = h.do("DELETE", "/v1/m/sessions/usage/limits/"+id, sara, hdr); r.code != http.StatusOK || r.body["user_id"] != saraID {
		t.Fatalf("Sara removes her own = %d %s", r.code, r.raw)
	}
}

// The administrator of a department administers no limit of the organization, at Business too:
// another person's is refused them, and the one they set for themself is a person's own. The
// server answers for them inside their department, where they are an administrator, so without a
// question of its own this API gave them the limits of everyone in the organization.
func TestPersonLimits_TheAdministratorOfADepartmentOverseesNoLimit(t *testing.T) {
	m, h, tenant, limits, _, _, ivanID, _ := personLimitHarness(t)
	m.rt.SpendLimitsForOthers = func() error { return nil }
	olgaID, olga := personOfSales(t, m, h, tenant, "limits-olga@test.io", auth.RoleAdmin)
	hdr := tenantHdr(tenant)
	const path = "/v1/m/sessions/usage/limits"
	ivans := limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + ivanID}, "monthly", cents("5000"))

	if r := h.do("GET", path+"?user_id="+ivanID, olga, hdr); r.code != http.StatusForbidden {
		t.Errorf("Olga reads Ivan's limits = %d %s; want 403", r.code, r.raw)
	}
	if rows := limitItems(t, h.do("GET", path+"?period=monthly", olga, hdr)); len(rows) != 1 || rows[0]["user_id"] != olgaID {
		t.Errorf("Olga reads the limits and names nobody = %v; want her own alone", rows)
	}
	if r := h.doJSON("PUT", path, olga, map[string]any{"user_id": ivanID, "period": "monthly", "amount": nil}, hdr); r.code != http.StatusForbidden || strings.Contains(r.raw, "edition_required") {
		t.Errorf("Olga lifts Ivan's limit = %d %s; want 403 for the right", r.code, r.raw)
	}
	if r := h.do("DELETE", path+"/spl_"+ivans.String(), olga, hdr); r.code != http.StatusNotFound {
		t.Errorf("Olga removes Ivan's limit = %d %s; want 404", r.code, r.raw)
	}
	if left, ok := limits.limits[ivans]; !ok || *left.Amount != "5000" || len(limits.actors) != 0 {
		t.Fatalf("after the refusals Ivan's limit is %+v, changed by %v; want it as it was", left, limits.actors)
	}
	if r := h.doJSON("PUT", path, olga, map[string]any{"user_id": olgaID, "period": "monthly", "amount": "7000"}, hdr); r.code != http.StatusOK || !limits.upserted[len(limits.upserted)-1].SelfSet {
		t.Errorf("Olga sets her own limit = %d %s, stored as %+v; want it marked as her own", r.code, r.raw, limits.upserted)
	}
}

// The limit of one's own is changed by the person signed in, and by an API token of theirs only
// when it may write.
func TestPersonLimits_AnAPITokenChangesItsPersonsLimitWhenItMayWrite(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	may := func(p auth.Principal, granted ...auth.Permission) bool {
		return changesOwnLimits(context.Background(), api.ModuleContext{Principal: p, Tenant: tenant,
			Admission: func(_ context.Context, r auth.Request) bool { return slices.Contains(granted, r.Permission) }})
	}
	person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	if !may(person) {
		t.Fatal("the person signed in may not change their own limit")
	}
	token := auth.Principal{Kind: auth.KindToken, UserID: person.UserID}
	if may(token, permRunRead) || !may(token, permRunRead, permRunWrite) {
		t.Fatal("an API token changes its person's limit without the right to write, or cannot with it")
	}
	if may(auth.Principal{Kind: auth.KindToken}, permRunRead, permRunWrite, permRunAdmin) {
		t.Fatal("a token of nobody changes a person's own limit")
	}
}

// An agent changes no limit, not even an administrator's: neither the one of the person it acts
// for nor, in Business, another person's. The credential of a session, the rights its own tools
// act with and an API token bound to an agent are each refused, to set one and to remove one, and
// nothing reaches the store. The same administrator, signed in, does all four. Before it, an
// administrator's agent lifted the limit that holds what it spends.
func TestPersonLimits_AnAdministratorsAgentChangesNoLimit(t *testing.T) {
	m, h, tenant, limits, martaID, marta, ivanID, _ := personLimitHarness(t)
	m.rt.SpendLimitsForOthers = func() error { return nil } // Business: the edition refuses nothing here
	ctx := t.Context()
	authr := auth.NewAuthenticator(h.st, nil)
	launcher, err := authr.Authenticate(ctx, marta)
	if err != nil {
		t.Fatal(err)
	}
	issuer := auth.NewSessionCredentials(authr, func(context.Context, auth.SessionScope) error { return nil })
	bearer, err := issuer.Mint(ctx, launcher, auth.SessionScope{TenantID: tenant, WorkspaceID: model.NewID(), FolderRef: "fixture",
		SessionRef: "osn_" + model.NewID().String(), RunRef: model.NewID().String(), Fence: 1})
	if err != nil {
		t.Fatal(err)
	}
	session, err := issuer.Authenticate(ctx, bearer)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := issuer.AuthenticateLauncher(ctx, bearer)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := auth.NewCredential(auth.PrefixToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Tokens().Create(ctx, model.APIToken{Name: "agent", UserID: model.ID(martaID), Selector: agent.Selector,
			SecretHash: agent.SecretHash, BoundTenantID: tenant, Role: auth.RoleAdmin, AgentRef: "agent-1"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	with := func(token string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+token)
			h.srv.Handler().ServeHTTP(w, r)
		}
	}
	as := func(p auth.Principal) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) { h.srv.ServeSession(w, r, p) }
	}
	send := func(serve func(http.ResponseWriter, *http.Request), method, path, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "10.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		for k, v := range tenantHdr(tenant) {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		serve(w, r)
		return w.Code, w.Body.String()
	}
	const path = "/v1/m/sessions/usage/limits"
	martas := limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + martaID}, "monthly", cents("5000"))
	ivans := limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + ivanID}, "monthly", cents("5000"))
	changes := []struct{ name, method, path, body string }{
		{"lifts Marta's limit", http.MethodPut, path, `{"user_id":"` + martaID + `","period":"monthly","amount":null}`},
		{"lifts Ivan's limit", http.MethodPut, path, `{"user_id":"` + ivanID + `","period":"monthly","amount":null}`},
		{"removes Marta's limit", http.MethodDelete, path + "/spl_" + martas.String(), ""},
		{"removes Ivan's limit", http.MethodDelete, path + "/spl_" + ivans.String(), ""},
	}
	for name, serve := range map[string]func(http.ResponseWriter, *http.Request){
		"Marta's session": as(session), "the tools of Marta's session": as(tools), "the API token of Marta's agent": with(agent.Token),
	} {
		if code, raw := send(serve, http.MethodGet, path+"?period=monthly&user_id="+martaID, ""); code != http.StatusOK || !strings.Contains(raw, `"amount":"5000"`) {
			t.Errorf("%s reads Marta's limit = %d %s; want 200", name, code, raw)
		}
		for _, c := range changes {
			if code, raw := send(serve, c.method, c.path, c.body); code != http.StatusForbidden || !strings.Contains(raw, coreadmission.ErrAgentChangesLimit.Error()) {
				t.Errorf("%s %s = %d %s; want 403 with the reason", name, c.name, code, raw)
			}
		}
	}
	if len(limits.actors) != 0 || len(limits.limits) != 2 || *limits.limits[martas].Amount != "5000" || *limits.limits[ivans].Amount != "5000" {
		t.Fatalf("after the refusals the store holds %+v, changed by %v; want both limits as they were", limits.limits, limits.actors)
	}
	for _, c := range changes {
		if code, raw := send(with(marta), c.method, c.path, c.body); code != http.StatusOK {
			t.Errorf("Marta, signed in, %s = %d %s; want 200", c.name, code, raw)
		}
	}
}

// Removing a person's limit is the administrator's, at Engineer; a group's or the
// organization's limit is not a person's, so this API does not find it.
func TestPersonLimits_TheAdministratorRemovesAPersonsLimit(t *testing.T) {
	_, h, tenant, limits, _, marta, ivanID, ivan := personLimitHarness(t)
	hdr := tenantHdr(tenant)
	ivans := limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + ivanID}, "monthly", cents("5000"))
	org := limits.put(coreadmission.SpendLimitScope{Type: "organization"}, "monthly", cents("20000"))
	if r := h.do("DELETE", "/v1/m/sessions/usage/limits/spl_"+ivans.String(), ivan, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Ivan removes the limit an administrator set for him = %d %s; want 403", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/m/sessions/usage/limits/spl_"+org.String(), marta, hdr); r.code != http.StatusNotFound {
		t.Fatalf("the organization's limit through the person API = %d %s; want 404", r.code, r.raw)
	}
	for _, wire := range []string{"spl_" + model.NewID().String(), ivans.String(), "spl_x"} {
		if r := h.do("DELETE", "/v1/m/sessions/usage/limits/"+wire, marta, hdr); r.code != http.StatusNotFound {
			t.Errorf("DELETE %s = %d %s; want 404", wire, r.code, r.raw)
		}
	}
	r := h.do("DELETE", "/v1/m/sessions/usage/limits/spl_"+ivans.String(), marta, hdr)
	if r.code != http.StatusOK || r.body["user_id"] != ivanID || r.body["amount"] != "5000" {
		t.Fatalf("Marta removes Ivan's limit = %d %s", r.code, r.raw)
	}
	if _, ok := limits.limits[ivans]; ok {
		t.Fatal("Ivan's limit is still stored")
	}
	if _, ok := limits.limits[org]; !ok {
		t.Fatal("the organization's limit went with Ivan's")
	}
}

// A build with no store answers 503 on every verb, and one that stores no limit answers its
// refusal: 501 not_in_edition.
func TestPersonLimits_NoStoreAndAStoreThatHoldsNone(t *testing.T) {
	m, h, tenant, _, martaID, marta, _, _ := personLimitHarness(t)
	hdr := tenantHdr(tenant)
	m.rt.PersonLimits = nil
	for _, r := range []resp{
		h.do("GET", "/v1/m/sessions/usage/limits", marta, hdr),
		h.doJSON("PUT", "/v1/m/sessions/usage/limits", marta, map[string]any{"user_id": martaID, "period": "daily", "amount": "1"}, hdr),
		h.do("DELETE", "/v1/m/sessions/usage/limits/spl_"+model.NewID().String(), marta, hdr),
	} {
		if r.code != http.StatusServiceUnavailable {
			t.Errorf("no store = %d %s; want 503", r.code, r.raw)
		}
	}
	m.rt.PersonLimits = notInEditionLimits{newFakePersonLimits()}
	if r := h.doJSON("PUT", "/v1/m/sessions/usage/limits", marta, map[string]any{"user_id": martaID, "period": "daily", "amount": "1"}, hdr); r.code != http.StatusForbidden {
		t.Errorf("a store that holds none = %d %s; want 403", r.code, r.raw)
	}
}

type notInEditionLimits struct{ *fakePersonLimits }

func (notInEditionLimits) SpendLimitUpsert(context.Context, model.TenantID, coreadmission.SpendLimitSpec, string) (coreadmission.SpendLimit, bool, error) {
	return coreadmission.SpendLimit{}, false, coreadmission.ErrNotInEdition
}

// Creating or updating a person's limit is Olivares AI Engineer (key usage), while
// reading (GET/HEAD) and removing (DELETE) stored limits stay open below Engineer so a
// lapsed license never strands stored limits.
func TestPersonLimits_EveryVerbIsEngineer(t *testing.T) {
	for _, op := range [][2]string{{http.MethodPut, "/v1/m/sessions/usage/limits"}, {http.MethodPost, "/v1/m/sessions/usage/limits"}} {
		err := api.EditionRouteRefusal(license.EditionCommunity, op[0], op[1])
		var ed *api.EditionRequiredError
		if !errors.As(err, &ed) || ed.Edition != license.EditionEngineer || ed.Capability != "usage" {
			t.Errorf("%s %s in Community = %v; want edition_required naming Engineer, capability usage", op[0], op[1], err)
		}
		if err := api.EditionRouteRefusal(license.EditionEngineer, op[0], op[1]); err != nil {
			t.Errorf("%s %s at Engineer = %v; want open", op[0], op[1], err)
		}
	}
	for _, op := range [][2]string{{http.MethodGet, "/v1/m/sessions/usage/limits"}, {http.MethodHead, "/v1/m/sessions/usage/limits"}, {http.MethodDelete, "/v1/m/sessions/usage/limits/{id}"}} {
		if err := api.EditionRouteRefusal(license.EditionCommunity, op[0], op[1]); err != nil {
			t.Errorf("%s %s below Engineer = %v; want open for lapsed-license read/remove", op[0], op[1], err)
		}
	}
}
