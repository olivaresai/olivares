// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// The session of the default sign-in has a HOME of its own, so it finds the account's Google
// Cloud credentials only where the launch says.
func TestAntigravityVertexSessionGetsItsGoogleCredentials(t *testing.T) {
	config := filepath.Join(t.TempDir(), ".gemini")
	file := filepath.Join(config, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(config, "antigravity-acp", "settings.json")
	const vertex = `{"auth":{"type":"agent-platform"},"gcp":{"project":"acme-prod-123","location":"global"}}`
	home := &ProviderHomeSnapshot{Driver: providerDriverAntigravity, AuthSource: AuthSourceAccountHome, ConfigHome: config, UserHome: t.TempDir()}
	m := New(WithDriverProgram(providerDriverAntigravity, "/opt/tools/agy"))
	given := func(p CreateRunParams, d childDecision) []string {
		t.Helper()
		p.ProviderHome = home
		var values []string
		for _, item := range m.childSpec(p, d).Env {
			if item.Name == envGoogleCredentials {
				values = append(values, item.Value)
			}
		}
		return values
	}
	want := func(name string, got []string, value ...string) {
		t.Helper()
		if len(got) != len(value) || (len(got) == 1 && got[0] != value[0]) {
			t.Errorf("%s: %s = %q, want %q", name, envGoogleCredentials, got, value)
		}
	}
	t.Setenv(envGoogleCredentials, "")

	write(settings, vertex)
	want("no file", given(CreateRunParams{}, childDecision{}))
	write(file, `{}`)
	want("the account's file", given(CreateRunParams{}, childDecision{}), file)
	want("a secret of the launch", given(CreateRunParams{secretEnvValues: []EnvVar{{Name: envGoogleCredentials, Value: "/given"}}}, childDecision{}), "/given")
	want("a provider's key", given(CreateRunParams{}, childDecision{cred: Credential{bound: BoundProvider{Kind: ProviderKindGemini}}}))
	want("a name the server does not set", given(CreateRunParams{EnvAllow: []string{envGoogleCredentials}}, childDecision{}), file)
	t.Setenv(envGoogleCredentials, "/server/adc.json")
	want("the server's own, forwarded", given(CreateRunParams{EnvAllow: []string{envGoogleCredentials}}, childDecision{}))
	write(settings, `{"auth":{"type":"oauth-personal"}}`)
	want("a Google account", given(CreateRunParams{}, childDecision{}))
}

// A named Vertex AI account without credentials still starts when the launch brings them.
func TestAntigravityLaunchMayBringItsGoogleCredentials(t *testing.T) {
	config := filepath.Join(t.TempDir(), ".gemini")
	if err := os.MkdirAll(filepath.Join(config, "antigravity-acp"), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(config, "antigravity-acp", "settings.json")
	if err := os.WriteFile(settings, []byte(`{"auth":{"type":"agent-platform"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	signedOut := &codedRunErr{conflictErr("not signed in"), resolveCodeNothingToRunOn}
	home := &ProviderHomeSnapshot{Driver: providerDriverAntigravity, ConfigHome: config}
	secret := CreateRunParams{ProviderHome: home, SecretEnv: []SecretEnvRef{{Env: envGoogleCredentials, Secret: "env/adc"}}}
	if !bringsGoogleCredentials(secret, signedOut) {
		t.Error("a launch with the credentials in a secret is refused")
	}
	if bringsGoogleCredentials(CreateRunParams{ProviderHome: home}, signedOut) {
		t.Error("a launch without credentials passes")
	}
	if bringsGoogleCredentials(secret, &codedRunErr{conflictErr("not installed"), resolveCodeToolNotInstalled}) {
		t.Error("another refusal passes")
	}
	if err := os.WriteFile(settings, []byte(`{"auth":{"type":"oauth-personal"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if bringsGoogleCredentials(secret, signedOut) {
		t.Error("a signed-out Google account passes")
	}
}
