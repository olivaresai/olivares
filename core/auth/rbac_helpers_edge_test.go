// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

type edgeScopedFunc func(context.Context, Request) (ScopedDecision, error)

func (f edgeScopedFunc) Scoped(ctx context.Context, req Request) (ScopedDecision, error) {
	return f(ctx, req)
}

type edgeEvalFunc func(context.Context, Request) (Decision, error)

func (f edgeEvalFunc) Evaluate(ctx context.Context, req Request) (Decision, error) {
	return f(ctx, req)
}

func TestRoleRankCoversAndPermissionInvariants(t *testing.T) {
	t.Run("IsRole and RoleRank ordering", func(t *testing.T) {
		prevRank := 0
		for _, r := range BuiltinRoles {
			if !IsRole(r) {
				t.Fatalf("IsRole(%q) = false, want true", r)
			}
			rank := RoleRank(r)
			if rank <= prevRank {
				t.Fatalf("RoleRank(%q) = %d not strictly greater than %d", r, rank, prevRank)
			}
			prevRank = rank
		}
		if IsRole("custom") || RoleRank("custom") != 0 || IsRole("") || RoleRank("") != 0 {
			t.Fatal("unknown role must not be recognized or ranked")
		}
	})

	t.Run("RoleCovers enforces member-viewer non-linearity", func(t *testing.T) {
		cases := []struct {
			role  string
			other string
			want  bool
		}{
			{role: RoleOwner, other: RoleAdmin, want: true},
			{role: RoleOwner, other: RoleOwner, want: true},
			{role: RoleAdmin, other: RoleOwner, want: false},
			{role: RoleEditor, other: RoleMember, want: true},
			{role: RoleEditor, other: RoleViewer, want: true},
			// Member outranks viewer numerically, yet holds no viewer governance reads.
			{role: RoleMember, other: RoleViewer, want: false},
			{role: RoleViewer, other: RoleMember, want: false},
			{role: RoleMember, other: RoleMember, want: true},
			{role: RoleViewer, other: RoleViewer, want: true},
			{role: RoleViewer, other: "unknown", want: true},
		}
		for _, tc := range cases {
			if got := RoleCovers(tc.role, tc.other); got != tc.want {
				t.Fatalf("RoleCovers(%q, %q) = %v, want %v", tc.role, tc.other, got, tc.want)
			}
		}
	})

	t.Run("Permission parsing methods", func(t *testing.T) {
		cases := []struct {
			perm     Permission
			verb     string
			resource string
			isModule bool
		}{
			{perm: "agent:read", verb: VerbRead, resource: "agent", isModule: false},
			{perm: "governance:policy:write", verb: VerbWrite, resource: "policy", isModule: true},
			{perm: "a:b:c:admin", verb: VerbAdmin, resource: "c", isModule: true},
			{perm: "bare", verb: "", resource: "", isModule: false},
		}
		for _, tc := range cases {
			if tc.perm.Verb() != tc.verb || tc.perm.Resource() != tc.resource || tc.perm.IsModule() != tc.isModule {
				t.Fatalf("Permission(%q) = (verb=%q resource=%q module=%v), want (%q, %q, %v)",
					tc.perm, tc.perm.Verb(), tc.perm.Resource(), tc.perm.IsModule(),
					tc.verb, tc.resource, tc.isModule)
			}
		}
	})

	t.Run("RoleGrants enforces security boundaries", func(t *testing.T) {
		// System admin is never granted by any tenant role.
		for _, r := range BuiltinRoles {
			if RoleGrants(r, PermSystemAdmin) {
				t.Fatalf("RoleGrants(%q, %q) = true, want false", r, PermSystemAdmin)
			}
		}
		// Privileged reads are gated to editor and above, never viewer.
		for _, p := range PrivilegedReadPerms() {
			if RoleGrants(RoleViewer, p) {
				t.Fatalf("viewer must not hold privileged read %q", p)
			}
			if !RoleGrants(RoleEditor, p) || !RoleGrants(RoleAdmin, p) || !RoleGrants(RoleOwner, p) {
				t.Fatalf("editor/admin/owner must hold privileged read %q", p)
			}
		}
		// Admin reads are gated to admin and owner, never viewer/member/editor.
		for _, p := range AdminReadPerms() {
			for _, lower := range []string{RoleViewer, RoleMember, RoleEditor} {
				if RoleGrants(lower, p) {
					t.Fatalf("%s must not hold admin read %q", lower, p)
				}
			}
			if !RoleGrants(RoleAdmin, p) || !RoleGrants(RoleOwner, p) {
				t.Fatalf("admin/owner must hold admin read %q", p)
			}
		}
		// Member holds no core permissions and no terminal/git writes.
		if RoleGrants(RoleMember, "agent:read") || RoleGrants(RoleMember, "sessions:terminal:write") || RoleGrants(RoleMember, "sessions:git:write") {
			t.Fatal("member must not hold core or terminal/git permissions")
		}
		if !RoleGrants(RoleMember, "sessions:run:write") {
			t.Fatal("member must hold sessions:run:write")
		}
		// ConfinementRemoves includes the organization's reads and refused session collection writes.
		for _, p := range []Permission{"accessgraph:read", "accessmap:graph:read", "accessmap:drift:read", "authz:read", "audit:read", "token:read"} {
			if !IsOrganizationWideRead(p) || !ConfinementRemoves(p) {
				t.Fatalf("expected %q to be removed under confinement", p)
			}
		}
		for _, p := range []Permission{"sessions:profile:write", "sessions:provider:admin"} {
			if IsOrganizationWideRead(p) || !ConfinementRemoves(p) {
				t.Fatalf("expected %q to be confinement-refused (not a read of the organization)", p)
			}
		}
		if ConfinementRemoves("agent:read") {
			t.Fatal("ordinary agent:read must not be removed by confinement")
		}
	})
}

func TestGrantExpiryPolicyParsingAndResolution(t *testing.T) {
	t.Run("parseGrantExpiryPolicy table", func(t *testing.T) {
		cases := []struct {
			name    string
			spec    map[string]any
			want    GrantExpiryPolicy
			wantErr string
		}{
			{
				name: "empty spec yields zero policy",
				spec: map[string]any{},
				want: GrantExpiryPolicy{},
			},
			{
				name: "valid default and maximum at upper bound",
				spec: map[string]any{"default_seconds": 3600, "maximum_seconds": maxGrantExpirySeconds},
				want: GrantExpiryPolicy{Default: time.Hour, Maximum: time.Duration(maxGrantExpirySeconds) * time.Second},
			},
			{
				name: "default without maximum is allowed",
				spec: map[string]any{"default_seconds": 600, "maximum_seconds": 0},
				want: GrantExpiryPolicy{Default: 10 * time.Minute},
			},
			{
				name:    "negative default rejected",
				spec:    map[string]any{"default_seconds": -1},
				wantErr: "between 0 and 31536000",
			},
			{
				name:    "maximum above one year rejected",
				spec:    map[string]any{"maximum_seconds": maxGrantExpirySeconds + 1},
				wantErr: "between 0 and 31536000",
			},
			{
				name:    "default exceeding nonzero maximum rejected",
				spec:    map[string]any{"default_seconds": 7200, "maximum_seconds": 3600},
				wantErr: "exceeds its maximum",
			},
			{
				name:    "non-integer type rejected",
				spec:    map[string]any{"default_seconds": "1h"},
				wantErr: "invalid grant_expiry policy",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := parseGrantExpiryPolicy(tc.spec)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("parseGrantExpiryPolicy() err = %v, want substring %q", err, tc.wantErr)
					}
					return
				}
				if err != nil || got != tc.want {
					t.Fatalf("parseGrantExpiryPolicy() = (%+v, %v), want (%+v, nil)", got, err, tc.want)
				}
			})
		}
	})

	t.Run("ResolveGrantExpiry table", func(t *testing.T) {
		now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
		cases := []struct {
			name    string
			raw     string
			policy  GrantExpiryPolicy
			want    string
			wantErr string
		}{
			{
				name:   "empty raw with zero policy yields no expiry",
				raw:    "  ",
				policy: GrantExpiryPolicy{},
				want:   "",
			},
			{
				name:   "empty raw with default policy applies default",
				raw:    "",
				policy: GrantExpiryPolicy{Default: 2 * time.Hour, Maximum: 24 * time.Hour},
				want:   model.NewTimestamp(now.Add(2 * time.Hour)).String(),
			},
			{
				name:    "empty raw with zero default and nonzero maximum refused",
				raw:     "",
				policy:  GrantExpiryPolicy{Maximum: 24 * time.Hour},
				wantErr: "expires_at is required",
			},
			{
				name:    "malformed RFC3339 refused",
				raw:     "2026-10-02",
				policy:  GrantExpiryPolicy{},
				wantErr: "RFC3339",
			},
			{
				name:    "timestamp equal to now refused",
				raw:     now.Format(time.RFC3339),
				policy:  GrantExpiryPolicy{},
				wantErr: "must be in the future",
			},
			{
				name:    "timestamp in past refused",
				raw:     now.Add(-time.Minute).Format(time.RFC3339),
				policy:  GrantExpiryPolicy{},
				wantErr: "must be in the future",
			},
			{
				name:    "timestamp exceeding maximum refused",
				raw:     now.Add(2*time.Hour + time.Second).Format(time.RFC3339),
				policy:  GrantExpiryPolicy{Maximum: 2 * time.Hour},
				wantErr: "exceeds the tenant maximum",
			},
			{
				name:   "timestamp exactly at maximum accepted and canonicalized to UTC",
				raw:    " 2026-10-01T16:00:00+02:00 ",
				policy: GrantExpiryPolicy{Maximum: 2 * time.Hour},
				want:   model.NewTimestamp(now.Add(2 * time.Hour)).String(),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := ResolveGrantExpiry(tc.raw, now, tc.policy)
				if tc.wantErr != "" {
					var reqErr *GrantExpiryRequestError
					if !errors.As(err, &reqErr) || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("ResolveGrantExpiry() err = %v (%T), want *GrantExpiryRequestError containing %q", err, err, tc.wantErr)
					}
					return
				}
				if err != nil || got != tc.want {
					t.Fatalf("ResolveGrantExpiry() = (%q, %v), want (%q, nil)", got, err, tc.want)
				}
			})
		}
	})
}

func TestPrincipalForAskNarrowingAndGuards(t *testing.T) {
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	userID := model.NewID()
	credID := model.NewID()

	member := newPrincipal(KindUser, userID, credID, false, "Alice", map[model.TenantID]string{
		t1: RoleEditor,
		t2: RoleOwner,
	}, nil).withCredentialRef(3)

	t.Run("ForAsk strips admin permissions, credential ref, and other tenants", func(t *testing.T) {
		ask, err := member.ForAsk(t1, "agent:read", "agent:admin", PermSystemAdmin, "sessions:run:read")
		if err != nil {
			t.Fatalf("ForAsk: %v", err)
		}
		if !ask.IsAskOrigin() || !ask.IsPurposeRestricted() {
			t.Fatalf("ask flags = (askOrigin=%v restricted=%v), want both true", ask.IsAskOrigin(), ask.IsPurposeRestricted())
		}
		if _, hasRef := ask.Ref(); hasRef {
			t.Fatal("Ask principal must not retain credentialRef")
		}
		if ask.SessionScope() != t1 || ask.IsMember(t2) {
			t.Fatalf("Ask scope = %q, IsMember(t2) = %v; must be confined to t1 only", ask.SessionScope(), ask.IsMember(t2))
		}
		perms, ok := ask.PurposePermissionsIn(t1)
		if !ok || len(perms) != 2 || perms[0] != "agent:read" || perms[1] != "sessions:run:read" {
			t.Fatalf("PurposePermissionsIn = (%v, %v), want [agent:read sessions:run:read]", perms, ok)
		}

		// Authorizer must enforce the Ask ceiling even if a scoped engine returns EffectGrant.
		az := NewAuthorizer(nil, WithScopedGrants(edgeScopedFunc(func(context.Context, Request) (ScopedDecision, error) {
			return ScopedDecision{Effect: EffectGrant, Reason: "broad grant"}, nil
		})))
		if dec := az.Authorize(context.Background(), Request{Principal: ask, Permission: "agent:read", Tenant: t1}); !dec.Allow {
			t.Fatalf("Ask allowed permission denied: %+v", dec)
		}
		if dec := az.Authorize(context.Background(), Request{Principal: ask, Permission: "agent:write", Tenant: t1}); dec.Allow {
			t.Fatalf("Ask ceiling bypassed by scoped grant: %+v", dec)
		}
		if dec := az.Authorize(context.Background(), Request{Principal: ask, Permission: "agent:admin", Tenant: t1}); dec.Allow {
			t.Fatalf("Ask admin permission must stay stripped and denied: %+v", dec)
		}
	})

	t.Run("superadmin without direct membership enters target tenant as scoped owner", func(t *testing.T) {
		sa := newPrincipal(KindUser, userID, credID, true, "Super", nil, nil)
		ask, err := sa.ForAsk(t1, "agent:read")
		if err != nil {
			t.Fatalf("superadmin ForAsk: %v", err)
		}
		if ask.Superadmin {
			t.Fatal("Ask principal must clear account-wide Superadmin flag")
		}
		if role, ok := ask.RoleIn(t1); !ok || role != RoleOwner {
			t.Fatalf("superadmin Ask RoleIn(t1) = (%q, %v), want (owner, true)", role, ok)
		}
	})

	t.Run("ForAsk rejects ineligible principals and tenants", func(t *testing.T) {
		localOp, err := NewLocalOperator(LocalOperator{Subject: "ops", Via: "cli:test", Reason: "check"})
		if err != nil {
			t.Fatal(err)
		}
		excluded := member
		excluded.excluded = map[model.TenantID]struct{}{t1: {}}
		withSessionID := member
		withSessionID.SessionIdentity = "sid-1"
		alreadyRestricted := member.withRestrictedPermissions(t1, "agent:read")
		noUserID := member
		noUserID.UserID = ""
		nonMember := newPrincipal(KindUser, userID, credID, false, "Bob", map[model.TenantID]string{t2: RoleViewer}, nil)

		cases := []struct {
			name   string
			p      Principal
			tenant model.TenantID
		}{
			{name: "zero tenant", p: member, tenant: ""},
			{name: "system tenant", p: member, tenant: model.SystemTenantID},
			{name: "zero user id", p: noUserID, tenant: t1},
			{name: "local operator", p: localOp, tenant: t1},
			{name: "session identity bound", p: withSessionID, tenant: t1},
			{name: "already purpose restricted", p: alreadyRestricted, tenant: t1},
			{name: "excluded from tenant", p: excluded, tenant: t1},
			{name: "not a member of tenant", p: nonMember, tenant: t1},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := tc.p.ForAsk(tc.tenant, "agent:read"); !errors.Is(err, ErrUnauthenticated) {
					t.Fatalf("ForAsk(%s) err = %v, want ErrUnauthenticated", tc.name, err)
				}
			})
		}
	})
}

func TestLocalOperatorAndSystemOperatorAttribution(t *testing.T) {
	t.Run("NewLocalOperator validation table", func(t *testing.T) {
		longStr := strings.Repeat("a", maxLocalField+1)
		cases := []struct {
			name    string
			op      LocalOperator
			wantErr error
			wantSub string
		}{
			{name: "blank subject", op: LocalOperator{Subject: "  ", Via: "cli:x", Reason: "r"}, wantErr: ErrActorRequired},
			{name: "blank reason", op: LocalOperator{Subject: "ops", Via: "cli:x", Reason: ""}, wantErr: ErrReasonRequired},
			{name: "blank via", op: LocalOperator{Subject: "ops", Via: " ", Reason: "r"}, wantErr: ErrUnattributable},
			{name: "colon in subject rejected", op: LocalOperator{Subject: "a:b", Via: "cli:x", Reason: "r"}, wantErr: ErrUnattributable},
			{name: "newline in subject rejected", op: LocalOperator{Subject: "a\nb", Via: "cli:x", Reason: "r"}, wantErr: ErrUnattributable},
			{name: "carriage return in via rejected", op: LocalOperator{Subject: "ops", Via: "cli\rx", Reason: "r"}, wantErr: ErrUnattributable},
			{name: "overlong subject rejected", op: LocalOperator{Subject: longStr, Via: "cli:x", Reason: "r"}, wantSub: "at most 200"},
			{name: "overlong reason rejected", op: LocalOperator{Subject: "ops", Via: "cli:x", Reason: longStr}, wantSub: "at most 200"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := NewLocalOperator(tc.op)
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("NewLocalOperator() err = %v, want %v", err, tc.wantErr)
				}
				if tc.wantSub != "" && (err == nil || !strings.Contains(err.Error(), tc.wantSub)) {
					t.Fatalf("NewLocalOperator() err = %v, want substring %q", err, tc.wantSub)
				}
			})
		}
	})

	t.Run("valid local and system operators produce defensive AuditMeta and attributable actors", func(t *testing.T) {
		p, err := NewLocalOperator(LocalOperator{Subject: "alice@example.test", Via: "cli:secrets", Reason: "key rotation"})
		if err != nil {
			t.Fatalf("NewLocalOperator: %v", err)
		}
		if !p.IsLocalOperator() || p.IsSystemOperator() {
			t.Fatalf("local operator flags wrong: local=%v system=%v", p.IsLocalOperator(), p.IsSystemOperator())
		}
		if actor, err := p.AttributableActor(); err != nil || actor != "local:cli:secrets:alice@example.test" || p.Actor() != actor {
			t.Fatalf("AttributableActor = (%q, %v)", actor, err)
		}
		if p.ActorKind() != model.ActorUser {
			t.Fatalf("ActorKind = %q, want %q", p.ActorKind(), model.ActorUser)
		}
		meta := p.AuditMeta()
		if meta["actor_subject"] != "alice@example.test" || meta["actor_via"] != "cli:secrets" || meta["actor_reason"] != "key rotation" {
			t.Fatalf("AuditMeta = %+v", meta)
		}
		// Mutating returned AuditMeta must not affect principal state.
		meta["actor_subject"] = "tampered"
		if p.AuditMeta()["actor_subject"] != "alice@example.test" {
			t.Fatal("AuditMeta did not return a defensive copy")
		}

		sys, err := NewSystemOperator("boot:seed", "initial bootstrap")
		if err != nil {
			t.Fatalf("NewSystemOperator: %v", err)
		}
		if !sys.IsLocalOperator() || !sys.IsSystemOperator() || sys.ActorKind() != model.ActorSystem {
			t.Fatalf("system operator = (local=%v sys=%v kind=%q)", sys.IsLocalOperator(), sys.IsSystemOperator(), sys.ActorKind())
		}
		if _, err := NewSystemOperator("", "reason"); !errors.Is(err, ErrUnattributable) {
			t.Fatalf("NewSystemOperator empty via err = %v, want ErrUnattributable", err)
		}

		// Anonymous principals must fail AttributableActor.
		if _, err := (Principal{Kind: KindUser}).AttributableActor(); !errors.Is(err, ErrUnattributable) {
			t.Fatalf("anonymous user AttributableActor err = %v, want ErrUnattributable", err)
		}
		if _, err := (Principal{Kind: KindToken}).AttributableActor(); !errors.Is(err, ErrUnattributable) {
			t.Fatalf("anonymous token AttributableActor err = %v, want ErrUnattributable", err)
		}
	})
}

func TestRoleCeilingStoredRestrictionStandingAndClientError(t *testing.T) {
	t1 := model.NewTenantID()
	uid := model.NewID()
	admin := newPrincipal(KindUser, uid, model.NewID(), false, "Admin", map[model.TenantID]string{t1: RoleAdmin}, nil)
	superGlobal := newPrincipal(KindUser, uid, model.NewID(), true, "SA", nil, nil)
	superScoped := superGlobal.withSessionScope(t1)

	t.Run("checkRoleCeiling and checkPersonCeiling", func(t *testing.T) {
		if err := checkRoleCeiling(superGlobal, t1, RoleOwner); err != nil {
			t.Fatalf("global superadmin ceiling err = %v, want nil", err)
		}
		// Session-scoped superadmin lost account-wide Superadmin and has no role in t1.
		if err := checkRoleCeiling(superScoped, t1, RoleViewer); !errors.Is(err, ErrRoleCeiling) {
			t.Fatalf("scoped superadmin without grant err = %v, want ErrRoleCeiling", err)
		}
		if err := checkPersonCeiling(admin, t1, RoleEditor, actRemove); err != nil {
			t.Fatalf("admin removing editor err = %v, want nil", err)
		}
		err := checkPersonCeiling(admin, t1, RoleOwner, actChangeRole)
		if !errors.Is(err, ErrRoleCeiling) {
			t.Fatalf("admin acting on owner err = %v, want ErrRoleCeiling", err)
		}
		var refusal *RoleCeilingRefusal
		if !errors.As(err, &refusal) || refusal.RemedyCase() != RoleCeilingPersonAbove || !strings.Contains(refusal.Error(), actChangeRole) {
			t.Fatalf("RoleCeilingRefusal = %+v", refusal)
		}
		if !errors.Is(lastOwnerRoleChange{}, ErrLastOwner) || (lastOwnerRoleChange{}).Error() == "" {
			t.Fatal("lastOwnerRoleChange must match ErrLastOwner with non-empty text")
		}
	})

	t.Run("StoredRestrictionRefusal and StoredRestrictionError", func(t *testing.T) {
		for _, key := range StoredControlKeys {
			msg := StoredRestrictionRefusal(key)
			if msg == "" {
				t.Fatalf("StoredRestrictionRefusal(%q) is empty", key)
			}
			err := StoredRestrictionError{Control: key}
			if !errors.Is(err, ErrStoredRestriction) || err.Error() != msg || err.ClientMessage() != msg {
				t.Fatalf("StoredRestrictionError(%q) failed sentinel/message contract", key)
			}
		}
		if msg := StoredRestrictionRefusal(ControlToolPins); !strings.Contains(msg, "(olivares governance restrictions lift tool-pins --yes)") {
			t.Fatalf("the tool-pin refusal %q does not give a command that lifts them", msg)
		}
		if got := StoredRestrictionRefusal("nonexistent-control"); got != "" {
			t.Fatalf("unknown control refusal = %q, want empty", got)
		}
	})

	t.Run("Standing.Refusal precedence", func(t *testing.T) {
		cases := []struct {
			name string
			s    Standing
			want error
		}{
			{name: "erased takes precedence over retiring", s: Standing{ErasureState: "erased", Retirement: model.RetirementRetiring}, want: ErrSubjectErased},
			{name: "erasing takes precedence over blocked", s: Standing{ErasureState: "erasing", Retirement: model.RetirementBlocked}, want: ErrSubjectErasing},
			{name: "retiring refuses", s: Standing{Retirement: model.RetirementRetiring}, want: ErrSubjectRetirementActive},
			{name: "blocked refuses", s: Standing{Retirement: model.RetirementBlocked}, want: ErrSubjectRetirementActive},
			{name: "retired returns nil", s: Standing{Retirement: model.RetirementRetired}, want: nil},
			{name: "lifted returns nil", s: Standing{Retirement: model.RetirementLifted}, want: nil},
			{name: "active empty standing returns nil", s: Standing{Exists: true, Member: true}, want: nil},
		}
		for _, tc := range cases {
			if got := tc.s.Refusal(); !errors.Is(got, tc.want) {
				t.Fatalf("Standing(%s).Refusal() = %v, want %v", tc.name, got, tc.want)
			}
		}
	})

	t.Run("ClientErrorf wraps sentinel and formats message", func(t *testing.T) {
		err := ClientErrorf(ErrInvalidToken, "field %s is empty", "role")
		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("errors.Is(ClientErrorf, ErrInvalidToken) = false")
		}
		var ce *ClientError
		if !errors.As(err, &ce) {
			t.Fatalf("expected *ClientError, got %T", err)
		}
		want := ErrInvalidToken.Error() + ": field role is empty"
		if ce.Error() != want || ce.ClientMessage() != want {
			t.Fatalf("ClientError text = %q, want %q", ce.Error(), want)
		}
	})

	t.Run("isAdministrator helper", func(t *testing.T) {
		viewer := newPrincipal(KindUser, uid, model.NewID(), false, "V", map[model.TenantID]string{t1: RoleViewer}, nil)
		tokenAdmin := newPrincipal(KindToken, uid, model.NewID(), false, "T", map[model.TenantID]string{t1: RoleAdmin}, nil)
		if !isAdministrator(admin) || !isAdministrator(superGlobal) {
			t.Fatal("admin and superadmin users must be administrators")
		}
		if isAdministrator(viewer) || isAdministrator(tokenAdmin) || isAdministrator(Principal{Kind: KindUser, Superadmin: true}) {
			t.Fatal("viewer, token, or zero-UserID principal must not be treated as administrator")
		}
	})
}

func TestAuthorizerAlgebraFailClosedAndDisclosureEdges(t *testing.T) {
	ctx := context.Background()
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	ws1 := model.NewID()
	ws2 := model.NewID()
	uid := model.NewID()

	owner := newPrincipal(KindUser, uid, model.NewID(), false, "Owner", map[model.TenantID]string{t1: RoleOwner}, nil)
	viewer := newPrincipal(KindUser, uid, model.NewID(), false, "Viewer", map[model.TenantID]string{t1: RoleViewer}, nil)
	confined := owner.withConfinements(map[model.TenantID]model.ID{t1: ws1})

	t.Run("Request.WithinConfinement populates zero workspace only", func(t *testing.T) {
		r1 := Request{Principal: confined, Tenant: t1}.WithinConfinement()
		if r1.Resource.WorkspaceID != ws1 {
			t.Fatalf("WithinConfinement() workspace = %q, want %q", r1.Resource.WorkspaceID, ws1)
		}
		r2 := Request{Principal: confined, Tenant: t1, Resource: ResourceAttrs{WorkspaceID: ws2}}.WithinConfinement()
		if r2.Resource.WorkspaceID != ws2 {
			t.Fatalf("WithinConfinement() overwrote explicit workspace: got %q, want %q", r2.Resource.WorkspaceID, ws2)
		}
		r3 := Request{Principal: owner, Tenant: t1}.WithinConfinement()
		if !r3.Resource.WorkspaceID.IsZero() {
			t.Fatalf("unconfined principal got workspace %q", r3.Resource.WorkspaceID)
		}
	})

	t.Run("exclusion and session scope short-circuit as ClassInvariant", func(t *testing.T) {
		az := NewAuthorizer(nil)
		excl := owner
		excl.excluded = map[model.TenantID]struct{}{t1: {}}
		dec := az.Authorize(ctx, Request{Principal: excl, Permission: "agent:read", Tenant: t1})
		if dec.Allow || dec.Class != ClassInvariant {
			t.Fatalf("excluded principal decision = %+v, want invariant deny", dec)
		}

		scoped := owner.withSessionScope(t2)
		dec = az.Authorize(ctx, Request{Principal: scoped, Permission: "agent:read", Tenant: t1})
		if dec.Allow || dec.Class != ClassInvariant {
			t.Fatalf("wrong session scope decision = %+v, want invariant deny", dec)
		}
	})

	t.Run("scoped forbid overrides owner RBAC and propagates DecisionClass", func(t *testing.T) {
		for _, wantClass := range []DecisionClass{ClassPolicy, ClassInvariant} {
			az := NewAuthorizer(nil, WithScopedGrants(edgeScopedFunc(func(context.Context, Request) (ScopedDecision, error) {
				return ScopedDecision{Effect: EffectForbid, Reason: "blocked", Class: wantClass}, nil
			})))
			dec := az.Authorize(ctx, Request{Principal: owner, Permission: "agent:read", Tenant: t1})
			if dec.Allow || dec.Class != wantClass || !strings.Contains(dec.Reason, "blocked") {
				t.Fatalf("scoped forbid decision = %+v, want Allow=false Class=%v", dec, wantClass)
			}
		}
	})

	t.Run("inheritance filter strips RBAC and owner implicit grant", func(t *testing.T) {
		az := NewAuthorizer(nil, WithScopedGrants(edgeScopedFunc(func(context.Context, Request) (ScopedDecision, error) {
			return ScopedDecision{Effect: EffectAbstain, InheritanceFiltered: true}, nil
		})))
		dec := az.Authorize(ctx, Request{
			Principal:  owner,
			Permission: "agent:read",
			Tenant:     t1,
			Route:      RouteMetadata{RequireScopedGrant: true},
		})
		if dec.Allow || !strings.Contains(dec.Reason, "inheritance filter") {
			t.Fatalf("inheritance-filtered owner decision = %+v, want filtered deny", dec)
		}
	})

	t.Run("panics in scoped engine or deny-overlay fail closed with Undecided", func(t *testing.T) {
		azScopedPanic := NewAuthorizer(nil, WithScopedGrants(edgeScopedFunc(func(context.Context, Request) (ScopedDecision, error) {
			panic("scoped boom")
		})))
		dec := azScopedPanic.Authorize(ctx, Request{Principal: owner, Permission: "agent:read", Tenant: t1})
		if dec.Allow || !dec.Undecided() || dec.Class != ClassInvariant {
			t.Fatalf("scoped panic decision = %+v, want undecided invariant deny", dec)
		}

		azEvalPanic := NewAuthorizer(edgeEvalFunc(func(context.Context, Request) (Decision, error) {
			panic("eval boom")
		}))
		dec = azEvalPanic.Authorize(ctx, Request{Principal: owner, Permission: "agent:read", Tenant: t1})
		if dec.Allow || !dec.Undecided() || dec.Class != ClassInvariant {
			t.Fatalf("eval panic decision = %+v, want undecided invariant deny", dec)
		}
	})

	t.Run("AuthorizeDisclosure evaluates overlay even when RBAC denies without widening", func(t *testing.T) {
		evalCalls := 0
		az := NewAuthorizer(edgeEvalFunc(func(context.Context, Request) (Decision, error) {
			evalCalls++
			return Decision{Allow: true, Reason: "ok"}, nil
		}))
		dec := az.AuthorizeDisclosure(ctx, Request{Principal: viewer, Permission: "agent:write", Tenant: t1})
		if dec.Allow || dec.Reason != ReasonRBACNotPermitted {
			t.Fatalf("AuthorizeDisclosure(viewer write) = %+v, want RBAC deny", dec)
		}
		if evalCalls != 1 {
			t.Fatalf("AuthorizeDisclosure overlay calls = %d, want 1", evalCalls)
		}
	})

	t.Run("PolicyRefusal ignores positive scoped grant and reports forbid", func(t *testing.T) {
		azGrant := NewAuthorizer(nil, WithScopedGrants(edgeScopedFunc(func(context.Context, Request) (ScopedDecision, error) {
			return ScopedDecision{Effect: EffectGrant, Reason: "allow"}, nil
		})))
		if _, refused := azGrant.PolicyRefusal(ctx, Request{Principal: viewer, Permission: "agent:read", Tenant: t1}); refused {
			t.Fatal("PolicyRefusal must not refuse on EffectGrant")
		}

		azForbid := NewAuthorizer(nil, WithScopedGrants(edgeScopedFunc(func(context.Context, Request) (ScopedDecision, error) {
			return ScopedDecision{Effect: EffectForbid, Reason: "egress blocked", Class: ClassPolicy}, nil
		})))
		dec, refused := azForbid.PolicyRefusal(ctx, Request{Principal: owner, Permission: "agent:read", Tenant: t1})
		if !refused || dec.Allow || dec.Class != ClassPolicy {
			t.Fatalf("PolicyRefusal(forbid) = (%+v, %v), want refused ClassPolicy", dec, refused)
		}
	})
}
