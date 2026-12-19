// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kongagw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p33CaptureSink struct {
	obs     []model.Observation
	failAt  int
	failErr error
}

func (s *p33CaptureSink) Emit(_ context.Context, o model.Observation) error {
	if s.failErr != nil && len(s.obs) >= s.failAt {
		return s.failErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func p33FindFinding(obs []model.Observation, kind, ref string) (model.FindingReport, bool) {
	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok && f.SubjectKind == kind && f.SubjectRef == ref {
			return f, true
		}
	}
	return model.FindingReport{}, false
}

func p33BoolPtr(v bool) *bool { return &v }

func TestKongRefUnmarshalAndMethodsP33(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
		wantSet bool
		wantRef string
	}{
		{name: "null", input: `null`, wantSet: false, wantRef: ""},
		{name: "bare_string", input: `"my-route"`, wantSet: true, wantRef: "my-route"},
		{name: "object_name_precedence", input: `{"id":"id-1","username":"user-1","name":"name-1"}`, wantSet: true, wantRef: "name-1"},
		{name: "object_username_precedence", input: `{"id":"id-1","username":"user-1"}`, wantSet: true, wantRef: "user-1"},
		{name: "object_id_only", input: `{"id":"id-1"}`, wantSet: true, wantRef: "id-1"},
		{name: "empty_object", input: `{}`, wantSet: false, wantRef: ""},
		{name: "invalid_object", input: `{bad`, wantErr: true},
		{name: "invalid_type_number", input: `123`, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var r kongRef
			err := json.Unmarshal([]byte(tc.input), &r)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.input, err)
			}
			if r.set() != tc.wantSet {
				t.Fatalf("set() = %v, want %v", r.set(), tc.wantSet)
			}
			if r.ref() != tc.wantRef {
				t.Fatalf("ref() = %q, want %q", r.ref(), tc.wantRef)
			}
		})
	}

	// Direct UnmarshalJSON with empty slice.
	var empty kongRef
	if err := empty.UnmarshalJSON([]byte("   ")); err != nil {
		t.Fatalf("empty bytes UnmarshalJSON: %v", err)
	}
	if empty.set() {
		t.Fatal("empty kongRef should not be set")
	}
	if got := safeRef(empty); got != "(unnamed)" {
		t.Fatalf("safeRef(empty) = %q, want (unnamed)", got)
	}
	if got := safeRef(kongRef{ID: "r-42"}); got != "r-42" {
		t.Fatalf("safeRef(r-42) = %q, want r-42", got)
	}
}

func TestPluginEnabledAndScopeOfP33(t *testing.T) {
	if !(kongPlugin{}).enabledOrDefault() {
		t.Fatal("nil Enabled should default to true")
	}
	if !(kongPlugin{Enabled: p33BoolPtr(true)}).enabledOrDefault() {
		t.Fatal("true Enabled should be true")
	}
	if (kongPlugin{Enabled: p33BoolPtr(false)}).enabledOrDefault() {
		t.Fatal("false Enabled should be false")
	}

	scopeCases := []struct {
		name     string
		plugin   kongPlugin
		wantKey  string
		wantDisp string
	}{
		{
			name:     "route_scope",
			plugin:   kongPlugin{Route: kongRef{Name: "r1"}, Service: kongRef{Name: "s1"}},
			wantKey:  "route:r1",
			wantDisp: "route r1",
		},
		{
			name:     "service_scope",
			plugin:   kongPlugin{Service: kongRef{ID: "svc-9"}},
			wantKey:  "service:svc-9",
			wantDisp: "service svc-9",
		},
		{
			name:     "consumer_scope",
			plugin:   kongPlugin{Consumer: kongRef{Username: "alice"}},
			wantKey:  "consumer:alice",
			wantDisp: "consumer alice",
		},
		{
			name:     "global_scope",
			plugin:   kongPlugin{},
			wantKey:  "global",
			wantDisp: "global",
		},
	}

	for _, tc := range scopeCases {
		t.Run(tc.name, func(t *testing.T) {
			k, d := scopeOf(tc.plugin)
			if k != tc.wantKey || d != tc.wantDisp {
				t.Fatalf("scopeOf = (%q, %q), want (%q, %q)", k, d, tc.wantKey, tc.wantDisp)
			}
		})
	}
}

func TestDecodeConfigEdgeCasesP33(t *testing.T) {
	if _, ok := decodeConfig(nil); ok {
		t.Fatal("empty data should return ok=false")
	}
	if _, ok := decodeConfig([]byte("---\n---\n")); ok {
		t.Fatal("empty YAML docs should return ok=false")
	}

	// Valid first doc followed by malformed YAML keeps first doc.
	partial := "routes:\n  - name: r-ok\n---\n: [unclosed\n"
	cfg, ok := decodeConfig([]byte(partial))
	if !ok {
		t.Fatal("expected ok=true for valid first doc before malformed doc")
	}
	if len(cfg.Routes) != 1 || cfg.Routes[0].Name != "r-ok" {
		t.Fatalf("unexpected decoded routes: %+v", cfg.Routes)
	}
}

func TestGlobalGuardsConsumersAndTargetsP33(t *testing.T) {
	cfgs := []kongConfig{
		{
			Routes: []kongRoute{
				{
					ID: "rt-1",
					Plugins: []kongPlugin{
						{Name: "cors"}, // non-ai plugin ignored
						{
							Name: pluginProxyAdv,
							Config: kongPluginConfig{
								Targets: []kongTarget{
									{Model: nil},
									{Model: &kongModel{Name: "   "}},
									{Model: &kongModel{Name: "bare-model"}},
									{Model: &kongModel{Name: "claude-4", Provider: "anthropic"}},
								},
							},
						},
						{Name: pluginMCP},
					},
				},
			},
			Consumers: []kongConsumer{
				{
					ID:       "c-1",
					Username: "bot-user",
					Plugins: []kongPlugin{
						{Name: pluginGuard, Enabled: p33BoolPtr(false)},
					},
				},
			},
			Plugins: []kongPlugin{
				{Name: pluginRateLimit}, // global rate limit suppresses no-rate-limit
				{Name: pluginSanitizer}, // global guard suppresses ungoverned-mcp
			},
		},
	}

	st := aggregate(cfgs)
	if !st.globalRate || !st.globalGuard {
		t.Fatalf("expected globalRate and globalGuard true, got rate=%v guard=%v", st.globalRate, st.globalGuard)
	}
	if st.routes != 1 {
		t.Fatalf("routes = %d, want 1", st.routes)
	}

	src := New()
	src.approvedModels = parseSet("bare-model, CLAUDE-4")
	obs := src.observations(st, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))

	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok {
			if f.SubjectKind == subjectRateLimit || f.SubjectKind == subjectMCP || f.SubjectKind == subjectModelPol {
				t.Fatalf("unexpected posture finding when globally guarded and approved: %+v", f)
			}
		}
	}
	if _, ok := p33FindFinding(obs, subjectPlugin, "consumer:bot-user/disabled/ai-prompt-guard"); !ok {
		t.Fatal("expected disabled ai-prompt-guard finding on consumer:bot-user")
	}
	if _, ok := p33FindFinding(obs, subjectInventory, "gateway"); !ok {
		t.Fatal("expected inventory finding")
	}
}

func TestReadConfigsSingleFileCappedAndSinkErrorP33(t *testing.T) {
	dir := t.TempDir()
	// Subdirectory and non-config file should be ignored when scanning directory.
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignore me"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "single.yml")
	content := "services:\n  - id: svc-1\n    plugins:\n      - name: ai-proxy\n        config:\n          model:\n            name: m1\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Single file path works.
	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": cfgPath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	sink := &p33CaptureSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather single file: %v", err)
	}
	if _, ok := p33FindFinding(sink.obs, subjectRateLimit, "service:svc-1/no-rate-limit"); !ok {
		t.Fatal("expected no-rate-limit finding from single file")
	}

	// Sink error propagation.
	wantErr := errors.New("sink failed")
	failSink := &p33CaptureSink{failAt: 0, failErr: wantErr}
	if err := src.Gather(context.Background(), failSink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Missing config path is a no-op.
	missingSrc := New()
	_ = missingSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": filepath.Join(dir, "does-not-exist.yaml")}})
	emptySink := &p33CaptureSink{}
	if err := missingSrc.Gather(context.Background(), emptySink); err != nil {
		t.Fatalf("Gather missing path: %v", err)
	}
	if len(emptySink.obs) != 0 {
		t.Fatalf("expected 0 observations for missing path, got %d", len(emptySink.obs))
	}

	// readCapped truncates at limit and returns false on missing file.
	capped, ok := readCapped(cfgPath, 10)
	if !ok || len(capped) != 10 {
		t.Fatalf("readCapped(10) = len %d ok=%v, want 10 true", len(capped), ok)
	}
	if _, ok := readCapped(filepath.Join(dir, "nope"), 10); ok {
		t.Fatal("readCapped on missing file should return ok=false")
	}
}

func TestHelpersIdentDisplayParseSetIsConfigFileP33(t *testing.T) {
	if got := ident("id-1", "name-1"); got != "name-1" {
		t.Fatalf("ident = %q, want name-1", got)
	}
	if got := ident("id-1", "   "); got != "id-1" {
		t.Fatalf("ident fallback = %q, want id-1", got)
	}
	if got := display("name-1", "id-1"); got != "name-1" {
		t.Fatalf("display = %q, want name-1", got)
	}
	if got := display("", "id-1"); got != "id-1" {
		t.Fatalf("display id = %q, want id-1", got)
	}
	if got := display(" ", " "); got != "(unnamed)" {
		t.Fatalf("display unnamed = %q, want (unnamed)", got)
	}
	if got := parseSet(" , , "); got != nil {
		t.Fatalf("parseSet blank = %v, want nil", got)
	}
	set := parseSet(" GPT-4o , claude-4 , gpt-4o ")
	if len(set) != 2 {
		t.Fatalf("parseSet len = %d, want 2", len(set))
	}
	for _, f := range []string{"a.json", "b.YAML", "c.yml"} {
		if !isConfigFile(f) {
			t.Fatalf("isConfigFile(%q) = false, want true", f)
		}
	}
	for _, f := range []string{"a.txt", "b.toml", "noext"} {
		if isConfigFile(f) {
			t.Fatalf("isConfigFile(%q) = true, want false", f)
		}
	}
	if !strings.Contains(quote("x"), "x") {
		t.Fatal("quote failed")
	}
}
