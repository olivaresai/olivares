// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/runtime/sandboxrt"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/gitguard"
)

// The package's TestMain, in a file every build carries (it lived in cmd_security_drill_test.go,
// which the Community build does not carry).

// beforeTests, when a build-tagged test file sets it, runs once after every init and
// before the tests.
var beforeTests func()

func TestMain(m *testing.M) {
	if gitguard.Invoked(os.Args) {
		os.Exit(gitguard.Main(os.Args))
	}
	if len(os.Args) == 2 && os.Args[1] == sandboxrt.ConfinedGuestArg {
		os.Exit(sandboxrt.RunConfinedGuest())
	}
	if len(os.Args) > 1 && os.Args[1] == confine.HelperArg {
		os.Exit(sessions.RunConfinementHelper(os.Args[2:]))
	}
	if len(os.Args) == 2 && os.Args[1] == secure.DNS01HelperArg {
		os.Exit(secure.RunDNS01Helper())
	}
	if len(os.Args) == 2 && os.Args[1] == sessions.PersonHomeRetireHelperArg {
		os.Exit(sessions.RunPersonHomeRetireHelper(os.Stdin, os.Stderr))
	}
	// A backup packs, and a restore writes back, the accounts tree in a child of this
	// program (dr_tree_child.go): here, this binary run as the CLI. A test that asks for it
	// (treeChildEnv) learns what each child ran.
	if len(os.Args) > 2 && os.Args[1] == "dr" && (os.Args[2] == "tree-pack" || os.Args[2] == "tree-unpack") {
		if log := os.Getenv(treeChildEnv); log != "" {
			f, err := os.OpenFile(log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
			if err == nil {
				_, err = f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
				err = errors.Join(err, f.Close())
			}
			if err != nil {
				os.Exit(70)
			}
		}
		// A test that shows the accounts tree is masked in the child, not before it, hands the
		// child its request without the values to mask (treeChildNoMaskEnv).
		if os.Args[2] == "tree-pack" && os.Getenv(treeChildNoMaskEnv) != "" {
			raw, err := io.ReadAll(os.Stdin)
			var req map[string]json.RawMessage
			if err == nil {
				err = json.Unmarshal(raw, &req)
			}
			if err != nil {
				os.Exit(70)
			}
			delete(req, "mask")
			raw, _ = json.Marshal(req)
			r, w, err := os.Pipe()
			if err != nil {
				os.Exit(70)
			}
			go func() { _, _ = w.Write(raw); _ = w.Close() }()
			os.Stdin = r
		}
		os.Exit(runMain())
	}
	if os.Getenv("OLIVARES_CLI_TRAMPOLINE") == "1" {
		if ed := os.Getenv("OLIVARES_TEST_EDITION"); ed != "" {
			thisEdition.name = ed
		}
		os.Exit(runMain())
	}
	if beforeTests != nil {
		beforeTests()
	}
	os.Exit(m.Run())
}
