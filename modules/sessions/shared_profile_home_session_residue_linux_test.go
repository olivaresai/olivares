// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// THE DEFECT (B1), read as the next session's agent reads it. A session handed a value runs in a
// home that holds the tool's sign-in, its tool writes the value into its conversation, and the
// session ends. The next session of that home runs its own process, confined as the runner
// confines it, in the same HOME: it reads the file by its path, looks it up, lists the folder
// and greps the whole configuration home. It reaches them all, as a session of that home does,
// and finds the value in none, for a forwarded variable as for an attached secret.
func TestTheNextSessionsOwnProcessFindsNoValueTheEndedSessionWasHanded(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	withForwardedValue(t)
	for _, handed := range handedKinds {
		for _, home := range signInHomeKinds {
			t.Run(handed.name+" "+home.name, func(t *testing.T) {
				f := newSessionValueFixture(t)
				serverOfPeople(t, f.m, 2)
				prof := f.loginProfile(t, "Sign-in in the home", home.source)
				actor := "user:" + model.NewID().String()
				runA, a := f.start(t, prof.Ref, actor, handed.with)
				_, configA := homeOf(t, a)
				file := filepath.Join(configA, "projects", "-work", "a.jsonl")
				writeToolRecord(t, file, handed.value)
				own := []isolationProbe{{Name: "its own file (grep)", Kind: "grep", Path: file, Needle: handed.value}}
				if got := runProbes(t, sessionProbeSpec(f, a), own); got[own[0].Name] != outcomeHolds {
					t.Fatalf("control: the session handed the value, grep of its own file = %s, want holds", got[own[0].Name])
				}
				f.end(t, runA, actor)

				next := actor
				if !home.samePerson {
					next = "user:" + model.NewID().String()
				}
				_, b := f.start(t, prof.Ref, next, nil)
				probes := []isolationProbe{
					{Name: "the file (read)", Kind: "read", Path: file},
					{Name: "the file (stat)", Kind: "stat", Path: file},
					{Name: "the folder (list)", Kind: "list", Path: filepath.Dir(file)},
					{Name: "the file (grep)", Kind: "grep", Path: file, Needle: handed.value},
					{Name: "the configuration home (grep)", Kind: "grep", Path: configA, Needle: handed.value},
				}
				got := runProbes(t, sessionProbeSpec(f, b), probes)
				for _, p := range probes {
					if got[p.Name] != outcomeReached {
						t.Errorf("the next session: %s = %s, want reached without the value", p.Name, got[p.Name])
					}
				}
			})
		}
	}
}
