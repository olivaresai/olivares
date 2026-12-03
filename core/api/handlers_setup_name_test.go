// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// The first administrator gives their name at setup, as every person added
// later does, so people read who invited them and who acted. The reply and the
// signed-in person both carry it, trimmed.
func TestSetupKeepsTheNameTheFirstAdministratorGives(t *testing.T) {
	h := newHarness(t)
	r := h.do("POST", "/v1/setup", "", map[string]any{
		"token": h.setupTok, "email": "emma.carter@larkspur.example", "password": "supersecret1",
		"display_name": "  Emma Carter ",
	}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("setup = %d %s", r.code, r.raw)
	}
	if r.body["display_name"] != "Emma Carter" {
		t.Fatalf("setup reply display_name = %v, want %q", r.body["display_name"], "Emma Carter")
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "emma.carter@larkspur.example", "password": "supersecret1"}, nil)
	token, _ := lr.body["token"].(string)
	if token == "" {
		t.Fatalf("login = %d %s", lr.code, lr.raw)
	}
	who := h.do("GET", "/v1/auth/whoami", token, nil, nil)
	if !strings.Contains(who.raw, `"Emma Carter"`) || strings.Contains(who.raw, `"Administrator"`) {
		t.Fatalf("whoami = %d %s, want the name she gave", who.code, who.raw)
	}
}

// A setup that names nobody keeps the name existing clients have always produced.
func TestSetupWithoutANameKeepsAdministrator(t *testing.T) {
	h := newHarness(t)
	r := h.do("POST", "/v1/setup", "", map[string]any{
		"token": h.setupTok, "email": "root@x.io", "password": "supersecret1", "display_name": "   ",
	}, nil)
	if r.code != http.StatusCreated || r.body["display_name"] != "Administrator" {
		t.Fatalf("setup = %d %s, want 201 and display_name Administrator", r.code, r.raw)
	}
}

// A name setup cannot show as given is refused before anything is provisioned.
func TestSetupRefusesAnUnshowableNameBeforeProvisioning(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"Emma\nCarter", "Emma\x1b[31m", strings.Repeat("e", 129)} {
		r := h.do("POST", "/v1/setup", "", map[string]any{
			"token": h.setupTok, "email": "root@x.io", "password": "supersecret1", "display_name": name,
		}, nil)
		if r.code != http.StatusBadRequest || !strings.Contains(r.raw, "display name") {
			t.Fatalf("setup with display_name %q = %d %s, want 400 naming the display name", name, r.code, r.raw)
		}
	}
	ctx := context.Background()
	var count int
	if err := h.st.System(ctx, func(sys store.SystemScope) error {
		orgs, err := sys.ListOrgs(ctx)
		for _, o := range orgs {
			if !o.TenantID.IsSystem() {
				count++
			}
		}
		return err
	}); err != nil {
		t.Fatalf("list orgs: %v", err)
	}
	if count != 0 {
		t.Fatalf("refused setups provisioned %d tenant(s), want 0", count)
	}
	if r := h.do("POST", "/v1/setup", "", map[string]any{
		"token": h.setupTok, "email": "root@x.io", "password": "supersecret1", "display_name": strings.Repeat("\u00e9", 128),
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("setup with a 128-character name = %d %s, want 201", r.code, r.raw)
	}
}
