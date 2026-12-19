// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license/activation"
)

// routeCounter counts the requests that reach each route of the stand-in, canned answers included.
type routeCounter struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *routeCounter) count(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[path]
}

// confirmsStandIn is answersStandIn behind a counter of the requests each route receives.
func confirmsStandIn(t *testing.T) (*activationtest.Service, *routeCounter) {
	t.Helper()
	s := answersStandIn(t)
	c := &routeCounter{n: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.n[r.URL.Path]++
		c.mu.Unlock()
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)
	return s, c
}

const refreshRoute = "/connect/v2/refresh"

// renewalTokens are the tags (activationtest.TokenTag) of the refresh tokens the renewals the
// stand-in received presented, in order.
func renewalTokens(s *activationtest.Service) []string {
	var out []string
	s.Set(func(s *activationtest.Service) {
		for _, r := range s.Requests {
			if r.Path == refreshRoute {
				out = append(out, r.Token)
			}
		}
	})
	return out
}

// storedTokenTag is the tag of the refresh token stored in dir.
func storedTokenTag(t *testing.T, dir string) string {
	t.Helper()
	st, ok, err := activation.ReadRefreshState(dir)
	if err != nil || !ok {
		t.Fatalf("no activation stored: %v", err)
	}
	return activationtest.TokenTag(st.RefreshToken)
}

// The two ways to activate this server: `olivares activate` and Settings › Edition.
var activationPaths = []struct {
	name     string
	activate func(t *testing.T, dir string) (string, error)
}{
	{"olivares activate", func(t *testing.T, dir string) (string, error) {
		return runLicenseCmd(t, false, false, dir, answersKey)
	}},
	{"Settings › Edition", func(t *testing.T, dir string) (string, error) {
		return activateTokenConsole(context.Background(), dir, answersKey)
	}},
}

// After an activation whose answer it stored, a first one and one of a server already activated,
// the server renews once with the refresh token it now holds, before the activation returns: the
// license service learns at once which token the server kept.
func TestAnActivationRenewsOnceWithTheTokenItStored(t *testing.T) {
	for _, p := range activationPaths {
		t.Run(p.name, func(t *testing.T) {
			s, _ := confirmsStandIn(t)
			dir := answersDataDir(t)
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			first := storedTokenTag(t, dir)
			if got := renewalTokens(s); len(got) != 1 || got[0] != first {
				t.Fatalf("after the first activation the service saw renewals %v, want one with the stored token %s", got, first)
			}
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("second activation: %v\n%s", err, out)
			}
			second := storedTokenTag(t, dir)
			if second == first {
				t.Fatal("the second activation stored no new refresh token")
			}
			if got := renewalTokens(s); len(got) != 2 || got[1] != second {
				t.Fatalf("after the second activation the service saw renewals %v, want a second one with the new token %s", got, second)
			}
			if st, ok, _ := activation.ReadRefreshState(dir); !ok || st.State != activation.StateActive || st.LastError != "" {
				t.Fatalf("the activation after its renewal: %+v", st)
			}
		})
	}
}

// After an activation whose answer this server could not store, it renews once with the token it
// still holds, the one before the activation; the activation's outcome is the one it had.
func TestAnActivationNotStoredRenewsWithTheTokenItHolds(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory: this test needs an account that cannot")
	}
	for _, p := range activationPaths {
		t.Run(p.name, func(t *testing.T) {
			s, _ := confirmsStandIn(t)
			dir := answersDataDir(t)
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			held := storedTokenTag(t, dir)
			before := len(renewalTokens(s))
			// The data directory takes no new file: the answer's store fails, reads still work.
			if err := os.Chmod(dir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
			out, err := p.activate(t, dir)
			if p.name == "olivares activate" {
				requireErr(t, err, exitcode.Server, out, "storing its answer", "Run `sudo olivares activate` again")
			} else if err == nil || !strings.Contains(err.Error(), "activation_not_stored") {
				t.Fatalf("console: %v\n%s", err, out)
			}
			got := renewalTokens(s)
			if len(got) != before+1 || got[before] != held {
				t.Fatalf("after the activation not stored the service saw renewals %v (before: %d), want one more with the token held, %s", got, before, held)
			}
			if storedTokenTag(t, dir) != held {
				t.Fatal("the token on disk changed although the store failed")
			}
		})
	}
}

// A renewal after an activation that does not complete (the service's refresh route is down)
// leaves the activation's outcome, its exit code and what it says as they were, and records
// nothing: the engine renews on its schedule.
func TestARenewalThatFailsAfterAnActivationChangesNothingOfIt(t *testing.T) {
	for _, p := range activationPaths {
		t.Run(p.name, func(t *testing.T) {
			s, c := confirmsStandIn(t)
			s.Set(func(s *activationtest.Service) {
				s.Answers = map[string]activationtest.Answer{refreshRoute: {Status: 503, ContentType: "text/html", Body: "<html>503</html>"}}
			})
			dir := answersDataDir(t)
			out, err := p.activate(t, dir)
			if err != nil {
				t.Fatalf("the activation failed with its renewal: %v\n%s", err, out)
			}
			want := "License installed for Olivares AI Business"
			if thisEdition.name != "community" {
				want = "Olivares AI Business is active on this server."
			}
			if p.name == "olivares activate" && !strings.Contains(out, want) {
				t.Fatalf("olivares activate says: %s", out)
			}
			if n := c.count(refreshRoute); n != 1 {
				t.Fatalf("the service's refresh route received %d requests, want 1", n)
			}
			st, ok, _ := activation.ReadRefreshState(dir)
			if !ok || st.State != activation.StateActive || st.LastError != "" || !validLicenseHere(t, dir, time.Now()) {
				t.Fatalf("after a renewal that did not complete: %+v", st)
			}
			// Scrub dynamic values (random hex instance ID, ephemeral stand-in URL port, temp dir)
			// before checking that no renewal error or HTTP 503 leaked into activation output.
			scrubbed := out
			for _, dynamic := range []string{st.InstanceID, os.Getenv(activation.EnvBaseURL), dir} {
				if dynamic != "" {
					scrubbed = strings.ReplaceAll(scrubbed, dynamic, "")
				}
			}
			if strings.Contains(strings.ToLower(scrubbed), "renew") || strings.Contains(scrubbed, "503") {
				t.Fatalf("the activation tells of its renewal's failure: %s", out)
			}
		})
	}
}

// The renewal after an activation never puts the next ordinary renewal later than the activation
// put it, and an activation that never reached the service, or a server with no token, sends none.
func TestTheRenewalAfterAnActivationKeepsTheSchedule(t *testing.T) {
	for _, p := range activationPaths {
		t.Run(p.name, func(t *testing.T) {
			s, c := confirmsStandIn(t)
			dir := answersDataDir(t)
			var stored time.Time
			origStep := activateStep
			t.Cleanup(func() { activateStep = origStep })
			activateStep = func(_ context.Context, step string) {
				if step == "stored" {
					if st, ok, _ := activation.ReadRefreshState(dir); ok {
						stored = st.RefreshAfter
					}
				}
			}
			if out, err := p.activate(t, dir); err != nil {
				t.Fatalf("activation: %v\n%s", err, out)
			}
			st, _, _ := activation.ReadRefreshState(dir)
			if stored.IsZero() || st.RefreshAfter.After(stored) {
				t.Fatalf("next renewal at %v after the activation's renewal, %v after its store: it moved later", st.RefreshAfter, stored)
			}
			if n := len(renewalTokens(s)); n != 1 {
				t.Fatalf("renewals: %d, want 1", n)
			}
			// A key the service does not know, on a server that holds no token: nothing to renew.
			fresh := answersDataDir(t)
			before := c.count(refreshRoute)
			if p.name == "olivares activate" {
				_, err := runLicenseCmd(t, false, false, fresh, "OAI-NOPE1-NOPE2-NOPE3-NOPE4-NOPE5")
				requireErr(t, err, exitcode.Usage, "", "invalid_key", "Nothing was changed")
			} else if _, err := activateTokenConsole(context.Background(), fresh, "OAI-NOPE1-NOPE2-NOPE3-NOPE4-NOPE5"); err == nil {
				t.Fatal("an unknown key activated")
			}
			if n := c.count(refreshRoute); n != before {
				t.Fatalf("a server with no token sent %d renewals", n-before)
			}
		})
	}
}

// A final refusal of the renewal after an activation ends this server's activation as any
// renewal's refusal does (license and channel credential removed, the state refused), and the
// activation says so with what to do, instead of an activation that holds.
func TestARenewalRefusedAfterAnActivationEndsItAsAnyRefusal(t *testing.T) {
	for _, p := range activationPaths {
		t.Run(p.name, func(t *testing.T) {
			s, _ := confirmsStandIn(t)
			s.Set(func(s *activationtest.Service) { s.Refuse = "license_inactive" })
			dir := answersDataDir(t)
			out, err := p.activate(t, dir)
			if p.name == "olivares activate" {
				requireErr(t, err, exitcode.Server, out, "stored the activation", "refused it (license_inactive)", "customer portal")
			} else if err == nil || !strings.Contains(err.Error(), "refused it (license_inactive)") {
				t.Fatalf("console: %v\n%s", err, out)
			}
			st, ok, _ := activation.ReadRefreshState(dir)
			if !ok || st.State != activation.StateRefused || st.Reason != "license_inactive" {
				t.Fatalf("state after the refusal: %+v", st)
			}
			if files := activationFiles(dir); files[licenseFileName] || files[activation.ChannelCredentialFile] {
				t.Fatalf("after the refusal: %v", files)
			}
		})
	}
}
