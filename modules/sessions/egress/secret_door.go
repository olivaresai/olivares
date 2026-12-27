// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// A SECRET THAT AGENTS USE STAYS IN THE SERVER (GUARDRAILS.md checks 2, 4, 8, 23).
//
// The session holds a stand-in in the secret's variable. The session proxy, which runs in
// the engine, puts the value in its place in a header of a request whose decrypted URL and
// Host name the one HTTPS address the secret declares, after it asked whether the grant
// still stands (SecretDoor.Use). The stand-in sent to any other destination of the
// session, or in a URL, is refused and reported once. An answer that repeats the value, in
// a header or in the body, raw, base64 or URL-encoded, reaches the session with the
// stand-in in the same form in its place (answerScrubber). It is the mechanism the provider
// key has (credential.go): the same guard, one entry more per secret, and no value kept
// between requests.
//
// What 0.10 does not replace, so the request fails at the service: Basic authorization, a
// stand-in in a request body, a stand-in that is only part of a header's value.

// MaxSecretDoors bounds the secrets one session's proxy adds: the most a launch may name
// (modules/sessions maxSecretEnv). A policy with more refuses the launch.
const MaxSecretDoors = 32

// SecretDoor is one secret that agents use which the server adds to this session's
// requests. The session holds a stand-in in the secret's variable; the proxy,
// which runs in the engine, puts the value in its place on a request to Address, and
// nowhere else. No value is kept here: the proxy asks for it at each use.
type SecretDoor struct {
	// Name is the secret's name in the organization's store, for a report. Never a value.
	Name string
	// Address is the one HTTPS address where the secret is used: https://host[:port].
	Address string
	// StandInSHA256 is the digest of the stand-in the session holds. The stand-in itself
	// is not kept.
	StandInSHA256 [sha256.Size]byte
	// Use is asked at every request that carries the stand-in to Address. It answers the
	// value to put in its place, as the store holds it now, or the sentence the request is
	// answered with instead: the grant ended, the store cannot open the value. The proxy
	// clears its copy of the value when the request ends.
	Use func(context.Context) (value []byte, refusal string)
	// OnTLSError is notified when an upstream HTTPS request to Address fails TLS
	// certificate verification against the server's trust store. It receives only the
	// destination host and a safe static verification reason — never a secret value or
	// stand-in — so the engine can log and record why the secret was not delivered.
	OnTLSError func(host, detail string)
}

// isUntrustedCertError reports whether err is a TLS certificate verification failure
// against the server's trust store.
func isUntrustedCertError(err error) bool {
	if err == nil {
		return false
	}
	var unverified *tls.CertificateVerificationError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	var sysRoots x509.SystemRootsError
	return errors.As(err, &unverified) ||
		errors.As(err, &unknownAuth) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &sysRoots)
}

// untrustedCertDetail classifies a TLS verification error into a safe, non-secret
// diagnostic label for structured engine logs and run ledger entries.
func untrustedCertDetail(err error) string {
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &unknownAuth) {
		return "unknown certificate authority"
	}
	var hostErr x509.HostnameError
	if errors.As(err, &hostErr) {
		return "certificate hostname mismatch"
	}
	var certInvalid x509.CertificateInvalidError
	if errors.As(err, &certInvalid) {
		return "certificate invalid or expired"
	}
	var sysRoots x509.SystemRootsError
	if errors.As(err, &sysRoots) {
		return "system root certificates unavailable"
	}
	return "certificate verification failed"
}

// untrustedCertMessage is the user- and agent-facing sentence returned when the server
// refuses to forward a request because the upstream TLS certificate is not trusted.
func untrustedCertMessage(host string) string {
	target := host
	if target == "" {
		target = "the destination"
	}
	return "session request denied: the server does not trust the certificate of " + target +
		", so it sent nothing there. An administrator adds the authority that signed that certificate to the server's trust store and restarts Olivares AI.\n"
}

// secretEntry is a door with its address read once.
type secretEntry struct {
	SecretDoor
	host, port string
}

// secretAddress reads the address a secret declares, https://host[:port] with no path,
// query or user, or reports that it is not one. localhost and an address that GrantRefused
// names are never a secret's address; a name is judged on the addresses the proxy pins.
func secretAddress(raw string) (host, port string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", "", false
	}
	host, port = strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = "443"
	}
	n, err := strconv.Atoi(port)
	if host == "" || host == "localhost" || strings.ContainsAny(host, "*%\\\r\n\x00") || err != nil || n < 1 || n > 65535 {
		return "", "", false
	}
	if ip := net.ParseIP(host); ip != nil && GrantRefused([]net.IP{ip}) != "" {
		return "", "", false
	}
	return host, strconv.Itoa(n), true
}

// secretEntries are the guard's entries for a policy's secrets. One whose address cannot
// be read keeps its entry: its stand-in is then refused wherever it is sent.
func secretEntries(doors []SecretDoor) []secretEntry {
	entries := make([]secretEntry, 0, len(doors))
	for _, door := range doors {
		host, port, _ := secretAddress(door.Address)
		entries = append(entries, secretEntry{SecretDoor: door, host: host, port: port})
	}
	return entries
}

// withSecrets adds the addresses the policy's secrets declare to its destinations. An
// address the session already reaches keeps what it was and takes the secret too, except
// the session's provider and the engine's own endpoints, which never receive a secret. An
// address that cannot be read is left out. It never fails the launch.
func withSecrets(out []destination, p Policy) []destination {
	for _, door := range p.Secrets {
		host, port, ok := secretAddress(door.Address)
		if !ok {
			continue
		}
		at := slices.IndexFunc(out, func(d destination) bool { return d.host == host && d.port == port })
		switch {
		case at < 0:
			out = append(out, destination{secret: true, secretOnly: true, host: host, port: port, scheme: "https"})
		case out[at].provider, out[at].control, out[at].scheme != "https":
			// Provider and control destinations never receive a granted secret.
		default:
			out[at].secret = true
		}
	}
	return out
}

// doors are the guard's entries for secrets; none once the proxy has closed.
func (g *credentialGuard) doors() []secretEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.secrets
}

// standIn is one header value that carries a secret's stand-in.
type standIn struct {
	door   int    // the entry it stands for
	header string // the header's name as the request holds it
	index  int    // which of that header's values
	scheme string // "Bearer " when the stand-in follows it, else ""
}

// doorOf is the entry value is the stand-in of, or -1.
func doorOf(doors []secretEntry, value string) int {
	if value == "" {
		return -1
	}
	sum := sha256.Sum256([]byte(value))
	for i := range doors {
		if subtle.ConstantTimeCompare(sum[:], doors[i].StandInSHA256[:]) == 1 {
			return i
		}
	}
	return -1
}

// standIns finds where a request carries a stand-in: each header value that is one, whole
// or after a bearer scheme, and the first entry whose stand-in is a query value or a path
// segment (inURL, else -1).
func standIns(doors []secretEntry, r *http.Request) (inHeaders []standIn, inURL int) {
	for name, values := range r.Header {
		for i, value := range values {
			scheme, credential := credentialValue("Authorization", value)
			if door := doorOf(doors, credential); door >= 0 {
				inHeaders = append(inHeaders, standIn{door: door, header: name, index: i, scheme: scheme})
			}
		}
	}
	for _, values := range r.URL.Query() {
		for _, value := range values {
			if door := doorOf(doors, value); door >= 0 {
				return inHeaders, door
			}
		}
	}
	for _, segment := range strings.Split(r.URL.Path, "/") {
		if door := doorOf(doors, segment); door >= 0 {
			return inHeaders, door
		}
	}
	return inHeaders, -1
}

// serveSecret answers a request that carries a secret's stand-in and reports whether it
// did. To the secret's own address, in a header, with no session token beside it: it asks
// for the value, puts it in place of the stand-in and forwards the request. Anywhere else,
// in a URL, or beside the token: 403, nothing forwarded, and one report. A request with no
// stand-in is left to the caller, unasked.
func (p *proxy) serveSecret(w http.ResponseWriter, r *http.Request, d destination, forward http.Handler) bool {
	doors := p.guard.doors()
	if len(doors) == 0 {
		return false
	}
	inHeaders, inURL := standIns(doors, r)
	deny := func(door int, where string) bool {
		// A fixed label, never a name the session chose, and never the stand-in.
		p.guard.report(Refusal{Host: d.host, Header: where, Token: true, Secret: doors[door].Name})
		http.Error(w, "session credential denied", http.StatusForbidden)
		return true
	}
	if inURL >= 0 {
		// The value goes only into a header: a URL comes back in a redirect and lands in logs.
		return deny(inURL, "URL")
	}
	if len(inHeaders) == 0 {
		return false
	}
	for _, s := range inHeaders {
		if door := doors[s.door]; !d.secret || door.host != d.host || door.port != d.port {
			return deny(s.door, "header")
		}
	}
	// The session's token goes to the provider and nowhere else: a request that carries it
	// beside a stand-in is refused as the token's refusal, before anybody is asked for the
	// value.
	if where := p.guard.carriesToken(r); where != "" {
		p.guard.refuse(d.host, where, true)
		http.Error(w, "session credential denied", http.StatusForbidden)
		return true
	}
	if strings.EqualFold(r.Method, http.MethodTrace) {
		// A TRACE answer repeats the request, and this proxy writes the value into it.
		http.Error(w, "session request denied: TRACE to a secret's address is not forwarded", http.StatusForbidden)
		return true
	}
	values := make([]string, len(doors))
	var forms []answerForm
	for _, s := range inHeaders {
		if values[s.door] == "" {
			value, refusal := []byte(nil), ""
			if use := doors[s.door].Use; use != nil {
				value, refusal = use(r.Context())
			}
			if refusal == "" && len(value) == 0 {
				refusal = "session secret denied: the server has no value to add for " + doors[s.door].Name
			}
			if refusal != "" {
				clear(value)
				http.Error(w, refusal, http.StatusForbidden)
				return true
			}
			values[s.door] = string(value)
			clear(value)
			// The header holds the stand-in until the next line puts the value there.
			_, held := credentialValue("Authorization", r.Header[s.header][s.index])
			forms = append(forms, answerForms(values[s.door], held)...)
		}
		r.Header[s.header][s.index] = s.scheme + values[s.door]
	}
	// A part of an answer could hold a part of the value, which no form matches: the whole
	// answer is asked for.
	r.Header.Del("Range")
	r.Header.Del("If-Range")
	// The session's own Accept-Encoding goes too: the transport then asks for gzip itself and
	// opens it, so the answer reaches the scrubber as text it reads. An answer the session asked
	// for compressed (a client that sends Accept-Encoding by default) would otherwise arrive
	// encoded and be refused as unreadable.
	r.Header.Del("Accept-Encoding")
	// The proxy checks the service's certificate against the authorities the server's
	// operating system trusts. When it does not hold, no byte of the request was sent, and
	// the answer says so instead of the transport's own words.
	untrusted := &atomic.Bool{}
	reported := &atomic.Bool{}
	r = r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if isUntrustedCertError(err) {
				untrusted.Store(true)
				if reported.CompareAndSwap(false, true) {
					detail := untrustedCertDetail(err)
					seenDoor := make([]bool, len(doors))
					for _, s := range inHeaders {
						if !seenDoor[s.door] {
							seenDoor[s.door] = true
							if fn := doors[s.door].OnTLSError; fn != nil {
								fn(d.host, detail)
							}
						}
					}
					if p.onTLSError != nil {
						p.onTLSError(d.host, detail)
					}
				}
			}
		},
	}))
	answer := &secretAnswerWriter{streamingWriter: streamingWriter{w}, scrub: newAnswerScrubber(forms), host: d.host, untrusted: untrusted}
	forward.ServeHTTP(answer, r)
	answer.finish()
	return true
}

// serveSecretDestinationUpstream forwards a request to a secret's registered HTTPS address
// that did not carry a stand-in header, while still surfacing explicit 502 and engine
// diagnostics if the upstream TLS certificate is not trusted by the server.
func (p *proxy) serveSecretDestinationUpstream(upstream http.Handler, w http.ResponseWriter, r *http.Request, d destination) {
	untrusted := &atomic.Bool{}
	reported := &atomic.Bool{}
	r = r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if isUntrustedCertError(err) {
				untrusted.Store(true)
				if reported.CompareAndSwap(false, true) {
					detail := untrustedCertDetail(err)
					if p.guard != nil {
						for _, door := range p.guard.doors() {
							if door.host == d.host && door.port == d.port && door.OnTLSError != nil {
								door.OnTLSError(d.host, detail)
							}
						}
					}
					if p.onTLSError != nil {
						p.onTLSError(d.host, detail)
					}
				}
			}
		},
	}))
	answer := &untrustedTLSWriter{streamingWriter: streamingWriter{w}, host: d.host, untrusted: untrusted}
	serveUpstream(upstream, answer, r)
}

// untrustedTLSWriter replaces an upstream TLS verification failure with a clear 502
// trust-store explanation while streaming all other responses unchanged.
type untrustedTLSWriter struct {
	streamingWriter
	host                 string
	untrusted            *atomic.Bool
	wroteHeader, refused bool
}

func (w *untrustedTLSWriter) WriteHeader(status int) {
	if w.wroteHeader || informational(status) {
		return
	}
	w.wroteHeader = true
	if !w.untrusted.Load() {
		w.streamingWriter.WriteHeader(status)
		return
	}
	w.refused = true
	header := w.Header()
	clear(header)
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("X-Content-Type-Options", "nosniff")
	w.streamingWriter.WriteHeader(http.StatusBadGateway)
	_, _ = io.WriteString(w.ResponseWriter, untrustedCertMessage(w.host))
}

func (w *untrustedTLSWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.refused {
		return len(b), nil
	}
	return w.streamingWriter.Write(b)
}

// secretAnswerWriter hands the session the answer of a secret's address with the stand-in in
// place of every form of the value the proxy put in the request (answerScrubber): in the
// headers' values and in the body as it streams. It refuses, with 502 and none of the
// answer, what it cannot hand on that way: a header whose name carries the value, and a body
// in an encoding the proxy did not ask for (the transport asks for gzip and opens it), which
// it cannot read for the value. When the server did not trust the service's certificate, it
// puts one sentence in place of the transport's error.
type secretAnswerWriter struct {
	streamingWriter
	scrub                *answerScrubber
	host                 string
	untrusted            *atomic.Bool
	wroteHeader, refused bool
}

// errSecretAnswerRefused stops the copy of an answer the session does not receive.
var errSecretAnswerRefused = errors.New("session answer refused: it carried the secret")

func (w *secretAnswerWriter) WriteHeader(status int) {
	if w.wroteHeader || informational(status) {
		return
	}
	w.wroteHeader = true
	header := w.Header()
	message := ""
	if w.untrusted.Load() {
		message = untrustedCertMessage(w.host)
	} else {
		for name, answered := range header {
			// Go has already rewritten each header name to its canonical letter case.
			if slices.ContainsFunc(w.scrub.forms, func(f answerForm) bool {
				return strings.Contains(strings.ToLower(name), strings.ToLower(string(f.value)))
			}) {
				message = "session answer denied: the service's answer carried the secret\n"
			}
			for i, v := range answered {
				answered[i] = string(w.scrub.replaceAll([]byte(v)))
			}
		}
		if encoding := header.Get("Content-Encoding"); message == "" && encoding != "" && !strings.EqualFold(encoding, "identity") {
			// The encoding's name is the service's text and is not repeated.
			message = "session answer denied: the service's answer is encoded in a way the server did not ask for, so it cannot be read for the secret\n"
		}
	}
	if message == "" {
		// The stand-in and the value differ in length.
		header.Del("Content-Length")
		w.streamingWriter.WriteHeader(status)
		return
	}
	w.refused = true
	clear(header)
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("X-Content-Type-Options", "nosniff")
	w.streamingWriter.WriteHeader(http.StatusBadGateway)
	_, _ = io.WriteString(w.ResponseWriter, message)
}

func (w *secretAnswerWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.refused {
		return 0, errSecretAnswerRefused
	}
	if out := w.scrub.next(b); len(out) > 0 {
		if _, err := w.streamingWriter.Write(out); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// finish hands on what the scrubber held back at the end of the body.
func (w *secretAnswerWriter) finish() {
	if !w.wroteHeader || w.refused {
		return
	}
	if out := w.scrub.end(); len(out) > 0 {
		_, _ = w.streamingWriter.Write(out)
	}
}

// answerForm is one form of a value the proxy added, and the same form of its stand-in.
type answerForm struct{ value, standIn []byte }

// answerForms are the forms in which an answer may repeat value: as it is, base64 (standard
// and URL alphabets, with and without padding) and URL-encoded (as a query and as a path),
// the forms the journey's search looks for. Each is paired with the stand-in in that form.
func answerForms(value, standIn string) []answerForm {
	pair := func(encode func(string) string) answerForm {
		return answerForm{[]byte(encode(value)), []byte(encode(standIn))}
	}
	forms := []answerForm{pair(func(s string) string { return s }), pair(url.QueryEscape), pair(url.PathEscape)}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		forms = append(forms, pair(func(s string) string { return encoding.EncodeToString([]byte(s)) }))
	}
	return forms
}

// answerScrubber replaces each form of the values the proxy added with the stand-in's same
// form, in a body that arrives in pieces. It holds back at most the longest form less one
// byte, and only the end of a piece that could begin a form, so it keeps no more than that
// and a stream is delayed only while its last bytes could still be the start of a value.
type answerScrubber struct {
	forms   []answerForm // the longest first, so the longer of two forms at one place wins
	longest int
	held    []byte
}

func newAnswerScrubber(forms []answerForm) *answerScrubber {
	s := &answerScrubber{}
	for _, f := range forms {
		if len(f.value) > 0 && !slices.ContainsFunc(s.forms, func(g answerForm) bool { return bytes.Equal(g.value, f.value) }) {
			s.forms = append(s.forms, f)
			s.longest = max(s.longest, len(f.value))
		}
	}
	slices.SortStableFunc(s.forms, func(a, b answerForm) int { return len(b.value) - len(a.value) })
	return s
}

// replaceAll is b with every form replaced, for a whole text such as a header's value.
func (s *answerScrubber) replaceAll(b []byte) []byte {
	out, rest := s.replace(nil, b, true)
	return append(out, rest...)
}

// next takes the next piece of the body and returns what can go to the session now.
func (s *answerScrubber) next(b []byte) []byte {
	out, rest := s.replace(nil, append(s.held, b...), false)
	keep := s.partial(rest)
	out = append(out, rest[:len(rest)-keep]...)
	s.held = append([]byte(nil), rest[len(rest)-keep:]...)
	return out
}

// end returns what was held back with every form in it replaced: the body ends there, so
// no longer form can complete.
func (s *answerScrubber) end() []byte {
	held := s.held
	s.held = nil
	return s.replaceAll(held)
}

// endWithoutStarts is end for an answer whose held tail may be the start of a value cut off
// where the body ended or its copy stopped (an endpoint that closes mid-value, a stream that
// breaks): a start longer than keep bytes goes as the stand-in's same start (the whole
// stand-in when that is shorter), never as it is. A start of keep bytes or fewer goes as it
// is: text that only happens to begin like the value.
func (s *answerScrubber) endWithoutStarts(keep int) []byte {
	held := s.held
	s.held = nil
	out, rest := s.replace(nil, held, true)
	if len(rest) > keep {
		for _, f := range s.forms {
			if bytes.HasPrefix(f.value, rest) {
				return append(out, f.standIn[:min(len(rest), len(f.standIn))]...)
			}
		}
	}
	return append(out, rest...)
}

// replace appends to out what precedes each form found in b and the stand-in's form in its
// place, the earliest first, and returns the rest of b after the last form found. Before the
// end of a body (final false) it stops at a form that a longer one, which more of the body
// could complete, begins with (an unpadded base64 is the start of the padded one), and
// returns the rest from there.
func (s *answerScrubber) replace(out, b []byte, final bool) ([]byte, []byte) {
	for {
		at, found := -1, -1
		for i, f := range s.forms {
			if j := bytes.Index(b, f.value); j >= 0 && (at < 0 || j < at) {
				at, found = j, i
			}
		}
		if at < 0 {
			return out, b
		}
		if !final && slices.ContainsFunc(s.forms, func(g answerForm) bool {
			return len(g.value) > len(b)-at && bytes.HasPrefix(g.value, b[at:])
		}) {
			return append(out, b[:at]...), b[at:]
		}
		out = append(append(out, b[:at]...), s.forms[found].standIn...)
		b = b[at+len(s.forms[found].value):]
	}
}

// partial is the length of the longest end of b that is the start of a form.
func (s *answerScrubber) partial(b []byte) int {
	for k := min(len(b), s.longest-1); k > 0; k-- {
		if slices.ContainsFunc(s.forms, func(f answerForm) bool { return bytes.HasPrefix(f.value, b[len(b)-k:]) }) {
			return k
		}
	}
	return 0
}
