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
	}
	for _, cmd := range benign {
		if got := scrubTerminalCommandLine(cmd); got != cmd {
			t.Errorf("benign command changed:\n in:  %q\n out: %q", cmd, got)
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
