// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// THE SECRET DOOR OF A SESSION HELD TO NO HOST, IN THE LAB'S SHAPE (COURSE.md journey 9,
// Engineer step 3, on a vendor's own login whose inference goes through this server's gateway).
//
// The lab of TestRealGrantedSecretStaysOutOfTheSession, with one difference: the engine routes
// Claude Code's inference through its gateway and Ivan's session runs on the tool's own sign-in,
// so the session is held to no host: a namespace of its own behind the session proxy,
// the gateway its one declared endpoint, the organization's network reached as it is, never this
// server's own addresses. The product's real runner and confinement start it. The agent's tool
// fetches the document through the proxy its environment names and trusts the file its
// environment names, both from inside its confinement; an address of this server itself that the
// policy does not declare is refused. Its environment, files, processes, the tool's own
// conversation file, what the engine stored and showed, and the record hold the value in no
// form; a value planted on purpose is found by the same search. Luis, granted nothing, starts the
// same kind of session: it holds no stand-in. On a host that does not confine, neither starts:
// a session's network boundary needs the confinement helper, and a session never has this
// server's network instead.

const (
	gatewayDoorTestName = "TestRealGrantedSecretReachesAnOwnLoginGatewaySession"
	// doorOpenEnv names an address the tool asks with no credential: one the session's policy
	// does not declare, on this server itself.
	doorOpenEnv = "OLIVARES_TEST_DOOR_OPEN"
	// doorOpenPort is where the server's own address would answer that request.
	doorOpenPort = "18080"
	// doorUnconfinedEnv runs the server stage's sessions with no confinement.
	doorUnconfinedEnv = "OLIVARES_TEST_DOOR_UNCONFINED"
	// doorPeekEnv names a process of another session whose environment the tool tries to read;
	// doorForeignProxyEnv names another session's proxy, which the tool asks with the stand-in
	// doorCopiedEnv holds.
	doorPeekEnv         = "OLIVARES_TEST_DOOR_PEEK"
	doorForeignProxyEnv = "OLIVARES_TEST_DOOR_FOREIGN_PROXY"
)

func TestRealGrantedSecretReachesAnOwnLoginGatewaySession(t *testing.T) {
	if os.Getenv(doorStageEnv) == "gateway-server" {
		gatewayDoorServerStage(t)
		return
	}
	confine.RequireLandlock(t, 0)
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("joining the server to a service on another host needs the ip command (iproute2) here")
	}
	// The same journey with the sessions confined, and on a host that does not confine them.
	for _, unconfined := range []bool{false, true} {
		name := "confined"
		if unconfined {
			name = "unconfined"
		}
		t.Run(name, func(t *testing.T) { runGatewayDoorLab(t, unconfined) })
	}
}

func runGatewayDoorLab(t *testing.T, unconfined bool) {
	lab := t.TempDir()
	writeDoorLabPKI(t, lab, doorServiceIP)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+gatewayDoorTestName+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), doorStageEnv+"=gateway-server", doorLabEnv+"="+lab,
		"SSL_CERT_FILE="+filepath.Join(lab, "ca.pem"), "SSL_CERT_DIR="+filepath.Join(lab, "no-other-authorities"))
	if unconfined {
		cmd.Env = append(cmd.Env, doorUnconfinedEnv+"=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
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
	if _, reason, skipped := strings.Cut(text, doorSkipMark); skipped {
		confine.RequireConfined(t, fmt.Errorf("%s", strings.SplitN(reason, "\n", 2)[0]))
	}
	if err != nil && !strings.Contains(text, "=== RUN") {
		confine.RequireConfined(t, fmt.Errorf("user and network namespace refused: %w", err))
	}
	if err != nil || !strings.Contains(text, "--- PASS: "+gatewayDoorTestName) {
		t.Fatalf("the server stage: %v\n%s", err, text)
	}
}

func gatewayDoorServerStage(t *testing.T) {
	lab := os.Getenv(doorLabEnv)
	skip := func(format string, args ...any) { fmt.Printf(doorSkipMark+format+"\n", args...) }
	if err := doorIP("link", "set", "lo", "up"); err != nil {
		skip("this host gives a test no network of its own: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	// The service and the tool are the stages of the lab's own test.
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
		{"link", "add", "dsrv", "type", "veth", "peer", "name", "dsvc", "netns", fmt.Sprint(service.Process.Pid)},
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
	// An address of this server that no policy declares: the session does not reach it,
	// grant or not.
	open, err := net.Listen("tcp", net.JoinHostPort(doorServerIP, doorOpenPort))
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	go func() {
		_ = http.Serve(open, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintln(w, "an address no policy declares")
		}))
	}()

	// The server as the product wires it, with the real runner and Claude Code's inference
	// routed through this engine's gateway.
	runner := &doorRunner{Runner: NewProcRunner(), extra: []EnvVar{{Name: doorOpenEnv, Value: "http://" + net.JoinHostPort(doorServerIP, doorOpenPort) + "/"}},
		unconfined: os.Getenv(doorUnconfinedEnv) != ""}
	vault := newFakeVault()
	grants := &fakeSecretGrants{by: map[model.ID][]GrantedSecret{}}
	m, _, tenant, _ := newRuntimeHarnessAt(t, filepath.Join(lab, "engine.db"), WithRunner(runner), WithCredentialSource(staticCred()),
		WithProviderSecretVault(vault), WithSessionSecretGrants(grants), WithInferenceBaseURL("http://127.0.0.1:9/"))
	vault.values[tenant.String()+"|env/facturas"] = grantedCanary
	ivan := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	luis := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	grants.set(ivan, GrantedSecret{ID: facturas.ID, Secret: "env/facturas", Env: "FACTURAS_TOKEN", Host: doorServiceAddress})
	// The tool's own sign-in: a profile with no provider record.
	profile := ensureRuntimeTestProfileRef(t, m, tenant)
	launch := func(p auth.Principal) (runDTO, LaunchSpec, *liveRun) {
		t.Helper()
		dto, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
			Actor: p.Actor(), ActorKind: p.ActorKind(), ProviderProfileRef: profile,
			asks: callerAsks{secretEnv: func() bool { return false }, attachesSecrets: func() bool { return false }, grantedSecrets: m.askGrantedSecrets(tenant, p)}})
		if err != nil {
			t.Fatalf("a launch on the tool's own sign-in by a person who is not an administrator: %v", err)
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

	if runner.unconfined {
		// A host that cannot confine starts no session held to no host: its network boundary
		// needs the confinement helper, and the session never gets this server's network instead.
		for _, p := range []auth.Principal{ivan, luis} {
			_, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
				Actor: p.Actor(), ActorKind: p.ActorKind(), ProviderProfileRef: profile,
				asks: callerAsks{secretEnv: func() bool { return false }, attachesSecrets: func() bool { return false }, grantedSecrets: m.askGrantedSecrets(tenant, p)}})
			if err == nil || !strings.Contains(err.Error(), "confinement helper") {
				t.Fatalf("a session on a host that does not confine: %v; want it refused, naming the confinement helper", err)
			}
		}
		if got := seenLines(); len(got) != 0 {
			t.Fatalf("a refused session reached the service: %q", got)
		}
		return
	}
	dto, spec, live := launch(ivan)
	if np := spec.NetworkPolicy; np == nil || !np.Open || np.PassThrough || len(np.Secrets) != 1 || spec.Confinement == nil {
		t.Fatalf("Ivan's session is not held to no host behind the session proxy, confined, with its one door (a policy: %t, confined: %t)", np != nil, spec.Confinement != nil)
	}
	standIn := doorSpecEnv(spec, "FACTURAS_TOKEN")
	if !strings.HasPrefix(standIn, secretStandInPrefix) {
		t.Fatalf("the session's FACTURAS_TOKEN is %q, want a stand-in", standIn)
	}
	waitFor(t, "the agent's first turn", func() bool { return strings.Contains(shown(live), "first turn done") })
	out := shown(live)
	if !strings.Contains(out, "fetch: 200 invoice 2026-0042: 1,234.56 EUR") {
		t.Fatalf("the agent did not get the document through the session proxy:\n%s", out)
	}
	if got := seenLines(); !slices.Equal(got, []string{"the token /doc/2026-0042"}) {
		t.Fatalf("the service received %q, want one request with the token the server added", got)
	}
	if !strings.Contains(out, "open: 403 session destination denied") || strings.Contains(out, "an address no policy declares") {
		t.Fatalf("the session reached an address of this server itself that its policy does not declare:\n%s", out)
	}
	if !strings.Contains(out, "printenv FACTURAS_TOKEN: [secret env/facturas]") || strings.Contains(out, standIn) {
		t.Fatalf("the stored output does not withhold the stand-in under the secret's name:\n%s", out)
	}
	home, config := doorSpecEnv(spec, envUserHome), doorSpecEnv(spec, "CLAUDE_CONFIG_DIR")
	own, err := os.ReadFile(filepath.Join(config, "projects", "door-real.jsonl"))
	if err != nil || !strings.Contains(string(own), standIn) || !strings.Contains(string(own), "invoice 2026-0042") {
		t.Fatalf("the tool's own conversation file does not hold what the tool saw (%v)", err)
	}
	binding := "FACTURAS_TOKEN<-env/facturas via grant " + facturas.ID
	if events := strings.Join(runEventDetails(t, m, tenant, dto.RunRef), "\n"); !strings.Contains(events, "secret_grants "+binding+" (delivered through the server at "+doorServiceAddress+")") ||
		strings.Count(events, "secret_used: secret_used "+binding+" at "+doorServiceAddress) != 1 {
		t.Fatalf("the record does not hold the grant, the address and one first use:\n%s", events)
	}

	// What any other process of this server's user can read of Ivan's session, confined or not:
	// the environment and the arguments of every process of the session. Nothing there lets a
	// process that is not the session's have Ivan's secret added: the proxy its environment
	// names refuses it, whatever it presents.
	var proxies []string
	for _, pid := range sessionTree(live.proc.PID()) {
		environ, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		for _, kv := range strings.Split(string(environ)+"\x00"+string(cmdline), "\x00") {
			if v, ok := strings.CutPrefix(kv, "HTTPS_PROXY="); ok && !slices.Contains(proxies, v) {
				proxies = append(proxies, v)
			}
		}
	}
	if len(proxies) == 0 {
		t.Fatal("no process of Ivan's session names its proxy")
	}
	for _, via := range proxies {
		if status := doorFetchVia(via, doorServiceAddress+"/doc/2026-0042", standIn); status == http.StatusOK || len(seenLines()) != 1 {
			t.Fatalf("a process that is not Ivan's session had his secret added through his proxy (status %d)", status)
		}
		if u, err := url.Parse(via); err != nil || u.User != nil {
			t.Fatal("the session's environment names its proxy with a credential in it")
		}
	}
	// Luis, granted nothing, runs a session at the same time and is given Ivan's proxy and
	// stand-in: his session cannot use them, and confined it cannot read Ivan's environment.
	runner.mu.Lock()
	runner.extra = append(runner.extra, EnvVar{Name: doorPeekEnv, Value: fmt.Sprint(live.proc.PID())},
		EnvVar{Name: doorForeignProxyEnv, Value: proxies[0]}, EnvVar{Name: doorCopiedEnv, Value: standIn})
	runner.mu.Unlock()
	other, otherSpec, otherLive := launch(luis)
	waitFor(t, "Luis's first turn", func() bool { return strings.Contains(shown(otherLive), "first turn done") })
	luisOut := shown(otherLive)
	if strings.Contains(luisOut, "foreign: 200") || len(seenLines()) != 1 {
		t.Fatalf("Luis's session had Ivan's secret added through Ivan's proxy:\n%s", luisOut)
	}
	if !runner.unconfined && !strings.Contains(luisOut, "peek: unreadable") {
		t.Fatalf("Luis's confined session read the environment of Ivan's:\n%s", luisOut)
	}
	runner.mu.Lock()
	runner.extra = runner.extra[:1]
	runner.mu.Unlock()
	stop(otherSpec, other.RunRef, luis)

	// The search: the session's folder, its homes, the server's database, the environment and
	// the arguments of every process of the session, what the engine showed and the record.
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
	if hits := search(grantedCanary); len(hits) != 0 {
		t.Fatalf("the value is where the session or the engine can read it: %q", hits)
	}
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
	stop(spec, dto.RunRef, ivan)

	// Luis was granted nothing: his session on the same sign-in holds no stand-in and is held to
	// no host, as Ivan's, with no door.
	other, otherSpec, otherLive = launch(luis)
	if _, has := specEnvValue(otherSpec, "FACTURAS_TOKEN"); has || otherSpec.NetworkPolicy == nil || !otherSpec.NetworkPolicy.Open ||
		len(otherSpec.NetworkPolicy.Secrets) != 0 || len(other.SecretGrants) != 0 {
		t.Fatalf("a colleague's session holds the variable, a binding or a door, or is not held to no host (a policy: %t)", otherSpec.NetworkPolicy != nil)
	}
	waitFor(t, "the colleague's first turn", func() bool { return strings.Contains(shown(otherLive), "first turn done") })
	if got := seenLines(); len(got) != 1 {
		t.Fatalf("the colleague's request reached the service with a token: %q", got)
	}
	stop(otherSpec, other.RunRef, luis)
}
