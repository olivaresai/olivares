// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestOllamaStatePersistenceAndRestartCoverage(t *testing.T) {
	t.Run("remember, read, and forget round-trip", func(t *testing.T) {
		dir := t.TempDir()
		stateFile := filepath.Join(dir, "ollama", "started.json")
		tenant := model.NewTenantID()

		m := &Module{ctx: context.Background()}
		m.UseOllama(OllamaConfig{
			StateFile: stateFile,
			ModelsDir: filepath.Join(dir, "models"),
			HomeDir:   filepath.Join(dir, "home"),
			Getenv:    func(string) string { return "" },
		})

		// Missing state file returns (zero, false, nil).
		if _, ok, err := m.rememberedOllama(); err != nil || ok {
			t.Fatalf("missing state file: ok=%v err=%v, want false, nil", ok, err)
		}

		// Remember a native start.
		if err := m.rememberOllama(tenant, "admin@example.test", false, "", "", false); err != nil {
			t.Fatalf("rememberOllama native: %v", err)
		}
		got, ok, err := m.rememberedOllama()
		if err != nil || !ok {
			t.Fatalf("rememberedOllama native: ok=%v err=%v", ok, err)
		}
		if got.TenantID != tenant.String() || got.StartedBy != "admin@example.test" || got.Container || got.StartedAt == "" {
			t.Fatalf("unexpected native record: %+v", got)
		}

		// Remember a container start overwrites the file with container metadata.
		if err := m.rememberOllama(model.TenantID(""), "ops@example.test", true, "podman", "ollama/ollama:0.5", true); err != nil {
			t.Fatalf("rememberOllama container: %v", err)
		}
		got, ok, err = m.rememberedOllama()
		if err != nil || !ok {
			t.Fatalf("rememberedOllama container: ok=%v err=%v", ok, err)
		}
		if !got.Container || got.Runtime != "podman" || got.Image != "ollama/ollama:0.5" || !got.SELinux || got.TenantID != "" {
			t.Fatalf("unexpected container record: %+v", got)
		}

		// Forget removes the file and is idempotent.
		if err := m.forgetOllama(); err != nil {
			t.Fatalf("forgetOllama: %v", err)
		}
		if err := m.forgetOllama(); err != nil {
			t.Fatalf("second forgetOllama: %v", err)
		}
		if _, ok, err := m.rememberedOllama(); err != nil || ok {
			t.Fatalf("after forget: ok=%v err=%v, want false, nil", ok, err)
		}
	})

	t.Run("empty StateFile is a no-op for remember, read, write, and forget", func(t *testing.T) {
		m := &Module{ctx: context.Background()}
		m.UseOllama(OllamaConfig{})

		if err := m.rememberOllama(model.NewTenantID(), "user", false, "", "", false); err != nil {
			t.Fatalf("rememberOllama empty StateFile: %v", err)
		}
		if err := m.writeRememberedOllama(ollamaRemembered{StartedBy: "user"}); err != nil {
			t.Fatalf("writeRememberedOllama empty StateFile: %v", err)
		}
		if _, ok, err := m.rememberedOllama(); err != nil || ok {
			t.Fatalf("rememberedOllama empty StateFile: ok=%v err=%v", ok, err)
		}
		if err := m.forgetOllama(); err != nil {
			t.Fatalf("forgetOllama empty StateFile: %v", err)
		}
	})

	t.Run("RestartOllama failure and guard paths", func(t *testing.T) {
		noopAudit := func(context.Context, model.AuditDraft) error { return nil }
		failAudit := func(context.Context, model.AuditDraft) error { return errors.New("audit down") }

		cases := []struct {
			name        string
			readOnly    bool
			audit       func(context.Context, model.AuditDraft) error
			resolveProg func(string) string
			rawFile     string
			wantState   string
			wantMsgSub  string
		}{
			{
				name:      "readOnly skips restart",
				readOnly:  true,
				audit:     noopAudit,
				rawFile:   `{"started_by":"admin"}`,
				wantState: "",
			},
			{
				name:      "missing state file stays quiet",
				audit:     noopAudit,
				wantState: "",
			},
			{
				name:       "corrupt state file records failure",
				audit:      noopAudit,
				rawFile:    `{not-json`,
				wantState:  ollamaFailed,
				wantMsgSub: "start record cannot be read",
			},
			{
				name:       "cleanup-only record reports unproven removal",
				audit:      noopAudit,
				rawFile:    `{"cleanup_only":true}`,
				wantState:  ollamaFailed,
				wantMsgSub: "could not prove that its container was removed",
			},
			{
				name:       "invalid tenant ID fails restart",
				audit:      noopAudit,
				rawFile:    `{"tenant_id":"not-a-valid-uuid","started_by":"admin"}`,
				wantState:  ollamaFailed,
				wantMsgSub: "tenant cannot be read",
			},
			{
				name:       "missing native program fails restart",
				audit:      noopAudit,
				rawFile:    `{"started_by":"admin","started_at":"2026-10-01T00:00:00Z"}`,
				wantState:  ollamaFailed,
				wantMsgSub: "installed program is gone",
			},
			{
				name:        "audit write failure refuses restart",
				audit:       failAudit,
				resolveProg: func(string) string { return "/usr/local/bin/ollama" },
				rawFile:     `{"started_by":"admin","started_at":"2026-10-01T00:00:00Z"}`,
				wantState:   ollamaFailed,
				wantMsgSub:  "audit record could not be written",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				stateFile := filepath.Join(dir, "ollama.json")
				if tc.rawFile != "" {
					if err := os.WriteFile(stateFile, []byte(tc.rawFile), 0o600); err != nil {
						t.Fatalf("write state file: %v", err)
					}
				}
				m := &Module{
					ctx:            context.Background(),
					readOnly:       tc.readOnly,
					resolveProgram: tc.resolveProg,
				}
				m.UseOllama(OllamaConfig{
					Addr:      "127.0.0.1:11434",
					ModelsDir: filepath.Join(dir, "models"),
					HomeDir:   filepath.Join(dir, "home"),
					StateFile: stateFile,
					Audit:     tc.audit,
					Getenv:    func(string) string { return "" },
				})

				m.RestartOllama()

				m.mu.Lock()
				gotState := m.ollama.state
				gotMsg := m.ollama.message
				gotRuntime := m.ollama.runtime
				m.mu.Unlock()

				if gotState != tc.wantState {
					t.Fatalf("state = %q, want %q (message=%q)", gotState, tc.wantState, gotMsg)
				}
				if gotRuntime != "" {
					t.Fatalf("runtime = %q, want empty", gotRuntime)
				}
				if tc.wantMsgSub != "" && !strings.Contains(gotMsg, tc.wantMsgSub) {
					t.Fatalf("message %q does not contain %q", gotMsg, tc.wantMsgSub)
				}
			})
		}
	})
}
