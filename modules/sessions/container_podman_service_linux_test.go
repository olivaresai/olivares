// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// An engine that may gain no privilege cannot run rootless podman by itself (issue 420). When the
// account's own podman service is on, the image check, the start, the cgroup inspection and the
// removal of a session's container all go through it with a private XDG_RUNTIME_DIR and no user
// D-Bus address, and through nothing else otherwise.
func TestAPodmanThatCannotMapUsersUsesTheAccountsService(t *testing.T) {
	for name, c := range map[string]struct {
		cli           string
		cannotMap, on bool
		plainFile     bool
		writableDir   bool
		symlinkDir    bool
		badClientDir  bool
		env           map[string]string
		want          func(socket string) string
		wantWarn      bool
	}{
		"the packaged service":                 {cli: "podman", cannotMap: true, on: true, want: func(s string) string { return "unix://" + s }},
		"the service is off":                   {cli: "podman", cannotMap: true},
		"not a socket":                         {cli: "podman", cannotMap: true, plainFile: true},
		"writable podman directory":            {cli: "podman", cannotMap: true, on: true, writableDir: true},
		"linked podman directory":              {cli: "podman", cannotMap: true, on: true, symlinkDir: true},
		"unsafe client runtime directory":      {cli: "podman", cannotMap: true, on: true, badClientDir: true, wantWarn: true},
		"podman works by itself":               {cli: "podman", on: true},
		"docker":                               {cli: "docker", cannotMap: true, on: true},
		"the administrator names a service":    {cli: "podman", cannotMap: true, on: true, env: map[string]string{"CONTAINER_HOST": "unix:///run/other.sock"}, want: func(string) string { return "unix:///run/other.sock" }},
		"the administrator names a connection": {cli: "podman", cannotMap: true, on: true, env: map[string]string{"CONTAINER_CONNECTION": "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, unset := range []string{"CONTAINER_HOST", "CONTAINER_CONNECTION"} {
				t.Setenv(unset, "")
				if err := os.Unsetenv(unset); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("XDG_RUNTIME_DIR", "/run/user/ambient-bus")
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/ambient-bus/bus")
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			run, err := os.MkdirTemp("", "pod") // a socket's path has a short limit
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(run) })
			if err := os.Chmod(run, 0o700); err != nil {
				t.Fatal(err)
			}
			podDir := filepath.Join(run, "podman")
			if c.symlinkDir {
				realPod := filepath.Join(run, "real-podman")
				if err := os.Mkdir(realPod, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(realPod, podDir); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(podDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if c.writableDir {
				if err := os.Chmod(podDir, 0o777); err != nil {
					t.Fatal(err)
				}
			}
			socket := filepath.Join(podDir, "podman.sock")
			if c.on {
				l, err := net.Listen("unix", socket)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = l.Close() })
			}
			if c.plainFile {
				if err := os.WriteFile(socket, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			clientDir := filepath.Join(run, "podman-client")
			if c.badClientDir {
				if err := os.Mkdir(clientDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(clientDir, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			cannot, lookup := podmanCannotMapUsers, runtimeDirLookup
			podmanCannotMapUsers, runtimeDirLookup = func() bool { return c.cannotMap }, func() string { return run }
			t.Cleanup(func() { podmanCannotMapUsers, runtimeDirLookup = cannot, lookup })

			asked := filepath.Join(run, "asked")
			cli := filepath.Join(run, "bin", c.cli)
			if err := os.Mkdir(filepath.Dir(cli), 0o700); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\necho \"$1|${CONTAINER_HOST-none}|${XDG_RUNTIME_DIR-none}|${DBUS_SESSION_BUS_ADDRESS-none}\" >> '" + asked + "'\n" +
				"case \"$1\" in\n" +
				"  image) exit 0 ;;\n" +
				"  run) printf 'ready\\n'; cat >/dev/null; exit 0 ;;\n" +
				"  inspect) echo 1; exit 0 ;;\n" +
				"  rm) exit 0 ;;\n" +
				"  *) exit 125 ;;\n" +
				"esac\n"
			if err := os.WriteFile(cli, []byte(script), 0o700); err != nil { // #nosec G306 -- a test's stand-in program
				t.Fatal(err)
			}
			var warned bool
			rt := ContainerRuntime{
				Path:      cli,
				Image:     "localhost/olivares-session:test",
				ClientDir: clientDir,
				Warn:      func(string, ...any) { warned = true },
				foldersForTest: func(_ context.Context, _ []heldMount, argv []string) ([]string, string, func() error, func(), error) {
					return argv, "", func() error { return nil }, func() {}, nil
				},
			}
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			if _, err := rt.queryImage(ctx); err != nil {
				t.Fatal(err)
			}
			spec := containerSpec(t)
			var inspectGroup func() (string, error)
			spec.OnContainer = func(fn func() (string, error)) { inspectGroup = fn }
			p, err := NewContainerRunner(rt).Launch(ctx, spec)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			if inspectGroup == nil {
				t.Fatal("OnContainer was not wired on Launch")
			}
			select {
			case <-p.Output():
			case <-ctx.Done():
				t.Fatal("stand-in container never printed ready")
			}
			// Simulate the socket disappearing while the session runs: inspect and
			// remove must still use the client environment captured at launch.
			_ = os.Remove(socket)
			_, _ = inspectGroup()
			if p != nil {
				_ = p.Stop(context.Background())
			}

			if warned != c.wantWarn {
				t.Fatalf("Warn called = %v, want %v", warned, c.wantWarn)
			}
			wantHost := "none"
			wantXDG := "/run/user/ambient-bus"
			wantDBus := "unix:path=/run/user/ambient-bus/bus"
			if c.want != nil {
				wantHost = c.want(socket)
				if c.env["CONTAINER_HOST"] == "" {
					wantXDG = clientDir
					wantDBus = "none"
				}
			}
			raw, err := os.ReadFile(asked)
			if err != nil {
				t.Fatal(err)
			}
			did := map[string]bool{}
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				parts := strings.Split(line, "|")
				if len(parts) != 4 {
					t.Fatalf("unexpected log line %q", line)
				}
				verb, host, xdg, dbus := parts[0], parts[1], parts[2], parts[3]
				did[verb] = true
				if host != wantHost {
					t.Errorf("%s %s asked CONTAINER_HOST=%q, want %q", c.cli, verb, host, wantHost)
				}
				if xdg != wantXDG {
					t.Errorf("%s %s saw XDG_RUNTIME_DIR=%q, want %q", c.cli, verb, xdg, wantXDG)
				}
				if dbus != wantDBus {
					t.Errorf("%s %s saw DBUS_SESSION_BUS_ADDRESS=%q, want %q", c.cli, verb, dbus, wantDBus)
				}
			}
			for _, verb := range []string{"image", "run", "inspect", "rm"} {
				if !did[verb] {
					t.Errorf("%s %s never ran: %s", c.cli, verb, raw)
				}
			}
		})
	}
}

// The runtime directory where podmanService() finds podman.sock is covered by UserBusDirs
// for any confined child started at that moment.
func TestPodmanServiceDirectoryIsInUserBusCover(t *testing.T) {
	for _, unset := range []string{"CONTAINER_HOST", "CONTAINER_CONNECTION"} {
		t.Setenv(unset, "")
		_ = os.Unsetenv(unset)
	}
	run, err := os.MkdirTemp("", "podcov")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run) })
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(run, "systemd"), 0o700); err != nil {
		t.Fatal(err)
	}
	mgr, err := net.Listen("unix", filepath.Join(run, "systemd", "private"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := os.Mkdir(filepath.Join(run, "podman"), 0o700); err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(run, "podman", "podman.sock")
	pod, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pod.Close() })

	t.Setenv("XDG_RUNTIME_DIR", run)
	cannot := podmanCannotMapUsers
	podmanCannotMapUsers = func() bool { return true }
	t.Cleanup(func() { podmanCannotMapUsers = cannot })

	got := podmanService()
	if got != "unix://"+sockPath {
		t.Fatalf("podmanService() = %q, want %q", got, "unix://"+sockPath)
	}
	covered := coreconfine.UserBusDirs()
	if !slices.Contains(covered, run) {
		t.Fatalf("UserBusDirs() = %v, does not cover podmanService directory %q", covered, run)
	}
}

// Both the Debian "user namespace" message and the SELinux "/bus: permission denied" message
// when podman.socket is off point the operator to turning on the account's podman service.
func TestContainerEndedAnswerNamesPodmanServiceForUserNamespaceAndBusDenial(t *testing.T) {
	for _, stderrLine := range []string{
		"Error: cannot set user namespace\n",
		"Error: lstat /run/user/994/bus: permission denied\n",
	} {
		p := endedProcessSaying(stderrLine)
		err := containerEndedAnswer("podman", p, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "turn on the podman service of the server's account") {
			t.Fatalf("stderr %q -> %v; want podman service remedy", stderrLine, err)
		}
	}
}

type endedProcessStub struct{ out chan OutputFrame }

func endedProcessSaying(line string) *endedProcessStub {
	out := make(chan OutputFrame, 1)
	out <- OutputFrame{Stream: streamStderr, Data: []byte(line)}
	close(out)
	return &endedProcessStub{out: out}
}

func (s *endedProcessStub) PID() int                           { return 42 }
func (s *endedProcessStub) Send(context.Context, []byte) error { return nil }
func (s *endedProcessStub) Output() <-chan OutputFrame         { return s.out }
func (s *endedProcessStub) Stop(context.Context) error         { return nil }
func (s *endedProcessStub) Wait() (int, error)                 { return 125, nil }

// The engine of a test may be root or may gain privileges; the kernel's answer is read, not assumed.
func TestTheKernelSaysWhetherPodmanCanMapUsers(t *testing.T) {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skip("no /proc here")
	}
	want := strings.Contains(string(raw), "NoNewPrivs:\t1") && os.Geteuid() != 0
	if got := podmanCannotMapUsers(); got != want {
		t.Fatalf("podmanCannotMapUsers = %v, want %v", got, want)
	}
}
