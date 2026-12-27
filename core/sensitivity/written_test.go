// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sensitivity

import (
	"fmt"
	"math/rand/v2"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// ordinaryLines are lines of source code, configuration and prose that name a secret and do
// not give it. Each one matches KeyValueSecret, so each one would refuse a call or a file if
// that pattern decided. The key and the value are apart so that a scan of this repository
// does not take them for secrets.
var ordinaryLines = []struct{ key, value string }{
	// Code that reads, checks or hands on a secret.
	{`password = `, `get_password_from_user()`},
	{`api_key = `, `os.environ["API_KEY"]`},
	{`password: `, `process.env.DB_PASSWORD_V2,`},
	{`token = `, `r.Header.Get("X-Request-Token2")`},
	{`const token = `, `await getAccessTokenV2(user2.id)`},
	{`token = `, `tokens[index2].value3`},
	{`secret = `, `base64.b64decode(value2)`},
	{`password=`, `hashlib.sha256(pw2).hexdigest()`},
	{`signature = `, `hmac_sha256(body)`},
	{`salt = `, `os.urandom(16)`},
	{`interface Login { token: `, `string; password: string }`},
	{`nonce: `, `Uint8Array`},
	{`auth: `, `HTTPBasicAuth2`},
	{`auth: `, `useAuthV2,`},
	{`token: `, `getTokV2`},
	{`token: `, `defaultServiceAccountTokenV2`},
	{`credential: `, `awsSigV4Credential2026`},
	{`secret: `, `process.env.SECRET2!,`},
	{`API_KEY=`, `os.getenv("API_KEY_2")`},
	{`TOKEN=`, `os.environ["TOKEN_2"]`},
	{`s := "token="`, `+tok.String2()+"&x"`},
	{`s := "token="`, `+user2.Name+suffixV2+"&x"`},
	{`token: `, `Arc<Mutex<Token2>>,`},
	{`const TOKEN = `, `/^[a-z0-9]{32}$/i`},
	{`"password": Joi.string().regex(/^`, `[a-zA-Z0-9]{3,30}$/),`},
	{`const password=`, `req.body.password2`},
	{`token=`, `jwt.encode(payload2,key,"HS256")`},
	{`token=`, `jwt.encode(payload2,secret=cfg.key2,algorithm="HS256")`},
	{`API_TOKEN=`, `create_token(user2,"admin");next()`},
	{`password=`, `load_config2(path)["password"];connect(password)`},
	{`token=`, `ctx.Value(authKey2{}).(string);return`},
	// References and templates.
	{`PGPASSWORD=`, `$DB_PASSWORD true`},
	{`curl -H "X-Api-Key: `, `$BILLING_KEY_2" https://billing.example.test/v1`},
	{`password = "`, `${DB_PASSWORD_1}"`},
	{`password: "`, `{{.Values.db1.password}}"`},
	{`secret: `, `${ENV}-db-credentials-v2`},
	{`DB_PASSWORD=`, `${FIRST_HALF_1}${SECOND_HALF_2}`},
	{`token=`, `${GH_TOKEN_1:-${GITHUB_TOKEN_2:-}}`},
	{`token=`, `${GH_TOKEN_1:-$(read_token_v2)}`},
	{`secret: `, `${DB_SECRET:-db-credentials-v2}`},
	{`API_KEY=`, `${API_KEY_2:-your-api-key-here-123}`},
	{`cookie: `, `$http_cookie_v2_name`},
	{`POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:`, `?set-it-in-env2}`},
	{`password=`, `${my-app.db-password-v2}`},
	{`password: `, `${env:MY_DB_PASSWORD_2}`},
	{`password: `, `*db_password2`},
	{`token: `, "`${prefix2}-${id2}`,"},
	{`token: `, `vault:v1:8SDd3WHDOjf7mq69CyCqYjBXAiQQAVZRkFM13ok481zoCmHnSeDX9vyf7w==`},
	{`DB_PASSWORD=`, `%DB_PASSWORD_2%`},
	{`client_secret: `, `file:/run/secrets/client2/secret1`},
	{`secret: `, `/run/secrets/db2/password`},
	// A key with nothing after it: what follows is the next line.
	{"OPENAI_API_KEY=\n", `S3_BUCKET2=uploads-2026`},
	{"auth:\n  ", `enablePostgresUser2: true`},
	// Placeholders.
	{`DATABASE_PASSWORD=`, `changeme`},
	{`API_KEY=`, `your-api-key-here-123`},
	{`token = "`, `<your-token-123>"`},
	{`API_KEY=`, `xxxxxxxxxxxx1234`},
	// Names of secrets, types, models and design tokens.
	{`"secret": "`, `db-credentials-v2",`},
	{`SchemeK8sSecret = "`, `k8s-secret"`},
	{`secret: `, `olivares/audit-ed25519-pem`},
	{`token: `, `gpt-4o-mini-2024-07-18`},
	{`"token": "`, `color-gray-100",`},
	{`"token": "`, `brand.gray.500"`},
	{`credential = "`, `type=11,value=io.systemd.credential.binary:systemd.x"`},
	// Prose, places in a file, dates, versions and addresses.
	{`last auth: `, `2024-12-22T10:00:00Z`},
	{`auth: `, `v2.0.1-rc1 is out`},
	{`auth: `, `db1.internal:5432`},
	{`auth: `, `src/auth2/index.ts`},
	{`Auth: `, `OAuth2.0/OIDC`},
	{`the vocabulary token: `, `communication_state.go:2803`},
	// Values published by design.
	{`nonce: "`, `8f14e45fceea167a5a36dedd4bea2543"`},
	{`"signature": "`, `EqQBCkYIBxgCKkD3a9Zb1c2d3e4f5g6h7i8j9k0"`},
	{`"session_id":"`, `019fc4c3-40c5-7371-9c92-7b269d23897b"`},
}

func TestHasWrittenSecretLeavesOrdinaryLinesAlone(t *testing.T) {
	var all strings.Builder
	for _, l := range ordinaryLines {
		line := l.key + l.value
		if !KeyValueSecret.MatchString(line) {
			t.Errorf("%q does not match the redaction pattern, so it proves nothing here", line)
		}
		if HasWrittenSecret(line) {
			t.Errorf("%q was taken for a written secret", line)
		}
		fmt.Fprintln(&all, line)
	}
	if HasWrittenSecret(all.String()) {
		t.Error("the lines together were taken for a written secret")
	}
	// One written secret after all of them is still found.
	if !HasWrittenSecret(all.String() + "DB_PASSWORD=" + "hunter2" + "hunter2\n") {
		t.Error("a secret after ordinary lines was missed")
	}
}

// secretForms are the ways a secret is written down.
var secretForms = map[string]string{
	"environment": "API_KEY=%s\n",
	"export":      "export DB_PASSWORD=%s",
	"YAML":        "  password: %s\n",
	"JSON":        `{"client_secret": "%s"}`,
	"quoted":      "password = '%s'\n",
	"Go":          `Token: "%s",`,
	"INI":         "secret = %s\n",
	"query":       "GET /v1/x?access_token=%s&page=1",
	"argument":    "--password=%s --verbose",
	"escaped":     `{"command":"printf 'token=%s\nport=1'"}`,
}

func TestHasWrittenSecretFindsRandomSecrets(t *testing.T) {
	const (
		small = "abcdefghijklmnopqrstuvwxyz0123456789"
		alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZ" + small
	)
	var rng *rand.Rand
	random := func(alphabet string, n int) string {
		out := make([]byte, n)
		for i := range out {
			out[i] = alphabet[rng.IntN(len(alphabet))]
		}
		return string(out)
	}
	hex := func(n int) string { return random("0123456789abcdef", n) }
	const samples = 500
	for _, kind := range []struct {
		name      string
		make      func() string
		maxMissed int
	}{
		{"hexadecimal, 32", func() string { return hex(32) }, 0},
		{"hexadecimal, 64", func() string { return hex(64) }, 0},
		{"UUID", func() string { return hex(8) + "-" + hex(4) + "-" + hex(4) + "-" + hex(4) + "-" + hex(12) }, 0},
		// Without a separator a random value can read as a name; more characters make it rarer.
		{"letters and digits, 16", func() string { return random(alnum, 16) }, samples * 19 / 100},
		{"letters and digits, 20", func() string { return random(alnum, 20) }, samples * 13 / 100},
		{"letters and digits, 32", func() string { return random(alnum, 32) }, samples * 4 / 100},
		{"letters and digits, 40", func() string { return random(alnum, 40) }, samples * 2 / 100},
		{"small letters and digits, 20", func() string { return random(small, 20) }, samples * 15 / 100},
		{"small letters and digits, 32", func() string { return random(small, 32) }, samples * 2 / 100},
		{"base64, 44", func() string { return random(alnum+"+/", 43) + "=" }, samples * 4 / 100},
	} {
		for form, format := range secretForms {
			rng = rand.New(rand.NewPCG(1, 2)) // the same samples whatever the order of the forms
			missed := 0
			for range samples {
				if !HasWrittenSecret(fmt.Sprintf(format, kind.make())) {
					missed++
				}
			}
			if missed > kind.maxMissed {
				t.Errorf("%s written as %s: missed %d of %d, want at most %d", kind.name, form, missed, samples, kind.maxMissed)
			}
		}
	}
}

// chosenPasswords read as names, or nearly.
var chosenPasswords = []string{
	"Summer2024!", "Passw0rd!", "Welcome123", "hunter2hunter2", "Tr0ub4dor3", "qwerty12345", "Acme-Prod-2023", "Dragonharbor" + "4821",
}

// A password people choose reads as a name. Where the text assigns it, in an environment file
// or between quotes, it is a secret all the same.
func TestHasWrittenSecretFindsChosenPasswordsWhereTheyAreAssigned(t *testing.T) {
	for _, password := range chosenPasswords {
		for _, form := range []string{"environment", "export", "quoted"} {
			if line := fmt.Sprintf(secretForms[form], password); !HasWrittenSecret(line) {
				t.Errorf("%q was not taken for a written secret", line)
			}
		}
		// A reference gives nothing; the text after it and its default are written down.
		for _, format := range []string{
			"API_TOKEN=${PREFIX}%s", "API_TOKEN=${LAB_API_TOKEN:-%s}", "API_TOKEN=${LAB_API_TOKEN:=%s} ./run",
			"API_TOKEN=${LAB_API_TOKEN:-${OLD_API_TOKEN:-%s}}", `password: "${DB_PASSWORD:-%s}"`,
			"API_TOKEN=${LAB_API_TOKEN-%s}", "API_TOKEN=${LAB_API_TOKEN=%s}", "API_TOKEN=${LAB_API_TOKEN+%s}",
			"API_TOKEN=${LAB_API_TOKEN:- %s}", "API_TOKEN=${LAB_API_TOKEN:-'%s'}", `echo "${API_TOKEN:-%s}"`,
			"token: ${API_TOKEN:%s}", "password: ${db.password:%s}", "jwt.secret=${JWT_SECRET:%s}",
			"postgres://app:${DB_PASSWORD:-%s}@db/app", "postgres://${DB_USER:-app}:${DB_PASSWORD-%s}@db/app",
		} {
			if line := fmt.Sprintf(format, password); len(ClassifyWritten(line)) == 0 {
				t.Errorf("%q was not taken for a written secret", line)
			}
		}
	}
}

// Without quotes and without the name of the file, a line of configuration can be a line of code. A
// password of words and a number is none, wherever it stands.
func TestHasWrittenSecretFindsAPasswordOfWordsAndANumber(t *testing.T) {
	for _, format := range []string{
		"  password: %s\n", "      DB_PASSWORD: %s\n", "spring.datasource.password=%s\n", "password = %s\n",
		"auth:\n  password: %s\n", "auth: {password: %s}\n", "API_KEY=\nDB_PASSWORD=%s\n",
		"Server=db;User Id=app;Password=%s;\n", "Auth=Sql,Password=%s,Encrypt=true\n", "jdbc:x://db/app?user=app&password=%s\n",
	} {
		for _, password := range []string{"Welcome123", "qwerty12345", "Dragonharbor" + "4821"} {
			if line := fmt.Sprintf(format, password); !HasWrittenSecret(line) {
				t.Errorf("%q was not taken for a written secret", line)
			}
		}
	}
}

// A password is found with something else beside it: a setting after it, another key before it, a
// reference whose name says more than the key does.
func TestAWrittenPasswordIsFoundBesideSomethingElse(t *testing.T) {
	for _, format := range []string{
		"DB_PASSWORD=%s;URL=https://db.example.test/app\n", "DB_PASSWORD=%s&host=https://db.example.test\n",
		"password=%s;url=https://db.example.test\n", "AUTH=basic;password=\"%s\";url=https://db.example.test\n",
		"${A_TOKEN:-x}/${B_PASSWORD:-%s}", "secret=a;b=${DB_PASSWORD:-%s}", "auth: ${DB_PASSWORD:-%s}", "api_secret: ${DB_PASSWORD-%s}",
	} {
		passwords := []string{"Welcome123", "Dragonharbor" + "4821"}
		if strings.Contains(format, "${") {
			passwords = append(passwords, "correct-horse-9-battery")
		}
		for _, password := range passwords {
			if line := fmt.Sprintf(format, password); !HasWrittenSecret(line) {
				t.Errorf("%q was not taken for a written secret", line)
			}
		}
	}
	// The key of the second secret ends the value of the first one.
	first, second := "a8Kd93Lq"+"0ZxP72Wm", "Dragonharbor"+"4821"
	got, n := RedactWrittenCredentials(`login auth=` + first + `,password="` + second + `" ok`)
	if n != 2 || strings.Contains(got, first) || strings.Contains(got, second) || !strings.HasSuffix(got, `" ok`) {
		t.Errorf("two secrets on a line: %d redacted, %q", n, got)
	}
}

// The key of an authenticator stands in an address whose scheme ends like a sensitive key.
func TestTheSecretOfAnAuthenticatorAddressIsFound(t *testing.T) {
	const seed = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" // the example of RFC 6238
	for _, format := range []string{
		"otpauth://totp/Acme:alice@acme.test?secret=%s&issuer=Acme", "otpauth://totp/Acme:alice?issuer=Acme&secret=%s\n",
		"otpauth://totp/Acme:alice?algorithm=SHA1&digits=6&secret=%s", "otpauth://hotp/Acme:alice?secret=%s&counter=1",
		`{"uri":"otpauth://totp/Acme:alice?secret=%s&issuer=Acme"}`, "OTP_URI=otpauth://totp/Acme:alice?secret=%s\n",
		"OTP_SECRET=otpauth://totp/Acme:alice?algorithm=SHA1&secret=%s\n",
	} {
		line := strings.Replace(format, "%s", seed, 1)
		if !HasWrittenSecret(line) || len(ClassifyWrittenFile("config/app.env", line)) == 0 {
			t.Errorf("%q was not taken for a written secret", line)
		}
		if got, n := RedactWrittenCredentials(line); n == 0 || strings.Contains(got, seed) {
			t.Errorf("%q: %d redacted, %q", line, n, got)
		}
		for _, reference := range []string{"${TOTP_SECRET_2}", "{secret2}", "%s", ""} {
			if line := strings.Replace(format, "%s", reference, 1); HasWrittenSecret(line) {
				t.Errorf("%q was taken for a written secret", line)
			}
		}
	}
}

// A generated password can hold any character. The catalog's own rule finds about 85 of 100 of these.
// What is missed begins like a reference or a list, or has a quote or a mark such as & among its first
// characters.
func TestWrittenPasswordsOfAnyCharacterAreFound(t *testing.T) {
	const samples = 500
	for format, atLeast := range map[string]struct{ text, file int }{ // of 100
		"DB_PASSWORD=%s\n":                  {75, 75},
		"DB_PASSWORD=\"%s\"\n":              {65, 65},
		"  password: %s\n":                  {60, 70},
		"  password: \"%s\"\n":              {65, 65},
		"spring.datasource.password=%s\n":   {60, 70},
		"  token: %s\n":                     {60, 70},
		"  password: $2b$12$KIXQx0dZ1k8o%s": {95, 95}, // a hash
	} {
		rng := rand.New(rand.NewPCG(1, 2))
		text, file := 0, 0
		for range samples {
			value := make([]byte, 24)
			for i := range value {
				value[i] = byte('!' + rng.IntN('~'-'!'+1))
			}
			line := fmt.Sprintf(format, value)
			if HasWrittenSecret(line) {
				text++
			}
			if len(ClassifyWrittenFile("deploy/values.yaml", line)) > 0 {
				file++
			}
		}
		if text*100 < atLeast.text*samples || file*100 < atLeast.file*samples {
			t.Errorf("%q: found %d of %d, and %d in a configuration file; want %d%% and %d%%", format, text, samples, file, atLeast.text, atLeast.file)
		}
	}
}

// A configuration file holds no code: what would read as a name or a call elsewhere is the value.
func TestClassifyWrittenFileTakesConfigurationLiterally(t *testing.T) {
	passwords := append([]string{"correct-horse-9-battery", "x(y)kJ4#[zz", "acme-prod-2023"}, chosenPasswords...)
	for _, path := range []string{"values.yaml", "deploy/compose.yml", ".env", "app/.env.production", "application.properties", "etc/APP.INI", "a/b.json", "x.tfvars"} {
		for _, password := range passwords {
			for _, format := range []string{"password: %s\n", "  db_password: %s\n", "auth:\n  password: %s\n", "password = %s\n"} {
				if line := fmt.Sprintf(format, password); len(ClassifyWrittenFile(path, line)) == 0 {
					t.Errorf("%s: %q was not taken for a written secret", path, line)
				}
			}
		}
	}
	for _, format := range []string{"api_key: %s\n", "token: %s\n", "jwt.secret=%s\n", `"apiKey": "%s"`} {
		line := fmt.Sprintf(format, "Dragonharbor"+"4821")
		if len(ClassifyWrittenFile("values.yaml", line)) == 0 {
			t.Errorf("%q was not taken for a written secret", line)
		}
		if hits := ClassifyWrittenFile("main.go", line); len(hits) != len(ClassifyWritten(line)) {
			t.Errorf("%q in a source file: %v", line, hits)
		}
	}
	// What a configuration names, encrypts or leaves open is no secret.
	for _, line := range []string{
		"secret: " + "db-credentials-v2", "secret: " + "k8s/prod/db2", "secret: " + "arn:aws:secretsmanager:eu-west-1:123456789012:secret:prod/db2",
		"apiKey: " + "ENC[AES256_GCM,data:Tr7o1abc,iv:1abc=,aad:No=,tag:k2abc==,type:str]", "password: " + "ENC(G6N718UuyPE5bHyWKyuLQSm02auQPUtm)",
		"password: '" + "{cipher}FKSAJDFGYOS8F7GLHAKERGFHLSAJ2'", "credential: " + "vault:secret/data/db2#password",
		"password: " + "!Sub \"${DbSecret2}\"", "password: " + "*db_password2", "password: \"" + "{{vault_db_password_2}}\"",
		"POSTGRES_PASSWORD: ${" + "POSTGRES_PASSWORD:?set-it-in-env2}", "POSTGRES_PASSWORD: ${" + "POSTGRES_PASSWORD:-changeme123}",
		"token: ${" + "{secrets.NPM_TOKEN_2}}", "password: " + "$CI_REGISTRY_PASSWORD_2", "secret: ${" + "ssm:/prod/db2/password}", "password: " + "#see-vault-2",
		"DATABASE_URL: postgres://${DB_USER:-app}:${DB_PASSWORD:-app}@db:5432/app", "DATABASE_URL: postgres://app:${DB_PASSWORD:?missing}@db/app",
		"DATABASE_URL: postgres://${DB_USER:-app}@db/app", "\"auth-token\": \"" + "npm:auth-token2@4.1.3\"", "auth: " + "basic-auth-v2",
		"OPENAI_API_KEY=\n" + "S3_BUCKET2=uploads-2026", "auth:\n  " + "enablePostgresUser2: true",
	} {
		if len(Classify(line)) == 0 {
			t.Errorf("%q does not match the catalog, so it proves nothing here", line)
		}
		if hits := ClassifyWrittenFile("deploy/values.yaml", line); len(hits) != 0 {
			t.Errorf("%q: %v", line, hits)
		}
	}
}

// One model call can hold millions of references. A judgment that calls itself for each one ends
// the server: a stack that is full cannot be recovered.
func TestHasWrittenSecretReadsALongRunOfReferences(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(16 << 20)) // a short run is then enough to fill it
	run := strings.Repeat("${}", 1<<18)
	if HasWrittenSecret("token=" + run) {
		t.Error("references alone were taken for a written secret")
	}
	if !HasWrittenSecret("API_TOKEN=" + run + "hunter2" + "hunter2") {
		t.Error("a secret after a long run of references was missed")
	}
}

// One model call can bring megabytes. A rule that reads the same text again for each match, value or
// reference holds a core for hours, and nothing cancels it.
func TestALongTextIsNotReadAgainForEachMatch(t *testing.T) {
	for name, text := range map[string]string{
		"a key with a run of spaces and many defaults": "token=" + strings.Repeat(" ", 1<<20) + strings.Repeat("${:-}", 1<<18),
		"many keys, each after a long name":            strings.Repeat(strings.Repeat("a", 200)+"token=aaaa;", 1<<12),
		"many keys in one value":                       strings.Repeat("{password:", 1<<16),
		"many quotes that stay open":                   strings.Repeat(`token="aaaa&`, 1<<16),
		"many quotes in one value":                     strings.Repeat(`token="aaaa\"`, 1<<16),
		"many references that stay open":               "token=" + strings.Repeat("${A:-", 1<<17),
		"many keys, each before an open reference":     "x;" + strings.Repeat("token=${A:-;", 1<<16),
		"many references with a sensitive name":        strings.Repeat("${A_TOKEN:-x}", 1<<16),
		"many references in the user of a URL":         "x://" + strings.Repeat("${A}b", 1<<17) + ":" + strings.Repeat("${A:-b}", 1<<16) + "@db",
		"many OpenAI keys joined":                      strings.Repeat("sk-"+strings.Repeat("a1", 10)+"-", 1<<14),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				ClassifyWritten(text)
				ClassifyWrittenFile("values.yaml", text)
				RedactWrittenCredentials(text)
				RedactCredentials(text)
			}()
			select {
			case <-done:
			case <-time.After(4 * time.Minute):
				t.Fatalf("still reading %d KiB after four minutes", len(text)>>10)
			}
		})
	}
}

func TestIsWrittenSecretTakesAnEmptyValue(t *testing.T) {
	for _, key := range []string{"API_KEY=", `password: "`} {
		if IsWrittenSecret(key, "") {
			t.Errorf("nothing after %q was taken for a written secret", key)
		}
	}
}
