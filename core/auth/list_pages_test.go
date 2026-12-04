// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// These tests hold the readers that must see every row of a listing to the whole listing.
// Each one stores more rows than the store's default page (100, sqlstore defaultLimit), so a
// reader that asks for no page size and drops the page sees the first 100 and answers as if
// that were all. Row ids are UUIDv7, so the rows a test stores last are the last in id order,
// past that first page.

// seedRecoveryCodes stores n unused recovery codes for account, as a factor's activation
// leaves them (the hash of the raw code), and returns the raw codes in the order stored.
func seedRecoveryCodes(t *testing.T, f *totpFixture, account model.ID, n int) []string {
	t.Helper()
	codes := make([]string, n)
	if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
		for i := range codes {
			buf := make([]byte, 15)
			if _, err := rand.Read(buf); err != nil {
				return err
			}
			codes[i] = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf)
			hash := sha256.Sum256([]byte(codes[i]))
			if _, err := as.TOTPRecoveryCodes().Create(f.ctx, model.TOTPRecoveryCode{AccountID: account, CodeHash: hash[:]}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("store %d recovery codes: %v", n, err)
	}
	return codes
}

// countRows counts every row of repo whose col equals val, walking all its pages.
func countRows[T any](t *testing.T, st store.Store, repo func(store.AuthScope) store.Repository[T], col, val string) int {
	t.Helper()
	ctx := context.Background()
	n := 0
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		q := model.Query{Filters: []model.Filter{{Column: col, Op: model.OpEq, Value: val}}, Limit: 1000}
		return store.WalkPages(ctx, repo(as).List, q, store.UnboundedRows, func(rows []T) error {
			n += len(rows)
			return nil
		})
	}); err != nil {
		t.Fatalf("count rows where %s = %s: %v", col, val, err)
	}
	return n
}

func recoveryCodesOf(as store.AuthScope) store.Repository[model.TOTPRecoveryCode] {
	return as.TOTPRecoveryCodes()
}

// A recovery code stored past the first page of the account's codes completes a login: the
// spend looks through every code, not through the first 100.
func TestTOTPRecoveryCodePastTheFirstPageCompletesALogin(t *testing.T) {
	f := newTOTPFixture(t)
	res, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	f.enrolFactor(res.Token)
	extra := seedRecoveryCodes(t, f, f.user.ID, 100)

	gated, err := f.loginAs(f.user.Email)
	if err != nil || !gated.RequiresMFA() {
		t.Fatalf("gated login: requires a code = %v, %v", gated.RequiresMFA(), err)
	}
	if _, _, err := f.a.CompleteTOTPLogin(f.ctx, gated.MFAToken, extra[len(extra)-1], "127.0.0.1", nil); err != nil {
		t.Fatalf("the account's 110th recovery code: %v, want a completed login", err)
	}
}

// The factor's status counts every unused recovery code of the account.
func TestTOTPStatusCountsRecoveryCodesPastTheFirstPage(t *testing.T) {
	f := newTOTPFixture(t)
	res, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	f.enrolFactor(res.Token)
	seedRecoveryCodes(t, f, f.user.ID, 100)

	status, err := f.a.TOTPStatusOf(f.ctx, f.user.ID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.RecoveryCodesRemaining != 110 {
		t.Fatalf("recovery codes remaining = %d, want 110", status.RecoveryCodesRemaining)
	}
}

// An activation replaces every recovery code the account held: none of the earlier codes,
// wherever it sits in the listing, completes a login with the new factor.
func TestTOTPEnrolmentReplacesRecoveryCodesPastTheFirstPage(t *testing.T) {
	f := newTOTPFixture(t)
	stale := seedRecoveryCodes(t, f, f.user.ID, 110)
	res, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	f.enrolFactor(res.Token)

	if n := countRows(t, f.st, recoveryCodesOf, "account_id", f.user.ID.String()); n != 10 {
		t.Fatalf("recovery codes after the activation = %d, want the 10 it issued", n)
	}
	gated, err := f.loginAs(f.user.Email)
	if err != nil || !gated.RequiresMFA() {
		t.Fatalf("gated login: requires a code = %v, %v", gated.RequiresMFA(), err)
	}
	if _, _, err := f.a.CompleteTOTPLogin(f.ctx, gated.MFAToken, stale[len(stale)-1], "127.0.0.1", nil); !errors.Is(err, auth.ErrTOTPVerification) {
		t.Fatalf("a recovery code from before the activation: err = %v, want ErrTOTPVerification", err)
	}
}

// A reset removes every recovery code of the account with its factor.
func TestTOTPResetRemovesRecoveryCodesPastTheFirstPage(t *testing.T) {
	f := newTOTPFixture(t)
	res, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	f.enrolFactor(res.Token)
	seedRecoveryCodes(t, f, f.user.ID, 100)

	admin := auth.Principal{Kind: auth.KindUser, UserID: f.admin.ID, CredID: model.NewID(), Superadmin: true, AAL: auth.AAL3}
	if err := f.a.ResetTOTP(f.ctx, admin, f.user.ID); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if n := countRows(t, f.st, recoveryCodesOf, "account_id", f.user.ID.String()); n != 0 {
		t.Fatalf("recovery codes after the reset = %d, want 0", n)
	}
}

// The require-for-administrators policy finds an administrator by any of the account's
// memberships, also one stored after its first 100.
func TestTOTPPolicyFindsAnAdministratorMembershipPastTheFirstPage(t *testing.T) {
	f := newTOTPFixture(t)
	tenants := make([]model.TenantID, 101)
	if err := f.st.System(f.ctx, func(sys store.SystemScope) error {
		for i := range tenants {
			slug := fmt.Sprintf("member-%03d", i)
			o, err := sys.CreateOrg(f.ctx, model.Org{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			tenants[i] = o.TenantID
		}
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}
	if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
		for i, tenant := range tenants {
			role := auth.RoleViewer
			if i == len(tenants)-1 {
				role = auth.RoleAdmin
			}
			if _, err := as.Memberships().Create(f.ctx, model.Membership{UserID: f.user.ID, TargetTenantID: tenant, Role: role}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("store memberships: %v", err)
	}
	setter := auth.Principal{Kind: auth.KindUser, UserID: f.admin.ID, CredID: model.NewID()}
	if err := f.a.SetRequireTOTPForAdmins(f.ctx, setter, true); err != nil {
		t.Fatalf("set policy: %v", err)
	}

	res, err := f.loginAs(f.user.Email)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if !res.RequiresMFA() || !res.MFAEnrolmentRequired {
		t.Fatalf("login of an administrator of its 101st tenant: requires a code = %v, an enrolment = %v; want an enrolment first",
			res.RequiresMFA(), res.MFAEnrolmentRequired)
	}
}

// authtest.SetMembers replaces the whole roster of a group, also members stored after its
// first 100.
func TestAuthtestSetMembersReplacesTheRosterPastTheFirstPage(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	tenant := provisionTenant(t, st, "roster")
	members := make([]model.ID, 101)
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		for i := range members {
			email := fmt.Sprintf("member-%03d@roster.test", i)
			u, err := as.Users().Create(ctx, model.User{Email: email, DisplayName: email, Status: model.StatusActive})
			if err != nil {
				return err
			}
			members[i] = u.ID
		}
		return nil
	}); err != nil {
		t.Fatalf("store users: %v", err)
	}
	g := authtest.Group(t, st, tenant, "Everyone", "grp-everyone", members...)

	authtest.SetMembers(t, st, g.Group.ID)
	roster := func(as store.AuthScope) store.Repository[model.UserGroupMember] { return as.GroupMembers() }
	if n := countRows(t, st, roster, "group_id", g.Group.ID.String()); n != 0 {
		t.Fatalf("roster after replacing it with none = %d members, want 0", n)
	}
}
