// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package agenttoolsapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/olivaresai/olivares/modules/sessions"
)

var (
	errSignInCallbackListenerMissing  = errors.New("sign-in child is not listening on the pinned loopback callback port")
	errSignInCallbackListenerMismatch = errors.New("loopback callback peer does not belong to the sign-in child")
	errLoopbackCallbackRedirect       = errors.New("loopback callback redirect refused")
)

type signInCallbackOwner struct {
	pid int
	// network is always nil here: a child has a network of its own on Linux only.
	network *sessions.ToolChildNetwork
}

func captureSignInCallbackOwner(pid int) signInCallbackOwner {
	return signInCallbackOwner{pid: pid}
}

// deliverOwnedLoopbackCallback on non-Linux hosts (unsupported for production server
// deployments) serves a one-person server only: on a host without Landlock,
// modules/sessions/tool_child_cover.go refuses to start sign-in children whenever two or
// more people use the server. It performs the same pinned-loopback, no-redirect HTTP GET
// without Linux /proc socket-owner verification so non-Linux builds keep compiling.
func deliverOwnedLoopbackCallback(ctx context.Context, _ signInCallbackOwner, pinnedHost string, pinnedPort int, pinnedPath, code, state string) (bool, error) {
	if pinnedPort < 1024 || pinnedPort > 65535 {
		return false, errors.New("invalid callback port")
	}
	if pinnedPath == "" {
		pinnedPath = "/"
	}
	portStr := strconv.Itoa(pinnedPort)
	type dialTarget struct {
		network, addr, urlHost string
	}
	var targets []dialTarget
	switch pinnedHost {
	case "::1":
		targets = []dialTarget{{"tcp6", net.JoinHostPort("::1", portStr), "[::1]:" + portStr}}
	case "localhost":
		targets = []dialTarget{
			{"tcp4", net.JoinHostPort("127.0.0.1", portStr), "localhost:" + portStr},
			{"tcp6", net.JoinHostPort("::1", portStr), "localhost:" + portStr},
		}
	default:
		targets = []dialTarget{{"tcp4", net.JoinHostPort("127.0.0.1", portStr), "127.0.0.1:" + portStr}}
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			var lastErr error
			for _, t := range targets {
				c, err := dialer.DialContext(dctx, t.network, t.addr)
				if err == nil {
					return c, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	vals := url.Values{}
	vals.Set("code", code)
	vals.Set("state", state)
	targetURL := fmt.Sprintf("http://%s%s?%s", targets[0].urlHost, pinnedPath, vals.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return false, withoutCallbackURL(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, withoutCallbackURL(err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, nil
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return true, errLoopbackCallbackRedirect
	}
	return false, fmt.Errorf("callback status %d", resp.StatusCode)
}
