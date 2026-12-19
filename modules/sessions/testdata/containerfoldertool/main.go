// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

// Command containerfoldertool is the tool stand-in of the container folder check on the enforcing image
// (appliance/test/lib/container-folders-guest.sh): it says what containerFolderFixture says, and links only the
// standard library. A copy of sessions.test as the tool links rs/xid (through the egress proxy), whose package init
// follows /sys/class/dmi/id when the session image's /etc/machine-id is empty: an AVC of olivares_tool_t that a real
// tool of the session does not cause (image run 43983969922). It says the same two lines whatever its arguments are,
// except the two the run-origin tests give their tool (run_origin_container_linux_test.go, run_origin_hook_linux_test.go),
// which it answers as the test binary's own copy does: those tests take this program from the same variable, and a
// stand-in that ignored the argument made no request, so the engine never saw the run's call (image run 44361962342).
package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"syscall"
)

// The arguments the run-origin tests start their tool with; their helpers of the same names are in package sessions.
const (
	originOnceArg = "fixture-origin-once"
	originHookArg = "fixture-origin-hook"
)

// originOnce is a container session's tool: one request to the engine's loopback endpoint raw names, its status,
// then done. Any other target is refused before a request: the status is then an error.
func originOnce(raw string) int {
	status := "error"
	if target, err := engineLoopback(raw); err == nil {
		if req, err := http.NewRequest(http.MethodPost, target.String(), nil); err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer run-origin-test-bearer")
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				status = fmt.Sprint(resp.StatusCode)
			}
		}
	}
	fmt.Println("status=" + status)
	fmt.Println("done")
	return 0
}

// engineLoopback is raw when it is an http or https URL of a loopback host and carries no user information: the
// engine's loopback endpoint a run-origin test gives its tool, by the engine's own rule (engineLoopbackEndpoints in
// package sessions).
func engineLoopback(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.User != nil || u.Host == "" {
		return nil, fmt.Errorf("%q is not an http or https URL of a host", raw)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%q is not on the engine's loopback", raw)
	}
	return u, nil
}

// originHook is a session's tool that runs its hook as Claude Code runs one: through /bin/sh, the engine program's
// claude-hook, with a hook's payload on its input. The input is a socket pair the tool makes, as a Node runtime hands a
// child its standard streams: the hook reads a socket of the tool's domain, which the policy lets it, and never a pipe
// the shell made in the command domain, which it does not (image run 44422665438).
func originHook(hook string) int {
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

func main() {
	if len(os.Args) > 2 {
		switch os.Args[1] {
		case originOnceArg:
			os.Exit(originOnce(os.Args[2]))
		case originHookArg:
			os.Exit(originHook(os.Args[2]))
		}
	}
	for _, marker := range []string{"held", "other"} {
		if _, err := os.Stat("marker-" + marker); err == nil {
			fmt.Println("where=" + marker)
		}
	}
	var st syscall.Stat_t
	if err := syscall.Stat(".", &st); err != nil {
		fmt.Println("stat:", err)
		os.Exit(1)
	}
	fmt.Printf("inside=%d:%d\n", st.Dev, st.Ino)
	fmt.Println("done")
}
