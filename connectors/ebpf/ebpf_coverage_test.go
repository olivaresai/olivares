// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ebpf

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestLoadConfigDefaultsAndOverridesCoverage(t *testing.T) {
	def := loadConfig(sdk.Config{})
	if def.eventsPath != defaultEventsPath {
		t.Errorf("eventsPath = %q, want %q", def.eventsPath, defaultEventsPath)
	}
	if !def.follow || def.detectEvasion {
		t.Errorf("unexpected defaults: follow=%v detectEvasion=%v", def.follow, def.detectEvasion)
	}
	if def.evasionWindow != defaultEvasionWindow {
		t.Errorf("evasionWindow = %v, want %v", def.evasionWindow, defaultEvasionWindow)
	}
	if !reflect.DeepEqual(def.agentSigs, []string{"claude", "claude-code"}) {
		t.Errorf("agentSigs = %v", def.agentSigs)
	}
	if !reflect.DeepEqual(def.otlpEndpoints, []string{"127.0.0.1:4317", "127.0.0.1:4318"}) {
		t.Errorf("otlpEndpoints = %v", def.otlpEndpoints)
	}

	custom := loadConfig(sdk.Config{Settings: map[string]string{
		cfgEventsPath:    "/tmp/events.json",
		cfgFollow:        "false",
		cfgDetectEvasion: "true",
		cfgEvasionWindow: "30s",
		cfgAgentSigs:     " agent-a , , agent-b ",
		cfgOTLPEndpoints: " 127.0.0.1:9999 ",
	}})
	if custom.eventsPath != "/tmp/events.json" || custom.follow || !custom.detectEvasion || custom.evasionWindow != 30*time.Second {
		t.Errorf("unexpected custom config: %+v", custom)
	}
	if !reflect.DeepEqual(custom.agentSigs, []string{"agent-a", "agent-b"}) {
		t.Errorf("custom agentSigs = %v", custom.agentSigs)
	}
	if !reflect.DeepEqual(custom.otlpEndpoints, []string{"127.0.0.1:9999"}) {
		t.Errorf("custom otlpEndpoints = %v", custom.otlpEndpoints)
	}

	for _, badDur := range []string{"0s", "-5s"} {
		c := loadConfig(sdk.Config{Settings: map[string]string{cfgEvasionWindow: badDur}})
		if c.evasionWindow != defaultEvasionWindow {
			t.Errorf("evasionWindow(%q) = %v, want default %v", badDur, c.evasionWindow, defaultEvasionWindow)
		}
	}
}

func TestSplitListAndFirstNonEmptyCoverage(t *testing.T) {
	if got := splitList(""); len(got) != 0 {
		t.Errorf("splitList(\"\") = %v, want empty", got)
	}
	if got := splitList(" , , "); len(got) != 0 {
		t.Errorf("splitList(commas) = %v, want empty", got)
	}
	if got := splitList("a, b ,c"); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("splitList = %v", got)
	}
	if got := firstNonEmpty("x", "y"); got != "x" {
		t.Errorf("firstNonEmpty(x, y) = %q", got)
	}
	if got := firstNonEmpty("", "y"); got != "y" {
		t.Errorf("firstNonEmpty('', y) = %q", got)
	}
}

func TestOpenConfigEdgesCoverage(t *testing.T) {
	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{cfgEventsPath: stdinPath}}); err != nil {
		t.Fatalf("Open(stdin): %v", err)
	}
	if !src.useStdin || src.pollOnEOF {
		t.Errorf("stdin flags: useStdin=%v pollOnEOF=%v", src.useStdin, src.pollOnEOF)
	}

	dir := t.TempDir()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{cfgEventsPath: dir}}); err == nil {
		t.Error("expected error when events_path is a directory")
	}

	missing := filepath.Join(dir, "does-not-exist", "events.json")
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{cfgEventsPath: missing}}); err == nil {
		t.Error("expected error when the folder of events_path does not exist")
	}

	file := filepath.Join(dir, "events.json")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgEventsPath: file,
		cfgFollow:     "false",
	}}); err != nil {
		t.Fatalf("Open(file, follow=false): %v", err)
	}
	if src.useStdin || src.pollOnEOF {
		t.Errorf("file follow=false: useStdin=%v pollOnEOF=%v", src.useStdin, src.pollOnEOF)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgEventsPath: file,
		cfgFollow:     "true",
	}}); err != nil {
		t.Fatalf("Open(file, follow=true): %v", err)
	}
	if src.useStdin || !src.pollOnEOF {
		t.Errorf("file follow=true: useStdin=%v pollOnEOF=%v", src.useStdin, src.pollOnEOF)
	}
}

func TestDescriptorMetadataCoverage(t *testing.T) {
	desc := New().Descriptor()
	if desc.Name != Name || desc.Version != version || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 6 {
		t.Fatalf("ConfigFields count = %d, want 6", len(desc.ConfigFields))
	}
}
