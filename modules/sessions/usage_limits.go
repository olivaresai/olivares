// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The limits the server sets per person (EDITIONS.md U3, Olivares AI Engineer, key usage): a
// person's spend limit for a day, a week or a month, read, set and removed on the engine's
// API under /v1/m/sessions/usage/limits. They are the spend limits of the apps gateway's admin
// API (/v1/organizations/spend_limits on the inference proxy's listener), one store and one
// contract (core/admission), scoped to one person. The route gate places every verb at
// Engineer (core/api placedRoutes): below it this API answers 403 edition_required naming
// Engineer, and what was stored stays readable and removable through the apps gateway.
//
// Reading one's own limits needs only sessions:run:read; another person's, setting and
// removing need sessions:run:admin, the administrator of other people's sessions and usage
// (Usage › People). Setting a limit for another person is Business (EDITIONS.md U5, the
// SpendLimitsForOthers seam); reading and removing one is Engineer's. So is the spend so far
// of each period of one's own; another person's is their cost, Business (U4b, CostOfOthers).

// PersonLimits is the store of the spend limits, as the apps gateway's admin API reads and
// writes it: the FinOps module in the licensed build, a store that holds none in Community.
type PersonLimits interface {
	SpendLimitUpsert(context.Context, model.TenantID, coreadmission.SpendLimitSpec, string) (coreadmission.SpendLimit, bool, error)
	SpendLimitGet(context.Context, model.TenantID, model.ID) (coreadmission.SpendLimit, error)
	SpendLimitDelete(context.Context, model.TenantID, model.ID, string) error
	SpendLimitEffective(context.Context, model.TenantID, coreadmission.SpendLimitEffectiveOptions) (coreadmission.SpendLimitEffectiveResult, error)
}

const (
	// personLimitScope is the one scope these routes read and write: a person.
	personLimitScope = "user"
	// personActorPrefix is how the spend-limit store names a person (an audit actor ref).
	personActorPrefix = "user:"
	// maxPersonLimitPeople is the most people one read names, the console's page of people.
	maxPersonLimitPeople = 200
)

// personLimitDTO is one person's limit for one period, in US cents as strings, as the apps
// gateway writes them: amount integer cents, null for no cap; period_to_date_spend cents with
// up to four decimals.
// source names what sets the limit that governs: the person's own limit, one of their groups'
// or the organization's; null when none does. period_to_date_spend is null where the caller may
// not read that person's cost.
type personLimitDTO struct {
	UserID            string  `json:"user_id"`
	Period            string  `json:"period"`
	Amount            *string `json:"amount"`
	Currency          string  `json:"currency"`
	Source            *string `json:"source"`
	RBACGroupID       string  `json:"rbac_group_id,omitempty"`
	SpendLimitID      *string `json:"spend_limit_id"`
	PeriodToDateSpend *string `json:"period_to_date_spend"`
}

// storedPersonLimitDTO is one limit as stored, after it was set.
type storedPersonLimitDTO struct {
	ID        string  `json:"id"`
	UserID    string  `json:"user_id"`
	Period    string  `json:"period"`
	Amount    *string `json:"amount"`
	Currency  string  `json:"currency"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

func personOfActor(actor string) (string, bool) {
	id, ok := strings.CutPrefix(actor, personActorPrefix)
	return id, ok && id != ""
}

func storedPersonLimit(l coreadmission.SpendLimit) storedPersonLimitDTO {
	id, _ := personOfActor(l.Scope.UserID)
	return storedPersonLimitDTO{ID: l.ID, UserID: id, Period: l.Period, Amount: l.Amount, Currency: l.Currency, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt}
}

// overseesLimits reports whether the caller reads and changes other people's limits.
func overseesLimits(ctx context.Context, mc api.ModuleContext) bool {
	return mc.Admits(ctx, permRunAdmin, mc.Resource)
}

// handlePersonLimits reads each person's spend limit for each period: the cap that governs
// them, what sets it, and what they spent in the period so far where the caller may read it.
//
// The people are the user_id values (the caller alone when none is given; an administrator
// who names nobody reads every person the store knows: those with a limit of their own and
// those with spend recorded in the period) and the periods the period values (daily, weekly
// and monthly when none is given).
func (m *Module) handlePersonLimits(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.rt.PersonLimits == nil {
		writeJSON(w, http.StatusServiceUnavailable, api.ErrorBody("not_configured", "the spend-limit store is not configured"))
		return
	}
	q := r.URL.Query()
	self := mc.Principal.UserID.String()
	admin := overseesLimits(r.Context(), mc)
	var people []string
	for _, raw := range q["user_id"] {
		id := strings.TrimSpace(raw)
		if _, err := model.ParseID(id); err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody("user_id must be the id of a person"))
			return
		}
		if id != self && !admin {
			// Another person's limits are the administrator's read, as their usage is.
			writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", "reading another person's limits requires sessions:run:admin"))
			return
		}
		if !slices.Contains(people, id) {
			people = append(people, id)
		}
	}
	if len(people) > maxPersonLimitPeople {
		writeJSON(w, http.StatusBadRequest, errorBody("at most 200 people in one read"))
		return
	}
	if len(people) == 0 && !admin {
		people = []string{self}
	}
	opts := coreadmission.SpendLimitEffectiveOptions{Periods: q["period"], Limit: 1000}
	for _, id := range people {
		opts.UserIDs = append(opts.UserIDs, personActorPrefix+id)
	}
	result, err := m.rt.PersonLimits.SpendLimitEffective(r.Context(), mc.Tenant, opts)
	if err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	// The cost of other people is Business's (EDITIONS.md U4b); one's own spend is one's own.
	othersSpend := m.rt.CostOfOthers != nil && m.rt.CostOfOthers() == nil
	items := []personLimitDTO{}
	for _, row := range result.Data {
		id, ok := personOfActor(row.Scope.UserID)
		if !ok || row.Scope.Type != personLimitScope {
			continue // a credential's spend, not a person's
		}
		dto := personLimitDTO{UserID: id, Period: row.Period, Amount: row.Amount, Currency: row.Currency, SpendLimitID: row.SpendLimitID}
		if row.Source != nil {
			source := row.Source.Type
			dto.Source, dto.RBACGroupID = &source, row.Source.RBACGroupID
		}
		if id == self || othersSpend {
			spend := row.PeriodToDateSpend
			dto.PeriodToDateSpend = &spend
		}
		items = append(items, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleSetPersonLimit sets one person's spend limit for one period, replacing the one they
// had: the amount is integer US cents as a string, or null for no cap.
func (m *Module) handleSetPersonLimit(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.rt.PersonLimits == nil {
		writeJSON(w, http.StatusServiceUnavailable, api.ErrorBody("not_configured", "the spend-limit store is not configured"))
		return
	}
	var body struct {
		UserID string          `json:"user_id"`
		Period string          `json:"period"`
		Amount json.RawMessage `json:"amount"`
	}
	if err := api.DecodeRequestBody(w, r, &body, api.RequestBodySpec{}); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody(api.RequestBodyErrorMessage(err, "invalid limit")))
		return
	}
	body.UserID = strings.TrimSpace(body.UserID)
	if _, err := model.ParseID(body.UserID); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("user_id must be the id of a person"))
		return
	}
	if len(body.Amount) == 0 {
		writeJSON(w, http.StatusBadRequest, errorBody("amount is required: integer USD cents as a string, or null for no cap"))
		return
	}
	spec := coreadmission.SpendLimitSpec{
		Scope:  coreadmission.SpendLimitScope{Type: personLimitScope, UserID: personActorPrefix + body.UserID},
		Period: body.Period,
	}
	if string(body.Amount) != "null" {
		var amount string
		if err := json.Unmarshal(body.Amount, &amount); err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody("amount must be integer USD cents as a string, or null for no cap"))
			return
		}
		spec.Amount = &amount
	}
	// A limit for another person is Business (EDITIONS.md U5); one's own is the usage row's.
	if body.UserID != mc.Principal.UserID.String() {
		if err := spendLimitsForOthers(m.rt.SpendLimitsForOthers); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	row, _, err := m.rt.PersonLimits.SpendLimitUpsert(r.Context(), mc.Tenant, spec, mc.Principal.Actor())
	if err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, storedPersonLimit(row))
}

// handleRemovePersonLimit removes one person's spend limit, named by its id. A limit that a
// group or the organization sets is not a person's, so it is not found here.
func (m *Module) handleRemovePersonLimit(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.rt.PersonLimits == nil {
		writeJSON(w, http.StatusServiceUnavailable, api.ErrorBody("not_configured", "the spend-limit store is not configured"))
		return
	}
	wire := chi.URLParam(r, "id")
	id, err := coreadmission.ParseSpendLimitID(wire)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	row, err := m.rt.PersonLimits.SpendLimitGet(r.Context(), mc.Tenant, id)
	if err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	if _, ok := personOfActor(row.Scope.UserID); !ok || row.Scope.Type != personLimitScope {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	if err := m.rt.PersonLimits.SpendLimitDelete(r.Context(), mc.Tenant, id, mc.Principal.Actor()); err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, storedPersonLimit(row))
}

// spendLimitsForOthers asks the edition for a limit set for another person: nil (Community)
// or a refusal is 403 edition_required naming Business.
func spendLimitsForOthers(gate func() error) error {
	if gate == nil {
		return api.NewEditionRequired(license.EditionBusiness, "spend-limits-for-others", "A spend limit for other people")
	}
	if err := gate(); err != nil {
		var ed *api.EditionRequiredError
		if errors.As(err, &ed) {
			return ed
		}
		return api.NewEditionRequired(license.EditionBusiness, "spend-limits-for-others", "A spend limit for other people")
	}
	return nil
}

// writePersonLimitErr answers the store's refusals as the apps gateway does, in this API's
// error body: a build that stores no limit (501 not_in_edition), an invalid limit (400), one
// that does not exist (404), a person being removed (409, the fence's code).
func writePersonLimitErr(w http.ResponseWriter, r *http.Request, err error) {
	if code, ok := auth.FenceRefusalCode(err); ok {
		writeJSON(w, http.StatusConflict, api.ErrorBody(code, err.Error()))
		return
	}
	switch {
	case errors.Is(err, coreadmission.ErrNotInEdition):
		writeJSON(w, http.StatusForbidden, api.EditionRequiredBody(license.EditionEngineer, err.Error(), "usage"))
	case errors.Is(err, coreadmission.ErrInvalidSpendLimit):
		writeJSON(w, http.StatusBadRequest, errorBody(strings.TrimPrefix(err.Error(), coreadmission.ErrInvalidSpendLimit.Error()+": ")))
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
	default:
		writeStoreError(w, r, err)
	}
}
