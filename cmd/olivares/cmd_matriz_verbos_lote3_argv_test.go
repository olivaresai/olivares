// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
)

// THE SECOND HALF OF THE MATRIX SWEEP: the governed verbs that only exist against a server.
//
// Same contract as cmd_matriz_verbos_lote2_argv_test.go and the same harness: a COMPLETE argv
// against `https://127.0.0.1:9`, where nothing listens, so a failure that is not a USAGE error is
// the expected end of the road. What is asserted is that the verb is registered and parses its own
// shape — not what it does once connected.
//
// ⛔ `audit recover` SEALS A CORRUPT AUDIT TAIL and `audit checkpoint` SIGNS one. They are in this
// table on purpose and they are safe here for one reason only: with an unreachable server they
// cannot reach the state they would change. That is the same reason cmd_confirm_test.go gives for
// exercising the destructive verbs, and it is the reason this table must never gain a case that
// points at a REAL server.
//
// One argv can credit more than one verb, and that is not a trick: `governance guardian rules`
// really does exercise all three levels of that path, and the matrix reads each of them.
var lote3VerbArgv = []struct {
	name string
	argv []string
}{
	// ⛔ THE THREE `audit` VERBS DO NOT TAKE `--server`, and discovering that is half the value of this
	// file: my first version gave them the network argv and all three came out «unknown flag:
	// --server». They are not network verbs — they operate on the local STORE (`addStoreFlags`:
	// --engine/--data-dir/--dsn). The witness failed LOUDLY and said exactly that, which is
	// what the «usage error» assertion exists for.
	//
	// And that is why they go with `--data-dir` in t.TempDir(): `audit recover` SEALS a corrupt
	// audit queue and `checkpoint` SIGNS one. Against a throwaway store they cannot reach
	// any state that matters; against the real store they would have been a destructive test.
	{"audit checkpoint", []string{"audit", "checkpoint", "--engine", "sqlite",
		"--data-dir", "@TMP@", "--tenant", "00000000-0000-0000-0000-000000000000"}},
	{"audit observe-report", []string{"audit", "observe-report", "--engine", "sqlite",
		"--data-dir", "@TMP@", "--tenant", "00000000-0000-0000-0000-000000000000"}},
	// `recover` also requires --pubkey: the checkpoint key pinned OUTSIDE the box. Without it
	// it refuses, and that refusal is correct — sealing a corrupt queue without an external
	// root of trust would be exactly the failure the verb exists to prevent. It is given an Ed25519
	// that is valid BY FORM (32 bytes in base64); it does not have to verify anything against an empty store.
	{"audit recover", []string{"audit", "recover", "--engine", "sqlite",
		"--data-dir", "@TMP@", "--tenant", "00000000-0000-0000-0000-000000000000",
		"--pubkey", "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="}},

	{"compliance holds custody", []string{"compliance", "holds", "custody", "hold-1",
		"--server", "https://127.0.0.1:9", "--token", "t",
		"--tenant", "00000000-0000-0000-0000-000000000000"}},
	{"compliance depth us-law", []string{"compliance", "depth", "us-law",
		"--server", "https://127.0.0.1:9", "--token", "t",
		"--tenant", "00000000-0000-0000-0000-000000000000"}},
	{"compliance oscal ls", []string{"compliance", "oscal", "ls",
		"--server", "https://127.0.0.1:9", "--token", "t",
		"--tenant", "00000000-0000-0000-0000-000000000000"}},

	{"governance guardian rules", []string{"governance", "guardian", "rules",
		"--server", "https://127.0.0.1:9", "--token", "t",
		"--tenant", "00000000-0000-0000-0000-000000000000"}},
	{"governance guardian actions", []string{"governance", "guardian", "actions",
		"--server", "https://127.0.0.1:9", "--token", "t",
		"--tenant", "00000000-0000-0000-0000-000000000000"}},
	{"governance rbac delegation-authority", []string{"governance", "rbac", "delegation-authority",
		"--server", "https://127.0.0.1:9", "--token", "t",
		"--tenant", "00000000-0000-0000-0000-000000000000"}},
}

func TestLote3GovernedVerbsParseTheirOwnShape(t *testing.T) {
	for _, c := range lote3VerbArgv {
		if governanceGuardianCmd == nil && len(c.argv) >= 2 && c.argv[0] == "governance" && c.argv[1] == "guardian" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			if withheldInThisBuild(c.argv) {
				t.Skip("this build withholds the verb; TestEveryWithheldCommandRefusesNamingItsEdition holds its refusal")
			}
			argv := make([]string, len(c.argv))
			copy(argv, c.argv)
			for i := range argv {
				if argv[i] == "@TMP@" {
					argv[i] = t.TempDir()
				}
			}
			out, err := runCLI(t, argv...)
			if err == nil {
				return
			}
			for _, usage := range usageMarkers {
				if strings.Contains(err.Error(), usage) || strings.Contains(out, usage) {
					t.Fatalf("%q is a USAGE error, so the verb's shape moved: %v\n%s", usage, err, out)
				}
			}
		})
	}
}
