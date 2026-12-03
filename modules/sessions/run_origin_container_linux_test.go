// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

const originOnceArg = "fixture-origin-once"

func init() {
	if len(os.Args) > 2 && os.Args[1] == originOnceArg {
		os.Exit(runOriginOnce(os.Args[2]))
	}
}

// runOriginOnce is a container session's tool: one request to url presenting its session
// bearer (as every session MCP and hook control call does; egress/proxy.go requires Bearer
// on control endpoints), its status, then done.
func runOriginOnce(url string) int {
	status := "error"
	if req, err := http.NewRequest(http.MethodPost, url, nil); err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer run-origin-test-bearer")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			status = fmt.Sprint(resp.StatusCode)
		}
	}
	fmt.Println("status=" + status)
	fmt.Println("done")
	return 0
}

// A container session with no network policy calls the engine's loopback endpoints its launch
// names, and its session's bearer is accepted from it. On a host that enforces SELinux it shares
// the host's network: its tool calls the endpoint itself, from a process the runtime started in
// the run's container, which is no descendant of the runtime's command the engine started. On
// any other host the container runner gives it the engine's relay, a policy it builds itself, and
// the request arrives through the engine's proxy for that relay. Either way the request is the
// run's. A process of another run is refused with the same bearer.
//
// It needs a real runtime (realContainerRuntime), and it runs on both kinds of host.
func TestContainerSessionOnTheHostNetworkIsItsRun(t *testing.T) {
	rt := realContainerRuntime(t)
	m := New()
	// The engine's data directory, when the environment names one (the appliance's probe): the
	// container's keys are then in the run's own directory there, as the engine keeps them.
	if data := os.Getenv("OLIVARES_TEST_CONTAINER_DATA"); data != "" {
		m = New(WithCredentialDataDir(data))
		t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(data, "run", "run-container")) })
	}
	tenant := model.NewTenantID()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := m.RequestFromRun(r, tenant, r.URL.Query().Get("run")); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	program := os.Getenv("OLIVARES_TEST_CONTAINER_TOOL")
	if program == "" {
		var err error
		if program, err = os.Executable(); err != nil {
			t.Fatal(err)
		}
	}
	// The session's MCP endpoint is on the engine's loopback: on an SELinux host the runtime
	// gives the container the host's network (runArgs); elsewhere the engine's relay carries
	// exactly that endpoint (engineLoopbackPolicy).
	target := server.URL + "/session/mcp?run=run-container"
	spec := LaunchSpec{Program: program, Args: []string{originOnceArg, target}, Isolation: IsolationContainer, WaitDelay: time.Second,
		EngineControls: []string{server.URL + "/session/mcp"}}
	if err := m.bindRunOrigin(tenant, "run-container", &spec); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	process, err := NewContainerRunner(rt).Launch(ctx, spec)
	if err != nil {
		t.Fatalf("the container session did not start: %v", err)
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 20*time.Second)
		defer end()
		_ = process.Stop(stop)
	}()
	var out strings.Builder
	timer := time.NewTimer(120 * time.Second)
	defer timer.Stop()
read:
	for {
		select {
		case frame, ok := <-process.Output():
			if !ok {
				break read
			}
			out.Write(frame.Data)
			out.WriteByte('\n')
			if strings.Contains(out.String(), "done") {
				break read
			}
		case <-timer.C:
			t.Fatalf("the container said nothing in time: %q", out.String())
		}
	}
	if !strings.Contains(out.String(), "status=200") {
		t.Fatalf("the run's own container process presenting its bearer was not admitted: %q", out.String())
	}
	other := startOriginClient(t)
	spec2 := LaunchSpec{}
	if err := m.bindRunOrigin(tenant, "run-other", &spec2); err != nil {
		t.Fatal(err)
	}
	spec2.OnStart(other.pid)
	if got := other.call(t, target); got != "403" {
		t.Fatalf("another run's process presenting the container run's bearer = %s, want 403", got)
	}
}

// A container session with no network policy, on a host where SELinux does not enforce, gets
// the engine's relay from the container runner, which builds that policy itself when it launches
// the container, after the launch was prepared. Its proxy runs in the engine and carries the
// session's calls to the engine's loopback endpoints, so it must stamp them with the run's origin
// as the proxy of a policy the launch built does: otherwise each call arrives from the engine
// itself, which is no process of the run.
func TestContainerRunnerStampsTheRelayItBuilds(t *testing.T) {
	m := New()
	tenant := model.NewTenantID()
	spec := LaunchSpec{Program: "/bin/true", Isolation: IsolationContainer, WaitDelay: time.Second,
		SessionMCPURL: "http://127.0.0.1:19710/session/mcp"}
	if err := m.bindRunOrigin(tenant, "run-relay", &spec); err != nil {
		t.Fatal(err)
	}
	stamp, ok := m.RunStamp(tenant, "run-relay")
	if !ok || stamp == "" {
		t.Fatal("the run has no origin")
	}
	var built *egress.Policy
	restore := prepareContainer
	prepareContainer = func(_ context.Context, p egress.Policy, _ []string) ([]string, string, func() error, func(), error) {
		built = &p
		return nil, "", nil, nil, errors.New("the test stops the launch once the relay is built")
	}
	t.Cleanup(func() { prepareContainer = restore })
	_, err := newContainerRunner(ContainerRuntime{Path: "/bin/true", Image: "olivares-test"}).Launch(context.Background(), spec)
	if built == nil {
		t.Fatalf("the container runner built no relay for a session with no network policy: %v", err)
	}
	if built.Origin != stamp {
		t.Fatalf("the relay the container runner built stamps %q, want the run's origin", built.Origin)
	}
}

// A container session's files that no other session may read, the keys of its relay and its
// folder check and the file the runtime writes its container's id in, are in the run's own
// directory under the data directory, never in the engine's temporary directory.
func TestContainerKeysAndIDAreInTheRunsOwnDirectory(t *testing.T) {
	data := t.TempDir()
	m := New(WithCredentialDataDir(data))
	tenant := model.NewTenantID()
	spec := LaunchSpec{Program: "/bin/true", Isolation: IsolationContainer, WaitDelay: time.Second,
		NetworkPolicy: &egress.Policy{Offline: true}}
	if err := m.bindRunOrigin(tenant, "run-keys", &spec); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(data, "run", "run-keys")
	if spec.KeyDir != runDir || filepath.Dir(spec.ContainerIDFile) != runDir {
		t.Fatalf("the container's key directory %q and id file %q, want both in %s", spec.KeyDir, spec.ContainerIDFile, runDir)
	}
	var relayKey string
	restore := prepareContainer
	prepareContainer = func(_ context.Context, p egress.Policy, _ []string) ([]string, string, func() error, func(), error) {
		relayKey = p.KeyFile
		return nil, "", nil, nil, errors.New("the test stops the launch once the relay is built")
	}
	t.Cleanup(func() { prepareContainer = restore })
	_, _ = newContainerRunner(ContainerRuntime{Path: "/bin/true", Image: "olivares-test"}).Launch(context.Background(), spec)
	if filepath.Dir(relayKey) != runDir {
		t.Fatalf("the relay's key is written at %q, want in %s", relayKey, runDir)
	}

	checkKey := filepath.Join(runDir, "check-test.key")
	args, dir, _, release, err := prepareContainerFoldersIn(context.Background(), checkKey, nil, []string{"tool"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(checkKey)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the check's key: %v, %v; want a file of mode 0600 where the caller asked", info, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the check's own directory, in the engine's temporary directory, holds a key: %v", err)
	}
	var request containerFoldersRequest
	if len(args) < 3 || json.Unmarshal([]byte(args[2]), &request) != nil || request.KeyFile != checkKey {
		t.Fatalf("the check is not told where its key is: %q", args)
	}
	release()
	if _, err := os.Stat(checkKey); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the check's key outlived its check: %v", err)
	}
}

// cidRefusingRuntime is a stand-in container CLI that does what podman and Docker do with
// --cidfile: it refuses a file that is there already, and otherwise writes the container's id
// in it; then it behaves as a container whose program says it is ready and waits.
const cidRefusingRuntime = `#!/bin/sh
case "$1" in
  rm) exit 0 ;;
  run)
    cid=
    prev=
    for arg in "$@"; do
      if [ "$prev" = "--cidfile" ]; then cid=$arg; fi
      prev=$arg
    done
    if [ -n "$cid" ]; then
      if [ -e "$cid" ]; then echo "Error: container id file exists. Ensure another container is not using it" >&2; exit 125; fi
      printf '%s' "$(printf '%064d' 7)" > "$cid"
    fi
    printf 'ready\n'
    while IFS= read -r line; do :; done
    exit 0
    ;;
esac
exit 64
`

// A companion of a container session (an MCP server it runs over stdio) is not the run's
// container: it must not be launched with the run's container id file, which the run's own
// container has written already and the runtime refuses, nor remove that file when it ends.
// Through a stand-in runtime that refuses an existing --cidfile, as podman does: the run's
// container starts, its companion starts, and the run's id file is still there when the
// companion has ended.
func TestAContainerSessionsCompanionStartsAndLeavesTheRunsIDFile(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "podman")
	if err := os.WriteFile(cli, []byte(cidRefusingRuntime), 0o700); err != nil {
		t.Fatal(err)
	}
	cr := newContainerRunner(ContainerRuntime{Path: cli, Image: "registry.example/olivares-session:test", foldersForTest: noContainerFolderCheck})
	m := New(WithCredentialDataDir(t.TempDir()))
	tenant := model.NewTenantID()
	spec := containerSpec(t)
	spec.Isolation, spec.WaitDelay = IsolationContainer, time.Second
	if err := m.bindRunOrigin(tenant, "run-companion", &spec); err != nil {
		t.Fatal(err)
	}
	ready := func(proc Process, who string) {
		t.Helper()
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		var out strings.Builder
		for {
			select {
			case frame, ok := <-proc.Output():
				if !ok {
					t.Fatalf("%s ended before it was ready: %q", who, out.String())
				}
				out.Write(frame.Data)
				if strings.Contains(out.String(), "ready") {
					return
				}
			case <-timer.C:
				t.Fatalf("%s said nothing in time: %q", who, out.String())
			}
		}
	}
	stop := func(proc Process) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = proc.Stop(ctx)
		_, _ = proc.Wait()
	}
	run, err := cr.Launch(context.Background(), spec)
	if err != nil {
		t.Fatalf("the run's container did not start: %v", err)
	}
	defer stop(run)
	ready(run, "the run's container")
	if _, err := os.Stat(spec.ContainerIDFile); err != nil {
		t.Fatalf("the run's container wrote no id file: %v", err)
	}
	companion := companionSpec(spec)
	companion.Program = spec.Program
	if companion.ContainerIDFile == spec.ContainerIDFile || companion.OnContainer != nil {
		t.Errorf("the companion carries the run's container id file (%q) or its group hook", companion.ContainerIDFile)
	}
	proc, err := cr.Launch(context.Background(), companion)
	if err != nil {
		t.Fatalf("the companion did not start: %v", err)
	}
	ready(proc, "the companion")
	stop(proc)
	if _, err := os.Stat(spec.ContainerIDFile); err != nil {
		t.Fatalf("the run's container id file is gone after its companion ended: %v", err)
	}
}
