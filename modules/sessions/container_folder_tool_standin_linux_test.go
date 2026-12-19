// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The enforcing image's probe gives the container folder tests and the run-origin tests one tool, the standard-library
// stand-in (testdata/containerfoldertool), through OLIVARES_TEST_CONTAINER_TOOL. The first image run that reached the
// run-origin tests there (44361962342) had a stand-in that ignored its arguments: the tool made no request and the
// engine never saw the run's call. The stand-in answers the two arguments those tests start their tool with as the
// test binary's own copy does, and says what the folder tests read for any other.
func buildFolderToolStandIn(t *testing.T) string {
	t.Helper()
	tool := filepath.Join(t.TempDir(), "tool")
	// The stand-in is static (CGO_ENABLED=0), so it cannot take the race sweep's GOFLAGS=-race, which needs cgo:
	// -race=false on the command line overrides it there and changes nothing elsewhere.
	build := exec.Command(hostGoTool(t), "build", "-race=false", "-trimpath", "-o", tool, "./testdata/containerfoldertool") // #nosec G204 -- the host's go command
	build.Env = hostGoEnv("CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the tool stand-in did not build: %v\n%s", err, out)
	}
	return tool
}

func TestTheFolderToolStandInMakesTheRequestARunOriginTestStartsItWith(t *testing.T) {
	tool := buildFolderToolStandIn(t)
	methods := make(chan string, 4)
	auths := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods <- r.Method
		auths <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	out, err := exec.Command(tool, originOnceArg, server.URL+"/session/mcp").CombinedOutput() // #nosec G204 -- the test's own build
	if err != nil {
		t.Fatalf("the stand-in failed: %v\n%s", err, out)
	}
	select {
	case method := <-methods:
		if method != http.MethodPost {
			t.Fatalf("the stand-in made a %s, want a POST: %q", method, out)
		}
		if auth := <-auths; !strings.HasPrefix(auth, "Bearer ") {
			t.Fatalf("the stand-in sent Authorization %q, want a Bearer header: %q", auth, out)
		}
	default:
		t.Fatalf("the stand-in made no request to the endpoint it was given: %q", out)
	}
	if got, want := string(out), "status=403\ndone\n"; got != want {
		t.Fatalf("the stand-in said %q, want %q", got, want)
	}
}

func TestTheFolderToolStandInRunsTheHookThroughAShellAsARunOriginTestStartsItWith(t *testing.T) {
	tool := buildFolderToolStandIn(t)
	dir := t.TempDir()
	hook := filepath.Join(dir, "hook")
	received := filepath.Join(dir, "received")
	// The hook says whether its input is a socket: the enforcing image lets the hook read the tool's socket, never a
	// pipe the shell made in the command domain.
	script := "#!/bin/sh\nif [ -S /dev/stdin ]; then printf 'socket ' > " + received + "; else printf 'not-a-socket ' > " + received +
		"; fi\nprintf '%s ' \"$1\" >> " + received + "\ncat >> " + received + "\n"
	if err := os.WriteFile(hook, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(tool, originHookArg, hook).CombinedOutput() // #nosec G204 -- the test's own build
	if err != nil {
		t.Fatalf("the stand-in failed: %v\n%s", err, out)
	}
	if got, want := string(out), "hook ran=true\ndone\n"; got != want {
		t.Fatalf("the stand-in said %q, want %q", got, want)
	}
	got, err := os.ReadFile(received)
	if err != nil {
		t.Fatalf("the hook program was not run: %v", err)
	}
	if !strings.HasPrefix(string(got), "socket ") {
		t.Fatalf("the hook's input was not the tool's socket: %q", got)
	}
	if !strings.HasPrefix(string(got), "socket claude-hook ") || !strings.Contains(string(got), `"hook_event_name":"PostToolUse"`) {
		t.Fatalf("the hook program did not get its subcommand and a hook's payload: %q", got)
	}
}

func TestTheFolderToolStandInSaysWhatTheFolderTestsReadForAnyOtherArgument(t *testing.T) {
	tool := buildFolderToolStandIn(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "marker-held"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tool, "anything", "else") // #nosec G204 -- the test's own build
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the stand-in failed: %v\n%s", err, out)
	}
	if !strings.HasPrefix(string(out), "where=held\ninside=") || !strings.HasSuffix(string(out), "\ndone\n") {
		t.Fatalf("the stand-in said %q", out)
	}
}

// The stand-in calls the engine's loopback endpoint a run-origin test names, and nothing else: given any other host it
// makes no request at all, not even through a proxy its environment names, and says the call failed.
func TestTheFolderToolStandInCallsNoEndpointButTheEnginesLoopback(t *testing.T) {
	tool := buildFolderToolStandIn(t)
	methods := make(chan string, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods <- r.Method + " " + r.URL.String()
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(proxy.Close)
	for _, target := range []string{
		"http://192.0.2.1/session/mcp",
		"http://engine.example.test/session/mcp",
		"http://user:secret@192.0.2.1/session/mcp",
		"ftp://127.0.0.1/session/mcp",
		"/session/mcp",
	} {
		cmd := exec.Command(tool, originOnceArg, target) // #nosec G204 -- the test's own build
		cmd.Env = append(os.Environ(), "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "NO_PROXY=", "no_proxy=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("the stand-in failed on %s: %v\n%s", target, err, out)
		}
		select {
		case request := <-methods:
			t.Errorf("the stand-in given %s made a request: %s", target, request)
		default:
		}
		if got, want := string(out), "status=error\ndone\n"; got != want {
			t.Errorf("the stand-in given %s said %q, want %q", target, got, want)
		}
	}
}
