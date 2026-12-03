// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// Census (journey 7 row J7.5): every session tool of the catalog is installed by
// this server as an executable named by the tool's own program, in its release's bin
// (<tools>/<driver>/<release>/bin/<program>). That is what a person's terminal puts on its
// PATH, so the person runs the tool by the name its vendor documents. A tool added to the
// catalog with no installer, with an installer this census does not know, or whose release
// places its executable under another name or elsewhere, fails here: add it, and check that
// the terminal finds it (modules/sessions TestTerminalRunsEachManagedToolThePersonMayUseByName).
func TestEverySessionToolInstallsItsProgramInItsReleaseBin(t *testing.T) {
	keys := driverfacts.SessionKeys()
	if len(keys) == 0 {
		t.Fatal("the catalog names no session tool")
	}
	for _, key := range keys {
		facts, _ := driverfacts.Lookup(key)
		var entries []string
		switch facts.Installer {
		case "":
			t.Errorf("%s is a session tool with no installer: the server has no release of it to offer in a terminal", key)
			continue
		case driverfacts.InstallManifest:
			// The signed manifest's Linux binary must be named claudeDriver (claude.go Resolve).
			entries = []string{"bin/" + claudeDriver}
		case driverfacts.InstallPackage:
			// The closed grok-bin-v1 layout (ExpectedLayout.validate) and its destination.
			entries = []string{"bin/" + DriverGrok}
		case driverfacts.InstallOriginTarball:
			entries = []string{cursorLayout().EntryPoint}
		case driverfacts.InstallRegistry:
			// The wrapper of the registry layout, on each platform the snapshot carries.
			for _, vendor := range registryPlatforms {
				if layout, ok := registryLayout(key, vendor); ok {
					entries = append(entries, layout.EntryPoint)
				}
			}
			if len(entries) == 0 {
				t.Errorf("%s has no registry build this server installs", key)
			}
		case driverfacts.InstallRelease:
			entries = []string{releaseArchiveLayout(key).EntryPoint}
			if key == DriverCodex {
				legacy, _ := codexArchiveV1("linux-x64")
				entries = append(entries, legacy.EntryPoint)
			}
		default:
			t.Errorf("%s uses installer %q, which this census does not know: say where its release places the executable", key, facts.Installer)
			continue
		}
		for _, entry := range entries {
			if filepath.Dir(entry) != "bin" || filepath.Base(entry) != facts.Program {
				t.Errorf("%s's release places its executable at %q; a person's terminal runs it by its program name %q from the release's bin, so want bin/%s",
					key, entry, facts.Program, facts.Program)
			}
		}
	}
}
