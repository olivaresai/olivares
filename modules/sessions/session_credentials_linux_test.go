// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A managed credential's helper, through the boundary every session really gets: its network
// namespace, its socket filter, Landlock and the session proxy. The Business build proves its own
// helpers (ssh, psql, curl) on top of this; here a stand-in broker holds the seam to its promise.

const (
	helperRoleEnv   = "OLIVARES_TEST_HELPER_ROLE" // "session" or "outsider": this process is a child of the test
	helperRawEnv    = "OLIVARES_CREDENTIAL_RAW"
	helperURLEnv    = "OLIVARES_CREDENTIAL_API_URL"
	helperFileEnv   = "PGSERVICEFILE"
	helperServerEnv = "OLIVARES_TEST_HELPER_SERVER" // a listener of this server's own loopback
)

// listeningBroker is a broker with two helpers on the listeners the launch gives it: one that
// speaks first and then echoes lines, as ssh and a database do, and one that speaks HTTP.
type listeningBroker struct {
	dir string
	// taken counts the connections the helpers were handed.
	taken atomic.Int32
	// raw is the first helper's connection of the session, for the test to end.
	raw chan net.Conn
}

func (b *listeningBroker) BrokerSessionCredentials(_ context.Context, req CredentialBrokerRequest) (BrokeredCredentials, error) {
	raw, err := req.Listen()
	if err != nil {
		return BrokeredCredentials{}, err
	}
	api, err := req.Listen()
	if err != nil {
		return BrokeredCredentials{}, err
	}
	service := filepath.Join(b.dir, "pg_service.conf")
	if err := os.WriteFile(service, []byte("a file of this session's helper"), 0o600); err != nil {
		return BrokeredCredentials{}, err
	}
	go func() {
		for {
			c, err := raw.Accept()
			if err != nil {
				return
			}
			b.taken.Add(1)
			go func() {
				_, _ = io.WriteString(c, "helper speaks first\n")
				lines := bufio.NewReader(c)
				if line, err := lines.ReadString('\n'); err == nil {
					_, _ = io.WriteString(c, "echo "+line)
				}
				b.raw <- c
			}()
		}
	}()
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b.taken.Add(1)
		_, _ = io.WriteString(w, "helper answers")
	})}
	go func() { _ = server.Serve(api) }()
	return BrokeredCredentials{
		Env: []EnvVar{{Name: helperRawEnv, Value: raw.Addr().String()}, {Name: helperURLEnv, Value: "http://" + api.Addr().String() + "/"},
			{Name: helperFileEnv, Value: service}},
		Read:    []string{service},
		Release: func() { _ = raw.Close(); _ = server.Close() },
	}, nil
}

func TestCredentials_AHelperIsReachedThroughTheRealBoundaryAndByItsSessionAlone(t *testing.T) {
	if role := os.Getenv(helperRoleEnv); role != "" {
		runHelperChild(t, role)
		return
	}
	confine.RequireLandlock(t, 0)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var serverHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { serverHits.Add(1) }))
	defer server.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer provider.Close()
	for name, policy := range map[string]egress.Policy{
		"held to its provider": {Providers: []string{provider.URL}},
		"held to no host":      {Open: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			m, tenant, _, _ := credentialHarness(t)
			broker := &listeningBroker{dir: t.TempDir(), raw: make(chan net.Conn, 1)}
			m.CredentialBroker = broker
			// child is a process of the test's own program in a folder of its own, as a session's tool.
			child := func(role string, network *egress.Policy, env ...EnvVar) LaunchSpec {
				folder := t.TempDir()
				return LaunchSpec{
					Program: self, Args: []string{"-test.run=^TestCredentials_AHelperIsReachedThroughTheRealBoundaryAndByItsSessionAlone$"}, Dir: folder,
					Confinement: &confine.Policy{ReadWrite: []string{folder}}, ConfinementRequired: true, NetworkPolicy: network,
					Env: append([]EnvVar{{Name: helperRoleEnv, Value: role}, {Name: helperServerEnv, Value: server.Listener.Addr().String()}}, env...),
				}
			}
			run := policy
			spec := child("session", &run)
			p := credentialParams(true)
			if err := m.configureCredentials(ctx, ctx, tenant, "run-real", &p, &spec); err != nil {
				t.Fatalf("the credential was refused to a session %s: %v", name, err)
			}
			session, err := NewProcRunner().Launch(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			var said strings.Builder
			ready := make(chan bool, 1)
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				for frame := range session.Output() {
					said.Write(frame.Data)
					said.WriteByte('\n')
					if strings.Contains(string(frame.Data), "helper=held") {
						ready <- true
					}
				}
				ready <- false
			}()
			if !<-ready {
				<-ended
				code, err := session.Wait()
				t.Fatalf("the session did not get to its helper (exit %d, %v):\n%s", code, err, said.String())
			}
			taken := broker.taken.Load()

			// While the session holds its helper, nobody else reaches it: not this server's own
			// processes, at an address it has nothing at, not the engine's preview of the session's
			// ports, and not another session or a companion of this one, at the same address.
			raw, _ := specEnvValue(spec, helperRawEnv)
			api, _ := specEnvValue(spec, helperURLEnv)
			if c, err := net.DialTimeout("tcp", raw, 5*time.Second); err == nil {
				_ = c.Close()
			}
			if resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}).Get(api); err == nil {
				_ = resp.Body.Close()
			}
			preview, err := egress.DialPreview(ctx, session.(*procProcess).previewSocket, raw)
			if err != nil {
				t.Fatalf("the session has no preview relay: %v", err)
			}
			_ = preview.SetDeadline(time.Now().Add(testHangBound))
			if line, _ := bufio.NewReader(preview).ReadString('\n'); line != "" {
				t.Errorf("the preview of the session's ports read its helper: %q", line)
			}
			_ = preview.Close()
			another := policy
			for who, network := range map[string]*egress.Policy{"another session": &another, "a companion of the session": companionSpec(spec).NetworkPolicy} {
				outsider, err := NewProcRunner().Launch(ctx, child("outsider", network, EnvVar{Name: helperRawEnv, Value: raw}, EnvVar{Name: helperURLEnv, Value: api}))
				if err != nil {
					t.Fatalf("%s: %v", who, err)
				}
				var out strings.Builder
				for frame := range outsider.Output() {
					out.Write(frame.Data)
					out.WriteByte('\n')
				}
				if code, err := outsider.Wait(); err != nil || code != 0 || !strings.Contains(out.String(), "outsider=done") {
					t.Errorf("%s (exit %d, %v):\n%s", who, code, err, out.String())
				}
			}
			if n := broker.taken.Load(); n != taken {
				t.Errorf("a helper of the session took %d connections that are not the session's", n-taken)
			}

			// What the engine ends, ends in the session.
			_ = (<-broker.raw).Close()
			<-ended
			if code, err := session.Wait(); err != nil || code != 0 || !strings.Contains(said.String(), "helper=ended") {
				t.Fatalf("the session (exit %d, %v):\n%s", code, err, said.String())
			}
			if n := serverHits.Load(); n != 0 {
				t.Fatalf("this server's own loopback was reached %d times", n)
			}
		})
	}
}

// runHelperChild is the child's side. A session reaches its helpers directly and through its
// proxy, reads the file it was given, and holds a connection until the engine ends it; an outsider,
// given the same addresses, reaches neither. Neither of them opens a unix socket or reaches this
// server's loopback: a helper opens nothing else.
func runHelperChild(t *testing.T, role string) {
	proxyURL, err := url.Parse(os.Getenv("HTTP_PROXY"))
	if err != nil || proxyURL.Host == "" {
		t.Fatal("no session proxy: the child is not in a network boundary")
	}
	raw, api := os.Getenv(helperRawEnv), os.Getenv(helperURLEnv)
	proxied := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 30 * time.Second}
	direct := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}
	ask := func(client *http.Client, target string) string {
		resp, err := client.Get(target)
		if err != nil {
			return "refused"
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode != http.StatusOK {
			return fmt.Sprintf("status %d", resp.StatusCode)
		}
		return string(body)
	}
	if fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
		if err == nil {
			_ = unix.Close(fd)
		}
		t.Fatalf("a unix socket = %v, want EPERM: the session's socket filter is not in force", err)
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		t.Fatal(err)
	}
	server := os.Getenv(helperServerEnv)
	for _, other := range []string{server, net.JoinHostPort(host, "1"), net.JoinHostPort("127.0.0.3", port)} {
		if got := ask(proxied, "http://"+other+"/"); got != "status 403" {
			t.Errorf("%s through the session's proxy: %q, want its 403", other, got)
		}
		if c, err := net.DialTimeout("tcp", other, 5*time.Second); !errors.Is(err, unix.ECONNREFUSED) {
			if err == nil {
				_ = c.Close()
			}
			t.Errorf("%s from the session: %v, want nothing there", other, err)
		}
	}
	if role == "outsider" {
		if got := ask(direct, api); got != "refused" {
			t.Errorf("another session's helper, directly: %q", got)
		}
		if got := ask(proxied, api); got != "status 403" {
			t.Errorf("another session's helper, through the proxy: %q", got)
		}
		if c, err := net.DialTimeout("tcp", raw, 5*time.Second); !errors.Is(err, unix.ECONNREFUSED) {
			if err == nil {
				_ = c.Close()
			}
			t.Errorf("another session's helper: %v, want nothing there", err)
		}
		if !t.Failed() {
			fmt.Println("outsider=done")
		}
		return
	}
	for how, client := range map[string]*http.Client{"directly": direct, "through the proxy": proxied} {
		if got := ask(client, api); got != "helper answers" {
			t.Errorf("the HTTP helper, %s: %q", how, got)
		}
	}
	if got, err := os.ReadFile(os.Getenv(helperFileEnv)); err != nil || string(got) != "a file of this session's helper" {
		t.Errorf("the helper's file: %q, %v", got, err)
	}
	c, err := net.DialTimeout("tcp", raw, 30*time.Second)
	if err != nil {
		t.Fatalf("the helper, directly: %v", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(testHangBound))
	lines := bufio.NewReader(c)
	if line, err := lines.ReadString('\n'); err != nil || line != "helper speaks first\n" {
		t.Fatalf("the helper's greeting: %q, %v", line, err)
	}
	if _, err := io.WriteString(c, "ping\n"); err != nil {
		t.Fatal(err)
	}
	if line, err := lines.ReadString('\n'); err != nil || line != "echo ping\n" {
		t.Fatalf("the helper's answer: %q, %v", line, err)
	}
	if t.Failed() {
		return
	}
	fmt.Println("helper=held")
	if _, err := lines.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("the helper's end: %v, want the connection's end", err)
	}
	fmt.Println("helper=ended")
}
