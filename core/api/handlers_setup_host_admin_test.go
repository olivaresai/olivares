// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// fakeHostAdmin stands in for the appliance's one-shot root helper: it records what the engine
// handed it and, like the helper, closes the path for good once it has created an account.
type fakeHostAdmin struct {
	mu    sync.Mutex
	state api.HostAdminState
	got   []api.HostAdminRequest
}

func (f *fakeHostAdmin) State(context.Context) (api.HostAdminState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, nil
}

func (f *fakeHostAdmin) Create(_ context.Context, req api.HostAdminRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, req)
	if f.state != api.HostAdminOpen {
		return api.ErrHostAdminClosed
	}
	f.state = api.HostAdminClosed
	return nil
}

func (f *fakeHostAdmin) requests() []api.HostAdminRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]api.HostAdminRequest(nil), f.got...)
}

// hostPassword is a password made for this test run, never a real one.
func hostPassword(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return "host-" + hex.EncodeToString(raw)
}

func hostAdminHarness(t *testing.T, state api.HostAdminState) (*harness, *fakeHostAdmin) {
	t.Helper()
	fake := &fakeHostAdmin{state: state}
	h := newHarnessOpts(t, func(o *api.Options) { o.HostAdmin = fake })
	return h, fake
}

// On a seedless appliance whose host has no administrator, setup leaves the token for the host
// step, and the token no longer opens setup itself.
func TestHostAdmin_SetupLeavesTheTokenForTheHostStepOnly(t *testing.T) {
	h, _ := hostAdminHarness(t, api.HostAdminOpen)
	h.adminLogin()
	if !h.setupTokFile.Verify(h.setupTok) {
		t.Fatal("setup consumed the token the host administrator step needs")
	}
	r := h.do("POST", "/v1/setup", "", map[string]any{"token": h.setupTok, "email": "second@x.io", "password": "supersecret2"}, nil)
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "setup_complete") {
		t.Fatalf("a second setup with the kept token = %d %s, want 409 setup_complete", r.code, r.raw)
	}

	// Without the path (any other install, or a host that has an administrator) setup stays single-use.
	for _, state := range []api.HostAdminState{api.HostAdminExists, api.HostAdminClosed} {
		h, _ := hostAdminHarness(t, state)
		h.adminLogin()
		if h.setupTokFile.Exists() {
			t.Errorf("%s: setup left its token behind", state)
		}
	}
}

// The gate's states, each deny-closed, and the one that opens it.
func TestHostAdmin_GateStates(t *testing.T) {
	password := hostPassword(t)
	body := func(token string) map[string]any {
		return map[string]any{"token": token, "account": "ana", "password": password}
	}

	t.Run("no helper on this install: 501", func(t *testing.T) {
		h := newHarness(t)
		admin := h.adminLogin()
		if r := h.do("GET", "/v1/setup/host-admin", admin, nil, nil); r.code != http.StatusOK || r.body["state"] != "unavailable" {
			t.Fatalf("state = %d %s", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/setup/host-admin", admin, body("olst_x"), nil); r.code != http.StatusNotImplemented {
			t.Fatalf("POST = %d %s, want 501", r.code, r.raw)
		}
	})

	t.Run("no product administrator session: 401", func(t *testing.T) {
		h, fake := hostAdminHarness(t, api.HostAdminOpen)
		h.adminLogin()
		if r := h.do("POST", "/v1/setup/host-admin", "", body(h.setupTok), nil); r.code != http.StatusUnauthorized {
			t.Fatalf("POST without a session = %d %s, want 401", r.code, r.raw)
		}
		if len(fake.requests()) != 0 {
			t.Fatal("the helper was handed a request without a session")
		}
	})

	t.Run("no setup token: 403", func(t *testing.T) {
		h, fake := hostAdminHarness(t, api.HostAdminOpen)
		admin := h.adminLogin()
		for _, token := range []string{"", "olst_" + strings.Repeat("A", 52), h.setupTok + "x"} {
			if r := h.do("POST", "/v1/setup/host-admin", admin, body(token), nil); r.code != http.StatusForbidden {
				t.Fatalf("token %q = %d %s, want 403", token, r.code, r.raw)
			}
		}
		if len(fake.requests()) != 0 {
			t.Fatal("the helper was handed a request without the setup token")
		}
	})

	t.Run("an administrator exists: 409", func(t *testing.T) {
		h, fake := hostAdminHarness(t, api.HostAdminExists)
		admin := h.adminLogin()
		_ = h.setupTokFile.Consume()
		token, _, err := h.setupTokFile.Ensure()
		if err != nil {
			t.Fatal(err)
		}
		if r := h.do("POST", "/v1/setup/host-admin", admin, body(token), nil); r.code != http.StatusConflict || !strings.Contains(r.raw, "host_admin_exists") {
			t.Fatalf("POST = %d %s, want 409 host_admin_exists", r.code, r.raw)
		}
		if len(fake.requests()) != 0 {
			t.Fatal("the helper was handed a request while wheel has a member")
		}
	})

	t.Run("refused name or password: 400", func(t *testing.T) {
		h, fake := hostAdminHarness(t, api.HostAdminOpen)
		admin := h.adminLogin()
		for _, in := range []map[string]any{
			{"token": h.setupTok, "account": "root", "password": password},
			{"token": h.setupTok, "account": "olivares", "password": password},
			{"token": h.setupTok, "account": "Ana", "password": password},
			{"token": h.setupTok, "account": "ana", "password": "short"},
		} {
			if r := h.do("POST", "/v1/setup/host-admin", admin, in, nil); r.code != http.StatusBadRequest {
				t.Fatalf("%v = %d %s, want 400", in["account"], r.code, r.raw)
			}
		}
		if len(fake.requests()) != 0 {
			t.Fatal("the helper was handed a refused request")
		}
	})

	t.Run("ok: 201, then closed for good: 410", func(t *testing.T) {
		h, fake := hostAdminHarness(t, api.HostAdminOpen)
		admin := h.adminLogin()
		if r := h.do("GET", "/v1/setup/host-admin", admin, nil, nil); r.body["state"] != "open" {
			t.Fatalf("state = %s, want open", r.raw)
		}
		r := h.do("POST", "/v1/setup/host-admin", admin, body(h.setupTok), nil)
		if r.code != http.StatusCreated || r.body["account"] != "ana" {
			t.Fatalf("POST = %d %s, want 201", r.code, r.raw)
		}
		if h.setupTokFile.Exists() {
			t.Fatal("the setup token survived the host administrator")
		}
		again := h.do("POST", "/v1/setup/host-admin", admin, body(h.setupTok), nil)
		if again.code != http.StatusGone || !strings.Contains(again.raw, "host_admin_closed") {
			t.Fatalf("a second POST = %d %s, want 410 host_admin_closed", again.code, again.raw)
		}
		if n := len(fake.requests()); n != 1 {
			t.Fatalf("the helper was handed %d requests, want 1", n)
		}

		// One ledger record: who and the account, never the hash or the password. Walk carries no
		// Meta (model.AuditEvent.Meta), so the record's stored metadata is read with WalkCanonical.
		records := 0
		ctx := context.Background()
		if err := h.st.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
			walker, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				return errors.New("the ledger does not give a record's stored metadata")
			}
			return walker.WalkCanonical(ctx, 1, func(e model.AuditEvent, raw string, _ []byte) error {
				if e.Action != "host.admin_created" {
					return nil
				}
				records++
				var meta map[string]any
				if err := json.Unmarshal([]byte(raw), &meta); err != nil {
					return err
				}
				if e.Actor == "" || meta["account"] != "ana" || len(meta) != 1 {
					t.Errorf("the record does not name who and only the account: actor %q meta %s", e.Actor, raw)
				}
				if strings.Contains(raw, "$6$") || strings.Contains(raw, password) {
					t.Errorf("the record carries the hash or the password: %s", raw)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		if records != 1 {
			t.Fatalf("%d host.admin_created records, want 1", records)
		}
	})
}

// The engine hashes the password: the helper receives a SHA-512 crypt hash that verifies the
// password, and nothing it receives carries the password itself.
func TestHostAdmin_TheHelperReceivesOnlyTheHash(t *testing.T) {
	h, fake := hostAdminHarness(t, api.HostAdminOpen)
	admin := h.adminLogin()
	password := hostPassword(t)
	token := h.setupTok
	if r := h.do("POST", "/v1/setup/host-admin", admin, map[string]any{"token": token, "account": "ana", "password": password}, nil); r.code != http.StatusCreated {
		t.Fatalf("POST = %d %s", r.code, r.raw)
	}
	got := fake.requests()
	if len(got) != 1 {
		t.Fatalf("%d requests", len(got))
	}
	req := got[0]
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), password) {
		t.Fatalf("the helper's request carries the password: %s", raw)
	}
	if req.Account != "ana" || req.SetupToken != token || !secure.ValidHostPasswordHash(req.PasswordHash) ||
		!secure.VerifyHostPassword(password, req.PasswordHash) {
		t.Fatalf("the helper's request is not the account, the token and a hash of the password: %+v", req)
	}
}
