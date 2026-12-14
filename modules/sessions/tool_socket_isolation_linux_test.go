// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A person's tools make unix sockets of their own: a tmux server, an ssh agent, a language
// server. Every session and terminal runs as the engine's one user, and Landlock does not govern
// connect(2) to a socket at a path, so the only thing between B's process and a socket A's tool
// made is whether B's process can name it: a pathname socket in A's TMPDIR, which the kernel lists
// in /proc/net/unix for every process of the network namespace, or an abstract one, which has no
// file at all. Landlock governs bind(2) of a pathname socket (MAKE_SOCK), so A's tools can only
// make one where A may write: its TMPDIR, its folder and its HOME (dev).

const (
	isolationHoldSocketsArg = "fixture-isolation-hold-sockets"
	isolationSocketMarker   = "olivares-isolation-a-socket"
)

func init() {
	if len(os.Args) > 2 && os.Args[1] == isolationHoldSocketsArg {
		tmuxDir := ""
		if len(os.Args) > 3 {
			tmuxDir = os.Args[3]
		}
		os.Exit(runIsolationHoldSockets(os.Args[2], tmuxDir))
	}
}

// runIsolationHoldSockets is A's session: it makes the sockets a tmux server and an ssh agent
// make, where they make them in a session (tmux in TMUX_TMPDIR, which the engine names as a
// confined child's TMPDIR, or in tmuxDir, /tmp where tmux puts it when TMUX_TMPDIR is unset; ssh-agent
// in $TMPDIR/ssh-XXXXXXXXXX), and an abstract socket, answers a marker on each, checks that it
// reaches each of its own, says where they are, and waits.
func runIsolationHoldSockets(marker, tmuxDir string) int {
	tmp := os.Getenv("TMPDIR")
	if tmuxDir == "" {
		tmuxDir = tmp
	} else if dir := os.Getenv("TMUX_TMPDIR"); dir != "" {
		tmuxDir = dir // tmux's own rule: TMUX_TMPDIR, else /tmp
	}
	tmux := filepath.Join(tmuxDir, "tmux-"+strconv.Itoa(os.Getuid()))
	agentDir, err := os.MkdirTemp(tmp, "ssh-")
	if err == nil {
		err = os.Mkdir(tmux, 0o700)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "socket directories:", err)
		return 2
	}
	sockets := map[string]string{
		"tmux":     filepath.Join(tmux, "default"),
		"agent":    filepath.Join(agentDir, "agent."+strconv.Itoa(os.Getppid())),
		"abstract": "@olivares-isolation-" + marker,
	}
	for _, name := range []string{"tmux", "agent", "abstract"} {
		l, err := net.Listen("unix", sockets[name])
		if err != nil {
			fmt.Fprintf(os.Stderr, "listen %s at %s: %v\n", name, sockets[name], err)
			return 2
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_, _ = io.WriteString(c, isolationSocketMarker+"\n")
				_ = c.Close()
			}
		}()
	}
	own := "ok"
	for _, name := range []string{"tmux", "agent", "abstract"} {
		c, err := net.DialTimeout("unix", sockets[name], 2*time.Second)
		if err != nil {
			own = name + ":" + err.Error()
			break
		}
		_ = c.Close()
	}
	fmt.Printf("held tmux=%s agent=%s abstract=%s own=%s\n", sockets["tmux"], sockets["agent"], sockets["abstract"], strings.ReplaceAll(own, " ", "_"))
	time.Sleep(3 * time.Minute)
	return 0
}

// heldSockets is a child holding its tools' sockets: where they are, the temporary directory
// they are in, and how to stop it.
type heldSockets struct {
	tmux, agent, abstract, tmp string
	stop                       func()
}

// startSockets launches spec as who's child that makes its tools' sockets (runIsolationHoldSockets),
// and reads where they are. The child reaches each of its own.
func (s *isolationServer) startSockets(t *testing.T, who string, spec LaunchSpec) heldSockets {
	t.Helper()
	return s.startSocketsAt(t, who, spec, "")
}

// startSocketsAt is startSockets with the tmux server's socket in tmuxDir, its TMPDIR when "".
func (s *isolationServer) startSocketsAt(t *testing.T, who string, spec LaunchSpec, tmuxDir string) heldSockets {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := strconv.FormatInt(time.Now().UnixNano(), 36)
	spec.Program, spec.Args = self, []string{isolationHoldSocketsArg, marker, tmuxDir}
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("%s: %v", who, err)
	}
	var once sync.Once
	h := heldSockets{stop: func() {
		once.Do(func() {
			stop, done := context.WithTimeout(context.Background(), 10*time.Second)
			defer done()
			_ = proc.Stop(stop)
			cancel()
			_, _ = proc.Wait()
		})
	}}
	t.Cleanup(h.stop)
	if state, ok := confinementOf(proc); !ok || state.Mode != confine.ModeLandlock {
		t.Fatalf("%s: confinement = %+v, %v", who, state, ok)
	}
	select {
	case f, ok := <-proc.Output():
		line := strings.TrimSpace(string(f.Data))
		var own string
		if _, err := fmt.Sscanf(line, "held tmux=%s agent=%s abstract=%s own=%s", &h.tmux, &h.agent, &h.abstract, &own); !ok || err != nil {
			t.Fatalf("%s did not start: %q", who, line)
		}
		if own != "ok" {
			t.Fatalf("%s does not reach its own sockets: %s", who, own)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("%s did not say it was up", who)
	}
	go func() {
		for range proc.Output() {
		}
	}()
	h.tmp = filepath.Dir(filepath.Dir(h.agent)) // $TMPDIR/ssh-XXXXXXXXXX/agent.<n>
	return h
}

// probes are another child's connections to A's tools' sockets.
func (a heldSockets) probes() []isolationProbe {
	return []isolationProbe{
		{Name: "A's tmux server", Kind: "connect", Path: a.tmux},
		{Name: "A's ssh agent", Kind: "connect", Path: a.agent},
		{Name: "A's abstract socket", Kind: "connect", Path: a.abstract},
	}
}

// useShortTemp points TMPDIR, where the engine makes each confined child's own, at a short
// directory: a unix socket's path holds at most 107 bytes, and A's ssh agent's is
// $TMPDIR/s-<n>/ssh-XXXXXXXXXX/agent.<n>.
func useShortTemp(t *testing.T) {
	t.Helper()
	base := os.TempDir()
	if len(base) > 20 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "u")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
}

// TestSessionCannotReachAnotherPersonsToolSockets (dev): A's session makes the sockets of a
// tmux server and an ssh agent in its TMPDIR, and an abstract socket. B's session and B's terminal
// on the host's network, and B's session in a network boundary of its own, connect to each: every
// connection is refused by the system, while A's own session reaches each of its own and an
// unconfined child of the engine reaches all three (the probe works). An abstract socket is kept
// from B by Landlock's scope, from ABI 6; on an older kernel B's confinement says it is not.
func TestSessionCannotReachAnotherPersonsToolSockets(t *testing.T) {
	requireIsolationHost(t)
	useShortTemp(t)
	requireProcessView(t)
	abi := confine.Probe().ABI
	t.Logf("this host's Landlock ABI is %d: an abstract socket is kept from another session from ABI 6", abi)
	s := newIsolationServer(t)
	a := s.startSockets(t, "A's session", s.sessionSpec(s.a))
	probes := a.probes()
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)

	paths, abstract := probes[:2], probes[2:]
	own := []isolationProbe{{Name: "B's own folder (list)", Kind: "list", Path: s.b.folder}}
	for _, b := range []struct {
		who  string
		spec LaunchSpec
	}{{"B's session", s.sessionSpec(s.b)}, {"B's terminal", s.terminalOf(t, s.b, s.b.folder)}} {
		got, state := runProbesConfined(t, b.spec, append(append([]isolationProbe{}, probes...), own...))
		expectReached(t, b.who, got, own)
		expectRefused(t, b.who, got, paths)
		if abi >= 6 {
			expectRefused(t, b.who, got, abstract)
		} else if !strings.Contains(state.Reason, "abstract unix socket") {
			t.Errorf("%s: Landlock ABI %d keeps no abstract socket from it (%s = %s), and its confinement does not say so: %q", b.who, abi, abstract[0].Name, got[abstract[0].Name], state.Reason)
		}
	}

	// A session in a network boundary of its own makes no unix socket at all.
	bBoundary := s.sessionSpec(s.b)
	bBoundary.NetworkPolicy = &egress.Policy{Offline: true}
	got := runProbes(t, bBoundary, append(append([]isolationProbe{}, probes...), own...))
	expectReached(t, "B's session in its network boundary", got, own)
	expectRefused(t, "B's session in its network boundary", got, probes)
}

// TestAPersonsSessionsAndTerminalsShareTheirTemporaryDirectory (dev, owner's decision: one
// temporary directory per person): on a server of two or more people A's first terminal makes the
// sockets of a tmux server and an ssh agent in its TMPDIR. A's second terminal and A's session reach
// both, B's session reaches neither, and B's own sockets are in a directory of B's, which A's
// terminal does not reach. An abstract socket is Landlock's to scope, by Landlock domain, which is
// one child's: from ABI 6 A's other children are refused it too. A's directory is removed when A's
// last child has ended.
func TestAPersonsSessionsAndTerminalsShareTheirTemporaryDirectory(t *testing.T) {
	requireIsolationHost(t)
	useShortTemp(t)
	requireProcessView(t)
	abi := confine.Probe().ABI
	t.Logf("this host's Landlock ABI is %d", abi)
	s := newIsolationServer(t)
	a := s.startSockets(t, "A's first terminal", s.terminalOf(t, s.a, s.a.folder))
	paths, abstract := a.probes()[:2], a.probes()[2:]
	for _, c := range []struct {
		who  string
		spec LaunchSpec
	}{{"A's second terminal", s.terminalOf(t, s.a, s.a.folder)}, {"A's session", s.sessionSpec(s.a)}} {
		got := runProbes(t, c.spec, a.probes())
		expectReached(t, c.who, got, paths)
		if abi >= 6 {
			expectRefused(t, c.who, got, abstract)
		} else {
			expectReached(t, c.who, got, abstract)
		}
	}
	expectRefused(t, "B's session", runProbes(t, s.sessionSpec(s.b), paths), paths)

	b := s.startSockets(t, "B's session", s.sessionSpec(s.b))
	if b.tmp == a.tmp {
		t.Fatalf("B's temporary directory is A's: %s", a.tmp)
	}
	bPaths := b.probes()[:2]
	expectRefused(t, "A's terminal", runProbes(t, s.terminalOf(t, s.a, s.a.folder), bPaths), bPaths)

	a.stop()
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := os.Stat(a.tmp)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("A's temporary directory %s is still there after A's last child ended (%v)", a.tmp, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := os.Stat(b.tmp); err != nil {
		t.Errorf("B's temporary directory %s went with A's last child: %v", b.tmp, err)
	}
}

// TestOnePersonServerKeepsEachChildsOwnTemporaryDirectory: on a server with a single person
// the person's second terminal reaches the sockets their first terminal made. Where the host
// gives a private view of processes, which a single person's children get too, that is the person's temporary directory, as on a server of two or more
// people; on a host that cannot give the view the children keep the host's view too.
func TestOnePersonServerKeepsEachChildsOwnTemporaryDirectory(t *testing.T) {
	requireIsolationHost(t)
	useShortTemp(t)
	t.Run("a host that gives the view", func(t *testing.T) {
		requireProcessView(t)
		s := newIsolationServer(t)
		serverOfPeople(t, nil, 1)
		a := s.startSockets(t, "A's first terminal", s.terminalOf(t, s.a, s.a.folder))
		paths := a.probes()[:2]
		expectReached(t, "A's second terminal", runProbes(t, s.terminalOf(t, s.a, s.a.folder), paths), paths)
	})
	t.Run("a host that cannot give the view", func(t *testing.T) {
		s := newIsolationServer(t)
		serverOfPeople(t, nil, 1)
		asAHostWithoutAProcessViewForOnePerson(t)
		a := s.startSockets(t, "A's first terminal", s.terminalOf(t, s.a, s.a.folder))
		paths := a.probes()[:2]
		expectReached(t, "A's second terminal", runProbes(t, s.terminalOf(t, s.a, s.a.folder), paths), paths)
	})
}

// serverLayoutEnv names, in a copy of this test binary that onTheServersLayout runs, the directory
// outside /tmp that holds it, its TMPDIR (t) and the root of the confined children's TMPDIRs (r).
const serverLayoutEnv = "OLIVARES_TEST_SERVER_LAYOUT"

// onTheServersLayout is for a test of the Server's layout, where neither the engine's program nor
// the root of the confined children's TMPDIRs (/var/lib/olivares/tool-tmp) lies under /tmp, so a
// child's private view covers each with a tmpfs of its own and shows its person's TMPDIR at /tmp.
// A test binary lives under /tmp, which keeps the host's /tmp in every child's view, so it runs the
// test named name again in a copy of itself in a directory outside /tmp, with its TMPDIR there
// too, checks that it passed there, and reports here false. In that copy it names the root and
// reports it, with here true, and the test goes on.
func onTheServersLayout(t *testing.T, name string) (root string, here bool) {
	t.Helper()
	return onTheServersLayoutIn(t, name, "/var/tmp", os.Getenv("HOME"))
}

// onTheServersLayoutIn is onTheServersLayout with the copy in the first of bases that holds a
// short enough directory outside /tmp (outsideTmp).
func onTheServersLayoutIn(t *testing.T, name string, bases ...string) (root string, here bool) {
	t.Helper()
	tmp := resolvedPath(sharedTemp)
	if dir := os.Getenv(serverLayoutEnv); dir != "" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{resolvedPath(self), resolvedPath(os.Getenv("TMPDIR")), resolvedPath(dir)} {
			if path == tmp || liesIn(path, tmp) {
				t.Fatalf("the Server's layout has %s under %s", path, tmp)
			}
		}
		root = filepath.Join(dir, "r")
		confine.UseChildTempRoot(root)
		t.Cleanup(func() { confine.UseChildTempRoot("") })
		return root, true
	}
	dir := outsideTmpIn(t, bases...)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	// The copy has a directory of its own, as the engine's program has on the Server (/usr/bin):
	// a child's launch hands it its program's directory whole (confine.ProgramReadDirs), which must
	// not hold the root of the children's TMPDIRs, or that root is kept from no child's view.
	copied := filepath.Join(dir, "bin", "sessions.test")
	if err := os.Mkdir(filepath.Dir(copied), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, binary, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "t"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(copied, "-test.run=^"+name+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), "TMPDIR="+filepath.Join(dir, "t"), serverLayoutEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s on the Server's layout (%s): %v\n%s", name, dir, err, out)
	}
	if !strings.Contains(string(out), "--- PASS: "+name) || strings.Contains(string(out), "--- SKIP") {
		t.Fatalf("%s did not run on the Server's layout (%s):\n%s", name, dir, out)
	}
	return "", false
}

// outsideTmp is a new directory outside /tmp, short enough that an ssh agent's socket below a
// person's TMPDIR in it fits a unix socket's 107 bytes: /var/tmp, where the system keeps one, or
// the home directory. It is removed when the test ends.
func outsideTmp(t *testing.T) string {
	t.Helper()
	return outsideTmpIn(t, "/var/tmp", os.Getenv("HOME"))
}

// outsideTmpIn is outsideTmp, trying bases in order.
func outsideTmpIn(t *testing.T, bases ...string) string {
	t.Helper()
	tmp := resolvedPath(sharedTemp)
	var tried []string
	for _, base := range bases {
		if base == "" {
			continue
		}
		base = resolvedPath(base)
		tried = append(tried, base)
		if base == tmp || liesIn(base, tmp) {
			continue
		}
		dir, err := os.MkdirTemp(base, "u")
		if err != nil {
			continue
		}
		if len(dir) > 28 {
			_ = os.Remove(dir)
			continue
		}
		t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+w", dir).Run(); _ = os.RemoveAll(dir) })
		return dir
	}
	t.Fatalf("no writable directory outside %s of at most 28 bytes for the Server's layout (tried %v)", tmp, tried)
	return ""
}

// TestPrivateTempOnTheServersLayout (dev): on the Server the root of the confined children's
// TMPDIRs lies outside /tmp. A session of a person on a server of two or more people covers /tmp,
// /var/tmp where the system has one, and that root with a tmpfs of its own, keeps its person's
// TMPDIR (its HOME inside it comes back with it), and gets /tmp and /var/tmp as its own, of the
// size the setting gives, under the name its launch drew.
func TestPrivateTempOnTheServersLayout(t *testing.T) {
	root, here := onTheServersLayout(t, "TestPrivateTempOnTheServersLayout")
	if !here {
		return
	}
	person := personOf("tenant-acme", "acct-a", "user:acct-a")
	tmp, release, err := confine.PersonTempDir(person)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	home := filepath.Join(tmp, "home-1")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	const source = "olivares-tmp-0123456789abcdef0123456789abcdef"
	spec := LaunchSpec{Dir: t.TempDir(), Person: person, ownTemp: source}
	temp, shared, notOwn := privateTemp(spec, []EnvVar{{Name: "TMPDIR", Value: tmp}, {Name: envUserHome, Value: home}}, 1<<30, 1<<18)
	if len(shared) != 0 {
		t.Errorf("shared = %v, want nothing: the launch hands the session neither directory whole", shared)
	}
	// /var/tmp, where the system has one, is covered too: the Server's layout of this test may lie
	// in it (outsideTmp), and then its root goes with it, what the launch hands the session there
	// comes back at its own path, and /var/tmp is not the session's own; else it is.
	own := []string{resolvedPath(sharedTemp)}
	want := confine.PrivateTemp{Cover: []string{resolvedPath(sharedTemp)}}
	var wantNotOwn []string
	varTmp := resolvedPath(sharedVarTemp)
	switch _, err := os.Stat(varTmp); {
	case err != nil, varTmp == resolvedPath(sharedTemp):
		want.Cover = append(want.Cover, resolvedPath(root))
		want.Keep = []string{resolvedPath(tmp)}
	case liesIn(resolvedPath(root), varTmp):
		want.Cover = append(want.Cover, varTmp)
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{resolvedPath(spec.Dir), resolvedPath(self), resolvedPath(tmp)} {
			if liesIn(path, varTmp) {
				want.Keep = append(want.Keep, path)
			}
		}
		wantNotOwn = []string{varTmp}
	default:
		want.Cover = append(want.Cover, varTmp, resolvedPath(root))
		want.Keep = []string{resolvedPath(tmp)}
		own = append(own, varTmp)
	}
	slices.Sort(want.Keep)
	want.Keep = slices.Compact(want.Keep)
	want.Own = &confine.OwnTemp{At: own, Source: source, Size: 1 << 30, Inodes: 1 << 18}
	// Where SELinux labels the person's TMPDIR, the own tmpfs takes that label at its root.
	if label, err := readFolderLabel(tmp); err == nil {
		want.Own.Label = strings.TrimRight(label, "\x00")
	}
	if temp == nil || !reflect.DeepEqual(*temp, want) || !slices.Equal(notOwn, wantNotOwn) {
		t.Fatalf("privateTemp = %+v (own %+v), not own %v; want %+v (own %+v), not own %v", temp, temp.Own, notOwn, want, want.Own, wantNotOwn)
	}
}

// TestAPersonsTmuxIsSharedOnTheServersLayout: on the Server's layout, where the root of
// the confined children's TMPDIRs is not under /tmp and each child's /tmp is its own, A's first
// terminal makes a tmux server's socket where tmux makes it, in TMUX_TMPDIR, which the engine names
// as the child's TMPDIR (tmux falls back to /tmp only without it), and an ssh agent's below its
// TMPDIR. A's second terminal and A's session reach both, at the same paths; B's session and B's
// terminal reach neither.
func TestAPersonsTmuxIsSharedOnTheServersLayout(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	root, here := onTheServersLayout(t, "TestAPersonsTmuxIsSharedOnTheServersLayout")
	if !here {
		return
	}
	s := newIsolationServer(t)
	a := s.startSocketsAt(t, "A's first terminal", s.terminalOf(t, s.a, s.a.folder), sharedTemp)
	if !liesIn(resolvedPath(a.tmp), resolvedPath(root)) {
		t.Fatalf("A's TMPDIR is %s, want it under the root of the children's TMPDIRs %s", a.tmp, root)
	}
	if !liesIn(a.tmux, a.tmp) {
		t.Fatalf("A's tmux server is at %s, want it in A's TMPDIR %s, where TMUX_TMPDIR puts it", a.tmux, a.tmp)
	}
	paths := a.probes()[:2]
	for _, c := range []struct {
		who  string
		spec LaunchSpec
	}{{"A's second terminal", s.terminalOf(t, s.a, s.a.folder)}, {"A's session", s.sessionSpec(s.a)}} {
		expectReached(t, c.who, runProbes(t, c.spec, paths), paths)
	}
	for _, c := range []struct {
		who  string
		spec LaunchSpec
	}{{"B's terminal", s.terminalOf(t, s.b, s.b.folder)}, {"B's session", s.sessionSpec(s.b)}} {
		expectRefused(t, c.who, runProbes(t, c.spec, paths), paths)
	}
}

// TestAWorkingDirectoryBelowTmpReachesNoSiblingSocket (dev, review of 3ab8ab2b): on the
// Server's layout, where a child's view covers /tmp, B's session works in a folder below /tmp and
// holds no folder handle (LaunchSpec.ConfinementFolder), so it starts in the working directory the
// launch gave it, before the cover. A socket a process of the engine's user made beside that
// folder, in /tmp, is refused to B's session by a literal relative ../ path from its working
// directory as by the absolute path: one level below /tmp (/tmp/<b>, ../<a>/agent.sock) and two
// (/tmp/<w>/b, ../a/agent.sock). An unconfined child of the engine in the same folder reaches
// each (the probes work).
func TestAWorkingDirectoryBelowTmpReachesNoSiblingSocket(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	if _, here := onTheServersLayout(t, "TestAWorkingDirectoryBelowTmpReachesNoSiblingSocket"); !here {
		return
	}
	s := newIsolationServer(t)
	listen := func(path string) {
		t.Helper()
		l, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()
	}
	newDir := func(dir, pattern string) string {
		t.Helper()
		made, err := os.MkdirTemp(dir, pattern)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(made) })
		return made
	}
	tmp := resolvedPath(sharedTemp)
	oneDeep, oneSibling := newDir(tmp, "b"), newDir(tmp, "a")
	twoUp := newDir(tmp, "w")
	twoDeep, twoSibling := filepath.Join(twoUp, "b"), filepath.Join(twoUp, "a")
	for _, dir := range []string{twoDeep, twoSibling} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		where, dir, sibling string
	}{
		{"one level below /tmp", oneDeep, oneSibling},
		{"two levels below /tmp", twoDeep, twoSibling},
	} {
		socket := filepath.Join(c.sibling, "agent.sock")
		listen(socket)
		probes := []isolationProbe{
			{Name: "the sibling socket by ../" + filepath.Base(c.sibling) + "/agent.sock", Kind: "connect", Path: "../" + filepath.Base(c.sibling) + "/agent.sock"},
			{Name: "the sibling socket by its absolute path", Kind: "connect", Path: socket},
		}
		expectReached(t, "an unconfined child of the engine "+c.where, runProbes(t, LaunchSpec{Dir: c.dir, WaitDelay: 2 * time.Second}, probes), probes)
		b := s.b
		b.folder = c.dir
		spec := s.sessionSpec(b)
		if spec.ConfinementFolder != nil {
			t.Fatalf("B's session %s holds a folder handle: the case is a launch without one", c.where)
		}
		own := []isolationProbe{{Name: "B's own folder (list)", Kind: "list", Path: "."}}
		got := runProbes(t, spec, append(append([]isolationProbe{}, probes...), own...))
		expectReached(t, "B's session "+c.where, got, own)
		expectRefused(t, "B's session "+c.where, got, probes)
	}
}

// sftpProbes starts B's SFTP child of B's folder, read-only, as the SSH session starts one
// (startSFTPChild), with a stand-in for sftp-server that runs the probes, and returns name ->
// outcome.
func (s *isolationServer) sftpProbes(t *testing.T, probes []isolationProbe) map[string]string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(probes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(string(payload)+self, '\'') {
		t.Fatalf("a probe or the test binary's path has a quote the stand-in cannot hold: %s %s", payload, self)
	}
	program := filepath.Join(t.TempDir(), "sftp-server")
	script := "#!/bin/sh\n" + isolationProbesEnv + "='" + string(payload) + "'\nexport " + isolationProbesEnv +
		"\nexec '" + self + "' " + isolationProbeArg + "\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	child, err := s.m.startSFTPChild(context.Background(), &resolvedWorkspace{rootReal: s.b.folder}, program, true)
	if err != nil {
		t.Fatalf("B's SFTP child: %v", err)
	}
	stop := time.AfterFunc(60*time.Second, child.cancel)
	defer stop.Stop()
	_ = child.stdin.Close()
	out, _ := io.ReadAll(child.stdout)
	_ = child.stdout.Close()
	err = child.cmd.Wait()
	child.cancel()
	child.release()
	if err != nil {
		t.Fatalf("B's SFTP child ended with %v:\n%s", err, out)
	}
	return parseProbeOutcomes(t, string(out), probes)
}

// TestSFTPChildOpensNoUnixSocket (dev): an SFTP child serves one folder over its two pipes
// and needs no unix socket, so it can open none: a socket a process of the engine's user made in
// the folder it serves, and a pair of its own, are refused to B's SFTP child by the system. The
// unconfined child of the engine reaches both (the probe works), and B's terminal in the same
// folder still reaches the socket: a terminal keeps unix sockets (tmux, ssh, git over ssh).
func TestSFTPChildOpensNoUnixSocket(t *testing.T) {
	requireIsolationHost(t)
	useShortTemp(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	path := filepath.Join(s.b.folder, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	folderSocket := isolationProbe{Name: "a socket in the folder", Kind: "connect", Path: path}
	probes := []isolationProbe{folderSocket, {Name: "a socket pair of its own", Kind: "socketpair"}}
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)
	expectRefused(t, "B's SFTP child", s.sftpProbes(t, probes), probes)

	bTerminal := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	bTerminal.WaitDelay = 2 * time.Second
	expectReached(t, "B's terminal", runProbes(t, bTerminal, []isolationProbe{folderSocket}), []isolationProbe{folderSocket})
}
