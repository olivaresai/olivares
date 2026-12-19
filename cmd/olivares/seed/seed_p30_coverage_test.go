// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package seed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p30RecordingSink struct {
	items   []model.Observation
	failAt  int
	failErr error
}

func (s *p30RecordingSink) Emit(_ context.Context, obs model.Observation) error {
	if s.failErr != nil && len(s.items) == s.failAt {
		return s.failErr
	}
	s.items = append(s.items, obs)
	return nil
}

func TestAgentsWorkspacesAndAgentGroupsSpecsP30(t *testing.T) {
	agents := Agents()
	if len(agents) != 3 {
		t.Fatalf("len(Agents()) = %d, want 3", len(agents))
	}
	byID := map[string]AgentSpec{}
	for _, a := range agents {
		if a.ExternalID == "" || a.Name == "" || a.Kind == "" {
			t.Errorf("incomplete AgentSpec: %+v", a)
		}
		byID[a.ExternalID] = a
	}
	for _, id := range []string{AgentCoder, AgentReviewer, AgentIndexer} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing expected agent %q", id)
		}
	}
	if byID[AgentReviewer].WorkspaceSlug != WorkspaceBillingSlug {
		t.Errorf("reviewer workspace = %q, want %q", byID[AgentReviewer].WorkspaceSlug, WorkspaceBillingSlug)
	}

	ws := Workspaces()
	if len(ws) != 1 || ws[0].Name != WorkspaceBillingName || ws[0].Slug != WorkspaceBillingSlug {
		t.Fatalf("unexpected Workspaces(): %+v", ws)
	}

	groups := AgentGroups()
	if len(groups) != 1 {
		t.Fatalf("len(AgentGroups()) = %d, want 1", len(groups))
	}
	g := groups[0]
	if g.Name != AgentGroupReviewersName || g.Slug != AgentGroupReviewersSlug ||
		g.WorkspaceSlug != WorkspaceBillingSlug || g.MemberAgentRef != AgentReviewer || g.Description == "" {
		t.Fatalf("unexpected AgentGroupSpec: %+v", g)
	}
}

func TestKnowledgeAndEvalsSpecsP30(t *testing.T) {
	k := Knowledge()
	if k.BaseName != KnowledgeBaseName || k.Classification != "internal" {
		t.Fatalf("unexpected Knowledge base/classification: %+v", k)
	}
	if len(k.Documents) != 2 {
		t.Fatalf("len(Knowledge().Documents) = %d, want 2", len(k.Documents))
	}
	if k.Documents[0].SourceDocID != KnowledgeBillingDocumentRef || k.Documents[0].Title != KnowledgeBillingDocumentTitle {
		t.Errorf("unexpected first document: %+v", k.Documents[0])
	}
	if k.Documents[1].SourceDocID != KnowledgeIncidentDocumentRef || k.Documents[1].Title != KnowledgeIncidentDocumentTitle {
		t.Errorf("unexpected second document: %+v", k.Documents[1])
	}
	if k.PromptName != KnowledgeReviewerPromptName || k.PromptContent == "" {
		t.Errorf("unexpected prompt spec: %q / %q", k.PromptName, k.PromptContent)
	}
	if k.MemoryAgentRef != AgentReviewer || k.MemoryKey != KnowledgeReviewerMemoryKey || k.MemoryClassification != "public" {
		t.Errorf("unexpected memory spec: %+v", k)
	}

	suite, runs := Evals()
	if suite.Name != EvalSuiteName || suite.SubjectKind != "agent" || suite.Scorer != "exact" || suite.SuiteVersion != 1 {
		t.Fatalf("unexpected EvalSuiteSpec: %+v", suite)
	}
	if suite.PassThreshold <= 0 || suite.RegressionThreshold <= 0 {
		t.Errorf("expected positive thresholds, got pass=%v regression=%v", suite.PassThreshold, suite.RegressionThreshold)
	}
	if len(runs) != 2 {
		t.Fatalf("len(runs) = %d, want 2", len(runs))
	}
	if runs[0].SubjectRef != AgentReviewer || runs[1].SubjectRef != AgentReviewer {
		t.Errorf("expected both eval runs to target %q", AgentReviewer)
	}
	if runs[1].Score <= runs[0].Score || runs[0].AgeMinutes <= runs[1].AgeMinutes {
		t.Errorf("expected improving score from older to newer run: %+v", runs)
	}
}

func TestObservationsAccessGraphCostAndFindingsP30(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	obs := Observations(now)

	type edgeKey struct {
		originKind, originRef, resRef string
		mode                          model.AccessMode
		source                        model.SignalSource
	}
	edges := map[edgeKey]model.EdgeObservation{}
	providers := map[string]int{}
	findingKinds := map[string]int{}

	for _, o := range obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			if v.ResourceRef != "" {
				edges[edgeKey{v.OriginKind, v.OriginRef, v.ResourceRef, v.Mode, v.Source}] = v
			}
		case model.CostSample:
			providers[v.ProviderRef]++
			if v.CostMicroUSD <= 0 || v.InputTokens <= 0 {
				t.Errorf("cost sample should have positive tokens and micro-USD: %+v", v)
			}
		case model.FindingReport:
			findingKinds[v.Kind]++
		}
	}

	// Reconciled observed + policy pairs.
	for _, res := range []struct {
		ref  string
		mode model.AccessMode
		src  model.SignalSource
	}{
		{ResCustomers, model.ModeRead, model.SignalPGAudit},
		{ResOrders, model.ModeReadWrite, model.SignalEBPF},
		{ResExports, model.ModeRead, model.SignalCloudTrail},
	} {
		if _, ok := edges[edgeKey{"agent", AgentCoder, res.ref, res.mode, res.src}]; !ok {
			t.Errorf("missing observed edge for %s", res.ref)
		}
		if _, ok := edges[edgeKey{"agent", AgentCoder, res.ref, res.mode, model.SignalPolicy}]; !ok {
			t.Errorf("missing policy grant edge for %s", res.ref)
		}
	}

	// Unexpected, approximate, pending, and unused grant cases.
	if _, ok := edges[edgeKey{"agent", AgentCoder, ResSecrets, model.ModeRead, model.SignalPGAudit}]; !ok {
		t.Error("missing unexpected secrets edge")
	}
	if e, ok := edges[edgeKey{"identity", IdentityPool, ResLogs, model.ModeWrite, model.SignalPGAudit}]; !ok || e.Confidence != model.ConfidenceApproximate {
		t.Error("missing approximate shared-pool write edge")
	}
	if _, ok := edges[edgeKey{"agent", AgentIndexer, ResBilling, model.ModeRead, model.SignalPGAudit}]; !ok {
		t.Error("missing unbound indexer billing edge")
	}
	if _, ok := edges[edgeKey{"identity", IdentityAppRole, ResArchive, model.ModeWrite, model.SignalPolicy}]; !ok {
		t.Error("missing unused archive policy grant")
	}

	if providers["anthropic"] == 0 || providers["openai"] == 0 {
		t.Errorf("expected both anthropic and openai cost samples, got %v", providers)
	}
	if findingKinds["forensic"] != len(TeamSessions()) {
		t.Errorf("forensic findings = %d, want %d", findingKinds["forensic"], len(TeamSessions()))
	}
	if findingKinds["guardrail"] != 1 || findingKinds["anti_evasion"] != 2 {
		t.Errorf("unexpected finding counts: %v", findingKinds)
	}
}

func TestNewSourceDescriptorOpenGatherCloseP30(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)

	defaultSrc := NewSource("", now)
	desc := defaultSrc.Descriptor()
	if desc.Name != SourceName || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected default Descriptor: %+v", desc)
	}

	customSrc := NewSource("olivares.custom-seed", now)
	if got := customSrc.Descriptor().Name; got != "olivares.custom-seed" {
		t.Fatalf("custom Descriptor.Name = %q, want %q", got, "olivares.custom-seed")
	}

	ctx := context.Background()
	if err := customSrc.Open(ctx, sdk.Config{}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &p30RecordingSink{}
	if err := customSrc.Gather(ctx, sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	want := len(Observations(now))
	if len(sink.items) != want {
		t.Fatalf("Gather emitted %d observations, want %d", len(sink.items), want)
	}
	if err := customSrc.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestNewSourceGatherPropagatesSinkErrorP30(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	src := NewSource("olivares.err-seed", now)
	wantErr := errors.New("sink closed")
	sink := &p30RecordingSink{failAt: 3, failErr: wantErr}

	err := src.Gather(context.Background(), sink)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
	if len(sink.items) != 3 {
		t.Fatalf("Gather emitted %d observations before stopping, want 3", len(sink.items))
	}
}
