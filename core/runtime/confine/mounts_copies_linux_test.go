// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

// The copy holds what OpenSSH would trust on the host: a regular file of the trusted owner
// that no one else may write, in a directory the same holds for. A link is followed, as ssh
// follows it (Ubuntu 26.04's systemd drop-in is one), and what it leads to is judged. A file
// another account may write is left out; a directory others may write gives nothing at all.
func TestSSHClientConfigCopyKeepsOnlyWhatSSHWouldTrust(t *testing.T) {
	saved, savedOwner := SSHClientConfigDir, sshTrustedOwner
	t.Cleanup(func() { SSHClientConfigDir, sshTrustedOwner = saved, savedOwner })
	// The trusted owner is root on a host; the test's own user owns everything a test makes.
	sshTrustedOwner = uint32(os.Getuid())
	dir := filepath.Join(t.TempDir(), "ssh_config.d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	write("20-proxy.conf", "Host .host\n  ProxyCommand none\n", 0o644)
	write("30-group-writable.conf", "Host *\n", 0o664)
	write("40-world-writable.conf", "Host *\n", 0o646)
	vendor := filepath.Join(t.TempDir(), "lib-ssh_config.d")
	if err := os.Mkdir(vendor, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vendor, "systemd.conf"), []byte("Host .vsock\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(vendor, "systemd.conf"), filepath.Join(dir, "50-link.conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "30-group-writable.conf"), filepath.Join(dir, "60-link-to-writable.conf")); err != nil {
		t.Fatal(err)
	}
	SSHClientConfigDir = dir
	got, ok := SSHClientConfigCopy()
	want := DirCopy{Path: dir, Files: []FileCopy{
		{Name: "20-proxy.conf", Content: []byte("Host .host\n  ProxyCommand none\n")},
		{Name: "50-link.conf", Content: []byte("Host .vsock\n")},
	}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("copy = %+v, %v; want %+v", got, ok, want)
	}
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if got, ok := SSHClientConfigCopy(); ok {
		t.Fatalf("a directory another account may write gave a copy: %+v", got)
	}
	SSHClientConfigDir = filepath.Join(t.TempDir(), "missing")
	if got, ok := SSHClientConfigCopy(); ok {
		t.Fatalf("a missing directory gave a copy: %+v", got)
	}
}

// In the child the directory is a read-only filesystem of its own holding the copies, owned
// by the child's user, with their text; what was there before is not reached.
func TestCopiesAreTheChildsOwnReadOnlyFiles(t *testing.T) {
	folder := t.TempDir()
	dir := filepath.Join(folder, "ssh_config.d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "10-host.conf"), []byte("Host original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runScript(t, folder, &Mounts{Copies: []DirCopy{{Path: dir, Files: []FileCopy{{Name: "20-proxy.conf", Content: []byte("Host copied\n")}}}}}, `
echo "owner=$(stat -c %u ssh_config.d/20-proxy.conf)"
echo "mode=$(stat -c %a ssh_config.d/20-proxy.conf)"
echo "text=$(cat ssh_config.d/20-proxy.conf)"
if [ -e ssh_config.d/10-host.conf ]; then echo "original=reached"; else echo "original=covered"; fi
if sh -c 'echo x > ssh_config.d/20-proxy.conf' 2>/dev/null || sh -c 'echo x > ssh_config.d/new.conf' 2>/dev/null; then echo "write=allowed"; else echo "write=refused"; fi
`)
	want := map[string]string{"owner": strconv.Itoa(os.Getuid()), "mode": "644", "text": "Host copied", "original": "covered", "write": "refused"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "10-host.conf")); err != nil || string(b) != "Host original\n" {
		t.Fatalf("the host's directory changed: %q, %v", b, err)
	}
}
