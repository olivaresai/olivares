// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package editionswitch

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// A plain-http license service is accepted only at a literal loopback address and only with the root opt-in; anything
// else is refused before the channel credential is written, and nothing is left on disk.
func TestPlainHTTPLicenseServiceOnlyAtALoopbackAddress(t *testing.T) {
	origin := func(value string, allow bool) (string, error) {
		env := filepath.Join(t.TempDir(), "license-service.env")
		if err := os.WriteFile(env, []byte("OLIVARES_LICENSE_SERVICE="+value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return resolveRootOrigin(Config{ServiceEnvPath: env}, allow)
	}
	for _, ok := range []string{"http://127.0.0.1:8787", "http://127.8.9.10:8787", "http://[::1]:8787"} {
		if got, err := origin(ok, true); err != nil || got != ok {
			t.Fatalf("%s with the opt-in: %q, %v", ok, got, err)
		}
		if _, err := origin(ok, false); err == nil {
			t.Fatalf("%s accepted without the opt-in", ok)
		}
	}
	for _, bad := range []string{"http://localhost:8787", "http://10.0.0.5:8787", "http://licenses.olivares.ai", "http://127.0.0.1.nip.io:8787"} {
		_, err := origin(bad, true)
		if err == nil || !strings.Contains(err.Error(), "loopback address") {
			t.Fatalf("%s: not refused with its reason: %v", bad, err)
		}
	}
	if got, err := origin("https://licenses.olivares.ai", false); err != nil || got != "https://licenses.olivares.ai" {
		t.Fatalf("https changed: %q, %v", got, err)
	}

	for _, m := range []string{entitledrepo.ManagerAPT, entitledrepo.ManagerDNF, entitledrepo.ManagerZypper} {
		root := t.TempDir()
		for _, bad := range []string{"http://10.0.0.5:8787", "http://localhost:8787"} {
			if err := writeChannel(root, m, bad, "tok123", true); err == nil {
				t.Fatalf("%s %s: the channel was written", m, bad)
			}
		}
		if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && p != root {
				t.Errorf("%s: %s left behind by a refused channel", m, p)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeChannel(root, m, "http://127.0.0.1:8787", "tok123", true); err != nil {
			t.Fatalf("%s: loopback channel: %v", m, err)
		}
	}
}
