// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package agenttoolsapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/model"
)

// TestHelperAntigravitySignInChild runs as a subprocess of the sign-in owner tests
// to emulate an Antigravity ACP child (or its descendant) listening on loopback.
func TestHelperAntigravitySignInChild(t *testing.T) {
	if os.Getenv("GO_WANT_AGY_SLOW_ACCEPT") == "1" {
		runAgySlowAcceptChild()
		os.Exit(0)
	}
	if os.Getenv("GO_WANT_AGY_REUSEPORT_CHILD") == "1" {
		runAgyReusePortChild()
		os.Exit(0)
	}
	if os.Getenv("GO_WANT_AGY_GRANDCHILD") == "1" {
		runAgyTestGrandchild()
		os.Exit(0)
	}
	if os.Getenv("GO_WANT_AGY_SIGNIN_CHILD") != "1" {
		return
	}
	runAgyTestChild()
	os.Exit(0)
}

func listenReusePort(addr string) (net.Listener, error) {
	lc := net.ListenConfig{
		Control: func(_, _ string, c syscall.RawConn) error {
			var cerr error
			if err := c.Control(func(fd uintptr) {
				if err := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
					cerr = err
					return
				}
				cerr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
			}); err != nil {
				return err
			}
			return cerr
		},
	}
	return lc.Listen(context.Background(), "tcp4", addr)
}

func runAgySlowAcceptChild() {
	readyFile := os.Getenv("AGY_TEST_READY_FILE")
	delayMs, _ := strconv.Atoi(os.Getenv("AGY_TEST_ACCEPT_DELAY_MS"))
	if delayMs <= 0 {
		delayMs = 800
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "slow-accept listen: %v\n", err)
		os.Exit(1)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if readyFile != "" {
		_ = os.WriteFile(readyFile, []byte(strconv.Itoa(port)), 0o600)
	}
	// Do not call Accept() until after delayMs so the client's connect() sits in the
	// kernel accept queue as ESTABLISHED with inode 0 while the child is "busy".
	time.Sleep(time.Duration(delayMs) * time.Millisecond)
	c, err := ln.Accept()
	if err != nil {
		os.Exit(2)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	req, err := http.ReadRequest(bufio.NewReader(c))
	if err != nil {
		os.Exit(3)
	}
	_ = req.Body.Close()
	_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
	time.Sleep(200 * time.Millisecond)
}

func runAgyReusePortChild() {
	addr := os.Getenv("AGY_TEST_LISTEN_ADDR")
	readyFile := os.Getenv("AGY_TEST_READY_FILE")
	hitFile := os.Getenv("AGY_TEST_HIT_FILE")
	ln, err := listenReusePort(addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reuseport child listen %s: %v\n", addr, err)
		os.Exit(1)
	}
	defer ln.Close()
	if readyFile != "" {
		_ = os.WriteFile(readyFile, []byte("ready"), 0o600)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hitFile != "" {
				if f, err := os.OpenFile(hitFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
					_, _ = fmt.Fprintf(f, "%s\n", r.URL.RawQuery)
					_ = f.Close()
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}),
	}
	_ = srv.Serve(ln)
}

func runAgyTestGrandchild() {
	netw := os.Getenv("AGY_TEST_LISTEN_NET")
	addr := os.Getenv("AGY_TEST_LISTEN_ADDR")
	doneFile := os.Getenv("AGY_TEST_DONE_FILE")
	hitFile := os.Getenv("AGY_TEST_HIT_FILE")
	readyFile := os.Getenv("AGY_TEST_READY_FILE")
	ln, err := net.Listen(netw, addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "grandchild listen %s %s: %v\n", netw, addr, err)
		os.Exit(1)
	}
	defer ln.Close()
	if readyFile != "" {
		_ = os.WriteFile(readyFile, []byte("ready"), 0o600)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hitFile != "" {
				f, err := os.OpenFile(hitFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
				if err == nil {
					_, _ = fmt.Fprintf(f, "%s\n", r.URL.RawQuery)
					_ = f.Close()
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			if doneFile != "" {
				_ = os.WriteFile(doneFile, []byte("ok"), 0o600)
			}
		}),
	}
	_ = srv.Serve(ln)
}

func runAgyTestChild() {
	mode := os.Getenv("AGY_TEST_MODE")
	port := os.Getenv("AGY_TEST_PORT")
	host := os.Getenv("AGY_TEST_URL_HOST")
	if host == "" {
		host = "localhost"
	}
	hitFile := os.Getenv("AGY_TEST_HIT_FILE")
	triggerFile := os.Getenv("AGY_TEST_TRIGGER_FILE")
	redirectTarget := os.Getenv("AGY_TEST_REDIRECT_TARGET")
	geminiHome := os.Getenv("GEMINI_HOME")
	state := "state_owner_test"

	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		os.Exit(2)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"authMethods":[{"id":"oauth-personal"}]}}`)
	if !sc.Scan() {
		os.Exit(3)
	}

	callbackDone := make(chan struct{}, 1)
	startServer := func(network, addr string, delay time.Duration, redirectTo string) (*http.Server, net.Listener) {
		ln, err := net.Listen(network, addr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "child listen %s %s: %v\n", network, addr, err)
			os.Exit(4)
		}
		srv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if delay > 0 {
					time.Sleep(delay)
				}
				if mode == "child_hangs_up" {
					panic(http.ErrAbortHandler) // closes the connection without an answer
				}
				if hitFile != "" {
					f, err := os.OpenFile(hitFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
					if err == nil {
						_, _ = fmt.Fprintf(f, "%s\n", r.URL.RawQuery)
						_ = f.Close()
					}
				}
				if redirectTo != "" {
					http.Redirect(w, r, redirectTo, http.StatusFound)
				} else {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("ok"))
				}
				select {
				case callbackDone <- struct{}{}:
				default:
				}
				if mode == "child_ends_unanswered" {
					select {} // signs in, and is ended before its answer goes out
				}
			}),
		}
		go func() { _ = srv.Serve(ln) }()
		return srv, ln
	}

	var srv *http.Server
	var ln net.Listener
	var grandCmd *exec.Cmd
	var grandDoneFile string

	switch mode {
	case "child_ipv6_only":
		srv, ln = startServer("tcp6", "[::1]:"+port, 0, "")
	case "child_ipv4_only", "child_hangs_up", "child_ends_unanswered":
		srv, ln = startServer("tcp4", "127.0.0.1:"+port, 0, "")
	case "child_slow_200":
		srv, ln = startServer("tcp4", "127.0.0.1:"+port, 150*time.Millisecond, "")
	case "child_redirect_302":
		srv, ln = startServer("tcp4", "127.0.0.1:"+port, 0, redirectTarget)
	case "child_grandchild_listen":
		readyFile := filepath.Join(geminiHome, "grand.ready")
		grandDoneFile = filepath.Join(geminiHome, "grand.done")
		grandCmd = exec.Command(os.Args[0], "-test.run=^TestHelperAntigravitySignInChild$")
		grandCmd.Env = append(os.Environ(),
			"GO_WANT_AGY_SIGNIN_CHILD=0",
			"GO_WANT_AGY_GRANDCHILD=1",
			"AGY_TEST_LISTEN_NET=tcp4",
			"AGY_TEST_LISTEN_ADDR=127.0.0.1:"+port,
			"AGY_TEST_READY_FILE="+readyFile,
			"AGY_TEST_DONE_FILE="+grandDoneFile,
			"AGY_TEST_HIT_FILE="+hitFile,
		)
		if err := grandCmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "start grandchild: %v\n", err)
			os.Exit(5)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(readyFile); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	case "child_delayed_listen", "child_no_listener":
		// Do not bind before printing the auth URL.
	default:
		os.Exit(6)
	}
	defer func() {
		if srv != nil {
			_ = srv.Close()
		}
		if ln != nil {
			_ = ln.Close()
		}
		if grandCmd != nil && grandCmd.Process != nil {
			_ = grandCmd.Process.Kill()
			_ = grandCmd.Wait()
		}
	}()

	urlHost := host
	if host == "::1" {
		urlHost = "%5B%3A%3A1%5D"
	}
	fmt.Printf("Open URL: https://accounts.google.com/o/oauth2/v2/auth?client_id=test&redirect_uri=http%%3A%%2F%%2F%s%%3A%s%%2Foauth-callback&state=%s\n", urlHost, port, state)

	switch mode {
	case "child_delayed_listen":
		for {
			if _, err := os.Stat(triggerFile); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		srv, ln = startServer("tcp4", "127.0.0.1:"+port, 0, "")
		<-callbackDone
	case "child_no_listener", "child_hangs_up":
		// Stay alive until canceled by test.
		for sc.Scan() {
		}
		return
	case "child_grandchild_listen":
		for {
			if _, err := os.Stat(grandDoneFile); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	default:
		<-callbackDone
	}

	_ = os.MkdirAll(filepath.Join(geminiHome, "antigravity-acp"), 0o700)
	_ = os.WriteFile(filepath.Join(geminiHome, "antigravity-acp", "acp_token.json"),
		[]byte(`{"access_token":"ya29.test","refresh_token":"1//test"}`), 0o600)
	fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{}}`)
	for sc.Scan() {
	}
}

func reservePortFreeOnBothFamilies(t *testing.T, keepNet string) (int, net.Listener) {
	t.Helper()
	for range 64 {
		var ln4, ln6 net.Listener
		var err error
		if keepNet == "tcp6" {
			ln6, err = net.Listen("tcp6", "[::1]:0")
			if err != nil {
				t.Skipf("IPv6 loopback unavailable: %v", err)
			}
			port := ln6.Addr().(*net.TCPAddr).Port
			ln4, err = net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err != nil {
				_ = ln6.Close()
				continue
			}
			_ = ln4.Close()
			return port, ln6
		}
		ln4, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen tcp4: %v", err)
		}
		port := ln4.Addr().(*net.TCPAddr).Port
		ln6, err = net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
		if err != nil {
			if keepNet == "none" {
				// IPv6 unavailable is fine for IPv4-only tests when keepNet=="none".
				_ = ln4.Close()
				return port, nil
			}
			_ = ln4.Close()
			continue
		}
		_ = ln6.Close()
		if keepNet == "none" {
			_ = ln4.Close()
			return port, nil
		}
		return port, ln4
	}
	t.Fatalf("could not reserve a port free on both IPv4 and IPv6 loopback")
	return 0, nil
}

func newOwnerTestSignInServer(t *testing.T, extraEnv []string, configure ...func(m *Module)) func(string, string, any) (int, map[string]any) {
	t.Helper()
	loginRoot := t.TempDir()
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("export GO_WANT_AGY_SIGNIN_CHILD=1\n")
	for _, kv := range extraEnv {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		fmt.Fprintf(&script, "export %s='%s'\n", k, strings.ReplaceAll(v, "'", `'\''`))
	}
	fmt.Fprintf(&script, "exec '%s' -test.run='^TestHelperAntigravitySignInChild$'\n", strings.ReplaceAll(os.Args[0], "'", `'\''`))

	call, _ := newSignInServer(t, func(m *Module, bin string) {
		if err := os.WriteFile(filepath.Join(bin, "antigravity"), []byte(script.String()), 0o755); err != nil {
			t.Fatal(err)
		}
		m.SetChildCommand(func(ctx context.Context, _, _ []string, program string, args ...string) (*exec.Cmd, error) {
			return exec.CommandContext(ctx, program, args...), nil
		})
		m.SetLoginHome(func(_ context.Context, tenant model.TenantID, driver, ref string) (string, string, error) {
			base := filepath.Join(loginRoot, tenant.String(), driver, ref)
			return filepath.Join(base, "home"), filepath.Join(base, "config", ".gemini"), nil
		})
		for _, c := range configure {
			c(m)
		}
	})
	return call
}

func startSquatterServer(t *testing.T, ln net.Listener) (*atomic.Int64, func()) {
	t.Helper()
	var hits atomic.Int64
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("squatter"))
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	return &hits, func() {
		_ = srv.Close()
		_ = ln.Close()
	}
}

func TestAntigravityCallbackListenerOwnerSuite(t *testing.T) {
	t.Run("IPv4 squatter with child on IPv6 only: squatter gets nothing and child gets callback", func(t *testing.T) {
		port, ln4 := reservePortFreeOnBothFamilies(t, "tcp4")
		squatterHits, closeSquatter := startSquatterServer(t, ln4)
		defer closeSquatter()

		hitFile := filepath.Join(t.TempDir(), "child.hits")
		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_ipv6_only",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=localhost",
			"AGY_TEST_HIT_FILE=" + hitFile,
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_v6",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://localhost:%d/oauth-callback?code=secret_v6_code&state=state_owner_test", port)
		code, res := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if squatterHits.Load() != 0 {
			t.Fatalf("IPv4 squatter received %d request(s), want 0", squatterHits.Load())
		}
		if code != 202 || res["state"] != "signed_in" {
			t.Fatalf("submit = %d %v, want 202 signed_in", code, res)
		}
		raw, err := os.ReadFile(hitFile)
		if err != nil || !strings.Contains(string(raw), "code=secret_v6_code") {
			t.Fatalf("child did not receive callback: err=%v body=%q", err, string(raw))
		}
	})

	t.Run("IPv6 squatter with child on IPv4 only: squatter gets nothing and child gets callback", func(t *testing.T) {
		port, ln6 := reservePortFreeOnBothFamilies(t, "tcp6")
		squatterHits, closeSquatter := startSquatterServer(t, ln6)
		defer closeSquatter()

		hitFile := filepath.Join(t.TempDir(), "child.hits")
		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_ipv4_only",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=localhost",
			"AGY_TEST_HIT_FILE=" + hitFile,
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_v4",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://localhost:%d/oauth-callback?code=secret_v4_code&state=state_owner_test", port)
		code, res := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if squatterHits.Load() != 0 {
			t.Fatalf("IPv6 squatter received %d request(s), want 0", squatterHits.Load())
		}
		if code != 202 || res["state"] != "signed_in" {
			t.Fatalf("submit = %d %v, want 202 signed_in", code, res)
		}
		raw, err := os.ReadFile(hitFile)
		if err != nil || !strings.Contains(string(raw), "code=secret_v4_code") {
			t.Fatalf("child did not receive callback: err=%v body=%q", err, string(raw))
		}
	})

	t.Run("no listener: refusal and callback stays usable for retry", func(t *testing.T) {
		port, _ := reservePortFreeOnBothFamilies(t, "none")
		tmp := t.TempDir()
		triggerFile := filepath.Join(tmp, "start-listen")
		hitFile := filepath.Join(tmp, "child.hits")
		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_delayed_listen",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=127.0.0.1",
			"AGY_TEST_TRIGGER_FILE=" + triggerFile,
			"AGY_TEST_HIT_FILE=" + hitFile,
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_retry",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback?code=retry_code_1&state=state_owner_test", port)

		// First attempt while child is not listening: refused, callback stays usable.
		code, refused := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if code < 400 || code >= 600 {
			t.Fatalf("first submit with no listener = %d %v, want 4xx/5xx refusal", code, refused)
		}
		// Sign-in must remain active in needs_code so the person can try again.
		code, status := call("GET", "/v1/m/agenttools/sign-in/"+flowID, nil)
		if code != 200 || status["state"] != "needs_code" {
			t.Fatalf("flow after refused delivery = %d %v, want 200 needs_code", code, status)
		}

		// Now let the child open its listener and retry the same callback.
		if err := os.WriteFile(triggerFile, []byte("go"), 0o600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			code, res := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
			if code == 202 && res["state"] == "signed_in" {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("retry after child opened listener did not reach signed_in")
	})

	t.Run("listener of another process on both families: refusal and neither receives anything", func(t *testing.T) {
		port, ln4 := reservePortFreeOnBothFamilies(t, "tcp4")
		ln6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
		if err != nil {
			_ = ln4.Close()
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		hits4, close4 := startSquatterServer(t, ln4)
		defer close4()
		hits6, close6 := startSquatterServer(t, ln6)
		defer close6()

		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_no_listener",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=localhost",
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_both",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://localhost:%d/oauth-callback?code=never_leak_me&state=state_owner_test", port)
		code, refused := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if hits4.Load() != 0 || hits6.Load() != 0 {
			t.Fatalf("squatters received requests: ipv4=%d ipv6=%d, want 0/0", hits4.Load(), hits6.Load())
		}
		if code < 400 || code >= 600 {
			t.Fatalf("submit with foreign listeners on both families = %d %v, want refusal", code, refused)
		}
		code, status := call("GET", "/v1/m/agenttools/sign-in/"+flowID, nil)
		if code != 200 || status["state"] != "needs_code" {
			t.Fatalf("flow after foreign-listener refusal = %d %v, want 200 needs_code", code, status)
		}
	})

	t.Run("descendant process listener in child tree: accepted", func(t *testing.T) {
		port, _ := reservePortFreeOnBothFamilies(t, "none")
		hitFile := filepath.Join(t.TempDir(), "grand.hits")
		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_grandchild_listen",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=127.0.0.1",
			"AGY_TEST_HIT_FILE=" + hitFile,
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_grand",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback?code=grand_code&state=state_owner_test", port)
		code, res := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if code != 202 || res["state"] != "signed_in" {
			t.Fatalf("grandchild submit = %d %v, want 202 signed_in", code, res)
		}
		raw, err := os.ReadFile(hitFile)
		if err != nil || !strings.Contains(string(raw), "code=grand_code") {
			t.Fatalf("grandchild did not receive callback: err=%v body=%q", err, string(raw))
		}
	})

	t.Run("concurrent double submission delivers callback at most once", func(t *testing.T) {
		port, _ := reservePortFreeOnBothFamilies(t, "none")
		hitFile := filepath.Join(t.TempDir(), "once.hits")
		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_slow_200",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=127.0.0.1",
			"AGY_TEST_HIT_FILE=" + hitFile,
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_once",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback?code=once_code&state=state_owner_test", port)

		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i := range 2 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				c, _ := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
				codes[idx] = c
			}(i)
		}
		wg.Wait()

		raw, err := os.ReadFile(hitFile)
		if err != nil {
			t.Fatalf("read hit file: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 1 {
			t.Fatalf("child received %d callbacks (%q), want exactly 1 (codes=%v)", len(lines), string(raw), codes)
		}
	})

	t.Run("child 302 redirect is accepted without following Location and marked used", func(t *testing.T) {
		var redirectTargetHits atomic.Int64
		redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirectTargetHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer redirectTarget.Close()

		port, _ := reservePortFreeOnBothFamilies(t, "none")
		hitFile := filepath.Join(t.TempDir(), "redir.hits")
		call := newOwnerTestSignInServer(t, []string{
			"AGY_TEST_MODE=child_redirect_302",
			"AGY_TEST_PORT=" + strconv.Itoa(port),
			"AGY_TEST_URL_HOST=127.0.0.1",
			"AGY_TEST_HIT_FILE=" + hitFile,
			"AGY_TEST_REDIRECT_TARGET=" + redirectTarget.URL,
		})

		code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
			"driver":      "antigravity",
			"account_ref": "ppf_owner_redir",
		})
		if code != 202 || flow["state"] != "needs_code" {
			t.Fatalf("start = %d %v", code, flow)
		}
		flowID := flow["id"].(string)
		pasted := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback?code=redir_code&state=state_owner_test", port)
		code, res := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if redirectTargetHits.Load() != 0 {
			t.Fatalf("redirect target was contacted %d time(s), want 0", redirectTargetHits.Load())
		}
		if code != 202 || res["state"] != "signed_in" {
			t.Fatalf("redirect submit = %d %v, want 202 signed_in", code, res)
		}
		// Second submission must be refused (marked used after the 302).
		code, _ = call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
		if code != 409 && code != 404 {
			t.Fatalf("second submit after 302 = %d, want 409 or 404", code)
		}
	})
}

// TestAFailedCallbackIsLoggedWithoutItsCodeOrState: the engine's log says why a callback was not
// delivered and holds neither the authorization code nor the state, and the sign-in stays open.
func TestAFailedCallbackIsLoggedWithoutItsCodeOrState(t *testing.T) {
	port, _ := reservePortFreeOnBothFamilies(t, "none")
	logs := captureLog(t)
	call := newOwnerTestSignInServer(t, []string{
		"AGY_TEST_MODE=child_hangs_up",
		"AGY_TEST_PORT=" + strconv.Itoa(port),
		"AGY_TEST_URL_HOST=127.0.0.1",
	})
	code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
		"driver":      "antigravity",
		"account_ref": "ppf_owner_hangup",
	})
	if code != 202 || flow["state"] != "needs_code" {
		t.Fatalf("start = %d %v", code, flow)
	}
	flowID := flow["id"].(string)
	pasted := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback?code=hangup_code&state=state_owner_test", port)
	code, refused := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
	if code != 502 {
		t.Fatalf("submit to a child that hangs up = %d %v, want 502", code, refused)
	}
	code, status := call("GET", "/v1/m/agenttools/sign-in/"+flowID, nil)
	if code != 200 || status["state"] != "needs_code" {
		t.Fatalf("flow after the failed delivery = %d %v, want 200 needs_code", code, status)
	}
	out := logs.String()
	if !strings.Contains(out, "antigravity sign-in callback delivery failed") || !strings.Contains(out, "EOF") {
		t.Fatalf("the log does not say why the callback was not delivered: %s", out)
	}
	if strings.Contains(out, "hangup_code") || strings.Contains(out, "state_owner_test") {
		t.Fatalf("the log holds the callback: %s", out)
	}
}

// TestASignInThatCompletesBeforeItsCallbackIsAnsweredIsDone: the server ends the tool as soon as
// it reports that it signed in, so the tool's answer to the callback may never arrive. The person
// is told that they signed in, not that the callback was refused, and it cannot be sent again.
func TestASignInThatCompletesBeforeItsCallbackIsAnsweredIsDone(t *testing.T) {
	port, _ := reservePortFreeOnBothFamilies(t, "none")
	call := newOwnerTestSignInServer(t, []string{
		"AGY_TEST_MODE=child_ends_unanswered",
		"AGY_TEST_PORT=" + strconv.Itoa(port),
		"AGY_TEST_URL_HOST=127.0.0.1",
	})
	code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{
		"driver":      "antigravity",
		"account_ref": "ppf_owner_unanswered",
	})
	if code != 202 || flow["state"] != "needs_code" {
		t.Fatalf("start = %d %v", code, flow)
	}
	flowID := flow["id"].(string)
	pasted := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback?code=unanswered_code&state=state_owner_test", port)
	code, done := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
	if code != 202 || done["state"] != "signed_in" {
		t.Fatalf("submit to a tool that signs in and does not answer = %d %v, want 202 signed_in", code, done)
	}
	code, again := call("POST", "/v1/m/agenttools/sign-in/"+flowID+"/code", map[string]string{"code": pasted})
	if code != 409 && code != 404 {
		t.Fatalf("second submit = %d %v, want 409 or 404", code, again)
	}
}

// TestVerifyEstablishedPeerOwnedRejectsForeignPeer proves the post-connect
// ESTABLISHED-socket owner check against real Linux /proc/net/tcp{,6}: even if
// a TCP connection succeeds after a child exits and a successor binds the port,
// verifyEstablishedPeerOwned rejects the foreign peer before any HTTP bytes are sent.
func TestVerifyEstablishedPeerOwnedRejectsForeignPeer(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, aerr := ln.Accept()
		if aerr == nil {
			accepted <- c
		}
	}()

	// Start an unrelated live child process as the expected "owner", while the
	// actual TCP listener is held by the test process (a different PID/PGID).
	unrelated := exec.Command("sleep", "30")
	configureSignInChildProcess(unrelated)
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = unrelated.Process.Kill()
		_ = unrelated.Wait()
	}()
	foreignOwner := captureSignInCallbackOwner(unrelated.Process.Pid)

	clientConn, err := net.DialTimeout("tcp4", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()
	serverConn := <-accepted
	defer serverConn.Close()

	// Self-owner succeeds (serverConn belongs to os.Getpid()).
	if err := verifyEstablishedPeerOwned(context.Background(), captureSignInCallbackOwner(os.Getpid()), clientConn); err != nil {
		t.Fatalf("verifyEstablishedPeerOwned(self) = %v, want nil", err)
	}
	// Foreign expected owner fails closed before any byte is written.
	if err := verifyEstablishedPeerOwned(context.Background(), foreignOwner, clientConn); err == nil {
		t.Fatal("verifyEstablishedPeerOwned(unrelated owner) = nil, want mismatch error")
	}
}

// TestVerifyEstablishedPeerOwnedWaitsForHonestSlowAccept proves an honest child that
// accepts a queued TCP connection after >500ms (while the kernel holds ESTABLISHED with
// inode 0 in the accept backlog) is still accepted rather than refused.
func TestVerifyEstablishedPeerOwnedWaitsForHonestSlowAccept(t *testing.T) {
	t.Parallel()
	readyFile := filepath.Join(t.TempDir(), "port")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperAntigravitySignInChild$")
	cmd.Env = append(os.Environ(),
		"GO_WANT_AGY_SLOW_ACCEPT=1",
		"AGY_TEST_READY_FILE="+readyFile,
		"AGY_TEST_ACCEPT_DELAY_MS=800",
	)
	configureSignInChildProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()
	owner := captureSignInCallbackOwner(cmd.Process.Pid)

	var port int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(readyFile); err == nil {
			if p, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && p > 0 {
				port = p
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if port == 0 {
		t.Fatal("slow-accept helper did not report a listening port")
	}

	accepted, err := deliverOwnedLoopbackCallback(context.Background(), owner, "127.0.0.1", port, "/oauth-callback", "slow_code", "slow_state")
	if err != nil || !accepted {
		t.Fatalf("deliverOwnedLoopbackCallback(slow honest child) = (%v, %v), want (true, nil)", accepted, err)
	}
}

// TestDeliverOwnedLoopbackCallbackSOReusePortForeignGetsZeroBytes proves the post-connect
// peer-owner check is active: both the sign-in child and a foreign listener bind the exact
// same loopback address and port with SO_REUSEPORT, so the pre-dial listener check passes;
// across many deliveries the foreign side must receive 0 bytes and every delivery must
// either reach the child or be refused.
func TestDeliverOwnedLoopbackCallbackSOReusePortForeignGetsZeroBytes(t *testing.T) {
	t.Parallel()
	foreignLn, err := listenReusePort("127.0.0.1:0")
	if err != nil {
		t.Fatalf("foreign SO_REUSEPORT listen: %v", err)
	}
	defer foreignLn.Close()
	addr := foreignLn.Addr().String()
	port := foreignLn.Addr().(*net.TCPAddr).Port

	var foreignAccepts atomic.Int64
	var foreignBytes atomic.Int64
	var foreignWG sync.WaitGroup
	foreignWG.Add(1)
	go func() {
		defer foreignWG.Done()
		for {
			c, aerr := foreignLn.Accept()
			if aerr != nil {
				return
			}
			foreignAccepts.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
				buf := make([]byte, 512)
				n, _ := conn.Read(buf)
				if n > 0 {
					foreignBytes.Add(int64(n))
				}
			}(c)
		}
	}()

	tmp := t.TempDir()
	readyFile := filepath.Join(tmp, "ready")
	hitFile := filepath.Join(tmp, "hits")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperAntigravitySignInChild$")
	cmd.Env = append(os.Environ(),
		"GO_WANT_AGY_REUSEPORT_CHILD=1",
		"AGY_TEST_LISTEN_ADDR="+addr,
		"AGY_TEST_READY_FILE="+readyFile,
		"AGY_TEST_HIT_FILE="+hitFile,
	)
	configureSignInChildProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()
	owner := captureSignInCallbackOwner(cmd.Process.Pid)

	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyFile); err == nil {
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		t.Fatal("SO_REUSEPORT child did not become ready")
	}

	var acceptedCount, refusedCount int
	for i := range 40 {
		accepted, derr := deliverOwnedLoopbackCallback(context.Background(), owner, "127.0.0.1", port, "/oauth-callback", fmt.Sprintf("code_%d", i), "state_reuse")
		if accepted && derr == nil {
			acceptedCount++
			continue
		}
		if !accepted && errors.Is(derr, errSignInCallbackListenerMismatch) {
			refusedCount++
			continue
		}
		t.Fatalf("delivery %d: got (%v, %v), want either (true, nil) or (false, mismatch)", i, accepted, derr)
	}

	_ = foreignLn.Close()
	foreignWG.Wait()
	time.Sleep(250 * time.Millisecond)

	if got := foreignBytes.Load(); got != 0 {
		t.Fatalf("SO_REUSEPORT foreign listener received %d byte(s), want 0 (accepted=%d refused=%d foreignAccepts=%d)", got, acceptedCount, refusedCount, foreignAccepts.Load())
	}
	if acceptedCount == 0 || refusedCount == 0 {
		t.Fatalf("expected SO_REUSEPORT to exercise both listeners (accepted=%d refused=%d foreignAccepts=%d)", acceptedCount, refusedCount, foreignAccepts.Load())
	}
	rawHits, err := os.ReadFile(hitFile)
	if err != nil {
		t.Fatalf("read child hits: %v", err)
	}
	hitLines := 0
	for _, ln := range strings.Split(strings.TrimSpace(string(rawHits)), "\n") {
		if ln != "" {
			hitLines++
		}
	}
	if hitLines != acceptedCount {
		t.Fatalf("child hit count = %d, want %d", hitLines, acceptedCount)
	}
}

// TestSignInChildStartsOwnSessionAndCancelStopsTree proves configureSignInChildProcess
// starts the sign-in child as its own session leader (Setsid: sid == pid == pgid) so no
// process in the engine's session can join its process group, and cancellation stops it.
func TestSignInChildStartsOwnSessionAndCancelStopsTree(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sleep", "30")
	configureSignInChildProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		cancel()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	s := string(raw)
	closeParen := strings.LastIndexByte(s, ')')
	fields := strings.Fields(s[closeParen+1:])
	// After ") ": field 2 is pgrp (stat field 5), field 3 is session (stat field 6).
	pgid, _ := strconv.Atoi(fields[2])
	sid, _ := strconv.Atoi(fields[3])
	cancel()
	_ = cmd.Wait()
	if pgid != pid || sid != pid {
		t.Fatalf("sign-in child pid=%d pgid=%d sid=%d; want pgid==pid and sid==pid (Setsid)", pid, pgid, sid)
	}
}

// TestFindOwnedLoopbackTargetsProcSelfNetAndReadError proves B1:
// socket tables are read through <procfs>/self/net/tcp{,6} (never <procfs>/net), and
// an unreadable table returns a real read error rather than errSignInCallbackListenerMissing.
func TestFindOwnedLoopbackTargetsProcSelfNetAndReadError(t *testing.T) {
	t.Parallel()
	procfs := t.TempDir()
	// Create child pid 100 with valid stat (field 22 starttime = 4242) and socket inode 777.
	if err := os.MkdirAll(filepath.Join(procfs, "100", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(procfs, "100", "task", "100"), 0o755); err != nil {
		t.Fatal(err)
	}
	statLine := "100 (child) S 1 100 100 0 -1 4194304 0 0 0 0 0 0 0 0 20 0 1 0 4242 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	if err := os.WriteFile(filepath.Join(procfs, "100", "stat"), []byte(statLine), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(procfs, "100", "task", "100", "children"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[777]", filepath.Join(procfs, "100", "fd", "3")); err != nil {
		t.Fatal(err)
	}

	// Only <procfs>/self/net/tcp exists — <procfs>/net does NOT exist at all!
	netDir := filepath.Join(procfs, "self", "net")
	if err := os.MkdirAll(netDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 127.0.0.1:18443 (0x480B) listening (0A) on inode 777.
	tcpTable := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:480B 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 777 1 0 100 0 0 10 0\n"
	tcpPath := filepath.Join(netDir, "tcp")
	if err := os.WriteFile(tcpPath, []byte(tcpTable), 0o644); err != nil {
		t.Fatal(err)
	}

	owner := signInCallbackOwner{pid: 100, startTime: 4242}
	targets, err := findOwnedLoopbackTargetsIn(procfs, owner, "localhost", 18443)
	if err != nil || len(targets) != 1 || targets[0].addr != "127.0.0.1:18443" {
		t.Fatalf("findOwnedLoopbackTargetsIn(self/net) = (%+v, %v), want 127.0.0.1:18443", targets, err)
	}

	// Remove /proc/self/net/tcp (or make unreadable) -> must return read error, NOT "not listening".
	if err := os.Remove(tcpPath); err != nil {
		t.Fatal(err)
	}
	_, err = findOwnedLoopbackTargetsIn(procfs, owner, "localhost", 18443)
	if err == nil {
		t.Fatal("findOwnedLoopbackTargetsIn(missing self/net/tcp) = nil, want read error")
	}
	if errors.Is(err, errSignInCallbackListenerMissing) || errors.Is(err, errSignInCallbackListenerMismatch) {
		t.Fatalf("missing /proc/self/net/tcp returned %v; must return read error, not not-listening", err)
	}
}

// TestCollectChildTreePIDsWalksTaskChildrenWithoutTouchingForeignPIDs proves B2:
// tree enumeration walks down /proc/<pid>/task/<tid>/children and never scans /proc or
// includes unrelated processes (even one claiming the same PGID).
func TestCollectChildTreePIDsWalksTaskChildrenWithoutTouchingForeignPIDs(t *testing.T) {
	t.Parallel()
	procfs := t.TempDir()
	mkProc := func(pid, pgid, start int, children string) {
		if err := os.MkdirAll(filepath.Join(procfs, strconv.Itoa(pid), "task", strconv.Itoa(pid)), 0o755); err != nil {
			t.Fatal(err)
		}
		statLine := fmt.Sprintf("%d (p) S 1 %d %d 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n", pid, pgid, pgid, start)
		if err := os.WriteFile(filepath.Join(procfs, strconv.Itoa(pid), "stat"), []byte(statLine), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(procfs, strconv.Itoa(pid), "task", strconv.Itoa(pid), "children"), []byte(children), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkProc(100, 100, 5000, "200")
	mkProc(200, 100, 5010, "")
	// Foreign process 500 spoofing PGID 100, not listed under 100's task/*/children.
	mkProc(500, 100, 5020, "")
	// Unrelated foreign process 999 with unreadable directory (simulates SELinux-denied foreign domain).
	foreignDir := filepath.Join(procfs, "999")
	if err := os.MkdirAll(foreignDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(foreignDir, 0o755) })

	pids, err := collectChildTreePIDsIn(procfs, signInCallbackOwner{pid: 100, startTime: 5000})
	if err != nil {
		t.Fatalf("collectChildTreePIDsIn: %v", err)
	}
	got := map[int]bool{}
	for _, p := range pids {
		got[p] = true
	}
	if len(got) != 2 || !got[100] || !got[200] {
		t.Fatalf("collectChildTreePIDsIn = %v, want exactly {100, 200}", pids)
	}
}
