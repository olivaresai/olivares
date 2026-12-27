// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The administrator chooses the SFTP port, so SELinux has no label for it: the warning names the
// command that adds one, with the port in it, and only when that is what refused the listener.
func TestSFTPPortLabelFixNamesTheCommandOnlyForSELinux(t *testing.T) {
	bind := func(errno syscall.Errno) error {
		return &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", errno)}
	}
	const command = " && sudo semanage port -a -t olivares_node_port_t -p tcp 2222 && sudo systemctl restart olivares"
	for _, addr := range []string{"0.0.0.0:2222", ":2222", "[::]:2222"} {
		if got := sftpPortLabelFix(bind(syscall.EACCES), addr, true); !strings.Contains(got, command) {
			t.Errorf("%s: the fix does not name the command: %q", addr, got)
		}
	}
	for name, got := range map[string]string{
		"SELinux not enforcing":  sftpPortLabelFix(bind(syscall.EACCES), "0.0.0.0:2222", false),
		"port in use":            sftpPortLabelFix(bind(syscall.EADDRINUSE), "0.0.0.0:2222", true),
		"unreadable host key":    sftpPortLabelFix(&os.PathError{Op: "open", Path: "/k", Err: syscall.EACCES}, "0.0.0.0:2222", true),
		"no sftp-server":         sftpPortLabelFix(os.ErrNotExist, "0.0.0.0:2222", true),
		"port that is no number": sftpPortLabelFix(bind(syscall.EACCES), "0.0.0.0:2222;id", true),
	} {
		if got != "" {
			t.Errorf("%s: a port label is offered: %q", name, got)
		}
	}
}

// sftpPortLabelCommand is the command line that the warning gives for port.
func sftpPortLabelCommand(t *testing.T, port string) string {
	t.Helper()
	err := &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", syscall.EACCES)}
	fix := sftpPortLabelFix(err, "0.0.0.0:"+port, true)
	_, rest, found := strings.Cut(fix, "Run: ")
	command, _, closed := strings.Cut(rest, " (if it prints a line")
	if !found || !closed {
		t.Fatalf("the warning names no command: %q", fix)
	}
	return command
}

// On Enterprise Linux 10 `semanage port -a` takes a port from the service that has it and exits 0.
// The command a person copies therefore looks first and leaves such a port alone, whether the port
// stands by itself or inside a range, and also when there is no list to look at.
func TestSFTPPortLabelCommandLeavesAnotherServicesPort(t *testing.T) {
	for _, tool := range []string{"sh", "awk", "cat"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s here", tool)
		}
	}
	const ports = `SELinux Port Type              Proto    Port Number

ephemeral_port_t               tcp      32768-60999
hi_reserved_port_t             tcp      512-1023
http_cache_port_t              tcp      8080, 8118, 8123, 10001-10010
reserved_port_t                tcp      1-511
ssh_port_t                     tcp      22
syslogd_port_t                 udp      514, 2222
unreserved_port_t              tcp      61000-65535, 1024-32767
`
	for _, c := range []struct {
		name, port, list, owner string
		labeled                 bool
	}{
		{"alone", "22", ports, "ssh_port_t", false},
		{"in a list", "8118", ports, "http_cache_port_t", false},
		{"first of a range", "10001", ports, "http_cache_port_t", false},
		{"inside a range", "10005", ports, "http_cache_port_t", false},
		{"last of a range", "10010", ports, "http_cache_port_t", false},
		{"after a range", "10011", ports, "", true},
		{"free, and taken only for udp", "2222", ports, "", true},
		{"free, among the ephemeral ports", "40000", ports, "", true},
		{"no list", "2222", "", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			sudo := "#!/bin/sh\nif [ \"$*\" = 'semanage port -l' ]; then cat \"$FAKE/ports\"; else echo \"$*\" >>\"$FAKE/ran\"; fi\n"
			if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(sudo), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "ports"), []byte(c.list), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", sftpPortLabelCommand(t, c.port))
			cmd.Env = append(os.Environ(), "FAKE="+dir, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			ran, _ := os.ReadFile(filepath.Join(dir, "ran"))
			want := ""
			if c.labeled {
				want = "semanage port -a -t olivares_node_port_t -p tcp " + c.port + "\nsystemctl restart olivares\n"
			}
			if string(ran) != want || (err == nil) != c.labeled {
				t.Errorf("port %s: ran %q, want %q (%v, output %q)", c.port, ran, want, err, out)
			}
			if first, _, _ := strings.Cut(string(out), " "); first != c.owner {
				t.Errorf("port %s: the output is %q, want the record of %q", c.port, out, c.owner)
			}
		})
	}
}

// The SELinux guide gives the same command in every language. The Community export publishes only part
// of the documentation, so a tree without .github/ci/edition-paths.tsv may not carry the guide.
func TestSFTPPortLabelCommandIsTheGuides(t *testing.T) {
	root := filepath.Join("..", "..")
	docs := filepath.Join(root, "docs-site", "src", "content", "docs")
	command := sftpPortLabelCommand(t, "2222")
	guides := 0
	for _, pattern := range []string{filepath.Join(docs, "how-to", "*.md"), filepath.Join(docs, "*", "how-to", "*.md")} {
		pages, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range pages {
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(text), "semanage port -a -t olivares_node_port_t") {
				continue
			}
			guides++
			if !strings.Contains(string(text), "\n"+command+"\n") {
				t.Errorf("%s does not give the command of the warning: %s", path, command)
			}
		}
	}
	if guides == 0 {
		if _, err := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv")); os.IsNotExist(err) {
			t.Skip("this tree does not carry the guide")
		}
	}
	if guides != 7 {
		t.Errorf("found the guide in %d languages, want 7", guides)
	}
}
