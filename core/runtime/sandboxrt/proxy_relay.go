// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// maxGuestHead bounds what the relay reads of a connection before it has seen the job's key.
const maxGuestHead = 64 << 10

// maxSocketPath is the longest path a Unix socket binds to on Linux (sun_path, less its NUL).
const maxSocketPath = 107

// startProxyRelay transports bytes from the guest's sole mounted socket to the
// existing loopback proxy. It makes no destination or authorization decisions:
// HTTP and CONNECT both traverse the same per-job egress gate, unchanged. It serves
// only the job: a connection whose first request does not present the job's key
// (proxy_key.go) is answered 407 and closed before the relay dials the proxy.
// proxyAddr is the authority the engine hands the backend (sandbox:<key>@host:port).
func startProxyRelay(parent context.Context, path, proxyAddr string) (func(), error) {
	if len(path) > maxSocketPath {
		return nil, fmt.Errorf("sandboxrt: guest proxy socket path is %d bytes, over the 107-byte Unix socket limit; give the sandbox a shorter bundle_root", len(path))
	}
	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("sandboxrt: guest proxy transport: invalid proxy address")
	}
	key, _ := proxyURL.User.Password()
	if len(key) != jobKeyLength {
		return nil, fmt.Errorf("sandboxrt: guest proxy transport has no job key (fail-closed)")
	}
	ln, err := netbind.Listen(parent, "unix", path, netbind.Policy{
		Component: "sandbox-runtime", Purpose: "guest proxy transport", Protected: true,
	})
	if err != nil {
		return nil, fmt.Errorf("sandboxrt: cannot bind guest proxy socket: %w", err)
	}
	// The parent bundle is 0700; only its owner and the guest's explicit socket
	// mount can reach this inode. The unprivileged guest must be able to connect.
	if err := os.Chmod(path, 0o666); err != nil {
		_ = ln.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	var keyless sync.Once
	workers.Add(1)
	go func() {
		defer workers.Done()
		for {
			guest, err := ln.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer guest.Close()
				stopGuest := context.AfterFunc(ctx, func() { _ = guest.Close() })
				defer stopGuest()
				head, ok := admitGuest(guest, key)
				if !ok {
					keyless.Do(func() { logKeyless("guest relay socket") })
					_, _ = io.WriteString(guest, keylessAnswer)
					return
				}
				proxy, err := (&net.Dialer{}).DialContext(ctx, "tcp", proxyURL.Host)
				if err != nil {
					return
				}
				defer proxy.Close()
				stopProxy := context.AfterFunc(ctx, func() { _ = proxy.Close() })
				defer stopProxy()
				if _, err := proxy.Write(head); err != nil {
					return
				}
				done := make(chan struct{})
				go func() {
					_, _ = io.Copy(proxy, guest)
					_ = proxy.(*net.TCPConn).CloseWrite()
					close(done)
				}()
				_, _ = io.Copy(guest, proxy)
				_ = guest.Close()
				_ = proxy.Close()
				<-done
			}()
		}
	}()
	return func() { _ = ln.Close(); cancel(); workers.Wait() }, nil
}

// admitGuest reads the head of a guest connection's first request and reports whether it
// presents the job's key. It returns every byte it read from the guest, which the relay
// forwards first and unchanged; the proxy checks every later request on the connection.
func admitGuest(guest net.Conn, key string) ([]byte, bool) {
	var read bytes.Buffer
	_ = guest.SetReadDeadline(time.Now().Add(10 * time.Second))
	req, err := http.ReadRequest(bufio.NewReader(io.TeeReader(io.LimitReader(guest, maxGuestHead), &read)))
	_ = guest.SetReadDeadline(time.Time{})
	if err != nil || !presentsJobKey(req.Header, key) {
		return nil, false
	}
	return read.Bytes(), true
}
