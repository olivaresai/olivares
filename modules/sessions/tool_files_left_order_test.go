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
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// THE NEXT START MASKS A DEAD ENGINE'S RUN IN THE SAME ORDER AS A SESSION'S END.
//
// A run a dead engine left is masked at the next start from the account its launch left: the
// tool's own folder first, its XDG homes after, as at a session's end, so a cache that takes the
// mask's time cannot leave the tool's transcript holding a value. An account an earlier engine
// wrote names the XDG homes among the tool's own folders: they are still masked last.
func TestTheNextStartMasksTheToolsOwnFilesBeforeItsXDGHomes(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "account with its XDG homes apart"
		if legacy {
			name = "account an earlier engine wrote"
		}
		t.Run(name, func(t *testing.T) {
			m, tenant := leftRunHarness(t)
			data := t.TempDir()
			m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
			confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
			t.Cleanup(func() { confine.UseChildTempRoot("") })

			runRef := string(model.NewID())
			run := filepath.Join(data, "run", runRef)
			home := filepath.Join(t.TempDir(), "profile-homes", "claude")
			config, cache := filepath.Join(home, ".claude"), filepath.Join(home, ".cache")
			seedLeftRun(t, m, tenant, runRef, config, home, "env/github")
			manifest := toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: []string{config}, XDG: []string{cache},
				Since: time.Now().Add(-time.Minute), Secrets: []string{"env/github"}}
			if legacy {
				// Sorted, as an earlier engine kept them: the cache before the tool's own folder.
				manifest.Roots, manifest.XDG = []string{cache, config}, nil
			}
			raw, _ := json.Marshal(manifest)
			transcript := filepath.Join(config, "projects", "-work", "s.jsonl")
			logged := filepath.Join(cache, "tool", "debug.log")
			for path, body := range map[string]string{
				filepath.Join(run, toolFilesManifestName): string(raw),
				transcript: `{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=` + secretCanary + `"}]}}` + "\n",
				logged:     "env GITHUB_TOKEN=" + secretCanary + "\n",
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var mu sync.Mutex
			var order []string
			saved := maskedOne
			t.Cleanup(func() { maskedOne = saved })
			maskedOne = func(path string) {
				mu.Lock()
				order = append(order, path)
				mu.Unlock()
			}

			sweptRunRoots.Delete(filepath.Join(data, "run"))
			m.sweepRunFiles()

			for _, path := range []string{transcript, logged} {
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(got), secretCanary) {
					t.Errorf("%s still holds the attached secret after the next start", path)
				}
			}
			own := slices.IndexFunc(order, func(p string) bool { return p == transcript })
			xdg := slices.IndexFunc(order, func(p string) bool { return p == logged })
			if own < 0 || xdg < 0 || own > xdg {
				t.Errorf("the next start looked at %v: want the tool's own transcript before its cache", order)
			}
			if _, err := os.Stat(run); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the dead engine's run directory is still there (%v)", err)
			}
		})
	}
}
