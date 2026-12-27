// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// envGoogleCredentials names the file of Google Cloud Application Default Credentials.
const envGoogleCredentials = "GOOGLE_APPLICATION_CREDENTIALS"

// antigravityCredentialsEnv points an Antigravity session signed in with Vertex AI at its
// account's Google Cloud credentials. The tool looks for them under HOME otherwise, and the
// session of the default sign-in has a HOME of its own. A launch that already names the
// variable (given) or forwards the server's keeps it, and a session on a provider's key gets
// none.
func antigravityCredentialsEnv(p CreateRunParams, bound BoundProvider, given ...[]EnvVar) []EnvVar {
	home := p.ProviderHome
	if home == nil || home.Driver != providerDriverAntigravity || bound.Kind != "" || forwardsGoogleCredentials(p) || !antigravityOnVertex(home) {
		return nil
	}
	for _, env := range given {
		if slices.ContainsFunc(env, func(v EnvVar) bool { return v.Name == envGoogleCredentials }) {
			return nil
		}
	}
	root, err := os.OpenRoot(home.ConfigHome)
	if err != nil {
		return nil
	}
	defer root.Close()
	rel := filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile)
	if info, err := root.Lstat(rel); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return []EnvVar{{Name: envGoogleCredentials, Value: filepath.Join(home.ConfigHome, rel)}}
}

// antigravityOnVertex says whether the home's sign-in is Vertex AI.
func antigravityOnVertex(home *ProviderHomeSnapshot) bool {
	root, err := os.OpenRoot(home.ConfigHome)
	if err != nil {
		return false
	}
	defer root.Close()
	raw, err := readSmallRegularFile(root, filepath.Join("antigravity-acp", "settings.json"))
	if err != nil {
		return false
	}
	var settings struct {
		Auth struct {
			Type string `json:"type"`
		} `json:"auth"`
	}
	return json.Unmarshal(raw, &settings) == nil && strings.TrimSpace(settings.Auth.Type) == "agent-platform"
}

func forwardsGoogleCredentials(p CreateRunParams) bool {
	return slices.Contains(p.EnvAllow, envGoogleCredentials) && os.Getenv(envGoogleCredentials) != ""
}

// bringsGoogleCredentials says whether err, a named account's «not signed in», does not hold
// for this launch: a Vertex AI account without credentials of its own whose launch brings them
// in a secret or from the server's environment.
func bringsGoogleCredentials(p CreateRunParams, err error) bool {
	var coded *codedRunErr
	if !errors.As(err, &coded) || coded.code != resolveCodeNothingToRunOn ||
		p.ProviderHome == nil || p.ProviderHome.Driver != providerDriverAntigravity || !antigravityOnVertex(p.ProviderHome) {
		return false
	}
	return forwardsGoogleCredentials(p) ||
		slices.ContainsFunc(p.SecretEnv, func(ref SecretEnvRef) bool { return ref.Env == envGoogleCredentials })
}
