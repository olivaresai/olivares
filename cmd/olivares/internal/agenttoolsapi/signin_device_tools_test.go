// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// Kimi Code, Muse Code and GitHub Copilot sign in from the console through their own device
// login: each prints a link with a one-time code the person approves in a browser on any
// machine. Their lines, as the tools print them (Kimi Code 2.7.3, Muse Code 1.4.24), give
// the link and the code; Copilot's login is asked for its device code, since its default on
// a host it does not take for remote is a loopback callback no other machine can complete.
func TestDeviceLoginsOfKimiMuseAndCopilot(t *testing.T) {
	for _, c := range []struct {
		driver, line, url, code string
	}{
		{"kimi-code", "Opening browser for Kimi device login: https://www.kimi.com/code/authorize_device?user_code=YGLA-1C1S", "https://www.kimi.com/code/authorize_device?user_code=YGLA-1C1S", "YGLA-1C1S"},
		{"muse-code", "  https://auth.meta.com/oauth/device/?code=QQSC-DHQZ", "https://auth.meta.com/oauth/device/?code=QQSC-DHQZ", "QQSC-DHQZ"},
	} {
		if !deviceSignIn(c.driver) || !validSignInDriver(c.driver) {
			t.Errorf("%s does not sign in by device code", c.driver)
		}
		if got := firstURL.FindString(c.line); got != c.url {
			t.Errorf("%s link = %q, want %q", c.driver, got, c.url)
		}
		if got := userCodeIn(c.driver, c.line); got != c.code {
			t.Errorf("%s code = %q, want %q", c.driver, got, c.code)
		}
	}
	facts, _ := driverfacts.Lookup("github-copilot")
	if !slices.Equal(facts.LoginArgs, []string{"login", "--device-code"}) {
		t.Errorf("Copilot login args = %v, want its device code flow", facts.LoginArgs)
	}
}

// The console relays a link only on a host the tool's own login names, as the terminal
// does: an address a tool prints before its sign-in link (a notice) is not relayed as it.
func TestSignInRelaysOnlyTheToolsLoginHost(t *testing.T) {
	for _, c := range []struct {
		driver, link string
		want         bool
	}{
		{"kimi-code", "https://www.kimi.com/code/authorize_device?user_code=YGLA-1C1S", true},
		{"kimi-code", "https://example.com/release-notes", false},
		{"kimi-code", "https://www.kimi.com.example/code", false},
		{"muse-code", "https://auth.meta.com/oauth/device/?code=QQSC-DHQZ", true},
		{"github-copilot", "https://github.com/login/device", true},
		{"github-copilot", "https://gh.io/copilot-notice", false},
		{"claude", "https://claude.ai/oauth/authorize?code=true", true},
		{"codex", "https://auth.openai.com/codex/device", true},
		{"codex", "https://status.openai.com/", false},
	} {
		facts, ok := driverfacts.Lookup(c.driver)
		if !ok {
			t.Fatalf("no facts for %s", c.driver)
		}
		if got := toolLoginLink(facts, c.link); got != c.want {
			t.Errorf("%s %s relayed = %v, want %v", c.driver, c.link, got, c.want)
		}
	}
	if !toolLoginLink(driverfacts.Facts{}, "https://example.com/x") {
		t.Error("a tool that names no login host must keep its first link")
	}
}

// The status of a Kimi Code or Muse Code login is read without starting the tool: the
// presence of the non-empty token file its own login writes, never its contents.
func TestKimiAndMuseSignInStatusReadsTheirLoginFile(t *testing.T) {
	home := t.TempDir()
	kimi := filepath.Join(home, ".kimi-code")
	if err := os.MkdirAll(filepath.Join(kimi, "credentials"), 0o700); err != nil {
		t.Fatal(err)
	}
	if nonEmptyFileIn(filepath.Join(kimi, "credentials"), ".json") {
		t.Fatal("an empty credentials folder reads as signed in")
	}
	if err := os.WriteFile(filepath.Join(kimi, "credentials", "kimi-code.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if nonEmptyFileIn(filepath.Join(kimi, "credentials"), ".json") {
		t.Fatal("an empty token file reads as signed in")
	}
	if err := os.WriteFile(filepath.Join(kimi, "credentials", "kimi-code.json"), []byte(`{"t":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !nonEmptyFileIn(filepath.Join(kimi, "credentials"), ".json") {
		t.Fatal("Kimi Code's token file does not read as signed in")
	}

	env := []string{"HOME=" + home, "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share", "muse")}
	museLogin := credentialFile("muse-code", home, env)
	if want := filepath.Join(home, ".config", "muse", "auth.json"); museLogin != want {
		t.Fatalf("Muse Code's login file = %q, want %q (its configuration root)", museLogin, want)
	}
	if got := credentialFile("muse-code", home, append(env, "XDG_CONFIG_HOME=/srv/cfg")); got != "/srv/cfg/muse/auth.json" {
		t.Fatalf("Muse Code's login file under XDG_CONFIG_HOME = %q", got)
	}
	if nonEmptyFile(museLogin) {
		t.Fatal("a missing Muse login reads as signed in")
	}
	if err := os.MkdirAll(filepath.Dir(museLogin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(museLogin, []byte(`{"schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !nonEmptyFile(museLogin) {
		t.Fatal("Muse Code's auth.json does not read as signed in")
	}
}
