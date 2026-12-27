// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestResolveAndReadinessSkipInaccessibleOrgKeysAndUseCallerOwnOrShared verifies that
// GET/POST /v1/m/sessions/provider-profiles/resolve and GET /v1/m/sessions/provider-profiles/readiness
// never fail with 403 simply because an older inaccessible organization key exists first:
//   - Engineer with an older unshared organization key + newer shared organization key:
//     resolve, readiness, and default launch skip the older unshared key and use the shared key.
//   - Engineer with an older unshared organization key + caller's own API key:
//     resolve and readiness use the caller's own API key instead of answering 403.
//   - Engineer with an older unshared organization key + caller's own signed-in account:
//     resolve uses the caller's own signed-in account instead of answering 403.
//   - Business with key A assigned only to another user + key B open (shared unassigned):
//     resolve and readiness skip key A and pick key B.
func TestResolveAndReadinessSkipInaccessibleOrgKeysAndUseCallerOwnOrShared(t *testing.T) {
	t.Run("engineer skips older unshared org key and resolves newer shared org key", func(t *testing.T) {
		f := newEditionProviderFixture(t, "resolve-skip-older")
		f.setEngineer()

		// 1. Older unshared organization key (e.g. created closed or pre-upgrade shared=NULL).
		older := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
			"kind": "anthropic", "display_name": "Older Closed Org Key", "api_key": testProviderKey,
			"organization": true, "shared": false,
		}, f.hdr)
		if older.code != http.StatusCreated {
			t.Fatalf("create older closed org key = %d %s", older.code, older.raw)
		}
		olderKeyRef := older.body["provider_ref"].(string)
		if pr := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.owner, map[string]any{
			"driver": "claude", "display_name": "Older Closed Profile",
			"auth_source": AuthSourceManagedInjection, "provider_record_ref": olderKeyRef,
		}, f.hdr); pr.code != http.StatusCreated {
			t.Fatalf("create older closed profile = %d %s", pr.code, pr.raw)
		}

		// 2. Newer shared organization key + profile.
		sharedKeyRef, sharedProfRef := createOrgKeyAndProfile(t, f, "Newer Shared Org Key", "claude", "anthropic")

		// Luka (editor) and Mia (viewer) must resolve to the newer shared key, never 403 on the older one.
		for who, tok := range map[string]string{"luka": f.luka, "mia": f.mia} {
			res := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", tok, f.hdr)
			if res.code != http.StatusOK {
				t.Fatalf("%s GET resolve = %d %s, want 200 on shared key %s", who, res.code, res.raw, sharedKeyRef)
			}
			prov, _ := res.body["provider"].(map[string]any)
			if prov == nil || prov["provider_ref"] != sharedKeyRef {
				t.Errorf("%s GET resolve picked %v, want provider_ref=%s", who, res.body, sharedKeyRef)
			}

			ready := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", tok, f.hdr)
			if ready.code != http.StatusOK {
				t.Fatalf("%s GET readiness = %d %s", who, ready.code, ready.raw)
			}
			tools, _ := ready.body["tools"].([]any)
			var claudeReady bool
			for _, item := range tools {
				m, _ := item.(map[string]any)
				if m["driver"] == "claude" && m["ready"] == true {
					if p, _ := m["provider"].(map[string]any); p != nil && p["provider_ref"] == sharedKeyRef {
						claudeReady = true
					}
				}
			}
			if !claudeReady {
				t.Errorf("%s readiness did not report claude ready on %s: %s", who, sharedKeyRef, ready.raw)
			}
		}

		// Luka POST resolve and default launch (no profile named) must succeed on the shared key.
		postRes := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.luka, map[string]any{"driver": "claude"}, f.hdr)
		if postRes.code != http.StatusOK {
			t.Fatalf("luka POST resolve = %d %s, want 200", postRes.code, postRes.raw)
		}
		if prof, _ := postRes.body["profile"].(map[string]any); prof == nil || prof["profile_ref"] != sharedProfRef {
			t.Errorf("luka POST resolve profile = %v, want %s", postRes.body, sharedProfRef)
		}
		if run := f.launch(f.luka, ""); run.code != http.StatusCreated {
			t.Errorf("luka default launch = %d %s, want 201", run.code, run.raw)
		}
	})

	t.Run("engineer uses caller own key before 403 when only unshared org key exists", func(t *testing.T) {
		f := newEditionProviderFixture(t, "resolve-own-key")
		f.setEngineer()

		// Unshared org key exists first.
		older := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
			"kind": "anthropic", "display_name": "Admin Only Org Key", "api_key": testProviderKey,
			"organization": true, "shared": false,
		}, f.hdr)
		if older.code != http.StatusCreated {
			t.Fatalf("create unshared org key = %d %s", older.code, older.raw)
		}

		// Luka adds his own Anthropic key.
		own := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luka, map[string]any{
			"kind": "anthropic", "display_name": "Luka Own Key", "api_key": testProviderKey,
		}, f.hdr)
		if own.code != http.StatusCreated {
			t.Fatalf("luka create own key = %d %s", own.code, own.raw)
		}
		ownKeyRef := own.body["provider_ref"].(string)

		res := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.luka, f.hdr)
		if res.code != http.StatusOK {
			t.Fatalf("luka GET resolve with own key = %d %s, want 200", res.code, res.raw)
		}
		prov, _ := res.body["provider"].(map[string]any)
		if prov == nil || prov["provider_ref"] != ownKeyRef {
			t.Errorf("luka GET resolve picked %v, want own key %s", res.body, ownKeyRef)
		}

		postRes := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.luka, map[string]any{"driver": "claude"}, f.hdr)
		if postRes.code != http.StatusOK {
			t.Fatalf("luka POST resolve with own key = %d %s, want 200", postRes.code, postRes.raw)
		}
	})

	t.Run("engineer uses caller own signed-in account before 403 when only unshared org key exists", func(t *testing.T) {
		f := newEditionProviderFixture(t, "resolve-own-login")
		f.setEngineer()

		// Unshared org key exists first.
		older := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
			"kind": "anthropic", "display_name": "Admin Only Org Key", "api_key": testProviderKey,
			"organization": true, "shared": false,
		}, f.hdr)
		if older.code != http.StatusCreated {
			t.Fatalf("create unshared org key = %d %s", older.code, older.raw)
		}

		// Luka creates and signs in his own Claude account.
		acct := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", f.luka, map[string]any{
			"driver": "claude",
		}, f.hdr)
		if acct.code != http.StatusCreated && acct.code != http.StatusOK {
			t.Fatalf("luka create own account = %d %s", acct.code, acct.raw)
		}
		ownAcctRef := acct.body["account_ref"].(string)
		if err := f.m.RecordAccountSignIn(t.Context(), f.tenant, ownAcctRef, time.Now().UTC()); err != nil {
			t.Fatalf("record sign-in: %v", err)
		}
		f.m.ProfileLogin = func(_ context.Context, _ model.TenantID, _, ref string) (bool, bool, error) {
			return true, ref == ownAcctRef, nil
		}

		res := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.luka, f.hdr)
		if res.code != http.StatusOK {
			t.Fatalf("luka GET resolve with own signed-in account = %d %s, want 200", res.code, res.raw)
		}
		if prof, _ := res.body["profile"].(map[string]any); prof == nil || prof["profile_ref"] != ownAcctRef {
			t.Errorf("luka GET resolve profile = %v, want own account %s", res.body, ownAcctRef)
		}
	})

	t.Run("business skips key assigned to another user and resolves open shared key", func(t *testing.T) {
		f := newEditionProviderFixture(t, "resolve-biz-skip")
		f.setBusiness()

		claraKeyRef, _ := createOrgKeyAndProfile(t, f, "Clara Only Key", "claude", "anthropic")
		f.access.allow(claraKeyRef, f.claraID)
		openKeyRef, _ := createOrgKeyAndProfile(t, f, "Open Shared Key", "claude", "anthropic")

		res := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.luka, f.hdr)
		if res.code != http.StatusOK {
			t.Fatalf("Business luka GET resolve = %d %s, want 200 on open key %s", res.code, res.raw, openKeyRef)
		}
		prov, _ := res.body["provider"].(map[string]any)
		if prov == nil || prov["provider_ref"] != openKeyRef {
			t.Errorf("Business luka GET resolve picked %v, want open key %s", res.body, openKeyRef)
		}
	})
}

// readinessOfTool is one tool's row of the caller's readiness answer; nil when it is left out.
func (f *editionProviderFixture) readinessOfTool(tok, driver string) map[string]any {
	f.t.Helper()
	r := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", tok, f.hdr)
	if r.code != http.StatusOK {
		f.t.Fatalf("GET readiness = %d %s, want 200", r.code, r.raw)
	}
	tools, _ := r.body["tools"].([]any)
	for _, item := range tools {
		if row, _ := item.(map[string]any); row["driver"] == driver {
			return row
		}
	}
	return nil
}

// providerRefOf is the provider_ref an answer of readiness or resolve names; "" for none.
func providerRefOf(body map[string]any) string {
	p, _ := body["provider"].(map[string]any)
	ref, _ := p["provider_ref"].(string)
	return ref
}

// With an open organization key and a key of the caller's own, the readiness, both resolves and
// the start that names no profile all answer the caller's own key.
// Before, the readiness named the organization's and the start ran on the caller's, so New session
// showed one provider and used the other. The organization's stays theirs to choose by name, and
// nobody else is told of the caller's.
func TestReadinessNamesTheKeyAStartRunsOnWhenTheCallerHasTheirOwnAndAnOpenOne(t *testing.T) {
	addOwn := func(t *testing.T, f *editionProviderFixture) string {
		t.Helper()
		own := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luka, map[string]any{
			"kind": "anthropic", "display_name": "Luka's key", "api_key": testProviderKey,
		}, f.hdr)
		if own.code != http.StatusCreated {
			t.Fatalf("luka adds his key = %d %s", own.code, own.raw)
		}
		return own.body["provider_ref"].(string)
	}
	// startsOn checks the four answers a person starting a session meets.
	startsOn := func(t *testing.T, f *editionProviderFixture, who, tok, key string) {
		t.Helper()
		if row := f.readinessOfTool(tok, "claude"); row["ready"] != true || row["reason"] != ResolveAPIKey || providerRefOf(row) != key {
			t.Errorf("%s's readiness = %v, want claude ready on %s", who, row, key)
		}
		if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", tok, f.hdr); got.code != http.StatusOK || providerRefOf(got.body) != key {
			t.Errorf("%s's GET resolve = %d %s, want %s", who, got.code, got.raw, key)
		}
		if got := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", tok, map[string]any{"driver": "claude"}, f.hdr); (got.code != http.StatusOK && got.code != http.StatusCreated) || providerRefOf(got.body) != key {
			t.Errorf("%s's POST resolve = %d %s, want %s", who, got.code, got.raw, key)
		}
		run := f.launch(tok, "")
		if run.code != http.StatusCreated {
			t.Errorf("%s's start that names no profile = %d %s, want 201", who, run.code, run.raw)
			return
		}
		ref, _ := run.body["provider_profile_ref"].(string)
		prof, err := f.m.GetProfile(t.Context(), f.tenant, ref)
		if err != nil || prof.ProviderRecordRef != key {
			t.Errorf("%s's start ran on profile %q with key %q (%v), want key %s", who, ref, prof.ProviderRecordRef, err, key)
		}
	}
	for _, edition := range []struct {
		name string
		set  func(*editionProviderFixture)
	}{{"engineer", (*editionProviderFixture).setEngineer}, {"business", (*editionProviderFixture).setBusiness}} {
		t.Run(edition.name, func(t *testing.T) {
			f := newEditionProviderFixture(t, "both-keys-"+edition.name)
			edition.set(f)
			sharedKey, sharedProfile := createOrgKeyAndProfile(t, f, "Open org key", "claude", "anthropic")
			startsOn(t, f, "luka", f.luka, sharedKey)

			ownKey := addOwn(t, f)
			startsOn(t, f, "luka", f.luka, ownKey)
			if named := f.launch(f.luka, sharedProfile); named.code != http.StatusCreated || named.body["provider_profile_ref"] != sharedProfile {
				t.Errorf("luka's start on the open profile, by name = %d %s, want 201 on %s", named.code, named.raw, sharedProfile)
			}
			startsOn(t, f, "clara", f.clara, sharedKey)
		})
	}

	// The same where the provider refused the organization's key at its last test: the caller is
	// not told to replace a key a start of theirs does not use.
	t.Run("the organization's key was refused", func(t *testing.T) {
		f := newEditionProviderFixture(t, "both-keys-refused")
		f.setEngineer()
		sharedKey, _ := createOrgKeyAndProfile(t, f, "Refused org key", "claude", "anthropic")
		WithProviderProbe(&fakeProbe{err: ErrProviderRefused})(f.m)
		if rec, err := f.m.TestProviderRecord(t.Context(), f.tenant, sharedKey); err != nil || rec.ProbeState != ProbeRefused {
			t.Fatalf("the test of the organization's key = %q %v, want %q", rec.ProbeState, err, ProbeRefused)
		}
		if row := f.readinessOfTool(f.luka, "claude"); row["ready"] == true || row["code"] != resolveCodeKeyRefused {
			t.Fatalf("luka's readiness before his own key = %v, want %s", row, resolveCodeKeyRefused)
		}
		startsOn(t, f, "luka", f.luka, addOwn(t, f))
	})
}
