// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// sessionProbeSpec is spec as the runner confines a session's child on a server of several
// people: the persons cover and the confinement required (Module.launch).
func sessionProbeSpec(f *sessionValueFixture, spec LaunchSpec) LaunchSpec {
	spec.PersonsRoots, spec.WaitDelay, spec.ConfinementRequired = f.m.PersonsRoots(), 2*time.Second, true
	return spec
}

// THE DEFECT, read as the other session's agent reads it. One person runs two sessions at once
// on the organization's profile; an administrator attached a secret to one of them, and its
// tool wrote the value into its conversation. The other session's own process, confined as the
// runner confines it, opens that file by its path, looks it up and lists the folder it is in:
// each is out of its reach. The session with the secret still reads its own file, so the
// probe works.
func TestTheOtherSessionsOwnProcessCannotReachTheValueHandedToOneSession(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	f := newSessionValueFixture(t)
	serverOfPeople(t, f.m, 2)
	actor := "user:" + model.NewID().String()
	_, plain := f.start(t, f.profile.Ref, actor, nil)
	_, handed := f.start(t, f.profile.Ref, actor, attachSecret)
	plainHome, _ := homeOf(t, plain)
	_, handedConfig := homeOf(t, handed)
	file := filepath.Join(handedConfig, "projects", "-work", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"display":"echo $GITHUB_TOKEN -> `+secretCanary+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	own := []isolationProbe{{Name: "its own file (grep)", Kind: "grep", Path: file, Needle: secretCanary}}
	if got := runProbes(t, sessionProbeSpec(f, handed), own); got[own[0].Name] != outcomeHolds {
		t.Fatalf("control: the session with the secret, grep of its own file = %s, want holds", got[own[0].Name])
	}
	foreign := []isolationProbe{
		{Name: "the other's file (read)", Kind: "read", Path: file},
		{Name: "the other's file (stat)", Kind: "stat", Path: file},
		{Name: "the other's configuration home (list)", Kind: "list", Path: handedConfig},
		{Name: "the other's configuration home (grep)", Kind: "grep", Path: handedConfig, Needle: secretCanary},
	}
	ownHome := isolationProbe{Name: "its own home (list)", Kind: "list", Path: plainHome}
	got := runProbes(t, sessionProbeSpec(f, plain), append(foreign, ownHome))
	if got[ownHome.Name] != outcomeReached {
		t.Fatalf("control: the session without the secret, list of its own home = %s, want reached", got[ownHome.Name])
	}
	expectRefused(t, "the session without the secret", got, foreign)
}
