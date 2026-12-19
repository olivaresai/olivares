// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package emailtemplate

import (
	"strings"
	"testing"
	"time"
)

func TestLocalesReturnsDefensiveCopy(t *testing.T) {
	t.Parallel()

	first, err := Locales()
	if err != nil {
		t.Fatalf("Locales: %v", err)
	}
	if len(first) == 0 {
		t.Fatal("Locales returned empty slice")
	}
	orig := first[0]
	first[0] = "mutated"

	second, err := Locales()
	if err != nil {
		t.Fatalf("second Locales: %v", err)
	}
	if second[0] != orig {
		t.Fatalf("Locales()[0] = %q after caller mutated prior slice, want %q", second[0], orig)
	}
}

func TestPickLocaleDelimitersAndWhitespace(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   string
		want Locale
	}{
		{"  en  ", "en"},
		{"\tDE-AT\n", "de"},
		{"fr,en;q=0.8", "fr"},
		{"es_MX", "es"},
		{"zh\tHans", "zh"},
		{"ja ", "ja"},
		{"   ", DefaultLocale},
		{"-en", DefaultLocale},
		{"xx-YY", DefaultLocale},
	}
	for _, tc := range cases {
		if got := PickLocale(tc.in); got != tc.want {
			t.Errorf("PickLocale(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRequireHTTPURLValidation(t *testing.T) {
	t.Parallel()

	valid := []string{
		"https://console.example.invalid/accept?token=1&b=2#top",
		"http://localhost:8080/invite",
		"http://console.example.invalid",
	}
	for _, raw := range valid {
		if err := requireHTTPURL("URL", raw); err != nil {
			t.Errorf("requireHTTPURL(%q) = %v, want nil", raw, err)
		}
	}

	invalid := []struct {
		name    string
		raw     string
		wantSub string
	}{
		{"empty", "", "non-HTTP scheme"},
		{"ftp_scheme", "ftp://console.example.invalid/file", "non-HTTP scheme"},
		{"file_scheme", "file:///etc/hosts", "non-HTTP scheme"},
		{"data_scheme", "data:text/html,hello", "non-HTTP scheme"},
		{"http_no_host", "http:///only/path", "no host"},
		{"https_no_host", "https://", "no host"},
		{"control_char", "https://console.example.invalid/\x7f", "not a URL"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := requireHTTPURL("AcceptURL", tc.raw)
			if err == nil {
				t.Fatalf("requireHTTPURL(%q) = nil, want error", tc.raw)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("requireHTTPURL(%q) = %q, want substring %q", tc.raw, err.Error(), tc.wantSub)
			}
		})
	}
}

func TestSubstituteBehaviorAndEscaping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		body    string
		values  map[string]string
		escape  bool
		want    string
		wantErr string
	}{
		{
			name:   "empty_body",
			body:   "",
			values: map[string]string{},
			want:   "",
		},
		{
			name:   "no_markers_and_lowercase_ignored",
			body:   "plain {{lower}} {{123}} text",
			values: map[string]string{},
			want:   "plain {{lower}} {{123}} text",
		},
		{
			name:   "html_escapes_special_chars",
			body:   `<a href="{{URL}}">{{LABEL}}</a>`,
			values: map[string]string{"URL": "https://a.example.invalid?x=1&y=2", "LABEL": `<script>"hi"</script>`},
			escape: true,
			want:   `<a href="https://a.example.invalid?x=1&amp;y=2">&lt;script&gt;&#34;hi&#34;&lt;/script&gt;</a>`,
		},
		{
			name:   "text_leaves_special_chars_unescaped",
			body:   "{{LABEL}}: {{URL}}",
			values: map[string]string{"URL": "https://a.example.invalid?x=1&y=2", "LABEL": "A & <B>"},
			escape: false,
			want:   "A & <B>: https://a.example.invalid?x=1&y=2",
		},
		{
			name:    "multiple_missing_markers_reported",
			body:    "{{FIRST}} and {{SECOND}}",
			values:  map[string]string{},
			wantErr: "FIRST, SECOND",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := substitute(tc.body, tc.values, tc.escape)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("substitute() err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("substitute() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("substitute() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderInviteNormalizesTimezoneAndAcceptsHTTP(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("UTC+2", 2*60*60)
	// 12:30 UTC+2 is 10:30 UTC.
	exp := time.Date(2026, 8, 13, 12, 30, 0, 0, loc)
	msg, err := RenderInvite(DefaultLocale, Invite{
		AcceptURL: "http://console.example.invalid/invite?token=xyz",
		ExpiresAt: exp,
	})
	if err != nil {
		t.Fatalf("RenderInvite: %v", err)
	}
	const wantUTC = "2026-08-13 10:30 UTC"
	if !strings.Contains(msg.Text, wantUTC) {
		t.Errorf("Text does not contain UTC expiry %q", wantUTC)
	}
	if !strings.Contains(msg.HTML, wantUTC) {
		t.Errorf("HTML does not contain UTC expiry %q", wantUTC)
	}
}

func TestRenderSessionFallbackAndSinglePassProtection(t *testing.T) {
	t.Parallel()

	// Direct unknown locale (without PickLocale) must fall back to English.
	en, err := RenderSession(DefaultLocale, "finished", Session{
		Name: "Nightly check",
		URL:  "http://console.example.invalid/sessions/1",
	})
	if err != nil {
		t.Fatalf("RenderSession(en): %v", err)
	}
	fallback, err := RenderSession(Locale("unknown-locale"), "finished", Session{
		Name: "Nightly check",
		URL:  "http://console.example.invalid/sessions/1",
	})
	if err != nil {
		t.Fatalf("RenderSession(unknown): %v", err)
	}
	if fallback != en {
		t.Errorf("unknown locale did not fall back to DefaultLocale")
	}

	// Marker-like text inside Name must not be re-expanded into SESSION_URL.
	in := Session{
		Name: "Check {{SESSION_URL}} literally",
		URL:  "https://console.example.invalid/sessions/42",
	}
	msg, err := RenderSession(DefaultLocale, "approval", in)
	if err != nil {
		t.Fatalf("RenderSession: %v", err)
	}
	if !strings.Contains(msg.Text, "Check {{SESSION_URL}} literally") {
		t.Errorf("Text re-scanned marker inside Session.Name: %q", msg.Text)
	}

	// Blank whitespace-only name and empty kind are rejected.
	if _, err := RenderSession(DefaultLocale, "", in); err == nil {
		t.Error("RenderSession accepted empty kind")
	}
	if _, err := RenderSession(DefaultLocale, "approval", Session{Name: "\t\n ", URL: in.URL}); err == nil {
		t.Error("RenderSession accepted whitespace-only Name")
	}
}
