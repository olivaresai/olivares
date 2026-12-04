// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestManagedSettingsCommunityKeepsBarePEPHookAndHidesPolicyFlags(t *testing.T) {
	cmd := newAgentManagedSettingsCmd()
	var help bytes.Buffer
	cmd.SetOut(&help)
	cmd.SetErr(&help)
	if err := cmd.Help(); err != nil {
		t.Fatal(err)
	}
	text := help.String()
	for _, hidden := range []string{"--no-hook", "--otel-endpoint", "--gateway-base-url"} {
		if strings.Contains(text, hidden) {
			t.Errorf("Community help must not advertise Engineer R7 flag %q:\n%s", hidden, text)
		}
	}

	outCmd := newAgentManagedSettingsCmd()
	var out bytes.Buffer
	outCmd.SetOut(&out)
	if err := outCmd.Execute(); err != nil {
		t.Fatalf("bare PEP hook render failed: %v", err)
	}
	var doc struct {
		ManagedOnly bool                       `json:"allowManagedHooksOnly"`
		Hooks       map[string]json.RawMessage `json:"hooks"`
		Env         map[string]string          `json:"env"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("bare render output is not JSON: %v", err)
	}
	if !doc.ManagedOnly || len(doc.Hooks["PreToolUse"]) == 0 || len(doc.Hooks["PostToolUse"]) == 0 {
		t.Fatalf("bare render lost PEP hook posture: %+v", doc)
	}
	if len(doc.Env) != 0 {
		t.Fatalf("Community bare render emitted policy env %v", doc.Env)
	}
}

func TestManagedSettingsCommunityRefusesPolicyFlagsWithExit9(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "no-hook", args: []string{"--no-hook"}},
		{name: "otel-endpoint", args: []string{"--otel-endpoint", "https://otel.example:4317"}},
		{name: "otel-endpoint empty", args: []string{"--otel-endpoint="}},
		{name: "gateway-base-url", args: []string{"--gateway-base-url", "https://gateway.example/v1"}},
		{name: "gateway-base-url empty", args: []string{"--gateway-base-url="}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "managed-settings.json")
			root := newRootCmd()
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			args := append([]string{"agent", "managed-settings", "--out", target}, tc.args...)
			root.SetArgs(args)
			err := root.Execute()
			if err == nil {
				t.Fatalf("Community build allowed Engineer R7 flag %v", tc.args)
			}
			if got := exitcode.From(err); got != exitcode.Edition {
				t.Fatalf("exit code = %d (err=%v), want %d (Edition)", got, err, exitcode.Edition)
			}
			if !strings.Contains(err.Error()+stderr.String(), "Olivares AI Engineer") {
				t.Fatalf("edition refusal did not name Olivares AI Engineer: err=%v stderr=%q", err, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("refused flag wrote stdout: %q", stdout.String())
			}
			if _, statErr := os.Stat(target); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("refused flag created or left file %s (stat=%v)", target, statErr)
			}
		})
	}
}
