// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestSecurityWorkspaceClassifierTable(t *testing.T) {
	t.Parallel()

	var classifier sessions.Classifier = securityWorkspaceClassifier{}

	cases := []struct {
		name      string
		text      string
		wantClass string
		wantRule  string
		wantCount int
	}{
		{
			name:      "empty text produces no hits",
			text:      "",
			wantCount: 0,
		},
		{
			name:      "benign prose produces no hits",
			text:      "Quarterly status update for the platform engineering team.",
			wantCount: 0,
		},
		{
			name:      "email address maps to pii.contact",
			text:      "Reach out to alice@example.com or bob@example.org for details.",
			wantClass: sensitivity.PIIContact,
			wantRule:  "email",
			wantCount: 2,
		},
		{
			name:      "ipv4 address maps to pii.network",
			text:      "Gateway peer observed at 203.0.113.42 during health check.",
			wantClass: sensitivity.PIINetwork,
			wantRule:  "ipv4",
			wantCount: 1,
		},
		{
			name:      "url with embedded credentials maps to secret.credential",
			text:      "dsn=https://demo:" + "Vq7Zt2Kp9Xw4" + "@example.com/app",
			wantClass: sensitivity.SecretCredential,
			wantRule:  "url-userinfo",
			wantCount: 1,
		},
		{
			name:      "source code that names secrets produces no hits",
			text:      "password = get_password_from_user()\napi_key = os.environ[\"API_KEY\"]\ndsn = \"postgres://app:${DB_PASS}@db/app\"\n",
			wantCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hits, err := classifier.Classify(tc.text)
			if err != nil {
				t.Fatalf("Classify: %v", err)
			}
			if tc.wantCount == 0 {
				if len(hits) != 0 {
					t.Fatalf("hits = %+v, want none", hits)
				}
				return
			}
			found := false
			for _, h := range hits {
				if h.Class == tc.wantClass && h.Rule == tc.wantRule {
					found = true
					if h.Count != tc.wantCount {
						t.Fatalf("hit %s/%s count = %d, want %d", h.Class, h.Rule, h.Count, tc.wantCount)
					}
					if h.Severity == "" {
						t.Fatalf("hit %s/%s has empty severity", h.Class, h.Rule)
					}
				}
			}
			if !found {
				t.Fatalf("expected hit (%s, %s) in %+v", tc.wantClass, tc.wantRule, hits)
			}
		})
	}
}
