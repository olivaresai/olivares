// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A container CLI that ends before the container reported its folder check made no container,
// and only it knows why: the answer says what it said, at once, and blames no virtual machine.
// The stand-in fails as rootless podman does inside a service that may gain no privilege
// (issue 420).
func TestAContainerThatDidNotStartSaysWhatTheCLISaid(t *testing.T) {
	const secret = "sk-ant-api03-abcdefghijklmnop" // it has the shape of a credential
	const plain, plainLonger = "blue-door", "blue-door-seven"
	for name, c := range map[string]struct {
		cli, stderr string
		exit        string
		says        []string
		silent      []string
	}{
		"podman with a warning and an error record": {
			cli: "podman", exit: "125",
			stderr: `time="2026-12-20T10:00:00Z" level=warning msg="The cgroupv2 manager is set to systemd but there is no systemd user session available"
time="2026-12-20T10:00:00Z" level=error msg="running newuidmap: write to uid_map failed: Operation not permitted\n"
Error: cannot set user namespace`,
			says:   []string{"podman ended with exit status 125", "podman said: running newuidmap: write to uid_map failed: Operation not permitted; Error: cannot set user namespace", "NoNewPrivileges=true", "without container isolation"},
			silent: []string{"cgroupv2", "level=", "time="},
		},
		"podman with a warning alone": {
			cli: "podman", exit: "1",
			stderr: `time="2026-12-20T10:00:00Z" level=warning msg="no systemd user session"`,
			says:   []string{"podman said: no systemd user session"},
			silent: []string{"NoNewPrivileges"},
		},
		"docker": {
			cli: "docker", exit: "125", stderr: "docker: Cannot connect to the Docker daemon.",
			says:   []string{"docker ended with exit status 125", "docker said: docker: Cannot connect to the Docker daemon."},
			silent: []string{"NoNewPrivileges"},
		},
		"nothing said": {cli: "podman", exit: "125", says: []string{"podman ended with exit status 125", "It gave no reason."}},
		"a credential in what it said": {
			cli: "podman", exit: "125", stderr: "Error: bad value " + secret,
			says: []string{"podman said: Error: bad value"}, silent: []string{secret},
		},
		"values of the session that do not look like credentials": {
			cli: "podman", exit: "125", stderr: "Error: bad header " + plainLonger + " or " + plain,
			says: []string{"podman said: Error: bad header … or …"}, silent: []string{"blue-door", "seven"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			said := filepath.Join(dir, "said")
			if err := os.WriteFile(said, []byte(c.stderr), 0o600); err != nil {
				t.Fatal(err)
			}
			cli := filepath.Join(dir, c.cli)
			script := "#!/bin/sh\n[ \"$1\" = run ] || exit 0\ncat '" + said + "' >&2\nexit " + c.exit + "\n"
			if err := os.WriteFile(cli, []byte(script), 0o700); err != nil { // #nosec G306 -- a test's stand-in program
				t.Fatal(err)
			}
			spec := containerSpec(t)
			spec.Env = append(spec.Env, EnvVar{Name: "GATEWAY_WORD", Value: plain}, EnvVar{Name: "GATEWAY_WORDS", Value: plainLonger})
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			started := time.Now()
			p, err := NewContainerRunner(ContainerRuntime{Path: cli, Image: "localhost/olivares-session:test"}).Launch(ctx, spec)
			if p != nil {
				defer p.Stop(context.Background()) //nolint:errcheck // the launch's own error is what is judged
			}
			var answer *runErr
			if !errors.As(err, &answer) || answer.status != http.StatusBadGateway {
				t.Fatalf("Launch = %v, want an answer with status 502", err)
			}
			for _, s := range c.says {
				if !strings.Contains(answer.msg, s) {
					t.Errorf("the answer does not say %q: %s", s, answer.msg)
				}
			}
			for _, s := range append(c.silent, "virtual machine", "another user") {
				if strings.Contains(answer.msg, s) {
					t.Errorf("the answer says %q: %s", s, answer.msg)
				}
			}
			if took := time.Since(started); took > 15*time.Second {
				t.Errorf("the answer took %s: the CLI had ended", took)
			}
		})
	}
}
