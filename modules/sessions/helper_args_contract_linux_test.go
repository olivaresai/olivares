// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// publishedHelperArgv is testdata/published-helper-argv.json.
type publishedHelperArgv struct {
	Releases []struct {
		Release, Source string
		Vectors         []struct {
			Name        string
			Args        []string
			Stage       string
			Spec        json.RawMessage
			SpecFD      int
			PrivateTemp json.RawMessage
		}
	}
}

// The argument contract with the engines in the field: an engine of a published release that
// still runs while an update replaces the binary at its path runs that new binary as its
// confinement helper, and sends what its own release sent. Every form the published 1.0.0 and
// 1.0.1 engines send, and every stage it chains to, is read by this binary's stage as it reads
// it, and every field of each payload is one this binary knows: none is refused, none is
// dropped. A change of a helper's arguments that drops a published form fails here. (Before
// 1.0.2 took the published mount layer again, every form with --mounts-v1 was refused:
// "unexpected confinement argument".)
func TestPublishedEnginesHelperArgumentsAreAccepted(t *testing.T) {
	raw, err := os.ReadFile("testdata/published-helper-argv.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures publishedHelperArgv
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&fixtures); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"1.0.0": false, "1.0.1": false}
	for _, r := range fixtures.Releases {
		want[r.Release] = true
		for _, v := range r.Vectors {
			t.Run(r.Release+"/"+v.Name, func(t *testing.T) {
				if len(v.Args) < 2 || v.Args[0] != confine.HelperArg {
					t.Fatalf("the fixture is no helper vector: %q", v.Args)
				}
				stage, err := checkConfinementHelperArgs(v.Args[1:])
				if err != nil {
					t.Fatalf("this binary refuses the %s engine's %s (stage %s): %v", r.Release, v.Name, stage, err)
				}
				if stage != v.Stage {
					t.Fatalf("the %s engine's %s goes to stage %q here; its release ran it as %q", r.Release, v.Name, stage, v.Stage)
				}
				if len(v.Spec) == 0 {
					return
				}
				switch stage {
				case "process-init":
					spec, err := decodeProcessInitSpec(v.Spec, true)
					if err != nil {
						t.Fatalf("the process init's specification: %v", err)
					}
					if len(spec.Argv) > 1 && spec.Argv[1] == confine.HelperArg {
						if _, err := checkConfinementHelperArgs(spec.Argv[2:]); err != nil {
							t.Fatalf("the stage the process init starts: %v", err)
						}
					}
					var temp coreconfine.PrivateTemp
					td := json.NewDecoder(bytes.NewReader(v.PrivateTemp))
					td.DisallowUnknownFields()
					if err := td.Decode(&temp); err != nil || temp.Tmp == "" || len(temp.Cover) == 0 {
						t.Fatalf("the session's private temporary directories (%s): %+v, %v", v.PrivateTemp, temp, err)
					}
				case "network":
					if err := egress.CheckHelperSpec(v.Spec, v.SpecFD, confine.CheckHelperArgs); err != nil {
						t.Fatalf("the network supervisor's specification: %v", err)
					}
				default:
					t.Fatalf("a specification for stage %q", stage)
				}
			})
		}
	}
	for release, seen := range want {
		if !seen {
			t.Errorf("the fixtures hold no vector of the published %s engine", release)
		}
	}
}

// A form no published release sends is still refused: the contract adds the published forms, it
// opens nothing else.
func TestHelperArgumentsOutsideThePublishedFormsAreRefused(t *testing.T) {
	for _, args := range [][]string{
		{"--mounts-v1"},
		{"--mounts-v1", "{not json"},
		{"--mounts-v1", `{"ReadOnly":["/"],"Unknown":true}`, "--rw", "/srv", "--", "/bin/true"},
		{"--mounts-fd-v1", "2", "--rw", "/srv", "--", "/bin/true"},
		{"--rw", "/srv", "--bogus", "/x", "--", "/bin/true"},
		{"--policy-v1", `{"Policy":{"ReadWrite":["/srv"],"Writable":["/"]},"Program":"/bin/true"}`, "--", "/bin/true"},
		{"--session-guard-v1", "2", "/usr/bin/olivares", "--", "/bin/true"},
		{"--process-init-v1", "9", "11"},
		{"--scope-env-v1", "NOEQUALS", "--", "/bin/true"},
	} {
		if stage, err := checkConfinementHelperArgs(args); err == nil {
			t.Errorf("stage %s took %q", stage, args)
		}
	}
}
