// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kongagw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61KongSink struct {
	obs []model.Observation
}

func (s *p61KongSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestKongRefUnmarshalAndMethodsP61(t *testing.T) {
	var rNull kongRef
	if err := json.Unmarshal([]byte("null"), &rNull); err != nil || rNull.set() {
		t.Fatalf("null kongRef: err=%v ref=%+v", err, rNull)
	}
	if safeRef(rNull) != "(unnamed)" {
		t.Errorf("safeRef(empty) = %q, want (unnamed)", safeRef(rNull))
	}

	var rStr kongRef
	if err := json.Unmarshal([]byte(`"chat-route"`), &rStr); err != nil || !rStr.set() || rStr.ref() != "chat-route" {
		t.Fatalf("string kongRef: err=%v ref=%+v", err, rStr)
	}

	var rObj kongRef
	if err := json.Unmarshal([]byte(`{"id":"id-1","username":"bot-user"}`), &rObj); err != nil || rObj.ref() != "bot-user" {
		t.Fatalf("object username kongRef: err=%v ref=%+v", err, rObj)
	}

	rIDOnly := kongRef{ID: "uuid-99"}
	if !rIDOnly.set() || rIDOnly.ref() != "uuid-99" || safeRef(rIDOnly) != "uuid-99" {
		t.Fatalf("id-only kongRef unexpected: %+v", rIDOnly)
	}

	var rBad kongRef
	if err := json.Unmarshal([]byte(`123`), &rBad); err == nil {
		t.Fatal("expected error unmarshaling number into kongRef")
	}

	fVal := false
	tVal := true
	if !(kongPlugin{Enabled: nil}).enabledOrDefault() {
		t.Error("nil Enabled should default to true")
	}
	if !(kongPlugin{Enabled: &tVal}).enabledOrDefault() {
		t.Error("true Enabled should be true")
	}
	if (kongPlugin{Enabled: &fVal}).enabledOrDefault() {
		t.Error("false Enabled should be false")
	}
}

func TestDecodeConfigMultiDocYAMLAndMalformedTailP61(t *testing.T) {
	blob := `
---
services:
  - name: svc-a
    plugins:
      - name: ai-proxy
        config:
          model:
            name: gpt-4o
            provider: openai
---
---
routes:
  - name: rt-b
    plugins:
      - name: ai-mcp-proxy
---
consumers: [unclosed
`
	cfg, ok := decodeConfig([]byte(blob))
	if !ok {
		t.Fatal("expected decodeConfig to succeed with valid prefix documents")
	}
	if len(cfg.Services) != 1 || len(cfg.Routes) != 1 {
		t.Fatalf("expected 1 service and 1 route merged, got services=%d routes=%d", len(cfg.Services), len(cfg.Routes))
	}

	if _, ok := decodeConfig([]byte(":::not valid yaml::: [")); ok {
		t.Fatal("expected false for completely malformed input")
	}
	if _, ok := decodeConfig([]byte("")); ok {
		t.Fatal("expected false for empty input")
	}
}

func TestAggregateScopesAndGlobalGuardsP61(t *testing.T) {
	disabled := false
	cfgs := []kongConfig{{
		Services: []kongService{{
			ID:   "svc-id-1",
			Name: "llm-svc",
			Plugins: []kongPlugin{
				{Name: "cors"}, // non-AI plugin ignored
				{Name: "ai-proxy-advanced", Config: kongPluginConfig{
					Targets: []kongTarget{
						{Model: &kongModel{Name: "claude-sonnet", Provider: "anthropic"}},
						{Model: &kongModel{Name: ""}}, // blank model skipped
					},
				}},
			},
			Routes: []kongRoute{{
				ID: "rt-id-1",
				Plugins: []kongPlugin{
					{Name: "ai-prompt-guard", Enabled: &disabled},
				},
			}},
		}},
		Consumers: []kongConsumer{{
			ID:       "cons-1",
			Username: "agent-alpha",
			Plugins: []kongPlugin{
				{Name: "ai-mcp-proxy"},
			},
		}},
		Plugins: []kongPlugin{
			{Name: "ai-rate-limiting-advanced"},                         // global rate limit
			{Name: "ai-sanitizer"},                                      // global guard
			{Name: "ai-proxy", Route: kongRef{Name: "top-rt"}},          // top-level route scope
			{Name: "ai-proxy", Service: kongRef{Name: "top-svc"}},       // top-level service scope
			{Name: "ai-proxy", Consumer: kongRef{Username: "top-cons"}}, // top-level consumer scope
			{Name: "ai-prompt-guard", Enabled: &disabled, Route: kongRef{ID: "r9"}},
		},
	}}

	st := aggregate(cfgs)
	if !st.globalRate || !st.globalGuard {
		t.Fatalf("expected globalRate and globalGuard true, got rate=%v guard=%v", st.globalRate, st.globalGuard)
	}
	if st.services != 1 || st.routes != 1 {
		t.Fatalf("expected services=1 routes=1, got %d/%d", st.services, st.routes)
	}
	if _, ok := st.scopes["service:llm-svc"].models["claude-sonnet"]; !ok {
		t.Fatalf("expected claude-sonnet in service:llm-svc models: %+v", st.scopes["service:llm-svc"].models)
	}
	if _, ok := st.scopes["route:rt-id-1"].disabledAI["ai-prompt-guard"]; !ok {
		t.Fatalf("expected disabled ai-prompt-guard on route:rt-id-1")
	}

	// Global rate limit & guard must suppress uncapped-proxy and ungoverned-mcp findings.
	s := New()
	obs := s.observations(st, time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC))
	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok {
			if f.SubjectKind == subjectRateLimit || f.SubjectKind == subjectMCP {
				t.Errorf("unexpected %s finding when global guard/rate-limit is active: %+v", f.SubjectKind, f)
			}
		}
	}
}

func TestObservationsFindingsAndAllowlistDriftP61(t *testing.T) {
	disabled := false
	st := aggregate([]kongConfig{{
		Routes: []kongRoute{{
			Name: "agent-route",
			Plugins: []kongPlugin{
				{Name: "ai-proxy", Config: kongPluginConfig{Model: &kongModel{Name: "Llama-3", Provider: "meta"}}},
				{Name: "ai-proxy", Config: kongPluginConfig{Model: &kongModel{Name: "Shadow-Model"}}},
				{Name: "ai-mcp-proxy"},
				{Name: "ai-sanitizer", Enabled: &disabled},
			},
		}},
	}})

	s := New()
	s.approvedModels = parseSet("llama-3, gpt-4o")
	obs := s.observations(st, time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC))

	var sawInv, sawRate, sawMCP, sawDrift, sawDisabled bool
	var edgeCount int
	for _, o := range obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			edgeCount++
		case model.FindingReport:
			switch v.SubjectKind {
			case subjectInventory:
				sawInv = true
			case subjectRateLimit:
				sawRate = true
			case subjectMCP:
				sawMCP = true
			case subjectModelPol:
				if v.Severity != model.SeverityHigh {
					t.Errorf("model drift severity = %s, want high", v.Severity)
				}
				sawDrift = true
			case subjectPlugin:
				if v.Severity != model.SeverityLow {
					t.Errorf("disabled plugin severity = %s, want low", v.Severity)
				}
				sawDisabled = true
			}
		}
	}
	if !sawInv || !sawRate || !sawMCP || !sawDrift || !sawDisabled || edgeCount != 2 {
		t.Fatalf("missing expected observations: inv=%v rate=%v mcp=%v drift=%v disabled=%v edges=%d",
			sawInv, sawRate, sawMCP, sawDrift, sawDisabled, edgeCount)
	}
}

func TestSourceGatherDirectoryAndHelpersP61(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 2 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	// Empty config_path is a no-op.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	sink := &p61KongSink{}
	if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("Gather empty config_path: err=%v obs=%d", err, len(sink.obs))
	}

	// Directory scan reads .yaml/.json, ignores .txt and subdirectories.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("not config"), 0o600); err != nil {
		t.Fatalf("write txt: %v", err)
	}
	yamlCfg := "plugins:\n  - name: ai-proxy\n    config:\n      model:\n        name: gpt-4o\n"
	if err := os.WriteFile(filepath.Join(dir, "deck.yaml"), []byte(yamlCfg), 0o600); err != nil {
		t.Fatalf("write yaml: %v", err)
	}

	s.now = func() time.Time { return time.Date(2026, 7, 3, 15, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"config_path":     dir,
		"approved_models": "gpt-4o",
	}}); err != nil {
		t.Fatalf("Open dir: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather dir: %v", err)
	}
	if len(sink.obs) == 0 {
		t.Fatal("expected observations from directory scan")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Helpers: isConfigFile, readCapped truncation, ident, display, parseSet.
	if !isConfigFile("a.JSON") || !isConfigFile("b.yml") || isConfigFile("c.toml") {
		t.Fatal("unexpected isConfigFile results")
	}
	capFile := filepath.Join(dir, "cap.json")
	if err := os.WriteFile(capFile, []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("write capFile: %v", err)
	}
	got, ok := readCapped(capFile, 4)
	if !ok || string(got) != "0123" {
		t.Fatalf("readCapped = (%q, %v), want ('0123', true)", string(got), ok)
	}
	if _, ok := readCapped(filepath.Join(dir, "missing.json"), 10); ok {
		t.Fatal("expected readCapped missing file to return false")
	}
	if ident("id1", "nm1") != "nm1" || ident("id1", " ") != "id1" {
		t.Fatal("unexpected ident result")
	}
	if display("", "id2") != "id2" || display("", "") != "(unnamed)" {
		t.Fatal("unexpected display result")
	}
	if parseSet(" , ") != nil {
		t.Fatal("expected nil parseSet for empty CSV")
	}
}
