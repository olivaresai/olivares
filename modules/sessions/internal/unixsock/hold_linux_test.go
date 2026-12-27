// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package unixsock

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// answering binds a unix socket at socket, through Route when its path is long, that answers
// every connection with one word.
func answering(t *testing.T, socket string) {
	t.Helper()
	route, done, err := Route(socket)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", route)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	t.Cleanup(func() { _ = l.Close(); done() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "answered")
			_ = c.Close()
		}
	}()
}

func said(t *testing.T, path string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, path)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	b, err := io.ReadAll(c)
	return string(b), err
}

// A held socket is reached again and again when its own path no longer leads to it, whatever the
// length of that path. The directory is moved away here, which needs no privilege; the session's
// helper covers it with a mount (modules/sessions/egress).
func TestHoldReachesTheSocketWhenItsPathNoLongerDoes(t *testing.T) {
	short, err := os.MkdirTemp("", "hold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short); _ = os.RemoveAll(short + "-away") })
	long := filepath.Join(t.TempDir(), strings.Repeat("a-long-directory-", 7))
	if len(long) <= PathMax {
		t.Fatalf("the long path is %d bytes, within the limit: the test would prove nothing", len(long))
	}
	for name, dir := range map[string]string{"short path": short, "path over the limit": long} {
		t.Run(name, func(t *testing.T) {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			socket := filepath.Join(dir, "proxy.sock")
			answering(t, socket)
			route, done, err := Hold(socket)
			if err != nil {
				t.Fatal(err)
			}
			defer done()
			if len(route) > PathMax {
				t.Fatalf("the route is %d bytes, over the limit for a unix socket: %s", len(route), route)
			}
			if err := os.Rename(dir, dir+"-away"); err != nil {
				t.Fatal(err)
			}
			if got, err := said(t, socket); err == nil {
				t.Fatalf("the path still answers %q: the test would prove nothing", got)
			}
			for range 2 {
				if got, err := said(t, route); err != nil || got != "answered" {
					t.Fatalf("through the held socket: %q %v, want its answer", got, err)
				}
			}
		})
	}
}

// The held descriptor is the socket and nothing else: it closes on exec, so no program a holder
// starts inherits it, and no path leads on from it to the directory it is in.
func TestHoldKeepsOnlyTheSocketAndClosesOnExec(t *testing.T) {
	dir, err := os.MkdirTemp("", "hold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "proxy.sock")
	answering(t, socket)
	route, done, err := Hold(socket)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := strconv.Atoi(strings.TrimPrefix(route, "/proc/self/fd/"))
	if err != nil {
		t.Fatalf("route %q is not a descriptor of this process", route)
	}
	if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("descriptor flags %#x %v, want close-on-exec", flags, err)
	}
	if at, err := os.Readlink(route); err != nil || at != socket {
		t.Fatalf("the descriptor is %q %v, want the socket %q", at, err, socket)
	}
	if _, err := os.Stat(route + "/.."); err == nil {
		t.Fatal("the held descriptor leads to the socket's directory")
	}
	done()
	done() // once: a second call closes nothing that took the number since
	if _, err := said(t, route); err == nil {
		t.Fatal("the route still answers after its descriptor was closed")
	}
}

// A link is not followed, even to a socket that answers, and nothing else in the socket's place
// is taken for it. A path with nothing at it is an error at once.
func TestHoldReachesNothingButTheSocketItself(t *testing.T) {
	dir, err := os.MkdirTemp("", "hold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	answering(t, socket)
	link, file := filepath.Join(dir, "link"), filepath.Join(dir, "file")
	if err := os.Symlink(socket, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := said(t, link); err != nil || got != "answered" {
		t.Fatalf("the link's own path: %q %v: the test would prove nothing", got, err)
	}
	for name, path := range map[string]string{"a link to the socket": link, "a file": file, "a directory": dir} {
		route, done, err := Hold(path)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got, err := said(t, route); err == nil {
			t.Errorf("%s was dialed as the socket and said %q", name, got)
		}
		done()
	}
	if route, done, err := Hold(filepath.Join(dir, "none")); err == nil {
		done()
		t.Errorf("nothing was held at %s", route)
	}
}

func TestHoldWithoutProcIsTheSocketsOwnPath(t *testing.T) {
	restore := ProcFDRoute
	ProcFDRoute = func() bool { return false }
	t.Cleanup(func() { ProcFDRoute = restore })
	route, done, err := Hold("/run/olivares/proxy.sock")
	if err != nil || route != "/run/olivares/proxy.sock" {
		t.Fatalf("Hold without /proc = %q %v, want the path itself", route, err)
	}
	done()
}
