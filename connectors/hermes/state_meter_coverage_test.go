// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package hermes

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCountSkillDirAndEntriesCoverage(t *testing.T) {
	root := t.TempDir()

	if count, names := countSkillDir(filepath.Join(root, "missing")); count != 0 || names != nil {
		t.Fatalf("missing skill dir = (%d, %v), want (0, nil)", count, names)
	}

	singleDir := filepath.Join(root, "single-skill")
	if err := os.MkdirAll(singleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(singleDir, "SKILL.md"), []byte("# skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	if count, names := countSkillDir(singleDir); count != 1 || !reflect.DeepEqual(names, []string{"single-skill"}) {
		t.Errorf("single skill dir = (%d, %v), want (1, [single-skill])", count, names)
	}

	skillsDir := filepath.Join(root, "skills")
	for _, rel := range []string{
		"zeta/SKILL.md",
		"alpha/SKILL.md",
		".hub/SKILL.md",
		".hidden/SKILL.md",
		"noskill/README.md",
	} {
		full := filepath.Join(skillsDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	count, names := countSkillDir(skillsDir)
	if count != 2 || !reflect.DeepEqual(names, []string{"alpha", "zeta"}) {
		t.Errorf("multi skill dir = (%d, %v), want (2, [alpha zeta])", count, names)
	}

	pendingDir := filepath.Join(root, "pending")
	if err := os.MkdirAll(pendingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".keep", "one.yaml", "two.yaml"} {
		if err := os.WriteFile(filepath.Join(pendingDir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := countEntries(pendingDir); got != 2 {
		t.Errorf("countEntries = %d, want 2", got)
	}
	if got := countEntries(filepath.Join(root, "no-such-dir")); got != 0 {
		t.Errorf("countEntries(missing) = %d, want 0", got)
	}
}

func TestScanTapStateAndPairingsCoverage(t *testing.T) {
	root := t.TempDir()

	t.Run("tap state parsing and fallback", func(t *testing.T) {
		tapPath := filepath.Join(root, "taps.json")
		raw := `{
			"taps": [
				{"name": "core-tap", "trust": "official"},
				{"name": "builtin-tap", "trust_level": "builtin"},
				{"name": "community-b", "trust": "community"},
				{"id": "community-a", "trustLevel": "untrusted"}
			]
		}`
		if err := os.WriteFile(tapPath, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		count, names := scanFirstTapState(filepath.Join(root, "missing.json"), tapPath)
		if count != 2 || !reflect.DeepEqual(names, []string{"community-a", "community-b"}) {
			t.Errorf("scanFirstTapState = (%d, %v), want (2, [community-a community-b])", count, names)
		}

		badPath := filepath.Join(root, "bad-taps.json")
		if err := os.WriteFile(badPath, []byte("{not-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		c, n, ok := scanTapState(badPath)
		if !ok || c != 0 || n != nil {
			t.Errorf("scanTapState(bad json) = (%d, %v, %v), want (0, nil, true)", c, n, ok)
		}
	})

	t.Run("pairing file formats", func(t *testing.T) {
		pairDir := filepath.Join(root, "pairing")
		if err := os.MkdirAll(pairDir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"a-approved.json": `["u1", "u2"]`,
			"b-approved.json": `{"users": ["u3", "u4", "u5"]}`,
			"c-approved.json": `{"approved": ["u6"]}`,
			"d-approved.json": `{"u7": true, "u8": true}`,
			"e-approved.json": `{invalid`,
			"ignored.json":    `["u99"]`,
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(pairDir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		fileCount, approvedCount := scanPairings(pairDir)
		if fileCount != 5 || approvedCount != 8 {
			t.Errorf("scanPairings = (%d, %d), want (5, 8)", fileCount, approvedCount)
		}
		if fc, ac := scanPairings(filepath.Join(root, "missing-pairing")); fc != 0 || ac != 0 {
			t.Errorf("scanPairings(missing) = (%d, %d), want (0, 0)", fc, ac)
		}
	})
}

func TestReadHermesVersionAndAgentsMDCoverage(t *testing.T) {
	root := t.TempDir()

	versionTests := []struct {
		name string
		body string
		want string
	}{
		{name: "double quoted", body: "[project]\nname = \"hermes\"\nversion = \"0.18.2\"\n", want: "0.18.2"},
		{name: "single quoted", body: "version = '1.2.3'\n", want: "1.2.3"},
		{name: "missing equals skipped", body: "version\nversion = 0.9.0\n", want: "0.9.0"},
		{name: "no version line", body: "[project]\nname = \"hermes\"\n", want: ""},
	}
	for _, tc := range versionTests {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(root, tc.name+".toml")
			if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := readHermesVersion(p); got != tc.want {
				t.Errorf("readHermesVersion() = %q, want %q", got, tc.want)
			}
		})
	}
	if got := readHermesVersion(filepath.Join(root, "does-not-exist.toml")); got != "" {
		t.Errorf("readHermesVersion(missing) = %q, want empty", got)
	}

	stateDir := filepath.Join(root, "state")
	cfgDir := filepath.Join(root, "cfg")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if agentsMDPresent(stateDir, filepath.Join(cfgDir, "config.yaml")) {
		t.Errorf("agentsMDPresent = true when absent")
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "AGENTS.md"), []byte("# agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !agentsMDPresent(stateDir, filepath.Join(cfgDir, "config.yaml")) {
		t.Errorf("agentsMDPresent = false when present next to config")
	}
}

func TestMeterHelpersAndSafeSuffixCoverage(t *testing.T) {
	t.Run("splitMeterModel", func(t *testing.T) {
		tests := []struct {
			name          string
			meterProvider string
			modelID       string
			wantProvider  string
			wantModel     string
		}{
			{
				name:          "explicit provider prefix overrides default",
				meterProvider: "anthropic",
				modelID:       "OpenAI/gpt-4o",
				wantProvider:  "openai",
				wantModel:     "gpt-4o",
			},
			{
				name:          "inherits source meterProvider",
				meterProvider: "openrouter",
				modelID:       "claude-sonnet-4",
				wantProvider:  "openrouter",
				wantModel:     "claude-sonnet-4",
			},
			{
				name:          "empty meterProvider defaults to anthropic",
				meterProvider: "",
				modelID:       "claude-sonnet-4",
				wantProvider:  modelprovider.ProviderAnthropic,
				wantModel:     "claude-sonnet-4",
			},
			{
				name:          "trailing slash falls back to provider",
				meterProvider: "anthropic",
				modelID:       "anthropic/",
				wantProvider:  "anthropic",
				wantModel:     "anthropic/",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				s := &Source{meterProvider: tc.meterProvider}
				gotP, gotM := s.splitMeterModel(tc.modelID)
				if gotP != tc.wantProvider || gotM != tc.wantModel {
					t.Errorf("splitMeterModel(%q) = (%q, %q), want (%q, %q)", tc.modelID, gotP, gotM, tc.wantProvider, tc.wantModel)
				}
			})
		}
	})

	t.Run("clamp and zero-time Meter", func(t *testing.T) {
		if clamp(-10) != 0 || clamp(0) != 0 || clamp(42) != 42 {
			t.Errorf("clamp returned unexpected values")
		}
		fixed := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
		s := &Source{meterProvider: "openai", now: func() time.Time { return fixed }}
		cs, priced := s.Meter("gpt-4o", -5, 100, -1, time.Time{})
		if priced {
			t.Errorf("expected non-anthropic provider to be unpriced")
		}
		if cs.InputTokens != 0 || cs.OutputTokens != 100 || cs.CacheReadTokens != 0 {
			t.Errorf("clamped tokens = (%d, %d, %d), want (0, 100, 0)", cs.InputTokens, cs.OutputTokens, cs.CacheReadTokens)
		}
		if !cs.OccurredAt.Equal(fixed) {
			t.Errorf("OccurredAt = %v, want %v", cs.OccurredAt, fixed)
		}
		if cs.Provenance != model.ProvenanceEstimated {
			t.Errorf("Provenance = %q, want %q", cs.Provenance, model.ProvenanceEstimated)
		}
	})

	t.Run("safeSuffix", func(t *testing.T) {
		tests := []struct {
			in   string
			want string
		}{
			{in: "  ", want: "default"},
			{in: "///", want: "default"},
			{in: "work/team", want: "work-team"},
			{in: `prod\eu`, want: "prod-eu"},
		}
		for _, tc := range tests {
			if got := safeSuffix(tc.in); got != tc.want {
				t.Errorf("safeSuffix(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})
}
