// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// storeReadingAutonomy answers from the store, as a source over an agent's schedules does.
type storeReadingAutonomy struct{ st store.Store }

func (s storeReadingAutonomy) Autonomy(ctx context.Context, tenant model.TenantID, _ string) (AgentAutonomySignal, error) {
	err := s.st.View(ctx, tenant, func(sc store.Scope) error { _, err := sc.Org(ctx); return err })
	return AgentAutonomySignal{Scheduled: err == nil}, err
}

// The autonomy source is asked before the classification opens its write: SQLite has one
// connection, and a source that reads the store from inside waits for the write that asks it.
func TestClassifyAgentRiskAsksForAutonomyBeforeItOpensTheStore(t *testing.T) {
	f := newGuardianFixture(t)
	WithAgentAutonomySource(storeReadingAutonomy{f.st})(f.m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var agent model.Agent
	if err := f.st.Mutate(ctx, f.tenant, func(sc store.Scope) (err error) {
		agent, err = sc.Agents().Create(ctx, model.Agent{Name: "scheduled-agent", Kind: "claude-code", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/agent-risk-profiles/classify", strings.NewReader(`{"agent_id":"`+agent.ID.String()+`"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	f.m.handleClassifyAgentRisk(rec, req, api.ModuleContext{
		Tenant:    f.tenant,
		Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()},
		Data:      api.NewScopedData(f.st, f.tenant),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("classify = %d %s, want 200", rec.Code, rec.Body)
	}
	var out agentRiskProfileDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.SuggestedTier != string(RiskTierMedium) {
		t.Fatalf("suggested tier of a scheduled agent = %q, want %q", out.SuggestedTier, RiskTierMedium)
	}
}
