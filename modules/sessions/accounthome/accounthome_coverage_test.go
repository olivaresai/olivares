// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package accounthome

import (
	"errors"
	"strings"
	"testing"
)

func TestPersonProfileHomeRelative(t *testing.T) {
	t.Parallel()

	ana := Person{Tenant: "t1", User: "ana"}
	got, err := ana.ProfileHomeRelative("ppf_01J8ABCDEF")
	if err != nil {
		t.Fatalf("ProfileHomeRelative() error = %v", err)
	}
	want := PersonsDir + "/t1/ana/" + ProfileHomesDir + "/ppf_01J8ABCDEF"
	if got != want {
		t.Fatalf("ProfileHomeRelative() = %q, want %q", got, want)
	}

	own, err := ana.HomeRelative()
	if err != nil {
		t.Fatal(err)
	}
	if got == own || strings.HasPrefix(got, own+"/") || strings.HasPrefix(own, got+"/") {
		t.Fatalf("ProfileHomeRelative %q overlaps person home %q", got, own)
	}

	if other, _ := ana.ProfileHomeRelative("ppf_01J8OTHER"); other == got {
		t.Fatalf("two profiles resolved to same path %q", got)
	}
	if luis, _ := (Person{Tenant: "t1", User: "luis"}).ProfileHomeRelative("ppf_01J8ABCDEF"); luis == got {
		t.Fatalf("two users resolved to same path %q", got)
	}

	for _, bad := range []string{"", ".", "..", ".hidden", "a/b", `a\b`, "p\x00x"} {
		if _, err := ana.ProfileHomeRelative(bad); !errors.Is(err, ErrComponent) {
			t.Fatalf("ProfileHomeRelative(%q) = %v, want ErrComponent", bad, err)
		}
	}
	if _, err := (Person{Tenant: "", User: "ana"}).ProfileHomeRelative("ppf_1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("empty tenant = %v, want ErrComponent", err)
	}
	if _, err := (Person{Tenant: "t1", User: ".bad"}).ProfileHomeRelative("ppf_1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("dot user = %v, want ErrComponent", err)
	}
}

func TestLauncherProfileHomeRelative(t *testing.T) {
	t.Parallel()

	got, err := LauncherProfileHomeRelative("t1", "agent:ops/nightly", "ppf_1")
	if err != nil {
		t.Fatalf("LauncherProfileHomeRelative() error = %v", err)
	}
	parts := strings.Split(got, "/")
	if len(parts) != 5 || parts[0] != PersonsDir || parts[1] != "t1" ||
		!strings.HasPrefix(parts[2], launcherPrefix) || parts[3] != ProfileHomesDir || parts[4] != "ppf_1" {
		t.Fatalf("LauncherProfileHomeRelative() = %q, unexpected layout", got)
	}
	if IsSessionEntry(parts[2]) {
		t.Fatalf("launcher entry %q must not match IsSessionEntry", parts[2])
	}

	again, err := LauncherProfileHomeRelative("t1", "agent:ops/nightly", "ppf_1")
	if err != nil || again != got {
		t.Fatalf("non-deterministic result: %q vs %q (err=%v)", again, got, err)
	}
	otherLauncher, _ := LauncherProfileHomeRelative("t1", "agent:ops/hourly", "ppf_1")
	otherProfile, _ := LauncherProfileHomeRelative("t1", "agent:ops/nightly", "ppf_2")
	otherTenant, _ := LauncherProfileHomeRelative("t2", "agent:ops/nightly", "ppf_1")
	if otherLauncher == got || otherProfile == got || otherTenant == got {
		t.Fatalf("expected distinct paths across launcher/profile/tenant: got %q", got)
	}

	for _, badLauncher := range []string{"", "bad\x00launcher", "bad\nlauncher", "bad\x7flauncher"} {
		if _, err := LauncherProfileHomeRelative("t1", badLauncher, "ppf_1"); !errors.Is(err, ErrComponent) {
			t.Fatalf("bad launcher %q: err = %v, want ErrComponent", badLauncher, err)
		}
	}
	if _, err := LauncherProfileHomeRelative(".t1", "agent:1", "ppf_1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("bad tenant: err = %v, want ErrComponent", err)
	}
	if _, err := LauncherProfileHomeRelative("t1", "agent:1", "a/b"); !errors.Is(err, ErrComponent) {
		t.Fatalf("bad profile: err = %v, want ErrComponent", err)
	}
}

func TestIsSessionEntryAndSessionProfileHomes(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want bool
	}{
		{"", false},
		{sessionHomePrefix, false},
		{sessionHomePrefix + "abc123", true},
		{launcherPrefix + "abc123", false},
		{"session-abc123", false},
		{"ana", false},
	} {
		if got := IsSessionEntry(tc.name); got != tc.want {
			t.Errorf("IsSessionEntry(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	ana := Person{Tenant: "t1", User: "ana"}
	sessHome, err := ana.SessionHomeRelative("run-1")
	if err != nil {
		t.Fatal(err)
	}
	sessProf, err := ana.SessionProfileHomeRelative("run-1", "ppf_1")
	if err != nil {
		t.Fatalf("SessionProfileHomeRelative() error = %v", err)
	}
	parts := strings.Split(sessProf, "/")
	if len(parts) != 5 || parts[0] != PersonsDir || parts[1] != "t1" ||
		!IsSessionEntry(parts[2]) || parts[3] != ProfileHomesDir || parts[4] != "ppf_1" {
		t.Fatalf("SessionProfileHomeRelative() = %q, unexpected layout", sessProf)
	}
	// SessionHomeRelative and SessionProfileHomeRelative share the same session entry directory.
	if strings.Split(sessHome, "/")[2] != parts[2] {
		t.Fatalf("session entry mismatch: %q vs %q", sessHome, sessProf)
	}

	if _, err := ana.SessionProfileHomeRelative("../bad", "ppf_1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("bad session: err = %v, want ErrComponent", err)
	}
	if _, err := ana.SessionProfileHomeRelative("run-1", ".bad"); !errors.Is(err, ErrComponent) {
		t.Fatalf("bad profile: err = %v, want ErrComponent", err)
	}

	launcherSess, err := LauncherSessionProfileHomeRelative("t1", "agent:1", "run-1", "ppf_1")
	if err != nil {
		t.Fatalf("LauncherSessionProfileHomeRelative() error = %v", err)
	}
	lParts := strings.Split(launcherSess, "/")
	if len(lParts) != 5 || lParts[0] != PersonsDir || lParts[1] != "t1" ||
		!IsSessionEntry(lParts[2]) || lParts[3] != ProfileHomesDir || lParts[4] != "ppf_1" {
		t.Fatalf("LauncherSessionProfileHomeRelative() = %q, unexpected layout", launcherSess)
	}
	if launcherSess == sessProf {
		t.Fatalf("launcher session path %q collided with person session path", launcherSess)
	}

	if _, err := LauncherSessionProfileHomeRelative("t1", "", "run-1", "ppf_1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("empty launcher: err = %v, want ErrComponent", err)
	}
	if _, err := LauncherSessionProfileHomeRelative("t1", "agent:1", "bad/session", "ppf_1"); !errors.Is(err, ErrComponent) {
		t.Fatalf("bad session: err = %v, want ErrComponent", err)
	}
}

func TestComponentAndRootBoundaryCases(t *testing.T) {
	t.Parallel()

	ok255 := strings.Repeat("a", maxComponent)
	if got, err := Staging(ok255); err != nil || got != StagingDir+"/"+ok255 {
		t.Fatalf("Staging(255 bytes) = %q, %v; want success", got, err)
	}
	tooLong := strings.Repeat("a", maxComponent+1)
	if _, err := Staging(tooLong); !errors.Is(err, ErrComponent) {
		t.Fatalf("Staging(256 bytes) = %v, want ErrComponent", err)
	}
	if _, err := Staging("bad\x7fname"); !errors.Is(err, ErrComponent) {
		t.Fatalf("Staging(DEL) = %v, want ErrComponent", err)
	}
	if _, err := Root("   ", "\t "); !errors.Is(err, ErrRoot) {
		t.Fatalf("Root(whitespace, whitespace) = %v, want ErrRoot", err)
	}
	if _, err := Root("", "/srv/oliv\x7fares"); !errors.Is(err, ErrRoot) {
		t.Fatalf("Root with DEL = %v, want ErrRoot", err)
	}
}
