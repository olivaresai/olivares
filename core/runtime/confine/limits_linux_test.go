// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == "__owned_held_abi_helper" {
		abi, err := strconv.Atoi(os.Args[2])
		if err != nil {
			panic(err)
		}
		landlockABI = func() (int, error) { return abi, nil }
		os.Exit(RunHelper(os.Args[3:]))
	}
	if len(os.Args) > 3 && os.Args[1] == "__owned_stage_ready_helper" {
		// A stage in front of the helper (the network supervisor) that gives its own ready.
		fd, err := strconv.Atoi(os.Args[2])
		if err != nil {
			panic(err)
		}
		os.Exit(RunHelperWithReady(os.Args[3:], os.NewFile(uintptr(fd), "stage-ready")))
	}
	if len(os.Args) > 1 && os.Args[1] == replacedEngineStage {
		os.Exit(runReplacedEngine())
	}
	if len(os.Args) > 1 && os.Args[1] == outlivedEngineStage {
		os.Exit(runOutlivedEngine())
	}
	if len(os.Args) > 2 && os.Args[1] == fsizeStage {
		os.Exit(runFsizeStage(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == HelperArg {
		// The stages modules/sessions/confine runs in the engine: probe, mount layer, policy.
		if IsMountsProbe(os.Args[2:]) {
			os.Exit(RunMountsProbe(os.Args[2:]))
		}
		args, err := ConsumeMounts(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(126)
		}
		os.Exit(RunHelper(args))
	}
	if len(os.Args) > 1 && os.Args[1] == "__owned_limits_probe" {
		os.Exit(limitsProbe())
	}
	if len(os.Args) > 1 && os.Args[1] == "__owned_list_open_fds" {
		dir, err := os.Open("/proc/self/fd")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		dirFD := int(dir.Fd())
		names, err := dir.Readdirnames(-1)
		_ = dir.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var fds []int
		for _, name := range names {
			fd, convErr := strconv.Atoi(name)
			if convErr != nil || fd == dirFD {
				continue
			}
			// Ignore Go runtime's internal non-inherited O_CLOEXEC fds opened after exec
			// (such as the netpoller epoll fd); anything inherited across exec lacks O_CLOEXEC.
			if fd >= 3 {
				flags, ferr := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
				if ferr == nil && flags&unix.FD_CLOEXEC != 0 {
					continue
				}
			}
			fds = append(fds, fd)
		}
		slices.Sort(fds)
		parts := make([]string, len(fds))
		for i, fd := range fds {
			parts[i] = strconv.Itoa(fd)
		}
		fmt.Printf("FDS=%s\n", strings.Join(parts, ","))
		os.Exit(0)
	}
	if len(os.Args) > 4 && os.Args[1] == "__owned_toctou_exec_helper" {
		toolsRoot, binPath, swapSrc := os.Args[2], os.Args[3], os.Args[4]
		resolved, err := ResolveManagedLauncher(binPath, []string{binPath, "--version"}, os.Environ(), ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(126)
		}
		if resolved.ExecFD < 0 {
			fmt.Fprintln(os.Stderr, "expected held ExecFD")
			os.Exit(125)
		}
		// Atomically replace the target binary on disk between inspection and exec.
		if err := os.Rename(swapSrc, resolved.Program); err != nil {
			resolved.Close()
			fmt.Fprintln(os.Stderr, "swap failed:", err)
			os.Exit(124)
		}
		if err := ExecResolved(resolved); err != nil {
			resolved.Close()
			fmt.Fprintln(os.Stderr, "exec failed:", err)
			os.Exit(123)
		}
		os.Exit(122)
	}
	if len(os.Args) > 3 && os.Args[1] == "__owned_execfn_helper" {
		toolsRoot, binPath := os.Args[2], os.Args[3]
		resolved, err := ResolveManagedLauncher(binPath, []string{binPath, "--version"}, os.Environ(), ManagedLauncherOptions{
			ManagedToolsRoot: toolsRoot,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(126)
		}
		if resolved.ExecFD < 0 {
			fmt.Fprintln(os.Stderr, "expected held ExecFD")
			os.Exit(125)
		}
		if err := CloseExtraFDsOnExec(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(124)
		}
		if err := ExecResolved(resolved); err != nil {
			fmt.Fprintln(os.Stderr, "exec failed:", err)
			os.Exit(123)
		}
		os.Exit(122)
	}
	if os.Getenv("OLIVARES_TEST_EXECFN_PROBE") == "1" {
		// A program run by execveat(AT_EMPTY_PATH) is named /dev/fd/<n> by the kernel
		// (AT_EXECFN); a self-extracting program reopens itself by that name.
		name, err := execFileName()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var exe, self syscall.Stat_t
		if err := syscall.Stat("/proc/self/exe", &exe); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		f, err := os.Open(name)
		if err != nil {
			fmt.Printf("EXECFN=%s OPEN_ERR=%v\n", name, err)
			os.Exit(0)
		}
		if err := syscall.Fstat(int(f.Fd()), &self); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("EXECFN=%s SELF=%t\n", name, self.Dev == exe.Dev && self.Ino == exe.Ino)
		os.Exit(0)
	}
	if os.Getenv("OLIVARES_TEST_ECHO_LAUNCHER") == "1" {
		if len(os.Args) >= 2 && os.Args[len(os.Args)-1] == "--version" && os.Getenv("OLIVARES_TEST_NODE_PROBE") == "1" &&
			!slices.ContainsFunc(os.Args[1:], func(a string) bool { return strings.HasSuffix(a, "index.js") }) {
			reject := strings.Split(os.Getenv("OLIVARES_TEST_NODE_REJECT_FLAGS"), ",")
			for _, arg := range os.Args[1 : len(os.Args)-1] {
				for _, bad := range reject {
					if bad != "" && arg == bad {
						os.Exit(9)
					}
				}
			}
			fmt.Println("v22.0.0")
			os.Exit(0)
		}
		var exeIno uint64
		if info, err := os.Stat("/proc/self/exe"); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				exeIno = st.Ino
			}
		}
		fmt.Printf("ARGV=%q\nCURSOR_INVOKED_AS=%s\nNODE_COMPILE_CACHE=%s\nEXE_INO=%d\n",
			os.Args, os.Getenv("CURSOR_INVOKED_AS"), os.Getenv("NODE_COMPILE_CACHE"), exeIno)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// execFileName reads the name the kernel gave this program at exec (AT_EXECFN), from its
// own memory through /proc/self/mem.
func execFileName() (string, error) {
	auxv, err := unix.Auxv()
	if err != nil {
		return "", err
	}
	const atExecFn = 31
	for _, kv := range auxv {
		if kv[0] != atExecFn {
			continue
		}
		mem, err := os.Open("/proc/self/mem")
		if err != nil {
			return "", err
		}
		defer mem.Close()
		buf := make([]byte, 4096)
		n, err := mem.ReadAt(buf, int64(kv[1]))
		if n == 0 {
			return "", fmt.Errorf("read AT_EXECFN: %w", err)
		}
		if i := bytes.IndexByte(buf[:n], 0); i >= 0 {
			return string(buf[:i]), nil
		}
		return "", errors.New("AT_EXECFN is not terminated")
	}
	return "", errors.New("no AT_EXECFN in the auxiliary vector")
}

type limitResult struct {
	Core, File                           uint64
	Nice                                 int
	DeniedFile, DeniedDevice, NoNewPrivs bool
}

func limitsProbe() int {
	var core, file unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &core); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := unix.Getrlimit(unix.RLIMIT_FSIZE, &file); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	priority, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, readErr := os.ReadFile(os.Args[2])
	f, deviceErr := os.Open("/dev/null")
	if f != nil {
		_ = f.Close()
	}
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(limitResult{Core: core.Cur, File: file.Cur, Nice: 20 - priority, DeniedFile: os.IsPermission(readErr), DeniedDevice: os.IsPermission(deviceErr), NoNewPrivs: nnp == 1})
	return 0
}

func TestSharedHelperHasNoImplicitGrantsOrLimits(t *testing.T) {
	RequireLandlock(t, 0)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	secret := t.TempDir() + "/synthetic-secret"
	if err := os.WriteFile(secret, []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	var core, file unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &core); err != nil {
		t.Fatal(err)
	}
	if err := unix.Getrlimit(unix.RLIMIT_FSIZE, &file); err != nil {
		t.Fatal(err)
	}
	priority, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "__owned_limits_probe", secret)
	// Race builds need the ELF interpreter and libc; the fixture grants them explicitly.
	if _, err := Wrap(cmd, Policy{ReadOnly: []string{self, "/lib", "/lib64"}}); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shared child: %v: %s", err, out)
	}
	var got limitResult
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("child output %q: %v", out, err)
	}
	if got.Core != core.Cur || got.File != file.Cur || got.Nice != 20-priority {
		t.Errorf("shared helper imposed limits: %+v; parent core=%d file=%d nice=%d", got, core.Cur, file.Cur, 20-priority)
	}
	if !got.DeniedFile {
		t.Error("shared helper implicitly granted the synthetic secret")
	}
	if !got.DeniedDevice {
		t.Error("shared helper implicitly granted /dev/null")
	}
	if !got.NoNewPrivs {
		t.Error("shared helper did not set no_new_privs")
	}
}

func TestSharedHelperKeepsAValidatedDirectoryReadOnlyAndClosesItsHandle(t *testing.T) {
	if Probe().Mode != ModeLandlock || Probe().ABI < 3 {
		t.Fatal("this named kernel check needs Landlock with truncation protection")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture")
	if err := os.WriteFile(path, []byte("synthetic-shared-handle"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `
/bin/cat "$1" || exit 6
if ( : <&3 ) 2>/dev/null; then echo inherited-directory-handle; exit 7; fi
if ( printf changed > "$1" ) 2>/dev/null; then echo reopened-write; exit 8; fi
`, "sh", path)
	if _, err := Wrap(cmd, Policy{ReadOnly: []string{"/bin", "/lib", "/lib64"}, SealedFiles: []*os.File{file}, Devices: []Device{{Path: "/dev/null", Write: true}}}); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "synthetic-shared-handle" {
		t.Fatalf("shared held-directory read/deny/close control: %v: %s", err, out)
	}
	if value, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(value)) != "synthetic-shared-handle" {
		t.Fatal("the sealed file changed")
	}
}

// A caller of Wrap that asks for the launch handshake hears "ready" only once the child
// is confined, through the same explicit helper the engine re-executes.
func TestWrapCarriesTheReadyHandshakeThroughTheHelper(t *testing.T) {
	RequireLandlock(t, 0)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	cmd := exec.CommandContext(t.Context(), self, "__owned_limits_probe", "/nonexistent")
	if _, err := Wrap(cmd, Policy{ReadOnly: []string{self, "/lib", "/lib64"}, Ready: write}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	got, err := io.ReadAll(read)
	if waitErr := cmd.Wait(); waitErr != nil {
		t.Fatalf("confined child: %v", waitErr)
	}
	if err != nil || string(got) != "ready\n" {
		t.Fatalf("handshake = %q, %v; want %q", got, err, "ready\n")
	}
}
