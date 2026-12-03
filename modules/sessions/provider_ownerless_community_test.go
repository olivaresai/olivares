// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// On Olivares AI Community a provider key with no owner (one an upgrade brought from a
// release that had no owners) is used by administrators only: a member who starts on it,
// naming its profile or by the server's default, is refused with 403 edition_required naming
// Olivares AI Engineer, which shares one key with everyone, and told to add their own
// provider (EDITIONS P1, P5). Nothing starts.
func TestCommunityMemberIsToldWhyAKeyWithNoOwnerIsNotTheirs(t *testing.T) {
	f := newLaunchPeople(t)
	f.m.rt.OrganizationKeys = func() error {
		return api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/sessions/provider-accounts")
	}
	ownerless := mustCreateRecord(t, f.m, f.tenant, anthropicInput("Key from before owners"))
	made := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.marta, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": ownerless.Ref,
	}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("the administrator's profile on the key = %d %s", made.code, made.raw)
	}
	for what, body := range map[string]map[string]any{
		"naming the profile on it":                     {"provider_profile_ref": made.body["profile_ref"]},
		"with no account named (the server's default)": {},
	} {
		before := launchCount(f.runner)
		got := f.launch(f.ivan, body)
		if got.code != http.StatusForbidden || launchCount(f.runner) != before {
			t.Errorf("a member starting %s = %d %s, want 403 and nothing started", what, got.code, got.raw)
			continue
		}
		errBody, _ := got.body["error"].(map[string]any)
		message, _ := errBody["message"].(string)
		if errBody["code"] != "edition_required" || errBody["edition"] != license.EditionEngineer ||
			!strings.Contains(message, "Olivares AI Engineer") || !strings.Contains(message, "add your own provider") {
			t.Errorf("a member starting %s = %s, want edition_required naming Olivares AI Engineer and the way to their own provider", what, got.raw)
		}
	}
}

// A store that cannot say whether a key's profile was assigned is an internal failure, and
// it answers as one: 503, never a refusal that sends the person to another edition and
// never "not assigned". Nothing starts.
func TestAnUnreadableAssignmentIsNeverAnEditionRefusal(t *testing.T) {
	f := newLaunchPeople(t)
	f.m.rt.OrganizationKeys = func() error {
		return api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/sessions/provider-accounts")
	}
	ownerless := mustCreateRecord(t, f.m, f.tenant, anthropicInput("Key from before owners"))
	made := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.marta, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": ownerless.Ref,
	}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("the administrator's profile on the key = %d %s", made.code, made.raw)
	}
	access := &fakeProfileAccess{}
	access.setErr(errors.New("assignment store unavailable"))
	f.m.rt.ProfileAccess = access
	before := launchCount(f.runner)
	got := f.launch(f.ivan, map[string]any{"provider_profile_ref": made.body["profile_ref"]})
	if got.code != http.StatusServiceUnavailable || strings.Contains(got.raw, "edition_required") || launchCount(f.runner) != before {
		t.Fatalf("a start whose assignment cannot be read = %d %s, want 503, no edition refusal, nothing started", got.code, got.raw)
	}
}

// A list never leaves out a profile, or the key under it, because its assignment could not be
// read: leaving it out would say "not yours" over a store failure. The list answers 503
// «provider profile assignment could not be read», as the read of the one profile does.
func TestAListAnswersAnUnreadableAssignmentInsteadOfLeavingTheProfileOut(t *testing.T) {
	f := newLaunchPeople(t)
	f.m.rt.OrganizationKeys = func() error {
		return api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/sessions/provider-accounts")
	}
	ownerless := mustCreateRecord(t, f.m, f.tenant, anthropicInput("Key from before owners"))
	made := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.marta, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": ownerless.Ref,
	}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("the administrator's profile on the key = %d %s", made.code, made.raw)
	}
	access := &fakeProfileAccess{}
	access.setErr(errors.New("assignment store unavailable"))
	f.m.rt.ProfileAccess = access
	for _, path := range []string{"provider-profiles", "providers"} {
		got := f.h.doJSON("GET", "/v1/m/sessions/"+path, f.ivan, nil, f.hdr)
		if got.code != http.StatusServiceUnavailable || !strings.Contains(got.raw, "provider profile assignment could not be read") {
			t.Errorf("a member's list of %s whose assignment cannot be read = %d %s, want 503 «provider profile assignment could not be read»", path, got.code, got.raw)
		}
	}
}
