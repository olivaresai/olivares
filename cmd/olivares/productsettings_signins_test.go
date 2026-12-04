// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"testing"
)

// The deployment settings document is rewritten whole by every product settings change.
// The identity providers' tested sign-ins (core/auth, the sso_sign_ins section) live in
// it, so a change of anything else keeps them: dropping them would stop require-SSO
// until somebody signed in again.
func TestAProductSettingsChangeKeepsTheTestedSignIns(t *testing.T) {
	stored := `{"version":"olivares.deployment.settings.v1","previews_hidden":true,"sso_sign_ins":{"0193a8d2-0000-7000-8000-000000000001":"fingerprint"}}`
	var doc productSettingsDoc
	if err := json.Unmarshal([]byte(stored), &doc); err != nil {
		t.Fatal(err)
	}
	doc.PreviewsHidden = false
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var kept struct {
		SignIns map[string]string `json:"sso_sign_ins"`
	}
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if kept.SignIns["0193a8d2-0000-7000-8000-000000000001"] != "fingerprint" {
		t.Fatalf("a product settings change dropped the tested sign-ins: %s", raw)
	}
}
