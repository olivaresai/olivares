// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import "testing"

func TestHostLibcCoverage(t *testing.T) {
	orig := loaderFilesExist
	t.Cleanup(func() { loaderFilesExist = orig })

	cases := []struct {
		name  string
		glibc bool
		musl  bool
		want  string
	}{
		{
			name:  "glibc only",
			glibc: true,
			musl:  false,
			want:  "glibc",
		},
		{
			name:  "musl only",
			glibc: false,
			musl:  true,
			want:  "musl",
		},
		{
			name:  "both glibc and musl prefers glibc",
			glibc: true,
			musl:  true,
			want:  "glibc",
		},
		{
			name:  "neither loader defaults to glibc",
			glibc: false,
			musl:  false,
			want:  "glibc",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loaderFilesExist = func() (bool, bool) { return tc.glibc, tc.musl }
			if got := hostLibc(); got != tc.want {
				t.Fatalf("hostLibc() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHostLoaderPresenceCoverage(t *testing.T) {
	glibc, musl := hostLoaderPresence()
	if glibc != glibcLoaderPresent() {
		t.Fatalf("hostLoaderPresence() glibc = %v, want %v", glibc, glibcLoaderPresent())
	}
	if musl != muslLoaderPresent() {
		t.Fatalf("hostLoaderPresence() musl = %v, want %v", musl, muslLoaderPresent())
	}
	libc := hostLibc()
	if libc != "glibc" && libc != "musl" {
		t.Fatalf("hostLibc() = %q, want glibc or musl", libc)
	}
}
