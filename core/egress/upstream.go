// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
	"golang.org/x/net/proxy"
)

// Upstream is the proxy a server goes out through, as the standard variables of an environment
// name it: HTTPS_PROXY and HTTP_PROXY, ALL_PROXY where one of them is absent, and NO_PROXY, in
// either case, with the meaning net/http gives them. A nil Upstream names no proxy.
//
// It is for a caller that dials on behalf of a child the server keeps off its own network: the
// child cannot reach the proxy itself. The proxy resolves the names it is asked for, so the caller
// judges a destination before it asks for it: nothing here does.
type Upstream struct {
	proxyFor func(*url.URL) (*url.URL, error)
	dialer   net.Dialer
}

// UpstreamFromEnv is the proxy env (NAME=value, as os.Environ) names, or nil when it names none.
func UpstreamFromEnv(env []string) *Upstream {
	first := func(names ...string) string {
		for _, name := range names {
			for _, kv := range env {
				if key, value, _ := strings.Cut(kv, "="); key == name && value != "" {
					return value
				}
			}
		}
		return ""
	}
	config := httpproxy.Config{
		HTTPProxy:  first("http_proxy", "HTTP_PROXY", "all_proxy", "ALL_PROXY"),
		HTTPSProxy: first("https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"),
		NoProxy:    first("no_proxy", "NO_PROXY"),
	}
	if config.HTTPProxy == "" && config.HTTPSProxy == "" {
		return nil
	}
	return &Upstream{proxyFor: config.ProxyFunc(), dialer: net.Dialer{Timeout: 10 * time.Second}}
}

// ProxyFor is the proxy a request for target goes through, or nil when it goes direct: no proxy is
// named for its scheme, NO_PROXY names its host, or it is on the loopback.
func (u *Upstream) ProxyFor(target *url.URL) (*url.URL, error) {
	if u == nil {
		return nil, nil
	}
	return u.proxyFor(target)
}

// DialProxy connects to via itself, a proxy ProxyFor gave, for a request sent to it whole.
func (u *Upstream) DialProxy(ctx context.Context, via *url.URL) (net.Conn, error) {
	c, err := u.dialer.DialContext(ctx, "tcp", proxyAddress(via))
	if err != nil {
		return nil, fmt.Errorf("egress: the server's proxy was not reached: %w", err)
	}
	return c, nil
}

// Dial opens a tunnel to address (host:port) through via, a proxy ProxyFor gave: CONNECT to an
// http or https proxy, the SOCKS5 request to a socks5 one. An error never holds the proxy's URL,
// which may carry its password.
func (u *Upstream) Dial(ctx context.Context, via *url.URL, address string) (net.Conn, error) {
	switch via.Scheme {
	case "http", "https":
		return u.connect(ctx, via, address)
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if via.User != nil {
			password, _ := via.User.Password()
			auth = &proxy.Auth{User: via.User.Username(), Password: password}
		}
		d, err := proxy.SOCKS5("tcp", proxyAddress(via), auth, &u.dialer)
		if err != nil {
			return nil, errors.New("egress: the server's SOCKS5 proxy could not be used")
		}
		c, ok := d.(proxy.ContextDialer)
		if !ok {
			return nil, errors.New("egress: the server's SOCKS5 proxy could not be used")
		}
		return c.DialContext(ctx, "tcp", address)
	}
	return nil, errors.New("egress: the server's proxy has a scheme that is not http, https, socks5 or socks5h")
}

// proxyAddress is the host:port of the proxy via, with its scheme's port when it names none.
func proxyAddress(via *url.URL) string {
	port := via.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[via.Scheme]
	}
	return net.JoinHostPort(via.Hostname(), port)
}

func (u *Upstream) connect(ctx context.Context, via *url.URL, address string) (net.Conn, error) {
	c, err := u.DialProxy(ctx, via)
	if err != nil {
		return nil, err
	}
	// The whole exchange ends with ctx: a proxy that accepts and never answers holds nothing.
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	tunnel, err := connectThrough(ctx, c, via, address)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return tunnel, nil
}

func connectThrough(ctx context.Context, c net.Conn, via *url.URL, address string) (net.Conn, error) {
	if via.Scheme == "https" {
		secured := tls.Client(c, &tls.Config{ServerName: via.Hostname(), MinVersion: tls.VersionTLS12})
		if err := secured.HandshakeContext(ctx); err != nil {
			return nil, fmt.Errorf("egress: TLS to the server's proxy: %w", err)
		}
		c = secured
	}
	r := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: address}, Host: address, Header: http.Header{}}
	if via.User != nil {
		password, _ := via.User.Password()
		r.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(via.User.Username()+":"+password)))
	}
	if err := r.Write(c); err != nil {
		return nil, fmt.Errorf("egress: ask the server's proxy for a tunnel: %w", err)
	}
	reader := bufio.NewReader(c)
	resp, err := http.ReadResponse(reader, r)
	if err != nil {
		return nil, fmt.Errorf("egress: the server's proxy gave no answer to a tunnel request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("egress: the server's proxy refused the tunnel: HTTP status %d", resp.StatusCode)
	}
	return &tunnelConn{Conn: c, reader: reader}, nil
}

// tunnelConn reads first what the proxy sent right behind its answer.
type tunnelConn struct {
	net.Conn
	reader *bufio.Reader
}

func (t *tunnelConn) Read(p []byte) (int, error) { return t.reader.Read(p) }
