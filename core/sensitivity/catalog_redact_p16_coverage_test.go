// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"strings"
	"testing"

	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

func p16SynthToken(prefix string, ch string, n int) string {
	return prefix + strings.Repeat(ch, n)
}

func TestCatalogRulesAndClassHelpersP16(t *testing.T) {
	t.Parallel()

	if CatalogVersion == "" {
		t.Fatalf("CatalogVersion must be non-empty")
	}
	secRules := SecretRules()
	if len(secRules) != len(secretShapes) || len(secRules) == 0 {
		t.Fatalf("SecretRules() len = %d, want %d", len(secRules), len(secretShapes))
	}
	for _, r := range secRules {
		if r.Name == "" || r.Pattern == nil || r.OWASP == "" {
			t.Fatalf("incomplete SecretRule: %+v", r)
		}
	}

	piiRules := PIIShapes()
	if len(piiRules) != len(piiShapes) || len(piiRules) == 0 {
		t.Fatalf("PIIShapes() len = %d, want %d", len(piiRules), len(piiShapes))
	}
	allPII := PIIRules()
	if len(allPII) != len(piiShapes)+1 || allPII[len(allPII)-1] != "credit-card" {
		t.Fatalf("PIIRules() = %v", allPII)
	}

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
		{rule: "aws-access-key", want: SecretCredential},
	}
	for _, tc := range classCases {
		if got := classFor(tc.rule); got != tc.want {
			t.Fatalf("classFor(%q) = %q, want %q", tc.rule, got, tc.want)
		}
	}

	if severityForRule("private-key") != sdkmodel.SeverityCritical {
		t.Fatalf("private-key severity = %v, want Critical", severityForRule("private-key"))
	}
	if severityForRule("url-userinfo") != sdkmodel.SeverityHigh || severityForRule("credit-card") != sdkmodel.SeverityHigh {
		t.Fatalf("expected High severity for url-userinfo and credit-card")
	}
	if severityForRule("unknown-rule") != sdkmodel.SeverityMedium {
		t.Fatalf("unknown rule severity = %v, want Medium", severityForRule("unknown-rule"))
	}
}

func TestLuhnValidAndTrailingSeparatorsP16(t *testing.T) {
	t.Parallel()

	// Build Luhn-valid and Luhn-invalid 16-digit numbers dynamically.
	validCard := "4111" + "-" + "1111" + "-" + "1111" + "-" + "1111"
	invalidCard := "4111" + "-" + "1111" + "-" + "1111" + "-" + "1112"
	if !LuhnValid(validCard) {
		t.Fatalf("LuhnValid(%q) = false, want true", validCard)
	}
	if LuhnValid(invalidCard) {
		t.Fatalf("LuhnValid(%q) = true, want false", invalidCard)
	}
	if LuhnValid("123456789012") {
		t.Fatalf("12-digit run should fail LuhnValid minimum length")
	}
	if LuhnValid(strings.Repeat("0", 20)) {
		t.Fatalf("20-digit run should fail LuhnValid maximum length")
	}

	if got := trailingSeparators("4111-1111 - "); got != " - " {
		t.Fatalf("trailingSeparators = %q, want %q", got, " - ")
	}
	if got := trailingSeparators("4111"); got != "" {
		t.Fatalf("trailingSeparators(no sep) = %q, want empty", got)
	}
}

func TestClassifyAndRedactP16(t *testing.T) {
	t.Parallel()

	if hits := Classify(""); hits != nil {
		t.Fatalf("Classify(\"\") = %+v, want nil", hits)
	}
	if out, hits := Redact(""); out != "" || hits != nil {
		t.Fatalf("Redact(\"\") = (%q, %+v), want empty/nil", out, hits)
	}

	dsn := "postgres://" + "dbuser" + ":" + "s3cr3tpass" + "@10.9.8.7:5432/app"
	gh := p16SynthToken("ghp"+"_", "A", 36)
	text := "connect=" + dsn + " tok=" + gh + " contact=alice@example.org ssn=123-45-6789"

	hits := Classify(text)
	if len(hits) < 4 {
		t.Fatalf("Classify returned too few hits: %+v", hits)
	}
	// Verify deterministic sorted order by (Class, Rule).
	for i := 1; i < len(hits); i++ {
		if hits[i-1].Class > hits[i].Class || (hits[i-1].Class == hits[i].Class && hits[i-1].Rule > hits[i].Rule) {
			t.Fatalf("Classify hits not sorted: %+v", hits)
		}
	}

	redacted, rHits := Redact(text)
	if strings.Contains(redacted, "s3cr3tpass") || strings.Contains(redacted, gh) || strings.Contains(redacted, "alice@example.org") || strings.Contains(redacted, "123-45-6789") {
		t.Fatalf("Redact leaked sensitive content: %q", redacted)
	}
	if !strings.Contains(redacted, redactionMarker("url-userinfo")) || !strings.Contains(redacted, redactionMarker("github-token")) {
		t.Fatalf("Redact missing expected markers: %q", redacted)
	}
	if len(rHits) == 0 {
		t.Fatalf("Redact returned no hits")
	}

	// Idempotence: redacting already-redacted output makes no further changes.
	again, _ := Redact(redacted)
	if again != redacted {
		t.Fatalf("Redact is not idempotent:\nfirst:  %q\nsecond: %q", redacted, again)
	}
}

func TestRedactCredentialsPreservesOperationalPIIP16(t *testing.T) {
	t.Parallel()

	if out, n := RedactCredentials(""); out != "" || n != 0 {
		t.Fatalf("RedactCredentials(\"\") = (%q, %d), want (\"\", 0)", out, n)
	}

	dsn := "postgres://" + "svc" + ":" + "pw9999" + "@10.9.8.7:5432/db"
	line := "dial " + dsn + " user=alice@corp.local api_key=" + "mysecret" + "value123"
	out, count := RedactCredentials(line)
	if count < 2 {
		t.Fatalf("RedactCredentials count = %d, want >= 2 (out=%q)", count, out)
	}
	if strings.Contains(out, "pw9999") || strings.Contains(out, "mysecretvalue123") {
		t.Fatalf("RedactCredentials leaked credential: %q", out)
	}
	// Operational diagnosis (IP and email) must survive RedactCredentials.
	if !strings.Contains(out, "10.9.8.7") || !strings.Contains(out, "alice@corp.local") {
		t.Fatalf("RedactCredentials removed operational IP/email: %q", out)
	}
}

func TestScrubExcerptRedactTextAndContainsP16(t *testing.T) {
	t.Parallel()

	clean := "plain diagnostic message with no sensitive fields"
	if MatchesSecretOrPII(clean) || ContainsSecretOrPII(clean) {
		t.Fatalf("clean string falsely matched")
	}
	if out, n := RedactText(clean); out != clean || n != 0 {
		t.Fatalf("RedactText(clean) = (%q, %d)", out, n)
	}

	// Already-redacted marker should not trigger ContainsSecretOrPII.
	if ContainsSecretOrPII("token=[REDACTED]") {
		t.Fatalf("ContainsSecretOrPII should ignore [REDACTED] marker")
	}

	// Secret + PII input triggers MatchesSecretOrPII, ContainsSecretOrPII, and RedactText.
	aws := p16SynthToken("AK"+"IA", "B", 16)
	sample := "key=" + aws + " mail=bob@example.com"
	if !MatchesSecretOrPII(sample) || !ContainsSecretOrPII(sample) {
		t.Fatalf("expected secret+PII sample to match")
	}
	scrubbed, count := RedactText(sample)
	if count < 2 || strings.Contains(scrubbed, aws) || strings.Contains(scrubbed, "bob@example.com") {
		t.Fatalf("RedactText failed: out=%q count=%d", scrubbed, count)
	}
	if ContainsSecretOrPII(scrubbed) {
		t.Fatalf("ContainsSecretOrPII should return false on scrubbed output: %q", scrubbed)
	}

	// ReplacePII preserves trailing separator after a Luhn-valid card.
	card := "4111" + "1111" + "1111" + "1111"
	replaced := ReplacePII("card "+card+" end", func(rule, _ string) string {
		return "<" + rule + ">"
	})
	if replaced != "card <credit-card> end" {
		t.Fatalf("ReplacePII = %q, want %q", replaced, "card <credit-card> end")
	}
}
