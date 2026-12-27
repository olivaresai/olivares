// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/runtime/hostmetrics"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

func TestPermissionDeniedErrorMessagesAndUnwrapP25(t *testing.T) {
	emptyErr := forbiddenFor("", false)
	if !errors.Is(emptyErr, errForbidden) {
		t.Fatalf("expected forbiddenFor to unwrap to errForbidden, got %v", emptyErr)
	}
	if emptyErr.Error() != errForbidden.Error() {
		t.Fatalf("empty perm Error() = %q, want %q", emptyErr.Error(), errForbidden.Error())
	}

	serverErr := forbiddenFor(auth.PermSystemAdmin, true)
	pdServer, ok := serverErr.(permissionDenied)
	if !ok {
		t.Fatalf("expected permissionDenied, got %T", serverErr)
	}
	if pdServer.ClientMessage() != pdServer.Error() {
		t.Fatalf("ClientMessage() != Error(): %q vs %q", pdServer.ClientMessage(), pdServer.Error())
	}
	if !strings.Contains(serverErr.Error(), "superadmin") {
		t.Fatalf("expected server-wide refusal to mention superadmin, got %q", serverErr.Error())
	}

	unknownPermErr := forbiddenFor(auth.Permission("custom_p25:thing:unknown"), false)
	if !strings.Contains(unknownPermErr.Error(), "custom_p25:thing:unknown") {
		t.Fatalf("expected refusal to name permission, got %q", unknownPermErr.Error())
	}

	viewerPermErr := forbiddenFor(auth.Permission("agent:read"), false)
	if !strings.Contains(viewerPermErr.Error(), "viewer and above") {
		t.Fatalf("expected viewer-level refusal message, got %q", viewerPermErr.Error())
	}
}

func TestForbiddenForRouteAndRoleDenyHeldByMessagesP25(t *testing.T) {
	scopedErr := forbiddenForRoute(auth.Permission("agent:read"), false, auth.RouteMetadata{RequireScopedGrant: true})
	if !strings.Contains(scopedErr.Error(), "no built-in role reaches it by itself") {
		t.Fatalf("unexpected scoped-grant message: %q", scopedErr.Error())
	}

	floorErr := forbiddenForRoute(auth.Permission("agent:read"), false, auth.RouteMetadata{RBACMinimumRole: auth.RoleAdmin})
	if !strings.Contains(floorErr.Error(), "admin and above") {
		t.Fatalf("expected RBAC floor to raise minimum role to admin, got %q", floorErr.Error())
	}

	ownerFloorErr := forbiddenForRoute(auth.Permission("agent:read"), false, auth.RouteMetadata{RBACMinimumRole: auth.RoleOwner})
	if !strings.Contains(ownerFloorErr.Error(), "built-in role: owner") {
		t.Fatalf("expected owner-only floor message, got %q", ownerFloorErr.Error())
	}

	denyErr := permissionDenied{perm: auth.Permission("agent:write"), roleDeny: true}
	if !strings.Contains(denyErr.Error(), "denies you") {
		t.Fatalf("expected role-deny refusal message, got %q", denyErr.Error())
	}

	heldErr := permissionDenied{perm: auth.Permission("agent:write"), heldBy: auth.RoleEditor}
	if !strings.Contains(heldErr.Error(), "Your role (editor) includes it") {
		t.Fatalf("expected heldBy refusal message, got %q", heldErr.Error())
	}
}

func TestStatusForCoreSentinelsP25(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "business_audit", err: audit.ErrBusinessAudit, wantStatus: http.StatusNotImplemented, wantCode: "audit_export_unavailable"},
		{name: "checkpoint_key_unavailable", err: audit.ErrCheckpointKeyUnavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "checkpoint_key_unavailable"},
		{name: "session_idle_unavailable", err: ErrSessionIdleSettingsUnavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "session_idle_settings_unavailable"},
		{name: "tracing_unavailable", err: ErrTracingUnavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "tracing_unavailable"},
		{name: "host_metrics_unavailable", err: hostmetrics.ErrUnavailable, wantStatus: http.StatusNotImplemented, wantCode: "host_metrics_unavailable"},
		{name: "sso_provider_unavailable", err: auth.ErrSSOProviderUnavailable, wantStatus: http.StatusInternalServerError, wantCode: "sso_provider_unavailable"},
		{name: "unauthenticated", err: auth.ErrUnauthenticated, wantStatus: http.StatusUnauthorized, wantCode: "unauthenticated"},
		{name: "invalid_credentials", err: auth.ErrInvalidCredentials, wantStatus: http.StatusUnauthorized, wantCode: "unauthenticated"},
		{name: "sso_not_configured", err: auth.ErrSSONotConfigured, wantStatus: http.StatusNotImplemented, wantCode: "sso_not_configured"},
		{name: "federation_builder_unavailable", err: auth.ErrFederationBuilderUnavailable, wantStatus: http.StatusNotImplemented, wantCode: "sso_builder_unavailable"},
		{name: "addon_requires_license", err: license.ErrAddonRequiresLicense, wantStatus: http.StatusForbidden, wantCode: "addon_requires_license"},
		{name: "renewal_refused", err: license.ErrRenewalRefused, wantStatus: http.StatusForbidden, wantCode: "license_renewal_refused"},
		{name: "setup_token_unreadable", err: secure.ErrSetupTokenUnreadable, wantStatus: http.StatusServiceUnavailable, wantCode: "setup_token_unreadable"},
		{name: "tenant_suspended", err: store.ErrTenantSuspended, wantStatus: http.StatusLocked, wantCode: "tenant_suspended"},
		{name: "tenant_not_in_service", err: store.ErrTenantNotInService, wantStatus: http.StatusLocked, wantCode: "tenant_not_in_service"},
		{name: "legal_hold", err: store.ErrDispositionHeld, wantStatus: http.StatusLocked, wantCode: "legal_hold"},
		{name: "residency_violation", err: store.ErrResidencyViolation, wantStatus: http.StatusForbidden, wantCode: "residency_violation"},
		{name: "not_found", err: store.ErrNotFound, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "conflict", err: store.ErrConflict, wantStatus: http.StatusConflict, wantCode: "conflict"},
		{name: "not_leader", err: store.ErrNotLeader, wantStatus: http.StatusServiceUnavailable, wantCode: "not_leader"},
		{name: "audit_spool_full", err: store.ErrAuditSpoolFull, wantStatus: http.StatusServiceUnavailable, wantCode: "audit_spool_full"},
		{name: "request_body_too_large", err: errRequestBodyTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantCode: "request_body_too_large"},
		{name: "bad_request", err: errBadRequest, wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "tenant_required", err: errTenantRequired, wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "setup_required", err: errSetupRequired, wantStatus: http.StatusConflict, wantCode: "setup_required"},
		{name: "enumeration_not_authoritative", err: store.ErrEnumerationNotAuthoritative, wantStatus: http.StatusNotImplemented, wantCode: "cross_tenant_admin_pool_not_configured"},
		{name: "internal_invariant", err: store.ErrTenantViolation, wantStatus: http.StatusInternalServerError, wantCode: "internal"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code := statusFor(fmt.Errorf("wrapped: %w", tc.err))
			if status != tc.wantStatus || code != tc.wantCode {
				t.Fatalf("statusFor(%s) = (%d, %q), want (%d, %q)", tc.name, status, code, tc.wantStatus, tc.wantCode)
			}
		})
	}
}

func TestStatusForRequestAbandonedContextP25(t *testing.T) {
	base, cancel := context.WithCancel(context.Background())
	ctx := auth.WithRequest(base)
	cancel()

	status, code := statusForRequest(ctx, fmt.Errorf("db query: %w", context.Canceled))
	if status != http.StatusRequestTimeout || code != "request_abandoned" {
		t.Fatalf("statusForRequest(canceled ctx, context.Canceled) = (%d, %q), want (%d, %q)",
			status, code, http.StatusRequestTimeout, "request_abandoned")
	}

	// An active request context with context.Canceled must not be classified as caller-abandoned.
	activeStatus, activeCode := statusForRequest(context.Background(), context.Canceled)
	if activeStatus != http.StatusInternalServerError || activeCode != "internal" {
		t.Fatalf("statusForRequest(active ctx, context.Canceled) = (%d, %q), want (%d, %q)",
			activeStatus, activeCode, http.StatusInternalServerError, "internal")
	}

	// DeadlineExceeded stays 500 internal even when the context deadline expired.
	dlStatus, dlCode := statusForRequest(ctx, context.DeadlineExceeded)
	if dlStatus != http.StatusInternalServerError || dlCode != "internal" {
		t.Fatalf("statusForRequest(DeadlineExceeded) = (%d, %q), want (%d, %q)",
			dlStatus, dlCode, http.StatusInternalServerError, "internal")
	}
}
