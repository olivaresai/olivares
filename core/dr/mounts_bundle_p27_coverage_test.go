// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUnescapeMountPathP27(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/var/lib/olivares", "/var/lib/olivares"},
		{`/mnt/my\040disk`, "/mnt/my disk"},
		{`/mnt/a\011b\012c\134d`, "/mnt/a\tb\nc\\d"},
		{`/mnt/bad\999escape`, `/mnt/bad\999escape`},
		{`/mnt/trailing\`, `/mnt/trailing\`},
		{`/mnt/short\04`, `/mnt/short\04`},
	}
	for _, tc := range cases {
		if got := unescapeMountPath(tc.in); got != tc.want {
			t.Errorf("unescapeMountPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPathWithinAndFstabOptionP27(t *testing.T) {
	pathCases := []struct {
		p, dir string
		want   bool
	}{
		{"/var/lib/data", "/", true},
		{"relative/path", "/", false},
		{"/var/lib", "/var/lib", true},
		{"/var/lib/sub/file", "/var/lib", true},
		{"/var/library", "/var/lib", false},
		{"/etc", "/var/lib", false},
	}
	for _, tc := range pathCases {
		if got := pathWithin(tc.p, tc.dir); got != tc.want {
			t.Errorf("pathWithin(%q, %q) = %v, want %v", tc.p, tc.dir, got, tc.want)
		}
	}

	optCases := []struct {
		opts, opt string
		want      bool
	}{
		{"defaults,noauto,nofail", "noauto", true},
		{"defaults,noatime", "noauto", false},
		{"noauto", "noauto", true},
		{"", "noauto", false},
		{"defaults,x-noauto", "noauto", false},
	}
	for _, tc := range optCases {
		if got := fstabOption(tc.opts, tc.opt); got != tc.want {
			t.Errorf("fstabOption(%q, %q) = %v, want %v", tc.opts, tc.opt, got, tc.want)
		}
	}
}

func TestMajorMinorAndMountUnitWhereP27(t *testing.T) {
	dev := unix.Mkdev(8, 17)
	if got := majorMinor(dev); got != "8:17" {
		t.Fatalf("majorMinor(8,17) = %q, want 8:17", got)
	}

	dir := t.TempDir()

	// Explicit Where= and What= directives win over unit filename.
	explicitUnit := filepath.Join(dir, "ignored-name.mount")
	content := "[Unit]\nDescription=Data\n[Mount]\nWhat=UUID=abc-123\nWhere=/srv/olivares/data/\n"
	if err := os.WriteFile(explicitUnit, []byte(content), 0o600); err != nil {
		t.Fatalf("write explicit unit: %v", err)
	}
	where, what := mountUnitWhere(explicitUnit)
	if where != "/srv/olivares/data" || what != "UUID=abc-123" {
		t.Errorf("mountUnitWhere(explicit) = (%q, %q), want (/srv/olivares/data, UUID=abc-123)", where, what)
	}

	// Fallback to systemd unit name unescaping when Where= is absent.
	escapedUnit := filepath.Join(dir, `var-lib-my\x2ddata.automount`)
	if err := os.WriteFile(escapedUnit, []byte("[Automount]\n"), 0o600); err != nil {
		t.Fatalf("write escaped unit: %v", err)
	}
	where, what = mountUnitWhere(escapedUnit)
	if where != "/var/lib/my-data" || what != "" {
		t.Errorf("mountUnitWhere(escaped) = (%q, %q), want (/var/lib/my-data, \"\")", where, what)
	}

	// Root mount unit "-" resolves to "/".
	rootUnit := filepath.Join(dir, "-.mount")
	if err := os.WriteFile(rootUnit, []byte("[Mount]\n"), 0o600); err != nil {
		t.Fatalf("write root unit: %v", err)
	}
	where, _ = mountUnitWhere(rootUnit)
	if where != "/" {
		t.Errorf("mountUnitWhere(root) = %q, want /", where)
	}
}

func TestSafeJoinP27(t *testing.T) {
	root := t.TempDir()

	good, err := safeJoin(root, "keys/signing.enc")
	if err != nil {
		t.Fatalf("safeJoin valid path failed: %v", err)
	}
	if want := filepath.Join(root, "keys", "signing.enc"); good != want {
		t.Errorf("safeJoin = %q, want %q", good, want)
	}

	badNames := []string{
		"",
		".",
		"..",
		"/etc/passwd",
		"../escape",
		"keys/../escape",
		"keys/./file",
		`keys\signing.enc`,
		"keys//signing.enc",
	}
	for _, name := range badNames {
		if got, err := safeJoin(root, name); err == nil {
			t.Errorf("safeJoin(%q) unexpectedly succeeded with %q", name, got)
		}
	}
}

func TestSortedKeysP27(t *testing.T) {
	if got := sortedKeys(nil); len(got) != 0 {
		t.Fatalf("sortedKeys(nil) = %v, want empty", got)
	}
	m := map[string][]byte{
		"keys/z.enc": {1},
		"keys/a.enc": {2},
		"keys/m.enc": {3},
		"keys/b.enc": {4},
	}
	want := []string{"keys/a.enc", "keys/b.enc", "keys/m.enc", "keys/z.enc"}
	if got := sortedKeys(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("sortedKeys = %v, want %v", got, want)
	}
}
