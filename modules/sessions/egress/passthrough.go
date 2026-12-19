// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
)

// The session proxy of a session that keeps this server's network (Policy.PassThrough).
//
// A Claude Code session on the vendor's own login whose inference goes through this engine's
// gateway runs on this server's network, with no namespace and no socket filter; when a secret
// is granted to its launcher it launches behind this proxy ONLY so the proxy adds the secret at
// its declared host. The proxy narrows nothing: a destination the policy does not declare is
// carried as is (an opaque CONNECT tunnel, or a forwarded plain request), resolved when asked.
// The declared hosts keep their handling (TLS opened there, the stand-in replaced by the value
// after the grant is asked, serveSecret), and the engine's control endpoints, which the child
// reaches directly, are refused through it.
//
// The child keeps this server's network, so it reaches the proxy on a loopback TCP port that
// every process of this server can reach. The proxy asks the client for no secret: the kernel
// says which process holds the other end of each connection, and only the run's own processes
// (the one its launch started, and its descendants) are served. The launch hands that question
// over in Policy.FromRun, the run's origin (the same that admits the session's bearer to the
// engine's control endpoints). Nothing a process of the run holds, its environment, its
// arguments or its files, opens the proxy to another process of the same user, confined or not.
// A connection that does not come from the run is answered 403 with one sentence that names
// nothing, and nothing about it is read or forwarded.

// notTheRunsProcess is the one answer to a connection that does not come from the run.
const notTheRunsProcess = "session proxy: this connection does not come from the session it serves"

func withPassThrough(fromRun func(context.Context, netip.AddrPort, netip.AddrPort) error) proxyOption {
	return func(p *proxy) { p.passThrough, p.fromRun = true, fromRun }
}

// peerKey carries a connection's admission in the context of every request on it.
type peerKey struct{}

// peerAdmission is one connection's answer to «does it come from the run?», asked once, at its
// first request, and kept for every later request on it.
type peerAdmission struct {
	once sync.Once
	ok   bool
	conn net.Conn
}

func (a *peerAdmission) admitted(ctx context.Context, p *proxy) bool {
	a.once.Do(func() {
		client, cerr := netip.ParseAddrPort(a.conn.RemoteAddr().String())
		server, serr := netip.ParseAddrPort(a.conn.LocalAddr().String())
		a.ok = cerr == nil && serr == nil && client.Addr().Unmap().IsLoopback() && p.fromRun != nil &&
			p.fromRun(ctx, client, server) == nil
	})
	return a.ok
}

// connAdmission gives each connection its admission, asked lazily.
func connAdmission(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, peerKey{}, &peerAdmission{conn: c})
}

// requireRunPeer serves a request only on a connection that comes from the run; any other is
// answered 403 before anything about it is read. A Proxy-Authorization a client sends anyway
// is never forwarded.
func (p *proxy) requireRunPeer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("Proxy-Authorization")
		admission, _ := r.Context().Value(peerKey{}).(*peerAdmission)
		if admission == nil || !admission.admitted(r.Context(), p) {
			http.Error(w, notTheRunsProcess, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// plainListener tracks each connection for the proxy's close; a pass-through connection
// presents no relay key (the run's origin says which process holds it instead).
type plainListener struct {
	net.Listener
	owner *proxy
}

func (l plainListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return l.owner.track(c)
}

var errControlDestination = errors.New("session proxy refuses a control endpoint")

// Check the resolved peer before connect, including names that resolve to a control address.
// Each run has its own connection pool and uses this dialer for both HTTP and CONNECT.
func newPassThroughTransport(controls map[string]bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	dialer.ControlContext = func(_ context.Context, _, address string, _ syscall.RawConn) error {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if controls[net.JoinHostPort(net.ParseIP(host).String(), port)] {
			return errControlDestination
		}
		return nil
	}
	return airgap.GuardTransport(&http.Transport{DialContext: dialer.DialContext, MaxIdleConns: 16,
		IdleConnTimeout: time.Minute, TLSHandshakeTimeout: 10 * time.Second})
}

func passThroughError(w http.ResponseWriter, err error) {
	passThroughErrorFor(w, "", err, nil)
}

func passThroughErrorFor(w http.ResponseWriter, host string, err error, onTLSError func(host, detail string)) {
	if errors.Is(err, errControlDestination) {
		http.Error(w, destinationDeniedMessage, http.StatusForbidden)
		return
	}
	if isUntrustedCertError(err) {
		if onTLSError != nil {
			onTLSError(host, untrustedCertDetail(err))
		}
		http.Error(w, strings.TrimSuffix(untrustedCertMessage(host), "\n"), http.StatusBadGateway)
		return
	}
	// Only a dial or a transport fails here today. A store or license refusal, were
	// one to reach this writer, is answered as the product answers it on every route.
	if status, message, ok := api.StoreErrorStatus(err); ok {
		http.Error(w, message, status)
		return
	}
	http.Error(w, "session destination unreachable", http.StatusBadGateway)
}

// servePassThrough carries a request for a destination the policy does not declare, as the
// child would have reached it without the proxy: a CONNECT as an opaque tunnel to its
// authority (never opened, so no secret is added there whatever its inner Host or SNI says),
// a plain request with an absolute URI forwarded as is. The run's stamp is never carried.
func (p *proxy) servePassThrough(w http.ResponseWriter, r *http.Request) {
	r.Header.Del(OriginHeader)
	if r.Method == http.MethodConnect {
		upstream, err := p.passTransport.DialContext(r.Context(), "tcp", r.Host)
		if err != nil {
			passThroughError(w, err)
			return
		}
		tracked, err := p.track(upstream)
		if err != nil {
			_ = upstream.Close()
			http.Error(w, "session proxy closed", http.StatusServiceUnavailable)
			return
		}
		raw, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = tracked.Close()
			return
		}
		if _, err = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err == nil {
			err = buffered.Flush()
		}
		if err != nil {
			_ = raw.Close()
			_ = tracked.Close()
			return
		}
		splice(&bufferedConn{Conn: raw, reader: buffered.Reader}, tracked)
		return
	}
	if !r.URL.IsAbs() || (r.URL.Scheme != "http" && r.URL.Scheme != "https") {
		http.Error(w, "session proxy: a request through the proxy names its destination", http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, hop := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade"} {
		out.Header.Del(hop)
	}
	answer, err := p.passTransport.RoundTrip(out)
	if err != nil {
		passThroughErrorFor(w, r.URL.Hostname(), err, p.onTLSError)
		return
	}
	defer answer.Body.Close()
	for k, vs := range answer.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	if p.onResponseHeaders != nil {
		p.onResponseHeaders(r.URL.Hostname(), answer.Header.Clone())
	}
	w.WriteHeader(answer.StatusCode)
	if _, err := io.Copy(streamingWriter{w}, answer.Body); err != nil {
		// The answer broke off (or the session left): the session's answer is aborted, never
		// ended as if it were whole (serveUpstream).
		panic(http.ErrAbortHandler)
	}
}

// splice copies both ways until either side ends, then closes both.
func splice(a, b net.Conn) {
	var once sync.Once
	done := make(chan struct{})
	end := func() { once.Do(func() { _ = a.Close(); _ = b.Close(); close(done) }) }
	go func() { _, _ = io.Copy(b, a); end() }()
	go func() { _, _ = io.Copy(a, b); end() }()
	<-done
}

// systemTrustFiles are where this server's CA bundle may be (the paths Go's crypto/x509 reads
// on Linux). The child's trust file is that bundle plus the run's own authority, so the tunnels
// the proxy does not open keep verifying the real servers.
var systemTrustFiles = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/ssl/cert.pem",
}

func systemTrust() []byte {
	if path := os.Getenv("SSL_CERT_FILE"); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			return b
		}
	}
	for _, path := range systemTrustFiles {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return b
		}
	}
	return nil
}

// StartPassThrough starts the pass-through proxy of a session that keeps this server's
// network and returns the variables the child's environment takes (the proxy, with no
// credential, for HTTP_PROXY and HTTPS_PROXY in both cases; NO_PROXY for this server's loopback
// names and the controls; the trust variables for a file of this server's bundle plus the run's
// authority) and the release that ends it. It serves only the connections policy.FromRun
// admits, and refuses to start without it.
//
// The trust file is written in trustDir, a folder the child reads at that path: a confined
// child's own TMPDIR, which its launch grants it and binds into its view of /tmp. "" keeps it
// in the proxy's own folder, which only a child that is not confined can read. The release
// removes it.
func StartPassThrough(ctx context.Context, policy Policy, trustDir string) (env []string, release func(), err error) {
	if !policy.PassThrough {
		return nil, nil, errors.New("session egress: StartPassThrough takes a pass-through policy")
	}
	if policy.FromRun == nil {
		return nil, nil, errors.New("session egress: a pass-through proxy needs the run's own check of who connects (Policy.FromRun)")
	}
	ds, err := destinations(policy)
	if err != nil {
		return nil, nil, err
	}
	p, err := startPolicyProxy(ctx, policy, ds, withCredential(policy),
		withControlDial(policy.ControlDial), withOrigin(policy.Origin), withPassThrough(policy.FromRun))
	if err != nil {
		return nil, nil, fmt.Errorf("session egress proxy: %w", err)
	}
	if trustDir == "" {
		trustDir = p.dir
	}
	trust, err := writeTrustFile(trustDir, append(append(systemTrust(), '\n'), p.caPEM...))
	if err != nil {
		p.close()
		return nil, nil, fmt.Errorf("session egress: the session's trust file: %w", err)
	}
	release = func() {
		p.close()
		_ = os.Remove(trust)
	}
	address := "http://" + p.addr
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		env = append(env, name+"="+address)
	}
	direct := []string{"localhost", "127.0.0.1", "::1"}
	for _, d := range ds {
		if d.control && !containsFold(direct, d.host) {
			direct = append(direct, d.host)
		}
	}
	value := strings.Join(direct, ",")
	env = append(env, "NO_PROXY="+value, "no_proxy="+value)
	for _, name := range driverfacts.TrustEnv {
		env = append(env, name+"="+trust)
	}
	env = append(env, "GIT_SSL_CAINFO="+trust)
	return env, release, nil
}

// writeTrustFile writes bundle to a new file of its own in dir (mode 0600: the child runs as
// the engine's user) and returns its path. A folder a person's sessions share holds one such
// file per run, each removed by its own release.
func writeTrustFile(dir string, bundle []byte) (string, error) {
	f, err := os.CreateTemp(dir, "session-trust-*.pem")
	if err != nil {
		return "", err
	}
	_, werr := f.Write(bundle)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
