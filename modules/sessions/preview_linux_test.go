// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestPreviewListenerProcess is the child the port tests start: it listens on
// loopback, prints the port and waits for its stdin to close.
func TestPreviewListenerProcess(t *testing.T) {
	if os.Getenv("OLIVARES_PREVIEW_LISTENER") != "1" {
		t.Skip("helper process")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		os.Exit(2)
	}
	fmt.Println(l.Addr().(*net.TCPAddr).Port)
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(0)
}

// startPreviewListener starts the listener and returns the session root's pid:
// the listener itself, or a shell whose child it is (as a tool runs a dev server).
func startPreviewListener(t *testing.T, underShell bool) (pid, port int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestPreviewListenerProcess$")
	if underShell {
		cmd = exec.Command("/bin/sh", "-c", `"$0" -test.run='^TestPreviewListenerProcess$'; :`, os.Args[0])
	}
	cmd.Env = append(os.Environ(), "OLIVARES_PREVIEW_LISTENER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	port, err = strconv.Atoi(line[:len(line)-1])
	if err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid, port
}

func TestSessionListenPortsReadsTheProcessTree(t *testing.T) {
	shell, port := startPreviewListener(t, true)
	want := listenPort{Port: port, Address: "127.0.0.1:" + strconv.Itoa(port)}
	// The tool (the shell here) started the server: the server is the session's.
	ports, err := listenPorts("/proc", shell, nil)
	if err != nil || !slices.Contains(ports, want) {
		t.Fatalf("session ports = %v, %v; want %v among them", ports, err, want)
	}
	// A process running the engine's own binary (here: this test binary) is a
	// bridge or helper, never the session's app.
	if ports, err := sessionListenPorts(shell); err != nil || slices.Contains(ports, want) {
		t.Fatalf("engine-binary ports = %v, %v; want %d not among them", ports, err, port)
	}
	// The tool's own listener is its control surface, not an app.
	tool, port := startPreviewListener(t, false)
	if ports, err := listenPorts("/proc", tool, nil); err != nil || len(ports) != 0 {
		t.Fatalf("the tool's own port %d = %v, %v; want none", port, ports, err)
	}
}

// A dev server the agent starts in the background outlives the shell that
// started it and leaves the process tree. It stays in the session's process
// group, so its port is still the session's.
func TestSessionListenPortsKeepsTheSessionsBackgroundServer(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", `exec 3<&0; ( "$0" -test.run='^TestPreviewListenerProcess$' <&3 & ); exec cat >/dev/null`, os.Args[0])
	cmd.Env = append(os.Environ(), "OLIVARES_PREVIEW_LISTENER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // as procrunner starts a session
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(line[:len(line)-1])
	if err != nil {
		t.Fatal(err)
	}
	want := listenPort{Port: port, Address: "127.0.0.1:" + strconv.Itoa(port)}
	ports, err := listenPorts("/proc", cmd.Process.Pid, nil)
	if err != nil || !slices.Contains(ports, want) {
		t.Fatalf("session ports = %v, %v; want %v among them", ports, err, want)
	}
}

// In its own network namespace every listener is the session's, except the
// sockets the engine's bridge and helpers hold; on the engine's network only the
// session's own sockets count. A fake procfs pins both, whatever this host runs.
func TestListenPortsInTheSessionsNetwork(t *testing.T) {
	procfs := t.TempDir()
	file := func(name, body string) {
		t.Helper()
		path := filepath.Join(procfs, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		path := filepath.Join(procfs, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(path)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	// 100 is the bridge (the engine's binary, the session's root and process
	// group); 101 the tool it started; 102 the dev server the tool started.
	file("100/stat", "100 (olivares) S 1 100 100 0 -1")
	file("101/stat", "101 (opencode) S 100 100 100 0 -1")
	file("102/stat", "102 (python3) S 101 100 100 0 -1")
	link("100/fd/3", "socket:[222]")
	link("101/fd/3", "socket:[444]")
	link("102/fd/3", "socket:[111]")
	row := func(local, inode string) string {
		return "   0: " + local + " 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 " + inode + " 1 0 100 0 0 10 0\n"
	}
	file("100/net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		row("0100007F:0BB8", "111")+ // 3000, the dev server's
		row("0100007F:0FA0", "222")+ // 4000, the bridge's
		row("0100007F:1000", "444")+ // 4096, the tool's own server
		row("0100007F:1388", "333")) // 5000, held by a process outside the tree
	helper := func(pid int) bool { return pid == 100 }
	ports := func() []int {
		t.Helper()
		got, err := listenPorts(procfs, 100, helper)
		if err != nil {
			t.Fatal(err)
		}
		out := []int{}
		for _, p := range got {
			out = append(out, p.Port)
		}
		return out
	}
	link("self/ns/net", "net:[1]")
	link("100/ns/net", "net:[2]")
	if got := ports(); !slices.Equal(got, []int{3000, 5000}) {
		t.Fatalf("own network = %v, want [3000 5000]", got)
	}
	link("100/ns/net", "net:[1]")
	if got := ports(); !slices.Equal(got, []int{3000}) {
		t.Fatalf("engine's network = %v, want [3000]", got)
	}
}

// A session guard is the root of the session and the parent of whatever the
// session orphaned. The dev server the agent left running in the background is
// its child, and still the session's; the tool the guard started is not.
func TestListenPortsSeesThroughTheSessionGuard(t *testing.T) {
	procfs := t.TempDir()
	file := func(name, body string) {
		t.Helper()
		path := filepath.Join(procfs, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		path := filepath.Join(procfs, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	stat := func(pid, ppid, start int) string {
		return fmt.Sprintf("%d (x) S %d 100 100 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0\n", pid, ppid, start)
	}
	// 100 is the guard (the engine's binary, the root and the group leader); 101
	// the tool it started; 102 the dev server the tool started and left running.
	file("100/cmdline", "/usr/bin/olivares\x00__olivares_confine\x00--session-guard-v1\x003\x00/usr/bin/tool\x00--\x00tool\x00")
	file("100/stat", stat(100, 1, 10))
	file("101/stat", stat(101, 100, 11))
	file("102/stat", stat(102, 100, 20)) // its parent died: the guard adopted it
	link("101/fd/3", "socket:[444]")
	link("102/fd/3", "socket:[111]")
	row := func(local, inode string) string {
		return "   0: " + local + " 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 " + inode + " 1 0 100 0 0 10 0\n"
	}
	file("100/net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		row("0100007F:0BB8", "111")+ // 3000, the dev server's
		row("0100007F:1000", "444")) // 4096, the tool's own server
	link("self/ns/net", "net:[1]")
	link("100/ns/net", "net:[1]")
	got, err := listenPorts(procfs, 100, func(pid int) bool { return pid == 100 })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Port != 3000 {
		t.Fatalf("session ports = %v, want only the dev server's 3000", got)
	}
}

// A confined session's tree is the guard, the init of its private view of processes, its
// network bridge and the tool. What the session leaves running in the background is the
// init's child, in the session's process group or, after setsid, out of it: both are the
// session's. The stages' sockets and the tool's own stay out, and a session process that
// takes the init's name changes nothing.
func TestListenPortsSeesThroughTheProcessInit(t *testing.T) {
	procfs := t.TempDir()
	const initCmdline = "/usr/bin/olivares\x00__olivares_confine\x00--process-init-v1\x003\x004\x00"
	for _, p := range []struct {
		pid, ppid, pgrp, start int
		cmdline                string
		inode, port            int // its listener (no port: it has none)
	}{
		{100, 1, 100, 10, "/usr/bin/olivares\x00__olivares_confine\x00--session-guard-v1\x003\x00/usr/bin/olivares\x00--\x00olivares\x00", 0, 0},
		{101, 100, 100, 11, initCmdline, 0, 0},
		{102, 101, 100, 12, "/usr/bin/olivares\x00__olivares_confine\x00--network-v1\x00{}\x00", 501, 4000}, // the bridge's relay
		{103, 102, 100, 13, "claude\x00", 502, 4096},                                                        // the tool's own server
		{104, 103, 100, 14, "npm\x00run\x00dev\x00", 503, 3000},
		{105, 101, 100, 20, "python3\x00-m\x00http.server\x00", 504, 3001}, // `server &`: its shell ended
		{106, 101, 106, 21, "node\x00server.js\x00", 505, 3002},            // `setsid server &`
		{107, 101, 100, 22, initCmdline, 506, 3003},                        // a background server under the init's name
		{108, 107, 100, 23, "python3\x00-m\x00http.server\x00", 507, 3004}, // and what that one started
	} {
		dir := filepath.Join(procfs, strconv.Itoa(p.pid))
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("%d (x) S %d %d 100 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0\n", p.pid, p.ppid, p.pgrp, p.start)
		for name, body := range map[string]string{"stat": stat, "cmdline": p.cmdline} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if p.port != 0 {
			if err := os.Symlink(fmt.Sprintf("socket:[%d]", p.inode), filepath.Join(dir, "fd", "3")); err != nil {
				t.Fatal(err)
			}
		}
	}
	table := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	for i, port := range []int{4000, 4096, 3000, 3001, 3002, 3003, 3004} {
		table += fmt.Sprintf("   0: 0100007F:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 %d 1 0 100 0 0 10 0\n", port, 501+i)
	}
	if err := os.Mkdir(filepath.Join(procfs, "100", "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(procfs, "100", "net", "tcp"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, theirs := range map[string]string{"the session's own network": "net:[2]", "the engine's network": "net:[1]"} {
		t.Run(name, func(t *testing.T) {
			for dir, target := range map[string]string{"self": "net:[1]", "100": theirs} {
				ns := filepath.Join(procfs, dir, "ns")
				if err := os.MkdirAll(ns, 0o755); err != nil {
					t.Fatal(err)
				}
				_ = os.Remove(filepath.Join(ns, "net"))
				if err := os.Symlink(target, filepath.Join(ns, "net")); err != nil {
					t.Fatal(err)
				}
			}
			got, err := listenPorts(procfs, 100, func(pid int) bool { return pid <= 102 })
			if err != nil {
				t.Fatal(err)
			}
			var ports []int
			for _, p := range got {
				ports = append(ports, p.Port)
			}
			if want := []int{3000, 3001, 3002, 3003, 3004}; !slices.Equal(ports, want) {
				t.Fatalf("session ports = %v, want %v", ports, want)
			}
		})
	}
}

// The report's case (issue 404), on the real launch: a session under the product's own boundary starts a
// server in the background, as `npm run dev &` does, and another that leaves its process
// group, and its shell goes on. Both ports are the session's and the engine's preview reaches
// them; a listener on this host's own loopback is in neither the list nor the session.
func TestPreviewReachesAServerASessionLeftInTheBackground(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this reproducer runs the session's real boundary, which requires Landlock: " + s.Reason)
	}
	for _, tool := range []string{"python3", "setsid"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("this reproducer runs %s in the session: %v", tool, err)
		}
	}
	host, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "index.html"), []byte("the app of the session"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	spec := LaunchSpec{Dir: folder, Program: "/bin/sh", WaitDelay: time.Second,
		Args: []string{"-c", `( python3 -m http.server --bind 127.0.0.1 3000 >/dev/null 2>&1 & )
( setsid python3 -m http.server --bind 127.0.0.1 3001 >/dev/null 2>&1 & )
exec sleep 600`},
		Env:                 []EnvVar{{Name: "PATH", Value: os.Getenv("PATH")}, {Name: "HOME", Value: folder}},
		Confinement:         &confine.Policy{ReadWrite: []string{folder}},
		ConfinementRequired: true, NetworkPolicy: openNetworkPolicy()}
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Stop(context.Background()) }()
	go func() {
		for range proc.Output() {
		}
	}()
	want := []listenPort{{Port: 3000, Address: "127.0.0.1:3000"}, {Port: 3001, Address: "127.0.0.1:3001"}}
	var ports []listenPort
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if ports, err = sessionListenPorts(proc.PID()); err == nil && slices.Equal(ports, want) {
			break
		}
	}
	if err != nil || !slices.Equal(ports, want) {
		t.Fatalf("session ports = %v, %v; want the two background servers %v", ports, err, want)
	}
	for _, p := range ports {
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return proc.(previewDialer).DialPreview(ctx, p.Address)
			}}}
		resp, err := client.Get("http://" + p.Address + "/")
		if err != nil {
			t.Fatalf("the preview of port %d: %v", p.Port, err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || string(body) != "the app of the session" {
			t.Fatalf("the preview of port %d answered %q, %v", p.Port, body, err)
		}
	}
	// The relay dials in the session's own network: this host's listener is not there.
	if c, err := proc.(previewDialer).DialPreview(ctx, host.Addr().String()); err == nil {
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = c.Write([]byte("GET / HTTP/1.0\r\n\r\n"))
		if n, _ := c.Read(make([]byte, 1)); n != 0 {
			t.Error("the preview relay reached a listener of this host's loopback")
		}
		_ = c.Close()
	}
	_ = host.(*net.TCPListener).SetDeadline(time.Now().Add(200 * time.Millisecond))
	if c, err := host.Accept(); err == nil {
		_ = c.Close()
		t.Error("a connection from the session's preview arrived at this host's loopback")
	}
}

func TestDialablePortKeepsOnlyLoopback(t *testing.T) {
	for local, want := range map[string]string{
		"0100007F:0BB8":                         "127.0.0.1:3000",
		"00000000:1F90":                         "127.0.0.1:8080",
		"00000000000000000000000001000000:0050": "[::1]:80",
		"00000000000000000000000000000000:0050": "[::1]:80",
		"0000000000000000FFFF00000100007F:0050": "127.0.0.1:80",
		"0101A8C0:0050":                         "",
		"0100007F:0000":                         "",
		"zz:0050":                               "",
	} {
		got, ok := dialablePort(local)
		if (want == "") == ok || (ok && got.Address != want) {
			t.Errorf("%s = %v %t, want %q", local, got, ok, want)
		}
	}
}
