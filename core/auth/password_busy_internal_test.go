// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/internal/kdf"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// takeEverySlot leaves no slot for a password check until release, as checks in progress would.
func takeEverySlot(t *testing.T) (release func()) {
	t.Helper()
	ended, cancel := context.WithCancel(context.Background())
	cancel() // Acquire then takes a free slot or says there is none, and never waits
	var held []func()
	for {
		free, err := kdf.Acquire(ended)
		if err != nil {
			break
		}
		held = append(held, free)
	}
	release = sync.OnceFunc(func() {
		for _, free := range held {
			free()
		}
	})
	t.Cleanup(release)
	return release
}

// busyFixture is throttledLoginFixture with cheap hashes and a wait too short to notice.
func busyFixture(t *testing.T) (*Authenticator, Principal) {
	t.Helper()
	SetTestHashParams(TestArgonMemKiB, TestArgonTime, TestArgonThreads)
	saved := passwordWait
	passwordWait = 20 * time.Millisecond
	t.Cleanup(func() {
		SetTestHashParams(DefaultArgonMemKiB, DefaultArgonTime, DefaultArgonThreads)
		passwordWait = saved
	})
	return throttledLoginFixture(t)
}

// TestABusyServerAnswersEverySignInAlike: an attempt whose password was never read is no verdict
// on the account. It gets the same answer whether the account exists or not, it is not a failed
// attempt, and the account signs in as soon as there is a slot.
func TestABusyServerAnswersEverySignInAlike(t *testing.T) {
	ctx := context.Background()
	a, admin := busyFixture(t)
	const password = "member-password-1"
	for email, pw := range map[string]string{"member@example.test": password, "sso-only@example.test": ""} {
		if _, err := a.CreateUser(ctx, admin, NewUser{Email: email, DisplayName: "Member", Password: pw}); err != nil {
			t.Fatalf("create %s: %v", email, err)
		}
	}
	release := takeEverySlot(t)

	// Fifty at once, so well over the five failures that lock an account out for each of them.
	emails := []string{"member@example.test", "sso-only@example.test", "nobody@example.test"}
	errs := make([]error, 50)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, _, errs[i] = a.Login(ctx, emails[i%len(emails)], password, fmt.Sprintf("192.0.2.%d", i+1))
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != ErrAuthBusy {
			t.Errorf("sign-in as %s with every slot taken: %v, want ErrAuthBusy", emails[i%len(emails)], err)
		}
	}
	if n := failedSignIns(t, a); n != 0 {
		t.Errorf("%d sign-ins that were never checked are recorded as failed, want none", n)
	}

	release()
	for email, want := range map[string]error{"member@example.test": nil, "sso-only@example.test": ErrInvalidCredentials, "nobody@example.test": ErrInvalidCredentials} {
		if _, _, err := a.Login(ctx, email, password, "192.0.2.1"); !errors.Is(err, want) {
			t.Errorf("sign-in as %s once a slot is free: %v, want %v", email, err, want)
		}
	}
	if n := failedSignIns(t, a); n != 2 {
		t.Errorf("%d failed sign-ins recorded after the two that were checked and refused, want 2", n)
	}
}

func failedSignIns(t *testing.T, a *Authenticator) int {
	t.Helper()
	n := 0
	if err := a.st.AuthView(context.Background(), func(as store.AuthScope) error {
		return as.Audit().Walk(context.Background(), 1, func(ev model.AuditEvent) error {
			if ev.Action == "auth.login.failed" {
				n++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestCheckPasswordNamesWhyItDidNotCheck: only the server's own load is ErrAuthBusy. A request
// that ended while it waited gets its own error, so it is reported as abandoned.
func TestCheckPasswordNamesWhyItDidNotCheck(t *testing.T) {
	busyFixture(t)
	const password = "member-password-1"
	encoded, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	release := takeEverySlot(t)

	gone, cancel := context.WithCancel(context.Background())
	cancel()
	late, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	for _, c := range []struct {
		name    string
		ctx     context.Context
		encoded string
		want    error
	}{
		{"every slot taken", context.Background(), encoded, ErrAuthBusy},
		{"no account to check", context.Background(), dummyHash(), ErrAuthBusy},
		{"the caller left", gone, encoded, context.Canceled},
		{"the request's own deadline passed", late, encoded, context.DeadlineExceeded},
		{"a hash nothing can match", context.Background(), "not a hash", nil},
	} {
		if match, err := checkPassword(c.ctx, password, c.encoded); match || !errors.Is(err, c.want) {
			t.Errorf("%s: checkPassword = (%v, %v), want (false, %v)", c.name, match, err, c.want)
		}
	}

	release()
	if match, err := checkPassword(context.Background(), password, encoded); err != nil || !match {
		t.Errorf("a free slot: checkPassword = (%v, %v), want (true, <nil>)", match, err)
	}
	if match, err := checkPassword(context.Background(), password, dummyHash()); err != nil || match {
		t.Errorf("no account to check, a free slot: checkPassword = (%v, %v), want (false, <nil>)", match, err)
	}
}

// TestSettingAPasswordWaitsForASlot: an administrator's work is not refused because people are
// signing in. It waits longer than a sign-in does, and ends with its own request.
func TestSettingAPasswordWaitsForASlot(t *testing.T) {
	a, admin := busyFixture(t)
	release := takeEverySlot(t)
	created := make(chan error, 1)
	go func() {
		_, err := a.CreateUser(context.Background(), admin, NewUser{Email: "member@example.test", DisplayName: "Member", Password: "member-password-1"})
		created <- err
	}()
	select {
	case err := <-created:
		t.Fatalf("creating an account with every slot taken ended (%v), want it to wait", err)
	case <-time.After(10 * passwordWait):
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := hashPassword(gone, "member-password-1"); !errors.Is(err, context.Canceled) {
		t.Errorf("hashing for a caller who left, with every slot taken: %v, want context.Canceled", err)
	}
	release()
	if err := <-created; err != nil {
		t.Fatalf("creating an account once a slot is free: %v", err)
	}
}
