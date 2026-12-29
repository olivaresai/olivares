// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestPrepareContainerRetainsEndpointAndCredentialPin(t *testing.T) {
	var hits atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); _, _ = io.WriteString(w, "bound") }))
	defer provider.Close()
	policy := Policy{Providers: []string{provider.URL}, CredentialSHA256: sha256.Sum256([]byte("bound-key"))}
	args, dir, ready, release, err := PrepareContainer(t.Context(), policy, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var req helperSpec
	if err := json.Unmarshal([]byte(args[2]), &req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(args[2], "CredentialSHA256") || !req.Container {
		t.Fatal("helper carries the credential digest or lost container mode")
	}
	// The container's relay holds the proxy's key, which it reads from the mounted directory.
	key, err := ReadSessionKey(filepath.Dir(req.Socket))
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy"}), DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialSessionProxy(ctx, req.Socket, key)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second * 5}
	for _, tc := range []struct {
		endpoint, key string
		want          int
	}{{provider.URL, "bound-key", 200}, {provider.URL, "wrong-key", 403}, {"http://127.0.0.1:1", "bound-key", 403}} {
		request, _ := http.NewRequest("GET", tc.endpoint, nil)
		request.Header.Set("Authorization", "Bearer "+tc.key)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != tc.want {
			t.Fatalf("status=%d want=%d", response.StatusCode, tc.want)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("provider requests=%d", hits.Load())
	}
	result := make(chan error, 1)
	go func() { result <- ready() }()
	c, err := dialSocket(filepath.Join(dir, "ready.sock"), testHangBound)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(c, key+"\nready\n")
	_ = c.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("proxy directory not removed: %v", err)
	}
}

func TestPrepareContainerRefusesEmptyPolicy(t *testing.T) {
	if _, _, _, _, err := PrepareContainer(t.Context(), Policy{}, []string{"tool"}); err == nil {
		t.Fatal("empty policy accepted")
	}
}

func TestContainerHelperDisablesDumping(t *testing.T) {
	cmd := exec.Command(os.Args[0], "__container_dumpable")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dumpable relay: %v %s", err, out)
	}
}

func TestPrepareContainerReadinessReason(t *testing.T) {
	_, dir, ready, release, err := PrepareContainer(t.Context(), Policy{Providers: []string{"https://example.com"}}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	key, err := ReadSessionKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := dialSocket(filepath.Join(dir, "ready.sock"), testHangBound)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(c, key+"\nsocket restrictions failed: test reason\n")
	c.Close()
	if err := ready(); err == nil || !strings.Contains(err.Error(), "test reason") {
		t.Fatalf("lost reason: %v", err)
	}
}

// A container's relay that never answers is refused at the same bound as the helper on this host.
func TestPrepareContainerReadinessIsBounded(t *testing.T) {
	shortReadiness(t, 200*time.Millisecond)
	_, _, ready, release, err := PrepareContainer(t.Context(), Policy{Providers: []string{"https://example.com"}}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	result := make(chan error, 1)
	go func() { result <- ready() }()
	select {
	case err := <-result:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("readiness ended by %v, want its deadline", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("a relay that never answers was not refused at the boundary's deadline")
	}
}

func TestPrepareContainerReadinessCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	_, _, ready, release, err := PrepareContainer(ctx, Policy{Providers: []string{"https://example.com"}}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cancel()
	result := make(chan error, 1)
	go func() { result <- ready() }()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("accepted canceled launch")
		}
		// Cancellation closes the listener. The readiness wait also has its own
		// deadline (ReadinessTimeout), and a timeout ending the wait is not cancellation working.
		if !errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("readiness ended by %v, want the cancellation closing the listener", err)
		}
	case <-time.After(testHangBound):
		t.Fatal("cancellation did not interrupt readiness")
	}
}

func TestContainerHelperReportsSetupFailure(t *testing.T) {
	args, _, ready, release, err := PrepareContainer(t.Context(), Policy{Providers: []string{"https://example.com"}}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var req helperSpec
	if err := json.Unmarshal([]byte(args[2]), &req); err != nil {
		t.Fatal(err)
	}
	req.Policy = Policy{}
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "__olivares_confine", containerArg, string(payload))
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("invalid policy accepted")
	}
	if err := ready(); err == nil || !strings.Contains(err.Error(), "bounded provider endpoint list") {
		t.Fatalf("lost setup failure: %v; stderr=%s", err, out)
	}
}

// The readiness socket is at a path any process of the engine's user can connect to. A peer
// that holds a connection open, and one that reports readiness without the proxy's key, are
// not the container's relay: the engine takes neither, and still takes the relay's report.
func TestPrepareContainerTakesReadinessOnlyFromItsRelay(t *testing.T) {
	_, dir, ready, release, err := PrepareContainer(t.Context(), Policy{Providers: []string{"https://example.com"}}, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	result := make(chan error, 1)
	go func() { result <- ready() }()
	holder, err := net.Dial("unix", filepath.Join(dir, "ready.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	forger, err := net.Dial("unix", filepath.Join(dir, "ready.sock"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(forger, strings.Repeat("a", sessionKeyLength)+"\nready\n")
	_ = forger.Close()
	select {
	case err := <-result:
		t.Fatalf("the engine stopped waiting on a report without the key: %v", err)
	case <-time.After(time.Second):
	}
	key, err := ReadSessionKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	relay, err := net.Dial("unix", filepath.Join(dir, "ready.sock"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(relay, key+"\nready\n")
	_ = relay.Close()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("the relay's own report, behind a held connection and a forged one: %v", err)
		}
	case <-time.After(testHangBound):
		t.Fatal("the relay's report was not taken while another connection was held open")
	}
}

func buildEgressEnvPrinter(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module envprinter\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tfor _, e := range os.Environ() {\n\t\tfmt.Println(e)\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "envprinter")
	// Static (CGO_ENABLED=0), so it cannot take the race sweep's GOFLAGS=-race, which needs cgo.
	cmd := exec.Command("go", "build", "-race=false", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build envprinter fixture: %v\n%s", err, out)
	}
	return bin
}

func makeEgressCopilotFixture(t *testing.T, nativeSrc, loaderContent string) (toolsRoot, binPath string) {
	t.Helper()
	var nodeArch string
	switch runtime.GOARCH {
	case "amd64":
		nodeArch = "x64"
	case "arm64":
		nodeArch = "arm64"
	default:
		t.Skipf("unsupported GOARCH %s", runtime.GOARCH)
	}
	toolsRoot = t.TempDir()
	relDir := filepath.Join(toolsRoot, "github-copilot", "1.0.115-linux-"+nodeArch)
	binPath = filepath.Join(relDir, "bin", "copilot")
	loaderPath := filepath.Join(relDir, "lib", "copilot", "node_modules", "@github", "copilot", "npm-loader.js")
	nativePath := filepath.Join(relDir, "lib", "copilot", "node_modules", "@github", "copilot-linux-"+nodeArch, "copilot")
	for _, d := range []string{filepath.Dir(binPath), filepath.Dir(loaderPath), filepath.Dir(nativePath)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	launcher := "#!/olivares-nonexistent-node/bin/node\n" +
		"'use strict';\n" +
		"// copilot on the Node.js installed with it (Olivares AI).\n" +
		"process.env.PATH = '/usr/local/bin:/usr/bin:/bin';\n" +
		"process.argv[1] = require('node:path').join(__dirname, '..', \"lib/copilot/node_modules/@github/copilot/npm-loader.js\");\n" +
		"require('node:module').runMain();\n"
	if err := os.WriteFile(binPath, []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loaderPath, []byte(loaderContent), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(nativeSrc)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(nativePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return toolsRoot, binPath
}

func TestContainerEgressAndOwnNetworkResolveManagedLauncherAndRefuseDrift(t *testing.T) {
	// Build a standalone native ELF binary rather than copying /usr/bin/env: on hosts using
	// multicall coreutils (e.g., rust-coreutils on Ubuntu), execveat(AT_EMPTY_PATH) sets
	// AT_EXECFN=/dev/fd/<n> and multicall coreutils rejects the utility-name mismatch.
	nativeSrc := buildEgressEnvPrinter(t)
	for _, tc := range []struct {
		name       string
		ownNetwork bool
		drift      bool
	}{
		{"bound relay unwraps managed launcher", false, false},
		{"own-network relay unwraps managed launcher", true, false},
		{"bound relay refuses drifted vendor script", false, true},
		{"own-network relay refuses drifted vendor script", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loader := "import.meta.resolve(`@github/copilot-${r}-${process.arch}`)\n"
			if tc.drift {
				loader = "console.log('drifted')\n"
			}
			toolsRoot, binPath := makeEgressCopilotFixture(t, nativeSrc, loader)
			policy := Policy{
				OwnNetwork:             tc.ownNetwork,
				ManagedToolsRoot:       toolsRoot,
				RefuseLauncherMismatch: true,
			}
			if tc.ownNetwork {
				ln, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				port := ln.Addr().(*net.TCPAddr).Port
				_ = ln.Close()
				policy.Controls = []string{fmt.Sprintf("http://127.0.0.1:%d/", port)}
			} else {
				policy.Providers = []string{"https://example.com"}
			}
			args, _, ready, release, err := PrepareContainer(t.Context(), policy, []string{binPath})
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			var cmd *exec.Cmd
			if tc.ownNetwork {
				cmd = exec.Command(os.Args[0], args...)
			} else {
				// Bound containerExecArg requires an empty capability bounding set (as runc
				// --cap-drop=ALL provides). Enter a private user namespace and empty the
				// bounding set before running the real container helper stages.
				cmd = exec.Command(os.Args[0], append([]string{"__container_drop_caps_exec"}, args[1:]...)...)
				cmd.SysProcAttr = &syscall.SysProcAttr{
					Cloneflags:  syscall.CLONE_NEWUSER,
					UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
					GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
				}
			}
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			readyErr := ready()
			waitErr := cmd.Wait()
			if tc.drift {
				if readyErr == nil || !strings.Contains(readyErr.Error(), "GitHub Copilot") || !strings.Contains(readyErr.Error(), "npm-loader.js") {
					t.Fatalf("readyErr = %v, want GitHub Copilot / npm-loader.js refusal (out=%q)", readyErr, out.String())
				}
				return
			}
			if readyErr != nil {
				t.Fatalf("readyErr = %v (out=%q)", readyErr, out.String())
			}
			if waitErr != nil {
				t.Fatalf("waitErr = %v (out=%q)", waitErr, out.String())
			}
			if !strings.Contains(out.String(), "COPILOT_AUTO_UPDATE=false") || !strings.Contains(out.String(), "PATH=/usr/local/bin:/usr/bin:/bin") {
				t.Fatalf("expected unwrapped copilot env, got:\n%s", out.String())
			}
			if tc.ownNetwork && strings.Contains(out.String(), "HTTP_PROXY=") {
				t.Fatalf("own-network relay unexpectedly injected HTTP_PROXY:\n%s", out.String())
			}
		})
	}
}
