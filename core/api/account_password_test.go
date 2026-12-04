// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"database/sql"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/pgtest"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestAccountPasswordCookieAndRefusals(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	in := map[string]any{"current_password": "supersecret1", "new_password": "replacement-secret1"}
	if got := h.do("POST", "/v1/account/password", "", in, nil); got.code != 401 {
		t.Fatalf("anonymous = %d %s", got.code, got.raw)
	}
	token := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "api", "superadmin": true}, nil)
	if token.code != 201 {
		t.Fatalf("issue token = %d %s", token.code, token.raw)
	}
	apiToken := token.body["token"].(string)
	for bearer, want := range map[string]int{"": http.StatusUnauthorized, apiToken: http.StatusForbidden} {
		if got := h.do("GET", "/v1/account/password", bearer, nil, nil); got.code != want {
			t.Fatalf("password status = %d, want %d", got.code, want)
		}
	}
	if got := h.do("POST", "/v1/account/password", apiToken, in, nil); got.code != 403 || got.body["error"].(map[string]any)["message"] != "Sign in with your account to change your password." {
		t.Fatalf("API token = %d %s", got.code, got.raw)
	}
	login := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, map[string]string{"X-Olivares-Session": "cookie"})
	if login.code != 200 {
		t.Fatalf("cookie login = %d %s", login.code, login.raw)
	}
	cookie := (&http.Response{Header: login.hdr}).Cookies()[0]
	headers := map[string]string{"Cookie": cookie.String()}
	if got := h.do("POST", "/v1/account/password", "", in, headers); got.code != 403 {
		t.Fatalf("missing CSRF = %d %s", got.code, got.raw)
	}
	headers["X-CSRF-Token"] = login.body["csrf_token"].(string)
	headers["Origin"] = "https://attacker.example"
	if got := h.do("POST", "/v1/account/password", "", in, headers); got.code != 403 {
		t.Fatalf("cross-origin = %d %s", got.code, got.raw)
	}
	delete(headers, "Origin")
	if got := h.do("POST", "/v1/account/password", "", map[string]any{"current_password": "wrong", "new_password": "replacement-secret1"}, headers); got.code != 400 {
		t.Fatalf("wrong current password = %d %s", got.code, got.raw)
	}
	if got := h.do("GET", "/v1/auth/browser-session", "", nil, headers); got.code != 200 {
		t.Fatalf("wrong password logged the person out = %d %s", got.code, got.raw)
	}
	if got := h.do("POST", "/v1/account/password", "", in, headers); got.code != 204 || got.hdr.Get("Set-Cookie") != "" {
		t.Fatalf("cookie password change = %d %s", got.code, got.raw)
	}
	if got := h.do("GET", "/v1/auth/browser-session", "", nil, headers); got.code != 200 || got.body["session_id"] != login.body["session_id"] || got.body["expires_at"] != login.body["expires_at"] {
		t.Fatal("current cookie session or expiry changed")
	}
	if _, err := h.authr.Authenticate(context.Background(), apiToken); err != nil {
		t.Fatalf("password change revoked a separate API token: %v", err)
	}
}

func TestAccountPasswordThrottle(t *testing.T) {
	h := newHarness(t)
	current := h.adminLogin()
	for i := 0; i < 5; i++ {
		got := h.do("POST", "/v1/account/password", current, map[string]any{"current_password": "wrong", "new_password": "replacement-secret1"}, nil)
		if got.code != 400 {
			t.Fatalf("failed attempt %d = %d %s", i, got.code, got.raw)
		}
	}
	got := h.do("POST", "/v1/account/password", current, map[string]any{"current_password": "supersecret1", "new_password": "replacement-secret1"}, nil)
	if got.code != 429 || !strings.Contains(got.raw, "Too many attempts. Try again later.") {
		t.Fatalf("password throttle = %d %s", got.code, got.raw)
	}
	if _, _, err := h.authr.Login(context.Background(), "root@x.io", "supersecret1", "another-peer"); err != auth.ErrLockedOut {
		t.Fatalf("password change did not share sign-in's account throttle: %v", err)
	}
	if _, err := h.authr.Authenticate(context.Background(), current); err != nil {
		t.Fatal("failed password changes invalidated the current session")
	}
}

func TestAccountPasswordSQLite(t *testing.T) { testAccountPassword(t, newHarness(t)) }

func TestAccountPasswordPostgres(t *testing.T) {
	dsns := pgtest.Isolate(t, sqlstore.ProvisionPostgres, pgtest.SplitOwner)
	st, err := sqlstore.Open(context.Background(), store.Config{
		Engine: store.EnginePostgres, DSN: dsns.App, OwnerDSN: dsns.Owner, AdminDSN: dsns.Admin,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, err := sql.Open("pgx", dsns.App)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var privileged bool
	if err := db.QueryRow(`SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname=current_user`).Scan(&privileged); err != nil {
		t.Fatal(err)
	}
	if privileged {
		t.Fatal("password change must run through the unprivileged application role")
	}
	if err := st.System(context.Background(), func(sys store.SystemScope) error { _, err := sys.EnsureSystemTenant(context.Background()); return err }); err != nil {
		t.Fatal(err)
	}
	testAccountPassword(t, newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: st}, nil))
}

func testAccountPassword(t *testing.T, h *harness) {
	ctx := context.Background()
	current := h.adminLogin()
	p, err := h.authr.Authenticate(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	var before model.AuthSession
	var changedAt string
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		before, err = as.Sessions().Get(ctx, p.CredID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sibling, _, err := h.authr.Login(ctx, "root@x.io", "supersecret1", "other-peer")
	if err != nil {
		t.Fatal(err)
	}
	u, _, err := h.authr.CreateUserWithMembership(ctx, p, auth.NewUser{Email: "other@example.test", Password: "other-secret1"})
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := h.authr.Login(ctx, u.Email, "other-secret1", "other-peer")
	if err != nil {
		t.Fatal(err)
	}
	status := func(bearer string) string {
		t.Helper()
		got := h.do("GET", "/v1/account/password", bearer, nil, nil)
		if got.code != http.StatusOK || got.body["local_password"] != true || len(got.body) != 2 || got.hdr.Get("Cache-Control") != "no-store" {
			t.Fatalf("own password status = %d %s", got.code, got.raw)
		}
		return got.body["changed_at"].(string)
	}
	assertPasswordDate := func(bearer string, user model.ID, action string) {
		t.Helper()
		var date string
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			return as.Audit().Walk(ctx, 0, func(event model.AuditEvent) error {
				if event.TargetID == user && event.TargetKind == "core.user" && event.Action == action {
					date = event.OccurredAt.Time().Format(time.RFC3339Nano)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		if got := status(bearer); date == "" || got != date {
			t.Fatalf("%s set the password at %q, status reported %q", action, date, got)
		}
	}
	assertPasswordDate(current, p.UserID, "user.bootstrap")
	change := func(old, next string) resp {
		return h.do("POST", "/v1/account/password", current, map[string]any{"current_password": old, "new_password": next}, nil)
	}
	if got := change("wrong-password", "replacement-secret1"); got.code != 400 || got.body["error"].(map[string]any)["message"] != "The current password is incorrect." {
		t.Fatalf("wrong current password = %d %s", got.code, got.raw)
	}
	if got := change("supersecret1", "short"); got.code != 400 {
		t.Fatalf("weak password = %d %s", got.code, got.raw)
	}
	if got := change("supersecret1", "replacement-secret1"); got.code != http.StatusNoContent || got.raw != "" {
		t.Fatalf("password change = %d %s", got.code, got.raw)
	}
	for name, token := range map[string]string{"current": current, "other user": other} {
		if _, err := h.authr.Authenticate(ctx, token); err != nil {
			t.Fatalf("%s session stopped: %v", name, err)
		}
	}
	if _, err := h.authr.Authenticate(ctx, sibling); err == nil {
		t.Fatal("sibling session survived password change")
	}
	if _, _, err := h.authr.Login(ctx, "root@x.io", "supersecret1", "fresh-peer"); err == nil {
		t.Fatal("old password still signs in")
	}
	if _, _, err := h.authr.Login(ctx, "root@x.io", "replacement-secret1", "fresh-peer"); err != nil {
		t.Fatalf("new password refused: %v", err)
	}
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		after, err := as.Sessions().Get(ctx, p.CredID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatal("password change altered the current session")
		}
		var events []model.AuditEvent
		if err := as.Audit().Walk(ctx, 0, func(event model.AuditEvent) error {
			if event.Action == "account.password.changed" {
				events = append(events, event)
			}
			return nil
		}); err != nil {
			return err
		}
		if len(events) != 1 || events[0].Actor != p.Actor() || events[0].TargetID != p.UserID {
			t.Fatalf("password-change audit does not name the acting user: %+v", events)
		}
		changedAt = events[0].OccurredAt.Time().Format(time.RFC3339Nano)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := status(current); got != changedAt {
		t.Fatalf("password changed at %s, reported %s", changedAt, got)
	}
	if got := h.do("GET", "/v1/account/password?user_id="+u.ID.String(), current, nil, nil); got.code != http.StatusBadRequest {
		t.Fatalf("password status accepted another account selector: %d %s", got.code, got.raw)
	}
	// Self-service is available without an administrator role or membership.
	if got := h.do("POST", "/v1/account/password", other, map[string]any{"current_password": "other-secret1", "new_password": "other-replacement1"}, nil); got.code != 204 {
		t.Fatalf("non-administrator's own password change = %d %s", got.code, got.raw)
	}
	assertPasswordDate(other, u.ID, "account.password.changed")
	if status(current) != changedAt {
		t.Fatalf("another account's change affected this account's password date")
	}
	if _, _, err := h.authr.Login(ctx, u.Email, "other-replacement1", "other-peer"); err != nil {
		t.Fatalf("non-administrator's new password refused: %v", err)
	}
	if _, err := h.authr.Authenticate(ctx, current); err != nil {
		t.Fatal("another account's password change ended the administrator's session")
	}
	testAccountPasswordSources(t, h, p)
}

// testAccountPasswordSources covers each source of the date the status reports and the two
// answers without one: an accepted invitation, an administrator's reset, a person who signs in
// only through single sign-on, and a password no recorded event set.
func testAccountPasswordSources(t *testing.T, h *harness, admin auth.Principal) {
	ctx := context.Background()
	// eventAt is the time of the newest audit event with this action on this target.
	eventAt := func(action string, targetKind model.Kind, target model.ID) string {
		t.Helper()
		var at string
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			return as.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
				if ev.Action == action && ev.TargetKind == targetKind && ev.TargetID == target {
					at = ev.OccurredAt.Time().Format(time.RFC3339Nano)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		if at == "" {
			t.Fatalf("no %s event on %s %s", action, targetKind, target)
		}
		return at
	}
	status := func(bearer string) map[string]any {
		t.Helper()
		got := h.do("GET", "/v1/account/password", bearer, nil, nil)
		if got.code != http.StatusOK || got.hdr.Get("Cache-Control") != "no-store" {
			t.Fatalf("own password status = %d %s", got.code, got.raw)
		}
		return got.body
	}
	// unscopedSession writes a live session for user, as a sign-in that names no password does.
	unscopedSession := func(user model.ID) string {
		t.Helper()
		cred, err := auth.NewCredential(auth.PrefixSession)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.Sessions().Create(ctx, model.AuthSession{
				UserID: user, Selector: cred.Selector, SecretHash: cred.SecretHash,
				ExpiresAt: model.NewTimestamp(time.Now().Add(time.Hour)),
				AAL:       auth.AAL1, AMR: []string{"sso"},
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return cred.Token
	}
	tenant := h.createOrg("", "password-dates")

	// (a) An invited person: the account is created first, with no password; accepting the
	// invitation sets it. The date is the acceptance, never the earlier creation.
	invited, err := h.authr.OnboardMember(ctx, admin, tenant, auth.OnboardInput{Email: "invitee@password-dates.example", Role: auth.RoleViewer, Invite: true})
	if err != nil || invited.InviteToken == "" {
		t.Fatalf("invite = %+v %v", invited, err)
	}
	created := eventAt("user.create", "core.user", invited.User.ID)
	time.Sleep(5 * time.Millisecond)
	inviteeToken, _, err := h.authr.AcceptInvite(ctx, invited.InviteToken, "invitee-secret1", "invitee-peer")
	if err != nil {
		t.Fatal(err)
	}
	accepted := eventAt("user.invite.accept", "core.user_invite", invited.InviteID)
	if got := status(inviteeToken); got["local_password"] != true || got["changed_at"] != accepted || got["changed_at"] == created {
		t.Fatalf("invited person's status = %v, want the acceptance %s (created %s)", got, accepted, created)
	}

	// (b) An administrator's reset after creation is the date, not the creation.
	reset, _, err := h.authr.CreateUserWithMembership(ctx, admin, auth.NewUser{Email: "reset@password-dates.example", Password: "reset-first1"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := h.authr.SetPassword(ctx, admin, reset.ID, "reset-second1"); err != nil {
		t.Fatal(err)
	}
	resetToken, _, err := h.authr.Login(ctx, reset.Email, "reset-second1", "reset-peer")
	if err != nil {
		t.Fatal(err)
	}
	// A password an administrator typed must first be replaced: until then the person's
	// session reaches only the change itself, and the status read answers so.
	if got := h.do("GET", "/v1/account/password", resetToken, nil, nil); got.code != http.StatusForbidden || !strings.Contains(got.raw, "password_change_required") {
		t.Fatalf("status read while the typed password stands = %d %s, want 403 password_change_required", got.code, got.raw)
	}
	resetPrincipal, err := h.authr.Authenticate(ctx, resetToken)
	if err != nil {
		t.Fatal(err)
	}
	resetStatus, err := h.authr.OwnPasswordStatus(ctx, resetPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	want := eventAt("user.set_password", "core.user", reset.ID)
	if !resetStatus.LocalPassword || resetStatus.ChangedAt == nil || resetStatus.ChangedAt.Format(time.RFC3339Nano) != want ||
		want == eventAt("user.create", "core.user", reset.ID) {
		t.Fatalf("reset person's status = %+v, want the reset %s, not the creation", resetStatus, want)
	}

	// (c) A person who signs in only through single sign-on has no local password and no date.
	// (d) A password no recorded event set (an account from before the ledger named it) has
	// no date either: never a guess.
	hash, err := auth.HashPassword("historical-secret1")
	if err != nil {
		t.Fatal(err)
	}
	var ssoOnly, historical model.User
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		if ssoOnly, err = as.Users().Create(ctx, model.User{Email: "sso@password-dates.example", DisplayName: "SSO", Status: model.StatusActive, SsoSubject: "https://idp.password-dates.example|sso-subject"}); err != nil {
			return err
		}
		historical, err = as.Users().Create(ctx, model.User{Email: "historical@password-dates.example", DisplayName: "Historical", Status: model.StatusActive, PasswordHash: hash})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := status(unscopedSession(ssoOnly.ID)); got["local_password"] != false || len(got) != 1 {
		t.Fatalf("single sign-on person's status = %v, want only local_password false", got)
	}
	if got := status(unscopedSession(historical.ID)); got["local_password"] != true || len(got) != 1 {
		t.Fatalf("password without a recorded event = %v, want local_password true and no date", got)
	}
}
