// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// An administrator changes the console's port (2026-11-16: «cambiar el puerto … al que
// el usuario/administrador quiera»). A port out of range or in use is refused with a sentence
// that says why and the server keeps serving where it serves; a good one is saved and the
// engine restarts to listen there. A saved port that a later start cannot use never locks the
// administrator out: that start serves the deployment's port and says why. From the host,
// `olivares admin address --port 0` sets it back.
func TestSavedConsolePortMovesTheListener(t *testing.T) {
	t.Setenv(publicURLEnv, "")
	notInContainer(t) // a CI job in a container is not the deployment this test models
	prepareCompositionTestBoot(t)
	dir := t.TempDir()
	opts := serveOptions{dataDir: dir, engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	deploymentPort := listenPortOf(opts.listen)
	// The deployment passes its default port, as the shipped unit passes --listen=:8443.
	opts.consoleDefaultPort = deploymentPort
	tokens := make(chan string, 1)
	announce := func(ctx context.Context, _ io.Writer, eng *engine, addr consoleAddress) error {
		var out bytes.Buffer
		err := announceSetup(ctx, &out, eng, addr, false)
		if token := bindAnnounceTokenRE.FindString(out.String()); token != "" {
			tokens <- token
		}
		return err
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // first contact, before the CA is trusted
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	call := func(port int, method, path, bearer string, body any) (int, map[string]any) {
		t.Helper()
		var in io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			in = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, fmt.Sprintf("https://127.0.0.1:%d%s", port, path), in)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s on %d: %v", method, path, port, err)
		}
		defer resp.Body.Close()
		out := map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	// served is the fingerprint of the leaf the console serves on port.
	served := func(port int) [32]byte {
		t.Helper()
		conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // reads the served leaf
		if err != nil {
			t.Fatalf("TLS to port %d: %v", port, err)
		}
		defer conn.Close()
		return sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	}
	// serve runs one start of the engine, waits for it on port, calls during, then stops it.
	serve := func(port int, during func()) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- runEngine(ctx, io.Discard, opts, announce) }()
		// No deadline of its own, as in the other tests that start the engine: under -race on a loaded
		// runner a first start on a fresh data directory measured past 90 s, and `go test -timeout`
		// still stops one that never answers, naming this test.
		for {
			select {
			case err := <-done:
				return err
			case <-time.After(50 * time.Millisecond):
				if resp, err := client.Get(fmt.Sprintf("https://127.0.0.1:%d/healthz", port)); err == nil {
					resp.Body.Close()
					during()
					cancel()
					return <-done
				}
			}
		}
	}

	const email, password = "it@olivares.test", "a-long-first-admin-passphrase"
	var session string
	var leafBefore [32]byte
	newPort := freeLoopbackPort(t)
	err := serve(deploymentPort, func() {
		if code, body := call(deploymentPort, "POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
			t.Fatalf("setup = %d %v", code, body)
		}
		_, login := call(deploymentPort, "POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		session, _ = login["token"].(string)
		// Moving the port is exposure, as the certificate is: with no step-up configured a
		// password-only administrator is refused before anything is saved.
		if code, body := call(deploymentPort, "PUT", "/v1/server/port", session, map[string]any{"port": newPort}); code != http.StatusConflict ||
			!strings.Contains(fmt.Sprint(body["error"]), "exposure_requires_step_up") {
			t.Fatalf("PUT port with no step-up policy = %d %v, want 409 exposure_requires_step_up", code, body)
		}
		_, enroll := call(deploymentPort, "POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // API route, a user contract
		secret, _ := enroll["secret"].(string)
		if code, body := call(deploymentPort, "POST", "/v1/auth/totp/activate", session, map[string]any{"code": totpNow(t, secret)}); code != http.StatusOK {
			t.Fatalf("activate TOTP = %d %v", code, body)
		}
		_, login = call(deploymentPort, "POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		_, done := call(deploymentPort, "POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": totpNow(t, secret)})
		session, _ = done["token"].(string)
		if code, body := call(deploymentPort, "PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
			t.Fatalf("step-up policy = %d %v", code, body)
		}
		leafBefore = served(deploymentPort)
		if code, body := call(deploymentPort, "GET", "/v1/server/address", session, nil); code != http.StatusOK ||
			body["port"] != float64(deploymentPort) || body["saved_port"] != float64(0) || body["port_set_by_deployment"] != false {
			t.Fatalf("GET /v1/server/address = %d %v, want port %d, nothing saved, not set by the deployment", code, body, deploymentPort)
		}
		if code, body := call(deploymentPort, "PUT", "/v1/server/port", session, map[string]any{"port": 70000}); code != http.StatusBadRequest ||
			!strings.Contains(fmt.Sprint(body), "from 1 to 65535") {
			t.Errorf("PUT port 70000 = %d %v, want 400 that names the range", code, body)
		}
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		takenPort := taken.Addr().(*net.TCPAddr).Port
		code, body := call(deploymentPort, "PUT", "/v1/server/port", session, map[string]any{"port": takenPort})
		_ = taken.Close()
		if code != http.StatusConflict || !strings.Contains(fmt.Sprint(body), "in use") {
			t.Errorf("PUT a port in use = %d %v, want 409 that says it is in use", code, body)
		}
		// The gRPC listener is this server's own: its port is in use too.
		grpcPort := listenPortOf(opts.grpcListen)
		if code, body := call(deploymentPort, "PUT", "/v1/server/port", session, map[string]any{"port": grpcPort}); code != http.StatusConflict {
			t.Errorf("PUT the gRPC port = %d %v, want 409", code, body)
		}
		if code, body := call(deploymentPort, "GET", "/v1/server/address", session, nil); code != http.StatusOK || body["saved_port"] != float64(0) {
			t.Fatalf("after the refusals GET = %d %v, want the server still here with nothing saved", code, body)
		}
		code, body = call(deploymentPort, "PUT", "/v1/server/port", session, map[string]any{"port": newPort})
		if code != http.StatusOK || body["restarting"] != true || body["saved_port"] != float64(newPort) {
			t.Fatalf("PUT port %d = %d %v, want 200, saved and restarting", newPort, code, body)
		}
		if _, err := os.Stat(filepath.Join(dir, savedPortFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("package install wrote a pending image request: %v", err)
		}
	})
	if !errors.Is(err, errSelfRestart) {
		t.Fatalf("the first start ended with %v, want the restart the saved port asked for", err)
	}

	// The package start uses its ordinary bind and never creates an image request.
	if err := serve(newPort, func() {
		if _, err := os.Stat(filepath.Join(dir, savedPortFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("package start touched the image handoff: %v", err)
		}
		code, body := call(newPort, "GET", "/v1/server/address", session, nil)
		if code != http.StatusOK || body["port"] != float64(newPort) || body["port_error"] != nil {
			t.Errorf("GET /v1/server/address on the new port = %d %v, want port %d and no error", code, body, newPort)
		}
		// The banner's address, which the CLI's own default target and the packages' readiness
		// check read (console.json, localEngineAt), names the new port.
		if origin, _, _ := localEngineAt(dir, nil); !strings.HasSuffix(origin, fmt.Sprintf(":%d", newPort)) {
			t.Errorf("the recorded console address after the port change = %q, want port %d", origin, newPort)
		}
		// A port-only change keeps the certificate: the server's own authority's leaf, the same one.
		if served(newPort) != leafBefore {
			t.Error("the port change replaced the served certificate")
		}
	}); err != nil {
		t.Fatalf("the start on the saved port: %v", err)
	}

	// Another program takes the saved port: the start serves the deployment's and says why.
	taken, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", newPort))
	if err != nil {
		t.Fatal(err)
	}
	if err := serve(deploymentPort, func() {
		code, body := call(deploymentPort, "GET", "/v1/server/address", session, nil)
		if code != http.StatusOK || body["port"] != float64(deploymentPort) || !strings.Contains(fmt.Sprint(body["port_error"]), fmt.Sprintf("Port %d", newPort)) {
			t.Errorf("GET /v1/server/address with the saved port taken = %d %v, want the deployment's port and why", code, body)
		}
	}); err != nil {
		t.Fatalf("a start whose saved port is taken did not serve the deployment's: %v", err)
	}
	_ = taken.Close()

	// From the host, with the engine stopped: show the address, then set the port back.
	exec := func(args ...string) (string, error) {
		cmd := newAdminCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetContext(context.Background())
		cmd.SetArgs(append([]string{"address", "--data-dir", dir}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	out, err := exec()
	if err != nil || !strings.Contains(out, fmt.Sprintf("Saved port:        %d", newPort)) {
		t.Fatalf("admin address = %v\n%s\nwant the saved port", err, out)
	}
	if _, err := exec("--port", "0"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("admin address --port 0 without --yes = %v, want a usage error", err)
	}
	out, err = exec("--port", "0", "--actor", "ops-oncall", "--reason", "console unreachable", "--yes")
	if err != nil || !strings.Contains(out, "Saved port:        none") {
		t.Fatalf("admin address --port 0 = %v\n%s\nwant no saved port", err, out)
	}
	// Removing the saved port removes the host's copy.
	if _, err := os.Stat(filepath.Join(dir, savedPortFile)); !os.IsNotExist(err) {
		t.Fatalf("the host's copy after --port 0: %v, want none", err)
	}
	if err := serve(deploymentPort, func() {
		if code, body := call(deploymentPort, "GET", "/v1/server/address", session, nil); code != http.StatusOK || body["port"] != float64(deploymentPort) || body["port_error"] != nil {
			t.Errorf("after the host recovery GET = %d %v, want the deployment's port and no error", code, body)
		}
	}); err != nil {
		t.Fatalf("the start after the host recovery: %v", err)
	}
}

// --listen names the interface; it names the port only when it names another than the default.
func TestConsolePortPlan(t *testing.T) {
	for _, tc := range []struct {
		plan consolePortPlan
		want string
	}{
		{consolePortPlan{deployment: ":8443"}, ":8443"},
		{consolePortPlan{deployment: ":8443", saved: 443}, ":443"},
		{consolePortPlan{deployment: "127.0.0.1:8443", saved: 9000}, "127.0.0.1:9000"},
		{consolePortPlan{deployment: "[::1]:8443", saved: 9000}, "[::1]:9000"},
		{consolePortPlan{deployment: ":9443", fixed: true, saved: 443}, ":9443"},
	} {
		if got := tc.plan.listen(); got != tc.want {
			t.Errorf("%+v.listen() = %q, want %q", tc.plan, got, tc.want)
		}
	}
}

// The host's copy of the saved port: digits and a newline, readable by the host's root step and written by the product
// alone, replaced atomically (no staged file left), and removed when no port is saved.
func TestSavedConsolePortRecord(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, savedPortFile)
	for _, port := range []int{9443, 10443} {
		if err := writeSavedConsolePort(dir, port); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != strconv.Itoa(port)+"\n" {
			t.Fatalf("record %q, %v, want %d", got, err, port)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o644 {
			t.Fatalf("record mode %v, %v: a regular file only its owner writes", info.Mode(), err)
		}
		if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
			t.Fatal("a staged copy was left beside the record")
		}
	}
	if err := writeSavedConsolePort(dir, 70000); err == nil {
		t.Fatal("a port out of range was recorded")
	}
	for range 2 { // removing an absent record is not an error
		if err := writeSavedConsolePort(dir, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("no saved port left a record: %v", err)
		}
	}
}

// notInContainer has the engine see no container for the test, whatever the test runs in.
func notInContainer(t *testing.T) {
	t.Helper()
	before := detectContainer
	detectContainer = func() bool { return false }
	t.Cleanup(func() { detectContainer = before })
}

// In a container the console listens on 8443 inside and people reach it at the port the
// container publishes (docker run -p 443:8443, Compose's ports:), which the engine cannot see
// or change. Moving the port inside would leave the mapping pointing at nothing, so the
// deployment sets it: the route refuses with a sentence that says to change the mapping and
// OLIVARES_PUBLIC_URL, a port saved before (a data volume from a package install, or
// `olivares admin address --port` from the host) never moves the listener, and the address
// the server names is the published one.
func TestContainerPortIsTheMapping(t *testing.T) {
	const published = "https://olivares.test" // -p 443:8443
	t.Setenv(publicURLEnv, published)
	prepareCompositionTestBoot(t)
	before := detectContainer
	detectContainer = func() bool { return true }
	t.Cleanup(func() { detectContainer = before })
	dir := t.TempDir()
	opts := serveOptions{dataDir: dir, engine: "sqlite"}
	holdLoopbackListeners(t, &opts)
	port := listenPortOf(opts.listen)
	opts.consoleDefaultPort = port // the image's :8443
	tokens := make(chan string, 1)
	announce := func(ctx context.Context, _ io.Writer, eng *engine, addr consoleAddress) error {
		var out bytes.Buffer
		err := announceSetup(ctx, &out, eng, addr, false)
		if token := bindAnnounceTokenRE.FindString(out.String()); token != "" {
			tokens <- token
		}
		return err
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // first contact, before the CA is trusted
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	call := func(method, path, bearer string, body any) (int, string, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, fmt.Sprintf("https://127.0.0.1:%d%s", port, path), bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		text, _ := io.ReadAll(resp.Body)
		out := map[string]any{}
		_ = json.Unmarshal(text, &out)
		return resp.StatusCode, string(text), out
	}
	serve := func(during func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- runEngine(ctx, io.Discard, opts, announce) }()
		// No deadline of its own: see the first test's serve above.
		for {
			select {
			case err := <-done:
				t.Fatalf("the engine ended before it answered: %v", err)
			case <-time.After(50 * time.Millisecond):
				resp, err := client.Get(fmt.Sprintf("https://127.0.0.1:%d/healthz", port))
				if err != nil {
					continue
				}
				resp.Body.Close()
				during()
				cancel()
				if err := <-done; err != nil {
					t.Fatalf("the engine ended with %v", err)
				}
				return
			}
		}
	}
	const email, password = "it@olivares.test", "a-long-first-admin-passphrase"
	var session string
	serve(func() {
		if code, text, _ := call("POST", "/v1/setup", "", map[string]any{"token": <-tokens, "email": email, "password": password}); code/100 != 2 {
			t.Fatalf("setup = %d %s", code, text)
		}
		_, _, login := call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		session, _ = login["token"].(string)
		if code, text, body := call("GET", "/v1/server/address", session, nil); code != http.StatusOK ||
			body["port"] != float64(port) || body["port_set_by_deployment"] != true || body["public_url"] != published {
			t.Errorf("GET /v1/server/address in a container = %d %s, want port %d set by the deployment and the published address", code, text, port)
		}
		// Changing the port asks the administrative step-up first, as the certificate does
		// (TestSavedConsolePortMovesTheListener): this administrator configures it and passes it,
		// so the answer is the container's own.
		_, _, enroll := call("POST", "/v1/auth/totp/enrol", session, map[string]any{}) //nolint:misspell // API route, a user contract
		secret, _ := enroll["secret"].(string)
		if code, text, _ := call("POST", "/v1/auth/totp/activate", session, map[string]any{"code": totpNow(t, secret)}); code != http.StatusOK {
			t.Fatalf("activate TOTP = %d %s", code, text)
		}
		_, _, login = call("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password})
		_, _, done := call("POST", "/v1/auth/totp/challenge", "", map[string]any{"mfa_token": login["mfa_token"], "code": totpNow(t, secret)})
		session, _ = done["token"].(string)
		if code, text, _ := call("PUT", "/v1/auth/step-up-policy", session, map[string]any{"admin_step_up": "totp"}); code != http.StatusOK {
			t.Fatalf("step-up policy = %d %s", code, text)
		}
		code, text, _ := call("PUT", "/v1/server/port", session, map[string]any{"port": 443})
		for _, want := range []string{"port_set_by_deployment", "publishes", "-p 443:", "OLIVARES_PUBLIC_URL"} {
			if code != http.StatusConflict || !strings.Contains(text, want) {
				t.Errorf("PUT /v1/server/port in a container = %d %s, want 409 that says %q", code, text, want)
			}
		}
	})
	// A port saved from the host does not move the listener inside the container.
	cmd := newAdminCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetContext(context.Background())
	cmd.SetArgs([]string{"address", "--data-dir", dir, "--port", fmt.Sprint(freeLoopbackPort(t)), "--actor", "ops-oncall", "--reason", "an old saved port", "--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("admin address --port: %v", err)
	}
	serve(func() {
		if code, text, body := call("GET", "/v1/server/address", session, nil); code != http.StatusOK ||
			body["port"] != float64(port) || body["port_error"] != nil {
			t.Errorf("GET /v1/server/address with a saved port in a container = %d %s, want port %d and no error", code, text, port)
		}
	})
}

// On the Server image the port stays 8443 until the image's firewall and security policy follow
// a change: a saved port would otherwise pass the probe and answer no one (row 4's measurement).
func TestServerImageKeepsItsPort(t *testing.T) {
	before := detectAppliance
	t.Cleanup(func() { detectAppliance = before })
	beforeContainer := detectContainer
	t.Cleanup(func() { detectContainer = beforeContainer })
	detectContainer = func() bool { return false }

	detectAppliance = func() bool { return false }
	if fixed, _ := portFixedBy(8443, 8443); fixed {
		t.Fatal("a host package with --listen=:8443 does not let the saved port apply")
	}
	detectAppliance = func() bool { return true }
	fixed, why := portFixedBy(8443, 8443)
	if !fixed || !strings.Contains(why, "Server image") || !strings.Contains(why, "443") {
		t.Fatalf("on the Server image portFixedBy = %v %q, want fixed with the sentence that says why", fixed, why)
	}
	if fixed, why := portFixedBy(9443, 8443); !fixed || !strings.Contains(why, "--listen") {
		t.Fatalf("--listen with another port = %v %q, want --listen named", fixed, why)
	}
}

func TestImagePortHandoffRequiresTheManagedServerImage(t *testing.T) {
	beforeContainer, beforeImage := detectContainer, detectAppliance
	t.Cleanup(func() { detectContainer, detectAppliance = beforeContainer, beforeImage })
	for _, tc := range []struct{ image, container, handoff bool }{
		{false, false, false}, {false, true, false}, {true, true, false}, {true, false, true},
	} {
		detectContainer = func() bool { return tc.container }
		detectAppliance = func() bool { return tc.image }
		t.Setenv("OLIVARES_IMAGE_PORT_HANDOFF", "1")
		if got := imagePortHandoff(); got != tc.handoff {
			t.Fatalf("image=%v container=%v handoff=%v", tc.image, tc.container, got)
		}
		t.Setenv("OLIVARES_IMAGE_PORT_HANDOFF", "")
		if imagePortHandoff() {
			t.Fatal("a deployment without the image helper entered the pending path")
		}
	}
	plan := consolePortPlan{deployment: ":8443", image: true, saved: 9556, approved: 9443}
	if got := plan.listen(); got != ":9443" {
		t.Fatalf("unapproved request selected: %s", got)
	}
}

func TestImagePortHandoffOfflineRecoveryNeedsTheInstalledUnit(t *testing.T) {
	beforeContainer, beforeImage := detectContainer, detectAppliance
	t.Cleanup(func() { detectContainer, detectAppliance = beforeContainer, beforeImage })
	detectContainer = func() bool { return false }
	detectAppliance = func() bool { return true }
	unit := filepath.Join(t.TempDir(), "olivares-console-port.service")
	const data = "/var/lib/olivares"
	if imagePortRecoveryAvailable(data, unit) {
		t.Fatal("an older Server image selected the port request file")
	}
	if err := os.WriteFile(unit, []byte("[Service]"), 0600); err != nil {
		t.Fatal(err)
	}
	if !imagePortRecoveryAvailable(data, unit) || imagePortRecoveryAvailable(t.TempDir(), unit) {
		t.Fatal("offline port recovery must select the image's managed data directory")
	}
	detectContainer = func() bool { return true }
	if imagePortRecoveryAvailable(data, unit) {
		t.Fatal("a container selected the image port request file")
	}
	detectContainer = func() bool { return false }
	detectAppliance = func() bool { return false }
	if imagePortRecoveryAvailable(data, unit) {
		t.Fatal("a package install selected the image port request file")
	}
}
