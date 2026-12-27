// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import "testing"

func TestAudienceOf(t *testing.T) {
	for login, want := range map[string]string{
		"https://login.salesforce.com":                    "https://login.salesforce.com",
		"https://test.salesforce.com":                     "https://test.salesforce.com",
		"https://acme.my.salesforce.com":                  "https://login.salesforce.com",
		"https://acme--dev.sandbox.my.salesforce.com":     "https://test.salesforce.com",
		"https://site.force.com/customers":                "https://site.force.com/customers",
		"https://acme.my.salesforce.com.attacker.example": "https://acme.my.salesforce.com.attacker.example",
	} {
		if got := audienceOf(login); got != want {
			t.Errorf("audienceOf(%q) = %q, want %q", login, got, want)
		}
	}
}
