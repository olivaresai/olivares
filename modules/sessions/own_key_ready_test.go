// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// A person who is no administrator adds a key that runs a tool installed here, on a server
// whose own login of that tool is not theirs (several people): New session lets them start on
// it at once. Before, the readiness answer left the tool out, so the form said only
// «OpenCode cannot start yet», the preview and the resolve said «sign in to your own account»,
// and the key ran only after an account of the tool happened to be made (the Sign in of
// Connect another tool, not completed), as measured on the published 1.0.0.
func TestAPersonsOwnKeyMakesTheToolReadyWithNoAccountOfIt(t *testing.T) {
	f := newLaunchPeople(t)
	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "openai", "display_name": "Ivan's key", "api_key": testProviderKey, "default_model": "ivan-model",
	}, f.hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("ivan adds his key = %d %s", rec.code, rec.raw)
	}
	key := rec.body["provider_ref"].(string)

	ready := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr)
	if ready.code != http.StatusOK {
		t.Fatalf("readiness = %d %s", ready.code, ready.raw)
	}
	var opencode map[string]any
	for _, row := range ready.body["tools"].([]any) {
		if r := row.(map[string]any); r["driver"] == "opencode" {
			opencode = r
		}
	}
	if opencode == nil || opencode["ready"] != true || opencode["reason"] != ResolveAPIKey {
		t.Fatalf("OpenCode in Ivan's readiness = %v, want ready on his own key (%s)", opencode, ready.raw)
	}
	if p, _ := opencode["provider"].(map[string]any); p == nil || p["provider_ref"] != key {
		t.Fatalf("OpenCode runs on %v, want Ivan's key %s", opencode["provider"], key)
	}

	preview := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr)
	if preview.code != http.StatusOK || preview.body["reason"] != ResolveAPIKey {
		t.Fatalf("preview = %d %s, want his key", preview.code, preview.raw)
	}
	resolved := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.ivan, map[string]any{"driver": "opencode"}, f.hdr)
	if resolved.code != http.StatusOK && resolved.code != http.StatusCreated {
		t.Fatalf("resolve = %d %s, want his key's profile", resolved.code, resolved.raw)
	}

	// Nobody else is told of it, nor runs on it: Luis has no key and is not given Ivan's.
	other := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.luis, f.hdr)
	for _, row := range other.body["tools"].([]any) {
		if r := row.(map[string]any); r["driver"] == "opencode" && r["ready"] == true {
			t.Fatalf("Luis's readiness = %v, want OpenCode not ready on Ivan's key", r)
		}
	}
	if got := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.luis, map[string]any{"driver": "opencode"}, f.hdr); got.code == http.StatusOK || got.code == http.StatusCreated {
		t.Fatalf("Luis resolves OpenCode = %d %s, want no profile on Ivan's key", got.code, got.raw)
	}
}

// A person's own key runs only a tool this node can start. For a tool that is not installed,
// the preview and the resolve answer 409 tool_not_installed and make no profile, as for the
// organization's own login; before, the key answered 200 and 201 for it. A sign-in status
// that cannot be read is said as such (503), never turned into a refusal of access (403).
func TestAPersonsOwnKeyDoesNotRunAToolThatIsNotInstalled(t *testing.T) {
	f := newLaunchPeople(t)
	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "openai", "display_name": "Ivan's key", "api_key": testProviderKey, "default_model": "ivan-model",
	}, f.hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("ivan adds his key = %d %s", rec.code, rec.raw)
	}
	f.m.ToolLogin = func(_ context.Context, _ model.TenantID, driver string) (bool, bool, error) {
		return driver != "opencode", false, nil
	}
	preview := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr)
	if preview.code != http.StatusConflict || errCodeOf(preview) != resolveCodeToolNotInstalled {
		t.Fatalf("preview of an OpenCode nobody installed = %d %s, want 409 %s", preview.code, preview.raw, resolveCodeToolNotInstalled)
	}
	resolved := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.ivan, map[string]any{"driver": "opencode"}, f.hdr)
	if resolved.code != http.StatusConflict || errCodeOf(resolved) != resolveCodeToolNotInstalled {
		t.Fatalf("resolve of an OpenCode nobody installed = %d %s, want 409 %s", resolved.code, resolved.raw, resolveCodeToolNotInstalled)
	}
	if made, _, err := f.m.ListProfiles(context.Background(), f.tenant, ProfileActive, model.Query{Filters: []model.Filter{eq(colPPDriver, "opencode")}, Limit: 10}); err != nil || len(made) != 0 {
		t.Fatalf("profiles of an OpenCode nobody installed = %+v %v, want none", made, err)
	}
	ready := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr)
	for _, row := range ready.body["tools"].([]any) {
		if r := row.(map[string]any); r["driver"] == "opencode" && (r["ready"] == true || r["code"] != resolveCodeToolNotInstalled) {
			t.Fatalf("OpenCode in Ivan's readiness = %v, want not installed", r)
		}
	}

	f.m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) {
		return false, false, errors.New("the status read failed")
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr); got.code != http.StatusServiceUnavailable {
		t.Fatalf("preview while the status cannot be read = %d %s, want 503", got.code, got.raw)
	}
}
