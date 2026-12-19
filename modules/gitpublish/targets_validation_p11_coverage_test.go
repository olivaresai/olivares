// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestValidBranchAndValidPrefixP11(t *testing.T) {
	branchCases := []struct {
		branch string
		want   bool
	}{
		{"main", true},
		{"release/v1.0_rc-1", true},
		{"", false},
		{"/leading", false},
		{"trailing/", false},
		{"feat//double", false},
		{"feat..range", false},
		{"refs/heads/main.lock", false},
		{"bad branch", false},
		{"bad:ref", false},
	}
	for _, tc := range branchCases {
		if got := validBranch(tc.branch); got != tc.want {
			t.Errorf("validBranch(%q) = %v, want %v", tc.branch, got, tc.want)
		}
	}

	prefixCases := []struct {
		prefix string
		want   bool
	}{
		{"olivares/", true},
		{"olivares/bot/", true},
		{"", false},
		{"/", false},
		{"olivares", false},
		{"/olivares/", false},
		{"olivares//", false},
		{"olivares..x/", false},
		{"olivares.lock/", false},
	}
	for _, tc := range prefixCases {
		if got := validPrefix(tc.prefix); got != tc.want {
			t.Errorf("validPrefix(%q) = %v, want %v", tc.prefix, got, tc.want)
		}
	}
}

func TestPrefixOverlapsBaseP11(t *testing.T) {
	if !prefixOverlapsBase("olivares/", []string{"main", "olivares/release"}) {
		t.Fatalf("expected overlap for olivares/release under olivares/")
	}
	if prefixOverlapsBase("olivares/", []string{"main", "develop", "olivares-other"}) {
		t.Fatalf("unexpected overlap for non-matching bases")
	}
	if prefixOverlapsBase("olivares/", nil) {
		t.Fatalf("unexpected overlap for empty bases")
	}
}

func TestTargetFieldsProblemAndTargetInputProblemP11(t *testing.T) {
	if e := targetFieldsProblem("", []string{"main"}); e == nil || !strings.Contains(e.message, "push_prefix") {
		t.Fatalf("empty push_prefix: got %+v", e)
	}
	if e := targetFieldsProblem("no-slash", []string{"main"}); e == nil || !strings.Contains(e.message, "push_prefix") {
		t.Fatalf("invalid push_prefix: got %+v", e)
	}

	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("b%d", i)
	}
	if e := targetFieldsProblem("olivares/", tooMany); e == nil || !strings.Contains(e.message, "merge_bases") {
		t.Fatalf(">16 merge_bases: got %+v", e)
	}
	if e := targetFieldsProblem("olivares/", []string{"main", "bad..branch"}); e == nil || !strings.Contains(e.message, "merge_bases") {
		t.Fatalf("invalid branch in merge_bases: got %+v", e)
	}
	if e := targetFieldsProblem("olivares/", []string{"main", "a,b"}); e == nil || !strings.Contains(e.message, "merge_bases") {
		t.Fatalf("comma in merge_bases: got %+v", e)
	}
	if e := targetFieldsProblem("olivares/", []string{"main", "release/1.0"}); e != nil {
		t.Fatalf("valid fields returned error: %+v", e)
	}

	// targetInputProblem checks required identifiers before delegating to targetFieldsProblem.
	if e := targetInputProblem(TargetInput{}); e == nil || !strings.Contains(e.message, "workspace_id") {
		t.Fatalf("missing workspace: got %+v", e)
	}
	if e := targetInputProblem(TargetInput{Workspace: model.ID("ws-1")}); e == nil || !strings.Contains(e.message, "credential_binding_id") {
		t.Fatalf("missing credential_binding: got %+v", e)
	}
	if e := targetInputProblem(TargetInput{Workspace: model.ID("ws-1"), CredentialBinding: "cb-1"}); e == nil || !strings.Contains(e.message, "repository_binding_id") {
		t.Fatalf("missing repository_binding: got %+v", e)
	}
	if e := targetInputProblem(TargetInput{
		Workspace:         model.ID("ws-1"),
		CredentialBinding: "cb-1",
		RepositoryBinding: "rb-1",
		PushPrefix:        "olivares/",
		MergeBases:        []string{"main"},
	}); e != nil {
		t.Fatalf("valid TargetInput returned error: %+v", e)
	}
}

func TestTargetMetaAndStoreErrorMappingP11(t *testing.T) {
	meta := targetMeta(Target{
		Workspace:         model.ID("ws-9"),
		CredentialBinding: "cb-9",
		RepositoryBinding: "rb-9",
		PushPrefix:        "olivares/",
		MergeBases:        []string{"main", "release"},
		Version:           4,
	})
	if meta["workspace_id"] != "ws-9" || meta["credential_binding"] != "cb-9" || meta["repository_binding"] != "rb-9" {
		t.Fatalf("unexpected targetMeta ids: %#v", meta)
	}
	if meta["push_prefix"] != "olivares/" || meta["merge_bases"] != "main,release" || meta["version"] != "4" {
		t.Fatalf("unexpected targetMeta fields: %#v", meta)
	}

	if err := storeError(nil); err != nil {
		t.Fatalf("storeError(nil) = %v, want nil", err)
	}

	custom := refuse("custom_code", http.StatusTeapot)
	if got := storeError(fmt.Errorf("wrap: %w", custom)); got != custom {
		t.Fatalf("storeError(wrapped *Error) = %v, want %v", got, custom)
	}

	cases := []struct {
		name       string
		in         error
		wantCode   string
		wantStatus int
	}{
		{"not_found", store.ErrNotFound, "not_found", http.StatusNotFound},
		{"tenant_violation", store.ErrTenantViolation, "not_found", http.StatusNotFound},
		{"workspace_confinement", store.ErrWorkspaceConfinement, "not_found", http.StatusNotFound},
		{"conflict", store.ErrConflict, "version_conflict", http.StatusConflict},
		{"route_denied", auth.ErrRouteDenied, "not_found", http.StatusNotFound},
		{"route_undecided", auth.ErrRouteUndecided, "auth" + "ority_unavailable", http.StatusServiceUnavailable},
		{"generic", errors.New("boom"), "auth" + "ority_unavailable", http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ge *Error
			if err := storeError(tc.in); !errors.As(err, &ge) || ge.Code != tc.wantCode || ge.Status != tc.wantStatus {
				t.Fatalf("storeError(%s) = %#v, want (%q, %d)", tc.name, err, tc.wantCode, tc.wantStatus)
			}
		})
	}
}
