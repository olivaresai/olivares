// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license/activation"
)

// cutStandIn is answersStandIn behind a front that, while cut is set, lets the stand-in answer an
// activation (so the service commits it) and closes the connection before a byte of the answer.
func cutStandIn(t *testing.T) (*activationtest.Service, *atomic.Bool, string) {
	t.Helper()
	s := answersStandIn(t)
	cut := &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cut.Load() || r.URL.Path != "/connect/v2/activate" {
			s.ServeHTTP(w, r)
			return
		}
		s.ServeHTTP(httptest.NewRecorder(), r)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)
	return s, cut, srv.URL
}

// notStored makes the next activation's store fail (the data directory takes no new file) and
// gives the directory back once the store has failed, before the renewal that follows it: a
// refusal of that renewal could then be stored.
func notStored(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory: this test needs an account that cannot")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	origStep := activateStep
	t.Cleanup(func() { activateStep = origStep })
	activateStep = func(_ context.Context, step string) {
		if step == "stored" {
			_ = os.Chmod(dir, 0o755)
		}
	}
}

// activationKept fails unless dir still holds an active activation with its license and channel
// credential, and its refresh token is the one tagged held.
func activationKept(t *testing.T, dir, held string) {
	t.Helper()
	st, ok, _ := activation.ReadRefreshState(dir)
	files := activationFiles(dir)
	if !ok || st.State != activation.StateActive || !files[licenseFileName] || !files[activation.ChannelCredentialFile] {
		t.Fatalf("the activation was not kept: state %+v, files %v", st, files)
	}
	if got := activationtest.TokenTag(st.RefreshToken); got != held {
		t.Fatalf("the token on disk is %s, want the one held, %s", got, held)
	}
}

// saysActivateAgainUntil fails unless msg says the service no longer accepts the activation, to
// activate again, and until when paid capabilities continue (refresh_after in dir).
func saysActivateAgainUntil(t *testing.T, dir, msg string) {
	t.Helper()
	st, _, _ := activation.ReadRefreshState(dir)
	when := "due at " + st.RefreshAfter.UTC().Format(time.RFC3339)
	for _, s := range []string{"no longer accepts the activation this server holds", "activate again now", "Paid capabilities continue", when} {
		if !strings.Contains(msg, s) {
			t.Fatalf("%q does not say %q", msg, s)
		}
	}
}

// The renewal after an activation whose answer this server could not store, or did not receive
// whole, presents the token the activation may have superseded. Against the service as deployed
// (it retires that token at the rotation) its refusal invalid_credential changes nothing on this
// server: the activation, license and channel credential stay, nothing is rung, and the
// activation says at once that the service no longer accepts it, to activate again, and until
// when paid capabilities continue, with the exit code and console answer it had. The ordinary
// renewal then decides, as before: it is refused and ends the activation.
func TestARenewalAfterAnActivationNeverEndsItForATokenItMaySupersede(t *testing.T) {
	for _, p := range activationPaths {
		for _, how := range []string{"answer not stored", "answer cut after the service committed it"} {
			t.Run(p.name+", "+how, func(t *testing.T) {
				s, cut, _ := cutStandIn(t)
				dir := answersDataDir(t)
				if out, err := p.activate(t, dir); err != nil {
					t.Fatalf("first activation: %v\n%s", err, out)
				}
				held := storedTokenTag(t, dir)
				before := len(renewalTokens(s))
				changed := licenseChangedAt(t, dir)
				if how == "answer not stored" {
					notStored(t, dir)
				} else {
					cut.Store(true)
				}
				out, err := p.activate(t, dir)
				cut.Store(false)
				msg := out
				if err != nil {
					msg = err.Error()
				}
				switch {
				case p.name == "olivares activate" && how == "answer not stored":
					requireErr(t, err, exitcode.Server, out, "storing its answer")
				case p.name == "olivares activate":
					requireErr(t, err, exitcode.Server, out, "Could not reach", "Nothing was changed on this server")
				case how == "answer not stored":
					if err == nil || !strings.Contains(msg, "(activation_not_stored)") {
						t.Fatalf("console: %v", err)
					}
				default:
					if err == nil || !strings.Contains(msg, "result unreachable") {
						t.Fatalf("console: %v", err)
					}
				}
				if got := renewalTokens(s); len(got) != before+1 || got[before] != held {
					t.Fatalf("renewals %v (before: %d), want one more with the token held, %s", got, before, held)
				}
				activationKept(t, dir, held)
				saysActivateAgainUntil(t, dir, msg)
				if strings.Contains(msg, "license was removed") || strings.Contains(msg, "may no longer renew") {
					t.Fatalf("the activation says more than what happened: %s", msg)
				}
				if got := licenseChangedAt(t, dir); !got.Equal(changed) {
					t.Fatal("license.changed was rung although nothing changed")
				}
				// The ordinary renewal decides at its time, as before this change.
				res, _ := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
				if res.Outcome != activation.RefreshOutcomeRefused || res.Reason != "invalid_credential" {
					t.Fatalf("the ordinary renewal: %+v", res)
				}
				if st, _, _ := activation.ReadRefreshState(dir); st.State != activation.StateRefused || activationFiles(dir)[licenseFileName] {
					t.Fatalf("the ordinary renewal's refusal did not end the activation: %+v", st)
				}
			})
		}
	}
}

// licenseChangedAt is when license.changed in dir was last rung (zero: never).
func licenseChangedAt(t *testing.T, dir string) time.Time {
	t.Helper()
	fi, err := os.Stat(filepath.Join(dir, activation.PublicSubdir, activation.LicenseChangedFile))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
