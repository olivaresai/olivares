// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

const originClientArg = "fixture-origin-client"

func init() {
	if len(os.Args) > 1 && os.Args[1] == originClientArg {
		os.Exit(runOriginClient())
	}
}

// runOriginClient is a run's process: for each URL on its input it makes one request and
// prints the answer's status.
func runOriginClient() int {
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		resp, err := http.Post(in.Text(), "application/json", nil)
		if err != nil {
			fmt.Println("error")
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		fmt.Println(resp.StatusCode)
	}
	return 0
}

// originClient is a running originClientArg process.
type originClient struct {
	pid int
	in  io.Writer
	out *bufio.Scanner
}

func startOriginClient(t *testing.T) originClient {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, originClientArg)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return originClient{pid: cmd.Process.Pid, in: in, out: bufio.NewScanner(out)}
}

func (c originClient) call(t *testing.T, url string) string {
	t.Helper()
	if _, err := io.WriteString(c.in, url+"\n"); err != nil {
		t.Fatal(err)
	}
	answered := make(chan string, 1)
	go func() {
		if c.out.Scan() {
			answered <- c.out.Text()
			return
		}
		answered <- "no answer"
	}()
	select {
	case got := <-answered:
		return got
	case <-time.After(30 * time.Second):
		t.Fatal("the run's process did not answer")
		return ""
	}
}

// A session's bearer is accepted only from its own run: a request a process of the run makes
// straight to the engine is admitted, the same bearer from another run's process or from a
// process outside every run is refused, and a request through a proxy is admitted only with
// the run's own stamp.
func TestSessionBearerIsAcceptedOnlyFromItsRun(t *testing.T) {
	m := New()
	tenant := model.NewTenantID()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := m.RequestFromRun(r, tenant, r.URL.Query().Get("run")); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	a, b := startOriginClient(t), startOriginClient(t)
	for run, pid := range map[string]int{"run-a": a.pid, "run-b": b.pid} {
		spec := LaunchSpec{NetworkPolicy: &egress.Policy{}}
		if err := m.bindRunOrigin(tenant, run, &spec); err != nil {
			t.Fatal(err)
		}
		if spec.NetworkPolicy.Origin == "" || spec.OnStart == nil {
			t.Fatalf("%s: the launch got no origin for its proxy or no first-process hook", run)
		}
		spec.OnStart(pid)
	}
	runA := server.URL + "/?run=run-a"
	if got := a.call(t, runA); got != "200" {
		t.Fatalf("run A's own process presenting run A's bearer = %s, want 200", got)
	}
	if got := b.call(t, runA); got != "403" {
		t.Fatalf("run B's process presenting run A's bearer = %s, want 403", got)
	}
	if got := a.call(t, server.URL+"/?run=run-b"); got != "403" {
		t.Fatalf("run A's process presenting run B's bearer = %s, want 403", got)
	}
	if got := b.call(t, server.URL+"/?run=run-unknown"); got != "403" {
		t.Fatalf("a bearer of a run that is not running here = %s, want 403", got)
	}
	direct := func(stamps ...string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, runA, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		for _, stamp := range stamps {
			req.Header.Add(egress.OriginHeader, stamp)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	stampA, ok := m.RunStamp(tenant, "run-a")
	stampB, _ := m.RunStamp(tenant, "run-b")
	if !ok || stampA == "" || stampA == stampB {
		t.Fatal("each run must have an origin of its own")
	}
	if got := direct(); got != http.StatusForbidden {
		t.Fatalf("this test's own process, outside every run, = %d, want 403", got)
	}
	if got := direct(stampB); got != http.StatusForbidden {
		t.Fatalf("run A's bearer through run B's proxy = %d, want 403", got)
	}
	if got := direct(stampA, stampA); got != http.StatusForbidden {
		t.Fatalf("two stamps = %d, want 403", got)
	}
	if got := direct(stampA); got != http.StatusOK {
		t.Fatalf("run A's bearer through run A's proxy = %d, want 200", got)
	}
	// The run ends: its origin goes with it.
	m.rt.dropRunOrigin(tenant, "run-a", a.pid)
	if got := direct(stampA); got != http.StatusForbidden {
		t.Fatalf("run A's stamp after the run ended = %d, want 403", got)
	}
}

// fakeProcfs is a /proc with one TCP connection from client to server, whose client socket
// (inode 4242) the process holder holds, and the processes procs: pid -> parent, start time and
// control group.
func fakeProcfs(t *testing.T, client, server netip.AddrPort, holder int, procs map[int]procfsEntry) string {
	t.Helper()
	root := t.TempDir()
	address := func(a netip.AddrPort) string {
		ip := a.Addr().As4()
		return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(ip[:]), a.Port())
	}
	if err := os.MkdirAll(filepath.Join(root, "self", "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	table := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: " + address(client) + " " + address(server) + " 01 00000000:00000000 00:00000000 00000000  1000        0 4242 1 0 20 4 30 10 -1\n" +
		"   1: " + address(server) + " " + address(client) + " 01 00000000:00000000 00:00000000 00000000  1000        0 4343 1 0 20 4 30 10 -1\n"
	if err := os.WriteFile(filepath.Join(root, "self", "net", "tcp"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	for pid, p := range procs {
		dir := filepath.Join(root, strconv.Itoa(pid))
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		// state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt utime stime
		// cutime cstime priority nice threads itrealvalue starttime
		stat := fmt.Sprintf("%d (fake tool) S %d %d 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0\n", pid, p.parent, pid, p.start)
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cgroup"), []byte("0::"+p.cgroup+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		task := filepath.Join(dir, "task", strconv.Itoa(pid))
		if err := os.MkdirAll(task, 0o755); err != nil {
			t.Fatal(err)
		}
		var listed strings.Builder
		for _, child := range p.children {
			listed.WriteString(strconv.Itoa(child) + " ")
		}
		if err := os.WriteFile(filepath.Join(task, "children"), []byte(listed.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		target := "socket:[1]"
		if pid == holder {
			target = "socket:[4242]"
		}
		if err := os.Symlink(target, filepath.Join(dir, "fd", "3")); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type procfsEntry struct {
	parent int
	start  uint64
	cgroup string
	// children are the processes the kernel lists as this one's (task/<pid>/children).
	children []int
}

// A container's own group is named by a whole path component as podman or Docker name it, never
// by the container's id inside another name; and the group of a process is read from its
// /proc/<pid>/cgroup, the unified hierarchy's first, else the pids controller's.
func TestAContainersGroupIsNamedByItsWholeID(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for dir, want := range map[string]bool{
		"/sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/user.slice/libpod-" + id + ".scope/container": true,
		"/sys/fs/cgroup/machine.slice/libpod-" + id + ".scope":                                                     true,
		"/sys/fs/cgroup/system.slice/docker-" + id + ".scope":                                                      true,
		"/sys/fs/cgroup/docker/" + id:                                                                              true,
		"/sys/fs/cgroup/user.slice/app.slice/not-" + id + ".scope":                                                 false,
		"/sys/fs/cgroup/system.slice/olivares.service":                                                             false,
	} {
		if got := groupNamesContainer(dir, id); got != want {
			t.Errorf("groupNamesContainer(%s) = %v, want %v", dir, got, want)
		}
	}
	for text, want := range map[string]string{
		"0::/machine.slice/libpod-" + id + ".scope/container\n":           "/sys/fs/cgroup/machine.slice/libpod-" + id + ".scope/container",
		"12:pids:/docker/" + id + "\n1:name=systemd:/docker/" + id + "\n": "/sys/fs/cgroup/pids/docker/" + id,
	} {
		if got, err := cgroupDirOf("/sys/fs/cgroup", text); err != nil || got != want {
			t.Errorf("cgroupDirOf(%q) = %q, %v; want %q", text, got, err, want)
		}
	}
	if _, err := cgroupDirOf("/sys/fs/cgroup", "3:cpu:/x\n"); err == nil {
		t.Error("a process with no unified and no pids group was given one")
	}
}

// A run on an enrolled node has no process on this server: its requests are admitted only with
// its stamp, which the relay from its node puts on them, and refused at once without it.
func TestARemoteRunIsAdmittedOnlyWithItsStamp(t *testing.T) {
	m := New()
	tenant := model.NewTenantID()
	spec := LaunchSpec{RunOn: "node-1", NetworkPolicy: &egress.Policy{}}
	if err := m.bindRunOrigin(tenant, "run-remote", &spec); err != nil {
		t.Fatal(err)
	}
	if spec.OnStart != nil {
		t.Fatal("a remote launch got a first-process hook, which the remote runner refuses")
	}
	stamp, ok := m.RunStamp(tenant, "run-remote")
	if !ok || stamp == "" {
		t.Fatal("the remote run has no stamp for its relay")
	}
	request := func(stamp string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", nil)
		if stamp != "" {
			r.Header.Set(egress.OriginHeader, stamp)
		}
		return r
	}
	if err := m.RequestFromRun(request(stamp), tenant, "run-remote"); err != nil {
		t.Fatalf("the remote run's request with its stamp: %v", err)
	}
	began := time.Now()
	if err := m.RequestFromRun(request(""), tenant, "run-remote"); err == nil {
		t.Fatal("the remote run's request without a stamp was admitted")
	}
	if waited := time.Since(began); waited > time.Second {
		t.Fatalf("a remote run's request without a stamp waited %s for a process this server never has", waited)
	}
}

// A connection is found among the run's own processes, never by reading every process of the
// host: a native run's processes are those the kernel lists below its first process
// (/proc/<pid>/task/<tid>/children), and a container run's are the members of its container's
// own control group (cgroup.procs). A process that only says it is the run's (its stat names the
// run's first process as its parent, or its cgroup file names the container) is not.
func TestConnectionIsFoundAmongTheRunsOwnProcesses(t *testing.T) {
	client, server := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8080")
	const container = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const other = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	// 100 is the run's first process, which the kernel lists 101 below; 400 says 100 is its
	// parent, but the kernel lists it below nobody of the run. 200 is in the container's group;
	// 300's cgroup file names the container's group, but the group does not list it.
	procs := map[int]procfsEntry{
		100: {parent: 1, start: 5000, cgroup: "/system.slice/olivares.service", children: []int{101}},
		101: {parent: 100, start: 5001, cgroup: "/system.slice/olivares.service"},
		400: {parent: 100, start: 5002, cgroup: "/system.slice/olivares.service"},
		200: {parent: 50, start: 6000, cgroup: "/machine.slice/libpod-" + container + ".scope/container"},
		300: {parent: 1, start: 7000, cgroup: "/machine.slice/libpod-" + container + ".scope/container"},
		350: {parent: 60, start: 7500, cgroup: "/machine.slice/libpod-" + other + ".scope/container"},
	}
	group := filepath.Join(t.TempDir(), "libpod-"+container+".scope", "container")
	if err := os.MkdirAll(group, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(group, "cgroup.procs"), []byte("200\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Another container's own group, which lists its own process 350.
	otherGroup := filepath.Join(t.TempDir(), "libpod-"+other+".scope", "container")
	if err := os.MkdirAll(otherGroup, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherGroup, "cgroup.procs"), []byte("350\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A start time other than the first process's is a reused pid: the run's first process
	// has ended, so nothing below that pid is read as the run's.
	const started, reused = uint64(5000), uint64(1)
	for _, tc := range []struct {
		name     string
		holder   int
		group    string
		start    uint64
		admitted bool
	}{
		{"a process the kernel lists below the run's first process", 101, "", started, true},
		{"a process that only names the run's first process as its parent", 400, "", started, false},
		{"a member of the container's own group", 200, group, started, true},
		{"a process whose cgroup file names the group, which the group does not list", 300, group, started, false},
		{"the run's first process ended (its pid reused), no container", 101, "", reused, false},
		{"the run's first process ended, a member of the run's group holds it", 200, group, reused, true},
		{"a process in another container", 350, group, started, false},
	} {
		procfs := fakeProcfs(t, client, server, tc.holder, procs)
		err := connectionFrom(procfs, client, server, 100, tc.start, tc.group)
		if (err == nil) != tc.admitted {
			t.Errorf("%s: %v, admitted = %v, want %v", tc.name, err, err == nil, tc.admitted)
		}
	}
}
