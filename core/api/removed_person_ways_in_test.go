// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRemovedSoleOrgPersonRefusedOnEveryHTTPWayIn proves both halves of offboarding
// across every HTTP credential and way in: removal from a person's sole organization
// revokes every live session, pending pairing, API token, and pending MFA challenge,
// AND every endpoint refuses a removed person with 401, writes auth.login.failed,
// spends no recovery codes, and never distinguishes a removed account from a stranger.
func TestRemovedSoleOrgPersonRefusedOnEveryHTTPWayIn(t *testing.T) {
	h := newEditionHarness(t, license.EditionEnterprise)
	wireTOTPSealer(t, h)
	admin := h.elevatedAdmin()
	orgA := h.createOrg(admin, "wayin-a")
	orgB := h.createOrg(admin, "wayin-b")
	hdrA := tenantHdr(orgA)

	checkAuditDelta := func(t *testing.T, label string, fn func() resp) resp {
		t.Helper()
		before := h.auditCount("auth.login.failed")
		r := fn()
		after := h.auditCount("auth.login.failed")
		if after <= before {
			t.Errorf("%s: auth.login.failed delta = %d (before=%d after=%d), want >= 1", label, after-before, before, after)
		}
		return r
	}

	// Baseline stranger login body for byte-identical comparison.
	strangerLogin := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "no-such-person@wayin.test", "password": consentPassword,
	}, nil)
	if strangerLogin.code != http.StatusUnauthorized {
		t.Fatalf("stranger login = %d %s, want 401", strangerLogin.code, strangerLogin.raw)
	}

	// Set up an account-scope sole-org admin with:
	//  - browser/bearer session (sess)
	//  - accepted paired CLI session (pairedSess)
	//  - pending pairing link (pendingLink)
	//  - TOTP factor + recovery codes + pre-removal pending MFA challenges (mfaTok, mfaTokRec)
	//  - bound API token (apiTok)
	uid, sess := h.sharedAccount(admin, "sole.all@wayin.test", orgA)
	// Promote sole.all to orgA admin so they can issue their own bound API token over HTTP.
	if err := h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		rows, _, err := as.Memberships().List(context.Background(), model.Query{
			Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: uid.String()}}, Limit: 10,
		})
		if err != nil {
			return err
		}
		for _, m := range rows {
			if m.TargetTenantID == orgA {
				m.Role = auth.RoleAdmin
				if _, err := as.Memberships().Update(context.Background(), m); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Elevate / enroll TOTP on the live session before removal.
	enr := h.do("POST", "/v1/auth/totp/enrol", sess, map[string]any{}, nil) //nolint:misspell // API route, a user contract
	if enr.code != http.StatusOK {
		t.Fatalf("totp enroll = %d %s", enr.code, enr.raw)
	}
	totpSecret := enr.body["secret"].(string)
	act := h.do("POST", "/v1/auth/totp/activate", sess, map[string]any{
		"code": apiTOTPCode(t, totpSecret, time.Now()),
	}, nil)
	if act.code != http.StatusOK {
		t.Fatalf("totp activate = %d %s", act.code, act.raw)
	}
	recCodes := act.body["recovery_codes"].([]any)
	recoveryCode := recCodes[0].(string)

	// Start a second login to obtain a pending olvm_ MFA token before removal.
	preMFA := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "sole.all@wayin.test", "password": consentPassword,
	}, nil)
	if preMFA.code != http.StatusOK || preMFA.body["mfa_token"] == nil {
		t.Fatalf("pre-removal MFA challenge = %d %s", preMFA.code, preMFA.raw)
	}
	mfaTok := preMFA.body["mfa_token"].(string)

	// Start a third login to test recovery code refusal on a fresh pending token.
	preMFARec := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "sole.all@wayin.test", "password": consentPassword,
	}, nil)
	if preMFARec.code != http.StatusOK || preMFARec.body["mfa_token"] == nil {
		t.Fatalf("pre-removal MFA recovery challenge = %d %s", preMFARec.code, preMFARec.raw)
	}
	mfaTokRec := preMFARec.body["mfa_token"].(string)

	// Create and accept one paired CLI session, and create a second pending pairing link.
	pair1 := h.do("POST", "/v1/auth/sessions/pairing", sess, map[string]any{"name": "CLI-1"}, nil)
	if pair1.code != http.StatusOK {
		t.Fatalf("pairing 1 = %d %s", pair1.code, pair1.raw)
	}
	acc1 := h.do("POST", "/v1/auth/sessions/pairing/accept", "", map[string]any{"token": pair1.body["token"].(string)}, nil)
	if acc1.code != http.StatusOK {
		t.Fatalf("accept pairing 1 = %d %s", acc1.code, acc1.raw)
	}
	pairedSess := acc1.body["token"].(string)

	pairPending := h.do("POST", "/v1/auth/sessions/pairing", sess, map[string]any{"name": "Pending-Device"}, nil)
	if pairPending.code != http.StatusOK {
		t.Fatalf("pending pairing = %d %s", pairPending.code, pairPending.raw)
	}
	pendingLink := pairPending.body["token"].(string)

	// Issue an API token bound to orgA (elevated session).
	tokResp := h.do("POST", "/v1/tokens", sess, map[string]any{
		"name": "sole-ci", "tenant": orgA.String(), "role": auth.RoleViewer,
	}, nil)
	if tokResp.code != http.StatusCreated {
		t.Fatalf("issue token = %d %s", tokResp.code, tokResp.raw)
	}
	apiTok := tokResp.body["token"].(string)

	// Also create a second sole-org admin with a policy-forced pending TOTP enrollment.
	if r := h.do("PUT", "/v1/auth/totp/policy", admin, map[string]any{"require_for_admins": true}, nil); r.code != http.StatusOK {
		t.Fatalf("set totp policy = %d %s", r.code, r.raw)
	}
	enrUserID, _ := h.sharedAccount(admin, "sole.enroll@wayin.test", orgA)
	if err := h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		rows, _, err := as.Memberships().List(context.Background(), model.Query{
			Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: enrUserID.String()}}, Limit: 10,
		})
		if err != nil {
			return err
		}
		for _, m := range rows {
			if m.TargetTenantID == orgA {
				m.Role = auth.RoleAdmin
				if _, err := as.Memberships().Update(context.Background(), m); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	preEnrolLogin := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "sole.enroll@wayin.test", "password": consentPassword,
	}, nil)
	if preEnrolLogin.code != http.StatusOK || preEnrolLogin.body["mfa_token"] == nil {
		t.Fatalf("forced enroll login = %d %s", preEnrolLogin.code, preEnrolLogin.raw)
	}
	enrolMFATok := preEnrolLogin.body["mfa_token"].(string)
	preEnrolBegin := h.do("POST", "/v1/auth/totp/enrol", "", map[string]any{"mfa_token": enrolMFATok}, nil) //nolint:misspell // API route, a user contract
	if preEnrolBegin.code != http.StatusOK {
		t.Fatalf("pre-removal forced enroll begin = %d %s", preEnrolBegin.code, preEnrolBegin.raw)
	}
	forcedEnrolSecret := preEnrolBegin.body["secret"].(string)
	// Restore policy for remaining subtests.
	if r := h.do("PUT", "/v1/auth/totp/policy", admin, map[string]any{"require_for_admins": false}, nil); r.code != http.StatusOK {
		t.Fatalf("reset totp policy = %d %s", r.code, r.raw)
	}

	// Remove sole.all and sole.enroll from orgA (their sole organization).
	if r := h.do("DELETE", "/v1/members/"+uid.String(), admin, nil, hdrA); r.code != http.StatusNoContent {
		t.Fatalf("remove sole.all = %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/members/"+enrUserID.String(), admin, nil, hdrA); r.code != http.StatusNoContent {
		t.Fatalf("remove sole.enroll = %d %s", r.code, r.raw)
	}

	// Removal revoked every session immediately.
	if got := h.liveSessionCount(uid); got != 0 {
		t.Errorf("liveSessionCount after sole-org removal = %d, want 0", got)
	}

	// 1. Password sign-in (refused 401, byte-identical to stranger, writes auth.login.failed).
	r := checkAuditDelta(t, "password login", func() resp {
		return h.do("POST", "/v1/auth/login", "", map[string]any{
			"email": "sole.all@wayin.test", "password": consentPassword,
		}, nil)
	})
	t.Logf("WAY_IN password_login code=%d", r.code)
	if r.code != http.StatusUnauthorized || r.raw != strangerLogin.raw {
		t.Errorf("removed password login = %d %s, want byte-identical 401 %s", r.code, r.raw, strangerLogin.raw)
	}

	// 2. TOTP challenge with authenticator code (refused 401, writes auth.login.failed).
	r = checkAuditDelta(t, "totp challenge code", func() resp {
		return h.do("POST", "/v1/auth/totp/challenge", "", map[string]any{
			"mfa_token": mfaTok, "code": apiTOTPCode(t, totpSecret, time.Now()),
		}, nil)
	})
	t.Logf("WAY_IN totp_challenge code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed TOTP challenge = %d %s, want 401", r.code, r.raw)
	}

	// 3. TOTP challenge with recovery code (refused 401, writes auth.login.failed, recovery code NOT spent).
	r = checkAuditDelta(t, "totp recovery code", func() resp {
		return h.do("POST", "/v1/auth/totp/challenge", "", map[string]any{
			"mfa_token": mfaTokRec, "code": recoveryCode,
		}, nil)
	})
	t.Logf("WAY_IN totp_recovery code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed TOTP recovery challenge = %d %s, want 401", r.code, r.raw)
	}
	var unusedCodes int
	if err := h.st.AuthView(context.Background(), func(as store.AuthScope) error {
		rows, _, err := as.TOTPRecoveryCodes().List(context.Background(), model.Query{
			Filters: []model.Filter{{Column: "account_id", Op: model.OpEq, Value: uid.String()}}, Limit: 20,
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.UsedAt == nil {
				unusedCodes++
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("WAY_IN totp_recovery_unused=%d", unusedCodes)
	if unusedCodes != 10 {
		t.Errorf("recovery code was spent on refused login: unused=%d, want 10", unusedCodes)
	}

	// 4. Policy-forced TOTP enrollment activate with pre-removal mfa_token (refused 401, writes auth.login.failed).
	r = checkAuditDelta(t, "totp forced enrollment activate", func() resp {
		return h.do("POST", "/v1/auth/totp/activate", "", map[string]any{
			"mfa_token": enrolMFATok, "code": apiTOTPCode(t, forcedEnrolSecret, time.Now()),
		}, nil)
	})
	t.Logf("WAY_IN totp_forced_enroll_activate code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed TOTP forced activate = %d %s, want 401", r.code, r.raw)
	}

	// 5. Existing browser / bearer session: whoami & sessions list.
	r = checkAuditDelta(t, "existing session whoami", func() resp {
		return h.do("GET", "/v1/auth/whoami", sess, nil, nil)
	})
	t.Logf("WAY_IN existing_session_whoami code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed session whoami = %d %s, want 401", r.code, r.raw)
	}
	r = checkAuditDelta(t, "existing session list", func() resp {
		return h.do("GET", "/v1/auth/sessions", sess, nil, nil)
	})
	t.Logf("WAY_IN existing_session_list code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed session list = %d %s, want 401", r.code, r.raw)
	}

	// 6. Session refresh & browser-session cookie migration.
	liveSess := sess
	r = checkAuditDelta(t, "session refresh", func() resp {
		return h.do("POST", "/v1/auth/refresh", liveSess, nil, nil)
	})
	t.Logf("WAY_IN session_refresh code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed session refresh = %d %s, want 401", r.code, r.raw)
		if nextTok, _ := r.body["token"].(string); nextTok != "" {
			// Track rotated bearer if an unpatched build let refresh succeed, so the
			// remaining endpoints below measure their own admission rather than stale-token 401.
			liveSess = nextTok
		}
	}
	r = checkAuditDelta(t, "browser session migrate", func() resp {
		return h.do("POST", "/v1/auth/browser-session", liveSess, nil, map[string]string{"X-Olivares-Session": "cookie"})
	})
	t.Logf("WAY_IN browser_session_migrate code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed browser-session migrate = %d %s, want 401", r.code, r.raw)
	}

	// 7. Paired CLI/device session (already accepted before removal).
	r = checkAuditDelta(t, "paired session whoami", func() resp {
		return h.do("GET", "/v1/auth/whoami", pairedSess, nil, nil)
	})
	t.Logf("WAY_IN paired_session_whoami code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed paired session whoami = %d %s, want 401", r.code, r.raw)
	}

	// 8. Creating a new pairing & accepting a pre-removal pending pairing link.
	// Use pairedSess (unrotated) if liveSess was migrated above on an unpatched build.
	pairActor := liveSess
	if r.code == http.StatusOK {
		pairActor = pairedSess
	}
	r = checkAuditDelta(t, "pairing create", func() resp {
		return h.do("POST", "/v1/auth/sessions/pairing", pairActor, map[string]any{"name": "After-Removal"}, nil)
	})
	t.Logf("WAY_IN pairing_create code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed pairing create = %d %s, want 401", r.code, r.raw)
	}
	r = checkAuditDelta(t, "pairing accept", func() resp {
		return h.do("POST", "/v1/auth/sessions/pairing/accept", "", map[string]any{"token": pendingLink}, nil)
	})
	t.Logf("WAY_IN pairing_accept code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed pairing accept = %d %s, want 401", r.code, r.raw)
	}

	// 9. Password change & confirm password.
	r = checkAuditDelta(t, "password change", func() resp {
		return h.do("POST", "/v1/account/password", pairActor, map[string]any{
			"current_password": consentPassword, "new_password": "new-password-1234",
		}, nil)
	})
	t.Logf("WAY_IN password_change code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed password change = %d %s, want 401", r.code, r.raw)
	}
	r = checkAuditDelta(t, "confirm password", func() resp {
		return h.do("POST", "/v1/auth/confirm-password", pairActor, map[string]any{"password": consentPassword}, nil)
	})
	t.Logf("WAY_IN confirm_password code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed confirm password = %d %s, want 401", r.code, r.raw)
	}

	// 10. TOTP step-up on removed session.
	r = checkAuditDelta(t, "totp step-up", func() resp {
		return h.do("POST", "/v1/auth/totp/step-up", pairActor, map[string]any{
			"code": apiTOTPCode(t, totpSecret, time.Now()),
		}, nil)
	})
	t.Logf("WAY_IN totp_stepup code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed totp step-up = %d %s, want 401", r.code, r.raw)
	}

	// 11. API token (revoked at removal AND independently refused by standing).
	r = checkAuditDelta(t, "api token whoami", func() resp {
		return h.do("GET", "/v1/auth/whoami", apiTok, nil, nil)
	})
	t.Logf("WAY_IN api_token_whoami code=%d", r.code)
	if r.code != http.StatusUnauthorized {
		t.Errorf("removed API token whoami = %d %s, want 401", r.code, r.raw)
	}

	// 12. RFC 8693 token exchange using removed user's API token or session as subject_token.
	beforeEx := h.auditCount("auth.login.failed")
	form := url.Values{}
	form.Set("grant_type", auth.GrantTypeTokenExchange)
	form.Set("subject_token", apiTok)
	form.Set("subject_token_type", auth.TokenTypeAccessToken)
	form.Set("scope", "read")
	form.Add("resource", "https://mcp.example.com/github")
	ex := h.postForm("/v1/auth/token-exchange", admin, form)
	t.Logf("WAY_IN token_exchange code=%d", ex.code)
	if ex.code != http.StatusBadRequest && ex.code != http.StatusUnauthorized {
		t.Errorf("removed token exchange = %d %s, want 400/401", ex.code, ex.raw)
	}
	if h.auditCount("auth.login.failed") <= beforeEx {
		t.Errorf("removed token exchange wrote no auth.login.failed audit")
	}

	// 13. Pending onboarding invitation revoked on removal & refused on accept.
	invResp := h.do("POST", "/v1/onboard", admin, map[string]any{
		"email": "pending.inv@wayin.test", "role": auth.RoleViewer, "mode": "invite", "delivery": "link",
	}, hdrA)
	if invResp.code != http.StatusCreated {
		t.Fatalf("create invite = %d %s", invResp.code, invResp.raw)
	}
	invMap := invResp.body["invite"].(map[string]any)
	invTok := invMap["token"].(string)
	invUser, ok := h.userByEmail("pending.inv@wayin.test")
	if !ok {
		t.Fatal("invited user missing")
	}
	if r := h.do("DELETE", "/v1/members/"+invUser.ID.String(), admin, nil, hdrA); r.code != http.StatusNoContent {
		t.Fatalf("remove invited user = %d %s", r.code, r.raw)
	}
	invAccept := h.do("POST", "/v1/invites/accept", "", map[string]any{
		"token": invTok, "password": "chosen-password-99",
	}, nil)
	t.Logf("WAY_IN pending_invite_accept code=%d", invAccept.code)
	if invAccept.code != http.StatusUnauthorized && invAccept.code != http.StatusBadRequest {
		t.Errorf("removed user accept revoked invite = %d %s, want 400/401", invAccept.code, invAccept.raw)
	}

	// Keep-working cases:
	// (a) Multi-org member removed from orgA keeps orgB session & login.
	multiID, multiSess := h.sharedAccount(admin, "multi.keep@wayin.test", orgA, orgB)
	if r := h.do("DELETE", "/v1/members/"+multiID.String(), admin, nil, hdrA); r.code != http.StatusNoContent {
		t.Fatalf("remove multi from orgA = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/auth/whoami", multiSess, nil, nil); r.code != http.StatusOK {
		t.Errorf("multi-org existing session whoami = %d %s, want 200", r.code, r.raw)
	}
	if code := h.actsIn(multiSess, orgB); code != http.StatusOK {
		t.Errorf("multi-org actsIn(orgB) = %d, want 200", code)
	}
	if code := h.actsIn(multiSess, orgA); code != http.StatusForbidden {
		t.Errorf("multi-org actsIn(orgA) = %d, want 403", code)
	}

	// (b) Re-admitted person signs in cleanly again after retirement settles.
	readmitID := h.onboardPassword(admin, orgA, "readmit.keep@wayin.test", auth.RoleEditor, fixtureSecret)
	if r := h.do("DELETE", "/v1/members/"+readmitID.String(), admin, nil, hdrA); r.code != http.StatusNoContent {
		t.Fatalf("remove readmit = %d %s", r.code, r.raw)
	}
	h.retireRemoval("readmit.keep@wayin.test", orgA)
	reInv := h.do("POST", "/v1/onboard", admin, map[string]any{
		"email": "readmit.keep@wayin.test", "role": auth.RoleEditor, "mode": "invite", "delivery": "link",
	}, hdrA)
	if reInv.code != http.StatusCreated {
		t.Fatalf("re-invite = %d %s", reInv.code, reInv.raw)
	}
	reTok := reInv.body["invite"].(map[string]any)["token"].(string)
	if r := h.do("POST", "/v1/invites/accept", "", map[string]any{
		"token": reTok, "password": "brand-new-pass-42",
	}, nil); r.code != http.StatusOK {
		t.Fatalf("re-invite accept = %d %s", r.code, r.raw)
	}
	if r := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "readmit.keep@wayin.test", "password": "brand-new-pass-42",
	}, nil); r.code != http.StatusOK {
		t.Errorf("re-admitted person login = %d %s, want 200", r.code, r.raw)
	}

	// (c) Deployment user with 0 orgs and 0 exclusions still signs in.
	h.createDeploymentUser(admin, "deploy.unassigned@wayin.test", "deploy-pass-1234")
	if r := h.do("POST", "/v1/auth/login", "", map[string]any{
		"email": "deploy.unassigned@wayin.test", "password": "deploy-pass-1234",
	}, nil); r.code != http.StatusOK {
		t.Errorf("unassigned deployment user login = %d %s, want 200", r.code, r.raw)
	}

	// (d) Superadmin keeps signing in.
	if r := h.do("GET", "/v1/auth/whoami", admin, nil, nil); r.code != http.StatusOK {
		t.Errorf("superadmin whoami = %d %s, want 200", r.code, r.raw)
	}
}
