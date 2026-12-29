// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import "strings"

// RedactCredentials is the CREDENTIAL-ONLY entry point, built for the console log
// viewer (wired at cmd/olivares/boot.go into api.WithLogRedactor). It applies
// the catalog's credential rules — the vendor-prefixed secret shapes, URL
// authority userinfo, and the key=value rule — and deliberately NOT the PII shapes.
//
// The exclusion is a decision, not an oversight, and it is the property the
// encargo cared about most: an operator must not lose the diagnosis. The PII
// shapes include ipv4, mac-address and email, and in a log those ARE the
// diagnosis — "dial tcp 10.9.8.7:5432: connection refused" says nothing once the
// address is a marker, and "LDAP: user alice@corp.local not found" says nothing
// once the user is. A log line is read by an authenticated system:admin inside
// the trust boundary; the trade is worth making there and NOT worth making on a
// surface that leaves the machine, which is why the support bundle keeps
// RedactText and its full catalog.
//
// A credential is different in kind: its exposure is an incident on its own, no
// matter who read it, and nothing about "10.9.8.7" is recovered by also printing
// the password that failed against it.
func RedactCredentials(s string) (string, int) {
	return redactCredentials(s, redactCredentialsOnce)
}

// RedactWrittenCredentials is RedactCredentials for text that is kept to be used, such as the
// code of a skill: it removes what ClassifyWritten counts and nothing else. The wide rules would
// rewrite password = readPassword() and break the code.
func RedactWrittenCredentials(s string) (string, int) {
	return redactCredentials(s, redactWrittenOnce)
}

// redactCredentials repeats a pass until nothing changes.
func redactCredentials(s string, once func(s string, counts map[string]int) string) (string, int) {
	if s == "" {
		return "", 0
	}
	counts := map[string]int{}
	out := s
	for i := 0; i < redactMaxPasses; i++ {
		next := once(out, counts)
		if next == out {
			break
		}
		out = next
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	return out, total
}

// redactCredentialsOnce is one ordered pass of the credential rules. The order is
// the same one redactOnce documents and for the same reasons: shapes before the
// broad rules, so a PEM block is gone whole before anything can chew its BEGIN
// line; url-userinfo before key=value, so a DSN whose username is a sensitive
// word is not mangled across the '@'.
func redactCredentialsOnce(s string, counts map[string]int) string {
	every := func(_, _, _ string) bool { return true }
	out := s
	for _, sh := range secretShapes {
		if n := len(sh.re.FindAllString(out, -1)); n > 0 {
			counts[sh.rule] += n
			out = sh.re.ReplaceAllString(out, redactionMarker(sh.rule))
		}
	}
	out = redactWide(out, ruleURLUserinfo, "@", counts, every)
	out = redactBasicAuth(out, counts)
	return redactWide(out, ruleKeyValue, "", counts, every)
}

const ruleBasicAuth = "basic-auth"

// redactBasicAuth removes the credentials that follow Basic in an Authorization header. Before
// key=value, which would take the word Basic for the secret and leave the credential.
func redactBasicAuth(s string, counts map[string]int) string {
	if n := len(basicAuthRe.FindAllStringIndex(s, -1)); n > 0 {
		counts[ruleBasicAuth] += n
	}
	return basicAuthRe.ReplaceAllString(s, "${1}"+redactionMarker(ruleBasicAuth))
}

// redactWrittenOnce is redactCredentialsOnce with the judgment of ClassifyWritten.
func redactWrittenOnce(s string, counts map[string]int) string {
	out := s
	for _, sh := range secretShapes {
		re, marker := sh.re, redactionMarker(sh.rule)
		switch sh.rule {
		case ruleBearer:
			continue
		case ruleOpenAIKey:
			re, marker = openAIKeyAloneRe, "${1}"+marker
		}
		if n := len(re.FindAllStringIndex(out, -1)); n > 0 {
			counts[sh.rule] += n
			out = re.ReplaceAllString(out, marker)
		}
	}
	given := func(rule, before, value string) bool { return givesCredential(rule, before, value, false) }
	out = redactWide(out, ruleBearer, "", counts, given)
	out = redactWide(out, ruleURLUserinfo, "@", counts, given)
	return redactValues(out, counts)
}

// redactValues removes the secrets that s gives after a sensitive key.
func redactValues(s string, counts map[string]int) string {
	var out strings.Builder
	kept := 0
	for from, to := range writtenValues(s, false) {
		out.WriteString(s[kept:from])
		out.WriteString(redactionMarker(ruleKeyValue))
		counts[ruleKeyValue]++
		kept = to
	}
	out.WriteString(s[kept:])
	return out.String()
}

// redactWide removes the credentials a wide rule finds, those is accepts, and keeps what
// introduces them. after is what the rule's match ends with beyond the credential.
func redactWide(s, rule, after string, counts map[string]int, is func(rule, before, value string) bool) string {
	re := wideRules[rule]
	return re.ReplaceAllStringFunc(s, func(m string) string {
		sub := re.FindStringSubmatch(m)
		if len(sub) != 3 || cleanMarkerRe.MatchString(sub[2]) || !is(rule, sub[1], sub[2]) {
			return m
		}
		counts[rule]++
		return sub[1] + redactionMarker(rule) + after
	})
}

// RedactText is the single reusable text-redaction entry point. It applies the canonical secret and PII catalog and returns the
// redacted text plus the number of redaction markers it emitted.
func RedactText(s string) (string, int) {
	out := ScrubExcerpt(s)
	return out, strings.Count(out, "[redacted")
}

// ContainsSecretOrPII reports whether s matches the canonical secret or PII
// catalog without returning any matched value.
func ContainsSecretOrPII(s string) bool {
	// Redaction markers still match the broad key=value recognizer (for example,
	// token=[redacted]) but carry no secret. Report exactly those catalog matches
	// that the canonical redactor would change: for every input, a change made by
	// RedactText implies this function returns true. The support-bundle writer uses
	// that fixed-point guarantee as its fail-closed final guard.
	candidate := strings.ReplaceAll(s, "[REDACTED]", "[redacted]")
	if !MatchesSecretOrPII(candidate) && !basicAuthRe.MatchString(candidate) {
		return false
	}
	return ScrubExcerpt(candidate) != candidate
}
