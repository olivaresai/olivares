// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import "testing"

func TestShellReviewReferenceHelpersCoverage(t *testing.T) {
	if _, ok := shellReviewWithoutReferences("echo " + shellReviewReference); ok {
		t.Fatal("existing sentinel reference must be rejected")
	}

	got, ok := shellReviewWithoutReferences(`cu` + `rl -H "X-Api-Key: $API_KEY" -H "X-Other: ${OTHER_1}" '$LITERAL' "$NOT{}"`)
	if !ok {
		t.Fatal("expected valid reference normalization")
	}
	want := `cu` + `rl -H "X-Api-Key: ` + shellReviewReference + `" -H "X-Other: ` + shellReviewReference + `" '$LITERAL' "` + shellReviewReference + `{}"`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Braced operator expansion is left untouched so downstream syntax checks reject it.
	if got, ok := shellReviewWithoutReferences(`echo "${VAR:-default}"`); !ok || got != `echo "${VAR:-default}"` {
		t.Fatalf("operator expansion = (%q, %v)", got, ok)
	}

	if end := shellReviewReferenceEnd("$", 0); end != 0 {
		t.Fatalf("lone dollar end = %d, want 0", end)
	}
	if end := shellReviewReferenceEnd("${UNCLOSED", 0); end != 0 {
		t.Fatalf("unclosed brace end = %d, want 0", end)
	}
	if end := shellReviewReferenceEnd("${9BAD}", 0); end != 0 {
		t.Fatalf("digit-leading brace end = %d, want 0", end)
	}
}

func TestTokenizeBashCommandAndLexersCoverage(t *testing.T) {
	tokens, ambiguous := tokenizeBashCommand(`curl -s "a\"b" 'c d' e\ f`)
	if ambiguous {
		t.Fatal("expected unambiguous tokenization")
	}
	if len(tokens) != 5 || tokens[0].raw != "curl" || tokens[2].raw != `"a"b"` || tokens[3].raw != `'c d'` || tokens[4].raw != "e f" {
		t.Fatalf("unexpected tokens: %+v", tokens)
	}

	for _, cmd := range []string{
		`echo trailing\`,
		`echo "unclosed`,
		`echo 'unclosed`,
		`echo a | b`,
		`echo a && b`,
		"echo `id`",
		`echo "$VAR"`,
		`echo "$(id)"`,
	} {
		if _, amb := tokenizeBashCommand(cmd); !amb {
			t.Errorf("tokenizeBashCommand(%q) ambiguous=false, want true", cmd)
		}
	}

	for _, b := range []byte{'$', '`', '"', '\\', '\n'} {
		if !bashDoubleQuoteEscape(b) {
			t.Errorf("bashDoubleQuoteEscape(%q) = false, want true", b)
		}
	}
	if bashDoubleQuoteEscape('a') {
		t.Error("bashDoubleQuoteEscape('a') = true, want false")
	}

	if bashDollarAmbiguousAt("$", 0) {
		t.Error("trailing dollar should not be ambiguous")
	}
	if !bashDollarAmbiguousAt("$(x)", 0) || !bashDollarAmbiguousAt("${x}", 0) || !bashDollarAmbiguousAt("$x", 0) {
		t.Error("expected dollar expansions to be ambiguous")
	}
	if bashOutsideAmbiguousAt("&", 0) {
		t.Error("single trailing & should not match &&")
	}
	if !bashDoubleQuoteAmbiguousAt("`x`", 0) || bashDoubleQuoteAmbiguousAt("x", 0) {
		t.Error("unexpected bashDoubleQuoteAmbiguousAt result")
	}
}

func TestBashTokenClassificationCoverage(t *testing.T) {
	for _, tc := range []struct {
		tok  string
		want bool
	}{
		{"FOO=bar", true},
		{"_A1=1", true},
		{"=bar", false},
		{"1FOO=bar", false},
		{"FOO-BAR=1", false},
		{"FOO", false},
	} {
		if got := bashEnvAssignment(tc.tok); got != tc.want {
			t.Errorf("bashEnvAssignment(%q) = %v, want %v", tc.tok, got, tc.want)
		}
	}

	for _, tc := range []struct {
		tok  string
		want bool
	}{
		{"plain", false},
		{`"whole"`, false},
		{`'whole'`, false},
		{`a"b"`, true},
		{`"a""b"`, true},
		{`"`, true},
	} {
		if got := bashTokenUsesPartialQuotes(tc.tok); got != tc.want {
			t.Errorf("bashTokenUsesPartialQuotes(%q) = %v, want %v", tc.tok, got, tc.want)
		}
	}

	if got := stripBashEnclosingQuotes(`"abc"`); got != "abc" {
		t.Fatalf("strip double quotes = %q", got)
	}
	if got := stripBashEnclosingQuotes(`'abc'`); got != "abc" {
		t.Fatalf("strip single quotes = %q", got)
	}
	if got := stripBashEnclosingQuotes("x"); got != "x" {
		t.Fatalf("strip short = %q", got)
	}
	if got := stripBashEnclosingQuotes(`"abc'`); got != `"abc'` {
		t.Fatalf("strip mismatched = %q", got)
	}

	if !bashSpace(' ') || !bashSpace('\t') || !bashSpace('\n') || !bashSpace('\r') || bashSpace('a') {
		t.Error("unexpected bashSpace result")
	}
	if !bashNameStart('_') || !bashNameStart('A') || !bashNameStart('z') || bashNameStart('0') {
		t.Error("unexpected bashNameStart result")
	}
	if !bashNamePart('0') || !bashNamePart('9') || bashNamePart('-') {
		t.Error("unexpected bashNamePart result")
	}
}

func TestShellReviewCurlAndHeaderHelpersCoverage(t *testing.T) {
	for _, w := range []string{"!", "if", "then", "else", "elif", "while", "until", "do"} {
		if !shellReviewControlWord(w) {
			t.Errorf("shellReviewControlWord(%q) = false", w)
		}
	}
	if shellReviewControlWord("curl") {
		t.Error("curl is not a control word")
	}

	for _, f := range []string{"--silent", "--show-error", "--fail", "--location", "--include", "--verbose", "-s", "-fsSL", "-iv"} {
		if !shellReviewCurlFlags(f) {
			t.Errorf("shellReviewCurlFlags(%q) = false", f)
		}
	}
	for _, f := range []string{"-", "--", "--unknown", "-x", "plain"} {
		if shellReviewCurlFlags(f) {
			t.Errorf("shellReviewCurlFlags(%q) = true", f)
		}
	}

	for _, opt := range []string{"-m", "--max-time", "--connect-timeout", "-X", "--request", "-o", "--output", "-A", "--user-agent", "--retry"} {
		if takes, inline := shellReviewCurlValueOption(opt); !takes || inline {
			t.Errorf("shellReviewCurlValueOption(%q) = (%v, %v), want (true, false)", opt, takes, inline)
		}
	}
	for _, opt := range []string{"--max-time=5", "--connect-timeout=2", "--request=POST", "--output=a.json", "--user-agent=ua", "--retry=3"} {
		if takes, inline := shellReviewCurlValueOption(opt); !takes || !inline {
			t.Errorf("shellReviewCurlValueOption(%q) = (%v, %v), want (true, true)", opt, takes, inline)
		}
	}
	if takes, inline := shellReviewCurlValueOption("--data=x"); takes || inline {
		t.Errorf("unknown value option = (%v, %v), want (false, false)", takes, inline)
	}

	if v := shellReviewHeaderValue("Authorization: Bearer tok", 1); !v.known || v.lo != 15 || v.hi != 26 {
		t.Fatalf("Authorization header value = %+v", v)
	}
	if v := shellReviewHeaderValue("Accept: application/json", 0); v.known {
		t.Fatalf("non-credential header should not be known: %+v", v)
	}
	if v := shellReviewHeaderValue("no-colon", 0); v.known {
		t.Fatalf("malformed header should not be known: %+v", v)
	}
}

func TestShellReviewMarkersAndSchemesCoverage(t *testing.T) {
	if got := shellReviewNamedMarkers("a [secret env/api_key-1.v2] b [secret bad space] [secret ]"); got != "a [REDACTED] b [secret bad space] [secret ]" {
		t.Fatalf("shellReviewNamedMarkers = %q", got)
	}

	if !shellReviewSecretMarkerName("env/foo_bar-1.2") || shellReviewSecretMarkerName("") || shellReviewSecretMarkerName("bad space") {
		t.Error("unexpected shellReviewSecretMarkerName result")
	}

	for _, name := range []string{"TOKEN", "MY_API_KEY", "db_secret", "PASSWORD", "PASSWD", "PWD", "AUTH", "BEARER", "COOKIE"} {
		if !shellReviewSecretName(name) {
			t.Errorf("shellReviewSecretName(%q) = false", name)
		}
	}
	if shellReviewSecretName("PATH") || shellReviewSecretName("TOKENIZER") {
		t.Error("non-secret env name matched")
	}

	for _, opt := range []string{"--password", "--token", "--secret", "--api-key", "--auth", "--bearer"} {
		if !shellReviewCredentialOption(opt) {
			t.Errorf("shellReviewCredentialOption(%q) = false", opt)
		}
	}
	if shellReviewCredentialOption("--user") {
		t.Error("--user is not a credential option")
	}

	for _, h := range []string{"Authorization", "Proxy-" + "Authorization", "X-Api-Key", "Cookie"} {
		if !shellReviewCredentialHeader(h) {
			t.Errorf("shellReviewCredentialHeader(%q) = false", h)
		}
	}
	if shellReviewCredentialHeader("X-Request-Id") {
		t.Error("X-Request-Id is not a credential header")
	}

	for _, sc := range []string{"https", "http", "s3+tls", "a-b.1"} {
		if !shellReviewURLScheme(sc) {
			t.Errorf("shellReviewURLScheme(%q) = false", sc)
		}
	}
	for _, sc := range []string{"", "1http", "ht_tp"} {
		if shellReviewURLScheme(sc) {
			t.Errorf("shellReviewURLScheme(%q) = true", sc)
		}
	}

	for _, m := range []string{"[REDACTED]", "[secret env/k]", "[REDACTED:olivares-token]"} {
		if !generatedMaskMarker(m) {
			t.Errorf("generatedMaskMarker(%q) = false", m)
		}
	}
	for _, m := range []string{"", "[REDACTED", "[secret ]", "[secret bad space]", "[other x]"} {
		if generatedMaskMarker(m) {
			t.Errorf("generatedMaskMarker(%q) = true", m)
		}
	}

	if segs := shellReviewSegments("a | b && c; d"); len(segs) != 4 {
		t.Fatalf("shellReviewSegments len = %d, want 4", len(segs))
	}
}
