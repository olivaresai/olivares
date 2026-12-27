// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// An assignment on a provider key adds people. Clara was assigned the profile that runs on
// the key; assigning the key to Luka leaves her what she had, on a shared key and on one that
// is not. Only a prohibition on the key takes it from her, and nobody named on neither gets in.
func TestAssigningAKeyKeepsThePeopleOfItsProfiles(t *testing.T) {
	for _, tc := range []struct {
		name     string
		shared   bool
		business bool
	}{
		{"engineer, shared key", true, false},
		{"engineer, key not shared", false, false},
		{"business, shared key", true, true},
		{"business, key not shared", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditionProviderFixture(t, "adds-org")
			f.setEngineer()
			if tc.business {
				f.setBusiness()
			}
			rita := f.h.userToken(f.owner, f.tenant, "rita@acme.example", auth.RoleEditor)
			key, prof := createOrgKeyAndProfile(t, f, "Team key", "claude", "anthropic")
			if !tc.shared {
				if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+key, f.owner, map[string]any{"shared": false}, f.hdr); r.code != http.StatusOK {
					t.Fatalf("stop sharing the key = %d %s", r.code, r.raw)
				}
			}
			reaches := func(step, who, tok string, want bool) {
				t.Helper()
				launch, read := http.StatusCreated, http.StatusOK
				if !want {
					launch, read = http.StatusForbidden, http.StatusNotFound
				}
				if r := f.launch(tok, prof); r.code != launch {
					t.Errorf("%s: %s starts a session on the profile = %d %s, want %d", step, who, r.code, r.raw, launch)
				}
				if r := f.launch(tok, ""); (r.code == http.StatusCreated) != want {
					t.Errorf("%s: %s starts a session naming no profile = %d %s, want allowed=%v", step, who, r.code, r.raw, want)
				}
				if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+prof, tok, f.hdr); r.code != read {
					t.Errorf("%s: %s reads the profile = %d %s, want %d", step, who, r.code, r.raw, read)
				}
				if r := f.h.do("GET", "/v1/m/sessions/providers/"+key, tok, f.hdr); r.code != read {
					t.Errorf("%s: %s reads the key's record = %d %s, want %d", step, who, r.code, r.raw, read)
				}
				if got := slices.Contains(f.listProfileRefs(tok), prof); got != want {
					t.Errorf("%s: %s is listed the profile = %v, want %v", step, who, got, want)
				}
				if got := slices.Contains(f.listProviderRefs(tok), key); got != want {
					t.Errorf("%s: %s is listed the key = %v, want %v", step, who, got, want)
				}
			}

			f.access.allow(prof, f.claraID)
			reaches("profile assigned", "clara", f.clara, true)

			// The key alone does not open the profile an administrator gave to Clara: its own list
			// says who uses it, so Luka is named there too.
			f.access.allow(key, f.lukaID)
			if r := f.launch(f.luka, prof); r.code != http.StatusForbidden {
				t.Errorf("luka, named on the key only, starts a session on clara's profile = %d %s, want 403", r.code, r.raw)
			}
			f.access.allow(prof, f.lukaID)
			reaches("key assigned to luka", "luka", f.luka, true)
			reaches("key assigned to luka", "clara", f.clara, true)
			reaches("key assigned to luka", "rita", rita, false)

			// Reaching the key by her profile does not let her put another profile on it.
			if r := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.clara, map[string]any{
				"driver": "claude", "display_name": "Another", "auth_source": AuthSourceManagedInjection, "provider_record_ref": key,
			}, f.hdr); r.code != http.StatusForbidden {
				t.Errorf("clara makes another profile on the key = %d %s, want 403", r.code, r.raw)
			}

			f.access.deny(key, f.claraID)
			reaches("key forbidden to clara", "clara", f.clara, false)
			reaches("key forbidden to clara", "luka", f.luka, true)
		})
	}
}
