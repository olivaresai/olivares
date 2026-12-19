// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"slices"
	"strings"
	"testing"

	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

func TestClassForAndSeverityForRule(t *testing.T) {
	classCases := []struct {
		rule string
		want string
	}{
		{rule: "iban", want: PIIFinancial},
		{rule: "crypto-wallet", want: PIIFinancial},
		{rule: "credit-card", want: PIIFinancial},
		{rule: "us-ssn", want: PIIGovernmentID},
		{rule: "es-nif", want: PIIGovernmentID},
		{rule: "es-nie", want: PIIGovernmentID},
		{rule: "email", want: PIIContact},
		{rule: "ipv4", want: PIINetwork},
		{rule: "mac-address", want: PIINetwork},
		{rule: "key-value-secret", want: SecretCredential},
		{rule: "url-userinfo", want: SecretCredential},
		{rule: "unknown-rule", want: SecretCredential},
	}
	for _, tc := range classCases {
		t.Run("class/"+tc.rule, func(t *testing.T) {
			if got := classFor(tc.rule); got != tc.want {
				t.Fatalf("classFor(%q) = %q, want %q", tc.rule, got, tc.want)
			}
		})
	}

	sevCases := []struct {
		rule string
		want sdkmodel.Severity
	}{
		{rule: "key-value-secret", want: sdkmodel.SeverityHigh},
		{rule: "url-userinfo", want: sdkmodel.SeverityHigh},
		{rule: "credit-card", want: sdkmodel.SeverityHigh},
		{rule: "email", want: sdkmodel.SeverityMedium},
		{rule: "unregistered-rule", want: sdkmodel.SeverityMedium},
	}
	for _, tc := range sevCases {
		t.Run("severity/"+tc.rule, func(t *testing.T) {
			if got := severityForRule(tc.rule); got != tc.want {
				t.Fatalf("severityForRule(%q) = %q, want %q", tc.rule, got, tc.want)
			}
		})
	}
}

func TestClassifyAndRedactEmptyAndBenign(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{name: "empty", in: ""},
		{name: "plain prose", in: "The service started normally and processed 42 requests."},
		{name: "non-luhn 16-digit identifier", in: "order_id=1234567890123456"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if hits := Classify(tc.in); len(hits) != 0 {
				t.Fatalf("Classify(%q) = %+v, want empty", tc.in, hits)
			}
			out, hits := Redact(tc.in)
			if out != tc.in || len(hits) != 0 {
				t.Fatalf("Redact(%q) = (%q, %+v), want unchanged with no hits", tc.in, out, hits)
			}
		})
	}
}

func TestPIIRulesAndTrailingSeparators(t *testing.T) {
	rules := PIIRules()
	if len(rules) == 0 {
		t.Fatal("PIIRules() returned empty slice")
	}
	if rules[len(rules)-1] != "credit-card" {
		t.Fatalf("last PII rule = %q, want credit-card", rules[len(rules)-1])
	}
	for _, mustHave := range []string{"email", "ipv4", "iban"} {
		if !slices.Contains(rules, mustHave) {
			t.Errorf("PIIRules() missing %q: %v", mustHave, rules)
		}
	}

	sepCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"1234", ""},
		{"1234 ", " "},
		{"1234--", "--"},
		{"1234 - ", " - "},
		{"   ", "   "},
	}
	for _, tc := range sepCases {
		if got := trailingSeparators(tc.in); got != tc.want {
			t.Errorf("trailingSeparators(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRedactCredentialsPreservesPII(t *testing.T) {
	if out, n := RedactCredentials(""); out != "" || n != 0 {
		t.Fatalf("RedactCredentials empty = (%q, %d), want (\"\", 0)", out, n)
	}

	cases := []struct {
		name        string
		in          string
		wantContain []string
		wantAbsent  []string
		wantMinHits int
	}{
		{
			name:        "preserves ipv4 and email without credentials",
			in:          "dial tcp 198.51.100.42:5432 failed for alice@example.test",
			wantContain: []string{"198.51.100.42", "alice@example.test"},
			wantMinHits: 0,
		},
		{
			name:        "redacts url userinfo while preserving host",
			in:          "connect postgres://dbuser:secretval@198.51.100.42:5432/app",
			wantContain: []string{"postgres://[REDACTED:url-userinfo]@198.51.100.42:5432/app"},
			wantAbsent:  []string{"secretval"},
			wantMinHits: 1,
		},
		{
			name:        "redacts key-value secret and keeps key name",
			in:          "auth failed api_token=" + "synthetic_" + "test_value_1234 for user alice@example.test",
			wantContain: []string{"api_token=[REDACTED:key-value-secret]", "alice@example.test"},
			wantAbsent:  []string{"synthetic_test_value_1234"},
			wantMinHits: 1,
		},
		{
			name:        "already redacted marker is untouched",
			in:          "api_token=[REDACTED:key-value-secret] postgres://[REDACTED:url-userinfo]@localhost/db",
			wantContain: []string{"api_token=[REDACTED:key-value-secret]", "postgres://[REDACTED:url-userinfo]@localhost/db"},
			wantMinHits: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, n := RedactCredentials(tc.in)
			if tc.wantMinHits == 0 && n != 0 {
				t.Fatalf("RedactCredentials count = %d, want 0 (out=%q)", n, out)
			}
			if tc.wantMinHits > 0 && n < tc.wantMinHits {
				t.Fatalf("RedactCredentials count = %d, want >= %d (out=%q)", n, tc.wantMinHits, out)
			}
			for _, sub := range tc.wantContain {
				if !strings.Contains(out, sub) {
					t.Errorf("out = %q, want substring %q", out, sub)
				}
			}
			for _, sub := range tc.wantAbsent {
				if strings.Contains(out, sub) {
					t.Errorf("out = %q, must not contain %q", out, sub)
				}
			}
			again, n2 := RedactCredentials(out)
			if again != out || n2 != 0 {
				t.Errorf("RedactCredentials not idempotent: second pass = (%q, %d)", again, n2)
			}
		})
	}
}

func TestRedactTextAndContainsSecretOrPII(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		wantContains bool
		wantCountMin int
	}{
		{name: "empty", in: "", wantContains: false, wantCountMin: 0},
		{name: "benign text", in: "hello world", wantContains: false, wantCountMin: 0},
		{name: "uppercase marker normalized to safe", in: "token=[REDACTED]", wantContains: false, wantCountMin: 0},
		{name: "lowercase marker safe", in: "token=[redacted]", wantContains: false, wantCountMin: 0},
		{name: "email detected", in: "contact alice@example.test", wantContains: true, wantCountMin: 1},
		{name: "ipv4 detected", in: "peer 198.51.100.7 connected", wantContains: true, wantCountMin: 1},
		{name: "url userinfo detected", in: "https://svc:syntheticpass@localhost/api", wantContains: true, wantCountMin: 1},
		{name: "key-value secret detected", in: "password=" + "synthetic_" + "secret_9876", wantContains: true, wantCountMin: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContainsSecretOrPII(tc.in); got != tc.wantContains {
				t.Fatalf("ContainsSecretOrPII(%q) = %v, want %v", tc.in, got, tc.wantContains)
			}
			out, count := RedactText(tc.in)
			if tc.wantCountMin > 0 && count < tc.wantCountMin {
				t.Fatalf("RedactText(%q) count = %d, want >= %d (out=%q)", tc.in, count, tc.wantCountMin, out)
			}
			if ScrubExcerpt(out) != out {
				t.Fatalf("ScrubExcerpt not idempotent on %q", out)
			}
		})
	}
}
