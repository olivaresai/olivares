// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// TurnIntent is what the budgets scope one more turn of a running session on, as its run
// row holds it.
type TurnIntent struct {
	RunRef string
	// Launcher is the person who started the session, which a resume by somebody else does not
	// change; empty for a session no person started.
	Launcher model.ID
	// Token is the API token the session was started or last resumed with, "token:<id>", which
	// its spend is recorded under; empty when that was done signed in.
	Token string
	// SessionRef, ProviderRef and Model are the session's id, its provider and its model as
	// the spend ledger records them, not the run's.
	SessionRef   string
	ProviderRef  string
	Model        string
	AgentRef     string
	WorkspaceRef string
}

// TurnBudget answers whether a running session may take another turn, with the answer a
// launch of it would get now: a session open since before its limit was used up does not
// go on past it. It decides the budgets alone, never the launch's approval or environment.
type TurnBudget func(ctx context.Context, tenant model.TenantID, turn TurnIntent) (LaunchDecision, error)

// admitInstruction asks what every new instruction of a running session needs, before
// anything of it is done or written: that the circuit breaker holds neither its agent nor the
// session, and that none of its spend limits and budgets is used up.
// Every path that hands a turn to a tool asks it: a person's message, a queued one, a work
// item's, a handoff's and the engine's own; so does a turn the tool begins by itself
// (turn_by_itself.go). A session that is not running keeps the answer its state gives.
func (m *Module) admitInstruction(ctx context.Context, tenant model.TenantID, runRef string, rec model.Record) error {
	if rec.String(colState) != stateRunning {
		return nil
	}
	if err := m.refuseSuspended(ctx, tenant, rec); err != nil {
		return err
	}
	return m.refuseTurnOverBudget(ctx, tenant, runRef, rec)
}

// turnRefusedErr is a turn that got the answer no: the circuit breaker suspended its agent or
// its session, a spend limit or a budget of the session is used up, or the session's person no
// longer has an account. It also ends a turn the tool began by itself (admitSelfTurn). A limit
// that cannot be read is no answer and not one. reason is the refusal without what became of
// the turn.
type turnRefusedErr struct {
	*runErr
	reason string
}

func (e *turnRefusedErr) Unwrap() error { return e.runErr }

// refuseTurnOverBudget refuses a turn whose session's spend limit or budget is used up.
func (m *Module) refuseTurnOverBudget(ctx context.Context, tenant model.TenantID, runRef string, rec model.Record) error {
	if m.rt.TurnBudget == nil {
		return nil
	}
	turn := TurnIntent{
		RunRef: runRef, Launcher: model.ID(rec.String(colRunLauncherUserID)), AgentRef: rec.String(colRunAgentRef),
		SessionRef: rec.String(colRunClaimSID), ProviderRef: ledgerProviderRef(rec.String(colRunProfileDriver)),
		Model: runUsageModel(rec), WorkspaceRef: rec.String(colWorkspaceRef),
	}
	if holder := rec.String(colClaimHolder); strings.HasPrefix(holder, "token:") {
		turn.Token = holder
	}
	dec, err := m.rt.TurnBudget(ctx, tenant, turn)
	if err != nil {
		return denyClosedErr("turn budget error", err)
	}
	if dec.Allowed {
		return nil
	}
	status := dec.DeniedStatus
	if status == 0 {
		status = http.StatusForbidden
	}
	refusal := &runErr{status, "message not sent: " + dec.Reason}
	if status == http.StatusServiceUnavailable {
		return refusal
	}
	return &turnRefusedErr{refusal, dec.Reason}
}
