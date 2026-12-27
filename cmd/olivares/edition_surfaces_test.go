// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	cryptorand "crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// surfaceReading is what one surface says: the edition this server grants now and, where the
// surface shows the license itself, the edition that license names and its state.
type surfaceReading struct {
	granted, named, state string
}

// editionSurfaceCredential is a live-signed v3 credential whose base line is product, with a term
// that ends at end (in the past for an expired license).
func editionSurfaceCredential(t *testing.T, product string, issued, end time.Time) string {
	t.Helper()
	f := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	return signBaseOnlyCredentialV3(t, f(issued), `{"grant_id":"gr_base","order_line_id":"ol_base","product_id":"`+product+
		`","kind":"base","cadence":"year","paid_through":"`+f(end)+`","expires_at":"`+f(end)+
		`","issuance_phase":"term","guarantee_deadline":null,"promotion_hold_deadline":null,"lease_until":null}`)
}

// editionSurfacesServer is the API of a licensed build over the license service of dir, with an
// administrator signed in: the console's license read and Settings › Edition, as a browser asks them.
func editionSurfacesServer(t *testing.T, dir string) (http.Handler, string) {
	t.Helper()
	ctx := context.Background()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, priv, err := ed25519.GenerateKey(cryptorand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	authr := auth.NewAuthenticator(st, nil)
	src, err := resolveLicense("", dir, osGetenv)
	if err != nil {
		t.Fatal(err)
	}
	holder := newDataDirLicenseHolder(dir, src, time.Now, discardLogger())
	svc := newLicenseService(holder, authr, dir, "", osGetenv, "enterprise", discardLogger())
	setupTok := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	srv, err := api.New(api.Options{
		Store: st, Authenticator: authr, Authorizer: auth.NewAuthorizer(nil), Signer: signer, SetupToken: setupTok,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test", Edition: "enterprise", License: svc,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	tok, _, err := setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	if code, body := editionSurfaceCall(t, h, http.MethodPost, "/v1/setup", "", map[string]any{
		"token": tok, "email": "root@example.test", "password": "supersecret1"}); code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, body)
	}
	code, body := editionSurfaceCall(t, h, http.MethodPost, "/v1/auth/login", "", map[string]any{
		"email": "root@example.test", "password": "supersecret1"})
	var login struct {
		Token string `json:"token"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &login) != nil || login.Token == "" {
		t.Fatalf("login = %d %s", code, body)
	}
	return h, login.Token
}

func editionSurfaceCall(t *testing.T, h http.Handler, method, path, token string, body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// liveStates are the license states that grant what the license names.
var liveStates = map[string]bool{"valid": true, "grace": true, "perpetual": true}

// TestEverySurfaceNamesOneEdition walks the four surfaces that name the edition on the licensed
// build (olivares version, olivares license status, the console's license read, Settings ›
// Edition) through a valid Engineer license, a valid Business license, an expired Business license
// and a removed license, and fails when two disagree: on the edition the server grants now, and,
// where a surface shows the license itself, on the edition it names and its state. An Engineer
// license read «Business» in `olivares version`, and an expired Business license read «Community»
// in the console's license read, before.
func TestEverySurfaceNamesOneEdition(t *testing.T) {
	if len(license.DefaultPublicKey()) == 0 {
		t.Skip("this build embeds no verification key")
	}
	previous, previousUnit := thisEdition, unitLicenseDataDir
	t.Cleanup(func() { thisEdition, unitLicenseDataDir = previous, previousUnit })
	thisEdition.name = "enterprise"
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	now := time.Now()
	versionLine := regexp.MustCompile(`^(\w+), license (.+)$`)

	for _, tc := range []struct {
		name, blob, granted, named, state string
	}{
		{"valid Engineer", editionSurfaceCredential(t, "self_hosted.engineer", now.Add(-time.Hour), now.Add(30*24*time.Hour)), "engineer", "engineer", "valid"},
		{"valid Business", editionSurfaceCredential(t, "self_hosted.business", now.Add(-time.Hour), now.Add(30*24*time.Hour)), "business", "business", "valid"},
		{"expired Business", editionSurfaceCredential(t, "self_hosted.business", now.Add(-60*24*time.Hour), now.Add(-24*time.Hour)), "community", "business", "expired"},
		{"removed", "", "community", "", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("OLIVARES_DATA_DIR", dir)
			unitLicenseDataDir = dir
			if tc.blob != "" {
				if err := os.WriteFile(licenseDataDirPath(dir), []byte(tc.blob+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := map[string]surfaceReading{}

			// olivares version: «<edition>, license <state>».
			line := editionSummary("")
			m := versionLine.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("olivares version says %q", line)
			}
			r := surfaceReading{named: map[string]string{"Engineer": "engineer", "Business": "business", "Enterprise": "enterprise"}[m[1]], state: m[2]}
			r.granted = license.EditionCommunity
			if liveStates[r.state] {
				r.granted = r.named
			}
			got["olivares version"] = r

			// olivares license status (offline, the data directory).
			code, stdout, stderr, err := runCLIExit(t, "license", "status", "--data-dir", dir, "-o", "json")
			if code != exitcode.OK || err != nil {
				t.Fatalf("license status: %d %v %s", code, err, stderr)
			}
			var cli struct {
				Status          string `json:"status"`
				LicensedEdition string `json:"licensed_edition"`
				LicenseEdition  string `json:"license_edition"`
			}
			if err := json.Unmarshal([]byte(stdout), &cli); err != nil {
				t.Fatalf("license status JSON: %v %s", err, stdout)
			}
			got["olivares license status"] = surfaceReading{granted: cli.LicensedEdition, named: cli.LicenseEdition, state: cli.Status}

			// The console's license read and Settings › Edition, from the running API.
			h, token := editionSurfacesServer(t, dir)
			code, body := editionSurfaceCall(t, h, http.MethodGet, "/v1/console/license", token, nil)
			var lic struct { // the JSON a browser reads
				Status          string `json:"status"`
				LicensedEdition string `json:"licensed_edition"`
				LicenseEdition  string `json:"license_edition"`
			}
			if code != http.StatusOK || json.Unmarshal(body, &lic) != nil {
				t.Fatalf("GET /v1/console/license = %d %s", code, body)
			}
			got["console license read"] = surfaceReading{granted: lic.LicensedEdition, named: lic.LicenseEdition, state: lic.Status}
			code, body = editionSurfaceCall(t, h, http.MethodGet, "/v1/console/edition/summary", token, nil)
			var summary struct {
				Edition string `json:"edition"`
			}
			if code != http.StatusOK || json.Unmarshal(body, &summary) != nil {
				t.Fatalf("GET /v1/console/edition/summary = %d %s", code, body)
			}
			got["Settings › Edition"] = surfaceReading{granted: summary.Edition}

			for surface, r := range got {
				if r.granted != tc.granted {
					t.Errorf("%s grants %q; want %q (every surface: %+v)", surface, r.granted, tc.granted, got)
				}
				if surface == "Settings › Edition" {
					continue // it names what runs, not the license
				}
				if r.named != tc.named || r.state != tc.state {
					t.Errorf("%s shows the license as %q, %q; want %q, %q (every surface: %+v)", surface, r.named, r.state, tc.named, tc.state, got)
				}
			}
		})
	}
}
