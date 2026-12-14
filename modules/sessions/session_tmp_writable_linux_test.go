// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A session's terminal and the commands its tool runs write scratch files in /tmp and /var/tmp by
// name: compilers, package managers, Git, curl -o /tmp/f, a shell's here-documents. Every native
// session and terminal runs in a network boundary of its own, and such a child kept the host's
// /tmp, which its confinement does not let it write: «Permission denied». Each launch now has a
// /tmp and a /var/tmp of its own, a tmpfs that nobody else sees, its person's other sessions and
// terminals included, held to OLIVARES_SESSION_TMP_MAX, which goes with it. $TMPDIR stays the
// person's.

const (
	ownTmpHoldArg      = "fixture-own-tmp-hold"
	ownTmpProviderArg  = "fixture-own-tmp-provider"
	ownTmpProviderEnv  = "OLIVARES_TEST_OWN_TMP_PROVIDER"
	containerOwnTmpArg = "fixture-container-own-tmp"
)

func init() {
	if len(os.Args) > 4 && os.Args[1] == ownTmpHoldArg {
		size, _ := strconv.ParseUint(os.Args[4], 10, 64)
		os.Exit(runOwnTmpHold(os.Args[2], os.Args[3] == "fill", size))
	}
	if len(os.Args) > 2 && os.Args[1] == containerOwnTmpArg {
		size, _ := strconv.ParseUint(os.Args[2], 10, 64)
		os.Exit(runContainerOwnTmp(size))
	}
	if len(os.Args) > 3 && os.Args[1] == ownTmpProviderArg {
		size, _ := strconv.ParseUint(os.Args[3], 10, 64)
		os.Exit(runOwnTmpProvider(os.Args[2], size))
	}
}

// tmpDirs are the temporary directories a program writes to by name on this host: /tmp, and
// /var/tmp where the system has one apart from /tmp.
func tmpDirs() []string {
	dirs := []string{sharedTemp}
	if isDir(resolvedPath(sharedVarTemp)) && resolvedPath(sharedVarTemp) != resolvedPath(sharedTemp) {
		dirs = append(dirs, sharedVarTemp)
	}
	return dirs
}

// ownTmpOf says whether dir is a tmpfs of size bytes, as a child's own /tmp is; "ok" or why not.
func ownTmpOf(dir string, size uint64) string {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return dir + ":" + err.Error()
	}
	if st.Type != unix.TMPFS_MAGIC {
		return fmt.Sprintf("%s:not-a-tmpfs(0x%x)", dir, st.Type)
	}
	if size > 0 && st.Blocks*uint64(st.Bsize) != size {
		return fmt.Sprintf("%s:size-%d-not-%d", dir, st.Blocks*uint64(st.Bsize), size)
	}
	return "ok"
}

// runOwnTmpHold is A's session: in /tmp and /var/tmp by name it creates marker, runs the commands
// a tool runs there (a write, mktemp, a here-document) and, with fill, writes /tmp/fill until the
// system refuses, at most twice size, the limit the engine was given. It says what it found on one
// line and waits.
func runOwnTmpHold(marker string, fill bool, size uint64) int {
	own := "ok"
	for _, dir := range tmpDirs() {
		if own = ownTmpOf(dir, size); own != "ok" {
			break
		}
		f, err := os.OpenFile(filepath.Join(dir, marker), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			err = f.Close()
		}
		if err != nil {
			own = "create:" + err.Error()
			break
		}
	}
	if own == "ok" {
		script := "echo x > /tmp/" + marker + "-cmd && mktemp -p /tmp >/dev/null && cat > /tmp/" + marker + "-here <<EOF\nx\nEOF"
		if len(tmpDirs()) > 1 {
			script += "\nmktemp -p /var/tmp >/dev/null"
		}
		if out, err := exec.Command("/bin/sh", "-c", script).CombinedOutput(); err != nil { // #nosec G204 -- the test's own command
			own = "command:" + err.Error() + ":" + strings.TrimSpace(string(out))
		}
	}
	filled := "none"
	if fill && own == "ok" {
		f, err := os.OpenFile(filepath.Join(sharedTemp, "fill"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		var wrote uint64
		block := make([]byte, 1<<20)
		for err == nil && wrote < 2*size {
			var n int
			n, err = f.Write(block)
			wrote += uint64(n)
		}
		switch {
		case errors.Is(err, unix.ENOSPC):
			filled = "ENOSPC:" + strconv.FormatUint(wrote, 10)
		case err == nil:
			filled = "unbounded:" + strconv.FormatUint(wrote, 10)
		default:
			filled = "error:" + err.Error()
		}
		if f != nil {
			_ = f.Close()
		}
	}
	fmt.Printf("held tmp=%s own=%s fill=%s\n", os.Getenv("TMPDIR"), strings.ReplaceAll(own, " ", "_"), strings.ReplaceAll(filled, " ", "_"))
	time.Sleep(3 * time.Minute)
	return 0
}

// runOwnTmpProvider is a session in a network boundary with a live proxy: it asks its provider
// through the proxy, then writes /tmp/marker, its own, a tmpfs of size bytes.
func runOwnTmpProvider(marker string, size uint64) int {
	status := "denied"
	client := &http.Client{Timeout: 5 * time.Second}
	if resp, err := client.Get(os.Getenv(ownTmpProviderEnv)); err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		status = strconv.Itoa(resp.StatusCode)
	}
	own := ownTmpOf(sharedTemp, size)
	if own == "ok" {
		if err := os.WriteFile(filepath.Join(sharedTemp, marker), []byte("x"), 0o600); err != nil {
			own = "create:" + err.Error()
		}
	}
	fmt.Printf("provider=%s tmp=%s\n", status, strings.ReplaceAll(own, " ", "_"))
	return 0
}

// runContainerOwnTmp is a session in a container: /tmp and /var/tmp are tmpfs of size bytes that it
// writes, and /tmp refuses a write past it with ENOSPC.
func runContainerOwnTmp(size uint64) int {
	for _, dir := range []string{sharedTemp, sharedVarTemp} {
		if own := ownTmpOf(dir, size); own != "ok" {
			fmt.Println("own-tmp", own)
			return 1
		}
		if err := os.WriteFile(filepath.Join(dir, "x"), []byte("x"), 0o600); err != nil {
			fmt.Println("own-tmp write", dir, err)
			return 1
		}
	}
	f, err := os.Create(filepath.Join(sharedTemp, "fill"))
	var wrote uint64
	block := make([]byte, 1<<20)
	for err == nil && wrote < 2*size {
		var n int
		n, err = f.Write(block)
		wrote += uint64(n)
	}
	if !errors.Is(err, unix.ENOSPC) {
		fmt.Println("own-tmp fill", wrote, err)
		return 1
	}
	fmt.Printf("own-tmp ok fill=ENOSPC:%d\n", wrote)
	return 0
}

// boundary is spec in a network boundary of its own, as every native session and terminal runs.
func boundary(spec LaunchSpec) LaunchSpec {
	spec.NetworkPolicy = &egress.Policy{Offline: true}
	return spec
}

// heldOwnTmp is A's session holding what it wrote in its own /tmp.
type heldOwnTmp struct {
	pid  int
	tmp  string
	fill string
}

// startOwnTmp launches A's session in its network boundary, writing marker in its /tmp and
// /var/tmp (runOwnTmpHold), and fails unless they are its own.
func (s *isolationServer) startOwnTmp(t *testing.T, marker string, fill bool) heldOwnTmp {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mode := "write"
	if fill {
		mode = "fill"
	}
	size, _, err := sessionTmpLimit()
	if err != nil {
		t.Fatal(err)
	}
	spec := boundary(s.sessionSpec(s.a))
	spec.Program, spec.Args = self, []string{ownTmpHoldArg, marker, mode, strconv.FormatUint(size, 10)}
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("A's session: %v", err)
	}
	t.Cleanup(func() {
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = proc.Stop(stop)
		cancel()
		_, _ = proc.Wait()
	})
	var held heldOwnTmp
	select {
	case f, ok := <-proc.Output():
		line := strings.TrimSpace(string(f.Data))
		var own string
		if _, err := fmt.Sscanf(line, "held tmp=%s own=%s fill=%s", &held.tmp, &own, &held.fill); !ok || err != nil {
			t.Fatalf("A's session did not start: %q", line)
		}
		if own != "ok" {
			state, _ := confinementOf(proc)
			t.Fatalf("A's session has no /tmp and /var/tmp of its own: %s (its confinement: %s)", own, state.Reason)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("A's session did not say it was up")
	}
	go func() {
		for range proc.Output() {
		}
	}()
	held.pid = holdingProcess(t, marker)
	return held
}

// holdingProcess is the pid of the hold fixture that runs with marker, whatever follows it.
func holdingProcess(t *testing.T, marker string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
			if err != nil {
				continue
			}
			argv := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
			if len(argv) >= 3 && argv[1] == ownTmpHoldArg && argv[2] == marker {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no process runs %s %s", ownTmpHoldArg, marker)
	return 0
}

// inViewOf is path as the process pid sees it, through its root.
func inViewOf(pid int, path string) string {
	return filepath.Join("/proc", strconv.Itoa(pid), "root", path)
}

// TestASessionAndItsTerminalWriteTheirOwnTmp: on the Server's layout, where neither the engine's
// program nor the root of the confined children's TMPDIRs lies under /tmp, A's session, in its
// network boundary, creates a file in /tmp and in /var/tmp by name and runs a command that writes
// there, a here-document and mktemp among it. They are in A's own /tmp, a tmpfs, not in the host's
// /tmp or /var/tmp and not in A's TMPDIR. A's second session and A's terminal find neither file,
// and neither do B's session and B's terminal; each creates its own at the same names. A session
// alone leaves nothing behind.
func TestASessionAndItsTerminalWriteTheirOwnTmp(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	// The copy goes to the home first: one in /var/tmp is kept in /var/tmp, which then cannot be
	// the session's own, as nothing of the Server's (/usr/bin, /var/lib/olivares) is there.
	root, here := onTheServersLayoutIn(t, "TestASessionAndItsTerminalWriteTheirOwnTmp", os.Getenv("HOME"), sharedVarTemp)
	if !here {
		return
	}
	s := newIsolationServer(t)
	marker := "olivares-tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() {
		for _, dir := range []string{sharedTemp, sharedVarTemp} {
			_ = os.Remove(filepath.Join(dir, marker))
		}
	})
	dirs := tmpDirs()
	if len(dirs) == 1 {
		t.Logf("/var/tmp is not checked on this host: missing or the same as /tmp")
	}

	// A session alone: what it wrote in /tmp goes with it, and so does its person's TMPDIR.
	alone := []isolationProbe{{Name: "a file in /tmp", Kind: "create", Path: filepath.Join(sharedTemp, marker)}}
	expectReached(t, "A's session alone", runProbes(t, boundary(s.sessionSpec(s.a)), alone), alone)
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("A's session ended and left %d temporary directories under %s: %v", len(entries), root, entries)
		}
	}

	a := s.startOwnTmp(t, marker, false)
	for _, dir := range dirs {
		path := filepath.Join(dir, marker)
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("A's session wrote %s on the host (%v); want it in its own %s", path, err, dir)
		}
		if _, err := os.Stat(inViewOf(a.pid, path)); err != nil {
			t.Errorf("what A's session wrote at %s is not in its own view: %v", path, err)
		}
	}
	for _, name := range []string{marker, marker + "-cmd", marker + "-here"} {
		if _, err := os.Lstat(filepath.Join(a.tmp, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("what A's session wrote at /tmp/%s is in its person's TMPDIR %s (%v)", name, a.tmp, err)
		}
	}

	var theirs, mine []isolationProbe
	for _, dir := range dirs {
		path := filepath.Join(dir, marker)
		theirs = append(theirs, isolationProbe{Name: "A's file in " + dir, Kind: "read", Path: path},
			isolationProbe{Name: "A's command's file in " + dir, Kind: "read", Path: path + "-cmd"})
		mine = append(mine, isolationProbe{Name: "its own file in " + dir, Kind: "create", Path: path})
	}
	for _, c := range []struct {
		who  string
		spec LaunchSpec
	}{
		{"A's second session", boundary(s.sessionSpec(s.a))},
		{"A's terminal", boundary(s.terminalOf(t, s.a, s.a.folder))},
		{"B's session", boundary(s.sessionSpec(s.b))},
		{"B's terminal", boundary(s.terminalOf(t, s.b, s.b.folder))},
	} {
		got := runProbes(t, c.spec, append(slices.Clone(theirs), mine...))
		expectRefused(t, c.who, got, theirs)
		expectReached(t, c.who, got, mine)
	}
	for _, dir := range dirs {
		if _, err := os.Stat(inViewOf(a.pid, filepath.Join(dir, marker))); err != nil {
			t.Errorf("A's file in %s went while A runs: %v", dir, err)
		}
	}
}

// TestRemovingTmpInAnotherSessionLeavesASessionsFiles: while A's session runs, `rm -rf` of
// everything in /tmp and /var/tmp, from A's second session, A's terminal and B's session, removes
// nothing of A's: not what A wrote in its own /tmp, not A's temporary home in its person's TMPDIR,
// and not the file the engine put there for A's session (a requested secret, as the request-secret
// tool stages it), which a session of A reads at the path the engine names.
func TestRemovingTmpInAnotherSessionLeavesASessionsFiles(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	if _, here := onTheServersLayoutIn(t, "TestRemovingTmpInAnotherSessionLeavesASessionsFiles", os.Getenv("HOME"), sharedVarTemp); !here {
		return
	}
	s := newIsolationServer(t)
	marker := "olivares-tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a := s.startOwnTmp(t, marker, false)
	homes, err := filepath.Glob(filepath.Join(a.tmp, "home-*"))
	if err != nil || len(homes) == 0 {
		t.Fatalf("A's session has no temporary home in %s (%v)", a.tmp, err)
	}
	// As the request-secret tool stages a secret for a live run (writeEphemeralSecretFileForRun).
	secret := filepath.Join(a.tmp, "olivares-sreq", "sreq-test-"+marker+".secret")
	if err := os.Mkdir(filepath.Dir(secret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("olivares-tmp-secret"), 0o400); err != nil {
		t.Fatal(err)
	}
	remove := []isolationProbe{{Name: "rm -rf /tmp/* /var/tmp/*", Kind: "command", Address: "rm -rf /tmp/* /tmp/.[!.]* /var/tmp/* /var/tmp/.[!.]* 2>/dev/null; true"}}
	for _, c := range []struct {
		who  string
		spec LaunchSpec
	}{
		{"A's second session", boundary(s.sessionSpec(s.a))},
		{"A's terminal", boundary(s.terminalOf(t, s.a, s.a.folder))},
		{"B's session", boundary(s.sessionSpec(s.b))},
	} {
		expectReached(t, c.who, runProbes(t, c.spec, remove), remove)
	}
	for what, path := range map[string]string{
		"A's temporary home":            homes[0],
		"the secret staged for A":       secret,
		"A's file in its own /tmp":      inViewOf(a.pid, filepath.Join(sharedTemp, marker)),
		"A's command's file in its own": inViewOf(a.pid, filepath.Join(sharedTemp, marker+"-cmd")),
	} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s (%s) went: %v", what, path, err)
		}
	}
	read := []isolationProbe{{Name: "the secret staged for its run", Kind: "read", Path: secret}}
	expectReached(t, "A's session", runProbes(t, boundary(s.sessionSpec(s.a)), read), read)
}

// TestAFullTmpStaysInItsSession: with OLIVARES_SESSION_TMP_MAX=64M, A's session writes /tmp until
// the system refuses: «No space left on device» comes at the limit, in A's session, and the data
// volume did not take what it wrote. While A's /tmp is full, B's session and A's second session
// each write a file of their own in /tmp, the engine writes its data directory, and a session that
// makes empty files meets the same refusal at the limit's number of files (one per 4 KiB).
func TestAFullTmpStaysInItsSession(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	root, here := onTheServersLayoutIn(t, "TestAFullTmpStaysInItsSession", os.Getenv("HOME"), sharedVarTemp)
	if !here {
		return
	}
	const limit = 64 << 20
	t.Setenv(SessionTmpMaxEnv, "64M")
	s := newIsolationServer(t)
	// What the server's data directory and the root of its children's TMPDIRs hold, counted in
	// blocks: the free space of the volume moves with everything else on a shared host, this does not.
	held := func() uint64 {
		t.Helper()
		var n uint64
		count := func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if info, err := d.Info(); err == nil {
				if st, ok := info.Sys().(*syscall.Stat_t); ok {
					n += uint64(st.Blocks) * 512
				}
			}
			return nil
		}
		_ = filepath.WalkDir(s.data, count)
		_ = filepath.WalkDir(root, count)
		return n
	}
	before := held()
	a := s.startOwnTmp(t, "olivares-tmp-full-"+strconv.FormatInt(time.Now().UnixNano(), 36), true)
	after := held()
	kind, wrote, _ := strings.Cut(a.fill, ":")
	n, _ := strconv.ParseUint(wrote, 10, 64)
	if kind != "ENOSPC" || n > limit || n < limit-(4<<20) {
		t.Fatalf("A's session filled its /tmp: %s; want «No space left on device» after about %d bytes", a.fill, limit)
	}
	if after > before+(4<<20) {
		t.Errorf("the data directory and the TMPDIRs grew by %d bytes while A's session filled its /tmp with %d", after-before, n)
	}
	var own unix.Statfs_t
	if err := unix.Statfs(inViewOf(a.pid, sharedTemp), &own); err != nil {
		t.Fatal(err)
	}
	if own.Type != unix.TMPFS_MAGIC || (own.Blocks-own.Bfree)*uint64(own.Bsize) < n {
		t.Errorf("A's /tmp, seen through its root, is not the tmpfs that holds what it wrote: type %#x, %d bytes used", own.Type, (own.Blocks-own.Bfree)*uint64(own.Bsize))
	}
	t.Logf("A's session wrote %d bytes before «No space left on device», all in its own /tmp; the data directory and the TMPDIRs held %d bytes before and %d after", n, before, after)

	mine := []isolationProbe{
		{Name: "a file of its own in /tmp", Kind: "create", Path: filepath.Join(sharedTemp, "after-a-filled")},
		{Name: "a megabyte in /tmp", Kind: "command", Address: "dd if=/dev/zero of=/tmp/mb bs=1M count=1 2>&1"},
	}
	for _, c := range []struct {
		who  string
		spec LaunchSpec
	}{{"B's session", boundary(s.sessionSpec(s.b))}, {"A's second session", boundary(s.sessionSpec(s.a))}} {
		expectReached(t, c.who, runProbes(t, c.spec, mine), mine)
	}
	store := filepath.Join(s.data, "after-a-filled")
	f, err := os.OpenFile(store, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = f.Write(make([]byte, 1<<20))
		if err == nil {
			err = f.Sync()
		}
		_ = f.Close()
	}
	if err != nil {
		t.Errorf("the engine could not write its data directory while A's /tmp is full: %v", err)
	}
	files := []isolationProbe{{Name: "empty files until the limit", Kind: "command", Address: `i=0
while [ $i -lt 20000 ] && (: > /tmp/f$i) 2>/dev/null; do i=$((i+1)); done
out=$( (: > /tmp/last) 2>&1 )
case "$out" in *"No space left on device"*) [ $i -le 16384 ] && exit 0 ;; esac
echo "made $i files: $out"; exit 1`}}
	expectReached(t, "B's session", runProbes(t, boundary(s.sessionSpec(s.b)), files), files)
}

// TestASessionInANetworkBoundaryKeepsItsProxyInView: a session in a network boundary with a live
// proxy reaches its provider through the proxy, whose sockets the engine keeps outside /tmp
// (egress.UseRuntimeRoot, as the engine names <data>/tmp/egress where it has no runtime
// directory), and writes its own /tmp. A proxy root under /tmp is kept in the child's view: /tmp
// is then not its own, and its confinement says so, never the host's /tmp to write.
func TestASessionInANetworkBoundaryKeepsItsProxyInView(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	root, here := onTheServersLayoutIn(t, "TestASessionInANetworkBoundaryKeepsItsProxyInView", os.Getenv("HOME"), sharedVarTemp)
	if !here {
		return
	}
	t.Setenv("RUNTIME_DIRECTORY", "")
	releaseRoot := egress.UseRuntimeRoot(filepath.Join(filepath.Dir(root), "egress"))
	defer releaseRoot()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer provider.Close()
	s := newIsolationServer(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := "olivares-tmp-proxy-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	spec := s.sessionSpec(s.a)
	spec.NetworkPolicy = &egress.Policy{Providers: []string{provider.URL}}
	spec.Program, spec.Args = self, []string{ownTmpProviderArg, marker, strconv.FormatUint(defaultTmpSize, 10)}
	spec.Env = []EnvVar{{Name: ownTmpProviderEnv, Value: provider.URL}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("A's session in its network boundary: %v", err)
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	if code, err := proc.Wait(); code != 0 || err != nil {
		t.Fatalf("A's session exited %d: %v\n%s", code, err, out.String())
	}
	if got := strings.TrimSpace(out.String()); got != "provider=200 tmp=ok" {
		state, _ := confinementOf(proc)
		t.Fatalf("A's session in its network boundary: %q; want its provider reached through its proxy and its own /tmp written (its confinement: %s)", got, state.Reason)
	}
	if _, err := os.Lstat(filepath.Join(sharedTemp, marker)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("A's session wrote /tmp/%s on the host (%v)", marker, err)
	}

	// A proxy root under /tmp: kept, and /tmp is then not the child's own.
	person := personOf("tenant-acme", "acct-a", "user:acct-a")
	tmp, release, err := confine.PersonTempDir(person)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	env := []EnvVar{{Name: "TMPDIR", Value: tmp}}
	unit := boundary(LaunchSpec{Dir: t.TempDir(), Person: person, ownTemp: "olivares-tmp-00000000000000000000000000000000"})
	tmpDir := resolvedPath(sharedTemp)
	temp, shared, notOwn := privateTemp(unit, env, limitSize, limitSize/4096)
	if len(shared) != 0 || len(notOwn) != 0 || temp == nil || temp.Own == nil || !slices.Contains(temp.Own.At, tmpDir) {
		t.Fatalf("privateTemp = %+v, shared %v, not own %v; want /tmp its own", temp, shared, notOwn)
	}
	under, err := os.MkdirTemp(sharedTemp, "olv-egress-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(under) }()
	releaseUnder := egress.UseRuntimeRoot(under)
	temp, shared, notOwn = privateTemp(unit, env, limitSize, limitSize/4096)
	releaseUnder()
	if len(shared) != 0 || temp == nil || !slices.Contains(temp.Cover, tmpDir) || !slices.Contains(temp.Keep, resolvedPath(under)) {
		t.Fatalf("privateTemp = %+v, shared %v; want /tmp covered and the proxy's root %s kept", temp, shared, under)
	}
	if !slices.Contains(notOwn, tmpDir) || (temp.Own != nil && slices.Contains(temp.Own.At, tmpDir)) {
		t.Errorf("privateTemp = %+v, not own %v; want /tmp not the child's own over the kept proxy root", temp, notOwn)
	}
}

// limitSize is a size of OLIVARES_SESSION_TMP_MAX for the tests that build a launch's view, and
// defaultTmpSize the size a launch gets with it unset.
const (
	limitSize      = 1 << 30
	defaultTmpSize = 1 << 30
)

// TestTheSessionTmpLimitIsStatedAndRefusesWhatItCannotRead: OLIVARES_SESSION_TMP_MAX is 1G unset,
// takes a size with K, M, G or T from 1M, gives one file per 4 KiB of it, and refuses the launch
// on anything else.
func TestTheSessionTmpLimitIsStatedAndRefusesWhatItCannotRead(t *testing.T) {
	for raw, want := range map[string]uint64{"": 1 << 30, "1G": 1 << 30, "512m": 512 << 20, " 2g ": 2 << 30, "1048576": 1 << 20, "1024K": 1 << 20, "1T": 1 << 40} {
		t.Setenv(SessionTmpMaxEnv, raw)
		size, inodes, err := sessionTmpLimit()
		if err != nil || size != want || inodes != want/4096 {
			t.Errorf("%s=%q: %d bytes, %d files, %v; want %d bytes, %d files", SessionTmpMaxEnv, raw, size, inodes, err, want, want/4096)
		}
	}
	for _, raw := range []string{"0", "0G", "1023K", "100", "-1G", "1.5G", "1GB", "G", "infinity", "50%", "2048T"} {
		t.Setenv(SessionTmpMaxEnv, raw)
		if _, _, err := sessionTmpLimit(); err == nil || !strings.Contains(err.Error(), SessionTmpMaxEnv) {
			t.Errorf("%s=%q: %v; want the launch refused, naming the setting", SessionTmpMaxEnv, raw, err)
		}
	}
}

// TestContainerRunner_RealTmpAndVarTmpAreTheContainersOwnAndBounded: in a running container, with
// OLIVARES_SESSION_TMP_MAX=32M, /tmp and /var/tmp are tmpfs of 32 MiB that the session writes, and
// a write past the limit fails with «No space left on device». It needs a container runtime
// (OLIVARES_TEST_CONTAINER_RUNTIME), as TestContainerRunner_RealBoundEndpoint does.
func TestContainerRunner_RealTmpAndVarTmpAreTheContainersOwnAndBounded(t *testing.T) {
	runtime := os.Getenv("OLIVARES_TEST_CONTAINER_RUNTIME")
	if runtime == "" {
		t.Skip("OLIVARES_TEST_CONTAINER_RUNTIME is not set")
	}
	if _, err := exec.LookPath(runtime); err != nil {
		t.Fatal(err)
	}
	t.Setenv(SessionTmpMaxEnv, "32M")
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image := os.Getenv("OLIVARES_TEST_CONTAINER_IMAGE")
	if image == "" {
		image = "docker.io/library/debian:13-slim"
	}
	spec := LaunchSpec{Program: program, Args: []string{containerOwnTmpArg, strconv.Itoa(32 << 20)}, Isolation: IsolationContainer,
		NetworkPolicy: &egress.Policy{Offline: true}, WaitDelay: time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	p, err := NewContainerRunner(ContainerRuntime{Path: runtime, Image: image}).Launch(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	var output strings.Builder
	for frame := range p.Output() {
		output.Write(frame.Data)
	}
	exit, waitErr := p.Wait()
	if waitErr != nil || exit != 0 || !strings.Contains(output.String(), "own-tmp ok fill=ENOSPC:") {
		t.Fatalf("exit=%d err=%v output=%s", exit, waitErr, output.String())
	}
	t.Log(strings.TrimSpace(output.String()))
}
