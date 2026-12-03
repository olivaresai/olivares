// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// `olivares admin passwordless` lists, from the host, every active account without a password,
// and `olivares admin password` gives one a one-time password: an account that signs in only
// through an identity provider this build does not carry is not locked out. The password
// needs --yes and an attributed operator; it ends the person's sessions, and the person
// changes it at the next sign-in.
func TestAdminPasswordGivesAPasswordlessAccountAWayIn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: slog.Default()})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "owner@acme.test", "supersecret-pw"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Users().Create(ctx, model.User{Email: "sso@acme.test", DisplayName: "Signs in through SSO",
			Status: model.StatusActive, SsoSubject: "https://idp.acme.test\x1fsso"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = eng.Close()

	exec := func(args ...string) (string, error) {
		cmd := newRootCmd()
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetContext(ctx)
		cmd.SetArgs(append(append([]string{"admin"}, args...), "--data-dir", dir))
		prepareCompositionTestBoot(t)
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := exec("passwordless", "-o", "json")
	if err != nil {
		t.Fatalf("passwordless: %v", err)
	}
	var listed []adminPasswordlessAccount
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed) != 1 || listed[0].Email != "sso@acme.test" {
		t.Fatalf("passwordless = %s (%v), want only sso@acme.test", out, err)
	}

	who := []string{"--actor", "ops-oncall", "--reason", "signs in only through SSO"}
	if _, err := exec(append([]string{"password", "--email", "sso@acme.test"}, who...)...); exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "pass --yes") {
		t.Fatalf("without --yes = %v, want a usage error that asks for --yes", err)
	}
	if _, err := exec("password", "--email", "sso@acme.test", "--yes"); err == nil || !strings.Contains(err.Error(), "--actor") {
		t.Fatalf("without --actor = %v, want the attribution refusal", err)
	}
	out, err = exec(append([]string{"password", "--email", "sso@acme.test", "--yes", "-o", "json"}, who...)...)
	if err != nil {
		t.Fatalf("password: %v", err)
	}
	var set adminPasswordResult
	if err := json.Unmarshal([]byte(out), &set); err != nil || len(set.Password) < 16 || strings.Contains(out, "sso@acme.test") {
		t.Fatalf("password = %s (%v), want a one-time password and no email", out, err)
	}

	prepareCompositionTestBoot(t)
	eng, err = boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: slog.Default()})
	if err != nil {
		t.Fatalf("reboot: %v", err)
	}
	defer func() { _ = eng.Close() }()
	token, _, err := eng.authr.Login(ctx, "sso@acme.test", set.Password, "fixture")
	if err != nil {
		t.Fatalf("sign-in with the one-time password: %v", err)
	}
	p, err := eng.authr.Authenticate(ctx, token)
	if err != nil || !p.PasswordChangeRequired {
		t.Fatalf("principal = %+v (%v), want a password the person must change", p, err)
	}
	if rest, err := eng.authr.PasswordlessAccounts(ctx); err != nil || len(rest) != 0 {
		t.Fatalf("passwordless after the password = %v (%v), want none", rest, err)
	}
}

// In a build without single sign-on, doctor names the accounts that sign in only through an
// identity provider and the host-local step that gives each a password; with none, it passes.
func TestDoctorNamesThePasswordlessAccounts(t *testing.T) {
	saved := thisEdition.withoutSingleSignOn
	t.Cleanup(func() { thisEdition.withoutSingleSignOn = saved })
	thisEdition.withoutSingleSignOn = func(context.Context, *auth.Authenticator, *slog.Logger) error { return nil }
	o := doctorOptions{binary: "olivares", dataDir: "/var/lib/olivares", timeout: 1e9}
	answer := func(body string) doctorDeps {
		return doctorDeps{runOutput: func(_ context.Context, name string, args ...string) (int, []byte, error) {
			if name != "olivares" || strings.Join(args, " ") != "admin passwordless --data-dir /var/lib/olivares -o json" {
				t.Fatalf("doctor ran %s %v", name, args)
			}
			return 0, []byte(body), nil
		}}
	}
	c := doctorPasswordlessCheck(context.Background(), answer(`[{"user_id":"u1","email":"sso@acme.test"}]`), o)
	if c.Status != "warn" || c.Required || !strings.Contains(c.Detail, "1 account(s)") || strings.Contains(c.Detail+c.Remediation, "sso@acme.test") ||
		!strings.Contains(c.Remediation, "olivares admin passwordless") || !strings.Contains(c.Remediation, "olivares admin password --email") {
		t.Fatalf("check = %+v, want a warning counting the accounts, naming no address, with the list and the step", c)
	}
	if c := doctorPasswordlessCheck(context.Background(), answer(`[]`), o); c.Status != "pass" {
		t.Fatalf("check with none = %+v, want pass", c)
	}
	thisEdition.withoutSingleSignOn = nil
	if c := doctorPasswordlessCheck(context.Background(), answer(`[]`), o); c.Status != "not_applicable" {
		t.Fatalf("check in a build with single sign-on = %+v, want not_applicable", c)
	}
}
