// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// notProductSource matches the files whose job is to hold a sample credential.
var notProductSource = regexp.MustCompile(`_test\.go$|\.(?:test|spec)\.tsx?$|\.gen\.ts$|(?:^|/)(?:testdata|fixtures?|__tests__|mocks?|e2e|node_modules|dist)/|testkit|harness`)

// The product's own source names secrets in hundreds of files and gives none, so a decision
// that refused one of them would refuse everyday work. This is the ordinary side of the rule's
// corpus; TestHasWrittenSecretFindsIssuedKeys is the other.
func TestProductSourceHoldsNoWrittenSecret(t *testing.T) {
	root := filepath.Join("..", "..")
	read, named := 0, 0
	for _, dir := range []string{"cmd", "connectors", "core", "modules", "sdk", "web/src"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := filepath.ToSlash(path)
			if entry.IsDir() || !entry.Type().IsRegular() || notProductSource.MatchString(name) ||
				!slices.Contains([]string{".go", ".ts", ".tsx"}, filepath.Ext(name)) {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read++
			text := string(raw)
			if openAIKeyAloneRe.MatchString(text) {
				t.Errorf("%s: %q was taken for an API key", name, openAIKeyAloneRe.FindString(text))
			}
			if !KeyValueSecret.MatchString(text) {
				return nil
			}
			named++
			if !HasWrittenSecret(text) {
				return nil
			}
			for i, line := range strings.Split(text, "\n") {
				if HasWrittenSecret(line) {
					t.Errorf("%s:%d was taken for a written secret. If the line gives a real one, take it out; if it only names one, the rule is wrong", name, i+1)
				}
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if read < 1000 {
		t.Skipf("only %d source files beside this package: not the product's tree", read)
	}
	if named < read/50 {
		t.Fatalf("the redaction pattern matches %d of %d files, too few to prove anything", named, read)
	}
	t.Logf("%d source files, %d name a secret", read, named)
}

// issuedKeys make keys as the services that issue them do.
func issuedKeys(rng *rand.Rand) map[string]func() string {
	const (
		small  = "abcdefghijklmnopqrstuvwxyz"
		letter = "ABCDEFGHIJKLMNOPQRSTUVWXYZ" + small
		alnum  = letter + "0123456789"
		b64    = alnum + "+/"
		b64url = alnum + "-_"
		hex    = "0123456789abcdef"
	)
	r := func(alphabet string, n int) string {
		out := make([]byte, n)
		for i := range out {
			out[i] = alphabet[rng.IntN(len(alphabet))]
		}
		return string(out)
	}
	return map[string]func() string{
		"Airtable token":             func() string { return "pat" + r(alnum, 14) + "." + r(hex, 64) },
		"AWS secret access key":      func() string { return r(b64, 40) },
		"Azure client secret":        func() string { return r(alnum, 3) + "8Q~" + r(b64url+".~", 34) },
		"Azure storage key":          func() string { return r(b64, 86) + "==" },
		"Cloudflare API token":       func() string { return r(b64url, 40) },
		"Databricks token":           func() string { return "dapi" + r(hex, 32) },
		"Datadog application key":    func() string { return r(hex, 40) },
		"DigitalOcean token":         func() string { return "dop_v1_" + r(hex, 64) },
		"Discord bot token":          func() string { return "M" + r(alnum, 25) + "." + r(b64url, 6) + "." + r(b64url, 38) },
		"GitLab token":               func() string { return "glpat-" + r(b64url, 20) },
		"Google OAuth client secret": func() string { return "GOCSPX-" + r(b64url, 28) },
		"Hugging Face token":         func() string { return "hf_" + r(letter, 34) },
		"Linear API key":             func() string { return "lin_api_" + r(alnum, 40) },
		"Mailgun API key":            func() string { return "key-" + r(hex, 32) },
		"Notion token":               func() string { return "ntn_" + r(alnum, 46) },
		"npm token":                  func() string { return "npm_" + r(alnum, 36) },
		"OpenAI project key":         func() string { return openAIKeys(rng)["project"]() },
		"PyPI token":                 func() string { return "pypi-AgEIcHlwaS5vcmc" + r(b64url, 150) },
		"SendGrid API key":           func() string { return "SG." + r(b64url, 22) + "." + r(b64url, 43) },
		"Shopify access token":       func() string { return "shpat_" + r(hex, 32) },
		"Stripe secret key":          func() string { return "sk_live_" + r(alnum, 24) },
		"Stripe webhook secret":      func() string { return "whsec_" + r(alnum, 32) },
		"Telegram bot token":         func() string { return r("0123456789", 10) + ":AA" + r(b64url, 33) },
		"Twilio auth token":          func() string { return r(hex, 32) },
		"Vault token":                func() string { return "hvs." + r(b64url, 90) },
		"openssl rand -base64 32":    func() string { return r(b64, 43) + "=" },
		"openssl rand -hex 32":       func() string { return r(hex, 64) },
		"UUID, as Heroku's keys are": func() string {
			return r(hex, 8) + "-" + r(hex, 4) + "-" + r(hex, 4) + "-" + r(hex, 4) + "-" + r(hex, 12)
		},
	}
}

// A key of any service is found wherever it is written down. A few random values read as a
// name, or are all letters or all a placeholder's; the rule may miss one in twelve of a kind.
func TestHasWrittenSecretFindsIssuedKeys(t *testing.T) {
	const samples, maxMissed = 600, 50
	for service := range issuedKeys(nil) {
		for form, format := range secretForms {
			issue := issuedKeys(rand.New(rand.NewPCG(1, 2)))[service] // the same samples in any order
			missed := 0
			for range samples {
				if !HasWrittenSecret(fmt.Sprintf(format, issue())) {
					missed++
				}
			}
			if missed > maxMissed {
				t.Errorf("%s written as %s: missed %d of %d, want at most %d", service, form, missed, samples, maxMissed)
			}
		}
	}
}

// An AWS secret access key has no prefix, and some read as names. Its own name and format say what
// it is, so none is missed, not even the sample of the AWS guides.
func TestHasWrittenSecretFindsEveryAWSSecretKey(t *testing.T) {
	issue := issuedKeys(rand.New(rand.NewPCG(1, 2)))["AWS secret access key"]
	keys := []string{"wJalrXUtnFEMI/K7MDENG/" + "bPxRfiCYEXAMPLEKEY"}
	for range 2000 {
		keys = append(keys, issue())
	}
	for _, key := range keys {
		for _, line := range []string{"aws_secret_access_key = " + key, "AWS_SECRET_ACCESS_KEY=" + key, `"SecretAccessKey": "` + key + `"`} {
			if !HasWrittenSecret(line) {
				t.Fatalf("%q was not taken for a written secret", line)
			}
		}
	}
}

// A tool's session identifier is in every event it writes, and it opens nothing by itself.
func TestHasWrittenSecretLeavesTypedSessionIdentifiersAlone(t *testing.T) {
	id := "4f8a1c93e7b24d06a5f1"
	for _, line := range []string{
		`{"sessionID":"ses_` + id + `"}`, `session_id=ses_` + id, `session-id: run-` + id, `"session_id": "cks-sha256-` + id + `"`,
	} {
		if !KeyValueSecret.MatchString(line) {
			t.Errorf("%q does not match the redaction pattern, so it proves nothing here", line)
		}
		if HasWrittenSecret(line) {
			t.Errorf("%q was taken for a written secret", line)
		}
	}
	// A web session's identifier is its credential.
	if line := "session_id=" + id + "9d8c7b6a5f4e"; !HasWrittenSecret(line) {
		t.Errorf("%q was not taken for a written secret", line)
	}
}

func TestClassifyWrittenCountsOnlyWhatGivesTheCredential(t *testing.T) {
	const key = "Zk4Tq9Wm2X" + "v7Rb1Np6Ys" // in two parts: a secret scan reads one literal as a key
	for name, tc := range map[string]struct {
		text string
		wide []string // what Classify finds
		want []string
	}{
		"a line that names a password": {"password = get_password_from_user()", []string{"key-value-secret 1"}, nil},
		"one named, one given":         {"token = readToken()\nAPI_KEY=" + key, []string{"key-value-secret 2"}, []string{"key-value-secret 1"}},
		"prose about bearer tokens":    {"The proxy uses bearer authentication.", []string{"bearer-token 1"}, nil},
		"a challenge header":           {`WWW-Authenticate: Bearer resource_metadata="https://mcp.example.test"`, []string{"bearer-token 1"}, nil},
		"a bearer token":               {"Authorization: Bearer " + key, []string{"bearer-token 1"}, []string{"bearer-token 1"}},
		"a URL with a reference":       {"postgres://app:${DB_PASS}@db/app postgres://app:$DB_PASS@db/app", []string{"url-userinfo 2"}, nil},
		"a URL of a guide":             {"postgres://user:password@db/app mysql://root:<password>@db/app", []string{"url-userinfo 2"}, nil},
		"a URL template":               {"postgres://{user}:{password}@{host}/app", []string{"url-userinfo 1"}, nil},
		"a stock account":              {"postgres://postgres:postgres@localhost/app", []string{"url-userinfo 1"}, nil},
		"a URL with a password":        {"postgres://app:correcthorse@db/app", []string{"url-userinfo 1"}, []string{"url-userinfo 1"}},
		"a URL with a default":         {"postgres://app:${DB_PASS:-correcthorse}@db/app", []string{"url-userinfo 1"}, []string{"url-userinfo 1"}},
		"a URL with a user's default":  {"postgres://${DB_USER:-app}@db/app", []string{"url-userinfo 1"}, nil},
		"a URL whose defaults agree":   {"postgres://${DB_USER:-app}:${DB_PASS:-app}@db/app", []string{"url-userinfo 1"}, nil},
		"a credential's own format":    {"id " + "AKIA" + "QX7RZT2MLKPV4WNB", []string{"aws-access-key 1"}, []string{"aws-access-key 1"}},
		"personal data":                {"write to ana@acme.test", []string{"email 1"}, []string{"email 1"}},
		"nothing":                      {"", nil, nil},
	} {
		if got := rulesFound(Classify(tc.text)); !slices.Equal(got, tc.wide) {
			t.Errorf("%s: Classify = %v, want %v", name, got, tc.wide)
		}
		if got := rulesFound(ClassifyWritten(tc.text)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: ClassifyWritten = %v, want %v", name, got, tc.want)
		}
	}
}

// Text that is kept to be used loses its secrets and nothing else.
func TestRedactWrittenCredentialsKeepsTheCode(t *testing.T) {
	const key = "Zk4Tq9Wm2X" + "v7Rb1Np6Ys" // in two parts: a secret scan reads one literal as a key
	code := "password = get_password_from_user()\napi_key = os.environ[\"API_KEY\"]\nheaders = {\"token\": token}\n" +
		"Use bearer authentication, as task-0193f3a2b4c57d8e9f0a1b2c3d4e5f60 says.\npostgres://app:${DB_PASS}@db/app\n"
	if got, n := RedactWrittenCredentials(code); got != code || n != 0 {
		t.Errorf("the code was rewritten (%d removals):\n%s", n, got)
	}
	got, n := RedactWrittenCredentials(code + "API_KEY=" + key + "\naws = AKIA" + "QX7RZT2MLKPV4WNB\nAuthorization: Bearer " + key +
		"\npostgres://app:" + key + "@db/app (sk-" + strings.Repeat("aB3", 8) + ")\n")
	if want := code + "API_KEY=[REDACTED:key-value-secret]\naws = [REDACTED:aws-access-key]\nAuthorization: Bearer [REDACTED:bearer-token]" +
		"\npostgres://[REDACTED:url-userinfo]@db/app ([REDACTED:openai-key])\n"; got != want || n != 5 {
		t.Errorf("%d removals:\n%s\nwant 5:\n%s", n, got, want)
	}
	// A password can hold what ends a value of the wide rule: all of it goes.
	for line, want := range map[string]string{
		"DB_PASSWORD=ab" + "cd'ef\"gh&12;Z --verbose": "DB_PASSWORD=[REDACTED:key-value-secret] --verbose",
		"password: \"ab" + "cd'ef&gh12;Z\", next":     "password: \"[REDACTED:key-value-secret]\", next",
		"${DB_PASSWORD:-hunter2" + "hunter2}/x":       "${DB_PASSWORD:-[REDACTED:key-value-secret]}/x",
	} {
		if got, n := RedactWrittenCredentials(line); got != want || n != 1 {
			t.Errorf("%q: %d removals: %q, want %q", line, n, got, want)
		}
	}
	// A log or a report keeps the wide rule.
	if got, n := RedactCredentials(code); n != 6 || strings.Contains(got, "get_password_from_user") {
		t.Errorf("the wide rule removed %d values:\n%s", n, got)
	}
}
