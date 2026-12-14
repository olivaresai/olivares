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

func TestSetCoverFileCreateLabelWritesAndResetsFSCreate(t *testing.T) {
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

	restore, err := setCoverFileCreateLabel(SSHCoverSELinuxType)
	if err != nil {
		t.Fatalf("setCoverFileCreateLabel: %v", err)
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

func TestSetCoverFileCreateLabelSkipsOutsideEngineDomain(t *testing.T) {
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

	restore, err := setCoverFileCreateLabel(SSHCoverSELinuxType)
	if err != nil {
		t.Fatalf("setCoverFileCreateLabel: %v", err)
	}
	if err := restore(); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(fscPath); !os.IsNotExist(err) {
		t.Fatalf("fscreate should not be written outside olivares_t: err=%v", err)
	}
}
