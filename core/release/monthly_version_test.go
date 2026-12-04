// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
)

func TestMonthlyReleaseOrdering(t *testing.T) {
	groups := [][]string{{"0.9"}, {"1.0.0"}, {"1.0.1"}, {"1.1.0"}, {"1.9.0"}, {"1.10.0"}, {"1.299.0"}, {"2.0.0"}}
	for i, left := range groups {
		for j, right := range groups {
			for _, a := range left {
				for _, b := range right {
					av, err := ParseVersion(a)
					if err != nil {
						t.Fatalf("parse %s: %v", a, err)
					}
					bv, err := ParseVersion(b)
					if err != nil {
						t.Fatalf("parse %s: %v", b, err)
					}
					want := 0
					if i < j {
						want = -1
					}
					if i > j {
						want = 1
					}
					if got := Compare(av, bv); got != want {
						t.Fatalf("Compare(%s,%s)=%d want %d", a, b, got, want)
					}
					if av.Raw != a || bv.Raw != b {
						t.Fatal("display version was normalized")
					}
				}
			}
		}
	}
}

func TestMonthlySignedManifestUpgrade(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := goodManifest()
	m.Version = "1.11.0"
	m.MinVersion = "1.10.0"
	for i := range m.Artifacts {
		m.Artifacts[i].Filename = strings.ReplaceAll(m.Artifacts[i].Filename, "1.8.0", "1.11.0")
	}
	body, sig := signManifestBytes(t, m, priv)
	verified, err := VerifyManifest(body, sig, pub)
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range []string{"1.10.0", "1.10.1", "1.11.0", "1.11.1"} {
		p, err := verified.PlanUpgrade(current, "linux", "amd64", "monthly-node", m.ReleasedAt)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if current == "1.11.0" {
			want = 0
		}
		if current == "1.11.1" {
			want = -1
		}
		if p.Direction != want || p.MinTooOld || !p.HasArtifact {
			t.Fatalf("%s -> 1.11.0: %+v", current, p)
		}
	}
	if verified.Version != "1.11.0" {
		t.Fatal("signed display version changed")
	}
}

func TestMonthlyChannelArtifactURLs(t *testing.T) {
	for _, row := range []struct{ version, tag string }{{"1.11.0", "1.11.0"}, {"1.11.1", "1.11.1"}, {"1.10.0", "1.10.0"}, {"1.9.0", "1.9.0"}} {
		l, err := ResolveChannel("https://github.com/olivaresai/olivares", ChannelStable)
		if err != nil {
			t.Fatal(err)
		}
		name := "olivares_" + row.version + "_linux_amd64.tar.gz"
		got, err := l.ArtifactURL(row.version, name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, "/download/"+row.tag+"/"+name) {
			t.Fatalf("wrong artifact address %s", got)
		}
	}
}
