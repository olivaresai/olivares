// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kongagw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestKongRefUnmarshalAndPrecedenceCoverage(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantSet bool
		wantRef string
		wantErr bool
	}{
		{
			name:    "null json",
			raw:     `null`,
			wantSet: false,
			wantRef: "",
		},
		{
			name:    "bare string ref",
			raw:     `"chat-route"`,
			wantSet: true,
			wantRef: "chat-route",
		},
		{
			name:    "object with id only",
			raw:     `{"id":"uuid-1"}`,
			wantSet: true,
			wantRef: "uuid-1",
		},
		{
			name:    "object with username beats id",
			raw:     `{"id":"uuid-2","username":"bot-user"}`,
			wantSet: true,
			wantRef: "bot-user",
		},
		{
			name:    "object with name beats username and id",
			raw:     `{"id":"uuid-3","username":"bot-user","name":"svc-name"}`,
			wantSet: true,
			wantRef: "svc-name",
		},
		{
			name:    "empty object not set",
			raw:     `{}`,
			wantSet: false,
			wantRef: "",
		},
		{
			name:    "invalid json returns error",
			raw:     `[1,2,3]`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var r kongRef
			err := json.Unmarshal([]byte(tc.raw), &r)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("Unmarshal(%s): %v", tc.raw, err)
			}
			if r.set() != tc.wantSet || r.ref() != tc.wantRef {
				t.Errorf("kongRef = (set=%v, ref=%q), want (set=%v, ref=%q)", r.set(), r.ref(), tc.wantSet, tc.wantRef)
			}
		})
	}
}

func TestPluginEnabledAndScopeOfCoverage(t *testing.T) {
	tr, fa := true, false
	if !(kongPlugin{Enabled: nil}).enabledOrDefault() {
		t.Error("nil Enabled must default to true")
	}
	if !(kongPlugin{Enabled: &tr}).enabledOrDefault() {
		t.Error("true Enabled must be true")
	}
	if (kongPlugin{Enabled: &fa}).enabledOrDefault() {
		t.Error("false Enabled must be false")
	}

	scopeTests := []struct {
		name     string
		plugin   kongPlugin
		wantKey  string
		wantDisp string
	}{
		{
			name:     "route takes priority over service and consumer",
			plugin:   kongPlugin{Route: kongRef{Name: "r1"}, Service: kongRef{Name: "s1"}, Consumer: kongRef{Username: "c1"}},
			wantKey:  "route:r1",
			wantDisp: "route r1",
		},
		{
			name:     "service takes priority over consumer",
			plugin:   kongPlugin{Service: kongRef{ID: "svc-id"}, Consumer: kongRef{Username: "c1"}},
			wantKey:  "service:svc-id",
			wantDisp: "service svc-id",
		},
		{
			name:     "consumer scope",
			plugin:   kongPlugin{Consumer: kongRef{Username: "alice"}},
			wantKey:  "consumer:alice",
			wantDisp: "consumer alice",
		},
		{
			name:     "global scope when no ref set",
			plugin:   kongPlugin{},
			wantKey:  "global",
			wantDisp: "global",
		},
	}

	for _, tc := range scopeTests {
		t.Run(tc.name, func(t *testing.T) {
			k, d := scopeOf(tc.plugin)
			if k != tc.wantKey || d != tc.wantDisp {
				t.Errorf("scopeOf = (%q, %q), want (%q, %q)", k, d, tc.wantKey, tc.wantDisp)
			}
		})
	}

	if got := safeRef(kongRef{}); got != "(unnamed)" {
		t.Errorf("safeRef(empty) = %q, want (unnamed)", got)
	}
}

func TestGlobalGuardsSuppressPerScopeFindingsCoverage(t *testing.T) {
	cfg := kongConfig{
		Routes: []kongRoute{
			{
				ID:   "r-1",
				Name: "top-route",
				Plugins: []kongPlugin{
					{
						Name: "ai-proxy",
						Config: kongPluginConfig{
							Model: &kongModel{Name: "gpt-4o"},
						},
					},
					{Name: "ai-mcp-proxy"},
					{Name: "rate-limiting"}, // non-ai plugin ignored
				},
			},
		},
		Consumers: []kongConsumer{
			{
				ID:       "c-1",
				Username: "agent-bot",
				Plugins: []kongPlugin{
					{
						Name: "ai-proxy-advanced",
						Config: kongPluginConfig{
							Targets: []kongTarget{
								{Model: &kongModel{Name: "claude-sonnet-4", Provider: "anthropic"}},
								{Model: nil},
								{Model: &kongModel{Name: "   "}},
							},
						},
					},
				},
			},
		},
		Plugins: []kongPlugin{
			{Name: "ai-rate-limiting-advanced"}, // global rate limit
			{Name: "ai-prompt-guard"},           // global guard
		},
	}

	st := aggregate([]kongConfig{cfg})
	if !st.globalRate || !st.globalGuard {
		t.Fatalf("expected globalRate and globalGuard true, got rate=%v guard=%v", st.globalRate, st.globalGuard)
	}
	s := New()
	obs := s.observations(st, s.clock().UTC())
	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok {
			if f.SubjectKind == subjectRateLimit || f.SubjectKind == subjectMCP {
				t.Errorf("global guards should suppress %s finding: %+v", f.SubjectKind, f)
			}
		}
	}
	// Verify consumer model edge was emitted.
	foundEdge := false
	for _, o := range obs {
		if e, ok := o.(model.EdgeObservation); ok && e.OriginRef == "consumer agent-bot" && e.ResourceRef == "anthropic/claude-sonnet-4" {
			foundEdge = true
		}
	}
	if !foundEdge {
		t.Fatal("expected consumer agent-bot -> anthropic/claude-sonnet-4 edge")
	}
}

func TestDecodeConfigAndFileHelpersCoverage(t *testing.T) {
	t.Run("decodeConfig edge cases", func(t *testing.T) {
		if _, ok := decodeConfig([]byte("")); ok {
			t.Fatal("empty input should return ok=false")
		}
		if _, ok := decodeConfig([]byte(":::invalid: [yaml")); ok {
			t.Fatal("malformed YAML should return ok=false")
		}
		// Valid first doc followed by malformed second doc keeps first doc.
		mixed := []byte("services:\n  - name: s1\n---\n:::bad: [yaml\n")
		cfg, ok := decodeConfig(mixed)
		if !ok || len(cfg.Services) != 1 || cfg.Services[0].Name != "s1" {
			t.Fatalf("decodeConfig(mixed) = (%+v, %v), want 1 service s1", cfg, ok)
		}
	})

	t.Run("helper functions", func(t *testing.T) {
		if !isConfigFile("DECK.YAML") || !isConfigFile("a.yml") || !isConfigFile("b.json") || isConfigFile("notes.txt") {
			t.Error("isConfigFile returned unexpected result")
		}
		if ident("id1", "name1") != "name1" || ident("id1", "  ") != "id1" {
			t.Error("ident returned unexpected result")
		}
		if display("n", "i") != "n" || display("", "i") != "i" || display("", "") != "(unnamed)" {
			t.Error("display returned unexpected result")
		}
		if got := parseSet("  ,  "); got != nil {
			t.Errorf("parseSet(blank) = %v, want nil", got)
		}
		set := parseSet("GPT-4o, claude-sonnet-4")
		if len(set) != 2 {
			t.Fatalf("parseSet len = %d, want 2", len(set))
		}
		if _, ok := set["gpt-4o"]; !ok {
			t.Error("parseSet must lowercase entries")
		}
	})

	t.Run("single file gather, missing path, readCapped, close", func(t *testing.T) {
		dir := t.TempDir()
		single := filepath.Join(dir, "one.yaml")
		content := "services:\n  - name: s1\n    plugins:\n      - name: ai-proxy\n        config: {model: {name: gpt-4o}}\n"
		if err := os.WriteFile(single, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		sink := gather(t, map[string]string{"config_path": single})
		if _, ok := findSubject(sink.findings(), subjectRateLimit, "service:s1/no-rate-limit"); !ok {
			t.Fatal("single-file config_path did not produce expected finding")
		}

		missing := gather(t, map[string]string{"config_path": filepath.Join(dir, "does-not-exist.yaml")})
		if len(missing.obs) != 0 {
			t.Fatalf("missing path emitted %d observations, want 0", len(missing.obs))
		}

		capped, ok := readCapped(single, 8)
		if !ok || len(capped) != 8 {
			t.Fatalf("readCapped(limit=8) = (%d bytes, %v), want (8, true)", len(capped), ok)
		}
		if _, ok := readCapped(filepath.Join(dir, "absent"), 8); ok {
			t.Fatal("readCapped on absent file should return ok=false")
		}
		if err := New().Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}
