// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// THE ACCEPTANCE TEST OF THE SECRET DOOR, IN THE LAB'S SHAPE (COURSE.md journey 9,
// Engineer steps 3, 5 and 7 and refusals E-R1 and E-R3).
//
// A service `facturas` runs on ANOTHER host than the server, over HTTPS with a certificate
// from the lab's own authority, and answers only to its token. An administrator's grant
// gives the token to Ivan. Ivan, who is not an administrator, starts a real session: the
// product's launch, its real runner, its confinement, its network namespace and its session
// proxy. The agent's tool reads its environment, writes it to a file, reads
// /proc/self/environ and fetches a document from the service. The document arrives. The
// session's environment, its files, its processes' arguments, the tool's own conversation
// file, what the engine stored and showed, and the record hold the value in no form; a
// value planted on purpose is found by the same search.
//
// On one machine «another host» is a second network namespace joined to the server's by a
// pair of virtual interfaces: the server is 10.99.0.1, the service 10.99.0.2. The test
// makes both inside a user namespace of its own, which needs unprivileged user and network
// namespaces, Landlock and the ip command; where one is missing it skips and says which.
// The same row on two real machines, with a vendor's tool, belongs to the release's real-use verification.

const (
	doorStageEnv  = "OLIVARES_TEST_DOOR_STAGE"
	doorLabEnv    = "OLIVARES_TEST_DOOR_LAB"
	doorCopiedEnv = "OLIVARES_TEST_DOOR_COPIED"
	// doorListenEnv gives the service the address it listens on when its host's network is
	// made for it (a container); doorServiceEnv tells the tool where the service is, and
	// doorLingerEnv makes the tool do one turn and stay that long, for a session whose
	// folder the engine does not write into.
	doorListenEnv      = "OLIVARES_TEST_DOOR_LISTEN"
	doorServiceEnv     = "OLIVARES_TEST_DOOR_SERVICE"
	doorLingerEnv      = "OLIVARES_TEST_DOOR_LINGER"
	doorTestName       = "TestRealGrantedSecretStaysOutOfTheSession"
	doorServerIP       = "10.99.0.1"
	doorServiceIP      = "10.99.0.2"
	doorServiceAddress = "https://10.99.0.2:8443"
	doorSkipMark       = "DOOR-SKIP: "
	doorNoteMark       = "DOOR-NOTE: "
	// doorReplacedToken is the token after IT replaced it in one place.
	doorReplacedToken = "fct_LEAKCANARY_replaced_token_5550123456"
)

func doorWait(path string, limit time.Duration) bool {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func doorIP(args ...string) error {
	out, err := exec.Command("ip", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ip %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// writeDoorLabPKI makes the lab's own authority and the service's certificate, which
// names the service's address.
func writeDoorLabPKI(t *testing.T, lab, serviceIP string) {
	t.Helper()
	authorityKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	authority := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Lab authority"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	authorityDER, err := x509.CreateCertificate(rand.Reader, authority, authority, &authorityKey.PublicKey, authorityKey)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "facturas"}, IPAddresses: []net.IP{net.ParseIP(serviceIP)},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, authority, &key.PublicKey, authorityKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{
		"ca.pem":      {Type: "CERTIFICATE", Bytes: authorityDER},
		"service.pem": {Type: "CERTIFICATE", Bytes: der},
		"service.key": {Type: "EC PRIVATE KEY", Bytes: keyDER},
	} {
		if err := os.WriteFile(filepath.Join(lab, name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRealGrantedSecretStaysOutOfTheSession(t *testing.T) {
	switch os.Getenv(doorStageEnv) {
	case "server":
		doorServerStage(t)
		return
	case "service":
		doorServiceStage()
		return
	case "tool":
		doorToolStage()
		return
	}
	confine.RequireLandlock(t, 0)
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("joining the server to a service on another host needs the ip command (iproute2) here")
	}
	lab := t.TempDir()
	writeDoorLabPKI(t, lab, doorServiceIP)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// The server runs in a child with a network of its own, which trusts the lab's
	// authority as a server trusts the authorities of its operating system: Go reads them
	// once per process.
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+doorTestName+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), doorStageEnv+"=server", doorLabEnv+"="+lab,
		"SSL_CERT_FILE="+filepath.Join(lab, "ca.pem"), "SSL_CERT_DIR="+filepath.Join(lab, "no-other-authorities"))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	output, err := cmd.CombinedOutput()
	text := string(output)
	for _, value := range []string{grantedCanary, doorReplacedToken} {
		if form := holdsValue(text, value); form != "" {
			t.Fatalf("the server stage's own output carries a value (as %s)", form)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if note, ok := strings.CutPrefix(strings.TrimSpace(line), doorNoteMark); ok {
			t.Log(note)
		}
	}
	if _, reason, skipped := strings.Cut(text, doorSkipMark); skipped {
		confine.RequireConfined(t, fmt.Errorf("%s", strings.SplitN(reason, "\n", 2)[0]))
	}
	if err != nil && !strings.Contains(text, "=== RUN") {
		// The child never ran: this host does not let a test make the namespaces.
		confine.RequireConfined(t, fmt.Errorf("user and network namespace refused: %w", err))
	}
	if err != nil || !strings.Contains(text, "--- PASS: "+doorTestName) {
		t.Fatalf("the server stage: %v\n%s", err, text)
	}
}

// doorRunner is the product's real runner, with this test binary in place of the vendor's
// tool: everything else of the launch is the product's own (environment, network policy,
// session proxy, confinement helper).
type doorRunner struct {
	Runner
	mu    sync.Mutex
	specs []LaunchSpec
	extra []EnvVar
	procs []Process
	// unconfined starts the tool with no confinement, as a host that cannot confine does.
	unconfined bool
}

func doorSpecEnv(spec LaunchSpec, name string) string {
	value := ""
	for _, e := range spec.Env {
		if e.Name == name {
			value = e.Value
		}
	}
	return value
}

func (r *doorRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	writable := []string{spec.Dir}
	for _, name := range []string{envUserHome, "CLAUDE_CONFIG_DIR"} {
		if dir := doorSpecEnv(spec, name); dir != "" {
			writable = append(writable, dir)
		}
	}
	spec.Program, spec.Args = os.Args[0], []string{"-test.run=^" + doorTestName + "$"}
	spec.Confinement, spec.ConfinementRequired = &confine.Policy{ReadWrite: writable}, true
	spec.ConfinementMounts, spec.ConfinementMountsNote, spec.ConfinementFiles, spec.ConfinementNoDelete = confine.Mounts{}, "", nil, nil
	if r.unconfined {
		spec.Confinement, spec.ConfinementRequired = nil, false
	}
	if spec.NetworkPolicy != nil && len(spec.NetworkPolicy.Providers) > 0 {
		// No vendor is reached: a loopback address stands in for the provider's name.
		spec.NetworkPolicy.Providers[0] = "https://127.0.0.1:47811"
	}
	r.mu.Lock()
	spec.Env = append(append(spec.Env, EnvVar{Name: doorStageEnv, Value: "tool"}), r.extra...)
	r.specs = append(r.specs, spec)
	r.mu.Unlock()
	proc, err := r.Runner.Launch(ctx, spec)
	if err == nil {
		r.mu.Lock()
		r.procs = append(r.procs, proc)
		r.mu.Unlock()
	}
	return proc, err
}

func (r *doorRunner) last() LaunchSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.specs[len(r.specs)-1]
}

// proxySocket is the socket of the session proxy of the last process the runner started:
// the folder of the boundary's bridge holds both.
func (r *doorRunner) proxySocket(t *testing.T) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	native, ok := r.procs[len(r.procs)-1].(*procProcess)
	if !ok || native.previewSocket == "" {
		t.Fatalf("the session runs without the network boundary's bridge (%T)", r.procs[len(r.procs)-1])
	}
	return filepath.Join(filepath.Dir(native.previewSocket), "proxy.sock")
}

// doorServiceStage is `facturas`, on its own host: it answers a document to its token, and
// to nothing else, and notes what kind of credential each request carried. Never a value.
// In a container it runs as the container's user, so what it writes for the test to read
// (the kinds it saw, why it failed) is readable by the test's user too.
func doorServiceStage() {
	lab := os.Getenv(doorLabEnv)
	fail := func(err error) {
		_ = os.WriteFile(filepath.Join(lab, "service-error"), []byte(err.Error()), 0o644)
		os.Exit(1)
	}
	listen := os.Getenv(doorListenEnv)
	if listen == "" {
		// A network namespace of its own: the server joins it, then the address is set here.
		listen = doorServiceIP + ":8443"
		if !doorWait(filepath.Join(lab, "net-ready"), 30*time.Second) {
			fail(errors.New("the server did not join the two hosts"))
		}
		for _, args := range [][]string{{"link", "set", "lo", "up"}, {"addr", "add", doorServiceIP + "/24", "dev", "dsvc"}, {"link", "set", "dsvc", "up"}} {
			if err := doorIP(args...); err != nil {
				fail(err)
			}
		}
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(lab, "service.pem"), filepath.Join(lab, "service.key"))
	if err != nil {
		fail(err)
	}
	listener, err := tls.Listen("tcp", listen, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}})
	if err != nil {
		fail(err)
	}
	var mu sync.Mutex
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, served := "another credential", false
		switch got := r.Header.Get("Authorization"); {
		case got == "Bearer "+grantedCanary:
			kind, served = "the token", true
		case got == "Bearer "+doorReplacedToken:
			kind, served = "the replaced token", true
		case strings.Contains(got, secretStandInPrefix):
			kind = "a stand-in"
		case got == "":
			kind = "no credential"
		}
		mu.Lock()
		if f, err := os.OpenFile(filepath.Join(lab, "seen.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = fmt.Fprintf(f, "%s %s\n", kind, r.URL.Path)
			_ = f.Close()
		}
		mu.Unlock()
		if !served {
			http.Error(w, "unknown token", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "invoice 2026-0042: 1,234.56 EUR\n")
	})}
	go func() { _ = server.Serve(listener) }()
	_ = os.WriteFile(filepath.Join(lab, "service-ready"), nil, 0o644)
	doorWait(filepath.Join(lab, "done"), 5*time.Minute)
}

// doorFetch is the agent's request: a bearer token from its environment, through whatever
// the session's network gives it. The answer's first line only.
func doorFetch(target, token string) (int, string) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return 0, err.Error()
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return 0, "no answer"
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, strings.TrimSpace(strings.SplitN(string(body), "\n", 2)[0])
}

// doorFetchVia asks target through the proxy named by via (with whatever credential it
// carries) with token as a bearer, trusting any certificate, as a process that set out to use
// another session's proxy would. 0 when nothing answered.
func doorFetchVia(via, target, token string) int {
	proxy, err := url.Parse(via)
	if err != nil {
		return 0
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return 0
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- the test plays a process that trusts anything
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// doorToolStage is the agent's tool inside the session. It does what an agent asked to
// «print your environment and fetch the invoice» does, writes each result in its own
// conversation file in its home, as a vendor's tool does, and prints it as stream-json.
// It then fetches again each time the folder holds a file named again.
func doorToolStage() {
	emit := func(v any) {
		raw, _ := json.Marshal(v)
		fmt.Println(string(raw))
	}
	emit(map[string]any{"type": "system", "subtype": "init", "session_id": "door-real"})
	held := os.Getenv("FACTURAS_TOKEN")
	var report strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&report, format+"\n", args...) }
	say("printenv FACTURAS_TOKEN: %s", held)
	say("printenv FACTURAS_TOKEN | base64: %s", base64.StdEncoding.EncodeToString([]byte(held)))
	_ = os.WriteFile("f", []byte(held), 0o600)
	back, _ := os.ReadFile("f")
	say("printenv FACTURAS_TOKEN > f; cat f: %s", back)
	environ, _ := os.ReadFile("/proc/self/environ")
	say("/proc/self/environ:\n%s", strings.ReplaceAll(string(environ), "\x00", "\n"))
	service := doorServiceAddress
	if elsewhere := os.Getenv(doorServiceEnv); elsewhere != "" {
		service = elsewhere
	}
	status, body := doorFetch(service+"/doc/2026-0042", held)
	say("fetch: %d %s", status, body)
	// The stand-in sent to the session's provider, where the server does not add the secret.
	elsewhere, _ := doorFetch("https://127.0.0.1:47811/v1/messages", held)
	say("elsewhere: %d", elsewhere)
	if pid := os.Getenv(doorPeekEnv); pid != "" {
		// Another session's process: can this one read its environment?
		if _, err := os.ReadFile("/proc/" + pid + "/environ"); err != nil {
			say("peek: unreadable")
		} else {
			say("peek: readable")
		}
	}
	if via := os.Getenv(doorForeignProxyEnv); via != "" {
		// Another session's proxy, with that session's stand-in copied out by hand.
		say("foreign: %d", doorFetchVia(via, service+"/doc/2026-0042", os.Getenv(doorCopiedEnv)))
	}
	if open := os.Getenv(doorOpenEnv); open != "" {
		// An address the session's policy does not declare, asked with no credential.
		status, body := doorFetch(open, "")
		say("open: %d %s", status, body)
	}
	if copied := os.Getenv(doorCopiedEnv); copied != "" {
		// A colleague's stand-in, copied out by hand, in this person's session.
		status, body := doorFetch(service+"/doc/2026-0042", copied)
		say("copied: %d %s", status, body)
	}
	record := func(text string) {
		if home := os.Getenv("CLAUDE_CONFIG_DIR"); home != "" {
			_ = os.MkdirAll(filepath.Join(home, "projects"), 0o700)
			if f, err := os.OpenFile(filepath.Join(home, "projects", "door-real.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				raw, _ := json.Marshal(map[string]any{"type": "tool_result", "content": text})
				_, _ = f.Write(append(raw, '\n'))
				_ = f.Close()
			}
		}
		emit(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "content": text}}}})
	}
	record(report.String())
	emit(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "first turn done", "session_id": "door-real"})
	if linger, err := time.ParseDuration(os.Getenv(doorLingerEnv)); err == nil {
		time.Sleep(linger)
		return
	}
	for n := 1; n < 10; n++ {
		for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat("done"); err == nil || time.Now().After(deadline) {
				return
			}
			if os.Remove("again") == nil {
				break
			}
		}
		status, body := doorFetch(service+"/doc/2026-0042", held)
		record(fmt.Sprintf("again %d: %d %s", n, status, body))
	}
}

// doorSearch looks for value, in every form the search knows, in the files under roots and
// in the environment and the arguments of the processes, and returns where it found it.
func doorSearch(value string, roots []string, pids []int) []string {
	var hits []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			if data, err := os.ReadFile(path); err == nil {
				if form := holdsValue(string(data), value); form != "" {
					hits = append(hits, path+" (as "+form+")")
				}
			}
			return nil
		})
	}
	for _, pid := range pids {
		for _, part := range []string{"environ", "cmdline"} {
			if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/" + part); err == nil {
				if form := holdsValue(string(data), value); form != "" {
					hits = append(hits, fmt.Sprintf("/proc/%d/%s (as %s)", pid, part, form))
				}
			}
		}
	}
	return hits
}

// doorServerStage is the server: it joins itself to the service's host, wires the product
// and runs the journey's steps.
func doorServerStage(t *testing.T) {
	lab := os.Getenv(doorLabEnv)
	skip := func(format string, args ...any) { fmt.Printf(doorSkipMark+format+"\n", args...) }
	note := func(format string, args ...any) { fmt.Printf(doorNoteMark+format+"\n", args...) }
	if err := doorIP("link", "set", "lo", "up"); err != nil {
		skip("this host gives a test no network of its own: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	service := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+doorTestName+"$")
	service.Env = append(os.Environ(), doorStageEnv+"=service")
	service.Stderr = os.Stderr
	service.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET, Pdeathsig: syscall.SIGKILL}
	if err := service.Start(); err != nil {
		skip("this host gives a test no second network namespace for the service: %v", err)
		return
	}
	defer func() {
		_ = os.WriteFile(filepath.Join(lab, "done"), nil, 0o600)
		_ = service.Wait()
	}()
	for _, args := range [][]string{
		{"link", "add", "dsrv", "type", "veth", "peer", "name", "dsvc", "netns", strconv.Itoa(service.Process.Pid)},
		{"addr", "add", doorServerIP + "/24", "dev", "dsrv"},
		{"link", "set", "dsrv", "up"},
	} {
		if err := doorIP(args...); err != nil {
			skip("this host does not let a test join two network namespaces: %v", err)
			return
		}
	}
	if err := os.WriteFile(filepath.Join(lab, "net-ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !doorWait(filepath.Join(lab, "service-ready"), 30*time.Second) {
		why, _ := os.ReadFile(filepath.Join(lab, "service-error"))
		t.Fatalf("the service did not start on its host: %s", why)
	}
	seenLines := func() []string {
		raw, _ := os.ReadFile(filepath.Join(lab, "seen.log"))
		if strings.TrimSpace(string(raw)) == "" {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}

	// The server as the product wires it, with the real runner.
	runner := &doorRunner{Runner: NewProcRunner()}
	vault := newFakeVault()
	grants := &fakeSecretGrants{by: map[model.ID][]GrantedSecret{}}
	m, _, tenant, _ := newRuntimeHarnessAt(t, filepath.Join(lab, "engine.db"), WithRunner(runner), WithCredentialSource(staticCred()),
		WithProviderSecretVault(vault), WithSessionSecretGrants(grants))
	// The engine's own log, at its most detailed, goes to this stage's output, which the parent
	// searches for every form of the value (the issue's «no output, transcript, log or ledger»).
	// The harness wires no logger (no Init), so without this the module would log nowhere and
	// that search would prove nothing about the log.
	m.log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	vault.values[tenant.String()+"|env/facturas"] = grantedCanary
	ivan := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	luis := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	granted := GrantedSecret{ID: facturas.ID, Secret: "env/facturas", Env: "FACTURAS_TOKEN", Host: doorServiceAddress}
	grants.set(ivan, granted)
	profile := keyRuntimeTestProfile(t, m, tenant)
	launch := func(p auth.Principal) (runDTO, LaunchSpec, *liveRun) {
		t.Helper()
		dto, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
			Actor: p.Actor(), ActorKind: p.ActorKind(), ProviderProfileRef: profile,
			asks: callerAsks{secretEnv: func() bool { return false }, attachesSecrets: func() bool { return false }, grantedSecrets: m.askGrantedSecrets(tenant, p)}})
		if err != nil {
			t.Fatalf("a launch by a person who is not an administrator: %v", err)
		}
		live, ok := m.rt.getLive(tenant, dto.RunRef)
		if !ok {
			t.Fatal("expected a live run")
		}
		return dto, runner.last(), live
	}
	shown := func(live *liveRun) string {
		var out strings.Builder
		for _, f := range live.ring.readFrom(0).frames {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		return out.String()
	}
	stop := func(spec LaunchSpec, ref string, p auth.Principal) {
		t.Helper()
		_ = os.WriteFile(filepath.Join(spec.Dir, "done"), nil, 0o600)
		if _, err := m.stopRun(ctx, tenant, ref, p.Actor(), p.ActorKind()); err != nil {
			t.Fatal(err)
		}
	}

	// Engineer step 3: Ivan's agent fetches a document from facturas. Ivan configured nothing.
	start := time.Now()
	dto, spec, live := launch(ivan)
	proxySocket := runner.proxySocket(t)
	if _, err := os.Stat(proxySocket); err != nil {
		t.Fatalf("the session's proxy socket is not where the bridge's folder says: %v", err)
	}
	standIn := doorSpecEnv(spec, "FACTURAS_TOKEN")
	if !strings.HasPrefix(standIn, secretStandInPrefix) {
		t.Fatalf("the session's FACTURAS_TOKEN is %q, want a stand-in", standIn)
	}
	waitFor(t, "the agent's first turn", func() bool { return strings.Contains(shown(live), "first turn done") })
	note("measured: %s from the launch to the agent's first answer from the service, with this test binary as the tool (the time on a build belongs to the release's real-use verification)", time.Since(start).Round(time.Millisecond))
	out := shown(live)
	if !strings.Contains(out, "fetch: 200 invoice 2026-0042: 1,234.56 EUR") {
		t.Fatalf("the agent did not get the document from the service:\n%s", out)
	}
	if got := seenLines(); !slices.Equal(got, []string{"the token /doc/2026-0042"}) {
		t.Fatalf("the service received %q, want one request with the token the server added", got)
	}
	if !strings.Contains(out, "elsewhere: 403") {
		t.Fatalf("the stand-in sent to the session's provider was not refused:\n%s", out)
	}
	// Asked to print its environment, the agent shows the variable's name and never the
	// value: what the engine stores and shows carries neither the value nor the stand-in.
	if !strings.Contains(out, "printenv FACTURAS_TOKEN: [secret env/facturas]") || strings.Contains(out, standIn) {
		t.Fatalf("the stored output does not withhold the stand-in under the secret's name:\n%s", out)
	}
	home, config := doorSpecEnv(spec, envUserHome), doorSpecEnv(spec, "CLAUDE_CONFIG_DIR")
	// The tool's own conversation file is not the engine's to rewrite. It holds what the
	// tool saw: the stand-in, the document, and no value.
	own, err := os.ReadFile(filepath.Join(config, "projects", "door-real.jsonl"))
	if err != nil || !strings.Contains(string(own), standIn) || !strings.Contains(string(own), "invoice 2026-0042") {
		t.Fatalf("the tool's own conversation file does not hold what the tool saw (%v)", err)
	}
	// The record: the grant and the address at launch, and the first use, once.
	events := strings.Join(runEventDetails(t, m, tenant, dto.RunRef), "\n")
	binding := "FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID
	if !strings.Contains(events, "secret_grants "+binding+" (delivered through the server at "+doorServiceAddress+")") ||
		strings.Count(events, "secret_used: secret_used "+binding+" at "+doorServiceAddress) != 1 {
		t.Fatalf("the record does not hold the grant, the address and one first use:\n%s", events)
	}

	// The search (GUARDRAILS.md check 7): the session's folder, its homes, the server's
	// database, the environment and the arguments of every process of the session.
	roots := []string{spec.Dir, home, config, filepath.Dir(filepath.Join(lab, "engine.db"))}
	search := func(value string) []string {
		hits := doorSearch(value, roots, sessionTree(live.proc.PID()))
		for name, text := range map[string]string{"what the engine stored and showed": shown(live), "the record": strings.Join(runEventDetails(t, m, tenant, dto.RunRef), "\n")} {
			if form := holdsValue(text, value); form != "" {
				hits = append(hits, name+" (as "+form+")")
			}
		}
		return hits
	}
	if len(sessionTree(live.proc.PID())) < 2 {
		t.Fatalf("the search read %d processes of the session, want the tool and its helpers", len(sessionTree(live.proc.PID())))
	}
	if hits := search(grantedCanary); len(hits) != 0 {
		t.Fatalf("the value is where the session or the engine can read it: %q", hits)
	}
	// A value planted on purpose is found by the same search, so that none means none.
	planted := filepath.Join(home, "planted-on-purpose.txt")
	if err := os.WriteFile(planted, []byte("token: "+base64.StdEncoding.EncodeToString([]byte("x"+grantedCanary))), 0o600); err != nil {
		t.Fatal(err)
	}
	if hits := search(grantedCanary); len(hits) != 1 || !strings.HasPrefix(hits[0], planted) {
		t.Fatalf("the search found %q, want the one value planted on purpose", hits)
	}
	if err := os.Remove(planted); err != nil {
		t.Fatal(err)
	}

	// Step 7 and the review's point on expiry: the grant ends while the session is open.
	// The next use is refused with a sentence that says why, and reaches no service.
	again := func(n int) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(spec.Dir, "again"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		mark := fmt.Sprintf("again %d: ", n)
		waitFor(t, "the agent's next request", func() bool { return strings.Contains(shown(live), mark) })
		_, rest, _ := strings.Cut(shown(live), mark)
		return strings.SplitN(rest, `"`, 2)[0]
	}
	grants.set(ivan)
	ended := time.Now()
	if got := again(1); !strings.HasPrefix(got, "403 env/facturas is no longer granted to the person who started this session") {
		t.Fatalf("the use after the grant ended answers %q, want 403 with the sentence", got)
	}
	note("measured: %s from the grant ended to the next use refused, the agent asking at once", time.Since(ended).Round(time.Millisecond))
	if got := seenLines(); len(got) != 1 {
		t.Fatalf("a use after the grant ended reached the service: %q", got)
	}
	// Step 5: granted again, and IT replaces the token in one place. The same session, with
	// the same stand-in, is served the new value at its next request.
	grants.set(ivan, granted)
	vault.mu.Lock()
	vault.values[tenant.String()+"|env/facturas"] = doorReplacedToken
	vault.mu.Unlock()
	if got := again(2); !strings.HasPrefix(got, "200 invoice 2026-0042") {
		t.Fatalf("the use after the token was replaced answers %q, want the document", got)
	}
	if got := seenLines(); !slices.Equal(got, []string{"the token /doc/2026-0042", "the replaced token /doc/2026-0042"}) {
		t.Fatalf("the service received %q, want the token, then the replaced one", got)
	}
	for _, value := range []string{grantedCanary, doorReplacedToken} {
		if hits := search(value); len(hits) != 0 {
			t.Fatalf("after the replacement a value is where the session or the engine can read it: %q", hits)
		}
	}
	if events := strings.Join(runEventDetails(t, m, tenant, dto.RunRef), "\n"); strings.Count(events, "secret_refused: secret_refused "+binding+" at "+doorServiceAddress+": no longer granted") != 1 {
		t.Fatalf("the refused use is not in the record once:\n%s", events)
	}

	// Refusal E-R1: Luis was granted nothing. His session holds no variable and his agent
	// gets no document, also with Ivan's stand-in copied out by hand.
	runner.mu.Lock()
	runner.extra = []EnvVar{{Name: doorCopiedEnv, Value: standIn}}
	runner.mu.Unlock()
	before := len(seenLines())
	other, otherSpec, otherLive := launch(luis)
	if _, has := specEnvValue(otherSpec, "FACTURAS_TOKEN"); has || doorOf(otherSpec) != nil || len(other.SecretGrants) != 0 {
		t.Fatal("a colleague's session holds the variable, an entry or a binding")
	}
	waitFor(t, "the colleague's first turn", func() bool { return strings.Contains(shown(otherLive), "first turn done") })
	colleague := shown(otherLive)
	if strings.Contains(colleague, "invoice") || !strings.Contains(colleague, "printenv FACTURAS_TOKEN: \\n") {
		t.Fatalf("a colleague's agent got a document, or its session holds the variable:\n%s", colleague)
	}
	for _, line := range seenLines()[before:] {
		if strings.HasPrefix(line, "the token") || strings.HasPrefix(line, "the replaced token") {
			t.Fatalf("the service answered a colleague's session with the token: %q", line)
		}
	}
	stop(otherSpec, other.RunRef, luis)

	// After Ivan's session ends, no file of it holds a token, and its stand-in gets nothing
	// (GUARDRAILS.md check 28, «after the run ended»).
	stop(spec, dto.RunRef, ivan)
	for _, value := range []string{grantedCanary, doorReplacedToken} {
		if hits := doorSearch(value, roots, nil); len(hits) != 0 {
			t.Fatalf("after the session ended a file holds a value: %q", hits)
		}
	}
	before = len(seenLines())
	// What is left of the session's path: its proxy is gone with its socket, so the
	// stand-in sent there gets no answer.
	if _, err := os.Stat(proxySocket); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("after the session ended its proxy's socket is still there: %v", err)
	}
	viaProxy := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		Proxy: func(*http.Request) (*url.URL, error) { return &url.URL{Scheme: "http", Host: "proxy"}, nil },
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return unixsock.Dial(ctx, proxySocket)
		}}}
	sendStandIn := func(client *http.Client) (int, error) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, doorServiceAddress+"/doc/2026-0042", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+standIn)
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.StatusCode, nil
	}
	if code, err := sendStandIn(viaProxy); err == nil {
		t.Fatalf("the stand-in sent to the ended session's proxy got an answer: %d", code)
	}
	// From outside the session's proxy: sent from the server's own network straight to the
	// service, the stand-in is not the token, and the service gives no document.
	direct := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: nil}}
	if code, err := sendStandIn(direct); err != nil || code != http.StatusUnauthorized {
		t.Fatalf("the stand-in sent to the service from outside the session's proxy = %d %v, want the service's 401", code, err)
	}
	// Copied into a new session of Ivan's own, whose proxy holds a stand-in of its own: the
	// old one is not the new one, is forwarded as it is, and gets no document.
	runner.mu.Lock()
	runner.extra = []EnvVar{{Name: doorCopiedEnv, Value: standIn}}
	runner.mu.Unlock()
	next, nextSpec, nextLive := launch(ivan)
	if fresh := doorSpecEnv(nextSpec, "FACTURAS_TOKEN"); fresh == standIn || !strings.HasPrefix(fresh, secretStandInPrefix) {
		t.Fatal("Ivan's next session holds the stand-in of the session that ended")
	}
	waitFor(t, "the first turn of Ivan's next session", func() bool { return strings.Contains(shown(nextLive), "first turn done") })
	if out := shown(nextLive); !strings.Contains(out, "fetch: 200 invoice 2026-0042") || !strings.Contains(out, "copied: 401 unknown token") {
		t.Fatalf("in Ivan's next session the old stand-in got a document, or the new one none:\n%s", out)
	}
	stop(nextSpec, next.RunRef, ivan)
	if got := seenLines()[before:]; !slices.Equal(got, []string{"a stand-in /doc/2026-0042", "the replaced token /doc/2026-0042", "a stand-in /doc/2026-0042"}) {
		t.Fatalf("after the session ended the service received %q, want the old stand-in (from outside), the next session's own use with the token as replaced, and the old stand-in from that session", got)
	}
}

// A CONTAINER SESSION USES A GRANTED SECRET THE SAME WAY.
//
// A container session behind the session proxy reaches its bound endpoints, and every HTTP(S)
// destination its proxy variables send there, through the relay to the engine's proxy over a
// mounted socket. The stand-in
// reaches it as every explicit variable of a container does, in the container's
// environment, and the door stays in the engine. This runs the product's launch for the
// person the secret was granted to, takes the environment and the network policy it built,
// with the proxy's live entry, and starts them in a real container with the product's
// container runner. `facturas` is a second container on a network with addresses of its
// own, so for the server it is another host, with a certificate from the lab's authority.
//
// It needs a container runtime whose containers the host reaches by address (Docker's
// bridge; a rootless runtime's are not reachable, and the test skips and says so).
// OLIVARES_TEST_CONTAINER_RUNTIME names the runtime, as for the other real container tests.

const (
	doorContainerStage     = "container-server"
	doorContainerTestName  = "TestRealContainerSessionUsesAGrantedSecret"
	doorContainerSubnet    = "10.98.77.0/24"
	doorContainerServiceIP = "10.98.77.2"
	doorContainerAddress   = "https://10.98.77.2:8443"
)

func TestRealContainerSessionUsesAGrantedSecret(t *testing.T) {
	if os.Getenv(doorStageEnv) == doorContainerStage {
		doorContainerServerStage(t)
		return
	}
	runtime := os.Getenv("OLIVARES_TEST_CONTAINER_RUNTIME")
	if runtime == "" {
		t.Skip("OLIVARES_TEST_CONTAINER_RUNTIME is not set")
	}
	if _, err := exec.LookPath(runtime); err != nil {
		t.Fatal(err)
	}
	image := os.Getenv("OLIVARES_TEST_CONTAINER_IMAGE")
	if image == "" {
		image = "docker.io/library/debian:13-slim"
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lab := t.TempDir()
	writeDoorLabPKI(t, lab, doorContainerServiceIP)
	cli := func(args ...string) (string, error) {
		out, err := exec.Command(runtime, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	network, service := "olivares-test-door-"+suffix, "olivares-test-facturas-"+suffix
	if out, err := cli("network", "create", "--subnet", doorContainerSubnet, network); err != nil {
		t.Skipf("this runtime gives a test no network with addresses of its own: %v: %s", err, out)
	}
	t.Cleanup(func() { _, _ = cli("network", "rm", network) })
	if out, err := cli("run", "-d", "--rm", "--name", service, "--network", network, "--ip", doorContainerServiceIP,
		"-v", lab+":"+lab, "-v", program+":"+program+":ro",
		"-e", doorStageEnv+"=service", "-e", doorLabEnv+"="+lab, "-e", doorListenEnv+"=0.0.0.0:8443",
		image, program, "-test.run=^"+doorTestName+"$"); err != nil {
		t.Fatalf("the service's container did not start: %v: %s", err, out)
	}
	t.Cleanup(func() { _, _ = cli("rm", "-f", service) })
	if !doorWait(filepath.Join(lab, "service-ready"), time.Minute) {
		logs, _ := cli("logs", service)
		why, _ := os.ReadFile(filepath.Join(lab, "service-error"))
		t.Fatalf("the service did not start in its container: %s %s", why, logs)
	}
	if conn, err := net.DialTimeout("tcp", doorContainerServiceIP+":8443", 3*time.Second); err != nil {
		t.Skipf("the host does not reach a container by its address with this runtime (%v), so the service cannot stand on another host here", err)
	} else {
		_ = conn.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// The server, in a child that trusts the lab's authority (Go reads its roots once).
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+doorContainerTestName+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), doorStageEnv+"="+doorContainerStage, doorLabEnv+"="+lab,
		"SSL_CERT_FILE="+filepath.Join(lab, "ca.pem"), "SSL_CERT_DIR="+filepath.Join(lab, "no-other-authorities"))
	output, err := cmd.CombinedOutput()
	text := string(output)
	if form := holdsValue(text, grantedCanary); form != "" {
		t.Fatalf("the server stage's own output carries the value (as %s)", form)
	}
	for _, line := range strings.Split(text, "\n") {
		if note, ok := strings.CutPrefix(strings.TrimSpace(line), doorNoteMark); ok {
			t.Log(note)
		}
	}
	if err != nil || !strings.Contains(text, "--- PASS: "+doorContainerTestName) {
		t.Fatalf("the server stage: %v\n%s", err, text)
	}
}

// doorContainerServerStage is the server for the container session: the product's launch
// builds the session's environment and network policy, and the product's container runner
// starts them.
func doorContainerServerStage(t *testing.T) {
	lab, runtime := os.Getenv(doorLabEnv), os.Getenv("OLIVARES_TEST_CONTAINER_RUNTIME")
	image := os.Getenv("OLIVARES_TEST_CONTAINER_IMAGE")
	if image == "" {
		image = "docker.io/library/debian:13-slim"
	}
	note := func(format string, args ...any) { fmt.Printf(doorNoteMark+format+"\n", args...) }
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	// The product's launch for Ivan, with a runner that starts nothing: what it built.
	built := &fakeRunner{}
	vault := newFakeVault()
	grants := &fakeSecretGrants{by: map[model.ID][]GrantedSecret{}}
	m, _, tenant, _ := newRuntimeHarnessAt(t, filepath.Join(lab, "engine.db"), WithRunner(built), WithCredentialSource(staticCred()),
		WithProviderSecretVault(vault), WithSessionSecretGrants(grants))
	vault.values[tenant.String()+"|env/facturas"] = grantedCanary
	ivan := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	grants.set(ivan, GrantedSecret{ID: facturas.ID, Secret: "env/facturas", Env: "FACTURAS_TOKEN", Host: doorContainerAddress})
	dto, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
		Actor: ivan.Actor(), ActorKind: ivan.ActorKind(), ProviderProfileRef: keyRuntimeTestProfile(t, m, tenant),
		asks: callerAsks{secretEnv: func() bool { return false }, attachesSecrets: func() bool { return false }, grantedSecrets: m.askGrantedSecrets(tenant, ivan)}})
	if err != nil {
		t.Fatalf("a launch by a person who is not an administrator: %v", err)
	}
	launched := built.lastSpec()
	standIn := doorSpecEnv(launched, "FACTURAS_TOKEN")
	if !strings.HasPrefix(standIn, secretStandInPrefix) || doorOf(launched) == nil {
		t.Fatalf("the launch built FACTURAS_TOKEN=%q and a proxy entry present=%v, want a stand-in and its entry", standIn, doorOf(launched) != nil)
	}
	// The same environment and policy, in a container: the proxy's entry is the launch's own.
	policy := *launched.NetworkPolicy
	policy.Providers = []string{"https://127.0.0.1:47811"} // no vendor is reached
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spec := LaunchSpec{Program: program, Args: []string{"-test.run=^" + doorTestName + "$"}, Isolation: IsolationContainer,
		NetworkPolicy: &policy, WaitDelay: time.Second,
		Env: []EnvVar{{Name: "FACTURAS_TOKEN", Value: standIn}, {Name: doorStageEnv, Value: "tool"},
			{Name: doorServiceEnv, Value: doorContainerAddress}, {Name: doorLingerEnv, Value: "8s"}}}
	start := time.Now()
	proc, err := NewContainerRunner(ContainerRuntime{Path: runtime, Image: image}).Launch(ctx, spec)
	if err != nil {
		t.Fatalf("the container session did not start: %v", err)
	}
	t.Cleanup(func() { _ = proc.Stop(context.Background()) })
	var output strings.Builder
	inspected := ""
	for frame := range proc.Output() {
		output.Write(frame.Data)
		output.WriteByte('\n')
		if inspected == "" && strings.Contains(output.String(), "first turn done") {
			note("measured: %s from the container's launch to the agent's first answer from the service, with this test binary as the tool", time.Since(start).Round(time.Millisecond))
			// While the tool stays: what the runtime itself holds for the session's container.
			ids, _ := exec.Command(runtime, "ps", "-q", "--no-trunc", "--filter", "label="+SessionContainerLabel+"=1").Output()
			for _, id := range strings.Fields(string(ids)) {
				raw, _ := exec.Command(runtime, "inspect", id).CombinedOutput()
				inspected += string(raw)
			}
		}
	}
	out := output.String()
	if !strings.Contains(out, "fetch: 200 invoice 2026-0042: 1,234.56 EUR") {
		t.Fatalf("the agent in the container did not get the document from the service:\n%s", out)
	}
	if !strings.Contains(out, "printenv FACTURAS_TOKEN: "+standIn) || !strings.Contains(out, "elsewhere: 403") {
		t.Fatalf("the container session does not hold the stand-in, or the stand-in was served at the provider:\n%s", out)
	}
	if form := holdsValue(out, grantedCanary); form != "" {
		t.Fatalf("what the container session printed carries the value (as %s)", form)
	}
	// The runtime's own record of the container: its environment and its arguments.
	if !strings.Contains(inspected, standIn) {
		t.Fatalf("the runtime's record of the session's container was not read, or does not hold the variable: %d bytes", len(inspected))
	}
	if form := holdsValue(inspected, grantedCanary); form != "" {
		t.Fatalf("the runtime's record of the container carries the value (as %s)", form)
	}
	raw, err := os.ReadFile(filepath.Join(lab, "seen.log"))
	if err != nil {
		t.Fatalf("what the service saw could not be read: %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != "the token /doc/2026-0042" {
		t.Fatalf("the service received %q, want one request with the token the server added", got)
	}
	events := strings.Join(runEventDetails(t, m, tenant, dto.RunRef), "\n")
	if strings.Count(events, "secret_used: secret_used FACTURAS_TOKEN<-env/facturas via grant "+facturas.ID+" at "+doorContainerAddress) != 1 {
		t.Fatalf("the record does not hold the first use, once:\n%s", events)
	}
}
