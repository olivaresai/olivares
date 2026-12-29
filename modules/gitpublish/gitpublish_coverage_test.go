// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

func TestErrorConstructorsAndAuthMappingCoverage(t *testing.T) {
	t.Parallel()

	inv := invalidField("branch", "must not be empty")
	if inv.Code != errInvalid.Code || inv.Status != http.StatusBadRequest || inv.message != "branch must not be empty" {
		t.Fatalf("invalidField() = %+v", inv)
	}
	if got := inv.Error(); got != "gitpublish: invalid_request" {
		t.Fatalf("Error() = %q, want gitpublish: invalid_request", got)
	}

	rootCause := errors.New("dial timeout")
	inc := incomplete(rootCause)
	if inc.Code != "lookup_incomplete" || inc.Status != http.StatusServiceUnavailable || !errors.Is(inc.cause, rootCause) {
		t.Fatalf("incomplete() = %+v", inc)
	}

	copyWithID := withIntent(errNotFound, model.ID("int-99"))
	if copyWithID.Intent != "int-99" || errNotFound.Intent != "" {
		t.Fatalf("withIntent() mutated sentinel or missed ID: copy=%+v orig=%+v", copyWithID, errNotFound)
	}

	authCases := []struct {
		name       string
		err        error
		wantCode   string
		wantStatus int
	}{
		{name: "rights_data_unavailable", err: auth.ErrRightsDataUnavailable, wantCode: "rights_data_unavailable", wantStatus: http.StatusServiceUnavailable},
		{name: "step_up_policy_unavailable", err: auth.ErrStepUpPolicyUnavailable, wantCode: "policy_unavailable", wantStatus: http.StatusServiceUnavailable},
		{name: "step_up_required", err: auth.ErrStepUpRequired, wantCode: "step_up_required", wantStatus: http.StatusForbidden},
		{name: "scoped_grant_required", err: auth.ErrScopedGrantRequired, wantCode: "scoped_grant_required", wantStatus: http.StatusForbidden},
		{name: "route_denied_concealed_as_not_found", err: auth.ErrRouteDenied, wantCode: "not_found", wantStatus: http.StatusNotFound},
		{name: "context_canceled", err: context.Canceled, wantCode: "authority_expired", wantStatus: http.StatusServiceUnavailable},
		{name: "context_deadline", err: context.DeadlineExceeded, wantCode: "authority_expired", wantStatus: http.StatusServiceUnavailable},
		{name: "fallback_unavailable", err: errors.New("unexpected"), wantCode: "authority_unavailable", wantStatus: http.StatusServiceUnavailable},
	}
	for _, tc := range authCases {
		t.Run("authError/"+tc.name, func(t *testing.T) {
			t.Parallel()
			got := authError(tc.err)
			if got.Code != tc.wantCode || got.Status != tc.wantStatus {
				t.Fatalf("authError(%v) = (%q, %d), want (%q, %d)", tc.err, got.Code, got.Status, tc.wantCode, tc.wantStatus)
			}
		})
	}

	hostCases := []struct {
		name string
		err  error
		want string
	}{
		{name: "direct_host_error", err: &gp.HostError{Status: 429, Code: "rate_limited"}, want: "rate_limited"},
		{name: "wrapped_host_error", err: fmt.Errorf("push failed: %w", &gp.HostError{Status: 422, Code: "non_fast_forward"}), want: "non_fast_forward"},
		{name: "non_host_error", err: errors.New("boom"), want: "unavailable"},
		{name: "nil_error", err: nil, want: "unavailable"},
	}
	for _, tc := range hostCases {
		t.Run("hostCode/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if got := hostCode(tc.err); got != tc.want {
				t.Fatalf("hostCode(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestRecordHelpersAndTargetFromCoverage(t *testing.T) {
	t.Parallel()

	if got := ts(time.Time{}); got != "" {
		t.Fatalf("ts(zero) = %q, want empty", got)
	}
	sampleTime := time.Date(2026, 7, 15, 14, 30, 5, 123000000, time.UTC)
	if parsed := parseTS(ts(sampleTime)); !parsed.Equal(sampleTime) {
		t.Fatalf("parseTS(ts(%v)) = %v", sampleTime, parsed)
	}
	if !parseTS("not-a-time").IsZero() {
		t.Fatalf("parseTS(invalid) should return zero time")
	}

	if nullable("") != nil {
		t.Fatalf("nullable(\"\") != nil")
	}
	if nullable("val") != "val" {
		t.Fatalf("nullable(\"val\") != \"val\"")
	}

	if nullableInt(nil) != nil {
		t.Fatalf("nullableInt(nil) != nil")
	}
	n := int64(4200)
	if nullableInt(&n) != int64(4200) {
		t.Fatalf("nullableInt(&4200) != 4200")
	}

	if recordIntPtr(model.Record{}, "missing") != nil {
		t.Fatalf("recordIntPtr(missing) != nil")
	}
	if got := recordIntPtr(model.Record{"cost": int64(99)}, "cost"); got == nil || *got != 99 {
		t.Fatalf("recordIntPtr(cost) = %v, want 99", got)
	}

	adminTarget := targetFrom(model.Record{
		model.ColID:          "tgt-1",
		"workspace_id":       "ws-1",
		"credential_binding": "cred-1",
		"repository_binding": "repo-1",
		"push_prefix":        "agent/",
		"merge_bases":        "main,release",
		model.ColVersion:     int64(3),
	})
	if adminTarget.ID != "tgt-1" || adminTarget.Folder != "" || !reflect.DeepEqual(adminTarget.MergeBases, []string{"main", "release"}) {
		t.Fatalf("targetFrom(admin) = %+v", adminTarget)
	}

	folderTarget := targetFrom(model.Record{
		model.ColID:  "fld-7",
		"folder_ref": "/repo/app",
	})
	if folderTarget.Folder != "fld-7" || folderTarget.MergeBases != nil {
		t.Fatalf("targetFrom(folder) = %+v", folderTarget)
	}
}

func TestIntentRecordRoundTripCoverage(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 15, 16, 0, 0, 0, time.UTC)
	cost := int64(1500)
	orig := Intent{
		ID:                "int-1",
		Target:            "tgt-1",
		Workspace:         "ws-1",
		TargetVersion:     2,
		CredentialBinding: "cred-1",
		CredentialVersion: 1,
		RepositoryBinding: "repo-1",
		RepositoryVersion: 4,
		RepoID:            "org/app",
		Effect:            effectPullRequest,
		OperationID:       "op-1",
		ScopeKey:          "scope-1",
		Digest:            "sha256:abc",
		SubjectActor:      "user:alice",
		SubjectActorKind:  "user",
		SubjectUser:       "alice",
		AgentIdentity:     "agent-1",
		AuthorizedBy:      "admin:bob",
		Attempt:           2,
		State:             StateApplied,
		Reason:            "ok",
		Receipt:           ReceiptCaused,
		Requested: Requested{
			Ref:            "refs/heads/feat",
			HeadRef:        "feat",
			Base:           "main",
			Title:          "Add feature",
			Number:         12,
			CostMicroUSD:   &cost,
			PullRequestURL: "https://example.invalid/pr/12",
		},
		Observed: Observed{
			Present: true,
			SHA:     "deadbeef",
			Number:  12,
			Source:  "host_read",
			At:      now,
		},
		ContentMatch: true,
		Acknowledged: Acknowledged{
			Acknowledged: true,
			Status:       http.StatusCreated,
			RequestID:    "req-1",
			At:           now,
		},
		ClaimedAt:        now,
		DispatchDeadline: now.Add(time.Minute),
		Proposal:         Proposal{SessionRun: "run-7", Workspace: "ws-1", Approval: "apr-3"},
		SessionRun:       "run-7",
		Version:          5,
	}

	rec := orig.record()
	got := intentFrom(rec)
	if !reflect.DeepEqual(got, orig) {
		t.Fatalf("intentFrom(orig.record()) mismatch:\ngot:  %+v\nwant: %+v", got, orig)
	}

	// Legacy record without session_run falls back to proposal_session_run.
	legacyRec := model.Record{
		"workspace_id":         "ws-legacy",
		"proposal_session_run": "run-legacy",
		"proposal_approval":    "apr-legacy",
	}
	legacy := intentFrom(legacyRec)
	if legacy.SessionRun != "run-legacy" || legacy.Proposal.SessionRun != "run-legacy" {
		t.Fatalf("intentFrom(legacy) = %+v, want SessionRun=run-legacy", legacy)
	}

	// Intent without ID omits id/version keys from record.
	unsaved := (Intent{Effect: effectPush}).record()
	if _, hasID := unsaved[model.ColID]; hasID {
		t.Fatalf("unsaved Intent.record() unexpectedly included %q", model.ColID)
	}
}

func TestModuleLifecycleAndEqCoverage(t *testing.T) {
	t.Parallel()

	m := &Module{}
	desc := m.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeModule || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if err := m.Init(context.Background(), nil); err != nil {
		t.Fatalf("Init() = %v", err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start() = %v", err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() = %v", err)
	}
	if f := eq("state", StateApplied); f.Column != "state" || f.Op != model.OpEq || f.Value != StateApplied {
		t.Fatalf("eq() = %+v", f)
	}
}
