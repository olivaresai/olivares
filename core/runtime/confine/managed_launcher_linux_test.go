// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func copyTestExecutable(t *testing.T, dst string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// Under SELinux enforcing, olivares_tool_t cannot map /bin/sh or /usr/bin/env
// as a script interpreter. Executing a managed tool wrapper inside a Landlock
// domain that grants only the release's bin/ and lib/<program>/ (and dynamic
// loader libraries, never /bin or /usr/bin) proves the confinement helper
// unwraps the launcher after Landlock is active and executes the held binary
// descriptor directly without a shell.
func TestWrapExecutesManagedToolWrappersDirectlyWithoutShell(t *testing.T) {
	RequireLandlock(t, 0)

	t.Run("native binary wrapper under managed tools root", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := filepath.Join(toolsRoot, "antigravity", ".staging.1.5.0-linux-x64.deadbeef")
		binPath := filepath.Join(relDir, "bin", "agy_acp_server.par")
		target := filepath.Join(relDir, "lib", "agy_acp_server.par", "agy_acp_server.par")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agy_acp_server.par/agy_acp_server.par\" \"$@\"\n"
		if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
		copyTestExecutable(t, target)

		cmd := exec.Command(binPath, "--version")
		cmd.Env = []string{"OLIVARES_TEST_ECHO_LAUNCHER=1"}
		if _, err := Wrap(cmd, Policy{
			ReadOnly:         []string{filepath.Dir(binPath), filepath.Dir(target), "/lib", "/lib64", "/usr/lib", "/etc/ld.so.cache"},
			ManagedToolsRoot: toolsRoot,
		}); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("confined native wrapper failed without /bin/sh: %v\noutput: %s", err, out)
		}
		wantArgv := fmt.Sprintf("ARGV=[%q \"--version\"]", target)
		if !strings.Contains(string(out), wantArgv) {
			t.Fatalf("got %q, want %q", out, wantArgv)
		}
	})

	t.Run("look-alike wrapper outside managed tools root is NOT unwrapped", func(t *testing.T) {
		toolsRoot := t.TempDir()
		writableDir := t.TempDir()
		relDir := filepath.Join(writableDir, "antigravity", "1.5.0-linux-x64")
		binPath := filepath.Join(relDir, "bin", "agy_acp_server.par")
		target := filepath.Join(relDir, "lib", "agy_acp_server.par", "agy_acp_server.par")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agy_acp_server.par/agy_acp_server.par\" \"$@\"\n"
		if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
		copyTestExecutable(t, target)

		// Without /bin in ReadOnly, executing the unwrapped #!/bin/sh wrapper must fail
		// instead of unwrapping a path outside ManagedToolsRoot.
		cmd := exec.Command(binPath, "--version")
		cmd.Env = []string{"OLIVARES_TEST_ECHO_LAUNCHER=1"}
		if _, err := Wrap(cmd, Policy{
			ReadOnly:         []string{filepath.Dir(binPath), filepath.Dir(target), "/lib", "/lib64", "/usr/lib", "/etc/ld.so.cache"},
			ManagedToolsRoot: toolsRoot,
		}); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("wrapper outside ManagedToolsRoot was unwrapped and ran without /bin/sh: %s", out)
		}
	})

	t.Run("cursor cli wrapper probes node flags and falls back cleanly", func(t *testing.T) {
		toolsRoot := t.TempDir()
		relDir := filepath.Join(toolsRoot, "cursor", "2026.12.04-3564be9")
		binPath := filepath.Join(relDir, "bin", "agent")
		libDir := filepath.Join(relDir, "lib", "agent")
		cursorScript := filepath.Join(libDir, "cursor-agent")
		nodeBin := filepath.Join(libDir, "node")
		indexJS := filepath.Join(libDir, "index.js")
		if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agent/cursor-agent\" \"$@\"\n"
		if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
		vendorScript := "#!/usr/bin/env bash\nNODE_BIN=\"$SCRIPT_DIR/node\"\nNODE_FLAGS=\"--disable-sigusr1 --use-system-ca\"\nexec -a \"$0\" \"$NODE_BIN\" $NODE_FLAGS \"$SCRIPT_DIR/index.js\" \"$@\"\n"
		if err := os.WriteFile(cursorScript, []byte(vendorScript), 0o755); err != nil {
			t.Fatal(err)
		}
		copyTestExecutable(t, nodeBin)
		if err := os.WriteFile(indexJS, []byte("console.log('ok')\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct {
			name        string
			rejectFlags string
			wantArgv    string
		}{
			{
				name:        "both flags supported",
				rejectFlags: "",
				wantArgv:    fmt.Sprintf("ARGV=[%q \"--disable-sigusr1\" \"--use-system-ca\" %q \"--version\"]", cursorScript, indexJS),
			},
			{
				name:        "disable-sigusr1 rejected falls back to use-system-ca",
				rejectFlags: "--disable-sigusr1",
				wantArgv:    fmt.Sprintf("ARGV=[%q \"--use-system-ca\" %q \"--version\"]", cursorScript, indexJS),
			},
			{
				name:        "both flags rejected runs bare index.js",
				rejectFlags: "--disable-sigusr1,--use-system-ca",
				wantArgv:    fmt.Sprintf("ARGV=[%q %q \"--version\"]", cursorScript, indexJS),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				home := t.TempDir()
				cmd := exec.Command(binPath, "--version")
				cmd.Env = []string{
					"OLIVARES_TEST_ECHO_LAUNCHER=1",
					"OLIVARES_TEST_NODE_PROBE=1",
					"OLIVARES_TEST_NODE_REJECT_FLAGS=" + tc.rejectFlags,
					"HOME=" + home,
				}
				if _, err := Wrap(cmd, Policy{
					ReadOnly:         []string{filepath.Dir(binPath), libDir, "/lib", "/lib64", "/usr/lib", "/etc/ld.so.cache"},
					ManagedToolsRoot: toolsRoot,
				}); err != nil {
					t.Fatal(err)
				}
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("confined cursor wrapper failed without /bin/sh: %v\noutput: %s", err, out)
				}
				if !strings.Contains(string(out), tc.wantArgv) {
					t.Fatalf("got %q, want %q", out, tc.wantArgv)
				}
				if !strings.Contains(string(out), "CURSOR_INVOKED_AS=cursor-agent\n") {
					t.Fatalf("missing CURSOR_INVOKED_AS in %q", out)
				}
				wantCache := "NODE_COMPILE_CACHE=" + filepath.Join(home, ".cache", "cursor-compile-cache") + "\n"
				if !strings.Contains(string(out), wantCache) {
					t.Fatalf("got %q, want %q", out, wantCache)
				}
			})
		}
	})
}

func TestWrapRefusesDriftedVendorLauncherBeforeReady(t *testing.T) {
	RequireLandlock(t, 0)
	toolsRoot := t.TempDir()
	relDir := filepath.Join(toolsRoot, "cursor", "2026.12.04-3564be9")
	binPath := filepath.Join(relDir, "bin", "agent")
	libDir := filepath.Join(relDir, "lib", "agent")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agent/cursor-agent\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "cursor-agent"), []byte("#!/usr/bin/env bash\necho drifted\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyTestExecutable(t, filepath.Join(libDir, "node"))
	if err := os.WriteFile(filepath.Join(libDir, "index.js"), []byte("console.log('ok')\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyR.Close()
	cmd := exec.Command(binPath, "--version")
	if _, err := Wrap(cmd, Policy{
		ReadOnly:               []string{filepath.Dir(binPath), libDir, "/bin", "/usr", "/lib", "/lib64", "/etc/ld.so.cache"},
		ManagedToolsRoot:       toolsRoot,
		RefuseLauncherMismatch: true,
		Ready:                  readyW,
	}); err != nil {
		_ = readyW.Close()
		t.Fatal(err)
	}
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		_ = readyW.Close()
		t.Fatal(err)
	}
	_ = readyW.Close()
	readyMsg, _ := io.ReadAll(readyR)
	waitErr := cmd.Wait()
	var exited *exec.ExitError
	if !errors.As(waitErr, &exited) || exited.ExitCode() != 126 {
		t.Fatalf("waitErr = %v (output=%q), want exit 126", waitErr, out.String())
	}
	if strings.HasPrefix(string(readyMsg), "ready\n") {
		t.Fatalf("helper signaled ready on a refused drifted launcher: %q", readyMsg)
	}
	if !strings.Contains(string(readyMsg), "Cursor CLI") || !strings.Contains(string(readyMsg), "cursor-agent") {
		t.Fatalf("ready refusal = %q, want Cursor CLI and cursor-agent", readyMsg)
	}
}

// TestResolveManagedLauncherTOCTOUExecutesInspectedInode replaces the resolved binary on
// disk between ResolveManagedLauncher and ExecResolved. Executing the held O_NOFOLLOW
// descriptor via execveat(AT_EMPTY_PATH) runs the original inspected inode; path-based
// syscall.Exec would run the swapped attacker binary and fail this test.
func TestResolveManagedLauncherTOCTOUExecutesInspectedInode(t *testing.T) {
	toolsRoot := t.TempDir()
	relDir := filepath.Join(toolsRoot, "mistral-vibe", "3.1.1-linux-x64")
	binPath := filepath.Join(relDir, "bin", "vibe-acp")
	target := filepath.Join(relDir, "lib", "vibe-acp", "vibe-acp")
	swapSrc := filepath.Join(t.TempDir(), "swapped-binary")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/vibe-acp/vibe-acp\" \"$@\"\n"
	if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	copyTestExecutable(t, target)
	copyTestExecutable(t, swapSrc)

	origInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	swapInfo, err := os.Stat(swapSrc)
	if err != nil {
		t.Fatal(err)
	}
	origIno := origInfo.Sys().(*syscall.Stat_t).Ino
	swapIno := swapInfo.Sys().(*syscall.Stat_t).Ino
	if origIno == swapIno {
		t.Fatalf("original and replacement share inode %d", origIno)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "__owned_toctou_exec_helper", toolsRoot, binPath, swapSrc)
	cmd.Env = []string{"OLIVARES_TEST_ECHO_LAUNCHER=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("TOCTOU helper failed: %v\noutput: %s", err, out)
	}
	wantIno := fmt.Sprintf("EXE_INO=%d\n", origIno)
	if !strings.Contains(string(out), wantIno) {
		t.Fatalf("executed wrong inode (orig=%d, swapped=%d); output:\n%s", origIno, swapIno, out)
	}
	// Verify the file on disk truly was replaced with swapIno before exec.
	afterInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := afterInfo.Sys().(*syscall.Stat_t).Ino; got != swapIno {
		t.Fatalf("target on disk inode = %d, want swapped %d", got, swapIno)
	}
}

// TestExecResolvedProgramCanReopenItself runs a managed binary through its held descriptor.
// The kernel names that program /dev/fd/<n>; a program that reads its own file by that name
// (a self-extracting bundle, a script given to its interpreter) needs the descriptor to stay
// open across exec. Closed at exec, the name points at nothing or at another file.
func TestExecResolvedProgramCanReopenItself(t *testing.T) {
	toolsRoot := t.TempDir()
	relDir := filepath.Join(toolsRoot, "antigravity", "1.5.0-linux-x64")
	binPath := filepath.Join(relDir, "bin", "agy")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nexec \"$(dirname \"$0\")/../lib/agy/agy\" \"$@\"\n"
	if err := os.WriteFile(binPath, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	copyTestExecutable(t, filepath.Join(relDir, "lib", "agy", "agy"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "__owned_execfn_helper", toolsRoot, binPath)
	cmd.Env = []string{"OLIVARES_TEST_EXECFN_PROBE=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper failed: %v\noutput: %s", err, out)
	}
	if !strings.Contains(string(out), "EXECFN=/dev/fd/") || !strings.Contains(string(out), "SELF=true") {
		t.Fatalf("the started program cannot reopen its own file by the name the kernel gave it:\n%s", out)
	}
}

// openRelRegularAt opens only a canonical path below the directory it is given: a path
// that climbs out, starts at the root or is not clean is refused before any open, even
// where the file it would reach is a regular executable.
func TestOpenRelRegularAtRefusesNonCanonicalPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(root, "x"), filepath.Join(root, "sub", "x"), filepath.Join(root, "sub", "dir", "x")} {
		if err := os.WriteFile(p, []byte("\x7fELF"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sub, err := os.Open(filepath.Join(root, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	for _, rel := range []string{"../x", "dir/../../x", "./x", "dir//x", "dir/./x", "/x", ".", "..", ""} {
		fd, _, err := openRelRegularAt(int(sub.Fd()), rel, true)
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
		if fd >= 0 || !errors.Is(err, syscall.EINVAL) {
			t.Errorf("openRelRegularAt(%q) = fd %d, err %v; want refused with EINVAL", rel, fd, err)
		}
	}
	fd, _, err := openRelRegularAt(int(sub.Fd()), "dir/x", true)
	if err != nil {
		t.Fatalf("openRelRegularAt(dir/x) = %v, want the file", err)
	}
	_ = syscall.Close(fd)
}
