// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

type fakeRefreshClient struct {
	fn func(ctx context.Context, req RefreshRequest) (Refreshed, error)
}

func (f fakeRefreshClient) Refresh(ctx context.Context, req RefreshRequest) (Refreshed, error) {
	return f.fn(ctx, req)
}

func signTestCred(t *testing.T, priv ed25519.PrivateKey, instID string, now time.Time, ttl time.Duration) string {
	t.Helper()
	pub := priv.Public().(ed25519.PublicKey)
	kid, err := license.KeyID(pub)
	if err != nil {
		t.Fatal(err)
	}
	nowUTC := now.UTC().Truncate(time.Second)
	exp := nowUTC.Add(ttl)
	payload, err := json.Marshal(map[string]any{
		"schema":          "olivares.commercial.credential.v3",
		"serial":          "OLV-REF-1",
		"issue_seq":       1,
		"key_id":          kid,
		"key_epoch":       1,
		"issued_at":       nowUTC.Format(time.RFC3339),
		"not_before":      nowUTC.Format(time.RFC3339),
		"entity_id":       "cus_ref",
		"deployment_id":   instID,
		"purpose":         "production",
		"licensee":        map[string]string{"display_name": "Refresh Test"},
		"support_profile": "business",
		"max_users":       0,
		"clock_policy":    "local",
		"grants": []map[string]any{{
			"grant_id":                "gr_biz",
			"order_line_id":           "ol_biz",
			"product_id":              "self_hosted.business",
			"kind":                    "base",
			"cadence":                 "month",
			"paid_through":            exp.Format(time.RFC3339),
			"expires_at":              exp.Format(time.RFC3339),
			"issuance_phase":          "term",
			"guarantee_deadline":      nil,
			"promotion_hold_deadline": nil,
			"lease_until":             nil,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, payload))
}

func signTestOch2(t *testing.T, priv ed25519.PrivateKey, instID string, now time.Time) string {
	t.Helper()
	raw, err := json.Marshal(ChannelTokenClaims{
		Version:   2,
		Subject:   instID,
		LicenseID: "lic_ref",
		Set:       "biz",
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, raw)
	return ChannelTokenPrefix + base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestRefresherRenewsWritesFilesAndTouchesLicenseChanged(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	instID := "inst_0123456789abcdef01234567"
	rt := "ort_" + strings.Repeat("a", 64)
	if err := WriteRefreshState(dir, &RefreshState{
		InstanceID:   instID,
		RefreshToken: rt,
		RefreshAfter: now.Add(-time.Minute), // due
		Edition:      "business",
		State:        StateActive,
		ActivatedAt:  now.Add(-24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	newLic := signTestCred(t, priv, instID, now, 72*time.Hour)
	newTok := signTestOch2(t, priv, instID, now)
	var gotReq RefreshRequest
	reloaded := false
	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(_ context.Context, req RefreshRequest) (Refreshed, error) {
				gotReq = req
				return Refreshed{
					License:           newLic,
					RefreshAfter:      now.Add(12 * time.Hour),
					PackageCredential: &PackageCredential{Username: "license", Password: newTok},
				}, nil
			}}, nil
		},
		Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return now },
		OnReload:    func(context.Context) { reloaded = true },
	}

	res, err := r.RefreshOnce(context.Background(), false, 0)
	if err != nil {
		t.Fatalf("RefreshOnce failed: %v", err)
	}
	if res.Outcome != RefreshOutcomeRenewed {
		t.Fatalf("outcome = %q, want renewed", res.Outcome)
	}
	if gotReq.RefreshToken != rt || gotReq.Key != "" {
		t.Fatalf("refresh request carries the activation key: req = %+v", gotReq)
	}
	if !reloaded {
		t.Fatal("OnReload was not called")
	}
	gotLic, _ := os.ReadFile(filepath.Join(dir, "license.key"))
	if strings.TrimSpace(string(gotLic)) != newLic {
		t.Fatal("license.key was not updated")
	}
	gotTok, _ := os.ReadFile(filepath.Join(dir, ChannelCredentialFile))
	if strings.TrimSpace(string(gotTok)) != newTok {
		t.Fatal("channel-credential.tok was not updated")
	}
	if _, err := os.Stat(filepath.Join(dir, "public", LicenseChangedFile)); err != nil {
		t.Fatalf("public/%s was not touched: %v", LicenseChangedFile, err)
	}
}

func TestRefresherReReadsClockAfterRefreshCrossesSecondBoundary(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Start 5ms before an integer-second boundary; the Refresh RPC crosses into 12:00:01Z,
	// where the service mints NotBefore=12:00:01Z. Without re-sampling Now() after Refresh,
	// Accept compares NotBefore=12:00:01Z against 12:00:00.995Z and holds the license as clock_behind.
	clock := time.Date(2026, 12, 7, 12, 0, 0, 995_000_000, time.UTC)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	instID := "inst_0123456789abcdef01234567"
	rt := "ort_" + strings.Repeat("e", 64)
	if err := WriteRefreshState(dir, &RefreshState{
		InstanceID:   instID,
		RefreshToken: rt,
		RefreshAfter: clock.Add(-time.Minute),
		Edition:      "business",
		State:        StateActive,
		ActivatedAt:  clock.Add(-24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	var mintedLic string
	reloaded := false
	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				clock = clock.Add(15 * time.Millisecond)
				mintedLic = signTestCred(t, priv, instID, clock, 72*time.Hour)
				return Refreshed{
					License:           mintedLic,
					RefreshAfter:      clock.Add(12 * time.Hour),
					PackageCredential: &PackageCredential{Username: "license", Password: signTestOch2(t, priv, instID, clock)},
				}, nil
			}}, nil
		},
		Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return clock },
		OnReload:    func(context.Context) { reloaded = true },
	}

	res, err := r.RefreshOnce(context.Background(), false, 0)
	if err != nil {
		t.Fatalf("RefreshOnce failed: %v", err)
	}
	if res.Outcome != RefreshOutcomeRenewed || res.Reason != "" {
		t.Fatalf("result = %+v, want outcome=renewed with empty reason (not clock_behind)", res)
	}
	if !reloaded {
		t.Fatal("OnReload was not called for renewal crossing a second boundary")
	}
	st, ok, err := ReadRefreshState(dir)
	if err != nil || !ok || len(st.Held) != 0 {
		t.Fatalf("refresh state = %+v (ok=%v err=%v), want 0 held renewals", st, ok, err)
	}
	gotLic, err := os.ReadFile(filepath.Join(dir, LicenseFile))
	if err != nil || strings.TrimSpace(string(gotLic)) != mintedLic {
		t.Fatalf("installed license mismatch (err=%v)", err)
	}
}

func TestRefresher403RefusalRemovesLicenseAndChannelToken(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "public"), 0o755)
	instID := "inst_0123456789abcdef01234567"
	_ = os.WriteFile(filepath.Join(dir, "license.key"), []byte(signTestCred(t, priv, instID, now, 72*time.Hour)+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ChannelCredentialFile), []byte(signTestOch2(t, priv, instID, now)+"\n"), 0o600)
	_ = WriteRefreshState(dir, &RefreshState{
		InstanceID:   instID,
		RefreshToken: "ort_" + strings.Repeat("b", 64),
		RefreshAfter: now.Add(-time.Minute),
		Edition:      "business",
		State:        StateActive,
		ActivatedAt:  now.Add(-24 * time.Hour),
	})

	reloaded := false
	fp := strings.Repeat("f", 64)
	proof := signTestRefusal(t, priv, instID, "license_inactive", fp, "ort_"+strings.Repeat("b", 64), now)
	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				return Refreshed{}, &Refused{Reason: "license_inactive", Message: "refunded", Proof: proof}
			}}, nil
		},
		Fingerprint: func() (string, error) { return fp, nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return now },
		OnReload:    func(context.Context) { reloaded = true },
	}

	res, err := r.RefreshOnce(context.Background(), false, 0)
	if err == nil {
		t.Fatal("expected refusal error")
	}
	if res.Outcome != RefreshOutcomeRefused || res.Reason != "license_inactive" {
		t.Fatalf("res = %+v, want refused/license_inactive", res)
	}
	if !reloaded {
		t.Fatal("OnReload must run immediately on 403 refusal")
	}
	if _, err := os.Stat(filepath.Join(dir, "license.key")); !os.IsNotExist(err) {
		t.Fatal("license.key must be removed on 403 refusal")
	}
	if _, err := os.Stat(filepath.Join(dir, ChannelCredentialFile)); !os.IsNotExist(err) {
		t.Fatal("channel-credential.tok must be removed on 403 refusal")
	}
	st, ok, err := ReadRefreshState(dir)
	if err != nil || !ok || st.State != StateRefused {
		t.Fatalf("refresh state = %+v (ok=%v err=%v), want state=refused", st, ok, err)
	}
}

func TestRefresher5xxKeepsLocalLicenseAndBacksOff(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	instID := "inst_0123456789abcdef01234567"
	lic := signTestCred(t, priv, instID, now, 72*time.Hour)
	_ = os.WriteFile(filepath.Join(dir, "license.key"), []byte(lic+"\n"), 0o600)
	_ = WriteRefreshState(dir, &RefreshState{
		InstanceID:   instID,
		RefreshToken: "ort_" + strings.Repeat("c", 64),
		RefreshAfter: now.Add(-time.Minute),
		Edition:      "business",
		State:        StateActive,
		ActivatedAt:  now.Add(-24 * time.Hour),
	})

	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				return Refreshed{}, &ServiceError{Kind: ErrUnreachable, Status: 503, Cause: errors.New("boom")}
			}}, nil
		},
		Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return now },
	}

	wantWaits := []time.Duration{1 * time.Minute, 5 * time.Minute, 15 * time.Minute, 1 * time.Hour, 1 * time.Hour}
	for i, want := range wantWaits {
		res, err := r.RefreshOnce(context.Background(), false, i)
		if err == nil || res.Outcome != RefreshOutcomeUnreachable || res.NextWait != want {
			t.Fatalf("attempt %d: res=%+v err=%v, want unreachable with NextWait=%v", i, res, err, want)
		}
	}
	// Local license MUST remain intact on transient failures!
	gotLic, err := os.ReadFile(filepath.Join(dir, "license.key"))
	if err != nil || strings.TrimSpace(string(gotLic)) != lic {
		t.Fatal("local license was disturbed during transient 5xx failure")
	}
	// RefreshState.LastError must be populated so Console displays the offline refresh warning banner.
	stAfterFail, ok, err := ReadRefreshState(dir)
	if err != nil || !ok || stAfterFail.LastError == "" {
		t.Fatalf("expected LastError populated after transient 5xx failure, got st=%+v ok=%v err=%v", stAfterFail, ok, err)
	}
	// Once connectivity returns, LastError is cleared cleanly.
	r.Client = func() (RefreshClient, error) {
		return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
			return Refreshed{
				License:      signTestCred(t, priv, instID, now, 72*time.Hour),
				RefreshAfter: now.Add(12 * time.Hour),
			}, nil
		}}, nil
	}
	if res, err := r.RefreshOnce(context.Background(), true, 0); err != nil || res.Outcome != RefreshOutcomeRenewed {
		t.Fatalf("recovery refresh failed: res=%+v err=%v", res, err)
	}
	stRecovered, ok, err := ReadRefreshState(dir)
	if err != nil || !ok || stRecovered.LastError != "" {
		t.Fatalf("expected LastError cleared after recovery refresh, got st=%+v ok=%v err=%v", stRecovered, ok, err)
	}
}

// activatedServer is a data directory holding a key activation due for renewal: its license and its
// channel credential, signed by priv.
func activatedServer(t *testing.T, priv ed25519.PrivateKey, now time.Time) (dir, lic, tok string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	instID := "inst_0123456789abcdef01234567"
	lic = signTestCred(t, priv, instID, now, 72*time.Hour)
	tok = signTestOch2(t, priv, instID, now)
	_ = os.WriteFile(filepath.Join(dir, "license.key"), []byte(lic+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ChannelCredentialFile), []byte(tok+"\n"), 0o600)
	if err := WriteRefreshState(dir, &RefreshState{
		InstanceID:   instID,
		RefreshToken: "ort_" + strings.Repeat("d", 64),
		RefreshAfter: now.Add(-time.Minute),
		Edition:      "business",
		State:        StateActive,
		ActivatedAt:  now.Add(-24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return dir, lic, tok
}

// Every answer of /connect/v2/refresh, through the real client: only a final refusal removes the
// license and the channel credential, and says which; every other answer keeps both, records why
// and backs off.
func TestRefresherKeepsTheLicenseOnEveryAnswerButAFinalRefusal(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, row := range answerRows {
		if row.path != "/connect/v2/refresh" {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			dir, lic, tok := activatedServer(t, priv, now)
			body := row.body
			if row.refused != "" {
				var doc map[string]any
				if err := json.Unmarshal([]byte(body), &doc); err != nil {
					t.Fatal(err)
				}
				doc["refusal_proof"] = signTestRefusal(t, priv, "inst_0123456789abcdef01234567", row.refused, strings.Repeat("f", 64), "ort_"+strings.Repeat("d", 64), now)
				rawBody, err := json.Marshal(doc)
				if err != nil {
					t.Fatal(err)
				}
				body = string(rawBody)
			}
			client := serve(t, row.code, row.ctype, body, nil)
			reloaded := false
			r := &Refresher{
				DataDir:     dir,
				Client:      func() (RefreshClient, error) { return client, nil },
				Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
				TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
				Now:         func() time.Time { return now },
				OnReload:    func(context.Context) { reloaded = true },
			}
			res, err := r.RefreshOnce(context.Background(), false, 2)
			if err == nil {
				t.Fatalf("RefreshOnce = %+v with no error", res)
			}
			st, ok, rerr := ReadRefreshState(dir)
			if rerr != nil || !ok {
				t.Fatalf("refresh state: ok=%v err=%v", ok, rerr)
			}
			gotLic, licErr := os.ReadFile(filepath.Join(dir, "license.key"))
			gotTok, tokErr := os.ReadFile(filepath.Join(dir, ChannelCredentialFile))
			if row.refused != "" {
				if res.Outcome != RefreshOutcomeRefused || res.Reason != row.refused || st.State != StateRefused || st.Reason != row.refused {
					t.Fatalf("res = %+v, state = %+v, want refused with %s", res, st, row.refused)
				}
				if !os.IsNotExist(licErr) || !os.IsNotExist(tokErr) || !reloaded {
					t.Fatalf("a final refusal kept the files (license %v, credential %v) or did not reload (%v)", licErr, tokErr, reloaded)
				}
				if RefusalNextStep(row.refused) == "" {
					t.Fatalf("refusal %s says nothing about what to do next", row.refused)
				}
				return
			}
			if res.Outcome != RefreshOutcomeUnreachable || res.NextWait != BackoffSchedule[2] {
				t.Fatalf("res = %+v, want a retry after %v", res, BackoffSchedule[2])
			}
			if strings.TrimSpace(string(gotLic)) != lic || strings.TrimSpace(string(gotTok)) != tok || reloaded {
				t.Fatalf("the license or the credential changed (reloaded %v) on %d %s", reloaded, row.code, row.body)
			}
			want := map[error]string{ErrUnexpectedAnswer: "unexpected_answer", ErrBadRequest: "bad_request", ErrUnreachable: "unreachable"}[row.want]
			if st.State != StateActive || st.LastError != want || res.Reason != want || st.LastErrorDetail == "" {
				t.Fatalf("state = %+v, res = %+v, want active with last_error %s and a detail", st, res, want)
			}
		})
	}
}

// A renewal whose payment failed is not a final refusal: the server keeps its activation and the license it
// holds, which ends on its date, asks again after that date too, and a late payment renews it with no command.
func TestALatePaymentRenewsTheLicenseWithoutACommand(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir, held, _ := activatedServer(t, priv, now) // it ends in 72 hours
	client := serve(t, 402, "application/json", `{"error":"renewal_unpaid","message":"the renewal payment did not go through: update the payment method"}`, nil)
	r := &Refresher{
		DataDir:     dir,
		Client:      func() (RefreshClient, error) { return client, nil },
		Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return now },
	}
	start := now
	for i, after := range []time.Duration{0, 48 * time.Hour, 80 * time.Hour, 20 * 24 * time.Hour} {
		now = start.Add(after)
		if res, err := r.RefreshOnce(context.Background(), false, i); err == nil || res.Outcome != RefreshOutcomeUnreachable || res.NextWait <= 0 || res.NextWait > time.Hour {
			t.Fatalf("after %v: %+v, %v; want a retry within the hour", after, res, err)
		}
		st, ok, err := ReadRefreshState(dir)
		if err != nil || !ok || st.State != StateActive || !strings.Contains(st.LastErrorDetail, "update the payment method") {
			t.Fatalf("after %v: state = %+v, %v; want active, with what to do", after, st, err)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "license.key")); err != nil || strings.TrimSpace(string(raw)) != held {
			t.Fatalf("after %v: the license changed (%v)", after, err)
		}
	}
	paid := signTestCred(t, priv, "inst_0123456789abcdef01234567", now, 72*time.Hour)
	client = serve(t, 200, "application/json", `{"license":"`+paid+`"}`, nil)
	if res, err := r.RefreshOnce(context.Background(), false, 0); err != nil || res.Outcome != RefreshOutcomeRenewed {
		t.Fatalf("after the payment: %+v, %v", res, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "license.key")); strings.TrimSpace(string(raw)) != paid {
		t.Fatal("the paid license was not installed")
	}
	if st, _, _ := ReadRefreshState(dir); st.State != StateActive || st.LastError != "" {
		t.Fatalf("state = %+v, want active with no error", st)
	}
}

// Every renewal stores the package credential it brings and rings license.changed, at a start too, while the one
// before it is still good: the root switch then writes it into the package manager's file, and tries a package
// switch that did not complete again.
func TestEveryRenewalStoresItsPackageCredentialAndRings(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const inst = "inst_0123456789abcdef01234567"
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir, _, tok := activatedServer(t, priv, now.Add(-time.Hour))
	touches := 0
	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				return Refreshed{
					License:           signTestCred(t, priv, inst, now, 72*time.Hour),
					RefreshAfter:      now.Add(12 * time.Hour),
					PackageCredential: &PackageCredential{Username: "license", Password: signTestOch2(t, priv, inst, now)},
				}, nil
			}}, nil
		},
		Fingerprint:  func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys:  func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:          func() time.Time { return now },
		OnTouchEvent: func(string) error { touches++; return nil },
	}
	if res, _ := r.RefreshOnce(context.Background(), true, 0); res.Outcome != RefreshOutcomeRenewed || touches != 1 {
		t.Fatalf("start pass: %+v touches=%d; want renewed with one ring", res, touches)
	}
	first, _, _ := ReadChannelCredential(dir)
	if first == tok {
		t.Fatal("the renewal at a start did not store its package credential")
	}
	now = now.Add(14 * time.Hour)
	if res, _ := r.RefreshOnce(context.Background(), false, 0); res.Outcome != RefreshOutcomeRenewed || touches != 2 {
		t.Fatalf("due renewal: %+v touches=%d; want renewed with one more ring", res, touches)
	}
	if got, _, _ := ReadChannelCredential(dir); got == first {
		t.Fatal("the due renewal did not store its package credential")
	}
}

// An engine that restarts again and again does not ask the service at each start while its last
// answer is recent; once that answer is MinAskInterval old, a start asks again.
func TestAStartAsksTheServiceAtMostOnceInMinAskInterval(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const inst = "inst_0123456789abcdef01234567"
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir, _, _ := activatedServer(t, priv, now.Add(-time.Hour))
	asked := 0
	r := &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				asked++
				return Refreshed{
					License:           signTestCred(t, priv, inst, now, 72*time.Hour),
					RefreshAfter:      now.Add(12 * time.Hour),
					PackageCredential: &PackageCredential{Username: "license", Password: signTestOch2(t, priv, inst, now)},
				}, nil
			}}, nil
		},
		Fingerprint: func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:         func() time.Time { return now },
	}
	if res, _ := r.RefreshOnce(context.Background(), true, 0); res.Outcome != RefreshOutcomeRenewed || asked != 1 {
		t.Fatalf("first start: %+v asked=%d", res, asked)
	}
	for i := 0; i < 5; i++ {
		now = now.Add(time.Minute)
		res, _ := r.RefreshOnce(context.Background(), true, 0)
		if res.Outcome != RefreshOutcomeSkipped || res.Reason != "asked_recently" || asked != 1 || res.NextWait <= 0 || res.NextWait > MinAskInterval {
			t.Fatalf("restart %d: %+v asked=%d", i, res, asked)
		}
	}
	now = now.Add(MinAskInterval)
	if res, _ := r.RefreshOnce(context.Background(), true, 0); res.Outcome != RefreshOutcomeRenewed || asked != 2 {
		t.Fatalf("a start after MinAskInterval: %+v asked=%d", res, asked)
	}
}
