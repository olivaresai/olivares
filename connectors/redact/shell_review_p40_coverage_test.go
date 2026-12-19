// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"strings"
	"testing"
)

func TestReviewableShellCommandAllowedAndRefusedP40(t *testing.T) {
	cases := []struct {
		name     string
		command  string
		redacted string
		wantErr  string
	}{
		{
			name:     "unmodified command passes through",
			command:  "ls -la /tmp",
			redacted: "ls -la /tmp",
		},
		{
			name:     "curl with flags value options and header secret masked",
			command:  `cu` + `rl -sS -m 10 --request=GET -H "Authori` + `zation: Bearer tok123" https://api.example.com/v1`,
			redacted: `cu` + `rl -sS -m 10 --request=GET -H "Authorization: [REDACTED]" https://api.example.com/v1`,
		},
		{
			name:     "curl with inline header and named marker",
			command:  `cu` + `rl --silent "--header=X-Api-` + `Key: secret999" https://api.example.com/v1`,
			redacted: `cu` + `rl --silent "--header=X-Api-Key: [secret api/key]" https://api.example.com/v1`,
		},
		{
			name:     "curl with double-quoted variable reference in credential header",
			command:  `cu` + `rl -fsSL -H "X-Api-` + `Key: ${API_KEY}" https://api.example.com/v1`,
			redacted: `cu` + `rl -fsSL -H "X-Api-Key: [REDACTED]" https://api.example.com/v1`,
		},
		{
			name:     "curl URL userinfo masked",
			command:  `curl https://alice:pass123@api.example.com/data?ok=1`,
			redacted: `curl https://[REDACTED]@api.example.com/data?ok=1`,
		},
		{
			name:     "leading secret env assignment masked",
			command:  `API_TOKEN=secret123 curl -s https://api.example.com`,
			redacted: `API_TOKEN=[REDACTED] curl -s https://api.example.com`,
		},
		{
			name:     "backslash in original refused",
			command:  `cu` + `rl -H "Authori` + `zation: tok\n1" https://api.example.com`,
			redacted: `cu` + `rl -H "Authori` + `zation: [REDACTED]" https://api.example.com`,
			wantErr:  "hide shell syntax",
		},
		{
			name:     "arithmetic double paren refused",
			command:  `cu` + `rl -H "Authori` + `zation: $((1+1))" https://api.example.com`,
			redacted: `cu` + `rl -H "Authori` + `zation: [REDACTED]" https://api.example.com`,
			wantErr:  "hide shell syntax",
		},
		{
			name:     "interpreter python refused when masked",
			command:  `API_KEY=secret123 python3 script.py`,
			redacted: `API_KEY=[REDACTED] python3 script.py`,
			wantErr:  "hide shell syntax",
		},
		{
			name:     "eval flag -c refused when masked",
			command:  `API_KEY=secret123 custombin -c payload`,
			redacted: `API_KEY=[REDACTED] custombin -c payload`,
			wantErr:  "hide shell syntax",
		},
		{
			name:     "non-credential header refused",
			command:  `cu` + `rl -H "X-Custom: secret123" https://api.example.com`,
			redacted: `cu` + `rl -H "X-Custom: [REDACTED]" https://api.example.com`,
			wantErr:  "outside a credential data value",
		},
		{
			name:     "unknown curl option terminates operand proof",
			command:  `cu` + `rl --unknown-flag -H "Authori` + `zation: secret123" https://api.example.com`,
			redacted: `cu` + `rl --unknown-flag -H "Authorization: [REDACTED]" https://api.example.com`,
			wantErr:  "outside a credential data value",
		},
		{
			name:     "command already containing sentinel reference refused",
			command:  `cu` + `rl -H "Authori` + `zation: ` + shellReviewReference + `" https://api.example.com`,
			redacted: `cu` + `rl -H "Authori` + `zation: [REDACTED]" https://api.example.com`,
			wantErr:  "hide shell syntax",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReviewableShellCommand(tc.command, tc.redacted)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.redacted {
				t.Errorf("got %q, want %q", got, tc.redacted)
			}
		})
	}
}

func TestShellReviewHelperFunctionsP40(t *testing.T) {
	t.Run("shellReviewWithoutReferences and ReferenceEnd", func(t *testing.T) {
		got, ok := shellReviewWithoutReferences(`"$FOO" "${BAR_1}" '$NO' "$(cmd)" "${BAD:-x}"`)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if !strings.Contains(got, `"`+shellReviewReference+`" "`+shellReviewReference+`"`) {
			t.Errorf("unexpected replacement: %q", got)
		}
		if !strings.Contains(got, `'$NO'`) || !strings.Contains(got, `"$(cmd)"`) || !strings.Contains(got, `"${BAD:-x}"`) {
			t.Errorf("non-plain references should be preserved verbatim: %q", got)
		}
		if _, ok := shellReviewWithoutReferences("prefix " + shellReviewReference); ok {
			t.Error("input already containing shellReviewReference must return false")
		}
		if end := shellReviewReferenceEnd(`"${UNCLOSED`, 1); end != 1 {
			t.Errorf("unclosed brace end = %d, want 1", end)
		}
		if end := shellReviewReferenceEnd(`"$9bad"`, 1); end != 1 {
			t.Errorf("digit-start ref end = %d, want 1", end)
		}
	})

	t.Run("tokenizeBashCommand edge cases", func(t *testing.T) {
		toks, amb := tokenizeBashCommand(`cat /app/.en\v "a\"b" 'c'`)
		if amb {
			t.Fatalf("unexpected ambiguous=true: %+v", toks)
		}
		if len(toks) != 4 || toks[1].raw != "/app/.env" || toks[2].raw != `"a"b"` || toks[3].raw != `'c'` {
			t.Errorf("tokens = %+v", toks)
		}
		if _, amb := tokenizeBashCommand(`echo trailing\`); !amb {
			t.Error("trailing backslash should be ambiguous")
		}
		if _, amb := tokenizeBashCommand(`echo "unterminated`); !amb {
			t.Error("unterminated quote should be ambiguous")
		}
		if _, amb := tokenizeBashCommand(`echo a && b`); !amb {
			t.Error("&& should be ambiguous")
		}
		if _, amb := tokenizeBashCommand(`echo "$(id)"`); !amb {
			t.Error("command substitution inside double quotes should be ambiguous")
		}
	})

	t.Run("predicates", func(t *testing.T) {
		if !shellReviewCurlFlags("-fsSLiv") || !shellReviewCurlFlags("--silent") || shellReviewCurlFlags("-x") || shellReviewCurlFlags("--") {
			t.Error("shellReviewCurlFlags mismatch")
		}
		if takes, inline := shellReviewCurlValueOption("-m"); !takes || inline {
			t.Errorf("shellReviewCurlValueOption(-m) = (%v, %v)", takes, inline)
		}
		if takes, inline := shellReviewCurlValueOption("--retry=3"); !takes || !inline {
			t.Errorf("shellReviewCurlValueOption(--retry=3) = (%v, %v)", takes, inline)
		}
		if takes, _ := shellReviewCurlValueOption("--data"); takes {
			t.Error("shellReviewCurlValueOption(--data) should be false")
		}
		if !shellReviewControlWord("if") || shellReviewControlWord("echo") {
			t.Error("shellReviewControlWord mismatch")
		}
		if !shellReviewSecretName("DB_PASSWORD") || !shellReviewSecretName("TOKEN") || shellReviewSecretName("USERNAME") {
			t.Error("shellReviewSecretName mismatch")
		}
		if !shellReviewCredentialOption("--bearer") || shellReviewCredentialOption("--url") {
			t.Error("shellReviewCredentialOption mismatch")
		}
		if !shellReviewCredentialHeader("Proxy-Authorization") || shellReviewCredentialHeader("Content-Type") {
			t.Error("shellReviewCredentialHeader mismatch")
		}
		if !shellReviewURLScheme("https") || !shellReviewURLScheme("s3+https") || shellReviewURLScheme("1http") || shellReviewURLScheme("") {
			t.Error("shellReviewURLScheme mismatch")
		}
		if !bashTokenUsesPartialQuotes(`foo"bar"`) || bashTokenUsesPartialQuotes(`"foobar"`) || bashTokenUsesPartialQuotes(`plain`) {
			t.Error("bashTokenUsesPartialQuotes mismatch")
		}
		if !bashEnvAssignment("A_1=val") || bashEnvAssignment("1A=val") || bashEnvAssignment("=val") {
			t.Error("bashEnvAssignment mismatch")
		}
	})
}

func TestCleanMaskedProvenanceP40(t *testing.T) {
	t.Run("valid spans preserved", func(t *testing.T) {
		text := "hdr=[REDACTED] next=[secret api/key-1] tail=[REDACTED:tok_1]"
		spans := []GeneratedMaskSpan{
			{Start: 4, End: 14},
			{Start: 20, End: 38},
			{Start: 44, End: 60},
		}
		got, err := CleanMasked(text, spans)
		if err != nil {
			t.Fatalf("CleanMasked unexpected error: %v", err)
		}
		if got != text {
			t.Errorf("CleanMasked = %q, want %q", got, text)
		}
	})

	t.Run("invalid provenance rejected", func(t *testing.T) {
		cases := []struct {
			name  string
			text  string
			spans []GeneratedMaskSpan
		}{
			{"out of order", "[REDACTED] [REDACTED]", []GeneratedMaskSpan{{Start: 11, End: 21}, {Start: 0, End: 10}}},
			{"overlapping", "[REDACTED]", []GeneratedMaskSpan{{Start: 0, End: 10}, {Start: 5, End: 10}}},
			{"empty span", "[REDACTED]", []GeneratedMaskSpan{{Start: 2, End: 2}}},
			{"out of bounds", "[REDACTED]", []GeneratedMaskSpan{{Start: 0, End: 20}}},
			{"non-marker slice", "plain text here", []GeneratedMaskSpan{{Start: 0, End: 5}}},
			{"bad marker name char", "[secret bad name]", []GeneratedMaskSpan{{Start: 0, End: 17}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := CleanMasked(tc.text, tc.spans); err == nil {
					t.Errorf("CleanMasked(%s) expected error, got nil", tc.name)
				}
			})
		}
	})
}
