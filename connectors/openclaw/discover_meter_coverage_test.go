// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openclaw

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestSplitModelIDTable(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		wantProvider string
		wantModel    string
	}{
		{
			name:         "bare claude model defaults to anthropic",
			in:           "claude-sonnet-4-20250514",
			wantProvider: modelprovider.ProviderAnthropic,
			wantModel:    "claude-sonnet-4-20250514",
		},
		{
			name:         "explicit provider lowercased and trimmed",
			in:           "  OpenAI / gpt-4.1  ",
			wantProvider: "openai",
			wantModel:    "gpt-4.1",
		},
		{
			name:         "trailing slash falls back to anthropic",
			in:           "anthropic/",
			wantProvider: modelprovider.ProviderAnthropic,
			wantModel:    "anthropic/",
		},
		{
			name:         "leading slash falls back to anthropic",
			in:           "/claude-haiku-3-5",
			wantProvider: modelprovider.ProviderAnthropic,
			wantModel:    "/claude-haiku-3-5",
		},
		{
			name:         "empty input",
			in:           "   ",
			wantProvider: modelprovider.ProviderAnthropic,
			wantModel:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotProv, gotModel := splitModelID(tc.in)
			if gotProv != tc.wantProvider || gotModel != tc.wantModel {
				t.Fatalf("splitModelID(%q) = (%q, %q), want (%q, %q)", tc.in, gotProv, gotModel, tc.wantProvider, tc.wantModel)
			}
		})
	}
}

func TestClampTable(t *testing.T) {
	cases := []struct {
		name string
		in   int64
		want int64
	}{
		{name: "negative clamped to zero", in: -42, want: 0},
		{name: "zero stays zero", in: 0, want: 0},
		{name: "positive preserved", in: 12345, want: 12345},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clamp(tc.in); got != tc.want {
				t.Fatalf("clamp(%d) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestSafeSuffixTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "simple profile", in: "research", want: "research"},
		{name: "trims spaces and edge slashes", in: "  /team/prod\\  ", want: "team-prod"},
		{name: "nested backslashes replaced", in: `a\b\c`, want: "a-b-c"},
		{name: "only slashes returns default", in: "///\\\\", want: "default"},
		{name: "blank returns default", in: "   ", want: "default"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeSuffix(tc.in); got != tc.want {
				t.Fatalf("safeSuffix(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExpandHomeAndPathChecks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "tilde prefix expanded", in: "~/.openclaw/openclaw.json", want: filepath.Join(home, ".openclaw/openclaw.json")},
		{name: "absolute path unchanged", in: "/etc/openclaw/openclaw.json", want: "/etc/openclaw/openclaw.json"},
		{name: "relative path unchanged", in: "openclaw.json", want: "openclaw.json"},
		{name: "tilde without slash unchanged", in: "~other/file", want: "~other/file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := expandHome(tc.in); got != tc.want {
				t.Fatalf("expandHome(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	subDir := filepath.Join(home, "dir")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	filePath := filepath.Join(subDir, "cfg.json")
	if err := os.WriteFile(filePath, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	missing := filepath.Join(home, "missing")

	pathChecks := []struct {
		name     string
		path     string
		wantFile bool
		wantDir  bool
	}{
		{name: "regular file", path: filePath, wantFile: true, wantDir: false},
		{name: "directory", path: subDir, wantFile: false, wantDir: true},
		{name: "missing path", path: missing, wantFile: false, wantDir: false},
	}
	for _, tc := range pathChecks {
		t.Run(tc.name, func(t *testing.T) {
			if got := fileExists(tc.path); got != tc.wantFile {
				t.Errorf("fileExists(%q) = %v, want %v", tc.path, got, tc.wantFile)
			}
			if got := dirExists(tc.path); got != tc.wantDir {
				t.Errorf("dirExists(%q) = %v, want %v", tc.path, got, tc.wantDir)
			}
		})
	}
}

func TestMeterEdgeCasesTable(t *testing.T) {
	fixedNow := time.Date(2026, 8, 15, 10, 30, 0, 0, time.UTC)
	explicitAt := time.Date(2026, 8, 14, 9, 0, 0, 0, time.UTC)

	s := New()
	s.now = func() time.Time { return fixedNow }

	cases := []struct {
		name       string
		agentRef   string
		modelID    string
		inTok      int64
		outTok     int64
		cacheTok   int64
		at         time.Time
		wantOK     bool
		wantActor  string
		wantTime   time.Time
		wantZeroUS bool
	}{
		{
			name:       "unknown anthropic model returns unpriced sample",
			agentRef:   "openclaw/research",
			modelID:    "anthropic/claude-nonexistent-99",
			inTok:      500,
			outTok:     100,
			cacheTok:   50,
			at:         explicitAt,
			wantOK:     false,
			wantActor:  "agent:openclaw/research",
			wantTime:   explicitAt,
			wantZeroUS: true,
		},
		{
			name:       "negative token counts clamped to zero",
			agentRef:   "  ",
			modelID:    "claude-sonnet-4-20250514",
			inTok:      -10,
			outTok:     -20,
			cacheTok:   -5,
			at:         time.Time{},
			wantOK:     true,
			wantActor:  "",
			wantTime:   fixedNow,
			wantZeroUS: true,
		},
		{
			name:       "explicit timestamp and trimmed agent ref preserved",
			agentRef:   "  openclaw/ops  ",
			modelID:    "anthropic/claude-sonnet-4-20250514",
			inTok:      2000,
			outTok:     500,
			cacheTok:   100,
			at:         explicitAt,
			wantOK:     true,
			wantActor:  "agent:openclaw/ops",
			wantTime:   explicitAt,
			wantZeroUS: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sample, ok := s.MeterForAgent(tc.agentRef, tc.modelID, tc.inTok, tc.outTok, tc.cacheTok, tc.at)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (sample=%#v)", ok, tc.wantOK, sample)
			}
			if sample.Actor != tc.wantActor {
				t.Errorf("Actor = %q, want %q", sample.Actor, tc.wantActor)
			}
			if !sample.OccurredAt.Equal(tc.wantTime) {
				t.Errorf("OccurredAt = %v, want %v", sample.OccurredAt, tc.wantTime)
			}
			if sample.CostType != CostType {
				t.Errorf("CostType = %q, want %q", sample.CostType, CostType)
			}
			if sample.Provenance != model.ProvenanceEstimated {
				t.Errorf("Provenance = %q, want %q", sample.Provenance, model.ProvenanceEstimated)
			}
			if tc.wantZeroUS && sample.CostMicroUSD != 0 {
				t.Errorf("CostMicroUSD = %d, want 0", sample.CostMicroUSD)
			}
			if !tc.wantZeroUS && sample.CostMicroUSD <= 0 {
				t.Errorf("CostMicroUSD = %d, want > 0", sample.CostMicroUSD)
			}
		})
	}
}

func TestDiscoverSystemdUnitsDedupAndCap(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()

	for _, name := range []string{"openclaw.service", "clawdbot-agent.service", "unrelated.service"} {
		if err := os.WriteFile(filepath.Join(rootA, name), []byte("[Unit]\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	// Duplicate name in second root should be deduplicated.
	if err := os.WriteFile(filepath.Join(rootB, "openclaw.service"), []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatalf("write dup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootB, "openclaw-ops.service"), []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatalf("write ops: %v", err)
	}

	s := New()
	s.systemdRoots = []string{rootA, rootB}
	got := s.discoverSystemdUnits()
	want := []string{"clawdbot-agent.service", "openclaw-ops.service", "openclaw.service"}
	if len(got) != len(want) {
		t.Fatalf("discoverSystemdUnits() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("unit[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	// Verify bounded cap at maxSystemdUnits.
	bigRoot := t.TempDir()
	for i := 0; i < maxSystemdUnits+10; i++ {
		p := filepath.Join(bigRoot, fmt.Sprintf("openclaw-%03d.service", i))
		if err := os.WriteFile(p, []byte("[Unit]\n"), 0o600); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	s.systemdRoots = []string{bigRoot}
	capped := s.discoverSystemdUnits()
	if len(capped) != maxSystemdUnits {
		t.Fatalf("capped units = %d, want %d", len(capped), maxSystemdUnits)
	}
}

func TestDiscoverInstallsExplicitAndEnvTable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfgDir := filepath.Join(home, "custom")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfgFile := filepath.Join(cfgDir, configFileName)
	if err := os.WriteFile(cfgFile, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write cfg: %v", err)
	}

	t.Run("missing explicit config_path returns nil", func(t *testing.T) {
		s := New()
		s.configPath = filepath.Join(home, "does-not-exist.json")
		if got := s.discoverInstalls(); len(got) != 0 {
			t.Fatalf("expected nil installs, got %#v", got)
		}
	})

	t.Run("present explicit config_path derives stateDir", func(t *testing.T) {
		s := New()
		s.configPath = cfgFile
		got := s.discoverInstalls()
		if len(got) != 1 || got[0].stateDir != cfgDir || got[0].configPath != cfgFile {
			t.Fatalf("unexpected installs: %#v", got)
		}
	})

	t.Run("missing explicit state_dir returns nil", func(t *testing.T) {
		s := New()
		s.stateDir = filepath.Join(home, "no-such-dir")
		if got := s.discoverInstalls(); len(got) != 0 {
			t.Fatalf("expected nil installs, got %#v", got)
		}
	})

	t.Run("present explicit state_dir returns single install", func(t *testing.T) {
		s := New()
		s.stateDir = cfgDir
		got := s.discoverInstalls()
		if len(got) != 1 || got[0].stateDir != cfgDir {
			t.Fatalf("unexpected installs: %#v", got)
		}
	})

	t.Run("gather with no installs emits nothing", func(t *testing.T) {
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"config_path": filepath.Join(home, "absent.json"),
			"agent_ref":   "custom-ref",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if s.agentRef != "custom-ref" {
			t.Fatalf("agentRef = %q, want custom-ref", s.agentRef)
		}
		sink := &captureSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.obs) != 0 {
			t.Fatalf("expected 0 observations, got %d", len(sink.obs))
		}
		if err := s.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}
