// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestAccessEvidenceVocabulariesAcceptAllKnownValues(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		valid bool
	}{
		{"origin_local", sdk.OriginLocalAuthoritative.Valid()},
		{"origin_remote", sdk.OriginRemoteAuthenticatedSnapshot.Valid()},
		{"origin_operator", sdk.OriginOperatorDeclaration.Valid()},
		{"origin_unverified", sdk.OriginUnverified.Valid()},
		{"avail_retained", sdk.AvailabilityRetained.Valid()},
		{"avail_external_retained", sdk.AvailabilityExternalRetained.Valid()},
		{"avail_external_restricted", sdk.AvailabilityExternalRestricted.Valid()},
		{"avail_absent", sdk.AvailabilityAbsent.Valid()},
		{"subject_policy_artifact", sdk.SubjectPolicyArtifact.Valid()},
		{"subject_grant", sdk.SubjectGrant.Valid()},
		{"subject_binding", sdk.SubjectBinding.Valid()},
		{"transition_activate", sdk.TransitionActivate.Valid()},
		{"transition_supersede", sdk.TransitionSupersede.Valid()},
		{"transition_deactivate", sdk.TransitionDeactivate.Valid()},
		{"transition_revoke", sdk.TransitionRevoke.Valid()},
		{"transition_expire", sdk.TransitionExpire.Valid()},
		{"snapshot_complete", sdk.SnapshotCompleteWithinScope.Valid()},
		{"snapshot_partial", sdk.SnapshotPartial.Valid()},
		{"snapshot_unknown", sdk.SnapshotUnknown.Valid()},
		{"snapshot_unavailable", sdk.SnapshotUnavailable.Valid()},
		{"stage_requested", sdk.StageRequested.Valid()},
		{"stage_attempted", sdk.StageAttempted.Valid()},
		{"stage_dispatched", sdk.StageDispatched.Valid()},
		{"stage_effect_confirmed", sdk.StageEffectConfirmed.Valid()},
		{"stage_failed", sdk.StageFailed.Valid()},
		{"stage_not_sent", sdk.StageNotSent.Valid()},
		{"stage_blocked", sdk.StageBlocked.Valid()},
		{"stage_outcome_unknown", sdk.StageOutcomeUnknown.Valid()},
		{"stage_response_released", sdk.StageResponseReleased.Valid()},
		{"stage_response_withheld", sdk.StageResponseWithheld.Valid()},
		{"mediation_pep", sdk.MediationOlivaresPEP.Valid()},
		{"mediation_external", sdk.MediationExternalObserver.Valid()},
		{"prevention_can", sdk.PreventionCanPrevent.Valid()},
		{"prevention_cannot", sdk.PreventionCannotPrevent.Valid()},
		{"prevention_unknown", sdk.PreventionUnknown.Valid()},
		{"confirmation_receipt", sdk.ConfirmationReceipt.Valid()},
		{"confirmation_response", sdk.ConfirmationResponse.Valid()},
		{"confirmation_durable", sdk.ConfirmationDurableEffect.Valid()},
		{"purpose_live", sdk.PurposeLiveAuthorization.Valid()},
		{"purpose_historical", sdk.PurposeHistoricalReconstruction.Valid()},
		{"purpose_what_if", sdk.PurposeCurrentWhatIf.Valid()},
		{"outcome_allow", sdk.AccessOutcomeAllow.Valid()},
		{"outcome_deny", sdk.AccessOutcomeDeny.Valid()},
		{"outcome_indeterminate", sdk.AccessOutcomeIndeterminate.Valid()},
		{"disposition_allow", sdk.DispositionAllow.Valid()},
		{"disposition_deny", sdk.DispositionDeny.Valid()},
		{"disposition_ask", sdk.DispositionAsk.Valid()},
		{"disposition_modify", sdk.DispositionModify.Valid()},
		{"replay_complete", sdk.ReplayComplete.Valid()},
		{"replay_incomplete", sdk.ReplayIncomplete.Valid()},
		{"replay_unknown", sdk.ReplayUnknown.Valid()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.valid {
				t.Errorf("%s: Valid() = false, want true", tc.name)
			}
		})
	}
}

func TestAccessQuestionValidAndEffectiveSubjectTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		question    sdk.AccessQuestion
		wantValid   bool
		wantSubject string
	}{
		{
			name:        "zero_question_invalid",
			question:    sdk.AccessQuestion{},
			wantValid:   false,
			wantSubject: "",
		},
		{
			name: "missing_schema_version",
			question: sdk.AccessQuestion{
				ActorRef: "actor-1",
				Action:   "read",
			},
			wantValid:   false,
			wantSubject: "actor-1",
		},
		{
			name: "missing_action",
			question: sdk.AccessQuestion{
				SchemaVersion: sdk.AccessEvidenceSchemaVersion,
				ActorRef:      "actor-1",
				Action:        "   ",
			},
			wantValid:   false,
			wantSubject: "actor-1",
		},
		{
			name: "whitespace_subject_falls_back_to_actor",
			question: sdk.AccessQuestion{
				SchemaVersion: sdk.AccessEvidenceSchemaVersion,
				ActorRef:      "actor-1",
				SubjectRef:    "  \t ",
				Action:        "write",
			},
			wantValid:   true,
			wantSubject: "actor-1",
		},
		{
			name: "delegated_subject_overrides_actor",
			question: sdk.AccessQuestion{
				SchemaVersion: sdk.AccessEvidenceSchemaVersion,
				ActorRef:      "actor-1",
				SubjectRef:    "subject-2",
				Action:        "delete",
			},
			wantValid:   true,
			wantSubject: "subject-2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.question.Valid(); got != tc.wantValid {
				t.Errorf("Valid() = %v, want %v", got, tc.wantValid)
			}
			if got := tc.question.EffectiveSubject(); got != tc.wantSubject {
				t.Errorf("EffectiveSubject() = %q, want %q", got, tc.wantSubject)
			}
		})
	}
}

func TestAccessDependencyAndEnvelopeValidTable(t *testing.T) {
	t.Parallel()

	depCases := []struct {
		name string
		dep  sdk.AccessDependency
		want bool
	}{
		{
			name: "valid_policy_artifact",
			dep:  sdk.AccessDependency{Kind: sdk.DependencyPolicyArtifact, Ref: "art-1", Required: true},
			want: true,
		},
		{
			name: "valid_binding",
			dep:  sdk.AccessDependency{Kind: sdk.DependencyBinding, Ref: "bind-1"},
			want: true,
		},
		{
			name: "empty_kind",
			dep:  sdk.AccessDependency{Kind: " ", Ref: "ref-1"},
			want: false,
		},
		{
			name: "empty_ref",
			dep:  sdk.AccessDependency{Kind: sdk.DependencyRole, Ref: ""},
			want: false,
		},
	}
	for _, tc := range depCases {
		t.Run("dep/"+tc.name, func(t *testing.T) {
			if got := tc.dep.Valid(); got != tc.want {
				t.Errorf("AccessDependency.Valid() = %v, want %v", got, tc.want)
			}
		})
	}

	validTime := sdk.FormatEvidenceTime(time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC))
	envCases := []struct {
		name string
		env  sdk.AccessEvidenceEnvelope
		want bool
	}{
		{
			name: "complete_envelope",
			env: sdk.AccessEvidenceEnvelope{
				SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
				ProducerInstance: "prod-1",
				SourceEventID:    "evt-1",
				EventType:        sdk.EventTypePolicyArtifact,
				OccurredAt:       validTime,
			},
			want: true,
		},
		{
			name: "zero_schema_version",
			env: sdk.AccessEvidenceEnvelope{
				ProducerInstance: "prod-1",
				SourceEventID:    "evt-1",
				EventType:        sdk.EventTypePolicyArtifact,
				OccurredAt:       validTime,
			},
			want: false,
		},
		{
			name: "blank_producer",
			env: sdk.AccessEvidenceEnvelope{
				SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
				ProducerInstance: "  ",
				SourceEventID:    "evt-1",
				EventType:        sdk.EventTypePolicyArtifact,
				OccurredAt:       validTime,
			},
			want: false,
		},
		{
			name: "blank_source_event_id",
			env: sdk.AccessEvidenceEnvelope{
				SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
				ProducerInstance: "prod-1",
				SourceEventID:    "",
				EventType:        sdk.EventTypePolicyArtifact,
				OccurredAt:       validTime,
			},
			want: false,
		},
		{
			name: "blank_event_type",
			env: sdk.AccessEvidenceEnvelope{
				SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
				ProducerInstance: "prod-1",
				SourceEventID:    "evt-1",
				EventType:        " ",
				OccurredAt:       validTime,
			},
			want: false,
		},
		{
			name: "blank_occurred_at",
			env: sdk.AccessEvidenceEnvelope{
				SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
				ProducerInstance: "prod-1",
				SourceEventID:    "evt-1",
				EventType:        sdk.EventTypePolicyArtifact,
				OccurredAt:       "",
			},
			want: false,
		},
	}
	for _, tc := range envCases {
		t.Run("env/"+tc.name, func(t *testing.T) {
			if got := tc.env.Valid(); got != tc.want {
				t.Errorf("AccessEvidenceEnvelope.Valid() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRecordDigestErrorAndAllFamiliesTable(t *testing.T) {
	t.Parallel()

	ts := sdk.FormatEvidenceTime(time.Date(2026, 9, 10, 12, 30, 0, 500, time.UTC))
	makeEnv := func(et string) sdk.AccessEvidenceEnvelope {
		return sdk.AccessEvidenceEnvelope{
			SchemaVersion:    sdk.AccessEvidenceSchemaVersion,
			ProducerInstance: "collector-1",
			SourceEventID:    "evt-42",
			EventType:        et,
			AdapterVersion:   "1.0.0",
			OccurredAt:       ts,
		}
	}

	cases := []struct {
		name    string
		env     sdk.AccessEvidenceEnvelope
		content sdk.AccessEvidenceContent
		wantErr bool
	}{
		{
			name:    "nil_content_rejected",
			env:     makeEnv(sdk.EventTypePolicyArtifact),
			content: nil,
			wantErr: true,
		},
		{
			name:    "incomplete_envelope_rejected",
			env:     sdk.AccessEvidenceEnvelope{EventType: sdk.EventTypePolicyArtifact},
			content: sdk.PolicyArtifactContent{SchemaVersion: sdk.AccessEvidenceSchemaVersion},
			wantErr: true,
		},
		{
			name:    "mismatched_event_type_rejected",
			env:     makeEnv(sdk.EventTypeAuthorityTransition),
			content: sdk.PolicyArtifactContent{SchemaVersion: sdk.AccessEvidenceSchemaVersion},
			wantErr: true,
		},
		{
			name: "policy_artifact_family",
			env:  makeEnv(sdk.EventTypePolicyArtifact),
			content: sdk.PolicyArtifactContent{
				SchemaVersion:   sdk.AccessEvidenceSchemaVersion,
				AuthorityID:     "auth-1",
				Surface:         "cedar",
				Engine:          "cedar",
				ArtifactDigest:  sdk.ArtifactContentDigest([]byte("permit(principal, action, resource);")),
				DigestAlgorithm: sdk.ArtifactDigestAlgorithm,
				Origin:          sdk.OriginLocalAuthoritative,
				Availability:    sdk.AvailabilityRetained,
			},
			wantErr: false,
		},
		{
			name: "authority_transition_family",
			env:  makeEnv(sdk.EventTypeAuthorityTransition),
			content: sdk.AuthorityTransitionContent{
				SchemaVersion:        sdk.AccessEvidenceSchemaVersion,
				SubjectKind:          sdk.SubjectPolicyArtifact,
				SubjectRef:           "art-1",
				Transition:           sdk.TransitionActivate,
				EffectiveAt:          ts,
				KnownAt:              ts,
				ReasonCode:           "policy.activated",
				SnapshotCompleteness: sdk.SnapshotCompleteWithinScope,
			},
			wantErr: false,
		},
		{
			name: "authorization_decision_family",
			env:  makeEnv(sdk.EventTypeAuthorizationDecision),
			content: sdk.AuthorizationDecisionContent{
				SchemaVersion:      sdk.AccessEvidenceSchemaVersion,
				Purpose:            sdk.PurposeLiveAuthorization,
				Evaluator:          "cedar",
				EvaluatorVersion:   "3",
				Outcome:            sdk.AccessOutcomeAllow,
				ReasonCode:         "policy.allow",
				ReplayCompleteness: sdk.ReplayComplete,
				AuthorizationPoint: "gateway.preflight",
			},
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sdk.RecordDigest(tc.env, tc.content)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("RecordDigest() error = nil, want error (got digest %q)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("RecordDigest() unexpected error: %v", err)
			}
			if len(got) != 64 {
				t.Errorf("RecordDigest() len = %d, want 64 hex chars", len(got))
			}
		})
	}
}

func TestAccessInputsDigestNilEqualsEmptyAndStampPreservesPolicyVersion(t *testing.T) {
	t.Parallel()

	nilDigest, err := sdk.AccessInputsDigest(nil)
	if err != nil {
		t.Fatalf("AccessInputsDigest(nil): %v", err)
	}
	emptyDigest, err := sdk.AccessInputsDigest([]sdk.AccessDependency{})
	if err != nil {
		t.Fatalf("AccessInputsDigest(empty): %v", err)
	}
	if nilDigest != emptyDigest {
		t.Fatalf("nil digest %q != empty slice digest %q", nilDigest, emptyDigest)
	}

	// Non-required policy artifact is skipped when stamping PolicyVersionID;
	// an explicit PolicyVersionID is preserved unchanged.
	in := sdk.AuthorizationDecisionContent{
		PolicyVersionID: "explicit-version",
		Inputs: []sdk.AccessDependency{
			{Kind: sdk.DependencyPolicyArtifact, Ref: "optional-art", Required: false},
			{Kind: sdk.DependencyPolicyArtifact, Ref: "required-art", Required: true},
		},
	}
	stamped, err := sdk.StampDecisionReconstructionFields(in)
	if err != nil {
		t.Fatalf("StampDecisionReconstructionFields: %v", err)
	}
	if stamped.PolicyVersionID != "explicit-version" {
		t.Errorf("PolicyVersionID = %q, want explicit-version", stamped.PolicyVersionID)
	}
	if !stamped.PolicyVersionKnown() || !stamped.InputsDigestKnown() {
		t.Errorf("expected both reconstruction fields known: %+v", stamped)
	}
}
