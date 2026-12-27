// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// openAIKeys make keys in every form OpenAI has issued, with the lengths the public secret
// scanners look for.
func openAIKeys(rng *rand.Rand) map[string]func() string {
	const (
		alnum  = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
		b64url = alnum + "-_"
	)
	key := func(prefix, alphabet string, n int) func() string {
		return func() string {
			half := func() string {
				out := make([]byte, n)
				for i := range out {
					out[i] = alphabet[rng.IntN(len(alphabet))]
				}
				return string(out)
			}
			return prefix + half() + "T3BlbkFJ" + half()
		}
	}
	return map[string]func() string{
		"user":                  key("sk-", alnum, 20),
		"first project form":    key("sk-proj-", alnum, 20),
		"project":               key("sk-proj-", b64url, 74),
		"short project":         key("sk-proj-", b64url, 58),
		"service account":       key("sk-svcacct-", b64url, 74),
		"short service account": key("sk-svcacct-", b64url, 58),
		"administrator":         key("sk-admin-", b64url, 74),
		"short administrator":   key("sk-admin-", b64url, 58),
	}
}

// A key is found with no label before it, and removed whole.
func TestOpenAIKeysAreFoundWithoutALabel(t *testing.T) {
	const samples = 300
	for kind := range openAIKeys(nil) {
		for _, format := range []string{
			"use %s for the staging run", "%s", "curl -H 'X-Key: %s'", `{"note":"the new one:\n%s"}`, "?k%%3D%s&n=1", "- %s,",
		} {
			issue := openAIKeys(rand.New(rand.NewPCG(3, 4)))[kind] // the same samples in any order
			for range samples {
				key := issue()
				text := fmt.Sprintf(format, key)
				if got := rulesFound(ClassifyWritten(text)); !slices.Contains(got, "openai-key 1") {
					t.Fatalf("%s key in %q: a decision found %v", kind, format, got)
				}
				clean, _ := RedactCredentials(text)
				if want := fmt.Sprintf(format, "[REDACTED:openai-key]"); clean != want {
					t.Fatalf("%s key in %q: redacted to %q, want %q", kind, format, clean, want)
				}
			}
		}
	}
	// A key without OpenAI's mark counts by its prefix and length.
	if got := rulesFound(Classify("sk-proj-" + strings.Repeat("aB3_", 12))); !slices.Contains(got, "openai-key 1") {
		t.Errorf("a long value after a known prefix: %v", got)
	}
}

func TestOrdinaryIdentifiersAreNoOpenAIKey(t *testing.T) {
	for _, text := range []string{
		"task-admin-dashboard-settings-page", "/risk-project-overview", "sk-admin-panel", "class=\"sk-proj-card sk-admin-card\"",
		"disk-proj-data-volume-01", "sk-svcacct-rotation", "sk-proj-…", "sk-proj-<your key>", "ask-administrators-before-you-delete",
		"sk-admin-dashboard-for-the-new-billing-and-usage-pages-2026", "sk-proj-website-redesign-landing-page-hero-section-v2",
	} {
		if got := rulesFound(Classify(text)); slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, "openai-key") }) {
			t.Errorf("%q: %v", text, got)
		}
	}
	// A longer word may end like a key. Redaction still hides it; a decision lets it pass.
	const id = "0193f3a2b4c57d8e9f0a1b2c3d4e5f60"
	for _, text := range []string{"task-" + id, "see disk-" + id + " and risk-" + id} {
		if got := rulesFound(Classify(text)); len(got) == 0 {
			t.Errorf("%q does not match the catalog's rule, so it proves nothing here", text)
		}
		if got := rulesFound(ClassifyWritten(text)); len(got) != 0 {
			t.Errorf("%q: a decision found %v", text, got)
		}
	}
	if got := rulesFound(ClassifyWritten("task-" + id + " used sk-" + id)); !slices.Equal(got, []string{"openai-key 1"}) {
		t.Errorf("the key beside the identifier: %v", got)
	}
}

func rulesFound(hits []Hit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, fmt.Sprintf("%s %d", h.Rule, h.Count))
	}
	return out
}
