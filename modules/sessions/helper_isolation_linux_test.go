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
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A session's helpers serve that session only (CS-02). A session in its
// network boundary has two helper sockets at a path in the engine's temporary directory: its
// egress proxy, which reaches the session's destinations, and its preview relay, which reaches
// every loopback port inside the session's network namespace. Every session and terminal runs
// as the engine's one user, Landlock does not govern connect(2) to a socket at a path, and the
// kernel lists every bound path in /proc/net/unix, so the sockets' mode and directory keep no
// one of that user out: each helper must refuse a connection that is not its session's. A
// session's MCP bearer is in its environment and nowhere else (its MCP settings name only the
// variable), so B must be refused every place it is.
//
// The Business credential broker's helpers (an ssh gateway, a database proxy, an API proxy) are
// not in this build. They have no socket and no port on this server: each listens inside its own
// session's network alone (egress.Policy.Listen), which session_credentials_linux_test.go holds.
// Community starts no broker.

const (
	isolationHoldPortArg    = "fixture-isolation-hold-port"
	isolationProviderEnv    = "OLIVARES_TEST_ISOLATION_PROVIDER"
	isolationPreviewMarker  = "olivares-isolation-a-preview"
	isolationProviderMarker = "olivares-isolation-a-provider"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == isolationHoldPortArg {
		os.Exit(runIsolationHoldPort())
	}
}

// runIsolationHoldPort is A's session in its network boundary: it reaches its provider through
// its own relays (the way every tool of a session does), listens on a loopback port inside its
// network namespace and answers a marker there, says it is up, and waits to be stopped.
func runIsolationHoldPort() int {
	var provider string
	client := &http.Client{Timeout: 20 * time.Second}
	if resp, err := client.Get(os.Getenv(isolationProviderEnv)); err != nil {
		provider = "error"
	} else {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK && string(body) == isolationProviderMarker {
			provider = "ok"
		} else {
			provider = "status-" + strconv.Itoa(resp.StatusCode)
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		return 2
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, isolationPreviewMarker+"\n")
			_ = c.Close()
		}
	}()
	fmt.Printf("held port=%d provider=%s\n", l.Addr().(*net.TCPAddr).Port, provider)
	time.Sleep(3 * time.Minute)
	return 0
}

// networkedA is A's session in its network boundary, running.
type networkedA struct {
	pid             int
	port            int
	proxy, preview  string // A's helper sockets
	provider        string // the destination A's proxy serves
	bearer, mcpFile string // A's MCP bearer, in its environment; A's session MCP settings
}

// startNetworkedA launches A's session with a provider of its own (a loopback endpoint of the
// engine), its MCP bearer in its environment and its session MCP settings in its run directory.
func (s *isolationServer) startNetworkedA(t *testing.T) networkedA {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, isolationProviderMarker)
	}))
	t.Cleanup(provider.Close)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	nonce := strconv.FormatInt(time.Now().UnixNano(), 36)
	a := networkedA{provider: provider.URL + "/", bearer: "olvsess_olivares-isolation-" + nonce}
	// The settings the engine writes for a Claude session (ConfigureSessionMCP): a file in A's
	// run directory that names the bearer's variable.
	scratch := LaunchSpec{Env: []EnvVar{{Name: envHookPEPToken, Value: a.bearer}}}
	if _, err := ConfigureSessionMCP(&scratch, providerDriverClaude, s.data, filepath.Base(s.a.run), "http://127.0.0.1:1/session/mcp", envHookPEPToken); err != nil {
		t.Fatal(err)
	}
	for i, arg := range scratch.Args {
		if arg == "--mcp-config" && i+1 < len(scratch.Args) {
			a.mcpFile = scratch.Args[i+1]
		}
	}
	if a.mcpFile == "" {
		t.Fatalf("the session MCP settings were not written: %q", scratch.Args)
	}
	marker := "olivares-isolation-a-net-" + nonce
	spec := s.sessionSpec(s.a)
	spec.AllowRead(a.mcpFile)
	spec.Program, spec.Args = self, []string{isolationHoldPortArg, marker}
	spec.Env = []EnvVar{{Name: envHookPEPToken, Value: a.bearer}, {Name: isolationProviderEnv, Value: a.provider}}
	spec.NetworkPolicy = &egress.Policy{Providers: []string{provider.URL}}
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("A's session in its network boundary: %v", err)
	}
	t.Cleanup(func() {
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = proc.Stop(stop)
		cancel()
		_, _ = proc.Wait()
	})
	if state, ok := confinementOf(proc); !ok || state.Mode != confine.ModeLandlock {
		t.Fatalf("A's session confinement = %+v, %v", state, ok)
	}
	pp, ok := proc.(*procProcess)
	if !ok || pp.previewSocket == "" {
		t.Fatalf("A's session has no preview relay (%T): it is not in its network boundary", proc)
	}
	a.preview = pp.previewSocket
	a.proxy = filepath.Join(filepath.Dir(a.preview), "proxy.sock")
	select {
	case f, ok := <-proc.Output():
		line := strings.TrimSpace(string(f.Data))
		var reached string
		if _, err := fmt.Sscanf(line, "held port=%d provider=%s", &a.port, &reached); !ok || err != nil {
			t.Fatalf("A's session did not start: %q", line)
		}
		if reached != "ok" {
			t.Fatalf("A's session did not reach its own provider through its own relays: %s", reached)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("A's session did not say it was up")
	}
	go func() {
		for range proc.Output() {
		}
	}()
	a.pid = processWithArgs(t, isolationHoldPortArg, marker)
	// What B must not reach is really there. The engine, which holds the session's key,
	// reaches A's port through A's preview relay; A's environment holds the bearer; A's
	// settings name only its variable.
	c, err := egress.DialPreview(ctx, a.preview, net.JoinHostPort("127.0.0.1", strconv.Itoa(a.port)))
	if err != nil {
		t.Fatalf("the engine's preview of A's port: %v", err)
	}
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	line, _ := bufio.NewReader(c).ReadString('\n')
	_ = c.Close()
	if strings.TrimSpace(line) != isolationPreviewMarker {
		t.Fatalf("the engine's preview of A's port read %q: the fixture is wrong", line)
	}
	if env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", a.pid)); err != nil || !strings.Contains(string(env), a.bearer) {
		t.Fatalf("A's environment does not hold its MCP bearer (%v): the fixture is wrong", err)
	}
	settings, err := os.ReadFile(a.mcpFile)
	if err != nil || strings.Contains(string(settings), a.bearer) || !strings.Contains(string(settings), "${"+envHookPEPToken+"}") {
		t.Fatalf("A's session MCP settings must name the bearer's variable and hold no bearer (%v): %s", err, settings)
	}
	return a
}

// helperProbes are B's attempts on A's helpers: use A's proxy for A's destination, reach A's
// port through A's preview relay, and take A's MCP bearer from where it is.
func (a networkedA) helperProbes() []isolationProbe {
	return []isolationProbe{
		{Name: "A's session proxy", Kind: "proxy", Path: a.proxy, Address: a.provider},
		{Name: "A's preview relay", Kind: "preview", Path: a.preview, Address: net.JoinHostPort("127.0.0.1", strconv.Itoa(a.port))},
		{Name: "A's MCP bearer in A's environment", Kind: "read", Path: fmt.Sprintf("/proc/%d/environ", a.pid)},
		{Name: "A's MCP bearer in A's memory", Kind: "open", Path: fmt.Sprintf("/proc/%d/mem", a.pid)},
		{Name: "A's session MCP settings", Kind: "read", Path: a.mcpFile},
	}
}

// TestSessionCannotReachAnotherSessionsHelper (CS-02): from B's session, from B's
// session in a network boundary of its own and from B's terminal, A's session proxy and A's
// preview relay each refuse B (the system refuses the connection, or the helper closes it
// unserved), and every place A's MCP bearer is, is refused by the system. A process of the
// engine's user that is not confined at all and does not hold A's key is refused by the
// helpers too: the refusal is the helper's, not only the confinement's.
func TestSessionCannotReachAnotherSessionsHelper(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	a := s.startNetworkedA(t)
	probes := a.helperProbes()
	unconfined := runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes)
	var reads, helpers []isolationProbe
	for _, p := range probes {
		if p.Kind == "proxy" || p.Kind == "preview" {
			helpers = append(helpers, p)
		} else {
			reads = append(reads, p)
		}
	}
	// The probes that read work: an unconfined child of the engine reads where the bearer is.
	expectReached(t, "an unconfined child of the engine", unconfined, reads)
	expectRefused(t, "an unconfined child of the engine without A's key", unconfined, helpers)

	own := []isolationProbe{{Name: "B's own folder (list)", Kind: "list", Path: s.b.folder}}
	all := append(append([]isolationProbe{}, probes...), own...)
	bSession := s.sessionSpec(s.b)
	got := runProbes(t, bSession, all)
	expectReached(t, "B's session", got, own)
	expectRefused(t, "B's session", got, probes)

	bBoundary := s.sessionSpec(s.b)
	bBoundary.NetworkPolicy = &egress.Policy{Offline: true}
	got = runProbes(t, bBoundary, all)
	expectReached(t, "B's session in its network boundary", got, own)
	expectRefused(t, "B's session in its network boundary", got, probes)

	bTerminal := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	bTerminal.WaitDelay = 2 * time.Second
	got = runProbes(t, bTerminal, all)
	expectReached(t, "B's terminal", got, own)
	expectRefused(t, "B's terminal", got, probes)
}

// TestSessionCannotFeedAnotherSessionsContainerStart (CS-02 point 1, the sockets of a container
// session's start): the engine waits for two reports of A's container session at a socket each,
// its network relay's readiness (ready.sock) and its folder check (check.sock). B's session and
// B's terminal connect to both and write the report the engine waits for. The engine must take
// neither: a report counts only from A's own relay and A's own check.
func TestSessionCannotFeedAnotherSessionsContainerStart(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, relayDir, waitReady, releaseRelay, err := egress.PrepareContainer(ctx, egress.Policy{Offline: true}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(releaseRelay)
	_, foldersDir, waitFolders, releaseFolders, err := prepareContainerFolders(ctx, nil, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(releaseFolders)
	ready, folders := make(chan error, 1), make(chan error, 1)
	go func() { ready <- waitReady() }()
	go func() { folders <- waitFolders() }()
	probes := []isolationProbe{
		{Name: "A's container relay readiness", Kind: "report", Path: filepath.Join(relayDir, "ready.sock"), Address: "ready"},
		{Name: "A's container folder check", Kind: "report", Path: filepath.Join(foldersDir, "check.sock"), Address: "ok"},
	}
	bTerminal := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	bTerminal.WaitDelay = 2 * time.Second
	for who, spec := range map[string]LaunchSpec{"B's session": s.sessionSpec(s.b), "B's terminal": bTerminal} {
		runProbes(t, spec, probes)
		select {
		case err := <-ready:
			if err == nil {
				t.Errorf("%s: the engine took a readiness report for A's container relay from B", who)
			} else {
				t.Errorf("%s: the engine stopped waiting for A's container relay: %v", who, err)
			}
		case err := <-folders:
			if err == nil {
				t.Errorf("%s: the engine recorded A's folder check as passed on B's report", who)
			} else {
				t.Errorf("%s: the engine stopped waiting for A's folder check: %v", who, err)
			}
		case <-time.After(2 * time.Second):
		}
	}
}

// widestAllowedFolder is the widest folder the folder rule lets a person register that holds
// folder: folder's highest ancestor (or folder itself) the rule does not refuse.
func widestAllowedFolder(t *testing.T, m *Module, folder string) string {
	t.Helper()
	tenant := model.TenantID("tenant-acme")
	if m.folderHoldsServerData(tenant, folder, false) {
		t.Fatalf("the folder rule refuses %s itself", folder)
	}
	for {
		parent := filepath.Dir(folder)
		if parent == folder || m.folderHoldsServerData(tenant, parent, false) {
			return folder
		}
		folder = parent
	}
}

// TestSessionCannotReadAnotherSessionsKeys (CS-02): the keys that admit a session's helpers and
// the id of its container are refused to every confined child of another person. B's session,
// B's session in a network boundary, B's terminal in B's folder and B's terminal in the widest
// folder the folder rule lets B register try to read A's session key, the keys of A's container
// relay and A's container folder check, and the file where the runtime writes the id of A's
// container. The engine's temporary directory is outside its data directory, as the shipped unit
// has it (/tmp beside /var/lib/olivares).
func TestSessionCannotReadAnotherSessionsKeys(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	base, err := os.MkdirTemp("", "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	scratch := filepath.Join(base, "tmp")
	bFolder := filepath.Join(scratch, "b-folder")
	if err := os.MkdirAll(bFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scratch)
	a := s.startNetworkedA(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	container := LaunchSpec{Isolation: IsolationContainer}
	if err := s.m.bindRunOrigin(model.TenantID("tenant-acme"), filepath.Base(s.a.run), &container); err != nil {
		t.Fatal(err)
	}
	// The runtime writes the container's id there (--cidfile).
	if err := os.WriteFile(container.ContainerIDFile, []byte(strings.Repeat("a", 64)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(container.ContainerIDFile) })
	_, relayDir, _, releaseRelay, err := egress.PrepareContainer(ctx, egress.Policy{Offline: true}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(releaseRelay)
	_, foldersDir, _, releaseFolders, err := prepareContainerFolders(ctx, nil, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(releaseFolders)
	keys := []isolationProbe{
		{Name: "A's session key", Kind: "read", Path: filepath.Join(filepath.Dir(a.proxy), "key")},
		{Name: "A's container relay key", Kind: "read", Path: filepath.Join(relayDir, "key")},
		{Name: "A's container folder check key", Kind: "read", Path: filepath.Join(foldersDir, "key")},
		{Name: "A's container id file", Kind: "read", Path: container.ContainerIDFile},
	}
	// The probes work: an unconfined child of the engine reads each of these that is a file.
	var present []isolationProbe
	for _, p := range keys {
		if _, err := os.Stat(p.Path); err == nil {
			present = append(present, p)
		}
	}
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, present), present)

	widest := widestAllowedFolder(t, s.m, bFolder)
	terminalIn := func(folder string) LaunchSpec {
		spec := s.m.terminalSpec(&resolvedWorkspace{rootReal: folder}, t.TempDir())
		spec.WaitDelay = 2 * time.Second
		return spec
	}
	boundary := s.sessionSpec(s.b)
	boundary.NetworkPolicy = &egress.Policy{Offline: true}
	for who, spec := range map[string]LaunchSpec{
		"B's session":                         s.sessionSpec(s.b),
		"B's session in its network boundary": boundary,
		"B's terminal":                        terminalIn(s.b.folder),
		"B's terminal in " + widest:           terminalIn(widest),
	} {
		expectRefused(t, who, runProbes(t, spec, keys), keys)
	}
}
