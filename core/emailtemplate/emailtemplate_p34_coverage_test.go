// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package emailtemplate

import (
	"strings"
	"testing"
	"time"
)

func TestLocalesAndPickLocaleP34(t *testing.T) {
	locales, err := Locales()
	if err != nil {
		t.Fatalf("Locales() error: %v", err)
	}
	if len(locales) == 0 {
		t.Fatal("Locales() returned empty slice")
	}

	// Mutating the returned slice must not affect subsequent calls.
	origFirst := locales[0]
	locales[0] = Locale("mutated")
	again, err := Locales()
	if err != nil {
		t.Fatalf("second Locales() error: %v", err)
	}
	if again[0] != origFirst {
		t.Fatalf("Locales() did not return a defensive copy: got %q, want %q", again[0], origFirst)
	}

	// Every shipped locale should round-trip through PickLocale with region/quality suffixes.
	for _, loc := range again {
		upperWithRegion := "  " + strings.ToUpper(string(loc)) + "-XX;q=0.8  "
		if got := PickLocale(upperWithRegion); got != loc {
			t.Errorf("PickLocale(%q) = %q, want %q", upperWithRegion, got, loc)
		}
		withUnderscore := string(loc) + "_REGION"
		if got := PickLocale(withUnderscore); got != loc {
			t.Errorf("PickLocale(%q) = %q, want %q", withUnderscore, got, loc)
		}
	}

	for _, fallbackTag := range []string{"", "   ", "zz", "zz-ZZ", "123"} {
		if got := PickLocale(fallbackTag); got != DefaultLocale {
			t.Errorf("PickLocale(%q) = %q, want %q", fallbackTag, got, DefaultLocale)
		}
	}
}

func TestSubstituteSinglePassAndEscapingP34(t *testing.T) {
	// Single-pass guarantee: a marker embedded in a substituted value must not be expanded.
	got, err := substitute("first={{FIRST}} second={{SECOND}}", map[string]string{
		"FIRST":  "{{SECOND}}",
		"SECOND": "secret",
	}, false)
	if err != nil {
		t.Fatalf("substitute() error: %v", err)
	}
	if want := "first={{SECOND}} second=secret"; got != want {
		t.Fatalf("substitute() = %q, want %q", got, want)
	}

	// HTML escaping applies only when escape is true.
	escaped, err := substitute(`<a href="{{URL}}">{{NAME}}</a>`, map[string]string{
		"URL":  "https://example.invalid/?a=1&b=2",
		"NAME": `<script>"x"</script>`,
	}, true)
	if err != nil {
		t.Fatalf("substitute(escape=true) error: %v", err)
	}
	if strings.Contains(escaped, "<script>") {
		t.Fatalf("expected HTML escaping, got %q", escaped)
	}
	if !strings.Contains(escaped, "&amp;b=2") || !strings.Contains(escaped, "&lt;script&gt;") {
		t.Fatalf("missing expected HTML entities in %q", escaped)
	}

	// Missing markers must return an error naming them.
	if _, err := substitute("hello {{MISSING_ONE}} {{MISSING_TWO}}", map[string]string{}, false); err == nil {
		t.Fatal("expected error for missing markers, got nil")
	} else if !strings.Contains(err.Error(), "MISSING_ONE") || !strings.Contains(err.Error(), "MISSING_TWO") {
		t.Fatalf("error %q did not name both missing markers", err.Error())
	}
}

func TestRequireHTTPURLP34(t *testing.T) {
	valid := []string{
		"https://console.example.invalid/accept?token=abc&x=1",
		"http://127.0.0.1:8080/session/1",
	}
	for _, raw := range valid {
		if err := requireHTTPURL("URL", raw); err != nil {
			t.Errorf("requireHTTPURL(%q) unexpected error: %v", raw, err)
		}
	}

	invalid := []string{
		"",
		"javascript:alert(1)",
		"ftp://files.example.invalid/a",
		"file:///etc/passwd",
		"https://",
		"http:///path-only",
		"://missing-scheme",
	}
	for _, raw := range invalid {
		if err := requireHTTPURL("URL", raw); err == nil {
			t.Errorf("requireHTTPURL(%q) expected error, got nil", raw)
		}
	}
}

func TestRenderInviteEdgeCasesP34(t *testing.T) {
	locTZ := time.FixedZone("UTC+2", 2*3600)
	expires := time.Date(2026, 7, 15, 14, 30, 0, 0, locTZ)
	wantUTC := expires.UTC().Format(ExpiryFormat)

	msg, err := RenderInvite(DefaultLocale, Invite{
		AcceptURL: "https://console.example.invalid/invite?t=1&n=2",
		ExpiresAt: expires,
	})
	if err != nil {
		t.Fatalf("RenderInvite(en) error: %v", err)
	}
	if msg.Subject == "" || msg.Text == "" || msg.HTML == "" {
		t.Fatalf("RenderInvite returned empty field(s): %+v", msg)
	}
	if !strings.Contains(msg.Text, "https://console.example.invalid/invite?t=1&n=2") {
		t.Errorf("plain text body missing unescaped AcceptURL")
	}
	if !strings.Contains(msg.HTML, "https://console.example.invalid/invite?t=1&amp;n=2") {
		t.Errorf("HTML body missing escaped AcceptURL")
	}
	if !strings.Contains(msg.Text, wantUTC) || !strings.Contains(msg.HTML, wantUTC) {
		t.Errorf("expected UTC expiry %q in both Text and HTML", wantUTC)
	}

	// Unrecognized locale falls back to DefaultLocale rather than failing.
	fallbackMsg, err := RenderInvite(Locale("xx-unknown"), Invite{
		AcceptURL: "https://console.example.invalid/invite?t=1&n=2",
		ExpiresAt: expires,
	})
	if err != nil {
		t.Fatalf("RenderInvite(unknown locale) error: %v", err)
	}
	if fallbackMsg != msg {
		t.Fatalf("unknown locale did not match DefaultLocale output")
	}

	// Zero ExpiresAt and bad URL are rejected.
	if _, err := RenderInvite(DefaultLocale, Invite{AcceptURL: "https://console.example.invalid/a"}); err == nil {
		t.Error("expected error for zero ExpiresAt")
	}
	if _, err := RenderInvite(DefaultLocale, Invite{AcceptURL: "javascript:void(0)", ExpiresAt: expires}); err == nil {
		t.Error("expected error for non-HTTP AcceptURL")
	}
}

func TestRenderSessionAllKindsAndErrorsP34(t *testing.T) {
	in := Session{
		Name: `Deploy <prod> & "verify"`,
		URL:  "https://console.example.invalid/sessions/s1?tab=log&v=2",
	}

	for _, kind := range []string{"approval", "finished", "failed", "asked"} {
		msg, err := RenderSession(DefaultLocale, kind, in)
		if err != nil {
			t.Fatalf("RenderSession(%q) error: %v", kind, err)
		}
		if msg.Subject == "" || msg.Text == "" || msg.HTML == "" {
			t.Fatalf("RenderSession(%q) returned empty field(s)", kind)
		}
		if !strings.Contains(msg.Text, in.Name) || !strings.Contains(msg.Text, in.URL) {
			t.Errorf("RenderSession(%q) Text missing raw session fields", kind)
		}
		if strings.Contains(msg.HTML, "<prod>") {
			t.Errorf("RenderSession(%q) HTML did not escape session name", kind)
		}
		if !strings.Contains(msg.HTML, "&lt;prod&gt;") || !strings.Contains(msg.HTML, "&amp;v=2") {
			t.Errorf("RenderSession(%q) HTML missing escaped values", kind)
		}

		// Unknown locale falls back to DefaultLocale.
		fb, err := RenderSession(Locale("unknown-tag"), kind, in)
		if err != nil {
			t.Fatalf("RenderSession(unknown, %q) error: %v", kind, err)
		}
		if fb != msg {
			t.Errorf("RenderSession(unknown, %q) did not match DefaultLocale", kind)
		}
	}

	if _, err := RenderSession(DefaultLocale, "unknown-kind", in); err == nil {
		t.Error("expected error for unknown session event kind")
	}
	if _, err := RenderSession(DefaultLocale, "finished", Session{Name: "   \t ", URL: in.URL}); err == nil {
		t.Error("expected error for blank session name")
	}
	if _, err := RenderSession(DefaultLocale, "finished", Session{Name: "ok", URL: "mailto:a@b.invalid"}); err == nil {
		t.Error("expected error for non-HTTP session URL")
	}
}
