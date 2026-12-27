// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sandboxrt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A runsc that starts nothing says why on its error output, and a guest harness that fails says it
// in its result. A run that ends in «exited 128» and no more leaves the operator with nothing to
// repair.
func TestGVisorRunSaysWhyItFailed(t *testing.T) {
	for name, tc := range map[string]struct{ run, want string }{
		"runsc":   {`echo 'loading the bundle' >&2; echo 'running container: cannot create sandbox: operation not permitted' >&2; exit 128`, "exited 128: running container: cannot create sandbox: operation not permitted"},
		"harness": {`echo '{"steps":[],"error":"target not reached through proxy"}'; echo 'exit status 1' >&2; exit 1`, "exited 1: target not reached through proxy"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			runsc := filepath.Join(dir, "runsc")
			script := "#!/bin/sh\nfor arg; do\n  case \"$arg\" in\n  --version|delete) exit 0 ;;\n  state) exit 1 ;;\n  run) " + tc.run + " ;;\n  esac\ndone\n"
			if err := os.WriteFile(runsc, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			engine := New(WithBackend(NewGVisorBackend(GVisorConfig{Binary: runsc, RootfsDir: dir, BundleRoot: filepath.Join(dir, "bundles")})))
			_, err := engine.Run(context.Background(), Job{RunID: "run", Steps: []Step{{Key: "a", Input: "b"}}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the run failed with %v, want %q", err, tc.want)
			}
		})
	}
}
