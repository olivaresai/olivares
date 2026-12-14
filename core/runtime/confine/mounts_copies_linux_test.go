// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The copy holds what OpenSSH would trust on the host: a regular file of the trusted owner
// that no one else may write, in a directory the same holds for. A link is followed, as ssh
// follows it (Ubuntu 26.04's systemd drop-in is one), and what it leads to is judged. A file
// another account may write is left out; a directory others may write gives nothing at all.
func TestSSHClientConfigCopyKeepsOnlyWhatSSHWouldTrust(t *testing.T) {
	saved, savedOwner := SSHClientConfigDirs, sshTrustedOwner
	t.Cleanup(func() { SSHClientConfigDirs, sshTrustedOwner = saved, savedOwner })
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
	SSHClientConfigDirs = []string{dir}
	got := SSHClientConfigCopies()
	want := []DirCopy{{Path: dir, Files: []FileCopy{
		{Name: "20-proxy.conf", Content: []byte("Host .host\n  ProxyCommand none\n")},
		{Name: "50-link.conf", Content: []byte("Host .vsock\n")},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("copies = %+v; want %+v", got, want)
	}
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if got := SSHClientConfigCopies(); len(got) != 0 {
		t.Fatalf("a directory another account may write gave a copy: %+v", got)
	}
	SSHClientConfigDirs = []string{filepath.Join(t.TempDir(), "missing")}
	if got := SSHClientConfigCopies(); len(got) != 0 {
		t.Fatalf("a missing directory gave a copy: %+v", got)
	}
}

// openSUSE's OpenSSH includes the vendor drop-ins of /usr/etc/ssh/ssh_config.d beside the
// administrator's in /etc/ssh/ssh_config.d, so both are copied: each directory gets a copy of
// its own trusted drop-ins, the text of all of them together stays within the limit, and a
// directory that is the same as one before it (a bind mount) is copied once.
func TestSSHClientConfigCopiesTakeTheVendorDirectoryToo(t *testing.T) {
	if !slices.Contains(SSHClientConfigDirs, "/usr/etc/ssh/ssh_config.d") || SSHClientConfigDirs[0] != "/etc/ssh/ssh_config.d" {
		t.Fatalf("SSHClientConfigDirs = %q; want /etc/ssh/ssh_config.d and openSUSE's /usr/etc/ssh/ssh_config.d", SSHClientConfigDirs)
	}
	saved, savedOwner := SSHClientConfigDirs, sshTrustedOwner
	t.Cleanup(func() { SSHClientConfigDirs, sshTrustedOwner = saved, savedOwner })
	sshTrustedOwner = uint32(os.Getuid())
	etc, vendor := filepath.Join(t.TempDir(), "etc-ssh_config.d"), filepath.Join(t.TempDir(), "usr-etc-ssh_config.d")
	for dir, files := range map[string]map[string]int{
		etc:    {"10-admin.conf": 100, "20-big.conf": 150 << 10},
		vendor: {"50-suse.conf": 200, "60-big.conf": 150 << 10},
	} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, size := range files {
			if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte("#"), size), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	SSHClientConfigDirs = []string{etc, vendor, etc}
	got := SSHClientConfigCopies()
	names := map[string][]string{}
	total := 0
	for _, c := range got {
		for _, f := range c.Files {
			names[c.Path] = append(names[c.Path], f.Name)
			total += len(f.Content)
		}
	}
	want := map[string][]string{etc: {"10-admin.conf", "20-big.conf"}, vendor: {"50-suse.conf"}}
	if len(got) != 2 || !reflect.DeepEqual(names, want) || total > sshConfigCopyLimit {
		t.Fatalf("copies = %v (%d directories, %d bytes); want %v within %d bytes", names, len(got), total, want, sshConfigCopyLimit)
	}
}

// Fedora's, AlmaLinux's and openSUSE's drop-ins include the system's crypto policy, a file in
// another directory that OpenSSH judges like the drop-ins, so ssh in the child stopped at it
// ("Bad owner or permissions on /etc/crypto-policies/back-ends/openssh.config") once it read the
// drop-in. The copy carries that file's text in place of the Include, and only the directory of
// drop-ins is covered: the policy's directory, whose other back-ends OpenSSL and GnuTLS read, is
// left as it is. An Include ssh must still resolve (a pattern, the user's own, a file another
// account may write, one with Host or Match blocks) stays as it is.
func TestSSHClientConfigCopiesCarryTheIncludedCryptoPolicy(t *testing.T) {
	saved, savedOwner := SSHClientConfigDirs, sshTrustedOwner
	t.Cleanup(func() { SSHClientConfigDirs, sshTrustedOwner = saved, savedOwner })
	sshTrustedOwner = uint32(os.Getuid())
	root := t.TempDir()
	dropins, backends, policy := filepath.Join(root, "ssh_config.d"), filepath.Join(root, "back-ends"), filepath.Join(root, "DEFAULT")
	for _, dir := range []string{dropins, backends, policy} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	crypto := filepath.Join(backends, "openssh.config")
	write(filepath.Join(policy, "openssh.txt"), "Ciphers aes256-gcm@openssh.com\nKexAlgorithms mlkem768x25519-sha256", 0o644)
	if err := os.Symlink(filepath.Join(policy, "openssh.txt"), crypto); err != nil {
		t.Fatal(err)
	}
	writable, blocks := filepath.Join(backends, "writable.config"), filepath.Join(backends, "blocks.config")
	write(writable, "Ciphers none\n", 0o666)
	write(blocks, "Host other\n  Port 2\n", 0o644)
	vendor := "Match final all\n\t# Follow system-wide Crypto Policy, if defined:\n\tInclude " + crypto + "\n" +
		"\tInclude ~/.ssh/own.conf\n\tInclude=\"" + writable + "\"\n\tInclude " + blocks + "\n\tInclude " + backends + "/*.config\n\tGSSAPIAuthentication yes\n"
	write(filepath.Join(dropins, "50-redhat.conf"), vendor, 0o644)
	SSHClientConfigDirs = []string{dropins}
	got := SSHClientConfigCopies()
	if len(got) != 1 || got[0].Path != dropins || len(got[0].Files) != 1 {
		t.Fatalf("copies = %+v; want the drop-in directory alone", got)
	}
	want := strings.Replace(vendor, "\tInclude "+crypto+"\n",
		"# Include "+crypto+" (its text, copied as ssh would read it)\nCiphers aes256-gcm@openssh.com\nKexAlgorithms mlkem768x25519-sha256\n", 1)
	if text := string(got[0].Files[0].Content); text != want {
		t.Fatalf("the copied drop-in =\n%s\nwant\n%s", text, want)
	}
}

// A line is split as OpenSSH splits it: at spaces, tabs or an equals sign, a quoted argument as
// one, up to a comment.
func TestSSHConfigFieldsSplitAsOpenSSHDoes(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []string
	}{
		{"\tInclude /etc/crypto-policies/back-ends/openssh.config\n", []string{"Include", "/etc/crypto-policies/back-ends/openssh.config"}},
		{`Include="/opt/my ssh/one.conf" /opt/two.conf # /comment.conf`, []string{"Include", "/opt/my ssh/one.conf", "/opt/two.conf"}},
		{"  # Include /commented.conf", nil},
		{`Include "/unterminated`, nil},
	} {
		line, want := tc.line, tc.want
		if got := sshConfigFields(line); len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
			t.Errorf("sshConfigFields(%q) = %q; want %q", line, got, want)
		}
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
