// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// resolverHost is a host whose resolver file /etc/resolv.conf leads to target, a path below its root;
// engineDomain says whether the engine runs in its domain of the Olivares SELinux policy. The host has
// more than the resolver in its /run, and a child may read its /etc.
func resolverHost(t *testing.T, target string, engineDomain bool) (root string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		target:                            "nameserver 192.0.2.1\n",
		"etc/hostname":                    "ai\n",
		"run/secret":                      "host\n",
		"run/systemd/private/unit":        "host\n",
		"run/systemd/resolve/netif/links": "host\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	conf := filepath.Join(root, "etc", "resolv.conf")
	if target != "etc/resolv.conf" {
		if err := os.Symlink(filepath.Join("..", target), conf); err != nil {
			t.Fatal(err)
		}
	}
	savedConf, savedRun, savedDomain := resolvConf, systemdRunDir, inEngineDomain
	restore := AddSystemReadOnlyForTest(filepath.Join(root, "etc"))
	t.Cleanup(func() { resolvConf, systemdRunDir, inEngineDomain = savedConf, savedRun, savedDomain; restore() })
	resolvConf, systemdRunDir = conf, filepath.Join(root, "run", "systemd")
	inEngineDomain = func() bool { return engineDomain }
	return root
}

// inHeldFolder is a child of a session's kind: it runs script in a folder the engine holds.
func inHeldFolder(t *testing.T, script string, args ...string) *exec.Cmd {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = folder.Close() })
	cmd, state, err := CommandInFolder(t.Context(), Policy{ReadWrite: []string{dir}}, false, folder, nil, nil, nil,
		"/bin/sh", append([]string{"-c", script, "sh"}, args...)...)
	if err != nil || state.Mode != ModeLandlock {
		t.Fatalf("CommandInFolder: %v, %v", state, err)
	}
	return cmd
}

// A confined child reads the file /etc/resolv.conf leads to, wherever the host keeps it, and with it
// nothing else of /run but the resolver's own folder. When the server's DNS changes while the child runs,
// systemd-resolved puts a new file in place of the old one: the child reads the new one.
func TestAChildReadsTheFileResolvConfLeadsTo(t *testing.T) {
	requireLandlock(t)
	for _, tc := range []struct {
		name, target string
		renews       bool // the child reads the file that takes the place of the first one
	}{
		{"systemd-resolved", "run/systemd/resolve/stub-resolv.conf", true},
		{"netconfig", "run/netconfig/resolv.conf", false},
		{"a file of /etc", "etc/resolv.conf", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := resolverHost(t, tc.target, false)
			cmd := inHeldFolder(t, `cat "$1/etc/resolv.conf"
for other in run/secret run/systemd/private/unit; do cat "$1/$other" 2>/dev/null; done
echo first; read -r _; cat "$1/etc/resolv.conf"; echo second`, root)
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			lines := bufio.NewScanner(stdout)
			until := func(end string) (got string) {
				for lines.Scan() && lines.Text() != end {
					got += lines.Text() + "\n"
				}
				return got
			}
			if got := until("first"); got != "nameserver 192.0.2.1\n" {
				t.Errorf("the child read %q, want the resolver's file alone", got)
			}
			next := filepath.Join(root, tc.target+".new")
			if err := os.WriteFile(next, []byte("nameserver 192.0.2.2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(next, filepath.Join(root, tc.target)); err != nil {
				t.Fatal(err)
			}
			if err := stdin.Close(); err != nil {
				t.Fatal(err)
			}
			if got := until("second"); tc.renews && got != "nameserver 192.0.2.2\n" {
				t.Errorf("after the server's DNS changed the child read %q, want the new file", got)
			}
			if err := cmd.Wait(); err != nil {
				t.Error(err)
			}
		})
	}
}

// Under the Olivares SELinux policy no child may look into /run/systemd, so it gets one that holds the
// resolver's folder and nothing else. Without that policy, or where another program keeps the
// resolver's file, the child sees the host's.
func TestTheResolversFolderIsAllAChildSeesOfSystemdUnderThePolicy(t *testing.T) {
	requireLandlock(t)
	RequireConfined(t, MountsUnavailable())
	for _, tc := range []struct {
		name, target string
		engineDomain bool
		want         string
	}{
		{"under the policy", "run/systemd/resolve/stub-resolv.conf", true, "resolve"},
		{"without the policy", "run/systemd/resolve/stub-resolv.conf", false, "private resolve"},
		{"under the policy, another resolver", "run/netconfig/resolv.conf", true, "private resolve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := resolverHost(t, tc.target, tc.engineDomain)
			// The policy is SELinux's: here Landlock lets the child list what is there.
			t.Cleanup(AddSystemReadOnlyForTest(filepath.Join(root, "run")))
			out, err := inHeldFolder(t, `echo $(ls "$1/run/systemd"); cat "$1/etc/resolv.conf"
if (echo x >"$1/run/systemd/new") 2>/dev/null; then echo written; fi`, root).CombinedOutput()
			if want := tc.want + "\nnameserver 192.0.2.1\n"; err != nil || string(out) != want {
				t.Errorf("the child sees %q (%v), want %q", out, err, want)
			}
		})
	}
}

// Every other launch gets the same: Command's helper reads the policy again in the child.
func TestAPlainChildGetsTheResolversFolderToo(t *testing.T) {
	requireLandlock(t)
	RequireConfined(t, MountsUnavailable())
	resolverHost(t, "run/systemd/resolve/stub-resolv.conf", true)
	cmd, state, err := Command(t.Context(), Policy{ReadWrite: []string{t.TempDir()}}, "/bin/true")
	if err != nil || state.Mode != ModeLandlock {
		t.Fatalf("Command: %v, %v", state, err)
	}
	m, ok := coreconfine.CommandMounts(cmd)
	if want := (DirIsolate{Root: systemdRunDir, Keep: resolvedDir()}); !ok || len(m.Isolate) != 1 || m.Isolate[0] != want {
		t.Errorf("the child's covers are %+v, want %+v", m.Isolate, want)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("the child: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}
