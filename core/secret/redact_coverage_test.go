// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secret_test

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/secret"
)

func TestIsCredentialNameCoverage(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		// Positive: every credential word across naming styles.
		{name: "key", want: true},
		{name: "apikey", want: true},
		{name: "APIKey", want: true},
		{name: "apiKey", want: true},
		{name: "api_key", want: true},
		{name: "--api-key", want: true},
		{name: "API_KEY", want: true},
		{name: "sig", want: true},
		{name: "signature", want: true},
		{name: "auth", want: true},
		{name: "authorization", want: true},
		{name: "bearer", want: true},
		{name: "pass", want: true},
		{name: "passwd", want: true},
		{name: "password", want: true},
		{name: "passphrase", want: true},
		{name: "pwd", want: true},
		{name: "credential", want: true},
		{name: "credentials", want: true},
		{name: "token", want: true},
		{name: "secret", want: true},
		{name: "oauth2Token", want: true},
		{name: "client.secret", want: true},
		{name: "smtp_auth_passwd", want: true},

		// Negative: handle-word suffixes suppress credential classification.
		{name: "--key-file", want: false},
		{name: "SIG_PATH", want: false},
		{name: "secret_dir", want: false},
		{name: "credentialRef", want: false},
		{name: "token_url", want: false},
		{name: "token_uri", want: false},
		{name: "auth_endpoint", want: false},
		{name: "secret_name", want: false},
		{name: "api_key_id", want: false},
		{name: "password_hint", want: false},
		{name: "credential_type", want: false},
		{name: "auth-mode", want: false},
		{name: "auth_method", want: false},
		{name: "bearer_scheme", want: false},
		{name: "token_count", want: false},
		{name: "token_limit", want: false},
		{name: "token_ttl", want: false},
		{name: "password_enabled", want: false},

		// Negative: empty, punctuation-only, or non-credential names.
		{name: "", want: false},
		{name: "---___...", want: false},
		{name: "host", want: false},
		{name: "timeout", want: false},
		{name: "username", want: false},
		{name: "max_retries", want: false},
	}

	for _, tc := range cases {
		if got := secret.IsCredentialName(tc.name); got != tc.want {
			t.Errorf("IsCredentialName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestContainsNamedCredentialCoverage(t *testing.T) {
	cases := []struct {
		label string
		value string
		want  bool
	}{
		{label: "url user and pass", value: "https://alice:examplepass@service.example.test/api", want: true},
		{label: "url user only", value: "https://alice@service.example.test/api", want: true},
		{label: "url multiple at signs", value: "https://alice@corp:examplepass@service.example.test/api", want: true},
		{label: "url redacted userinfo", value: "https://" + secret.Redacted + "@service.example.test/api", want: false},
		{label: "url empty userinfo", value: "https://@service.example.test/api", want: false},
		{label: "url without userinfo or query", value: "https://service.example.test/api", want: false},
		{label: "query key param", value: "https://service.example.test/api?key=sampleval", want: true},
		{label: "query non-credential param", value: "https://service.example.test/api?page=2&sort=asc", want: false},
		{label: "flag assignment", value: "--api-key=sampleval", want: true},
		{label: "env assignment", value: "API_KEY=sampleval", want: true},
		{label: "nested url query assignment", value: "--upstream=https://service.example.test/?sig=sampleval", want: true},
		{label: "semicolon delimited password", value: "host=db.example.test;password=sampleval;sslmode=require", want: true},
		{label: "empty credential value", value: "token=", want: false},
		{label: "redacted credential value", value: "token=" + secret.Redacted, want: false},
		{label: "handle suffix assignment", value: "key_file=/etc/example/key.pem", want: false},
		{label: "plain string", value: "ordinary-argument", want: false},
		{label: "empty string", value: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if got := secret.ContainsNamedCredential(tc.value); got != tc.want {
				t.Errorf("ContainsNamedCredential(%q) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestRedactValueCoverage(t *testing.T) {
	r := secret.Redacted
	cases := []struct {
		label string
		in    string
		want  string
	}{
		{
			label: "url userinfo and all query values",
			in:    "https://alice:examplepass@service.example.test/v1?page=2&token=sampletok",
			want:  "https://" + r + "@service.example.test/v1?page=" + r + "&token=" + r,
		},
		{
			label: "url empty query value preserved",
			in:    "https://service.example.test/v1?empty=&nonempty=abc",
			want:  "https://service.example.test/v1?empty=&nonempty=" + r,
		},
		{
			label: "url fragment non-credential untouched",
			in:    "https://service.example.test/v1?q=abc#section=intro",
			want:  "https://service.example.test/v1?q=" + r + "#section=intro",
		},
		{
			label: "url fragment credential still redacted",
			in:    "https://service.example.test/v1#access_token=sampletok",
			want:  "https://service.example.test/v1#access_token=" + r,
		},
		{
			label: "nested url in non-credential flag",
			in:    "--upstream=https://u:p@h.example.test/?a=1&key=2",
			want:  "--upstream=https://" + r + "@h.example.test/?a=" + r + "&key=" + r,
		},
		{
			label: "credential flag containing equals in value",
			in:    "--api-key=inner=value",
			want:  "--api-key=" + r,
		},
		{
			label: "multiple delimited key value pairs",
			in:    "host=db.example.test;password=pw,user=alice\ttoken=tok key_file=/etc/k",
			want:  "host=db.example.test;password=" + r + ",user=alice\ttoken=" + r + " key_file=/etc/k",
		},
		{
			label: "non-credential value unchanged",
			in:    "https://service.example.test/healthz",
			want:  "https://service.example.test/healthz",
		},
		{
			label: "empty string",
			in:    "",
			want:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			got := secret.RedactValue(tc.in)
			if got != tc.want {
				t.Errorf("RedactValue(%q) = %q, want %q", tc.in, got, tc.want)
			}
			// Redaction must be idempotent.
			if again := secret.RedactValue(got); again != got {
				t.Errorf("RedactValue is not idempotent: first=%q second=%q", got, again)
			}
		})
	}
}

func TestRedactArgsCoverage(t *testing.T) {
	if got := secret.RedactArgs(nil); got != nil {
		t.Fatalf("RedactArgs(nil) = %#v, want nil", got)
	}
	if got := secret.RedactArgs([]string{}); got == nil || len(got) != 0 {
		t.Fatalf("RedactArgs(empty) = %#v, want empty non-nil slice", got)
	}

	r := secret.Redacted
	cases := []struct {
		label string
		in    []string
		want  []string
	}{
		{
			label: "split credential flag and value",
			in:    []string{"serve", "--api-key", "sampleval", "--port", "8080"},
			want:  []string{"serve", "--api-key", r, "--port", "8080"},
		},
		{
			label: "short credential flag and value",
			in:    []string{"-token", "sampletok"},
			want:  []string{"-token", r},
		},
		{
			label: "credential flag followed by another flag",
			in:    []string{"--api-key", "--verbose"},
			want:  []string{"--api-key", "--verbose"},
		},
		{
			label: "handle flag preserves following path",
			in:    []string{"--key-file", "/etc/example/key.pem"},
			want:  []string{"--key-file", "/etc/example/key.pem"},
		},
		{
			label: "inline assignment and url args",
			in:    []string{"--password=samplepw", "https://u:p@h.example.test/?q=1"},
			want:  []string{"--password=" + r, "https://" + r + "@h.example.test/?q=" + r},
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			orig := slices.Clone(tc.in)
			got := secret.RedactArgs(tc.in)
			if !slices.Equal(got, tc.want) {
				t.Errorf("RedactArgs(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !slices.Equal(tc.in, orig) {
				t.Errorf("RedactArgs mutated caller slice: got %q, orig %q", tc.in, orig)
			}
		})
	}
}

func TestCredentialArgumentCoverage(t *testing.T) {
	r := secret.Redacted
	cases := []struct {
		label string
		args  []string
		want  int
	}{
		{label: "nil args", args: nil, want: -1},
		{label: "clean args", args: []string{"serve", "--port", "8080", "--key-file", "/etc/k"}, want: -1},
		{label: "split credential flag value", args: []string{"serve", "--token", "sampletok"}, want: 2},
		{label: "split credential flag already redacted", args: []string{"serve", "--token", r}, want: -1},
		{label: "split credential flag followed by flag", args: []string{"--token", "--debug"}, want: -1},
		{label: "inline assignment at zero", args: []string{"--api-key=sampleval", "other"}, want: 0},
		{label: "url userinfo at index one", args: []string{"fetch", "https://u:p@h.example.test/x"}, want: 1},
		{label: "url redacted userinfo ignored", args: []string{"fetch", "https://" + r + "@h.example.test/x"}, want: -1},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if got := secret.CredentialArgument(tc.args); got != tc.want {
				t.Errorf("CredentialArgument(%q) = %d, want %d", tc.args, got, tc.want)
			}
		})
	}
}

func TestKeepRedactedCoverage(t *testing.T) {
	r := secret.Redacted
	cases := []struct {
		label          string
		incoming       string
		stored         string
		storedRedacted string
		wantVal        string
		wantOK         bool
	}{
		{
			label:          "plain client update replaces stored",
			incoming:       "https://new.example.test/api",
			stored:         "https://u:p@old.example.test/api",
			storedRedacted: "https://" + r + "@old.example.test/api",
			wantVal:        "https://new.example.test/api",
			wantOK:         true,
		},
		{
			label:          "empty incoming clears stored",
			incoming:       "",
			stored:         "sample-secret",
			storedRedacted: r,
			wantVal:        "",
			wantOK:         true,
		},
		{
			label:          "exact redacted round-trip preserves stored",
			incoming:       "https://" + r + "@old.example.test/api",
			stored:         "https://u:p@old.example.test/api",
			storedRedacted: "https://" + r + "@old.example.test/api",
			wantVal:        "https://u:p@old.example.test/api",
			wantOK:         true,
		},
		{
			label:          "marker with empty storedRedacted rejected",
			incoming:       r,
			stored:         "sample-secret",
			storedRedacted: "",
			wantVal:        "",
			wantOK:         false,
		},
		{
			label:          "marker mismatching storedRedacted rejected",
			incoming:       "prefix-" + r,
			stored:         "sample-secret",
			storedRedacted: r,
			wantVal:        "",
			wantOK:         false,
		},
		{
			label:          "marker when nothing stored rejected",
			incoming:       r,
			stored:         "",
			storedRedacted: "",
			wantVal:        "",
			wantOK:         false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			gotVal, gotOK := secret.KeepRedacted(tc.incoming, tc.stored, tc.storedRedacted)
			if gotVal != tc.wantVal || gotOK != tc.wantOK {
				t.Errorf("KeepRedacted(%q, %q, %q) = (%q, %v), want (%q, %v)",
					tc.incoming, tc.stored, tc.storedRedacted, gotVal, gotOK, tc.wantVal, tc.wantOK)
			}
		})
	}
}
