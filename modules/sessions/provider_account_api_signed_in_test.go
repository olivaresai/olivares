// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"
)

// TestProviderAccount_RecordsWhenItsSignInCompleted (, the «Expired» state): the engine
// keeps when the tool last confirmed the sign-in of a named account, and the account read
// and list carry it as last_login_at. The console says «Expired» when the tool then reports
// the account signed out, so the time must be the account's own, in its own tenant.
func TestProviderAccount_RecordsWhenItsSignInCompleted(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			m, st := openProfileModule(t, be, nil)
			tenant := ensureTenant(t, st, "signed-in-"+be.name)
			other := ensureTenant(t, st, "signed-in-other-"+be.name)
			a := newAcctAPI(m, st, tenant)
			refs := acctProfiles(t, m, tenant, "claude", 2)
			ref, plain := refs[0].Ref, refs[1].Ref
			if r := a.adopt(ref, "claude-b"); r.code != http.StatusOK {
				t.Fatalf("adopt = %d %s", r.code, r.raw)
			}
			path := "/provider-accounts/" + ref

			// An account nobody has signed in through the product has no sign-in time:
			// unknown is absent, never a guessed time.
			if r := a.call(http.MethodGet, path, nil); r.code != http.StatusOK {
				t.Fatalf("get = %d %s", r.code, r.raw)
			} else if _, has := r.body["last_login_at"]; has {
				t.Fatalf("new account carries last_login_at: %s", r.raw)
			}

			digest := acctDigest(t, m, tenant, ref)
			first := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
			if err := m.RecordAccountSignIn(context.Background(), tenant, ref, first); err != nil {
				t.Fatalf("record: %v", err)
			}
			readAt := func(label string, row map[string]any) time.Time {
				t.Helper()
				text, _ := row["last_login_at"].(string)
				at, err := time.Parse(time.RFC3339Nano, text)
				if err != nil {
					t.Fatalf("%s last_login_at = %q: %v", label, text, err)
				}
				return at
			}
			if got := readAt("get", a.call(http.MethodGet, path, nil).body); !got.Equal(first) {
				t.Fatalf("get last_login_at = %v, want %v", got, first)
			}
			items := a.list("").items()
			if len(items) != 1 {
				t.Fatalf("list = %v, want the one account", items)
			}
			if got := readAt("list", items[0]); !got.Equal(first) {
				t.Fatalf("list last_login_at = %v, want %v", got, first)
			}
			// The time says nothing about how the account launches.
			if got := acctDigest(t, m, tenant, ref); got != digest {
				t.Fatal("recording a sign-in changed the launch digest")
			}

			// A later sign-in replaces it.
			second := first.Add(48 * time.Hour)
			if err := m.RecordAccountSignIn(context.Background(), tenant, ref, second); err != nil {
				t.Fatalf("record again: %v", err)
			}
			if got := readAt("get", a.call(http.MethodGet, path, nil).body); !got.Equal(second) {
				t.Fatalf("get last_login_at = %v, want the later %v", got, second)
			}

			// Another organization cannot write this account's time, and is told nothing
			// about whether the reference exists.
			before := acctRow(t, m, tenant, ref)
			if err := m.RecordAccountSignIn(context.Background(), other, ref, first); !errors.Is(err, ErrAccountNotFound) {
				t.Fatalf("record from another tenant = %v, want ErrAccountNotFound", err)
			}
			if after := acctRow(t, m, tenant, ref); !reflect.DeepEqual(after, before) {
				t.Fatal("a refused record changed the row")
			}

			// A profile no one named is not an account: the default login has no sign-in
			// of its own to record here.
			if err := m.RecordAccountSignIn(context.Background(), tenant, plain, first); !errors.Is(err, ErrAccountNotFound) {
				t.Fatalf("record on an unnamed profile = %v, want ErrAccountNotFound", err)
			}
			if err := m.RecordAccountSignIn(context.Background(), tenant, "not-a-ref", first); !errors.Is(err, ErrAccountNotFound) {
				t.Fatalf("record on a malformed reference = %v, want ErrAccountNotFound", err)
			}
		})
	}
}
