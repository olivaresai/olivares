// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"reflect"
	"sort"
	"time"

	"google.golang.org/grpc"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Test-only seams for the black-box api_test package.

// SwapRouteDeprecationsForTest replaces the package deprecation table and
// returns a restore func. Swap BEFORE building a Server: New indexes the table
// once (and an empty index keeps the middleware out of the chain entirely).
func SwapRouteDeprecationsForTest(list []RouteDeprecation) (restore func()) {
	old := routeDeprecations
	routeDeprecations = list
	return func() { routeDeprecations = old }
}

// RouteDeprecationsForTest exposes the real (production) deprecation table so
// the policy tests can hold every entry to the published windows.
func RouteDeprecationsForTest() []RouteDeprecation { return routeDeprecations }

// CanonicalRoutePatternForTest exposes the chi-pattern→spec-path mapping so the
// route-matching test compares routes exactly as the middleware will.
func CanonicalRoutePatternForTest(p string) string { return canonicalRoutePattern(p) }

// MinSupportWindowMonthsForTest exposes the tier windows so the policy test
// enforces the SAME declaration the docs commit to (no drifting copy).
func MinSupportWindowMonthsForTest(t StabilityTier) int { return t.minSupportWindowMonths() }

// LeaderGateStreamInterceptorForTest exposes the HA leader-routing stream
// interceptor so a test can drive a long-lived stream across a demotion without
// standing up a real collector (stage-2).
func (s *Server) LeaderGateStreamInterceptorForTest() grpc.StreamServerInterceptor {
	return s.grpcLeaderGateStreamInterceptor
}

// StatusForTest exposes the single REST/gRPC error mapper so the black-box tests can hold
// it to its contract directly. Going through a handler would test one route's plumbing;
// the property that matters is the MAPPING, which every route and both protocols share.
func StatusForTest(err error) (int, string) { return statusFor(err) }

// SetStallForTest shortens the gap an API request may leave between two body
// reads or two reply writes, so the stall guard can be shown in a test.
func (s *Server) SetStallForTest(d time.Duration) { s.stall = d }

// SetSSOAdmissionForTest sets the edition's last word on a completed sign-in, as the
// licensed build does before the first request.
func (s *Server) SetSSOAdmissionForTest(admit func(ctx context.Context, id auth.FederatedIdentity, ip string, sess model.AuthSession, resolved auth.ResolvedIdP) error) {
	s.ssoAdmission = admit
}

// HandleEntityUnderFloorForTest mounts an ungoverned entity route under an assurance floor.
// Only HandleSealedEntity hands that pair to handle, for a module's own row
// (RoutesAskingDisclosureUnderAFloorForTest); this one tests the order it runs in (the
// disclosure question, then the floor) on a core row, with nothing else of the governed door.
// A registrar that only records gets the plain entity route.
func HandleEntityUnderFloorForTest(reg RouteRegistrar, method, pattern string, perm auth.Permission, ref EntityRef, floor int, h ModuleHandler) {
	cr, mounts := reg.(chiRegistrar)
	if !mounts {
		reg.HandleEntity(method, pattern, perm, ref, h)
		return
	}
	cr.handle(method, pattern, perm, &ref, auth.RouteMetadata{MinimumAAL: floor}, ungovernedRoute, h)
}

// RoutesAskingDisclosureUnderAFloorForTest reads the engine's own record of its mounted
// module routes (routeDescriptors, filed by handle, the one function every door mounts
// through). both names the routes that ask a disclosure question (a denied-read
// permission on the entity reference or on one of its body kinds) and stand under an
// assurance floor; disclosure and floor count the routes that declare each.
func (s *Server) RoutesAskingDisclosureUnderAFloorForTest() (both []string, disclosure, floor int) {
	for key, d := range s.routeDescriptors {
		asks := false
		if d.entity != nil {
			asks = d.entity.DeniedReadPermission != ""
			for _, selected := range d.entity.BodyKinds {
				asks = asks || selected.DeniedReadPermission != ""
			}
		}
		if asks {
			disclosure++
		}
		if d.meta.MinimumAAL > 0 {
			floor++
		}
		if asks && d.meta.MinimumAAL > 0 {
			both = append(both, key)
		}
	}
	sort.Strings(both)
	return both, disclosure, floor
}

// RegistrarDoorsForTest names the exported methods of the registrar that mounts module
// routes: every door a module can register a route through.
func RegistrarDoorsForTest() []string {
	t := reflect.TypeOf(chiRegistrar{})
	doors := make([]string, 0, t.NumMethod())
	for i := 0; i < t.NumMethod(); i++ {
		doors = append(doors, t.Method(i).Name)
	}
	return doors
}

// SetStandingTimingForTest sets the standing watch's recheck and grace, and returns the
// restore.
func SetStandingTimingForTest(recheck, grace time.Duration) (restore func()) {
	r, g := standingRecheck, standingUnverifiedGrace
	standingRecheck, standingUnverifiedGrace = recheck, grace
	return func() { standingRecheck, standingUnverifiedGrace = r, g }
}

// SetStandingStoreForTest replaces what the standing watch asks the store; nil restores the
// authenticator.
func (s *Server) SetStandingStoreForTest(
	resolve func(context.Context, auth.PrincipalRef, model.TenantID) (auth.Principal, error),
	authenticate func(context.Context, string) (auth.Principal, error),
) {
	s.standingResolver, s.standingAuthenticator = resolve, authenticate
}

// NoteStandingTenantForTest is noteStandingTenant: a gRPC call naming its organization.
func NoteStandingTenantForTest(ctx context.Context, tenant model.TenantID) {
	noteStandingTenant(ctx, tenant)
}

// GRPCStreamAuthInterceptorForTest is the stream authentication interceptor.
func (s *Server) GRPCStreamAuthInterceptorForTest() grpc.StreamServerInterceptor {
	return s.grpcStreamAuthInterceptor
}

// ErrStandingLostForTest and ErrStandingUnverifiedForTest are the causes the watch ends a
// request with.
var (
	ErrStandingLostForTest       = ErrStandingLost
	ErrStandingUnverifiedForTest = ErrStandingUnverified
)

// InterruptedRunsSettledForTest is drInterruptedSettle having passed since this server found a
// run nobody finished.
func (s *Server) InterruptedRunsSettledForTest() {
	s.drSvc.scheduleOpMu.Lock()
	defer s.drSvc.scheduleOpMu.Unlock()
	s.drSvc.interruptedSeen = s.drSvc.interruptedSeen.Add(-drInterruptedSettle)
}
