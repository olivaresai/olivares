// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// TestASessionFindsNoEngineSocketPath (GUARDRAILS 31, the sockets
// part): a confined session child, on a server of one person and of two, reaches no socket of
// the engine. This test process stands for the engine: it listens on a unix socket in a
// directory of its own. The unconfined probe is the control: it lists the path and connects.
//
//   - A child on its own network (a session bound to its provider) does not find the engine's
//     path in its /proc/net/unix, and cannot connect to it.
//   - A child on the server's network (a session the engine does not hold to its provider, a
//     terminal) shares the server's network namespace, whose /proc/net/unix the kernel fills
//     with every socket bound in it: there the path is listed, and moot, because nothing it
//     names is reachable from the child (the owner's «moot» form of the row): the connect is
//     refused. Before a one-person child had its private view, it connected.
func TestASessionFindsNoEngineSocketPath(t *testing.T) {
	requireIsolationHost(t)
	// A short directory of the engine's own: a socket path has at most 107 bytes.
	dir, err := os.MkdirTemp("/tmp", "olv-engine-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "engine.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	if open, err := engineSocketFrom(t, LaunchSpec{Dir: t.TempDir(), WaitDelay: 2 * time.Second}, path); err != nil {
		t.Fatalf("unconfined control: %v", err)
	} else if open["listed"] != "yes" || open["connect"] != "ok" {
		t.Fatalf("unconfined control: %v; want the probe to list the engine's socket path and connect to it", open)
	}

	for _, people := range []int{2, 1} {
		serverOfPeople(t, nil, people)
		for _, kind := range []string{"a session or terminal on the server's network", "a session bound to its provider"} {
			who := fmt.Sprintf("%s on a server of %d", kind, people)
			folder := t.TempDir()
			spec := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true, Confinement: &confine.Policy{ReadWrite: []string{folder}}}
			if kind != "a session or terminal on the server's network" {
				spec.NetworkPolicy = &egress.Policy{Providers: []string{"http://127.0.0.1:11434"}}
			}
			got, err := engineSocketFrom(t, spec, path)
			if err != nil {
				if strings.Contains(err.Error(), "private view of processes") || spec.NetworkPolicy != nil {
					// Not started: it reads nothing (the refusal this host gives).
					t.Logf("%s: not started on this host: %v", who, err)
					continue
				}
				t.Fatalf("%s: %v", who, err)
			}
			if spec.NetworkPolicy != nil && got["listed"] != "no" {
				t.Errorf("%s, on a network of its own, reads the engine's socket path %s in its /proc/net/unix: listed %s", who, path, got["listed"])
			}
			if got["connect"] == "ok" || got["connect"] == "" {
				t.Errorf("%s connects to the engine's socket %s: %q, want it refused", who, path, got["connect"])
			}
			t.Logf("%s: listed %s, connect %s", who, got["listed"], got["connect"])
		}
	}
}

// engineSocketFrom runs the socket probe as a child launched by the native runner with spec
// and returns its answers by name, or the launch's refusal.
func engineSocketFrom(t *testing.T, spec LaunchSpec, path string) (map[string]string, error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spec.Program = self
	spec.Args = []string{"fixture-engine-socket-probe", path}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	code, werr := proc.Wait()
	got := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if name, rest, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			got[name] = rest
		} else if line = strings.TrimSpace(line); line != "" {
			got[line] = ""
		}
	}
	if _, done := got["probe-done"]; !done || code != 0 || werr != nil {
		t.Fatalf("the probe did not run to its end (exit %d, %v): %q", code, werr, out.String())
	}
	return got, nil
}
