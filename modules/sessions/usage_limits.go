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

// The limits the server sets per person (Olivares AI Engineer, key usage): a
// person's spend limit for a day, a week or a month, read, set and removed on the engine's
// API under /v1/m/sessions/usage/limits. They are the spend limits of the apps gateway's admin
// API (/v1/organizations/spend_limits on the inference proxy's listener), one store and one
// contract (core/admission), scoped to one person. The route gate places every verb at
// Engineer (core/api placedRoutes): below it this API answers 403 edition_required naming
// Engineer, and what was stored stays readable and removable through the apps gateway.
//
// A person's own limit is theirs: with sessions:run:read, which every role holds, they read
// it, set it and remove it, as they keep their own push devices and pins. It is kept apart
// from the limit an administrator sets for them and governs only where it is the tighter one
// (coreadmission.SpendLimitSpec.SelfSet), so a person spends less than they are allowed and
// never lifts what was set for them, for their groups or for the organization.
//
// No agent and no session changes a limit, whoever started it: the limit holds what it spends
// (coreadmission.RefuseAgentLimitChange). It reads what its person reads.
//
// Another person's limits need sessions:run:admin, the administrator of other people's
// sessions and usage (Usage › People), to read, set and remove. Setting one for another
// person is Business too (the SpendLimitsForOthers seam); reading and removing one is
// Engineer's. So is the spend so far of each period of one's own; another person's is their
// cost, Business (U4b, CostOfOthers).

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
// not read that person's cost. self_limit is the limit the person set for themself, whether it
// governs or a tighter one does; absent when they set none.
type personLimitDTO struct {
	UserID            string        `json:"user_id"`
	Period            string        `json:"period"`
	Amount            *string       `json:"amount"`
	Currency          string        `json:"currency"`
	Source            *string       `json:"source"`
	RBACGroupID       string        `json:"rbac_group_id,omitempty"`
	SpendLimitID      *string       `json:"spend_limit_id"`
	PeriodToDateSpend *string       `json:"period_to_date_spend"`
	SelfLimit         *selfLimitDTO `json:"self_limit,omitempty"`
}

// selfLimitDTO is the limit a person set for themself: its id, which they remove it by, and
// its amount in US cents, null for no cap.
type selfLimitDTO struct {
	ID     string  `json:"id"`
	Amount *string `json:"amount"`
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

// overseesLimits reports whether the caller reads and changes other people's limits. The
// limits are the organization's, so the administrator of a department oversees none and
// manages their own like anyone else. Admits alone would answer yes: it asks a confined
// caller's question inside their department.
func overseesLimits(ctx context.Context, mc api.ModuleContext) bool {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return false
	}
	return mc.Admits(ctx, permRunAdmin, mc.Resource)
}

// changesOwnLimits reports whether the caller may change the limits of the account it acts
// for: the person signed in, or an API token of theirs that may write.
func changesOwnLimits(ctx context.Context, mc api.ModuleContext) bool {
	p := mc.Principal
	if p.UserID.IsZero() {
		return false
	}
	if p.Kind == auth.KindUser {
		return true
	}
	// The token of a person confined to a department writes there, and nowhere else.
	write := auth.Request{Principal: p, Tenant: mc.Tenant, Permission: permRunWrite, Resource: mc.Resource}.WithinConfinement()
	return mc.Admits(ctx, permRunWrite, write.Resource)
}

// limitsAuthority is the authority the limits are read and written with, the engine's: they
// are the organization's, so what a person confined to a department may read of its store
// holds none, not even the limits that bind them. Whose limits a caller reads or changes is
// each handler's to decide, and it shows no other.
func limitsAuthority(r *http.Request) context.Context { return api.EngineAuthority(r.Context()) }

const (
	ownLimitNotYours   = "a person changes their own limits signed in, or with an API token of theirs that may write"
	ownLimitAdminSet   = "an administrator set this limit for you: ask an administrator to change it"
	othersLimitRefused = "setting another person's limit requires sessions:run:admin"
)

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
	result, err := m.rt.PersonLimits.SpendLimitEffective(limitsAuthority(r), mc.Tenant, opts)
	if err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	// The cost of other people is Business's; one's own spend is one's own.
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
		if row.SelfSet != nil {
			dto.SelfLimit = &selfLimitDTO{ID: row.SelfSet.ID, Amount: row.SelfSet.Amount}
		}
		items = append(items, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleSetPersonLimit sets one person's spend limit for one period, replacing the one they
// had: the amount is integer US cents as a string, or null for no cap. Everyone sets their
// own, which never lifts a cap set for them; another person's is an administrator's.
func (m *Module) handleSetPersonLimit(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.rt.PersonLimits == nil {
		writeJSON(w, http.StatusServiceUnavailable, api.ErrorBody("not_configured", "the spend-limit store is not configured"))
		return
	}
	if err := coreadmission.RefuseAgentLimitChange(mc.Principal); err != nil {
		writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", err.Error()))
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
	// A limit for another person is an administrator's, and Business; one's own is the usage
	// row's, marked as the person's own unless they administer the limits.
	admin := overseesLimits(r.Context(), mc)
	switch own := body.UserID == mc.Principal.UserID.String(); {
	case own && !admin:
		if !changesOwnLimits(r.Context(), mc) {
			writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", ownLimitNotYours))
			return
		}
		spec.SelfSet = true
	case !own && !admin:
		writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", othersLimitRefused))
		return
	case !own:
		if err := spendLimitsForOthers(m.rt.SpendLimitsForOthers); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	row, _, err := m.rt.PersonLimits.SpendLimitUpsert(limitsAuthority(r), mc.Tenant, spec, mc.Principal.Actor())
	if err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, storedPersonLimit(row))
}

// handleRemovePersonLimit removes one person's spend limit, named by its id. A limit that a
// group or the organization sets is not a person's, so it is not found here. Everyone removes
// the limit they set for themself; any other one is an administrator's to remove.
func (m *Module) handleRemovePersonLimit(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.rt.PersonLimits == nil {
		writeJSON(w, http.StatusServiceUnavailable, api.ErrorBody("not_configured", "the spend-limit store is not configured"))
		return
	}
	if err := coreadmission.RefuseAgentLimitChange(mc.Principal); err != nil {
		writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", err.Error()))
		return
	}
	wire := chi.URLParam(r, "id")
	id, err := coreadmission.ParseSpendLimitID(wire)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	row, err := m.rt.PersonLimits.SpendLimitGet(limitsAuthority(r), mc.Tenant, id)
	if err != nil {
		writePersonLimitErr(w, r, err)
		return
	}
	person, ok := personOfActor(row.Scope.UserID)
	if !ok || row.Scope.Type != personLimitScope {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	if !overseesLimits(r.Context(), mc) {
		switch {
		case person != mc.Principal.UserID.String():
			// Another person's limit is not theirs to know of.
			writeJSON(w, http.StatusNotFound, errorBody("not found"))
			return
		case !changesOwnLimits(r.Context(), mc):
			writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", ownLimitNotYours))
			return
		case !row.SelfSet:
			writeJSON(w, http.StatusForbidden, api.ErrorBody("forbidden", ownLimitAdminSet))
			return
		}
	}
	if err := m.rt.PersonLimits.SpendLimitDelete(limitsAuthority(r), mc.Tenant, id, mc.Principal.Actor()); err != nil {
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
