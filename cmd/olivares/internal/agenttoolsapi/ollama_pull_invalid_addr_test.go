// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestValidateOllamaAddr(t *testing.T) {
	for _, good := range []string{
		"127.0.0.1:11434",
		"[::1]:11434",
		"localhost:11434",
		"127.0.0.1:1",
		"127.0.0.1:65535",
	} {
		if err := validateOllamaAddr(good); err != nil {
			t.Errorf("validateOllamaAddr(%q) = %v, want nil", good, err)
		}
	}

	for _, bad := range []string{
		"",
		"missing-port",
		"127.0.0.1:bad\x7f",
		"bad host:11434",
		"127.0.0.1:11434/evil",
		"user@127.0.0.1:11434",
		"user:pass@127.0.0.1:11434",
		"127.0.0.1:http",
		"127.0.0.1:0",
		"127.0.0.1:65536",
		"127.0.0.1:-1",
		"127.0.0.1:11434?foo=bar",
		"127.0.0.1:11434#frag",
		"0.0.0.0:11434",
		"169.254.169.254:80",
		"192.168.1.5:11434",
		"example.com:11434",
	} {
		if err := validateOllamaAddr(bad); err == nil {
			t.Errorf("validateOllamaAddr(%q) = nil, want error", bad)
		}
	}
}

func TestOllamaInvalidAddrDoesNotPanic(t *testing.T) {
	for _, badAddr := range []string{
		"127.0.0.1:bad\x7f",
		"bad host:11434",
		"missing-port",
		"127.0.0.1:11434/evil",
		"user@127.0.0.1:11434",
		"127.0.0.1:http",
	} {
		t.Run(badAddr, func(t *testing.T) {
			m := &Module{ctx: t.Context()}
			m.UseOllama(OllamaConfig{Addr: badAddr})

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			if m.waitOllamaReady(ctx, 50*time.Millisecond) {
				t.Fatal("waitOllamaReady = true for invalid addr, want false")
			}
			if _, _, err := m.ollamaModels(ctx); err == nil {
				t.Fatal("ollamaModels err = nil for invalid addr, want error")
			}
			if code, _ := m.ollamaDeleteModel(ctx, "qwen2.5:0.5b"); code != http.StatusBadGateway {
				t.Fatalf("ollamaDeleteModel code = %d, want 502", code)
			}

			pullCtx, pullCancel := context.WithTimeout(ctx, 5*time.Second)
			id := model.NewID()
			m.mu.Lock()
			m.ollama.pulls = map[model.ID]*OllamaPull{
				id: {ID: id, Model: "qwen2.5:0.5b", State: "running", cancel: pullCancel},
			}
			m.mu.Unlock()

			m.wg.Add(1)
			go m.runOllamaPull(pullCtx, id, "qwen2.5:0.5b")
			m.wg.Wait()

			m.mu.Lock()
			got := *m.ollama.pulls[id]
			m.mu.Unlock()
			if got.State != "failed" || got.Error == "" {
				t.Fatalf("pull after invalid addr = %+v, want failed with error", got)
			}
		})
	}
}

func TestRunOllamaPullRecoversUnexpectedPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/pull" {
			_, _ = w.Write([]byte(`{"status":"success"}` + "\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	m := &Module{ctx: t.Context()}
	m.UseOllama(OllamaConfig{
		Addr: strings.TrimPrefix(srv.URL, "http://"),
		Register: func(context.Context, auth.Principal, model.TenantID, string) error {
			panic("register exploded")
		},
	})

	pullCtx, pullCancel := context.WithTimeout(t.Context(), 5*time.Second)
	id := model.NewID()
	m.mu.Lock()
	m.ollama.state = ollamaRunning
	m.ollama.ownerTenant = model.TenantID(model.NewID())
	m.ollama.pulls = map[model.ID]*OllamaPull{
		id: {ID: id, Model: "qwen2.5:0.5b", State: "running", cancel: pullCancel},
	}
	m.mu.Unlock()

	m.wg.Add(1)
	go m.runOllamaPull(pullCtx, id, "qwen2.5:0.5b")
	m.wg.Wait()

	m.mu.Lock()
	got := *m.ollama.pulls[id]
	m.mu.Unlock()
	if got.State != "failed" || got.Error != "Ollama download failed unexpectedly." {
		t.Fatalf("pull after panic = %+v, want failed with unexpected error", got)
	}
}
