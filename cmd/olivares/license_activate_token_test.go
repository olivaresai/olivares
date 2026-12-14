// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// heldRenewals is the number of renewals the activation state in dir holds for their start, read
// from the file as stored.
func heldRenewals(dir string) int {
	raw, err := os.ReadFile(filepath.Join(dir, activation.RefreshStateFile))
	if err != nil {
		return 0
	}
	var st struct {
		Held []json.RawMessage `json:"held"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return 0
	}
	return len(st.Held)
}

// runActivateCtx runs `olivares activate` with key on standard input and ctx as its context.
func runActivateCtx(ctx context.Context, dir, key string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := &cobra.Command{Use: "activate"}
	cmd.SetContext(ctx)
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	err := runActivateCmd(cmd, []string{"-"}, false, dir, "")
	return stdout.String() + stderr.String(), err
}

// renewsWithItsToken asks the stand-in for a renewal with the refresh token stored in dir, as the
// engine does at its next pass: a server holding a token the service rotated away hears the final
// invalid_credential.
func renewsWithItsToken(t *testing.T, dir string) {
	t.Helper()
	res, err := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
	if res.Outcome == activation.RefreshOutcomeRefused {
		t.Fatalf("the next renewal was refused (%s): this server lost its refresh token: %v", res.Reason, err)
	}
	if st, ok, _ := activation.ReadRefreshState(dir); !ok || st.State != activation.StateActive {
		t.Fatalf("the activation is not active after the renewal: %+v", st)
	}
}

// validLicenseHere reports whether license.key in dir is valid at at.
func validLicenseHere(t *testing.T, dir string, at time.Time) bool {
	t.Helper()
	lic, err := readInstalledLicense(dir)
	if err != nil {
		return false
	}
	st := lic.Status(at)
	return st == license.StatusValid || st == license.StatusGrace
}

// `olivares activate` on a server that is already activated: the license service rotates its refresh
// token when it answers. Whatever follows (a clock far behind or ahead, the wait interrupted, a
// license that does not verify, the command's context canceled at any step after the answer), the
// command ends with the rotated token stored, the license in place kept or replaced by a valid one,
// and it says what is true: never «nothing was changed» once the service answered.
func TestActivateOnAnActivatedServerNeverLosesTheToken(t *testing.T) {
	origSleep := activationSleep
	t.Cleanup(func() { activationSleep = origSleep })
	type row struct {
		name   string
		behind time.Duration // the service's clock is this far ahead of this server's
		setup  func(*activationtest.Service)
		cancel string // the step at which the command's context is canceled
		code   int    // 0: exit 0
		says   []string
	}
	rows := []row{
		{name: "clock in step", code: 0},
		{name: "clock 3 min behind, waited", behind: 3 * time.Minute, code: 0, says: []string{"waited for the license to start"}},
		{name: "clock 6 min behind", behind: 6 * time.Minute, code: exitcode.Degraded, says: []string{"stored the activation", "about 6 minutes behind", "takes effect at"}},
		{name: "clock 25 h behind", behind: 25 * time.Hour, code: exitcode.Degraded, says: []string{"stored the activation", "about 25 hours behind", "keeps working until then"}},
		{name: "clock 80 h ahead", behind: -80 * time.Hour, code: exitcode.Degraded, says: []string{"stored the activation", "about 3 days ahead", "timedatectl set-ntp true"}},
		{name: "a license that does not verify", setup: func(s *activationtest.Service) {
			_, other, _ := ed25519.GenerateKey(rand.Reader)
			s.Set(func(s *activationtest.Service) { s.Signer = other })
		}, code: exitcode.Server, says: []string{"failed signature verification", "keeps the license it has"}},
	}
	for _, step := range []string{"answered", "stored", "waiting", "installed"} {
		rows = append(rows, row{name: "canceled at " + step, behind: 3 * time.Minute, cancel: step})
	}
	for _, c := range rows {
		t.Run(c.name, func(t *testing.T) {
			s := answersStandIn(t)
			dir := answersDataDir(t)
			if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			s.Set(func(s *activationtest.Service) {
				s.Now = func() time.Time { return time.Now().UTC().Add(c.behind) }
				s.Term = 72 * time.Hour // the license service's lease
			})
			if c.setup != nil {
				c.setup(s)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			origStep := activateStep
			t.Cleanup(func() { activateStep = origStep })
			reached := map[string]bool{}
			activateStep = func(_ context.Context, step string) {
				reached[step] = true
				if step == c.cancel {
					cancel()
				}
			}
			activationSleep = origSleep
			origNow := activateNow
			t.Cleanup(func() { activateNow = origNow })
			if c.behind > 0 && c.behind <= activation.ClockSkew {
				activationSleep = func(ctx context.Context, d time.Duration) error {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					activateNow = func() time.Time { return time.Now().Add(d) }
					return nil // the clock reached the license's start
				}
			}
			out, err := runActivateCtx(ctx, dir, answersKey)
			// When the stubbed wait ended, this clock reached the license's start: the license is
			// judged there.
			at := time.Now()
			switch {
			case c.cancel == "answered" || c.cancel == "stored" || c.cancel == "waiting":
				// Canceled before or during the wait: the activation is stored, the license held.
				requireErr(t, err, exitcode.Degraded, out, "Stopped waiting", "stored the activation", "takes effect at")
			case c.cancel != "":
				if err != nil {
					t.Fatalf("canceled at %s: %v\n%s", c.cancel, err, out)
				}
				at = at.Add(c.behind)
			case c.behind > 0 && c.behind <= activation.ClockSkew:
				at = at.Add(c.behind)
				fallthrough
			case c.code == 0:
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				for _, w := range c.says {
					if !strings.Contains(out, w) {
						t.Fatalf("output does not say %q:\n%s", w, out)
					}
				}
			default:
				requireErr(t, err, c.code, out, c.says...)
			}
			if c.cancel != "" && !reached[c.cancel] {
				t.Fatalf("the command never reached step %s", c.cancel)
			}
			if err != nil && strings.Contains(strings.ToLower(err.Error()), "nothing was changed") {
				t.Fatalf("the service answered and rotated the token, and the command says nothing was changed: %v", err)
			}
			// The license in place is still valid here (kept or replaced by a valid one), and the
			// next renewal, made with the stored token, is not refused.
			if !validLicenseHere(t, dir, at) {
				t.Fatal("this server holds no license valid at its clock")
			}
			if c.setup == nil {
				s.Set(func(s *activationtest.Service) { s.Now = func() time.Time { return time.Now().UTC() } })
			}
			renewsWithItsToken(t, dir)
		})
	}
}

// `olivares activate` on a server whose clock runs a little behind waits for the license the
// service issued to start, then installs it; further behind, it stores the activation and the
// license held for its start and says when it takes effect (exit 7); the console's activation
// never waits: it stores the same and answers at once. A first activation interrupted during its
// wait leaves the same stored activation: the engine installs the license at its start.
func TestActivateWaitsForALicenseThatStartsAfterThisClock(t *testing.T) {
	orig := activationSleep
	t.Cleanup(func() { activationSleep = orig })
	for _, c := range []struct {
		behind    time.Duration
		waits     bool
		interrupt bool
	}{{3 * time.Second, true, false}, {4 * time.Minute, true, false}, {4 * time.Minute, true, true}, {6 * time.Minute, false, false}} {
		name := c.behind.String()
		if c.interrupt {
			name += " interrupted"
		}
		t.Run(name, func(t *testing.T) {
			var slept time.Duration
			origNow := activateNow
			t.Cleanup(func() { activateNow = origNow })
			activationSleep = func(_ context.Context, d time.Duration) error {
				slept = d
				if c.interrupt {
					return context.Canceled
				}
				activateNow = func() time.Time { return time.Now().Add(d) }
				return nil
			}
			s := answersStandIn(t)
			s.Set(func(s *activationtest.Service) {
				s.Now = func() time.Time { return time.Now().UTC().Add(c.behind) }
			})
			dir := answersDataDir(t)
			out, err := runLicenseCmd(t, false, false, dir, answersKey)
			files := activationFiles(dir)
			st, ok, _ := activation.ReadRefreshState(dir)
			if !ok || st.RefreshToken == "" || st.State != activation.StateActive {
				t.Fatalf("the activation is not stored: %+v\n%s", st, out)
			}
			if c.waits && !c.interrupt {
				if err != nil || slept < c.behind-2*time.Second || slept > c.behind+time.Second || !strings.Contains(out, "behind the license service's: waited") || !files[licenseFileName] || heldRenewals(dir) != 0 {
					t.Fatalf("err=%v slept=%v files=%v held=%d\n%s", err, slept, files, heldRenewals(dir), out)
				}
				return
			}
			want := "stored the activation"
			if c.interrupt {
				want = "Stopped waiting"
			}
			requireErr(t, err, exitcode.Degraded, out, want, "takes effect at")
			// Held: the activation's license, and the renewal's that followed it unless it starts in
			// the same second and took its place.
			if n := heldRenewals(dir); files[licenseFileName] || n < 1 || n > 2 {
				t.Fatalf("files=%v held=%d: the license must be held for its start, not installed", files, heldRenewals(dir))
			}
			if c.interrupt {
				return
			}
			// The console's activation stores the same at once and says when it takes effect.
			origKind := licenseActivationInstallKind
			t.Cleanup(func() { licenseActivationInstallKind = origKind })
			licenseActivationInstallKind = func() string { return installUnknown }
			dir2 := answersDataDir(t)
			holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
			console := newLicenseService(holder, nil, dir2, "", osGetenv, "enterprise", discardLogger())
			slept = 0
			res, err := console.ActivateLicenseKey(context.Background(), answersKey, true)
			st2, ok, _ := activation.ReadRefreshState(dir2)
			if err != nil || res.Result != "activated" || res.Finished || res.ErrorCode != "license_starts_later" ||
				!strings.Contains(res.Message, "takes effect at") || slept != 0 || !ok || heldRenewals(dir2) < 1 || heldRenewals(dir2) > 2 {
				t.Fatalf("console: %+v %v slept=%v state=%+v", res, err, slept, st2)
			}
		})
	}
}

// The console's activation canceled (the browser left, a proxy cut the request) at each step after
// the license service answered, and during the wait 1.0.2 candidates made for a clock a little
// behind (a proxy's read timeout ends the request): the rotated token is stored, the license in
// place stays valid, and the next renewal is not refused.
func TestConsoleActivationCutAfterTheAnswerKeepsTheToken(t *testing.T) {
	origSleep := activationSleep
	t.Cleanup(func() { activationSleep = origSleep })
	for _, c := range []struct {
		name   string
		step   string
		behind time.Duration
	}{{"answered", "answered", 0}, {"stored", "stored", 0}, {"during a wait for a clock 2 min behind", "", 2 * time.Minute}} {
		t.Run(c.name, func(t *testing.T) {
			s := answersStandIn(t)
			dir := answersDataDir(t)
			if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			s.Set(func(s *activationtest.Service) { s.Now = func() time.Time { return time.Now().UTC().Add(c.behind) } })
			origKind := licenseActivationInstallKind
			t.Cleanup(func() { licenseActivationInstallKind = origKind })
			licenseActivationInstallKind = func() string { return installUnknown }
			origStep := activateStep
			t.Cleanup(func() { activateStep = origStep })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			activateStep = func(_ context.Context, at string) {
				if at == c.step {
					cancel()
				}
			}
			activationSleep = func(context.Context, time.Duration) error {
				cancel() // the request ends while it waits
				return context.Canceled
			}
			holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
			console := newLicenseService(holder, nil, dir, "", osGetenv, "enterprise", discardLogger())
			_, _ = console.ActivateLicenseKey(ctx, answersKey, false)
			if !validLicenseHere(t, dir, time.Now()) {
				t.Fatal("no valid license after the cut request")
			}
			renewsWithItsToken(t, dir)
		})
	}
}

// An activation whose answer does not arrive whole changes nothing here, but on a server already
// activated the license service may have answered and retired the token stored here: the person
// is told to activate again, which stores the next answer. A server never activated is not.
func TestALostActivationAnswerTellsAnActivatedServerToActivateAgain(t *testing.T) {
	fresh, activated := t.TempDir(), t.TempDir()
	if err := activation.WriteRefreshState(activated, &activation.RefreshState{
		InstanceID: "inst_0123456789abcdef01234567", RefreshToken: "ort_" + strings.Repeat("a", 64), State: activation.StateActive,
	}); err != nil {
		t.Fatal(err)
	}
	unreadable := &activation.ServiceError{Kind: activation.ErrUnreachable, Status: 200}
	cut := &activation.ServiceError{Kind: activation.ErrUnreachable}
	for _, c := range []struct {
		dir  string
		err  error
		want string
	}{
		{fresh, unreadable, ""},
		{fresh, cut, ""},
		{activated, unreadable, "its answer could not be read"},
		{activated, cut, "If the license service received the request"},
	} {
		got := lostAnswerSentence(c.dir, c.err, "`sudo olivares activate`")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) ||
			(got != "" && !strings.Contains(got, "Activate again now with `sudo olivares activate`") && !strings.Contains(got, "activate again with `sudo olivares activate`")) {
			t.Errorf("lostAnswerSentence(%v) = %q; want one with %q", c.err, got, c.want)
		}
	}
}

// activateTokenConsole runs Settings › Edition's activation of key on dir with ctx; its message stands
// for the output, and any result but activated is an error.
func activateTokenConsole(ctx context.Context, dir, key string) (string, error) {
	holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	console := newLicenseService(holder, nil, dir, "", osGetenv, "enterprise", discardLogger())
	res, err := console.ActivateLicenseKey(ctx, key, false)
	if err == nil && res.Result != "activated" {
		err = fmt.Errorf("result %s (%s): %s", res.Result, res.ErrorCode, res.Message)
	}
	return res.Message, err
}

// Two activations of the same, already activated server at once (`sudo olivares activate` while
// Settings › Edition activates, two administrators, a retried request): the license service rotates
// the refresh token for each, in the order it receives them, and the first answer is the slower one
// on the wire. The second activation waits for the first to be stored before it asks the service
// (and says so), so the server ends holding the token the service holds and its next renewal is
// not refused. Before, the second stored its token and the first then stored the one the service
// had already retired: the next renewal was the final invalid_credential and the license was removed.
// (The review's reproducer, TestReviewTwoActivationsAtOnceKeepTheServiceToken, is the first row.)
func TestTwoActivationsAtOnceKeepTheServiceToken(t *testing.T) {
	origKind := licenseActivationInstallKind
	t.Cleanup(func() { licenseActivationInstallKind = origKind })
	licenseActivationInstallKind = func() string { return installUnknown }
	cli := func(ctx context.Context, dir string) (string, error) { return runActivateCtx(ctx, dir, answersKey) }
	console := func(ctx context.Context, dir string) (string, error) {
		return activateTokenConsole(ctx, dir, answersKey)
	}
	for _, c := range []struct {
		name          string
		first, second func(context.Context, string) (string, error)
		says          string
	}{
		{"olivares activate, then olivares activate", cli, cli, "waiting for it to finish"},
		{"olivares activate, then Settings › Edition", cli, console, "waited for another activation"},
		{"Settings › Edition, then olivares activate", console, cli, "waiting for it to finish"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := answersStandIn(t)
			dir := answersDataDir(t)
			if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
				t.Fatalf("first activation: %v\n%s", err, out)
			}
			origStep := activateStep
			t.Cleanup(func() { activateStep = origStep })
			queued := make(chan struct{})
			var once sync.Once
			activateStep = func(_ context.Context, step string) {
				if step == "queued" {
					once.Do(func() { close(queued) })
				}
			}
			var n atomic.Int32
			firstRotated := make(chan struct{})
			secondStored := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/connect/v2/activate" && n.Add(1) == 1 {
					rec := httptest.NewRecorder()
					s.ServeHTTP(rec, r) // the service rotated the token for the first activation
					close(firstRotated)
					// Its answer is slower on the wire than the second activation, which is stored
					// first unless it waits for this one.
					select {
					case <-secondStored:
					case <-queued:
					case <-time.After(30 * time.Second):
					}
					for k, v := range rec.Header() {
						w.Header()[k] = v
					}
					w.WriteHeader(rec.Code)
					_, _ = w.Write(rec.Body.Bytes())
					return
				}
				s.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			t.Setenv(activation.EnvBaseURL, srv.URL)

			firstDone := make(chan error, 1)
			go func() {
				_, err := c.first(context.Background(), dir)
				firstDone <- err
			}()
			<-firstRotated
			out, err := c.second(context.Background(), dir)
			close(secondStored)
			if err != nil {
				t.Fatalf("second activation: %v\n%s", err, out)
			}
			if err := <-firstDone; err != nil {
				t.Fatalf("first activation: %v", err)
			}
			renewsWithItsToken(t, dir)
			if !strings.Contains(out, c.says) {
				t.Fatalf("the second activation waited and does not say so (%q):\n%s", c.says, out)
			}
		})
	}
}

// A renewal of the engine and an activation of the same server at once: the renewal was sent with
// the token the activation then rotated away, and the service refuses it as final. The engine's
// pass holds the request lock from its request until its answer is stored, so the activation waits
// for it; the renewal is answered with the token it sent, and the activation then rotates and stores
// the next one. Before, the refusal applied first: the license and its channel credential were
// removed and paid capabilities stopped until the activation's answer was stored.
func TestARenewalAndAnActivationAtOnceKeepTheLicense(t *testing.T) {
	s := answersStandIn(t)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("first activation: %v\n%s", err, out)
	}
	origStep := activateStep
	t.Cleanup(func() { activateStep = origStep })
	queued := make(chan struct{})
	var once sync.Once
	activateStep = func(_ context.Context, step string) {
		if step == "queued" {
			once.Do(func() { close(queued) })
		}
	}
	refreshArrived, activated, refreshDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var refreshes, activations atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect/v2/refresh" && refreshes.Add(1) == 1:
			close(refreshArrived)
			// The renewal reaches the service after the activation, unless the activation waits.
			select {
			case <-activated:
			case <-queued:
			case <-time.After(30 * time.Second):
			}
			s.ServeHTTP(w, r)
			return
		case r.URL.Path == "/connect/v2/activate" && activations.Add(1) == 1:
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, r)
			close(activated)
			select { // the activation's answer is stored after the renewal's
			case <-refreshDone:
			case <-time.After(30 * time.Second):
			}
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)

	type pass struct {
		res activation.RefreshResult
		err error
	}
	renewed := make(chan pass, 1)
	go func() {
		res, err := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
		close(refreshDone)
		renewed <- pass{res, err}
	}()
	<-refreshArrived
	out, err := runActivateCtx(context.Background(), dir, answersKey)
	if err != nil {
		t.Fatalf("activation: %v\n%s", err, out)
	}
	p := <-renewed
	if p.res.Outcome == activation.RefreshOutcomeRefused {
		t.Fatalf("the renewal crossed the activation and was refused (%s): the license was removed: %v", p.res.Reason, p.err)
	}
	if !validLicenseHere(t, dir, time.Now()) {
		t.Fatal("no valid license after the renewal and the activation")
	}
	renewsWithItsToken(t, dir)
}

// `olivares activate` installs a license it waited for at this server's clock after the wait: a
// clock stepped back during the wait leaves the license held, says when it takes effect (exit 7),
// and never installs a license that has not started here.
func TestActivateAfterItsWaitInstallsOnlyAtThisClock(t *testing.T) {
	origSleep := activationSleep
	t.Cleanup(func() { activationSleep = origSleep })
	activationSleep = func(context.Context, time.Duration) error { return nil } // the clock was stepped back meanwhile
	s := answersStandIn(t)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("first activation: %v\n%s", err, out)
	}
	before, _ := os.ReadFile(filepath.Join(dir, licenseFileName))
	s.Set(func(s *activationtest.Service) {
		s.Now = func() time.Time { return time.Now().UTC().Add(3 * time.Minute) }
	})
	out, err := runActivateCtx(context.Background(), dir, answersKey)
	requireErr(t, err, exitcode.Degraded, out, "stored the activation", "takes effect at")
	after, _ := os.ReadFile(filepath.Join(dir, licenseFileName))
	// Held: the activation's license, and the renewal's that followed it unless it took its place.
	if n := heldRenewals(dir); !bytes.Equal(before, after) || n < 1 || n > 2 || !validLicenseHere(t, dir, time.Now()) {
		t.Fatalf("held=%d, license replaced=%v: the license must stay held until this clock reaches its start", heldRenewals(dir), !bytes.Equal(before, after))
	}
	s.Set(func(s *activationtest.Service) { s.Now = func() time.Time { return time.Now().UTC() } })
	renewsWithItsToken(t, dir)
}

// Settings › Edition, when the license service answered and this server could not store the
// answer: the person is told so, without the path or the file system's words, and to activate
// again (the service rotated the token), and the result is recorded with its code.
func TestConsoleActivationThatCannotStoreSaysToActivateAgain(t *testing.T) {
	answersStandIn(t)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("first activation: %v\n%s", err, out)
	}
	// The activation's lock is not a file the store can take: every store fails.
	lock := filepath.Join(dir, activation.ActivationLockFile)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	origKind := licenseActivationInstallKind
	t.Cleanup(func() { licenseActivationInstallKind = origKind })
	licenseActivationInstallKind = func() string { return installUnknown }
	holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	console := newLicenseService(holder, nil, dir, "", osGetenv, "enterprise", discardLogger())
	res, err := console.ActivateLicenseKey(context.Background(), answersKey, false)
	if err != nil || res.Result != "unreachable" || res.ErrorCode != "activation_not_stored" ||
		!strings.Contains(res.Message, "could not store its answer") || !strings.Contains(res.Message, "Activate again") ||
		strings.Contains(res.Message, dir) {
		t.Fatalf("console: %+v %v", res, err)
	}
}
