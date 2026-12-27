// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFSCreateContextBuildsObjectRoleOnlyFromEngineDomain(t *testing.T) {
	cases := []struct {
		current  string
		fileType string
		want     string
		wantOK   bool
	}{
		{
			current:  "system_u:system_r:olivares_t:s0\x00",
			fileType: SSHCoverSELinuxType,
			want:     "system_u:object_r:olivares_ssh_cover_t:s0",
			wantOK:   true,
		},
		{
			current:  "system_u:system_r:olivares_t:s0-s0:c0.c1023\n",
			fileType: SSHCoverSELinuxType,
			want:     "system_u:object_r:olivares_ssh_cover_t:s0-s0:c0.c1023",
			wantOK:   true,
		},
		{
			current:  "unconfined_u:unconfined_r:unconfined_t:s0-s0:c0.c1023\x00",
			fileType: SSHCoverSELinuxType,
			wantOK:   false,
		},
		{
			current:  "system_u:system_r:olivares_tool_t:s0",
			fileType: SSHCoverSELinuxType,
			wantOK:   false,
		},
		{
			current:  "malformed",
			fileType: SSHCoverSELinuxType,
			wantOK:   false,
		},
		{
			current:  "system_u:system_r:olivares_t:s0",
			fileType: "",
			wantOK:   false,
		},
	}
	for _, tc := range cases {
		got, ok := fscreateContext(tc.current, tc.fileType)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("fscreateContext(%q, %q) = (%q, %v); want (%q, %v)", tc.current, tc.fileType, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestSetFileCreateLabelWritesAndResetsFSCreate(t *testing.T) {
	dir := t.TempDir()
	curPath := filepath.Join(dir, "current")
	fscPath := filepath.Join(dir, "fscreate")
	if err := os.WriteFile(curPath, []byte("system_u:system_r:olivares_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fscPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	prevCur, prevFSC := selinuxThreadCurrentPath, selinuxThreadFSCreatePath
	t.Cleanup(func() {
		selinuxThreadCurrentPath = prevCur
		selinuxThreadFSCreatePath = prevFSC
	})
	selinuxThreadCurrentPath = curPath
	selinuxThreadFSCreatePath = fscPath

	restore, err := setFileCreateLabel(SSHCoverSELinuxType)
	if err != nil {
		t.Fatalf("setFileCreateLabel: %v", err)
	}
	raw, err := os.ReadFile(fscPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := "system_u:object_r:olivares_ssh_cover_t:s0"; string(raw) != want {
		t.Fatalf("fscreate = %q; want %q", string(raw), want)
	}
	if err := restore(); err != nil {
		t.Fatalf("restore: %v", err)
	}
	raw, err = os.ReadFile(fscPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 0 {
		t.Fatalf("fscreate after restore = %q; want empty", string(raw))
	}
}

func TestSetFileCreateLabelSkipsOutsideEngineDomain(t *testing.T) {
	dir := t.TempDir()
	curPath := filepath.Join(dir, "current")
	fscPath := filepath.Join(dir, "fscreate")
	if err := os.WriteFile(curPath, []byte("unconfined_u:unconfined_r:unconfined_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	prevCur, prevFSC := selinuxThreadCurrentPath, selinuxThreadFSCreatePath
	t.Cleanup(func() {
		selinuxThreadCurrentPath = prevCur
		selinuxThreadFSCreatePath = prevFSC
	})
	selinuxThreadCurrentPath = curPath
	selinuxThreadFSCreatePath = fscPath

	restore, err := setFileCreateLabel(SSHCoverSELinuxType)
	if err != nil {
		t.Fatalf("setFileCreateLabel: %v", err)
	}
	if err := restore(); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(fscPath); !os.IsNotExist(err) {
		t.Fatalf("fscreate should not be written outside olivares_t: err=%v", err)
	}
}

// The folder a tool keeps its files in gets the tools' type as it is made, and the folders above it
// stay the engine's: they are made before the label is set. A label the kernel refuses makes no folder,
// for the tool could write nothing in it.
func TestMkdirToolHomeLabelsTheFolderAlone(t *testing.T) {
	stand := t.TempDir()
	current, fscreate := filepath.Join(stand, "current"), filepath.Join(stand, "fscreate")
	for path, content := range map[string]string{current: "system_u:system_r:olivares_t:s0\x00", fscreate: ""} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prevCur, prevFSC := selinuxThreadCurrentPath, selinuxThreadFSCreatePath
	t.Cleanup(func() { selinuxThreadCurrentPath, selinuxThreadFSCreatePath = prevCur, prevFSC })
	selinuxThreadCurrentPath = current
	for _, tc := range []struct {
		name, fscreate string
		made           bool
	}{
		{"labeled", fscreate, true},
		{"the kernel refuses the label", filepath.Join(stand, "missing", "fscreate"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selinuxThreadFSCreatePath = tc.fscreate
			parent := filepath.Join(t.TempDir(), "data", "ollama")
			dir := filepath.Join(parent, "models")
			if err := MkdirToolHome(dir, 0o700); (err == nil) != tc.made {
				t.Fatalf("MkdirToolHome: %v; made must be %v", err, tc.made)
			}
			if info, err := os.Stat(parent); err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("the folder above it: %v, %v; want one of mode 0700", info, err)
			}
			if info, err := os.Stat(dir); (err == nil) != tc.made || (tc.made && info.Mode().Perm() != 0o700) {
				t.Errorf("the folder: %v, %v; want one of mode 0700: %v", info, err, tc.made)
			}
			if raw, err := os.ReadFile(fscreate); err != nil || len(raw) != 0 {
				t.Errorf("fscreate afterwards = %q, %v; want it empty", raw, err)
			}
		})
	}
}
