// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// Where no service manager reloads the server (a container, a pod, an archive install), `olivares
// deactivate` signals it itself. Everywhere it asks the server and says what the server answers.
func TestDeactivateTellsTheRunningServerAndSaysWhatItAnswers(t *testing.T) {
	const community = "This server now runs with Olivares AI Community features"
	origKind, origGeteuid, origSettle := activateInstallKind, activateGeteuid, deactivateSettle
	t.Cleanup(func() { activateInstallKind, activateGeteuid, deactivateSettle = origKind, origGeteuid, origSettle })
	activateGeteuid = func() int { return 1000 }

	for _, tc := range []struct {
		name, kind string
		process    bool   // an `olivares serve` runs on this data directory
		down       bool   // its API does not answer
		deaf       bool   // it is signaled and keeps its license
		unclaimed  bool   // it has no administrator, so it left no credential to ask it with
		source     string // where the license it keeps comes from
		want       string
		wantErr    []string
	}{
		{name: "container", kind: installContainer, process: true, want: community},
		{name: "pod", kind: installKubernetes, process: true, want: community},
		{name: "archive", kind: installBinary, process: true, want: community},
		{name: "a server with no administrator yet", kind: installContainer, process: true, unclaimed: true, want: "could not ask the running server"},
		{name: "no server runs", kind: installContainer, down: true, want: "If it is running, restart it"},
		{name: "a server that does not apply it", kind: installContainer, process: true, deaf: true, source: licenseSourceDataDir,
			wantErr: []string{"still answers Olivares AI Engineer", "restart the server"}},
		{name: "a server with another license in its environment", kind: installContainer, process: true, deaf: true, source: licenseSourceEnvPath,
			wantErr: []string{"still answers Olivares AI Engineer", "OLIVARES_LICENSE_PATH=/etc/acme/old.key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hermeticLicense(t)
			activateInstallKind = func() string { return tc.kind }
			deactivateSettle = 20 * time.Second
			if tc.deaf {
				deactivateSettle = time.Second
			}
			key := strings.Join([]string{"OAI", "RUN11", "RUN22", "RUN33", "RUN44", "RUN55"}, "-")
			service := httptest.NewServer(activationtest.New(map[string]string{key: license.EditionEngineer}))
			defer service.Close()
			t.Setenv(activation.EnvBaseURL, service.URL)
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			act, err := activation.NewClient(service.URL, "1.0.5").Activate(context.Background(), activation.ActivateRequest{
				Key: key, Fingerprint: "fp-running-server", Hostname: "host", Version: "1.0.5",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := activation.WriteRefreshState(dir, &activation.RefreshState{InstanceID: act.InstanceID, RefreshToken: act.RefreshToken, Edition: license.EditionEngineer, State: activation.StateActive}); err != nil {
				t.Fatal(err)
			}

			reloaded := filepath.Join(t.TempDir(), "reloaded")
			if tc.process {
				startServeStandIn(t, dir, reloaded)
			}
			engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/console/license" || r.Header.Get("Authorization") != "Bearer local-test-credential" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				answer := map[string]string{"licensed_edition": license.EditionEngineer, "source": licenseSourceDataDir}
				if tc.deaf {
					answer["source"], answer["source_path"] = tc.source, "/etc/acme/old.key"
				} else if _, err := os.Stat(reloaded); err == nil {
					answer = map[string]string{"licensed_edition": license.EditionCommunity, "source": licenseSourceNone}
				}
				_ = json.NewEncoder(w).Encode(answer)
			}))
			defer engine.Close()
			if err := writeConsoleState(dir, consoleState{Version: consoleStateVersion, Listen: strings.TrimPrefix(engine.URL, "http://"), Insecure: true}); err != nil {
				t.Fatal(err)
			}
			if !tc.unclaimed {
				if err := os.WriteFile(filepath.Join(dir, localOperatorTokenFile), []byte("local-test-credential\nt_first\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.down {
				engine.Close()
			}

			var stdout, stderr bytes.Buffer
			cmd := &cobra.Command{Use: "deactivate"}
			cmd.SetContext(context.Background())
			cmd.SetIn(strings.NewReader(key + "\n"))
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			began := time.Now()
			err = runDeactivateCmd(cmd, []string{"-"}, dir, "")
			if took := time.Since(began); tc.unclaimed && took > deactivateSettle/2 {
				t.Errorf("it waited %s for an answer that cannot come", took)
			}

			if !strings.Contains(stdout.String(), "Activation released") {
				t.Fatalf("deactivate = %v, stdout %q, stderr %q", err, stdout.String(), stderr.String())
			}
			if got := strings.Contains(stdout.String(), community); got != (tc.want == community) {
				t.Errorf("says that the server runs with Community features = %v:\n%s", got, stdout.String())
			}
			if tc.process && !tc.deaf {
				// The signal is sent; the stand-in handles it when its sleep ends.
				for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					_, serr := os.Stat(reloaded)
					if serr == nil {
						break
					}
					if time.Now().After(end) {
						t.Errorf("the running server was not signaled: %v", serr)
						break
					}
				}
			}
			if tc.wantErr == nil {
				if err != nil || !strings.Contains(stdout.String(), tc.want) {
					t.Fatalf("deactivate = %v, stdout %q; want %q", err, stdout.String(), tc.want)
				}
				return
			}
			if exitcode.From(err) != exitcode.Degraded {
				t.Fatalf("deactivate = %v (exit %d), want exit %d", err, exitcode.From(err), exitcode.Degraded)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("deactivate = %q, want %q in it", err, want)
				}
			}
		})
	}
}

// startServeStandIn runs a process that looks like `olivares serve --data-dir <dir>` in /proc and
// creates reloaded when it gets SIGHUP: a shell named olivares that runs a script named serve.
func startServeStandIn(t *testing.T, dir, reloaded string) {
	t.Helper()
	work := t.TempDir()
	ready := filepath.Join(work, "ready")
	script := "trap ': > \"$RELOADED\"' HUP\n: > \"$READY\"\nwhile :; do sleep 0.05; done\n"
	if err := os.WriteFile(filepath.Join(work, "serve"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	server := exec.Command("/bin/sh")
	server.Args = []string{binaryName, "serve", "--data-dir", dir}
	server.Dir = work
	server.Env = append(os.Environ(), "RELOADED="+reloaded, "READY="+ready)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the stand-in server did not start")
		}
	}
}
