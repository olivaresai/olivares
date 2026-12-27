// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const containerRelayDomain = "olivares_container_relay_t"

var (
	selinuxEnforcePath      = "/sys/fs/selinux/enforce"
	hostNonGlibcLinux       = detectNonGlibcLinux
	probeCursorNodeFlags    = defaultProbeCursorNodeFlags
	cursorNodeProbeExtraEnv func([]string) []string
)

// Close closes any held execution descriptor on r.
func (r *ManagedLauncherResult) Close() {
	if r != nil && r.ExecFD >= 0 {
		_ = unix.Close(r.ExecFD)
		r.ExecFD = -1
	}
}

// SELinuxEnforcingConfined reports whether the host has SELinux in enforcing mode and
// the current thread is confined under the Olivares engine or container-relay domain
// (where falling back to a shell or Node trampoline inside olivares_tool_t is refused).
func SELinuxEnforcingConfined() bool {
	enforce, err := os.ReadFile(selinuxEnforcePath)
	if err != nil || strings.TrimSpace(string(enforce)) != "1" {
		return false
	}
	domain := currentSELinuxDomain()
	return domain == engineDomain || domain == containerRelayDomain
}

// InEngineDomain reports whether this process runs in the engine's domain of the Olivares SELinux
// policy, whether the host enforces it or only logs.
func InEngineDomain() bool { return currentSELinuxDomain() == engineDomain }

func currentSELinuxDomain() string {
	current, err := os.ReadFile(selinuxThreadCurrentPath)
	if err != nil {
		return ""
	}
	fields := strings.SplitN(strings.TrimRight(string(current), "\x00\n"), ":", 4)
	if len(fields) != 4 {
		return ""
	}
	return fields[2]
}

// ResolveManagedLauncher unwraps an Olivares-installed wrapper at
// <managedToolsRoot>/<driver>/<release-or-staging>/bin/<program> into the real binary
// inside its sibling lib/<program>/ directory so the confinement helper executes the
// tool binary directly into olivares_tool_t without invoking /bin/sh or /usr/bin/env bash.
//
// Every directory and file from opts.ManagedToolsRoot down to the target binary is opened
// step by step with O_NOFOLLOW|O_CLOEXEC from held directory descriptors, never re-opening
// inspected paths by name. For unwrapped native binaries, ManagedLauncherResult.ExecFD
// holds the verified O_RDONLY|O_NOFOLLOW|O_CLOEXEC descriptor so ExecResolved executes the
// exact inspected inode via execveat(AT_EMPTY_PATH).
func ResolveManagedLauncher(program string, argv, env []string, opts ManagedLauncherOptions) (ManagedLauncherResult, error) {
	unchanged := ManagedLauncherResult{Program: program, Argv: argv, Env: env, ExecFD: -1}
	if program == "" || len(argv) == 0 {
		return unchanged, nil
	}
	driver, release, base, ok := parseManagedToolsProgram(opts.ManagedToolsRoot, program)
	if !ok {
		return unchanged, nil
	}
	rootFD, err := openNoSymlinks(opts.ManagedToolsRoot, unix.O_DIRECTORY)
	if err != nil {
		return unchanged, nil
	}
	defer func() { _ = unix.Close(rootFD) }()

	driverFD, err := openDirNoFollowAt(rootFD, driver)
	if err != nil {
		return unchanged, nil
	}
	defer func() { _ = unix.Close(driverFD) }()

	releaseFD, err := openDirNoFollowAt(driverFD, release)
	if err != nil {
		return unchanged, nil
	}
	defer func() { _ = unix.Close(releaseFD) }()

	binFD, err := openDirNoFollowAt(releaseFD, "bin")
	if err != nil {
		return unchanged, nil
	}
	defer func() { _ = unix.Close(binFD) }()

	libParentFD, err := openDirNoFollowAt(releaseFD, "lib")
	if err != nil {
		return unchanged, nil
	}
	defer func() { _ = unix.Close(libParentFD) }()

	libFD, err := openDirNoFollowAt(libParentFD, base)
	if err != nil {
		return unchanged, nil
	}
	defer func() { _ = unix.Close(libFD) }()

	progFD, _, err := openRelRegularAt(binFD, base, true)
	if err != nil {
		return unchanged, nil
	}
	raw, ok := preadBounded(progFD, managedLauncherMaxBytes)
	_ = unix.Close(progFD)
	if !ok {
		return unchanged, nil
	}

	releasePath := filepath.Join(opts.ManagedToolsRoot, driver, release)
	libPath := filepath.Join(releasePath, "lib", base)

	if rel, ok := parseManagedExecWrapper(base, string(raw)); ok {
		targetPath := filepath.Join(libPath, filepath.FromSlash(rel))
		targetFD, isSymlink, err := openRelRegularAt(libFD, rel, true)
		if isSymlink {
			return unchanged, nil
		}
		if err != nil {
			if base == "agent" && rel == "cursor-agent" {
				return mismatchResult(unchanged, opts, &ManagedLauncherMismatchError{
					Tool:   managedToolDisplayName(driver, base),
					Script: path.Base(rel),
					Reason: "vendor launcher script is missing or not executable",
				})
			}
			return unchanged, nil
		}
		head, ok := preadPrefix(targetFD, 32)
		if !ok {
			_ = unix.Close(targetFD)
			if base == "agent" && rel == "cursor-agent" {
				return mismatchResult(unchanged, opts, &ManagedLauncherMismatchError{
					Tool:   managedToolDisplayName(driver, base),
					Script: path.Base(rel),
					Reason: "vendor launcher script could not be read",
				})
			}
			return unchanged, nil
		}
		// Direct native binary (for example Antigravity, Mistral Vibe, Muse Code):
		// exec the held O_NOFOLLOW descriptor directly with argv[0]=targetPath,
		// matching `exec "$(dirname "$0")/../lib/<program>/<rel>" "$@"`.
		if !bytes.HasPrefix(head, []byte("#!")) {
			outArgv := make([]string, len(argv))
			outArgv[0] = targetPath
			copy(outArgv[1:], argv[1:])
			if base == "agy_acp_server.par" && rel == base {
				env = withAntigravityHarness(env, libFD, libPath)
			}
			return ManagedLauncherResult{Program: targetPath, Argv: outArgv, Env: env, ExecFD: targetFD}, nil
		}
		// Cursor CLI's lib/agent/cursor-agent is a #!/usr/bin/env bash script around
		// its bundled lib/agent/node and lib/agent/index.js.
		if base == "agent" && rel == "cursor-agent" {
			res, mismatch, isSymlink := resolveCursorLauncherAt(driver, base, libFD, libPath, targetFD, targetPath, head, argv, env, opts)
			_ = unix.Close(targetFD)
			if isSymlink {
				return unchanged, nil
			}
			if mismatch != nil {
				return mismatchResult(unchanged, opts, mismatch)
			}
			return res, nil
		}
		_ = unix.Close(targetFD)
		return mismatchResult(unchanged, opts, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: path.Base(rel),
			Reason: "managed exec wrapper points to an unrecognized script",
		})
	}

	// GitHub Copilot's npm package ships a thin Node.js loader (npm-loader.js)
	// whose job is spawning @github/copilot-linux-<arch>/copilot. Executing the
	// platform's native binary directly via its held descriptor avoids the Node.js
	// trampoline and execute_no_trans on olivares_tool_lib_t.
	if base == "copilot" {
		if rel, ok := parseManagedNPMLauncher(base, string(raw)); ok && strings.HasPrefix(rel, "node_modules/@github/copilot/") {
			res, mismatch, isSymlink := resolveCopilotLauncherAt(driver, base, libFD, libPath, rel, argv, env, opts)
			if isSymlink {
				return unchanged, nil
			}
			if mismatch != nil {
				return mismatchResult(unchanged, opts, mismatch)
			}
			return res, nil
		}
	}

	// Qwen Code re-executes process.execPath (the pinned Node.js binary under
	// tools/.nodejs) at startup to raise V8's heap limit unless
	// QWEN_CODE_NO_RELAUNCH is set. libFD was already verified symlink-free above.
	if base == "qwen" {
		if rel, ok := parseManagedNPMLauncher(base, string(raw)); ok && strings.HasPrefix(rel, "node_modules/@qwen-code/") {
			if envValue(env, "QWEN_CODE_NO_RELAUNCH") == "" {
				return ManagedLauncherResult{
					Program: program,
					Argv:    argv,
					Env:     setEnv(env, "QWEN_CODE_NO_RELAUNCH", "true"),
					ExecFD:  -1,
				}, nil
			}
		}
	}

	return unchanged, nil
}

// antigravityHarness is the second program of Antigravity's archive, which its ACP server
// starts for every session.
const antigravityHarness = "localharness_external"

// withAntigravityHarness names Antigravity's second program to its ACP server. The server
// looks for it beside its own name, and started through a descriptor that name is
// /dev/fd/<n> (ExecResolved): it finds nothing there and refuses every session.
// ANTIGRAVITY_HARNESS_PATH is its own variable for that path. The path is the release the
// server itself was judged in, never one the environment brought.
func withAntigravityHarness(env []string, libFD int, libPath string) []string {
	fd, _, err := openRelRegularAt(libFD, antigravityHarness, true)
	if err != nil {
		return env // the server's own error says what it does not find
	}
	_ = unix.Close(fd)
	return setEnv(env, "ANTIGRAVITY_HARNESS_PATH", filepath.Join(libPath, antigravityHarness))
}

func mismatchResult(unchanged ManagedLauncherResult, opts ManagedLauncherOptions, mismatch *ManagedLauncherMismatchError) (ManagedLauncherResult, error) {
	if opts.RefuseOnMismatch {
		return ManagedLauncherResult{ExecFD: -1, Mismatch: mismatch}, mismatch
	}
	unchanged.Mismatch = mismatch
	return unchanged, nil
}

func resolveCopilotLauncherAt(driver, base string, libFD int, libPath, loaderRel string, argv, env []string, _ ManagedLauncherOptions) (ManagedLauncherResult, *ManagedLauncherMismatchError, bool) {
	scriptName := path.Base(loaderRel)
	loaderFD, isSymlink, err := openRelRegularAt(libFD, loaderRel, false)
	if isSymlink {
		return ManagedLauncherResult{ExecFD: -1}, nil, true
	}
	if err != nil {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: scriptName,
			Reason: "Copilot npm loader script is missing or unreadable",
		}, false
	}
	loader, ok := preadBounded(loaderFD, cursorScriptMaxBytes)
	_ = unix.Close(loaderFD)
	if !ok || !bytes.Contains(loader, []byte("@github/copilot-")) {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: scriptName,
			Reason: "Copilot npm loader script does not match expected platform loader",
		}, false
	}
	candidates, ok := copilotPackageCandidates(hostNonGlibcLinux(), runtime.GOARCH)
	if !ok {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: scriptName,
			Reason: "unsupported architecture for Copilot native binary",
		}, false
	}
	for _, pkg := range candidates {
		candRel := path.Join("node_modules", "@github", pkg, "copilot")
		nativeFD, candSymlink, err := openRelRegularAt(libFD, candRel, true)
		if candSymlink {
			return ManagedLauncherResult{ExecFD: -1}, nil, true
		}
		if err != nil {
			continue
		}
		head, ok := preadPrefix(nativeFD, 4)
		if !ok || bytes.HasPrefix(head, []byte("#!")) {
			_ = unix.Close(nativeFD)
			continue
		}
		candidatePath := filepath.Join(libPath, filepath.FromSlash(candRel))
		outArgv := make([]string, len(argv))
		outArgv[0] = candidatePath
		copy(outArgv[1:], argv[1:])
		outEnv := setEnv(env, "PATH", copilotNPMPath)
		if envValue(outEnv, "COPILOT_PKG_CACHE_HOME") == "" {
			if tmpDir, ok := safeEnvPath(envValue(outEnv, "TMPDIR")); ok {
				outEnv = setEnv(outEnv, "COPILOT_PKG_CACHE_HOME", filepath.Join(tmpDir, "copilot-cache"))
			}
		}
		if envValue(outEnv, "COPILOT_AUTO_UPDATE") == "" {
			outEnv = setEnv(outEnv, "COPILOT_AUTO_UPDATE", "false")
		}
		return ManagedLauncherResult{Program: candidatePath, Argv: outArgv, Env: outEnv, ExecFD: nativeFD}, nil, false
	}
	return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
		Tool:   managedToolDisplayName(driver, base),
		Script: scriptName,
		Reason: "expected native Copilot platform binary was not found",
	}, false
}

func resolveCursorLauncherAt(driver, base string, libFD int, libPath string, scriptFD int, targetPath string, head []byte, argv, env []string, opts ManagedLauncherOptions) (ManagedLauncherResult, *ManagedLauncherMismatchError, bool) {
	if !bytes.HasPrefix(head, []byte("#!/usr/bin/env bash\n")) {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: "cursor-agent",
			Reason: "cursor-agent shebang changed",
		}, false
	}
	script, ok := preadBounded(scriptFD, cursorScriptMaxBytes)
	if !ok {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: "cursor-agent",
			Reason: "cursor-agent script could not be read within bounds",
		}, false
	}
	if !bytes.Contains(script, []byte(`"$NODE_BIN"`)) || !bytes.Contains(script, []byte(`"$SCRIPT_DIR/index.js"`)) {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: "cursor-agent",
			Reason: "cursor-agent script no longer invokes bundled node and index.js",
		}, false
	}
	nodeFD, isSymlink, err := openRelRegularAt(libFD, "node", true)
	if isSymlink {
		return ManagedLauncherResult{ExecFD: -1}, nil, true
	}
	if err != nil {
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: "cursor-agent",
			Reason: "bundled Cursor node executable is missing or not executable",
		}, false
	}
	nodeHead, ok := preadPrefix(nodeFD, 4)
	if !ok || bytes.HasPrefix(nodeHead, []byte("#!")) {
		_ = unix.Close(nodeFD)
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: "cursor-agent",
			Reason: "bundled Cursor node is not a native binary",
		}, false
	}
	indexFD, idxSymlink, err := openRelRegularAt(libFD, "index.js", false)
	if idxSymlink {
		_ = unix.Close(nodeFD)
		return ManagedLauncherResult{ExecFD: -1}, nil, true
	}
	if err != nil {
		_ = unix.Close(nodeFD)
		return ManagedLauncherResult{ExecFD: -1}, &ManagedLauncherMismatchError{
			Tool:   managedToolDisplayName(driver, base),
			Script: "cursor-agent",
			Reason: "bundled Cursor index.js is missing",
		}, false
	}
	_ = unix.Close(indexFD)

	nodePath := filepath.Join(libPath, "node")
	indexPath := filepath.Join(libPath, "index.js")
	primary, fallback := cursorDesiredFlags(script, env)
	var flags []string
	switch {
	case len(primary) == 0:
	case opts.InspectOnly:
		flags = primary
	case probeCursorNodeFlags(nodeFD, nodePath, primary, env):
		flags = primary
	case len(fallback) > 0 && probeCursorNodeFlags(nodeFD, nodePath, fallback, env):
		flags = fallback
	}

	outArgv := make([]string, 0, 2+len(flags)+len(argv)-1)
	outArgv = append(outArgv, targetPath)
	outArgv = append(outArgv, flags...)
	outArgv = append(outArgv, indexPath)
	outArgv = append(outArgv, argv[1:]...)

	outEnv := setEnv(env, "CURSOR_INVOKED_AS", filepath.Base(targetPath))
	if envValue(outEnv, "NODE_COMPILE_CACHE") == "" {
		if home, ok := safeEnvPath(envValue(outEnv, "HOME")); ok {
			cacheBase := filepath.Join(home, ".cache")
			if xdg, ok := safeEnvPath(envValue(outEnv, "XDG_CACHE_HOME")); ok {
				cacheBase = xdg
			}
			outEnv = setEnv(outEnv, "NODE_COMPILE_CACHE", filepath.Join(cacheBase, "cursor-compile-cache"))
		}
	}
	return ManagedLauncherResult{Program: nodePath, Argv: outArgv, Env: outEnv, ExecFD: nodeFD}, nil, false
}

// ExecResolved replaces the current process with res. When res.ExecFD >= 0, it executes
// the exact descriptor inspected by ResolveManagedLauncher via execveat(AT_EMPTY_PATH),
// closing any TOCTOU window between inspection and execution. The kernel names the new
// program /dev/fd/<n> (AT_EXECFN), so the descriptor stays open across
// exec: a program that reopens its own file by that name (a self-extracting bundle) finds
// it. It is the read-only descriptor of the program's own file and nothing more; callers
// mark every other descriptor close-on-exec first.
func ExecResolved(res ManagedLauncherResult) error {
	runtime.LockOSThread()
	if res.ExecFD >= 0 {
		if _, err := unix.FcntlInt(uintptr(res.ExecFD), unix.F_SETFD, 0); err != nil {
			return fmt.Errorf("keep the program's descriptor open across exec: %w", err)
		}
		return execveatFD(res.ExecFD, res.Argv, res.Env)
	}
	return syscall.Exec(res.Program, res.Argv, res.Env) // #nosec G204 -- caller resolved this program path without a shell
}

func execveatFD(fd int, argv, env []string) error {
	argvp, err := syscall.SlicePtrFromStrings(argv)
	if err != nil {
		return err
	}
	envp, err := syscall.SlicePtrFromStrings(env)
	if err != nil {
		return err
	}
	empty, err := syscall.BytePtrFromString("")
	if err != nil {
		return err
	}
	_, _, errno := unix.Syscall6(
		unix.SYS_EXECVEAT,
		uintptr(fd),
		uintptr(unsafe.Pointer(empty)),
		uintptr(unsafe.Pointer(&argvp[0])),
		uintptr(unsafe.Pointer(&envp[0])),
		uintptr(unix.AT_EMPTY_PATH),
		0,
	)
	return errno
}

func openDirNoFollowAt(dirFD int, name string) (int, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') || strings.ContainsRune(name, 0) {
		return -1, unix.EINVAL
	}
	// Omit O_DIRECTORY so a symlink opens as an O_PATH symlink handle and Fstat
	// below deterministically reports ELOOP on every Linux kernel version.
	fd, err := unix.Openat(dirFD, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		_ = unix.Close(fd)
		return -1, unix.ELOOP
	case unix.S_IFDIR:
		return fd, nil
	default:
		_ = unix.Close(fd)
		return -1, unix.ENOTDIR
	}
}

func openRelRegularAt(dirFD int, rel string, requireExec bool) (int, bool, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || path.Clean(rel) != rel || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.ContainsRune(rel, 0) {
		return -1, false, unix.EINVAL
	}
	parts := strings.Split(rel, "/")
	curFD := dirFD
	owned := false
	for _, part := range parts[:len(parts)-1] {
		next, err := openDirNoFollowAt(curFD, part)
		if owned {
			_ = unix.Close(curFD)
		}
		if err != nil {
			return -1, errors.Is(err, unix.ELOOP), err
		}
		curFD = next
		owned = true
	}
	leaf := parts[len(parts)-1]
	leafFD, err := unix.Openat(curFD, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if owned {
		_ = unix.Close(curFD)
	}
	if err != nil {
		return -1, errors.Is(err, unix.ELOOP), err
	}
	var st unix.Stat_t
	if err := unix.Fstat(leafFD, &st); err != nil {
		_ = unix.Close(leafFD)
		return -1, false, err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		_ = unix.Close(leafFD)
		return -1, true, unix.ELOOP
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = unix.Close(leafFD)
		return -1, false, unix.EINVAL
	}
	if requireExec && st.Mode&0o111 == 0 {
		_ = unix.Close(leafFD)
		return -1, false, unix.EACCES
	}
	_ = unix.SetNonblock(leafFD, false)
	return leafFD, false, nil
}

func preadBounded(fd int, limit int64) ([]byte, bool) {
	out := make([]byte, 0, min(limit+1, 4096))
	buf := make([]byte, 4096)
	var offset int64
	for {
		n, err := unix.Pread(fd, buf, offset)
		if n > 0 {
			out = append(out, buf[:n]...)
			offset += int64(n)
			if int64(len(out)) > limit {
				return nil, false
			}
		}
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, false
		}
		if n == 0 {
			return out, true
		}
	}
}

func preadPrefix(fd int, n int) ([]byte, bool) {
	buf := make([]byte, n)
	var total int
	for total < n {
		got, err := unix.Pread(fd, buf[total:], int64(total))
		if got > 0 {
			total += got
		}
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, false
		}
		if got == 0 {
			break
		}
	}
	return buf[:total], total > 0
}

// detectNonGlibcLinux matches detect-libc's isNonGlibcLinuxSync without executing ldd:
// returns true only when a musl dynamic loader is present and no glibc loader is found.
func detectNonGlibcLinux() bool {
	glibc := false
	for _, pattern := range []string{
		"/lib64/ld-linux-*.so.*", "/lib/ld-linux-*.so.*",
		"/usr/lib64/ld-linux-*.so.*", "/usr/lib/ld-linux-*.so.*",
		"/lib/*-linux-gnu/ld-linux-*.so.*", "/usr/lib/*-linux-gnu/ld-linux-*.so.*",
	} {
		if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
			glibc = true
			break
		}
	}
	if glibc {
		return false
	}
	for _, pattern := range []string{"/lib/ld-musl-*.so.1", "/usr/lib/ld-musl-*.so.1"} {
		if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
			return true
		}
	}
	return false
}

// defaultProbeCursorNodeFlags matches Cursor's cursor-agent script by testing
// `"$NODE_BIN" $NODE_FLAGS --version` before committing to flags. Inside
// olivares_container_relay_t (where spawning a short-lived child with relay-owned
// /dev/null would need relay->tool fd use), it inspects the held node ELF descriptor
// directly for the flag strings instead of spawning a probe subprocess.
func defaultProbeCursorNodeFlags(nodeFD int, nodePath string, flags, env []string) bool {
	if len(flags) == 0 {
		return true
	}
	if currentSELinuxDomain() == containerRelayDomain {
		return elfSupportsNodeFlags(nodeFD, flags)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	probeArgs := append(slices.Clone(flags), "--version")
	cmd := exec.CommandContext(ctx, nodePath, probeArgs...) // #nosec G204 -- verified managed Node binary under ManagedToolsRoot; no shell
	cmd.Env = buildCursorNodeProbeEnv(env)
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		defer devNull.Close()
		cmd.Stdin, cmd.Stdout, cmd.Stderr = devNull, devNull, devNull
	} else {
		cmd.Stdin = bytes.NewReader(nil)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
	}
	return cmd.Run() == nil
}

// buildCursorNodeProbeEnv constructs the minimal environment for probing Node CLI flags.
// Production binaries never forward test environment variables; only the package's test
// binary installs cursorNodeProbeExtraEnv to exercise the echo launcher.
func buildCursorNodeProbeEnv(env []string) []string {
	var probeEnv []string
	if cursorNodeProbeExtraEnv != nil {
		probeEnv = append(probeEnv, cursorNodeProbeExtraEnv(env)...)
	}
	probeEnv = append(probeEnv, "PATH="+copilotNPMPath)
	if home, ok := safeEnvPath(envValue(env, "HOME")); ok {
		probeEnv = append(probeEnv, "HOME="+home)
	}
	return probeEnv
}

type fdReaderAt int

func (fd fdReaderAt) ReadAt(p []byte, off int64) (int, error) {
	total := 0
	for total < len(p) {
		n, err := unix.Pread(int(fd), p[total:], off+int64(total))
		if n > 0 {
			total += n
		}
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.EOF
		}
	}
	return total, nil
}

// elfSupportsNodeFlags checks whether an ELF binary's .rodata section contains every
// requested Node CLI flag as a literal string.
func elfSupportsNodeFlags(fd int, flags []string) bool {
	if fd < 0 {
		return false
	}
	f, err := elf.NewFile(fdReaderAt(fd))
	if err != nil {
		return false
	}
	sec := f.Section(".rodata")
	if sec == nil || sec.Size == 0 {
		return false
	}
	remaining := make(map[string]struct{}, len(flags))
	maxLen := 0
	for _, flag := range flags {
		remaining[flag] = struct{}{}
		if len(flag) > maxLen {
			maxLen = len(flag)
		}
	}
	const chunkSize = 1 << 20
	buf := make([]byte, chunkSize+maxLen)
	var carry int
	r := sec.Open()
	for len(remaining) > 0 {
		n, rerr := r.Read(buf[carry : carry+chunkSize])
		if n > 0 {
			window := buf[:carry+n]
			for flag := range remaining {
				if bytes.Contains(window, []byte(flag)) {
					delete(remaining, flag)
				}
			}
			if maxLen > 1 && len(window) >= maxLen-1 {
				carry = copy(buf[:maxLen-1], window[len(window)-(maxLen-1):])
			} else {
				carry = copy(buf, window)
			}
		}
		if rerr != nil {
			break
		}
	}
	return len(remaining) == 0
}
