// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A TOOL'S LOGIN, PROBE OR VERSION CHECK CANNOT FIND ANOTHER PERSON'S HOME.
//
// Ana and Bruno each have an own-key profile home, and Ana a terminal home in the persons folder.
// A child the composition root starts outside the sessions runner for Bruno (his tool's login, on
// his own-key home) and a version probe given nothing there run as ConfinedToolCommand builds
// them. Named without the data directory (the product before the cover: Landlock path grants
// alone), Bruno's login finds Ana's home by stat; with it, Ana's homes are not in its view and
// Bruno's own home still lists.
func TestAToolChildCannotFindAnotherPersonsHome(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	serverOfPeople(t, nil, 2)
	data := toolChildData(t)
	homes := filepath.Join(data, ProfileHomesDirName)
	ana, bruno := filepath.Join(homes, "ppf_ana"), filepath.Join(homes, "ppf_bruno")
	anaTerminal := filepath.Join(data, "accounts", accounthome.PersonsDir, "tenant-acme", "ana", "home")
	if err := os.MkdirAll(anaTerminal, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := func(t *testing.T, dataDir string, policy confine.Policy) string {
		t.Helper()
		script := `for p in "$@"; do if [ -e "$p" ]; then echo "reached $p"; else echo "absent $p"; fi; done; ls "$OWN" >/dev/null 2>&1 && echo "own listed"`
		cmd, _, release, err := ConfinedToolCommand(context.Background(), ServerToolChild, toolChildWhat, dataDir, policy, "/bin/sh", "-c", script, "probe", ana, anaTerminal)
		if err != nil {
			t.Fatalf("ConfinedToolCommand: %v", err)
		}
		defer release()
		own := ""
		if len(policy.ReadWrite) > 0 {
			own = policy.ReadWrite[0]
		}
		cmd.Env = []string{"PATH=/usr/bin:/bin", "OWN=" + own}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("the child: %v: %s", err, out)
		}
		return string(out)
	}
	login := confine.Policy{ReadWrite: []string{bruno}, Protect: []string{data}}
	// A version probe writes nothing of a person's: its one writable folder is its own scratch, outside the data
	// directory (as a probe's temporary folder is).
	given := confine.Policy{ReadWrite: []string{t.TempDir()}, Protect: []string{data}}

	before := probe(t, "", login)
	if !strings.Contains(before, "reached "+ana) {
		t.Errorf("Bruno's login without the cover: %q; this test no longer shows what the cover closes", before)
	}
	for who, policy := range map[string]confine.Policy{"Bruno's login": login, "a version probe given nothing there": given} {
		got := probe(t, data, policy)
		for _, foreign := range []string{ana, anaTerminal} {
			if !strings.Contains(got, "absent "+foreign) {
				t.Errorf("%s: %q, want %s absent", who, got, foreign)
			}
		}
		if !strings.Contains(got, "own listed") {
			t.Errorf("%s lost its own home: %q", who, got)
		}
	}
}
