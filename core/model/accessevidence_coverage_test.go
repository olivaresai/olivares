// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestAccessEvidenceMetaEnvelopeAndKeyCoverage(t *testing.T) {
	occurred := NewTimestamp(time.Date(2026, 6, 15, 12, 30, 45, 123456789, time.UTC))
	recorded := NewTimestamp(time.Date(2026, 6, 15, 12, 31, 0, 0, time.UTC))
	meta := AccessEvidenceMeta{
		SchemaVersion:    2,
		ProducerInstance: "inst-alpha",
		SourceEventID:    "evt-001",
		EventType:        "authorization.decision",
		AdapterVersion:   "1.2.3",
		OccurredAt:       occurred,
		RecordedAt:       recorded,
		RecordDigest:     "deadbeef",
		LedgerRef:        "cafebabe",
	}

	env := meta.Envelope()
	if env.SchemaVersion != 2 {
		t.Fatalf("SchemaVersion = %d, want 2", env.SchemaVersion)
	}
	if env.ProducerInstance != "inst-alpha" || env.SourceEventID != "evt-001" || env.EventType != "authorization.decision" {
		t.Fatalf("unexpected envelope identity: %+v", env)
	}
	if env.AdapterVersion != "1.2.3" || env.OccurredAt != occurred.String() {
		t.Fatalf("unexpected envelope metadata: %+v", env)
	}

	key := meta.Key()
	wantKey := AccessEvidenceKey{
		ProducerInstance: "inst-alpha",
		SourceEventID:    "evt-001",
		EventType:        "authorization.decision",
	}
	if key != wantKey {
		t.Fatalf("Key() = %+v, want %+v", key, wantKey)
	}
}

func TestPolicyArtifactReconstructibleCoverage(t *testing.T) {
	cases := []struct {
		name string
		av   sdk.ArtifactAvailability
		want bool
	}{
		{"retained", sdk.AvailabilityRetained, true},
		{"external_retained", sdk.AvailabilityExternalRetained, false},
		{"external_restricted", sdk.AvailabilityExternalRestricted, false},
		{"absent", sdk.AvailabilityAbsent, false},
		{"zero", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pa := PolicyArtifact{Artifact: sdk.PolicyArtifactContent{Availability: tc.av}}
			if got := pa.Reconstructible(); got != tc.want {
				t.Fatalf("Reconstructible(%q) = %v, want %v", tc.av, got, tc.want)
			}
		})
	}
}

func TestAuthorizationDecisionKnownPredicatesCoverage(t *testing.T) {
	cases := []struct {
		name          string
		policyVersion string
		inputsDigest  string
		wantPolicyVer bool
		wantInputsDig bool
	}{
		{"empty", "", "", false, false},
		{"whitespace", "   ", "\t\n", false, false},
		{"policy_only", "cedar:42", "", true, false},
		{"digest_only", "", "sha256:abc", false, true},
		{"both", "cedar:42", "sha256:abc", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := AuthorizationDecision{
				Decision: sdk.AuthorizationDecisionContent{
					PolicyVersionID: tc.policyVersion,
					InputsDigest:    tc.inputsDigest,
				},
			}
			if got := d.PolicyVersionKnown(); got != tc.wantPolicyVer {
				t.Fatalf("PolicyVersionKnown() = %v, want %v", got, tc.wantPolicyVer)
			}
			if got := d.InputsDigestKnown(); got != tc.wantInputsDig {
				t.Fatalf("InputsDigestKnown() = %v, want %v", got, tc.wantInputsDig)
			}
		})
	}
}

func TestAccessEvidenceCompletenessVerdictsCoverage(t *testing.T) {
	cases := []struct {
		name      string
		claimed   sdk.ReplayCompleteness
		resolved  sdk.ReplayCompleteness
		wantRecon bool
		wantOver  bool
	}{
		{"complete_and_resolved", sdk.ReplayComplete, sdk.ReplayComplete, true, false},
		{"overclaimed_incomplete", sdk.ReplayComplete, sdk.ReplayIncomplete, false, true},
		{"overclaimed_unknown", sdk.ReplayComplete, sdk.ReplayUnknown, false, true},
		{"incomplete_honest", sdk.ReplayIncomplete, sdk.ReplayIncomplete, false, false},
		{"unknown_resolved_complete", sdk.ReplayUnknown, sdk.ReplayComplete, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := AccessEvidenceCompleteness{Claimed: tc.claimed, Resolved: tc.resolved}
			if got := c.Reconstructible(); got != tc.wantRecon {
				t.Fatalf("Reconstructible() = %v, want %v", got, tc.wantRecon)
			}
			if got := c.Overclaimed(); got != tc.wantOver {
				t.Fatalf("Overclaimed() = %v, want %v", got, tc.wantOver)
			}
		})
	}
}

func TestGovernanceRevisionRefDeclaredAndCompleteCoverage(t *testing.T) {
	cases := []struct {
		name         string
		ref          GovernanceRevisionRef
		wantDeclared bool
		wantComplete bool
	}{
		{"zero", GovernanceRevisionRef{}, false, false},
		{"whitespace_only", GovernanceRevisionRef{Surface: "   ", Revision: 0}, false, false},
		{"surface_only", GovernanceRevisionRef{Surface: "cedar", Revision: 0}, true, false},
		{"negative_revision", GovernanceRevisionRef{Surface: "cedar", Revision: -1}, true, false},
		{"revision_only", GovernanceRevisionRef{Surface: "", Revision: 3}, true, false},
		{"complete", GovernanceRevisionRef{Surface: "managed-settings", Revision: 1}, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ref.Declared(); got != tc.wantDeclared {
				t.Fatalf("Declared() = %v, want %v", got, tc.wantDeclared)
			}
			if got := tc.ref.Complete(); got != tc.wantComplete {
				t.Fatalf("Complete() = %v, want %v", got, tc.wantComplete)
			}
		})
	}
}

func TestAccessEvidenceKindConstantsAndLimitCoverage(t *testing.T) {
	kinds := []Kind{
		PolicyArtifactKind,
		AuthorityTransitionKind,
		ActionObservationKind,
		AuthorizationDecisionKind,
	}
	seen := make(map[Kind]bool, len(kinds))
	for _, k := range kinds {
		if !k.Valid() {
			t.Fatalf("kind %q should be valid", k)
		}
		if seen[k] {
			t.Fatalf("duplicate kind %q", k)
		}
		seen[k] = true
	}
	if MaxPolicyArtifactBytes != 256<<10 {
		t.Fatalf("MaxPolicyArtifactBytes = %d, want %d", MaxPolicyArtifactBytes, 256<<10)
	}
}
