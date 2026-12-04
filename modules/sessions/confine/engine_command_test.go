// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"path/filepath"
	"slices"
	"testing"
)

// engineGrantReasons is every path the engine's own command is granted beside its caller's,
// with why. A grant added to EngineGrants without a line here fails the test below: the
// domain is what keeps the engine's git out of a folder the engine does not hold, so each
// path in it is a decision.
var engineGrantReasons = map[string]string{
	"/usr":             "the program, the commands it runs of its own and the libraries they load",
	"/bin":             "the program's directory where /usr is not merged; a link into /usr where it is",
	"/sbin":            "as /bin",
	"/lib":             "the loader and the libraries where /usr is not merged; a link into /usr where it is",
	"/lib32":           "as /lib",
	"/lib64":           "as /lib",
	"/libx32":          "as /lib",
	"/etc/ld.so.cache": "the loader's cache of where the libraries are",
	"/etc/passwd":      "the engine user's name, which git writes in a reflog line",
	"/dev/null":        "where the command's unused output goes",
}

func TestTheEngineCommandIsGrantedOnlyWhatHasAReason(t *testing.T) {
	own := filepath.Join(t.TempDir(), "bin")
	reasons := map[string]string{own: "the directory of a program installed outside the system directories"}
	for path, why := range engineGrantReasons {
		reasons[path] = why
	}
	read, device := EngineGrants(filepath.Join(own, "git"))
	granted := append(slices.Clone(read), device)
	for _, path := range granted {
		if reasons[path] == "" {
			t.Errorf("the engine's command is granted %s and no reason is written for it (engineGrantReasons)", path)
		}
	}
	if len(granted) != len(reasons) {
		t.Errorf("the engine's command is granted %d paths %v and %d reasons are written: one names a grant that is gone", len(granted), granted, len(reasons))
	}
	// Nowhere a person's folder can be registered under, and nothing a session's tool is
	// granted beyond the program directories.
	for _, never := range []string{"/", "/etc", "/opt", "/snap", "/proc", "/sys", "/nix", "/dev", "/dev/shm", "/dev/pts", "/home", "/srv", "/var", "/tmp", "/run"} {
		if slices.Contains(granted, never) {
			t.Errorf("the engine's command is granted %s", never)
		}
	}
	// A program in a system directory adds nothing; one in the Nix store adds the store,
	// where its libraries are, and not its own directory.
	if read, _ := EngineGrants("/usr/bin/olivares-no-such-program"); len(read) != len(engineGrantReasons)-1 {
		t.Errorf("a program in /usr/bin is granted %v, want the system grants alone", read)
	}
	read, _ = EngineGrants("/nix/store/abc-git-2.47/bin/git")
	if !slices.Contains(read, "/nix/store") || slices.Contains(read, "/nix/store/abc-git-2.47/bin") || len(read) != len(engineGrantReasons) {
		t.Errorf("a program in the Nix store is granted %v, want the system grants and /nix/store", read)
	}
}
