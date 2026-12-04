// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The deployment settings document is rewritten whole by every product settings change.
// The identity providers' last sign-in claims (core/auth, the sso_claims section) live in
// it, so a change of anything else keeps them as they were.
func TestAProductSettingsChangeKeepsTheSignInClaims(t *testing.T) {
	stored := `{"version":"olivares.deployment.settings.v1","previews_hidden":true,"sso_claims":{"0193a8d2-0000-7000-8000-000000000001":{"at":"2026-11-16T09:00:00Z","outcome":"signed_in","email":"avery@corp.example","email_verified":true,"groups_read":true,"aal":2}}}`
	var doc productSettingsDoc
	if err := json.Unmarshal([]byte(stored), &doc); err != nil {
		t.Fatal(err)
	}
	doc.PreviewsHidden = false
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"sso_claims":{"0193a8d2-0000-7000-8000-000000000001":{"at":"2026-11-16T09:00:00Z","outcome":"signed_in","email":"avery@corp.example"`) {
		t.Fatalf("a product settings change did not keep the sign-in claims: %s", raw)
	}
}
