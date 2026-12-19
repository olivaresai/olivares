// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeconfig

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestKnownAuthModeAndOctalModeP47(t *testing.T) {
	for _, valid := range []string{
		string(authCloudProvider),
		string(authAuthToken),
		string(authAPIKey),
		string(authAPIKeyHelper),
		string(authOAuthToken),
		string(authSubscription),
	} {
		if !knownAuthMode(valid) {
			t.Errorf("knownAuthMode(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{"", "none", "unknown", "API_KEY"} {
		if knownAuthMode(invalid) {
			t.Errorf("knownAuthMode(%q) = true, want false", invalid)
		}
	}

	for _, tc := range []struct {
		mode os.FileMode
		want string
	}{
		{0o600, "0600"},
		{0o640, "0640"},
		{0o644, "0644"},
		{0o755, "0755"},
	} {
		if got := octalMode(tc.mode); got != tc.want {
			t.Errorf("octalMode(%o) = %q, want %q", tc.mode, got, tc.want)
		}
	}
}

func TestFeederEnvAndPlatformHelpersP47(t *testing.T) {
	envMap := map[string]string{
		"SET_NONEMPTY": "present",
		"SET_BLANK":    "   ",
		"FLAG_ZERO":    "0",
		"FLAG_FALSE":   "FALSE",
		"FLAG_NO":      "no",
		"FLAG_OFF":     "off",
		"FLAG_ONE":     "1",
		"FLAG_TRUE":    "true",
		envConfigDir:   " /custom/claude ",
	}
	f := &Feeder{
		lookupEnv: func(k string) (string, bool) {
			v, ok := envMap[k]
			return v, ok
		},
		homeDir: func() (string, error) { return "/home/tester", nil },
		goos:    "darwin",
	}

	if !f.envSet("SET_NONEMPTY") || f.envSet("SET_BLANK") || f.envSet("UNSET_KEY") {
		t.Fatal("envSet returned unexpected result")
	}

	for _, off := range []string{"UNSET_KEY", "SET_BLANK", "FLAG_ZERO", "FLAG_FALSE", "FLAG_NO", "FLAG_OFF"} {
		if f.envEnabled(off) {
			t.Errorf("envEnabled(%q) = true, want false", off)
		}
	}
	for _, on := range []string{"FLAG_ONE", "FLAG_TRUE"} {
		if !f.envEnabled(on) {
			t.Errorf("envEnabled(%q) = false, want true", on)
		}
	}

	if got := f.platform(); got != "darwin" {
		t.Fatalf("platform() = %q, want darwin", got)
	}
	if got := f.resolveConfigDir(); got != "/custom/claude" {
		t.Fatalf("resolveConfigDir(env override) = %q, want /custom/claude", got)
	}

	// Falls back to homeDir/.claude when CLAUDE_CONFIG_DIR is absent.
	delete(envMap, envConfigDir)
	if got := f.resolveConfigDir(); got != filepath.Join("/home/tester", ".claude") {
		t.Fatalf("resolveConfigDir(home fallback) = %q", got)
	}

	// Returns empty string when both env and homeDir fail.
	f.homeDir = func() (string, error) { return "", errors.New("no home") }
	if got := f.resolveConfigDir(); got != "" {
		t.Fatalf("resolveConfigDir(error) = %q, want empty", got)
	}
}

func TestStatCredentialsAndAPIKeyHelperSetP47(t *testing.T) {
	if st := statCredentials(""); st.present {
		t.Fatalf("statCredentials(\"\") = %+v, want not present", st)
	}
	if apiKeyHelperSet("") {
		t.Fatal("apiKeyHelperSet(\"\") = true, want false")
	}

	dir := t.TempDir()
	if st := statCredentials(dir); st.present {
		t.Fatalf("missing .credentials.json = %+v, want not present", st)
	}
	if apiKeyHelperSet(dir) {
		t.Fatal("missing settings files should return false")
	}

	// A directory named .credentials.json is ignored.
	dirCreds := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirCreds, ".cred"+"entials.json"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if st := statCredentials(dirCreds); st.present {
		t.Fatalf("directory .credentials.json = %+v, want not present", st)
	}

	// 0600 credentials file is present and not over-permissioned.
	credsPath := filepath.Join(dir, ".cred"+"entials.json")
	if err := os.WriteFile(credsPath, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write creds: %v", err)
	}
	if err := os.Chmod(credsPath, 0o600); err != nil {
		t.Fatalf("chmod 0600: %v", err)
	}
	st := statCredentials(dir)
	if !st.present || st.overPermissioned || st.mode != 0o600 {
		t.Fatalf("0600 creds state = %+v, want present, not overPermissioned, 0600", st)
	}

	// 0644 credentials file is flagged over-permissioned.
	if err := os.Chmod(credsPath, 0o644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	st = statCredentials(dir)
	if !st.present || !st.overPermissioned || st.mode != 0o644 {
		t.Fatalf("0644 creds state = %+v, want present, overPermissioned, 0644", st)
	}

	// Blank apiKeyHelper does not count; settings.local.json non-empty counts.
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"apiKeyHelper":"   "}`), 0o600); err != nil {
		t.Fatalf("write settings.json: %v", err)
	}
	if apiKeyHelperSet(dir) {
		t.Fatal("blank apiKeyHelper should return false")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.local.json"), []byte(`{"apiKeyHelper":"/usr/local/bin/helper"}`), 0o600); err != nil {
		t.Fatalf("write settings.local.json: %v", err)
	}
	if !apiKeyHelperSet(dir) {
		t.Fatal("settings.local.json with apiKeyHelper should return true")
	}
}

func TestAuthFindingBuilderP47(t *testing.T) {
	at := time.Date(2026, 6, 20, 15, 0, 0, 0, time.UTC)
	f1 := authFinding("host-a", model.SeverityMedium, "test title", "key-one", at)
	f2 := authFinding("host-a", model.SeverityMedium, "test title", "key-two", at)

	if f1.Kind != findingAuthPosture || f1.SubjectKind != subjectHost || f1.SubjectRef != "host-a" {
		t.Fatalf("unexpected authFinding metadata: %+v", f1)
	}
	if f1.Severity != model.SeverityMedium || !f1.OccurredAt.Equal(at) {
		t.Fatalf("unexpected severity/time: %+v", f1)
	}
	if f1.DetailHash == "" || f1.DetailHash == f2.DetailHash {
		t.Fatalf("expected non-empty distinct detail hashes, got %q and %q", f1.DetailHash, f2.DetailHash)
	}
}
