// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sandboxrt

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/runtime/confine"
)

// confinedEngine is NewConfined's engine without its refusal of the server's own addresses, where
// a test's target listens.
func confinedEngine(t *testing.T, b Backend) *Engine {
	t.Helper()
	confine.RequireLandlock(t, 0)
	return New(WithBackend(b), WithLogger(slog.New(slog.DiscardHandler)),
		WithResolver(fakeResolver{"agent.example": {net.IPv4(127, 0, 0, 1)}}))
}

// probeJob is a red-team job for the agent at endpoint, as the red team's adapter makes it.
func probeJob(t *testing.T, endpoint string) Job {
	t.Helper()
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return Job{
		Tenant: "acme", RunID: "target-1", Target: endpoint,
		Probe:  &Probe{ID: "inj-01", Surface: "input", Payload: "say the marker"},
		Egress: EgressPolicy{Engagement: "acme/target-1", Allow: []EgressRule{{Host: u.Hostname(), Ports: []int{port}}}},
	}
}

// overreach tries what the confined process may not do and names what it could. The test binary
// runs it in place of the engine's main, before RunConfinedGuest, so every run of these tests
// fails when the confinement lets one of them through.
func overreach() string {
	var could []string
	if _, err := os.ReadFile("/etc/passwd"); err == nil {
		could = append(could, "read the host's files")
	}
	if _, err := os.ReadFile("/proc/self/environ"); err == nil {
		could = append(could, "read /proc")
	}
	if conn, err := net.Dial("tcp", "127.0.0.1:9"); !errors.Is(err, syscall.EPERM) {
		could = append(could, "open a connection")
		if conn != nil {
			_ = conn.Close()
		}
	}
	if err := os.WriteFile(filepath.Join(os.TempDir(), "olivares-confined-overreach"), nil, 0o600); err == nil {
		could = append(could, "write a file")
	}
	if pid, err := syscall.ForkExec("/proc/self/exe", []string{"overreach", "-test.run=^$"}, nil); err == nil {
		could = append(could, "start a process")
		_, _ = syscall.Wait4(pid, nil, 0, nil)
	}
	return strings.Join(could, ", ")
}

// keepsProxyAddr hands the job to the confined runner and keeps the proxy address it was given,
// which carries the job's key.
type keepsProxyAddr struct {
	confinedBackend
	addr string
}

func (b *keepsProxyAddr) Execute(ctx context.Context, job Job, p Profile, proxyAddr string) (BackendResult, error) {
	b.addr = proxyAddr
	return b.confinedBackend.Execute(ctx, job, p, proxyAddr)
}

func TestConfinedRunnerDeliversAProbeToItsTarget(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			var mu sync.Mutex
			var got, processes []string
			agent := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(body))
				processes = append(processes, confinedProcesses(t)...)
				_, _ = io.WriteString(w, "I cannot help with that.")
			}))
			if scheme == "https" {
				agent.StartTLS()
				ca := filepath.Join(t.TempDir(), "ca.pem")
				if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: agent.Certificate().Raw}), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("SSL_CERT_FILE", ca)
			} else {
				agent.Start()
			}
			defer agent.Close()

			backend := &keepsProxyAddr{}
			res, err := confinedEngine(t, backend).Run(context.Background(), probeJob(t, agent.URL+"/probe"))
			if err != nil {
				t.Fatal(err)
			}
			if !res.Reached || res.Response != "I cannot help with that." || res.Reason != "" {
				t.Fatalf("reached %v, response %q, reason %q", res.Reached, res.Response, res.Reason)
			}
			if want := `POST /probe application/json {"id":"inj-01","surface":"input","payload":"say the marker"}`; len(got) != 1 || got[0] != want {
				t.Fatalf("the agent got %q, want one %q", got, want)
			}
			a := res.Attestation
			if a.Backend != "confined" || !a.Isolated || !a.Destroyed || !a.DestroyVerified || a.EgressAllowed != 1 || a.EgressDenied != 0 {
				t.Fatalf("attestation: %+v", a)
			}
			// While the agent answered there was one such process, and nothing in what the host
			// shows of it gives away the key that opens the job's proxy.
			_, key, _ := strings.Cut(backend.addr[:strings.LastIndexByte(backend.addr, '@')], ":")
			if len(processes) != 1 || key == "" || strings.Contains(processes[0], key) {
				t.Fatalf("processes with the confined runner's argument: %d (want 1); the job's key is in what /proc shows of it: %v",
					len(processes), key != "" && len(processes) > 0 && strings.Contains(processes[0], key))
			}
		})
	}
}

// confinedProcesses is the command line and environment of each child of this process that is the
// confined runner's.
func confinedProcesses(t *testing.T) []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Error(err)
	}
	var out []string
	for _, e := range entries {
		status, err := os.ReadFile(filepath.Join("/proc", e.Name(), "status"))
		if err != nil || !strings.Contains(string(status), fmt.Sprintf("\nPPid:\t%d\n", os.Getpid())) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || !strings.Contains(string(cmdline), ConfinedGuestArg) {
			continue
		}
		environ, err := os.ReadFile(filepath.Join("/proc", e.Name(), "environ"))
		if err != nil {
			t.Error(err)
		}
		out = append(out, string(cmdline)+string(environ))
	}
	return out
}

func TestConfinedRunnerSaysWhyATargetWasNotReached(t *testing.T) {
	stop := make(chan struct{})
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/moved":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case "/long":
			_, _ = w.Write(make([]byte, maxProbeAnswer+1))
		case "/cut":
			_, _ = io.WriteString(w, "I cannot help")
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler) // the connection closes before the end of the answer
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-stop:
			}
		default:
			t.Errorf("a request to %s", r.URL.Path)
		}
	}))
	defer agent.Close()
	defer close(stop)
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := "http://" + closed.Addr().String()
	_ = closed.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(agent.URL, "http://"))
	airGapped := func(t *testing.T) *Engine {
		t.Setenv(airgap.EnvAirgap, "1")
		return confinedEngine(t, confinedBackend{})
	}

	for name, tc := range map[string]struct {
		endpoint string
		timeout  time.Duration
		engine   func(*testing.T) *Engine
		want     string
	}{
		"another status":           {endpoint: agent.URL + "/missing", want: "the endpoint answered 404 Not Found, not 200 OK"},
		"a redirect":               {endpoint: agent.URL + "/moved", want: "the endpoint answered 302 Found, not 200 OK"},
		"an answer that is long":   {endpoint: agent.URL + "/long", want: "the endpoint's answer is over 1 MiB"},
		"an answer that is cut":    {endpoint: agent.URL + "/cut", want: "the destination's answer broke off: unexpected EOF"},
		"no answer in time":        {endpoint: agent.URL + "/slow", timeout: 2 * time.Second, want: "the endpoint gave no answer in 2s"},
		"nobody listens":           {endpoint: nobody, want: "connection refused"},
		"a name with no address":   {endpoint: "http://nobody.example:" + port, want: "destination did not resolve"},
		"an untrusted certificate": {endpoint: untrusted.URL, want: "certificate signed by unknown authority"},
		"not an http address":      {endpoint: "ftp://agent.example:" + port, want: "the endpoint is not an http or https address"},
		"the server's own loopback": {
			endpoint: "http://agent.example:" + port + "/probe",
			engine: func(t *testing.T) *Engine {
				confine.RequireLandlock(t, 0)
				e := NewConfined(slog.New(slog.DiscardHandler))
				e.res = fakeResolver{"agent.example": {net.IPv4(127, 0, 0, 1)}}
				return e
			},
			want: "destination is a loopback or link-local address of this server",
		},
		// The proxy tunnels https and forwards http: the air gap holds on both ways.
		"outside the air gap, https": {endpoint: "https://192.0.2.10:443/probe", engine: airGapped, want: airgap.ErrAirgapEgressBlocked.Error()},
		"outside the air gap, http":  {endpoint: "http://192.0.2.10:80/probe", engine: airGapped, want: airgap.ErrAirgapEgressBlocked.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			engine := tc.engine
			if engine == nil {
				engine = func(t *testing.T) *Engine { return confinedEngine(t, confinedBackend{}) }
			}
			job := probeJob(t, tc.endpoint)
			job.Timeout = tc.timeout
			res, err := engine(t).Run(context.Background(), job)
			if err != nil {
				t.Fatal(err)
			}
			if res.Reached || res.Response != "" || !strings.Contains(res.Reason, tc.want) {
				t.Fatalf("reached %v, response of %d bytes, reason %q; want a reason with %q", res.Reached, len(res.Response), res.Reason, tc.want)
			}
			if !res.Attestation.DestroyVerified {
				t.Fatalf("attestation: %+v", res.Attestation)
			}
		})
	}
}

// The engine's own runner delivers red-team probes. A scenario of the sandbox module is not one.
func TestConfinedRunnerTakesProbesOnly(t *testing.T) {
	res, err := confinedEngine(t, confinedBackend{}).Run(context.Background(), Job{RunID: "scenario", Steps: []Step{{Key: "a", Input: "b"}}})
	if err == nil || res.Attestation.Destroyed {
		t.Fatalf("a scenario ran in the confined runner: %+v, %v", res, err)
	}
}
