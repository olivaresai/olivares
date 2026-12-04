// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// PrepareContainer keeps the policy and credential guard in the engine. The caller
// mounts dir at the same path and runs args through its engine binary in a container
// with all capabilities dropped (--network=none when Policy.Offline is set, or the
// runtime's own network otherwise). Only the relay opens Unix sockets;
// the tool inherits the native runner's socket restrictions before it executes.
func PrepareContainer(ctx context.Context, policy Policy, argv []string) (args []string, dir string, waitReady func() error, release func(), err error) {
	ds, err := destinations(policy)
	if err != nil {
		return nil, "", nil, nil, err
	}
	p, err := startPolicyProxy(ctx, policy, ds, withCredential(policy), withOrigin(policy.Origin), withOpenNetwork(!policy.Offline))
	if err != nil {
		return nil, "", nil, nil, err
	}
	listener, closeRoute, err := listenUnix(ctx, filepath.Join(p.dir, "ready.sock"), "container relay readiness")
	if err != nil {
		p.close()
		return nil, "", nil, nil, err
	}
	release = func() { _ = listener.Close(); closeRoute(); p.close() }
	// The relay's key, in the file the caller names and mounts (Policy.KeyFile), or beside the
	// sockets for a launch that names none.
	keyFile := policy.KeyFile
	if keyFile == "" {
		keyFile = filepath.Join(p.dir, sessionKeyName)
	}
	if err := WriteKeyFile(keyFile, p.key); err != nil {
		release()
		return nil, "", nil, nil, err
	}
	if policy.KeyFile != "" {
		releaseProxy := release
		release = func() { _ = os.Remove(keyFile); releaseProxy() }
	}
	req := helperSpec{Container: true, Socket: p.socket, CAPEM: p.caPEM, Policy: policy, ReadyFD: 3, KeyFile: keyFile, Args: argv}
	payload, err := json.Marshal(req)
	if err != nil {
		release()
		return nil, "", nil, nil, err
	}
	waitReady = func() error {
		stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
		defer stop()

		deadline := time.Now().Add(30 * time.Second)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		if err := listener.SetDeadline(deadline); err != nil {
			return err
		}
		// The socket is at a path any process of the engine's user can connect to: only a
		// connection that presents the proxy's key, which the container's relay reads from
		// the mounted directory, is the relay's (AcceptKeyedReport).
		data, err := AcceptKeyedReport(ctx, listener, p.key, deadline)
		if err != nil {
			return err
		}
		if data != "ready\n" {
			return fmt.Errorf("container network relay did not report readiness: %s", strings.TrimSpace(data))
		}
		return nil
	}
	return []string{"__olivares_confine", containerArg, string(payload)}, p.dir, waitReady, release, nil
}

func runContainerHelper(payload string) int {
	// The same-uid tool must not write into its unfiltered relay via procfs.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		fmt.Fprintln(os.Stderr, "olivares: protect container relay:", err)
		return 126
	}

	var req helperSpec
	if err := json.Unmarshal([]byte(payload), &req); err != nil || !req.Container || req.Files != 0 || req.ReadyFD != 3 || len(req.Args) == 0 {
		fmt.Fprintln(os.Stderr, "olivares: invalid container relay request:", err)
		return 126
	}
	key, err := ReadKeyFile(containerKeyFile(req))
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: container relay key:", err)
		return 126
	}
	// The relay directory is mounted at the same path in the container: the helper reaches
	// ready.sock on its own view of it, through its own route (unixsock.Dial).
	conn, err := unixsock.Dial(context.Background(), filepath.Join(filepath.Dir(req.Socket), "ready.sock"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: container relay readiness:", err)
		return 126
	}
	// The engine takes the report only after the proxy's key (PrepareContainer).
	if _, err := io.WriteString(conn, key+"\n"); err != nil {
		_ = conn.Close()
		fmt.Fprintln(os.Stderr, "olivares: container relay readiness:", err)
		return 126
	}
	ready, err := conn.(*net.UnixConn).File()
	_ = conn.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: container relay readiness:", err)
		return 126
	}
	defer ready.Close()
	code, err := serveNamespace(req, ready)
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		if status, ok := exited.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return DieOfSignal(status.Signal())
		}
		return code
	}
	if err != nil {
		_, _ = fmt.Fprintf(ready, "container network relay failed: %v\n", err)
		fmt.Fprintln(os.Stderr, "olivares: container network relay failed:", err)
	}
	return code
}

// AcceptKeyedReport accepts connections on listener, where the engine waits for one report of a
// container's start, until one presents key and a newline, and returns what that connection
// sends after it (up to 1024 bytes). Every other connection is closed unread: another session can
// neither report for this one nor, by holding a connection open or sending something else, keep
// the session's own helper waiting, since each connection is read in a goroutine of its own. It
// returns the listener's error once its deadline passes or it is closed with no keyed report.
func AcceptKeyedReport(ctx context.Context, listener *net.UnixListener, key string, deadline time.Time) (string, error) {
	type report struct {
		data string
		err  error
	}
	reports := make(chan report, 1)
	stopped := make(chan error, 1)
	var first sync.Once
	go func() {
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				stopped <- err
				return
			}
			go func() {
				defer conn.Close()
				stopRead := context.AfterFunc(ctx, func() { _ = conn.Close() })
				defer stopRead()
				if conn.SetReadDeadline(deadline) != nil || !PresentsKey(conn, key) {
					return
				}
				data, err := io.ReadAll(io.LimitReader(conn, 1024))
				first.Do(func() { reports <- report{string(data), err} })
			}()
		}
	}()
	select {
	case r := <-reports:
		return r.data, r.err
	case err := <-stopped:
		return "", err
	}
}

// containerKeyFile is where a container's relay reads the proxy's key: the file PrepareContainer
// named, or the one beside the sockets.
func containerKeyFile(req helperSpec) string {
	if req.KeyFile != "" {
		return req.KeyFile
	}
	return filepath.Join(filepath.Dir(req.Socket), sessionKeyName)
}
