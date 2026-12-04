// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

const originHookArg = "fixture-origin-hook"

func init() {
	if len(os.Args) > 2 && os.Args[1] == originHookArg {
		os.Exit(runOriginHook(os.Args[2]))
	}
}

// runOriginHook is a session's tool that runs its hook as Claude Code runs one: through /bin/sh,
// the engine program's claude-hook, with a hook's payload on its input. The input is a socket
// pair the tool makes, as a Node runtime hands a child its standard streams: the hook reads a
// socket of the tool's domain, which the policy lets it, and never a pipe the shell made in the
// command domain, which it does not.
func runOriginHook(hook string) int {
	const payload = `{"session_id":"origin-hook","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"README.md"},"tool_response":{}}`
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		fmt.Printf("hook ran=false: %v\n", err)
		fmt.Println("done")
		return 0
	}
	writer, reader := os.NewFile(uintptr(fds[0]), "hook-input-writer"), os.NewFile(uintptr(fds[1]), "hook-input-reader")
	cmd := exec.Command("/bin/sh", "-c", `"$0" claude-hook`, hook) // #nosec G204 -- the test's own fixture
	cmd.Env = os.Environ()
	cmd.Stdin = reader
	err = cmd.Start()
	_ = reader.Close()
	if err == nil {
		_, werr := io.WriteString(writer, payload)
		_ = writer.Close() // the hook reads to the end of its input
		err = cmd.Wait()
		if err == nil {
			err = werr
		}
	} else {
		_ = writer.Close()
	}
	fmt.Printf("hook ran=%v\n", err == nil)
	fmt.Println("done")
	return 0
}

// A Claude Code session with no network policy calls the engine's hook decision endpoint from
// its hook: a process of the hook's own domain (on the Server appliance olivares_hook_t), which
// the tool started through a shell (olivares_cmd_t). That process is the run's, and its request
// is admitted; on the enforcing appliance this needs the engine to read the run's processes of
// those domains.
//
// It runs the real claude-hook of the engine's program OLIVARES_TEST_HOOK_PROGRAM names (the
// appliance's probe names /usr/bin/olivares), and skips where none is named.
func TestAHookOfTheSessionIsItsRun(t *testing.T) {
	hook := os.Getenv("OLIVARES_TEST_HOOK_PROGRAM")
	if hook == "" {
		t.Skip("SKIPPED, not passed: set OLIVARES_TEST_HOOK_PROGRAM to the engine's program to run its claude-hook from a session's tool")
	}
	m := New()
	tenant := model.NewTenantID()
	verdicts := make(chan error, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := m.RequestFromRun(r, tenant, "run-hook")
		select {
		case verdicts <- err:
		default:
		}
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(server.Close)
	program := os.Getenv("OLIVARES_TEST_CONTAINER_TOOL")
	if program == "" {
		var err error
		if program, err = os.Executable(); err != nil {
			t.Fatal(err)
		}
	}
	spec := LaunchSpec{Program: program, Args: []string{originHookArg, hook}, WaitDelay: time.Second, Env: []EnvVar{
		{Name: "OLIVARES_HOOK_PEP_URL", Value: server.URL + "/"},
		{Name: "OLIVARES_HOOK_PEP_TOKEN", Value: "olvsess_origin-hook-fixture"},
	}}
	if err := m.bindRunOrigin(tenant, "run-hook", &spec); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("the session did not start: %v", err)
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 10*time.Second)
		defer end()
		_ = proc.Stop(stop)
	}()
	var out strings.Builder
	timer := time.NewTimer(60 * time.Second)
	defer timer.Stop()
read:
	for {
		select {
		case frame, ok := <-proc.Output():
			if !ok {
				break read
			}
			out.Write(frame.Data)
			out.WriteByte('\n')
			if strings.Contains(out.String(), "done") {
				break read
			}
		case <-timer.C:
			t.Fatalf("the session's tool said nothing in time: %q", out.String())
		}
	}
	select {
	case err := <-verdicts:
		if err != nil {
			t.Fatalf("the session's own hook was refused: %v (the tool said %q)", err, out.String())
		}
	default:
		t.Fatalf("the session's hook never reached the endpoint: %q", out.String())
	}
}
