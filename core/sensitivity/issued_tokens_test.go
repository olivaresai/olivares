// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"slices"
	"strings"
	"testing"
)

// issuedTokens are made up, in the shapes that the engine and the services issue. None is written
// whole here, so that no scanner takes this file for a leak.
func issuedTokens() map[string]string {
	b32, hexa, alnum := strings.Repeat("K7QX", 20), strings.Repeat("9f3a", 20), strings.Repeat("aZ4k", 20)
	return map[string]string{
		"olvk" + "_" + b32[:26] + "_" + b32[:52]: "olivares-token",
		"olvs" + "_" + b32[:26] + "_" + b32[:52]: "olivares-token",
		"olvt" + "_" + b32[:26] + "_" + b32[:52]: "olivares-token",
		"olvi" + "_" + b32[:26] + "_" + b32[:52]: "olivares-token",
		"olvm" + "_" + b32[:26] + "_" + b32[:52]: "olivares-token",
		"olvsess" + "_" + hexa[:64]:              "olivares-token",
		"olvw" + "_" + hexa[:48]:                 "olivares-token",
		"glpat" + "-" + alnum[:20]:               "gitlab-token",
		"hf" + "_" + alnum[:34]:                  "hugging-face-token",
		"npm" + "_" + alnum[:36]:                 "npm-token",
	}
}

// A token that stands alone in a line is found and leaves with the rule that names it, by every
// way that text is redacted.
func TestIssuedTokensAreRedactedWhereTheyStandAlone(t *testing.T) {
	for token, rule := range issuedTokens() {
		line := "the call was refused for " + token + " at 10:04"
		if hits := Classify(line); len(hits) != 1 || hits[0].Rule != rule || hits[0].Class != SecretCredential {
			t.Errorf("%s: Classify = %+v", rule, hits)
		}
		redacted, _ := Redact(line)
		credentials, n := RedactCredentials(line)
		written, _ := RedactWrittenCredentials(line)
		excerpt, _ := RedactText(line)
		for way, got := range map[string]string{"Redact": redacted, "RedactCredentials": credentials, "RedactWrittenCredentials": written, "RedactText": excerpt} {
			if strings.Contains(got, token[8:]) || !strings.Contains(got, ":"+rule+"]") || !strings.HasSuffix(got, " at 10:04") {
				t.Errorf("%s: %s = %q", rule, way, got)
			}
		}
		if n != 1 || !ContainsSecretOrPII(line) {
			t.Errorf("%s: %d redactions, ContainsSecretOrPII %v", rule, n, ContainsSecretOrPII(line))
		}
	}
}

// The credential after Basic in an Authorization header goes and the header stays. It is redacted
// and never a finding: a finding can refuse a file, and documents show such headers.
func TestBasicCredentialsAreRedactedAndNoFinding(t *testing.T) {
	const credential = "bWFyeTpub3QtYS1yZWFsLW9uZQ=="
	for _, before := range []string{
		"Authorization: Basic ", "authorization: basic ", "Proxy-Authorization: Basic ", `"Authorization":"Basic `,
		"map[Authorization:[Basic ", "curl -H 'Authorization: Basic ", "auth=Basic ",
	} {
		line := before + credential
		redacted, hits := Redact(line)
		credentials, n := RedactCredentials(line)
		excerpt, _ := RedactText(line)
		for way, got := range map[string]string{"Redact": redacted, "RedactCredentials": credentials, "RedactText": excerpt} {
			if strings.Contains(got, credential[:8]) {
				t.Errorf("%s of %q = %q", way, before, got)
			}
		}
		if n == 0 || len(hits) == 0 || !ContainsSecretOrPII(line) {
			t.Errorf("%q: %d redactions, hits %+v, ContainsSecretOrPII %v", before, n, hits, ContainsSecretOrPII(line))
		}
		if strings.HasPrefix(before, "auth=") {
			continue // key=value finds this one
		}
		if hits := Classify(line); len(hits) != 0 || MatchesSecretOrPII(line) {
			t.Errorf("%q is a finding: %+v", before, hits)
		}
	}
}

// linesThatLookNear are lines of the engine and of its tools that hold no secret and look near one.
var linesThatLookNear = []string{
	"basic authentication is off for this listener",
	"Basic auth required",
	`WWW-Authenticate: Basic realm="registry"`,
	"authorization: the caller has basic access only",
	"authorization basic check passed for run 7f3a",
	"Authorization: Basic authentication is required",
	"Proxy-Authorization: Basic Authentication failed",
	"authorization=basic status=401",
	"unsupported scheme for Proxy-Authorization: Basic",
	"a token begins with olvk_ and a session with olvs_",
	"olvk_admin is not a token of this server",
	"role olvdr_owner_4f2a created, database olvdr_9c1b dropped",
	"cookie olv_sso expired; table olv_setup_owner_x is gone",
	"olvsess_ tokens of ended sessions were removed",
	"npm_config_registry is set, npm_package_name=console",
	"npm_lifecycle_event runs before npm_execpath",
	"downloading hf_hub_download into hf_cache",
	"model hf_transfer finished in 3.2s",
	"glpat- is the prefix of a GitLab token",
	"commit 9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a pushed to refs/heads/olivares/fix",
	"run 01J9ZK7QXA3M5N8P2R4T6V8W0Y ended: exit status 1",
	"sha256:9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a9f3a verified",
}

// The rules for tokens and for Basic leave an ordinary line as it is.
func TestOrdinaryLinesAreNotRedacted(t *testing.T) {
	for _, line := range linesThatLookNear {
		if got, n := RedactCredentials(line); got != line || n != 0 {
			t.Errorf("RedactCredentials(%q) = %q", line, got)
		}
		if got, hits := Redact(line); got != line || len(hits) != 0 {
			t.Errorf("Redact(%q) = %q, %+v", line, got, hits)
		}
		if got := Classify(line); len(got) != 0 {
			t.Errorf("Classify(%q) = %+v", line, got)
		}
	}
	if CatalogVersion != "s27-pii.v4" || !slices.ContainsFunc(SecretRules(), func(r Rule) bool { return r.Name == "olivares-token" }) {
		t.Errorf("catalog %s", CatalogVersion)
	}
}
