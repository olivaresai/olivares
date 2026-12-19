// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

func replayContextTestQuestion() sdk.AccessQuestion {
	return sdk.AccessQuestion{
		SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
		ActorRef:         "user-1",
		PrincipalRef:     "user-1",
		SourceInstance:   "olivares",
		ResourceKind:     "agent",
		ResourceRef:      "agent-1",
		Action:           "agent:read",
		ActionVocabulary: "olivares.permission.v1",
	}
}

func TestEvaluateRetainedCedarRespectsCanceledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	outcome, reason, err := evaluateRetainedCedar(
		ctx,
		"forbid(principal, action, resource);",
		model.TenantID("tenant-1"),
		replayContextTestQuestion(),
		time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if outcome != sdk.AccessOutcomeIndeterminate || reason != "" {
		t.Fatalf("got (%v, %q), want (indeterminate, empty)", outcome, reason)
	}
}

func TestEvaluateRetainedCedarRespectsDeadlineExceeded(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	outcome, _, err := evaluateRetainedCedar(
		ctx,
		"permit(principal, action, resource);",
		model.TenantID("tenant-1"),
		replayContextTestQuestion(),
		time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if outcome != sdk.AccessOutcomeIndeterminate {
		t.Fatalf("outcome = %v, want indeterminate", outcome)
	}
}

func TestEvaluateRetainedCedarEvaluatesWithActiveContext(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	outcome, _, err := evaluateRetainedCedar(
		context.Background(),
		"forbid(principal, action, resource);",
		model.TenantID("tenant-1"),
		replayContextTestQuestion(),
		at,
	)
	if err != nil {
		t.Fatalf("forbid evaluation err = %v", err)
	}
	if outcome != sdk.AccessOutcomeDeny {
		t.Fatalf("forbid outcome = %v, want deny", outcome)
	}

	outcome, _, err = evaluateRetainedCedar(
		context.Background(),
		"permit(principal, action, resource);",
		model.TenantID("tenant-1"),
		replayContextTestQuestion(),
		at,
	)
	if err != nil {
		t.Fatalf("permit evaluation err = %v", err)
	}
	if outcome != sdk.AccessOutcomeAllow {
		t.Fatalf("permit outcome = %v, want allow", outcome)
	}
}

type cancelAfterArtifactScope struct {
	store.Scope
	ev store.AccessEvidenceRepo
}

func (s cancelAfterArtifactScope) AccessEvidence() store.AccessEvidenceRepo { return s.ev }

type cancelAfterArtifactRepo struct {
	store.AccessEvidenceRepo
	decision model.AuthorizationDecision
	artifact model.PolicyArtifact
	cancel   context.CancelFunc
}

func (r cancelAfterArtifactRepo) AuthorizationDecision(_ context.Context, _ model.ID) (model.AuthorizationDecision, error) {
	return r.decision, nil
}

func (r cancelAfterArtifactRepo) PolicyArtifact(_ context.Context, _ model.ID) (model.PolicyArtifact, error) {
	// Cancel the caller context right before Cedar re-evaluation runs.
	r.cancel()
	return r.artifact, nil
}

func TestReconstructInScopePropagatesContextCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	decisionID := model.NewID()
	artifactID := model.NewID()
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	repo := cancelAfterArtifactRepo{
		decision: model.AuthorizationDecision{
			BaseFields:         model.BaseFields{ID: decisionID},
			AccessEvidenceMeta: model.AccessEvidenceMeta{OccurredAt: model.NewTimestamp(at)},
			Decision: sdk.AuthorizationDecisionContent{
				Question:        replayContextTestQuestion(),
				Outcome:         sdk.AccessOutcomeAllow,
				PolicyVersionID: artifactID.String(),
			},
		},
		artifact: model.PolicyArtifact{
			BaseFields: model.BaseFields{ID: artifactID},
			Artifact: sdk.PolicyArtifactContent{
				Engine:       "cedar",
				Availability: sdk.AvailabilityRetained,
				Content:      "permit(principal, action, resource);",
			},
		},
		cancel: cancel,
	}

	_, err := reconstructInScope(ctx, cancelAfterArtifactScope{ev: repo}, model.TenantID("tenant-1"), ReconstructRequest{
		DecisionID: decisionID,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("reconstructInScope err = %v, want context.Canceled", err)
	}
}
