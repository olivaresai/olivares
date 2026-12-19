// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestSplitCSVCoverage(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{name: "nil slice", in: nil, want: nil},
		{name: "empty slice", in: []string{}, want: nil},
		{name: "single value", in: []string{"eu"}, want: []string{"eu"}},
		{name: "comma-separated with spaces", in: []string{" eu , us , ap "}, want: []string{"eu", "us", "ap"}},
		{name: "mixed multi-entry and commas", in: []string{"eu,us", " ap ", ", ,"}, want: []string{"eu", "us", "ap"}},
		{name: "only delimiters and blanks", in: []string{",", "  ,  "}, want: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitCSV(tc.in)
			if !slices.Equal(got, tc.want) {
				t.Errorf("splitCSV(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestEnvFileHoldsConfigAndForce(t *testing.T) {
	dir := t.TempDir()

	writeFile := func(name string, body []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	defaultTemplate := writeFile("template.env", []byte("# package defaults\n\nOLIVARES_LISTEN=\nOLIVARES_DSN=\"\"\nOLIVARES_KEY=''\n"))
	crTemplate := writeFile("cr-template.env", []byte("# comment\rOLIVARES_LISTEN=\r"))
	configured := writeFile("configured.env", []byte("# comment\nOLIVARES_LISTEN=127.0.0.1:8443\n"))
	malformedNoEq := writeFile("malformed.env", []byte("NOT_A_KEY_VALUE_LINE\n"))
	emptyKey := writeFile("emptykey.env", []byte("=value\n"))
	oversized := writeFile("oversized.env", bytes.Repeat([]byte("#\n"), (64<<10)/2+2))

	symlinkPath := filepath.Join(dir, "link.env")
	if err := os.Symlink(defaultTemplate, symlinkPath); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(dir, "subdir.env")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		path       string
		wantHolds  bool
		wantForceF bool
	}{
		{name: "template with comments and empty values", path: defaultTemplate, wantHolds: false, wantForceF: true},
		{name: "bare carriage-return line endings", path: crTemplate, wantHolds: false, wantForceF: true},
		{name: "file with non-empty value", path: configured, wantHolds: true, wantForceF: false},
		{name: "malformed line without equals", path: malformedNoEq, wantHolds: true, wantForceF: false},
		{name: "empty key before equals", path: emptyKey, wantHolds: true, wantForceF: false},
		{name: "oversized file over 64KiB", path: oversized, wantHolds: true, wantForceF: false},
		{name: "symlink counts as configured", path: symlinkPath, wantHolds: true, wantForceF: false},
		{name: "directory counts as configured", path: subDir, wantHolds: true, wantForceF: false},
		{name: "missing file counts as configured", path: filepath.Join(dir, "missing.env"), wantHolds: true, wantForceF: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := envFileHoldsConfig(tc.path); got != tc.wantHolds {
				t.Errorf("envFileHoldsConfig() = %t, want %t", got, tc.wantHolds)
			}
			if got := envFileForce(tc.path, false); got != tc.wantForceF {
				t.Errorf("envFileForce(false) = %t, want %t", got, tc.wantForceF)
			}
			if !envFileForce(tc.path, true) {
				t.Errorf("envFileForce(true) = false, want true")
			}
		})
	}
}

func TestRefuseExistingAndWriteFileGuarded(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "olivares.env")

	if err := refuseExisting(target, false); err != nil {
		t.Fatalf("refuseExisting(absent, false) = %v, want nil", err)
	}

	if err := writeFileGuarded(target, []byte("FIRST=1\n"), 0o600, false); err != nil {
		t.Fatalf("initial writeFileGuarded: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("initial perm = %#o, want 0600", perm)
	}

	if err := refuseExisting(target, false); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("refuseExisting(existing, false) = %v, want already-exists refusal", err)
	}
	if err := refuseExisting(target, true); err != nil {
		t.Errorf("refuseExisting(existing, true) = %v, want nil", err)
	}
	if err := writeFileGuarded(target, []byte("SECOND=2\n"), 0o600, false); err == nil {
		t.Fatal("writeFileGuarded(force=false) overwrote existing file")
	}

	// Loosen permissions before force-overwrite and confirm both the backup and
	// rewritten target enforce the tight requested mode.
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileGuarded(target, []byte("SECOND=2\n"), 0o600, true); err != nil {
		t.Fatalf("force writeFileGuarded: %v", err)
	}

	gotBody, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBody) != "SECOND=2\n" {
		t.Errorf("target content = %q, want %q", string(gotBody), "SECOND=2\n")
	}
	info, err = os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("overwritten target perm = %#o, want 0600", perm)
	}

	bakPath := target + ".bak"
	bakBody, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(bakBody) != "FIRST=1\n" {
		t.Errorf("backup content = %q, want %q", string(bakBody), "FIRST=1\n")
	}
	bakInfo, err := os.Stat(bakPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := bakInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("backup perm = %#o, want 0600", perm)
	}
}

func TestWriteEffectiveConfigAndUnrecognizedError(t *testing.T) {
	effective := map[string]string{
		"OLIVARES_REGION": "eu",
		"OLIVARES_ACTOR":  "operator",
		"OLIVARES_TOKEN":  redactedConfigValue,
	}

	t.Run("text mode sorts keys deterministically", func(t *testing.T) {
		var buf bytes.Buffer
		cmd := &cobra.Command{Use: "effective"}
		cmd.SetOut(&buf)

		if err := writeEffectiveConfig(cmd, effective); err != nil {
			t.Fatalf("writeEffectiveConfig(text): %v", err)
		}
		want := "OLIVARES_ACTOR=operator\nOLIVARES_REGION=eu\nOLIVARES_TOKEN=<redacted>\n"
		if buf.String() != want {
			t.Errorf("text output = %q, want %q", buf.String(), want)
		}
	})

	t.Run("json mode outputs valid object", func(t *testing.T) {
		var buf bytes.Buffer
		cmd := &cobra.Command{Use: "effective"}
		cmd.Flags().StringP("output", "o", "json", "")
		cmd.SetOut(&buf)

		if err := writeEffectiveConfig(cmd, effective); err != nil {
			t.Fatalf("writeEffectiveConfig(json): %v", err)
		}
		var decoded map[string]string
		if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
			t.Fatalf("json.Unmarshal(%q): %v", buf.String(), err)
		}
		if decoded["OLIVARES_TOKEN"] != redactedConfigValue || decoded["OLIVARES_REGION"] != "eu" {
			t.Errorf("decoded = %#v, want redacted token and region=eu", decoded)
		}
	})

	t.Run("unrecognizedConfigEnvError formats all keys", func(t *testing.T) {
		err := unrecognizedConfigEnvError([]string{"OLIVARES_A_BAD", "OLIVARES_B_BAD"})
		if err == nil {
			t.Fatal("expected non-nil error")
		}
		if !strings.Contains(err.Error(), "OLIVARES_A_BAD") || !strings.Contains(err.Error(), "OLIVARES_B_BAD") {
			t.Errorf("unexpected error text: %v", err)
		}
	})
}

func clearUnknownConfigEnvForCoverage(t *testing.T) {
	t.Helper()
	for _, key := range unknownConfigEnvKeys(os.Environ()) {
		prev, had := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, prev)
			}
		})
	}
}

func TestConfigValidateAndEffectiveCommands(t *testing.T) {
	t.Run("validate succeeds in text and json modes on clean environment", func(t *testing.T) {
		clearUnknownConfigEnvForCoverage(t)

		var textOut bytes.Buffer
		cmd := configValidateCmd()
		cmd.SetOut(&textOut)
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("config validate (text): %v", err)
		}
		if strings.TrimSpace(textOut.String()) != configValidateOKLine {
			t.Errorf("text output = %q, want %q", textOut.String(), configValidateOKLine)
		}

		var jsonOut bytes.Buffer
		root := &cobra.Command{Use: "olivares"}
		root.PersistentFlags().VarP(&outputFlagValue{}, "output", "o", "")
		root.AddCommand(configValidateCmd())
		root.SetOut(&jsonOut)
		root.SetArgs([]string{"validate", "-o", "json"})
		if err := root.Execute(); err != nil {
			t.Fatalf("config validate (-o json): %v", err)
		}
		var res configValidateResult
		if err := json.Unmarshal(jsonOut.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal validate json: %v", err)
		}
		if !res.Valid {
			t.Errorf("Valid = false, want true")
		}
	})

	t.Run("validate fails when unrecognized OLIVARES_* env key is set", func(t *testing.T) {
		clearUnknownConfigEnvForCoverage(t)
		const badKey = "OLIVARES_COVERAGE_UNKNOWN_KEY"
		t.Setenv(badKey, "1")

		cmd := configValidateCmd()
		cmd.SetArgs([]string{})
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), badKey) {
			t.Fatalf("config validate error = %v, want error naming %s", err, badKey)
		}
	})

	t.Run("effective respects strict flag and OLIVARES_CONFIG_STRICT env", func(t *testing.T) {
		clearUnknownConfigEnvForCoverage(t)
		const badKey = "OLIVARES_COVERAGE_UNKNOWN_EFFECTIVE_KEY"
		t.Setenv(badKey, "value")
		t.Setenv(envConfigStrict, "")

		var out bytes.Buffer
		cmd := configEffectiveCmd()
		cmd.SetOut(&out)
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("non-strict config effective returned unexpected error: %v", err)
		}

		strictCmd := configEffectiveCmd()
		strictCmd.SetOut(&bytes.Buffer{})
		strictCmd.SetArgs([]string{"--strict"})
		if err := strictCmd.Execute(); err == nil || !strings.Contains(err.Error(), badKey) {
			t.Fatalf("--strict error = %v, want error naming %s", err, badKey)
		}

		t.Setenv(envConfigStrict, "1")
		envStrictCmd := configEffectiveCmd()
		envStrictCmd.SetOut(&bytes.Buffer{})
		envStrictCmd.SetArgs([]string{})
		if err := envStrictCmd.Execute(); err == nil || !strings.Contains(err.Error(), badKey) {
			t.Fatalf("OLIVARES_CONFIG_STRICT=1 error = %v, want error naming %s", err, badKey)
		}
	})
}
