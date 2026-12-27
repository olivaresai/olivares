// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/connectv1"
)

// When the license service definitively refuses `olivares license connect refresh` (403), the
// command ends this server's saved instance lease through the edition port and tells the operator
// that paid work stops, stored data stays readable, and to check the customer portal. Non-403
// failures (409, 5xx) leave the lease untouched.
func TestRefusedConnectRefreshEndsLeaseAndSaysSo(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })

	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	_ = c.bind()

	var calls int
	var gotRefusal string
	var gotAt time.Time
	var held bool
	var portErr error
	wantDir := c.dir
	thisEdition.endInstanceLease = func(cs *connectStore, refusal string, at time.Time) (bool, error) {
		calls++
		gotRefusal = refusal
		gotAt = at
		if cs == nil || cs.dataDir != wantDir {
			t.Errorf("endInstanceLease received store %v; want dataDir %q", cs, wantDir)
		}
		return held, portErr
	}

	t.Run("403 ends the held lease and prints guidance", func(t *testing.T) {
		calls, gotRefusal, gotAt, held, portErr = 0, "", time.Time{}, true, nil
		stub.mu.Lock()
		stub.refuse["refresh"] = stubRefusal{http.StatusForbidden, "authority_denied"}
		stub.mu.Unlock()
		code, _, stderr, _ := runCLIExit(t, "license", "connect", "refresh", "--data-dir", c.dir)
		if code != exitcode.Auth {
			t.Fatalf("403 refresh exit = %d; want Auth (%d)", code, exitcode.Auth)
		}
		if calls != 1 || gotRefusal != "authority_denied" || gotAt.IsZero() {
			t.Fatalf("endInstanceLease calls=%d refusal=%q at=%v; want 1, authority_denied, non-zero", calls, gotRefusal, gotAt)
		}
		for _, want := range []string{"lease has ended", "stops paid work", "everything stored stays readable", "customer portal"} {
			if !strings.Contains(stderr, want) {
				t.Fatalf("stderr = %q; want %q", stderr, want)
			}
		}
	})

	t.Run("403 with no saved lease prints no lease-ended notice", func(t *testing.T) {
		calls, gotRefusal, held, portErr = 0, "", false, nil
		stub.mu.Lock()
		stub.refuse["refresh"] = stubRefusal{http.StatusForbidden, "binding_denied"}
		stub.mu.Unlock()
		code, _, stderr, _ := runCLIExit(t, "license", "connect", "refresh", "--data-dir", c.dir)
		if code != exitcode.Auth {
			t.Fatalf("403 refresh exit = %d; want Auth", code)
		}
		if calls != 1 || gotRefusal != "binding_denied" {
			t.Fatalf("endInstanceLease calls=%d refusal=%q; want 1, binding_denied", calls, gotRefusal)
		}
		if strings.Contains(stderr, "lease has ended") {
			t.Fatalf("stderr unexpectedly claimed a lease ended: %q", stderr)
		}
	})

	t.Run("403 when ending the lease fails warns clearly", func(t *testing.T) {
		calls, held, portErr = 0, false, errors.New("disk full")
		stub.mu.Lock()
		stub.refuse["refresh"] = stubRefusal{http.StatusForbidden, "authority_denied"}
		stub.mu.Unlock()
		code, _, stderr, _ := runCLIExit(t, "license", "connect", "refresh", "--data-dir", c.dir)
		if code != exitcode.Auth {
			t.Fatalf("403 refresh exit = %d; want Auth", code)
		}
		if calls != 1 || !strings.Contains(stderr, "could not be ended here (disk full)") {
			t.Fatalf("calls=%d stderr=%q; want warning naming the error", calls, stderr)
		}
	})

	for _, tc := range []struct {
		name   string
		status int
		code   string
		want   int
	}{
		{"409 conflict leaves lease untouched", http.StatusConflict, "operation_conflict", exitcode.Conflict},
		{"503 unavailable leaves lease untouched", http.StatusServiceUnavailable, "authority_unavailable", exitcode.Server},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, held, portErr = 0, true, nil
			stub.mu.Lock()
			stub.refuse["refresh"] = stubRefusal{tc.status, tc.code}
			stub.mu.Unlock()
			code, _, _, _ := runCLIExit(t, "license", "connect", "refresh", "--data-dir", c.dir)
			if code != tc.want {
				t.Fatalf("%s exit = %d; want %d", tc.name, code, tc.want)
			}
			if calls != 0 {
				t.Fatalf("%s called endInstanceLease %d times; want 0", tc.name, calls)
			}
		})
	}

	t.Run("upgrade connect refresh also ends lease on 403", func(t *testing.T) {
		calls, gotRefusal, held, portErr = 0, "", true, nil
		stub.mu.Lock()
		stub.refuse["refresh"] = stubRefusal{http.StatusForbidden, "authority_denied"}
		stub.mu.Unlock()
		var out bytes.Buffer
		_, _, err := connectRefreshForUpgrade(context.Background(), &upgradeOptions{dataDir: c.dir, channel: "stable"}, &out)
		if err == nil {
			t.Fatal("connectRefreshForUpgrade against 403 succeeded")
		}
		if calls != 1 || gotRefusal != "authority_denied" {
			t.Fatalf("endInstanceLease calls=%d refusal=%q; want 1, authority_denied", calls, gotRefusal)
		}
		if !strings.Contains(out.String(), "lease has ended") {
			t.Fatalf("upgrade refresh output = %q; want lease-ended notice", out.String())
		}
	})

	t.Run("non-clean or non-lease-ending answers leave lease untouched", func(t *testing.T) {
		type wireAnswer struct {
			status    int
			headers   map[string]string
			body      string
			wantExit  int
			wantRetry bool
			wantMsg   string
		}
		var mu sync.Mutex
		var nextAnswer wireAnswer
		rawSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == connectv1.PathChallenges {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set(connectv1.HeaderProtocol, connectv1.Protocol)
				w.Header().Set("Cache-Control", "no-store")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"challenge_id": "ch_refused",
					"nonce":        "nonce_refused",
					"expires_at":   time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
					"origin":       "http://" + r.Host,
					"method":       "POST",
					"path":         connectv1.PathRefresh,
					"domain":       connectv1.Domain,
				})
				return
			}
			mu.Lock()
			ans := nextAnswer
			mu.Unlock()
			for k, v := range ans.headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(ans.status)
			_, _ = w.Write([]byte(ans.body))
		}))
		t.Cleanup(rawSrv.Close)

		connectHeaders := func(code string) map[string]string {
			h := map[string]string{
				"Content-Type":           "application/json",
				connectv1.HeaderProtocol: connectv1.Protocol,
				"Cache-Control":          "no-store",
			}
			if code != "" {
				h[connectv1.HeaderError] = code
			}
			return h
		}

		cases := []struct {
			name string
			ans  wireAnswer
		}{
			{
				name: "403 malformed non-JSON body",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders("authority_denied"),
					body:      "<html>not json</html>",
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   "strict JSON",
				},
			},
			{
				name: "403 unknown error code",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders("rate_limited"),
					body:      `{"error":"rate_limited","action":"slow down"}`,
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   "unrecognized",
				},
			},
			{
				name: "403 header and body code mismatch",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders("authority_denied"),
					body:      `{"error":"binding_denied","action":"not bound"}`,
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   "does not match",
				},
			},
			{
				name: "403 credential_reissue_required",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders("credential_reissue_required"),
					body:      `{"error":"credential_reissue_required","action":"reissue"}`,
					wantExit:  exitcode.Auth,
					wantRetry: false,
					wantMsg:   "credential_reissue_required",
				},
			},
			{
				name: "403 empty body",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders("authority_denied"),
					body:      "",
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   "empty body",
				},
			},
			{
				name: "403 missing error header",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders(""),
					body:      `{"error":"authority_denied"}`,
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   connectv1.HeaderError,
				},
			},
			{
				name: "403 without protocol header",
				ans: wireAnswer{
					status: http.StatusForbidden,
					headers: map[string]string{
						"Content-Type":        "application/json",
						"Cache-Control":       "no-store",
						connectv1.HeaderError: "authority_denied",
					},
					body:      `{"error":"authority_denied"}`,
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   connectv1.HeaderProtocol,
				},
			},
			{
				name: "403 proxy HTML page",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   map[string]string{"Content-Type": "text/html"},
					body:      "<html><body><h1>403 Forbidden</h1><p>Blocked by proxy</p></body></html>",
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   connectv1.HeaderProtocol,
				},
			},
			{
				name: "200 with refusal body",
				ans: wireAnswer{
					status:    http.StatusOK,
					headers:   connectHeaders("authority_denied"),
					body:      `{"error":"authority_denied","action":"not current"}`,
					wantExit:  exitcode.Indeterminate,
					wantRetry: true,
					wantMsg:   "malformed",
				},
			},
			{
				name: "403 approval_required does not end lease",
				ans: wireAnswer{
					status:    http.StatusForbidden,
					headers:   connectHeaders("approval_required"),
					body:      `{"error":"approval_required","action":"approve"}`,
					wantExit:  exitcode.Auth,
					wantRetry: false,
					wantMsg:   "approval_required",
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rawDir := t.TempDir()
				cs, err := openConnectStore(rawDir, time.Now)
				if err != nil {
					t.Fatal(err)
				}
				id, _, err := cs.ensureIdentity("current")
				if err != nil {
					_ = cs.Close()
					t.Fatal(err)
				}
				if err := cs.saveState(&connectState{
					Endpoint:   rawSrv.URL,
					Provider:   "dodo",
					BusinessID: "bus_1",
					HolderID:   "sub_1",
					LicenseID:  "lic_1",
					Purpose:    "production",
					Channel:    "stable",
					Binding:    &connectBinding{DeploymentID: "dep_refused", PopKID: id.KID, BindingEpoch: 1, Status: "active"},
				}); err != nil {
					_ = cs.Close()
					t.Fatal(err)
				}
				if err := cs.Close(); err != nil {
					t.Fatal(err)
				}

				mu.Lock()
				nextAnswer = tc.ans
				mu.Unlock()
				wantDir = rawDir
				calls, gotRefusal, held, portErr = 0, "", true, nil

				code, _, stderr, runErr := runCLIExit(t, "license", "connect", "refresh", "--data-dir", rawDir)
				if calls != 0 {
					t.Fatalf("%s called endInstanceLease %d times (refusal=%q); want 0", tc.name, calls, gotRefusal)
				}
				if code != tc.ans.wantExit {
					t.Fatalf("%s exit = %d (%v); want %d\nstderr=%s", tc.name, code, runErr, tc.ans.wantExit, stderr)
				}
				if strings.Contains(stderr, "lease has ended") {
					t.Fatalf("%s falsely reported lease ended:\n%s", tc.name, stderr)
				}
				msg := stderr
				if runErr != nil {
					msg += "\n" + runErr.Error()
				}
				if !strings.Contains(msg, tc.ans.wantMsg) {
					t.Fatalf("%s message missing %q:\n%s", tc.name, tc.ans.wantMsg, msg)
				}
				st, serr := readConnectState(connectDir(rawDir))
				if serr != nil || st == nil {
					t.Fatalf("%s readConnectState: %v", tc.name, serr)
				}
				if kept := st.Pending != nil; kept != tc.ans.wantRetry {
					t.Fatalf("%s pending kept = %v; want %v", tc.name, kept, tc.ans.wantRetry)
				}

				// upgrade --connect refresh shares the same rule.
				var upOut bytes.Buffer
				_, _, upErr := connectRefreshForUpgrade(context.Background(), &upgradeOptions{dataDir: rawDir, channel: "stable"}, &upOut)
				if upErr == nil {
					t.Fatalf("%s connectRefreshForUpgrade unexpectedly succeeded", tc.name)
				}
				if calls != 0 || strings.Contains(upOut.String(), "lease has ended") {
					t.Fatalf("%s upgrade refresh ended lease: calls=%d out=%q", tc.name, calls, upOut.String())
				}
			})
		}
	})
}

// When the license service's refusal ended this server's lease, `license status`, `LicenseStatus`,
// `LicenseDisplay` (/v1/server-info), and `olivares version` (editionSummary) agree on one state:
// none says the license renews by itself or is simply valid, and the warning names since when,
// what still works, and where to look. While a 409 refusal lets the unspent lease run, the
// license still covers this server and keeps its renewal state and lease end.
func TestRefusalThatEndedTheLeaseIsOneState(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.name = "enterprise"

	svc, _, _ := newTestLicenseService(t)
	dir := svc.dataDir
	ctx := context.Background()
	priv := license.DevPrivateKey()
	if priv == nil {
		t.Skip("this build embeds no dev key")
	}
	blob := trustTestCredential(t, priv, "dep_prod_01", 1, time.Now().UTC().Add(-time.Hour))
	if _, err := svc.InstallLicense(ctx, blob, false); err != nil {
		t.Fatal(err)
	}
	writeConnectedState(t, dir, connectState{Binding: &connectBinding{DeploymentID: "dep_prod_01", Status: "active"}})
	t.Setenv("OLIVARES_DATA_DIR", dir)

	endedAt := time.Date(2026, 12, 6, 22, 10, 0, 0, time.UTC)

	t.Run("403 refusal that ended the lease with timestamp", func(t *testing.T) {
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalRefused, time.Time{}, "authority_denied", endedAt
		}
		thisEdition.licenseActiveHere = func(license.Verified, string) bool { return true }

		wantWarning := "license renewal refused by the license service: the license no longer covers this server; since 2026-12-06T22:10:00Z " + license.LeaseEndedNext

		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Renewal != license.RenewalRefused || st.RenewalWarning != wantWarning || st.InstanceLeaseUntil != nil ||
			st.RenewedBy != "" || st.RenewalNote != "" || st.ActiveOnThisServer {
			t.Fatalf("LicenseStatus = %+v; want refused with warning %q and no renewed_by/lease/active", st, wantWarning)
		}
		if disp := svc.LicenseDisplay(); disp.RenewedBy != "" {
			t.Fatalf("LicenseDisplay.RenewedBy = %q; want empty", disp.RenewedBy)
		}

		code, stdout, stderr, err := runCLIExit(t, "license", "status", "--data-dir", dir, "-o", "json")
		if code != exitcode.OK || err != nil {
			t.Fatalf("license status: %d %v %s", code, err, stderr)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("license status JSON: %v\n%s", err, stdout)
		}
		if got["renewal"] != license.RenewalRefused || got["renewal_warning"] != wantWarning ||
			got["instance_lease_until"] != nil || got["renewed_by"] != nil || got["renewal_note"] != nil {
			t.Fatalf("offline license status = %v; want refused with %q and no renewed_by/renewal_note", got, wantWarning)
		}

		wantSummary := "Community, license no longer covering this server since 2026-12-06T22:10:00Z (renewal refused)"
		if s := editionSummary(""); s != wantSummary {
			t.Fatalf("editionSummary() = %q; want %q", s, wantSummary)
		}
	})

	t.Run("a refused renewal while the lease still runs says no «nothing to do»", func(t *testing.T) {
		until := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalRefused, until, "authority_denied", time.Time{}
		}
		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Renewal != license.RenewalRefused || st.InstanceLeaseUntil == nil || st.RenewalNote != "" {
			t.Fatalf("LicenseStatus = %+v; want refused, its lease, and no renewal_note", st)
		}
		code, stdout, stderr, err := runCLIExit(t, "license", "status", "--data-dir", dir, "-o", "json")
		if code != exitcode.OK || err != nil {
			t.Fatalf("license status: %d %v %s", code, err, stderr)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatal(err)
		}
		if got["renewal"] != license.RenewalRefused || got["renewal_note"] != nil {
			t.Fatalf("license status = %v; want refused and no renewal_note", got)
		}
	})

	t.Run("403 refusal without leaseEnded timestamp omits since", func(t *testing.T) {
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalRefused, time.Time{}, "binding_denied", time.Time{}
		}

		wantWarning := "license renewal refused by the license service: this server is no longer the one this license is activated on; " + license.LeaseEndedNext
		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.RenewalWarning != wantWarning || st.RenewedBy != "" {
			t.Fatalf("LicenseStatus warning=%q renewed_by=%q; want %q and empty", st.RenewalWarning, st.RenewedBy, wantWarning)
		}
		if s := editionSummary(""); s != "Community, license no longer covering this server (renewal refused)" {
			t.Fatalf("editionSummary() = %q", s)
		}
	})

	t.Run("not_renewed lease suppresses renewed_by and updates version summary", func(t *testing.T) {
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalNotRenewed, endedAt, "", time.Time{}
		}

		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Renewal != license.RenewalNotRenewed || st.RenewedBy != "" || st.RenewalNote != "" {
			t.Fatalf("not_renewed LicenseStatus = %+v; want empty renewed_by", st)
		}
		if s := editionSummary(""); s != "Community, license not renewed on this server since 2026-12-06T22:10:00Z" {
			t.Fatalf("editionSummary() = %q", s)
		}
	})

	t.Run("409 refusal while lease still runs keeps renewed_by and valid summary", func(t *testing.T) {
		leaseUntil := time.Now().UTC().Add(12 * time.Hour).Truncate(time.Second)
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalRefused, leaseUntil, "operation_conflict", time.Time{}
		}
		thisEdition.licenseActiveHere = func(license.Verified, string) bool { return true }

		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Renewal != license.RenewalRefused || st.InstanceLeaseUntil == nil ||
			st.RenewedBy != license.RenewedByService || !st.ActiveOnThisServer ||
			strings.Contains(st.RenewalWarning, license.LeaseEndedNext) {
			t.Fatalf("running 409 LicenseStatus = %+v; want active lease with renewed_by=service and no ended-lease text", st)
		}
		if s := editionSummary(""); s != "Community, license valid" {
			t.Fatalf("running 409 editionSummary() = %q; want Community, license valid (its test product entitles no edition)", s)
		}
	})

	// A commercial overlay that still fills the three-value licenseRenewal reports the same state,
	// with no end time; one that fills licenseLeaseRenewal is the one read, even next to the other.
	t.Run("the three-value port reports the refusal without since, and the four-value port wins", func(t *testing.T) {
		thisEdition.licenseLeaseRenewal = nil
		thisEdition.licenseRenewal = func(license.Verified, string) (string, time.Time, string) {
			return license.RenewalRefused, time.Time{}, "authority_denied"
		}
		thisEdition.licenseActiveHere = func(license.Verified, string) bool { return true }

		wantWarning := "license renewal refused by the license service: the license no longer covers this server; " + license.LeaseEndedNext
		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Renewal != license.RenewalRefused || st.RenewalWarning != wantWarning || st.InstanceLeaseUntil != nil || st.ActiveOnThisServer {
			t.Fatalf("three-value LicenseStatus = %+v; want refused with %q and no lease/active", st, wantWarning)
		}

		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalRefused, time.Time{}, "authority_denied", endedAt
		}
		wantWarning = "license renewal refused by the license service: the license no longer covers this server; since 2026-12-06T22:10:00Z " + license.LeaseEndedNext
		if st, err = svc.LicenseStatus(ctx); err != nil {
			t.Fatal(err)
		}
		if st.RenewalWarning != wantWarning {
			t.Fatalf("both ports filled: warning %q; want the four-value port's %q", st.RenewalWarning, wantWarning)
		}
		thisEdition.licenseRenewal = nil
	})

	t.Run("grace license whose refusal ended the lease suppresses renewed_by and reports ended state", func(t *testing.T) {
		graceBlob := trustTestGraceCredential(t, priv, "dep_prod_01", 1, time.Now().UTC())
		if _, err := svc.InstallLicense(ctx, graceBlob, false); err != nil {
			t.Fatal(err)
		}
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalRefused, time.Time{}, "authority_denied", endedAt
		}
		thisEdition.licenseActiveHere = func(license.Verified, string) bool { return true }

		wantWarning := "license renewal refused by the license service: the license no longer covers this server; since 2026-12-06T22:10:00Z " + license.LeaseEndedNext
		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Status != string(license.StatusGrace) {
			t.Fatalf("fixture status = %q; want grace", st.Status)
		}
		if st.Renewal != license.RenewalRefused || st.RenewalWarning != wantWarning || st.InstanceLeaseUntil != nil ||
			st.RenewedBy != "" || st.RenewalNote != "" || st.ActiveOnThisServer {
			t.Fatalf("grace ended LicenseStatus = %+v; want refused with %q and no renewed_by/lease/active", st, wantWarning)
		}
		if disp := svc.LicenseDisplay(); disp.RenewedBy != "" {
			t.Fatalf("grace ended LicenseDisplay.RenewedBy = %q; want empty", disp.RenewedBy)
		}
		if s := editionSummary(""); s != "Business, license no longer covering this server since 2026-12-06T22:10:00Z (renewal refused)" {
			t.Fatalf("grace ended editionSummary() = %q", s)
		}
	})

	// Remove the temporary license override check cleanly for any later subtest.
	_ = os.Remove(licenseDataDirPath(dir))
}

func trustTestGraceCredential(t *testing.T, priv ed25519.PrivateKey, deployment string, epoch int, now time.Time) string {
	t.Helper()
	kid, err := license.KeyID(priv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	iat := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	paidThrough := now.Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	graceEnd := now.Add(48 * time.Hour).UTC().Format(time.RFC3339)
	payload := fmt.Sprintf(`{"schema":"olivares.commercial.credential.v3","serial":"cred_grace_%s","issue_seq":2,"key_id":%q,`+
		`"key_epoch":%d,"issued_at":%q,"not_before":%q,"entity_id":"cus_1","deployment_id":%q,"purpose":"production",`+
		`"licensee":{"display_name":"Trust Test S.L."},"grants":[{"grant_id":"gr_base","order_line_id":"ol_base",`+
		`"product_id":"self_hosted.business","kind":"base","cadence":"year","paid_through":%q,`+
		`"expires_at":%q,"issuance_phase":"renewal_grace","guarantee_deadline":null,`+
		`"promotion_hold_deadline":null,"lease_until":null,"grace_reason":"renewal_failure","grace_ends_at":%q}]}`,
		deployment, kid, epoch, iat, iat, deployment, paidThrough, graceEnd, graceEnd)
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(payload)) + "." + enc.EncodeToString(ed25519.Sign(priv, []byte(payload)))
}
