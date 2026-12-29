// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUpstreamFromEnvReadsTheStandardVariables(t *testing.T) {
	for name, c := range map[string]struct {
		env    []string
		target string
		want   string
	}{
		"https":                {[]string{"HTTPS_PROXY=http://proxy.example:3128"}, "https://vendor.example", "http://proxy.example:3128"},
		"lower case":           {[]string{"https_proxy=http://proxy.example:3128"}, "https://vendor.example", "http://proxy.example:3128"},
		"http":                 {[]string{"HTTP_PROXY=http://proxy.example:3128"}, "http://vendor.example", "http://proxy.example:3128"},
		"other scheme":         {[]string{"HTTP_PROXY=http://proxy.example:3128"}, "https://vendor.example", ""},
		"all":                  {[]string{"ALL_PROXY=socks5://proxy.example:1080"}, "https://vendor.example", "socks5://proxy.example:1080"},
		"the scheme's own one": {[]string{"ALL_PROXY=socks5://proxy.example:1080", "HTTPS_PROXY=http://proxy.example:3128"}, "https://vendor.example", "http://proxy.example:3128"},
		"an empty one":         {[]string{"HTTPS_PROXY=", "https_proxy=http://proxy.example:3128"}, "https://vendor.example", "http://proxy.example:3128"},
		"no_proxy":             {[]string{"HTTPS_PROXY=http://proxy.example:3128", "NO_PROXY=internal.example"}, "https://git.internal.example", ""},
		"loopback":             {[]string{"HTTPS_PROXY=http://proxy.example:3128"}, "https://127.0.0.1:8443", ""},
	} {
		t.Run(name, func(t *testing.T) {
			target, err := url.Parse(c.target)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			via, err := UpstreamFromEnv(c.env).ProxyFor(target)
			if err != nil {
				t.Fatal(err)
			}
			if via != nil {
				got = via.String()
			}
			if got != c.want {
				t.Fatalf("a request for %s goes through %q, want %q", c.target, got, c.want)
			}
		})
	}
	if u := UpstreamFromEnv([]string{"PATH=/usr/bin", "NO_PROXY=internal.example"}); u != nil {
		t.Fatal("an environment that names no proxy gave one")
	}
	if via, err := (*Upstream)(nil).ProxyFor(&url.URL{Scheme: "https", Host: "vendor.example"}); via != nil || err != nil {
		t.Fatalf("no proxy at all = (%v, %v), want none", via, err)
	}
}

// tunnelProxy answers one CONNECT with answer and keeps what it was asked.
func tunnelProxy(t *testing.T, answer func(net.Conn)) (address string, asked <-chan *http.Request) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	requests := make(chan *http.Request, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		t.Cleanup(func() { _ = c.Close() })
		r, err := http.ReadRequest(bufio.NewReader(c))
		if err != nil {
			return
		}
		requests <- r
		answer(c)
	}()
	return l.Addr().String(), requests
}

func TestUpstreamDialOpensATunnelWithTheProxysCredential(t *testing.T) {
	// The proxy sends the destination's first bytes right behind its answer: none may be lost.
	address, asked := tunnelProxy(t, func(c net.Conn) {
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\nSSH-2.0-first")
		_ = c.Close()
	})
	u := UpstreamFromEnv([]string{"HTTPS_PROXY=http://olivares:pass%40word@" + address})
	via, err := u.ProxyFor(&url.URL{Scheme: "https", Host: "vendor.example:443"})
	if err != nil || via == nil {
		t.Fatalf("ProxyFor = (%v, %v), want the proxy", via != nil, err)
	}
	c, err := u.Dial(t.Context(), via, "vendor.example:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "SSH-2.0-first" {
		t.Fatalf("the tunnel carried (%q, %v), want the destination's first bytes", got, err)
	}
	r := <-asked
	if r.Method != http.MethodConnect || r.Host != "vendor.example:443" {
		t.Fatalf("the proxy was asked %s %s, want CONNECT vendor.example:443", r.Method, r.Host)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("olivares:pass@word")); r.Header.Get("Proxy-Authorization") != want {
		t.Fatal("the proxy did not get the credential its URL names")
	}
}

func TestUpstreamDialFailsWithoutNamingTheCredential(t *testing.T) {
	for name, answer := range map[string]func(net.Conn){
		"refused":     func(c net.Conn) { _, _ = io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n") },
		"no answer":   func(net.Conn) {},
		"not a proxy": func(c net.Conn) { _, _ = io.WriteString(c, "220 mail.example ESMTP\r\n"); _ = c.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			address, _ := tunnelProxy(t, answer)
			u := UpstreamFromEnv([]string{"HTTPS_PROXY=http://olivares:proxy-password@" + address})
			via, err := u.ProxyFor(&url.URL{Scheme: "https", Host: "vendor.example:443"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			c, err := u.Dial(ctx, via, "vendor.example:443")
			if err == nil {
				_ = c.Close()
				t.Fatal("a proxy that opened no tunnel gave a connection")
			}
			if strings.Contains(err.Error(), "proxy-password") {
				t.Fatal("the error holds the proxy's password")
			}
		})
	}
}

func TestUpstreamDialRefusesASchemeItCannotSpeak(t *testing.T) {
	u := UpstreamFromEnv([]string{"HTTPS_PROXY=ftp://proxy.example:21"})
	via, err := u.ProxyFor(&url.URL{Scheme: "https", Host: "vendor.example:443"})
	if err != nil || via == nil {
		t.Fatalf("ProxyFor = (%v, %v), want the proxy as it is written", via, err)
	}
	if c, err := u.Dial(t.Context(), via, "vendor.example:443"); err == nil {
		_ = c.Close()
		t.Fatal("a proxy of an unknown scheme gave a connection")
	}
}
