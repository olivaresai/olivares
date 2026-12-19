// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
// then the organization's), and a spend so far per person and period.
type fakePersonLimits struct {
	mu       sync.Mutex
	limits   map[model.ID]coreadmission.SpendLimit
	spend    map[string]string // "<actor>|<period>"
	asked    []coreadmission.SpendLimitEffectiveOptions
	upserted []coreadmission.SpendLimitSpec
	actors   []string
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

func (f *fakePersonLimits) SpendLimitUpsert(_ context.Context, _ model.TenantID, in coreadmission.SpendLimitSpec, actor string) (coreadmission.SpendLimit, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.Period != "daily" && in.Period != "weekly" && in.Period != "monthly" {
		return coreadmission.SpendLimit{}, false, fmt.Errorf("%w: period must be daily, weekly, or monthly", coreadmission.ErrInvalidSpendLimit)
	}
	f.upserted, f.actors = append(f.upserted, in), append(f.actors, actor)
	for id, l := range f.limits {
		if l.Scope == in.Scope && l.Period == in.Period {
			l.Amount = in.Amount
			f.limits[id] = l
			return l, false, nil
		}
	}
	return f.limits[f.put(in.Scope, in.Period, in.Amount)], true, nil
}

func (f *fakePersonLimits) SpendLimitGet(_ context.Context, _ model.TenantID, id model.ID) (coreadmission.SpendLimit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.limits[id]; ok {
		return l, nil
	}
	return coreadmission.SpendLimit{}, store.ErrNotFound
}

func (f *fakePersonLimits) SpendLimitDelete(_ context.Context, _ model.TenantID, id model.ID, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.limits[id]; !ok {
		return store.ErrNotFound
	}
	delete(f.limits, id)
	f.actors = append(f.actors, actor)
	return nil
}

func (f *fakePersonLimits) SpendLimitEffective(_ context.Context, _ model.TenantID, opts coreadmission.SpendLimitEffectiveOptions) (coreadmission.SpendLimitEffectiveResult, error) {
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
				if l.Scope.Type == "user" && l.Scope.UserID == actor {
					row.Amount, row.SpendLimitID, row.Source = l.Amount, &l.ID, &coreadmission.SpendLimitSource{Type: "user"}
					org = nil
					break
				}
				if l.Scope.Type == "organization" {
					org = &l
				}
			}
			if org != nil && row.Source == nil {
				row.Amount, row.SpendLimitID, row.Source = org.Amount, &org.ID, &coreadmission.SpendLimitSource{Type: "organization"}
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
	h = newHarness(t, m)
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

// Setting a limit is the administrator's: their own at Engineer, another person's at Business,
// refused by the edition with its name.
func TestPersonLimits_SetOwnAtEngineerAndAnothersAtBusiness(t *testing.T) {
	m, h, tenant, limits, martaID, marta, ivanID, ivan := personLimitHarness(t)
	hdr := tenantHdr(tenant)
	set := func(token, person, period string, amount any) resp {
		return h.doJSON("PUT", "/v1/m/sessions/usage/limits", token, map[string]any{"user_id": person, "period": period, "amount": amount}, hdr)
	}
	// An editor changes no limit, not even their own.
	if r := set(ivan, ivanID, "monthly", "100"); r.code != http.StatusForbidden {
		t.Fatalf("Ivan sets his own limit = %d %s; want 403 (sessions:run:admin)", r.code, r.raw)
	}
	// Marta sets her own.
	r := set(marta, martaID, "weekly", "2500")
	if r.code != http.StatusOK || r.body["user_id"] != martaID || r.body["period"] != "weekly" || r.body["amount"] != "2500" || !strings.HasPrefix(r.body["id"].(string), "spl_") {
		t.Fatalf("Marta sets her own weekly limit = %d %s", r.code, r.raw)
	}
	if got := limits.upserted[0].Scope; got.Type != "user" || got.UserID != "user:"+martaID {
		t.Fatalf("the store was given scope %+v; want Marta as a person", got)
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

// Removing a person's limit is the administrator's, at Engineer; a group's or the
// organization's limit is not a person's, so this API does not find it.
func TestPersonLimits_TheAdministratorRemovesAPersonsLimit(t *testing.T) {
	_, h, tenant, limits, _, marta, ivanID, ivan := personLimitHarness(t)
	hdr := tenantHdr(tenant)
	ivans := limits.put(coreadmission.SpendLimitScope{Type: "user", UserID: "user:" + ivanID}, "monthly", cents("5000"))
	org := limits.put(coreadmission.SpendLimitScope{Type: "organization"}, "monthly", cents("20000"))
	if r := h.do("DELETE", "/v1/m/sessions/usage/limits/spl_"+ivans.String(), ivan, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Ivan removes his own limit = %d %s; want 403 (sessions:run:admin)", r.code, r.raw)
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
