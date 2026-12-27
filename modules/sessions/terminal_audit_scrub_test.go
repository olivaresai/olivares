// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestScrubTerminalCommandLine(t *testing.T) {
	ghToken := "ghp_" + strings.Repeat("a1b2c3", 6)
	anthropicKey := "sk-ant-" + strings.Repeat("k9m2", 6)
	awsKey := "AKIA" + strings.Repeat("9Z8Y", 4)
	jwtTok := "eyJ" + "hbGciOiJIUzI1NiJ9." + "eyJzdWIiOiIxMjM0NTY3ODkwIn0." + "SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"

	cases := []struct {
		name        string
		in          string
		mustNotHave []string
		mustHave    []string
	}{
		{
			name:        "github api key in echo",
			in:          "echo " + ghToken,
			mustNotHave: []string{ghToken},
			mustHave:    []string{"echo ", "[REDACTED:"},
		},
		{
			name:        "anthropic and aws keys",
			in:          "tool --region us-east-1 " + anthropicKey + " " + awsKey,
			mustNotHave: []string{anthropicKey, awsKey},
			mustHave:    []string{"tool --region us-east-1", "[REDACTED:"},
		},
		{
			name:        "jwt token",
			in:          "curl -s https://api.example.com/v1 -H 'Authorization: Bearer " + jwtTok + "'",
			mustNotHave: []string{jwtTok},
			mustHave:    []string{"curl -s https://api.example.com/v1", "Authorization: Bearer [REDACTED:"},
		},
		{
			name:        "short bearer header token",
			in:          "curl -H \"Authorization: " + "Bearer " + "tok98765\" https://api.example.com/health",
			mustNotHave: []string{"tok98765"},
			mustHave:    []string{"curl -H", "Authorization: Bearer [REDACTED:bearer-token]", "https://api.example.com/health"},
		},
		{
			name:        "basic auth header",
			in:          "curl -H \"Authorization: " + "Basic " + "dXNlcjpzZWNyZXQ=\" https://api.example.com/v1",
			mustNotHave: []string{"dXNlcjpzZWNyZXQ="},
			mustHave:    []string{"Authorization: Basic [REDACTED:authorization]", "https://api.example.com/v1"},
		},
		{
			name:        "inline env secret unquoted",
			in:          "API_KEY=supersecretval99 MY_TOKEN=tok4242 ./deploy.sh --env prod",
			mustNotHave: []string{"supersecretval99", "tok4242"},
			mustHave:    []string{"API_KEY=[REDACTED:cli-secret]", "MY_TOKEN=[REDACTED:cli-secret]", "./deploy.sh --env prod"},
		},
		{
			name:        "export quoted secret with spaces",
			in:          `export DB_PASSWORD="my secret pass phrase" && psql -h db.internal`,
			mustNotHave: []string{"my secret pass phrase", "my secret", "pass phrase"},
			mustHave:    []string{"export DB_PASSWORD=[REDACTED:cli-secret]", "&& psql -h db.internal"},
		},
		{
			name:        "url credentials user pass and query secret",
			in:          "curl https://alice:hunter2secret@api.example.com/v1/items?api_key=k_secret_99&page=2",
			mustNotHave: []string{"alice:hunter2secret", "hunter2secret", "k_secret_99"},
			mustHave:    []string{"https://[REDACTED:url-userinfo]@api.example.com/v1/items?", "api_key=[REDACTED:url-query-secret]", "page=2"},
		},
		{
			name:        "https single token userinfo",
			in:          "git clone https://opaque_pat_value@github.com/olivaresai/demo.git",
			mustNotHave: []string{"opaque_pat_value"},
			mustHave:    []string{"git clone https://[REDACTED:url-userinfo]@github.com/olivaresai/demo.git"},
		},
		{
			name:        "postgres dsn user pass",
			in:          "psql postgres://appuser:s3cr3tpass@10.0.0.5:5432/appdb",
			mustNotHave: []string{"s3cr3tpass"},
			mustHave:    []string{"psql postgres://[REDACTED:url-userinfo]@10.0.0.5:5432/appdb"},
		},
		{
			name:        "cli token and password flags separated by space",
			in:          `mycli --token tok_live_abc123 --password "pass with spaces" --env staging`,
			mustNotHave: []string{"tok_live_abc123", "pass with spaces"},
			mustHave:    []string{"mycli --token [REDACTED:cli-secret] --password [REDACTED:cli-secret] --env staging"},
		},
		{
			name:        "cli token and api-key flags with equals",
			in:          "mycli --token=tok_eq_123 --api-key='k_eq_456' list",
			mustNotHave: []string{"tok_eq_123", "k_eq_456"},
			mustHave:    []string{"mycli --token=[REDACTED:cli-secret] --api-key=[REDACTED:cli-secret] list"},
		},
		{
			name:        "curl user flag with password",
			in:          "curl " + "-u " + "admin:" + "s3cr3tpw https://service.local/api",
			mustNotHave: []string{"s3cr3tpw", "admin:s3cr3tpw"},
			mustHave:    []string{"curl -u [REDACTED:cli-secret] https://service.local/api"},
		},
		{
			name:        "curl user flag inline attached and equals",
			in:          "curl " + "-u" + "admin:" + "pw123 " + "--user=" + "bob:" + "pw456 https://service.local/api",
			mustNotHave: []string{"pw123", "pw456"},
			mustHave:    []string{"-u[REDACTED:cli-secret]", "--user=[REDACTED:cli-secret]"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scrubTerminalCommandLine(tc.in)
			for _, bad := range tc.mustNotHave {
				if strings.Contains(got, bad) {
					t.Errorf("scrubTerminalCommandLine leaked %q in %q", bad, got)
				}
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(got, want) {
					t.Errorf("scrubTerminalCommandLine = %q, want substring %q", got, want)
				}
			}
			// Idempotence: scrubbing a scrubbed line must produce the exact same string.
			if twice := scrubTerminalCommandLine(got); twice != got {
				t.Errorf("not idempotent:\n once:  %q\n twice: %q", got, twice)
			}
		})
	}
}

func TestScrubTerminalCommandLinePreservesBenignCommands(t *testing.T) {
	benign := []string{
		"ls -la /workspace",
		"git status -sb",
		"git clone ssh://git@github.com/olivaresai/demo.git",
		"mkdir -p build/output",
		"ssh -p 2222 deploy@10.0.0.10",
		"curl -u alice https://api.example.com/v1?page=1&limit=25",
		"openssl x509 --key-file /etc/ssl/tls.key -noout -subject",
		"TLS_KEY_PATH=/etc/ssl/tls.key AUTH_MODE=oidc ./server --token-url https://idp.example.com/token",
		"gh auth login --with-token < /run/secrets/gh.token",
		"echo one-$((1+1))",
		// A one-letter flag of a program where it is not a secret.
		"sudo mkdir -p /srv/data && cd /srv/data",
		"ssh login -p 2222",
		"scp -P 2222 out.tar deploy@10.0.0.10:/srv",
		"rsync -a -p src/ dst/",
		"psql -h db.internal -p 5432 -U app",
		"docker run -d --name mongo -p 27017:27017 mongo",
		"docker exec -it db ls -p",
		"iptables -A INPUT -p tcp --dport 22 -j ACCEPT",
		"claude -p 'say hello'",
		"gh auth login -p https",
		"mysql -u root -p shop",
		"redis-cli -h 10.0.0.5 -p 6379 ping",
		"redis-benchmark -p 6379 -P 16",
		"mytool -parallel=4 -print -port 80",
		"smbclient -U alice //nas/share",
		"find . -name '*.go' -print | xargs grep -p x",
	}
	for _, cmd := range benign {
		if got := scrubTerminalCommandLine(cmd); got != cmd {
			t.Errorf("benign command changed:\n in:  %q\n out: %q", cmd, got)
		}
	}
}

// A password in a one-letter flag stays out of the ledger, by what the program says of the flag.
func TestScrubTerminalCommandLineHidesOneLetterFlagSecrets(t *testing.T) {
	const pw = "hunter2"
	const mark = "[REDACTED:cli-secret]"
	for in, want := range map[string]string{
		"sshpass -p hunter2 ssh -p 2222 ana@10.0.0.10":           "sshpass -p " + mark + " ssh -p 2222 ana@10.0.0.10",
		"sshpass -phunter2 scp -P 22 a b:":                       "sshpass -p" + mark + " scp -P 22 a b:",
		"mysql -u root -phunter2 shop":                           "mysql -u root -p" + mark + " shop",
		"mysql -h test -u git -p'hunter2 x' shop":                "mysql -h test -u git -p" + mark + " shop",
		`mysql "-phunter2" shop`:                                 "mysql -p" + mark + " shop",
		"mysql shop < dump.sql -phunter2":                        "mysql shop < dump.sql -p" + mark,
		"mysqldump shop 2>&1 -phunter2 | gzip > a.gz":            "mysqldump shop 2>&1 -p" + mark + " | gzip > a.gz",
		"MYSQL_HOME=/opt/x sudo -u ana /usr/bin/mysql -phunter2": "MYSQL_HOME=/opt/x sudo -u ana /usr/bin/mysql -p" + mark,
		"mkdir -p a; mysql -phunter2":                            "mkdir -p a; mysql -p" + mark,
		"docker exec -it db mongosh -u root -p hunter2":          "docker exec -it db mongosh -u root -p " + mark,
		"docker login -u ana -p hunter2 registry.local":          "docker login -u ana -p " + mark + " registry.local",
		"redis-cli -h test -a hunter2 ping":                      "redis-cli -h test -a " + mark + " ping",
		"redis-cli -a 'hunter2 x' ping":                          "redis-cli -a " + mark + " ping",
		"curl -sSu ana:hunter2 https://service.local":            "curl -sSu " + mark + " https://service.local",
		"curl -U ana:hunter2 -x proxy:3128 https://a.local":      "curl -U " + mark + " -x proxy:3128 https://a.local",
		"lftp -u ana,hunter2 sftp://files.local":                 "lftp -u " + mark + " sftp://files.local",
		"smbclient -U ana%hunter2 //nas/share":                   "smbclient -U " + mark + " //nas/share",
		"ldapsearch -x -D cn=admin -w hunter2 -b dc=x":           "ldapsearch -x -D cn=admin -w " + mark + " -b dc=x",
		"zip -P hunter2 -r a.zip dir":                            "zip -P " + mark + " -r a.zip dir",
		"7z x -phunter2 a.7z":                                    "7z x -p" + mark + " a.7z",
		"ssh-keygen -t ed25519 -N hunter2 -f key":                "ssh-keygen -t ed25519 -N " + mark + " -f key",
		"openssl enc -aes-256-cbc -k hunter2 -in a":              "openssl enc -aes-256-cbc -k " + mark + " -in a",
		"openssl rsa -in a.pem -passin pass:hunter2":             "openssl rsa -in a.pem -passin pass:" + mark,
		`ssh -p 22 db "mysql -phunter2 -e 'select 1'"`:           `ssh -p 22 db "mysql -p` + mark + ` -e 'select 1'"`,
		"docker exec db sh -c 'redis-cli -a hunter2 ping'":       "docker exec db sh -c 'redis-cli -a " + mark + " ping'",
		// A program that is not known: hidden rather than guessed.
		"./tool -p hunter2 run":           "./tool -p " + mark + " run",
		"./tool -phunter2 run":            "./tool -p" + mark + " run",
		"./tool -p=hunter2 run":           "./tool -p=" + mark + " run",
		"sshpass -p hunter2 ./tool -P 22": "sshpass -p " + mark + " ./tool -P " + mark,
		// A long flag with one dash that starts as -p, -a or -P does.
		"./tool -private-key hunter2 run":           "./tool -p" + mark + " " + mark + " run",
		"./tool -private-token hunter2 run":         "./tool -p" + mark + " " + mark + " run",
		"./tool -personal-access-token hunter2 run": "./tool -p" + mark + " " + mark + " run",
		"./tool -pwd hunter2 run":                   "./tool -p" + mark + " " + mark + " run",
		"./tool -Password hunter2 run":              "./tool -P" + mark + " " + mark + " run",
		"./tool -password hunter2 run":              "./tool -password " + mark + " run",
		"mysql -password hunter2 shop":              "mysql -p" + mark + " " + mark + " shop",
		"docker login -password hunter2 r.local":    "docker login -p" + mark + " " + mark + " r.local",
		"mongosh -password hunter2 shop":            "mongosh -p" + mark + " " + mark + " shop",
		"twine upload -password hunter2 dist/a":     "twine upload -p" + mark + " " + mark + " dist/a",
		"useradd -password hunter2 ana":             "useradd -p" + mark + " " + mark + " ana",
		"sshpass -password hunter2 ssh ana@db":      "sshpass -p" + mark + " " + mark + " ssh ana@db",
		"redis-cli -auth hunter2 ping":              "redis-cli -a" + mark + " " + mark + " ping",
		"sqlcmd -Password hunter2 -S db":            "sqlcmd -P" + mark + " " + mark + " -S db",
		// A quoted value that starts with a dash is a value.
		`./tool -private-key "-hunter2" run`:        "./tool -p" + mark + " " + mark + " run",
		"./tool -private-token '-hunter2' run":      "./tool -p" + mark + " " + mark + " run",
		`./tool -pwd "-hunter2" run`:                "./tool -p" + mark + " " + mark + " run",
		`./tool -p "-hunter2" run`:                  "./tool -p " + mark + " run",
		"mysql -password '-hunter2' shop":           "mysql -p" + mark + " " + mark + " shop",
		`docker login -password "-hunter2" r.local`: "docker login -p" + mark + " " + mark + " r.local",
		`redis-cli -auth "-hunter2" ping`:           "redis-cli -a" + mark + " " + mark + " ping",
		// A flag right after a password flag that got no value: both readings are hidden.
		"mongosh -u root -p --password hunter2":             "mongosh -u root -p " + mark + " " + mark,
		"mongosh -u root -p --user ana:hunter2":             "mongosh -u root -p " + mark + " " + mark,
		"redis-cli -a --pass hunter2 ping":                  "redis-cli -a " + mark + " " + mark + " ping",
		"docker login -u ana -p --password hunter2 r.local": "docker login -u ana -p " + mark + " " + mark + " r.local",
		// A user and its password with another separator than the program's own.
		"lftp -u ana:hunter2 sftp://files.local": "lftp -u " + mark + " sftp://files.local",
		// A header inside a quoted command, and what follows it.
		`ssh db "curl -H \"Authorization: Token hunter2\" http://a.local/api"`:              `ssh db "curl -H \"Authorization: Token [REDACTED:authorization]\" http://a.local/api"`,
		`bash -c "curl -H \"Authorization: Basic hunter2\" http://a.local"`:                 `bash -c "curl -H \"Authorization: Basic [REDACTED:authorization]\" http://a.local"`,
		`su -c "curl -H \"Authorization: ApiKey hunter2\" http://a.local" ana`:              `su -c "curl -H \"Authorization: ApiKey [REDACTED:authorization]\" http://a.local" ana`,
		`watch "curl -H 'Authorization: Bearer hunter2' http://a.local"`:                    `watch "curl -H 'Authorization: Bearer [REDACTED:bearer-token]' http://a.local"`,
		`ssh db "curl -H \"Authorization: Token hunter2\" http://a.local; mysql -phunter2"`: `ssh db "curl -H \"Authorization: Token [REDACTED:authorization]\" http://a.local; mysql -p` + mark + `"`,
	} {
		got := scrubTerminalCommandLine(in)
		if got != want || strings.Contains(got, pw) {
			t.Errorf("scrubTerminalCommandLine(%q)\n got:  %q\n want: %q", in, got, want)
		}
		if twice := scrubTerminalCommandLine(got); twice != got {
			t.Errorf("not idempotent:\n once:  %q\n twice: %q", got, twice)
		}
	}
}

type captureAuditLog struct {
	store.AuditLog
	drafts []model.AuditDraft
}

func (l *captureAuditLog) Append(_ context.Context, d model.AuditDraft) (model.AuditEvent, error) {
	l.drafts = append(l.drafts, d)
	return model.AuditEvent{Seq: int64(len(l.drafts))}, nil
}

type captureAuditScope struct {
	store.Scope
	audit *captureAuditLog
}

func (s captureAuditScope) Audit() store.AuditLog { return s.audit }

type captureAuditData struct {
	audit *captureAuditLog
}

func (d *captureAuditData) View(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	return fn(captureAuditScope{audit: d.audit})
}

func (d *captureAuditData) Mutate(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	return fn(captureAuditScope{audit: d.audit})
}

func TestSealTerminalScrubsSecretsBeforeLedgerCommit(t *testing.T) {
	log := &captureAuditLog{}
	m := &Module{Dependencies: &Dependencies{Data: &captureAuditData{audit: log}}}
	term := &terminal{
		id:        "term-1",
		tenant:    model.NewTenantID(),
		folderID:  model.NewID(),
		folderRef: "ws-1",
		who:       terminalWho{Actor: "user:u1", Kind: "user"},
	}

	rawSecret := "super_secret_token_987654"
	rawCmd := "export API_TOKEN=" + rawSecret + " && curl --password mypass123 https://api.example.com"
	if err := m.sealTerminal(context.Background(), term, "command", terminalLineInput{line: rawCmd}, nil); err != nil {
		t.Fatalf("sealTerminal: %v", err)
	}
	if len(log.drafts) != 1 {
		t.Fatalf("drafts = %d, want 1", len(log.drafts))
	}
	draft := log.drafts[0]
	line, _ := draft.Meta["line"].(string)
	if strings.Contains(line, rawSecret) || strings.Contains(line, "mypass123") {
		t.Fatalf("audit ledger meta[line] leaked raw secret: %q", line)
	}
	if redacted, _ := draft.Meta["redacted"].(bool); !redacted {
		t.Errorf("audit ledger meta[redacted] = %v, want true", draft.Meta["redacted"])
	}
	// Payload hash must commit to the scrubbed line, not the raw secret line.
	rawHash := terminalPayloadHash(terminalLineInput{ref: term.folderRef, terminal: term.id, line: rawCmd})
	if bytes.Equal(draft.PayloadHash, rawHash[:]) {
		t.Error("audit payload hash committed to raw unredacted command")
	}
	scrubbedHash := terminalPayloadHash(terminalLineInput{ref: term.folderRef, terminal: term.id, line: line})
	if !bytes.Equal(draft.PayloadHash, scrubbedHash[:]) {
		t.Error("audit payload hash does not match scrubbed line")
	}

	// Secret located across the truncation boundary must be scrubbed BEFORE truncation.
	tailSecret := "tail_secret_value_xyz"
	longCmd := strings.Repeat("a", terminalMaxLineBytes-12) + " --token " + tailSecret
	if err := m.sealTerminal(context.Background(), term, "command", terminalLineInput{line: longCmd}, nil); err != nil {
		t.Fatalf("sealTerminal long: %v", err)
	}
	longDraft := log.drafts[1]
	longLine, _ := longDraft.Meta["line"].(string)
	if strings.Contains(longLine, "tail_secret") {
		t.Fatalf("truncated audit line leaked secret prefix: %q", longLine[len(longLine)-40:])
	}
	if trunc, _ := longDraft.Meta["truncated"].(bool); !trunc {
		t.Errorf("long line meta[truncated] = %v, want true", longDraft.Meta["truncated"])
	}

	// Benign command must remain untouched and omit meta["redacted"].
	benignCmd := "git status -sb"
	if err := m.sealTerminal(context.Background(), term, "command", terminalLineInput{line: benignCmd}, nil); err != nil {
		t.Fatalf("sealTerminal benign: %v", err)
	}
	benignDraft := log.drafts[2]
	if got, _ := benignDraft.Meta["line"].(string); got != benignCmd {
		t.Errorf("benign line = %q, want %q", got, benignCmd)
	}
	if _, exists := benignDraft.Meta["redacted"]; exists {
		t.Errorf("benign command should not set meta[redacted], got %v", benignDraft.Meta["redacted"])
	}

	// Hidden password prompt must stay withheld with no line field.
	if err := m.sealTerminal(context.Background(), term, "command", terminalLineInput{hidden: true}, nil); err != nil {
		t.Fatalf("sealTerminal hidden: %v", err)
	}
	hiddenDraft := log.drafts[3]
	if _, exists := hiddenDraft.Meta["line"]; exists {
		t.Errorf("hidden prompt should not carry meta[line], got %v", hiddenDraft.Meta["line"])
	}
}
