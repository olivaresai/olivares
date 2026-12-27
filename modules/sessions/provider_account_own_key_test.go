// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// ownKeyTools are the ways a person runs a tool without a vendor's sign-in: a key of their
// own, and a local model, which takes no key.
var ownKeyTools = []struct {
	name, driver string
	provider     map[string]any
}{
	{"Claude Code on an API key", "claude", map[string]any{"kind": "anthropic", "display_name": "My key", "api_key": testProviderKey}},
	{"Codex on an API key", "codex", map[string]any{"kind": "openai", "display_name": "My key", "api_key": testProviderKey}},
	{"OpenCode on a local Ollama", "opencode", map[string]any{"kind": "ollama", "display_name": "Local", "base_url": "http://127.0.0.1:11434"}},
}

const ownAccountsPath = "/v1/m/sessions/provider-accounts"

// ownKeyProfile adds provider as the person of token and makes their profile of driver on it.
func (f launchPeople) ownKeyProfile(t *testing.T, token, driver string, provider map[string]any) string {
	t.Helper()
	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", token, provider, f.hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("add the provider = %d %s", rec.code, rec.raw)
	}
	made := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", token, map[string]any{
		"driver": driver, "display_name": "On my key", "auth_source": AuthSourceManagedInjection, "provider_record_ref": rec.body["provider_ref"],
	}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("make the profile = %d %s", made.code, made.raw)
	}
	ref := made.body["profile_ref"].(string)
	if prof, err := f.m.GetProfile(context.Background(), f.tenant, ref); err != nil || prof.OwnerRef == "" {
		t.Fatalf("the profile on the person's key = %+v %v, want it theirs", prof, err)
	}
	return ref
}

// A person who runs a tool on their own key, or on a local model, makes their own account of
// it: that profile signs in to no vendor. It is so before and after a restart, which gives
// the profile a name. The profile stays as it was, and a second ask answers the same account.
func TestAKeyProfileNeverTakesThePlaceOfAPersonsOwnAccount(t *testing.T) {
	for _, tool := range ownKeyTools {
		for _, restarted := range []bool{false, true} {
			name := tool.name
			if restarted {
				name += ", after a restart"
			}
			t.Run(name, func(t *testing.T) {
				bothStores(t, func(t *testing.T) {
					ctx := context.Background()
					f := newLaunchPeople(t)
					key := f.ownKeyProfile(t, f.ivan, tool.driver, tool.provider)
					if restarted {
						if _, err := f.m.AdoptUnnamedProfiles(ctx, f.tenant); err != nil {
							t.Fatal(err)
						}
					}
					before, err := f.m.GetProfile(ctx, f.tenant, key)
					if err != nil {
						t.Fatal(err)
					}

					mine := map[string]any{"driver": tool.driver}
					own := f.h.doJSON("POST", ownAccountsPath+"/mine", f.ivan, mine, f.hdr)
					if own.code != http.StatusCreated || own.body["account_ref"] == key || own.body["auth_source"] != AuthSourceAccountHome {
						t.Fatalf("Ivan's own account = %d %s, want 201 with a new account on the tool's own login", own.code, own.raw)
					}
					if again := f.h.doJSON("POST", ownAccountsPath+"/mine", f.ivan, mine, f.hdr); again.code != http.StatusOK || again.body["account_ref"] != own.body["account_ref"] {
						t.Fatalf("Ivan's second ask = %d %s, want 200 with the same account", again.code, again.raw)
					}
					after, err := f.m.GetProfile(ctx, f.tenant, key)
					if err != nil || after.State != ProfileActive || after.AuthSource != before.AuthSource || after.ProviderRecordRef != before.ProviderRecordRef || after.OwnerRef != before.OwnerRef {
						t.Fatalf("the profile on his key = %+v %v, want it as it was: %+v", after, err, before)
					}

					// The account he has is still the one the server makes for him.
					person := auth.Principal{Kind: auth.KindUser, UserID: model.ID(after.OwnerRef), CredID: model.NewID()}
					if _, err := f.m.CreateProviderAccount(ctx, person, f.tenant, CreateProviderAccountInput{Driver: tool.driver, Owner: person.UserID}); statusOf(err) != http.StatusConflict {
						t.Fatalf("a second account of his own that nobody asked for = %v, want 409", err)
					}

					// Once it is retired, the next ask makes a new one, not the retired one or the key's.
					first := own.body["account_ref"].(string)
					if r := f.h.do("POST", "/v1/m/sessions/provider-profiles/"+first+"/retire", f.root, f.hdr); r.code != http.StatusOK {
						t.Fatalf("retire his account = %d %s", r.code, r.raw)
					}
					next := f.h.doJSON("POST", ownAccountsPath+"/mine", f.ivan, mine, f.hdr)
					if next.code != http.StatusCreated || next.body["account_ref"] == first || next.body["account_ref"] == key {
						t.Fatalf("Ivan's account after his first was retired = %d %s, want 201 with a new one", next.code, next.raw)
					}
				})
			})
		}
	}
}

// Claiming an account nobody owns follows the same rule: a profile on a key, or on a local
// model, is not in the way, and an account of the vendor is.
func TestAKeyProfileDoesNotStopAClaimAndAnOwnAccountDoes(t *testing.T) {
	for _, tool := range ownKeyTools {
		t.Run(tool.name, func(t *testing.T) {
			bothStores(t, func(t *testing.T) {
				ctx := context.Background()
				f := newLaunchPeople(t)
				f.ownKeyProfile(t, f.marta, tool.driver, tool.provider)
				claim := func(name string) resp {
					login, err := f.m.CreateProviderAccount(ctx, auth.Principal{}, f.tenant, CreateProviderAccountInput{Driver: tool.driver, Name: name})
					if err != nil {
						t.Fatal(err)
					}
					return f.h.doJSON("POST", ownAccountsPath+"/"+login.Ref+"/claim", f.marta, map[string]any{}, f.hdr)
				}
				if got := claim("first"); got.code != http.StatusOK || got.body["owner_id"] == "" {
					t.Fatalf("Marta, who has only her key's profile, claims a login = %d %s, want 200 with her as owner", got.code, got.raw)
				}
				if got := claim("second"); got.code != http.StatusConflict {
					t.Fatalf("Marta claims a second login of the tool = %d %s, want 409", got.code, got.raw)
				}
			})
		})
	}
}
