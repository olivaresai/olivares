// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package admission

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The spend-limit contract of the apps gateway's admin API: its wire types, its id, its
// refusals and the validation of its pages, which every build answers with. The FinOps
// module (Olivares AI Business) stores and resolves the limits; a build
// without it answers the same contract over no stored limit.

// ErrNotInEdition is the stable refusal of spend-limit authoring in a build or edition
// that does not hold it.
var ErrNotInEdition = errors.New("FinOps budgets are an Olivares AI Business feature: https://olivares.ai/pricing")

// PermBudgetAdmin gates administering spend limits, the caps a budget places on a
// user, team or organization. It is admin-tier (granted to admin and owner by verb
// tier, never to editor) and is declared so a scoped grant can carry it. The apps
// gateway's spend-limit routes live outside the module router and ask for it through
// the admission seam.
const PermBudgetAdmin auth.Permission = "finops:budget:admin"

// ErrAgentChangesLimit refuses an agent's change of a spend limit, a budget or a cost center.
var ErrAgentChangesLimit = errors.New("an agent or a session changes no spend limit, budget or cost center, because they hold what it spends: a person changes them, signed in or with an API token of theirs")

// RefuseAgentLimitChange refuses the credential of an agent or a session, and one made for a
// single purpose. A limit holds what an agent spends for the person it acts for, so no agent
// changes one, not even an administrator's. Every route that writes a limit, a budget or a cost
// center asks this before it asks what the caller administers.
func RefuseAgentLimitChange(p auth.Principal) error {
	if p.AgentIdentity != "" || p.SessionIdentity != "" || p.IsSessionCredential() || p.IsPurposeRestricted() {
		return ErrAgentChangesLimit
	}
	return nil
}

var ErrInvalidSpendLimit = errors.New("invalid spend limit")

// SpendLimitScope is the apps-gateway principal scope.
type SpendLimitScope struct {
	Type        string `json:"type"`
	UserID      string `json:"user_id,omitempty"`
	RBACGroupID string `json:"rbac_group_id,omitempty"`
}

// SpendLimitSpec is the create-or-replace input. Amount is integer USD cents;
// nil means unlimited. Currency is USD when omitted.
type SpendLimitSpec struct {
	Scope    SpendLimitScope `json:"scope"`
	Amount   *string         `json:"amount"`
	Currency string          `json:"currency,omitempty"`
	Period   string          `json:"period"`
	// SelfSet marks the limit a person sets for themself (scope user). It is a limit of its
	// own, apart from the one an administrator set for that person, and it only tightens
	// what governs them. The route that knows who asks sets it; no request body carries it.
	SelfSet bool `json:"-"`
}

// SpendLimit is the stable wire representation returned by the admin API.
type SpendLimit struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Scope     SpendLimitScope `json:"scope"`
	Amount    *string         `json:"amount"`
	Currency  string          `json:"currency"`
	Period    string          `json:"period"`
	// SelfSet says the person this limit names set it for themself (SpendLimitSpec.SelfSet).
	SelfSet bool `json:"-"`
}

// SpendLimitListResult is an id-keyset page in creation order.
type SpendLimitListResult struct {
	Data    []SpendLimit
	HasMore bool
}

// SpendLimitSource identifies the policy scope selected for a principal.
type SpendLimitSource struct {
	Type        string `json:"type"`
	RBACGroupID string `json:"rbac_group_id,omitempty"`
}

// SpendLimitActor follows the Admin API SpendSummary actor shape.
type SpendLimitActor struct {
	Type         string  `json:"type"`
	UserID       string  `json:"user_id"`
	Name         *string `json:"name"`
	EmailAddress *string `json:"email_address"`
	Deleted      bool    `json:"deleted"`
}

// SpendLimitEffectiveRow is one principal×period resolved cap and spend row.
type SpendLimitEffectiveRow struct {
	Scope             SpendLimitScope   `json:"scope"`
	Actor             SpendLimitActor   `json:"actor"`
	Amount            *string           `json:"amount"`
	Currency          string            `json:"currency"`
	Period            string            `json:"period"`
	Source            *SpendLimitSource `json:"source"`
	SpendLimitID      *string           `json:"spend_limit_id"`
	PeriodToDateSpend string            `json:"period_to_date_spend"`
	Groups            []string          `json:"groups"`
	// SelfSet is the limit the person set for themself in the period, whether it governs or
	// a tighter one does; nil when they set none.
	SelfSet *SpendLimit `json:"-"`
}

// SpendLimitEffectiveOptions controls the effective-view filters and paging.
type SpendLimitEffectiveOptions struct {
	UserIDs []string
	Periods []string
	Query   string
	Sort    string
	Limit   int
	Page    string
}

// SpendLimitEffectiveResult pages principals; all requested period rows for a
// selected principal are returned together.
type SpendLimitEffectiveResult struct {
	Data     []SpendLimitEffectiveRow
	NextPage string
}

// SpendLimitAuditEvent is the local administrative mutation trail.
type SpendLimitAuditEvent struct {
	Type         string      `json:"type"`
	ID           string      `json:"id"`
	CreatedAt    string      `json:"created_at"`
	Actor        string      `json:"actor"`
	Action       string      `json:"action"`
	SpendLimitID string      `json:"spend_limit_id"`
	Before       *SpendLimit `json:"before"`
	After        *SpendLimit `json:"after"`
}

// SpendLimitAuditResult is a newest-first exact page.
type SpendLimitAuditResult struct {
	Data    []SpendLimitAuditEvent
	HasMore bool
}

// ParseSpendLimitID validates and strips the wire prefix.
func ParseSpendLimitID(wire string) (model.ID, error) {
	if !strings.HasPrefix(wire, "spl_") {
		return "", store.ErrNotFound
	}
	id, err := model.ParseID(strings.TrimPrefix(wire, "spl_"))
	if err != nil {
		return "", store.ErrNotFound
	}
	return id, nil
}

func NormalizeEffectivePeriods(periods []string) ([]string, error) {
	if len(periods) == 0 {
		return []string{"daily", "weekly", "monthly"}, nil
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range periods {
		if p != "daily" && p != "weekly" && p != "monthly" {
			return nil, fmt.Errorf("%w: invalid period", ErrInvalidSpendLimit)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

func EncodeSpendPage(i int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(i)))
}
func DecodeSpendPage(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return 0, err
	}
	i, err := strconv.Atoi(string(b))
	if err != nil || i < 0 {
		return 0, errors.New("invalid page")
	}
	return i, nil
}

// SpendLimitPageSizeError is the refusal of a page size outside 1..1000.
func SpendLimitPageSizeError() error {
	return fmt.Errorf("%w: limit must be between 1 and 1000", ErrInvalidSpendLimit)
}

// ValidateEffectiveOptions checks an effective-view request and returns its periods: the
// three when none is asked.
func ValidateEffectiveOptions(opts SpendLimitEffectiveOptions) ([]string, error) {
	periods, err := NormalizeEffectivePeriods(opts.Periods)
	if err != nil {
		return nil, err
	}
	if opts.Limit < 1 || opts.Limit > 1000 {
		return nil, SpendLimitPageSizeError()
	}
	if opts.Sort != "" && opts.Sort != "spend_desc" {
		return nil, fmt.Errorf("%w: invalid sort", ErrInvalidSpendLimit)
	}
	if opts.Sort == "spend_desc" && len(periods) != 1 {
		return nil, fmt.Errorf("%w: spend_desc requires exactly one period", ErrInvalidSpendLimit)
	}
	return periods, nil
}

// PageSpendPrincipals selects the page of an effective view from its ordered principals:
// the principals on it and the token of the next page, "" on the last.
func PageSpendPrincipals(actors []string, page string, limit int) ([]string, string, error) {
	start, err := DecodeSpendPage(page)
	if err != nil || start > len(actors) {
		return nil, "", fmt.Errorf("%w: invalid page", ErrInvalidSpendLimit)
	}
	end := start + limit
	if end > len(actors) {
		end = len(actors)
	}
	next := ""
	if end < len(actors) {
		next = EncodeSpendPage(end)
	}
	return actors[start:end], next, nil
}
