// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
)

// newTestLicenseService wires a real authenticator over an in-memory store (so the
// downgrade-acknowledge guard runs against a LIVE active-user count) plus a holder and
// service over a temp data dir. It returns the service, the authenticator and the
// mutable env map the override tests poke.
func newTestLicenseService(t *testing.T) (*licenseService, *auth.Authenticator, map[string]string) {
	t.Helper()
	ctx := context.Background()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	authr := auth.NewAuthenticator(st, nil).WithSeatPolicy(auth.NewCommunitySeatPolicy())
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	svc := newLicenseService(holder, authr, t.TempDir(), "", getenv, "community", discardLogger())
	return svc, authr, env
}

func fillActiveUsers(t *testing.T, a *auth.Authenticator, n int) {
	t.Helper()
	ctx := context.Background()
	if _, err := a.BootstrapSuperadmin(ctx, "admin@acme.test", "supersecret-pw"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	actor := mustTestOperator("admin")
	for i := 0; i < n-1; i++ {
		if _, err := a.CreateUser(ctx, actor, auth.NewUser{Email: fmt.Sprintf("u%d@acme.test", i), DisplayName: "U", Password: "password-1x"}); err != nil {
			t.Fatalf("create user %d: %v", i, err)
		}
	}
}

// assertNoPeopleCount fails when the license answer, as the route and the CLI print it, names a
// people count: a key about users, seats or people, with any value, a zero or an «unlimited»
// included (EDITIONS.md rule 6).
func assertNoPeopleCount(t *testing.T, st api.LicenseStatus) {
	t.Helper()
	body, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	for k := range fields {
		if regexp.MustCompile(`(?i)users?\b|users?_|seats?|people|head_?count`).MatchString(k) {
			t.Errorf("the license answer names a people count, key %q: %s", k, body)
		}
	}
}

// With people on the server, no license state answers a count of them: not the live active
// accounts, not a seat limit, not an attested figure.
func TestLicenseAnswerNamesNoPeopleCount(t *testing.T) {
	svc, authr, _ := newTestLicenseService(t)
	ctx := context.Background()
	fillActiveUsers(t, authr, 8)

	st, err := svc.LicenseStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertNoPeopleCount(t, st)

	blob := signTestLicense(t, license.Claims{Licensee: "Acme", MaxUsers: 50, IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(24 * time.Hour)})
	if st, err = svc.InstallLicense(ctx, blob, false); err != nil {
		t.Fatal(err)
	}
	assertNoPeopleCount(t, st)
}

// A clean install of a valid license verifies, persists to the canonical file and
// HOT-APPLIES (the holder lifts immediately), with the file readable on disk.
func TestLicenseServiceInstallHotApplies(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	ctx := context.Background()
	blob := signTestLicense(t, license.Claims{Licensee: "Acme", MaxUsers: 50, IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(24 * time.Hour)})

	st, err := svc.InstallLicense(ctx, blob, false)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if st.Status != "valid" || st.Licensee != "Acme" {
		t.Fatalf("status = %+v, want valid/Acme", st)
	}
	if st.Source != licenseSourceDataDir {
		t.Fatalf("source = %q, want data-dir", st.Source)
	}
	// Hot-applied: the holder lifts now, no restart.
	if c, ok := svc.holder.claims(); !ok || c.MaxUsers != 50 {
		t.Fatalf("holder claims after install = (%+v,%v), want MaxUsers=50", c, ok)
	}
	// Persisted on disk.
	if _, err := os.Stat(licenseDataDirPath(svc.dataDir)); err != nil {
		t.Fatalf("license file not written: %v", err)
	}
}

// B10: a license attesting FEWER seats than the deployment runs is not a downgrade
// any more — accounts are unlimited in every tier — so it installs with no
// acknowledge, and account creation keeps working afterwards.
func TestLicenseServiceSeatAttestationNeverBlocksInstall(t *testing.T) {
	svc, authr, _ := newTestLicenseService(t)
	ctx := context.Background()
	fillActiveUsers(t, authr, 8) // well past the old cap of 3

	blob := signTestLicense(t, license.Claims{Licensee: "Acme", MaxUsers: 1, IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(24 * time.Hour)})
	st, err := svc.InstallLicense(ctx, blob, false) // NO acknowledge
	if err != nil {
		t.Fatalf("install of a 1-seat attestation over 8 active accounts must succeed: %v", err)
	}
	assertNoPeopleCount(t, st)
	// And the attested figure did not become a runtime limit.
	actor := mustTestOperator("admin")
	if _, err := authr.CreateUser(ctx, actor, auth.NewUser{Email: "after-install@acme.test", DisplayName: "U"}); err != nil {
		t.Fatalf("account creation under a 1-seat attestation: %v", err)
	}
}

// B10: a license LAPSE (expiry, or removing it outright) must never degrade the
// deployment to the old community cap of 3 — the downgrade-to-3 is gone. This is the
// regression test for "retirar el downgrade a 3".
func TestLicenseServiceLapseDoesNotCapUsers(t *testing.T) {
	svc, authr, _ := newTestLicenseService(t)
	ctx := context.Background()
	fillActiveUsers(t, authr, 12) // 12 active accounts under a licensed deployment
	actor := mustTestOperator("admin")

	// An EXPIRED license, past its profile's grace window (30d by default) so the
	// status is "expired" and not "grace": the old behavior dropped the entitlement
	// to 3 seats at exactly this point.
	expired := signTestLicense(t, license.Claims{
		Licensee: "Acme", MaxUsers: 50,
		IssuedAt:  time.Now().UTC().Add(-400 * 24 * time.Hour),
		ExpiresAt: time.Now().UTC().Add(-90 * 24 * time.Hour),
	})
	st, err := svc.InstallLicense(ctx, expired, false)
	if err != nil {
		t.Fatalf("installing an expired license must succeed (it just reports expired): %v", err)
	}
	if st.Status != "expired" {
		t.Fatalf("status = %q, want expired", st.Status)
	}
	assertNoPeopleCount(t, st)
	if _, err := authr.CreateUser(ctx, actor, auth.NewUser{Email: "after-expiry@acme.test", DisplayName: "U"}); err != nil {
		t.Fatalf("account creation after a license lapse: %v", err)
	}

	// Removing the license entirely (back to the community edition) — no acknowledge,
	// no cap, and creation still works with far more than 3 active accounts.
	st, err = svc.UninstallLicense(ctx, false)
	if err != nil {
		t.Fatalf("uninstall with 13 active accounts must succeed without acknowledge: %v", err)
	}
	if st.Status != "none" {
		t.Fatalf("after uninstall status = %q, want none", st.Status)
	}
	assertNoPeopleCount(t, st)
	if _, err := authr.CreateUser(ctx, actor, auth.NewUser{Email: "after-uninstall@acme.test", DisplayName: "U"}); err != nil {
		t.Fatalf("account creation on the community edition: %v", err)
	}
	count, _, err := authr.ActiveUserCount(ctx, 10000)
	if err != nil {
		t.Fatalf("ActiveUserCount: %v", err)
	}
	if count != 14 {
		t.Fatalf("active users = %d, want 14 (12 seeded + one after expiry + one after uninstall)", count)
	}
}

// An invalid blob is refused before anything is persisted (a paste/format error).
func TestLicenseServiceRejectsInvalidBlob(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	if _, err := svc.InstallLicense(context.Background(), "not-a-valid-license", false); !errors.Is(err, api.ErrLicenseInvalid) {
		t.Fatalf("invalid blob err = %v, want ErrLicenseInvalid", err)
	}
	if _, err := os.Stat(licenseDataDirPath(svc.dataDir)); !os.IsNotExist(err) {
		t.Fatal("an invalid blob must not be persisted")
	}
}

// When a higher-precedence boot override is active, console/CLI install is refused
// (it would write a shadowed file) — honest, not a silent no-op.
func TestLicenseServiceRefusesUnderExternalOverride(t *testing.T) {
	svc, _, env := newTestLicenseService(t)
	env["OLIVARES_LICENSE"] = "some-inline-blob"
	blob := signTestLicense(t, license.Claims{Licensee: "Acme", IssuedAt: time.Now().UTC()})
	if _, err := svc.InstallLicense(context.Background(), blob, false); !errors.Is(err, api.ErrLicenseManagedExternally) {
		t.Fatalf("install under override err = %v, want ErrLicenseManagedExternally", err)
	}
	if _, err := svc.UninstallLicense(context.Background(), true); !errors.Is(err, api.ErrLicenseManagedExternally) {
		t.Fatalf("uninstall under override err = %v, want ErrLicenseManagedExternally", err)
	}
}

// Uninstall removes the file and hot-reverts to community; the status reads "none".
func TestLicenseServiceUninstall(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	ctx := context.Background()
	blob := signTestLicense(t, license.Claims{Licensee: "Acme", MaxUsers: 50, IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(24 * time.Hour)})
	if _, err := svc.InstallLicense(ctx, blob, false); err != nil {
		t.Fatalf("install: %v", err)
	}
	st, err := svc.UninstallLicense(ctx, false)
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if st.Status != "none" {
		t.Fatalf("status after uninstall = %q, want none", st.Status)
	}
	if _, ok := svc.holder.claims(); ok {
		t.Fatal("after uninstall the holder must not lift")
	}
	if _, err := os.Stat(licenseDataDirPath(svc.dataDir)); !os.IsNotExist(err) {
		t.Fatal("license file must be removed on uninstall")
	}
}

// LicenseDisplay is the cheap, no-DB live status for server-info, and it tracks the
// live holder.
func TestLicenseServiceDisplayTracksHolder(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	if d := svc.LicenseDisplay(); d.Status != "none" {
		t.Fatalf("initial display = %q, want none", d.Status)
	}
	// CHANGED BY: the fixture carries a TERM. It used to be issued without an
	// expiry and expect "perpetual"; v8 is term-only, so a termless blob would now read
	// "expired" and this test would be asserting the wrong thing about a live license.
	now := time.Now().UTC()
	blob := signTestLicense(t, license.Claims{
		Licensee: "Acme", Plan: "commercial", SupportTier: "enterprise",
		IssuedAt: now, ExpiresAt: now.Add(30 * 24 * time.Hour),
	})
	if _, err := svc.InstallLicense(context.Background(), blob, false); err != nil {
		t.Fatalf("install: %v", err)
	}
	d := svc.LicenseDisplay()
	if d.Status != "valid" || d.Licensee != "Acme" {
		t.Fatalf("display after install = (%q,%q), want valid/Acme", d.Status, d.Licensee)
	}
	// The attested display-only labels surface on the cheap server-info path.
	if d.Plan != "commercial" || d.SupportTier != "enterprise" {
		t.Fatalf("display labels = (plan=%q, support=%q), want commercial/enterprise", d.Plan, d.SupportTier)
	}
}

// The console must state only the grace the issuer actually signed.
func TestLicenseStatusPublishesOnlyAttestedGrace(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, grace := range []time.Duration{0, 48 * time.Hour} {
		term := now.Add(25 * 24 * time.Hour)
		claims := license.Claims{Licensee: "Expiry fixture", IssuedAt: now, ExpiresAt: term}
		if grace > 0 {
			claims.GraceUntil = term.Add(grace)
		}
		status, err := svc.InstallLicense(context.Background(), signTestLicense(t, claims), false)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var until time.Time
		if raw := fields["grace_until"]; raw != nil {
			if err := json.Unmarshal(raw, &until); err != nil {
				t.Fatal(err)
			}
		}
		if grace == 0 && !until.IsZero() {
			t.Fatalf("unsigned grace was invented: %s", until)
		}
		if grace > 0 && !until.Equal(claims.GraceUntil) {
			t.Fatalf("signed grace = %s, want %s", until, claims.GraceUntil)
		}
	}
}

func TestLicenseFingerprintIdentifiesOnlyVerifiedInstalledMaterial(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	ctx := context.Background()
	blob := signTestLicense(t, license.Claims{Licensee: "Acme", IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour)})
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(blob))))
	for _, tc := range []struct{ name, material, want string }{
		{"absent", "", ""}, {"verified", " \n" + blob + "\r\n", want}, {"unverified", "invalid-material", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want != "" {
				if _, err := svc.InstallLicense(ctx, tc.material, false); err != nil {
					t.Fatalf("install verified material: %v", err)
				}
			} else {
				svc.holder.set(licenseSource{Kind: licenseSourceDataDir, Blob: tc.material})
			}
			status, err := svc.LicenseStatus(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && status.Status != "valid" {
				t.Fatalf("control: installed license status = %q, want verified valid", status.Status)
			}
			data, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(data, &wire); err != nil {
				t.Fatal(err)
			}
			fp, present := wire["license_fingerprint"]
			if tc.want == "" {
				if present {
					t.Fatal("absent/unverified license received a fingerprint")
				}
				return
			}
			if !present || fp != tc.want {
				t.Fatalf("installed license fingerprint = %v, want SHA256 of trimmed signed material", fp)
			}
		})
	}
}
