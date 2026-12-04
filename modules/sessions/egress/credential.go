// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
)

// Refusal names a request refused for carrying a key other than the session's: the
// destination host and the credential header's name ("URL" for the key query
// parameter), never a value. Token is set when the request carried the session's own
// token where the proxy cannot put the key: to a destination that is not the bound
// endpoint, or in a URL. Header is then a fixed label, "header" or "URL", never a name
// the session chose. Secret names the secret whose stand-in it was (SecretDoor.Name), and is
// empty for a provider's key or token.
type Refusal struct {
	Host, Header string
	Token        bool
	Secret       string
}

// credentialHeaders are the headers a bound tool sends its provider key in:
// Authorization (bearer; Codex, OpenCode on OpenAI and xAI, Claude Code on a bearer
// preset), X-Api-Key (Claude Code, OpenCode on Anthropic), X-Goog-Api-Key (Gemini CLI)
// and Api-Key.
var credentialHeaders = []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Api-Key"}

// credentialQuery is the query parameter a Gemini API request may carry its key in. The
// proxy never writes a key there: a URL comes back to the session in a redirect's
// Location and lands in access logs.
const credentialQuery = "key"

// maxReportedRefusals bounds the credential refusals one proxy reports: each one is a
// finding, so a session cannot make the engine write without end.
const maxReportedRefusals = 16

// credentialGuard holds the digest of the one credential the session presents. The
// provider endpoint accepts any key, so an injected agent could otherwise upload the
// workspace to the allowed host under its own.
//
// With key set, that credential is the session's token and key is the provider key the
// server holds: the guard puts the key in place of the token on the bound endpoint, and
// nowhere else (Policy.ProviderKey). The token itself is not kept, only its digest.
//
// secrets holds one entry for each secret that agents use which the session's launcher was
// granted (Policy.Secrets, secret_door.go): a digest too, and no value.
type credentialGuard struct {
	digest  [sha256.Size]byte
	key     []byte
	secrets []secretEntry
	refused func(Refusal) error
	mu      sync.Mutex
	told    map[Refusal]bool
}

type proxyOption func(*proxy)

// withCredential makes the proxy forward only the policy's own credential to a provider,
// and, with a provider key, put that key in place of it. A policy without a digest checks
// no provider key; one without a digest and without secrets checks nothing.
func withCredential(policy Policy) proxyOption {
	return func(p *proxy) {
		if policy.CredentialSHA256 != ([sha256.Size]byte{}) || len(policy.Secrets) > 0 {
			p.guard = &credentialGuard{digest: policy.CredentialSHA256, secrets: secretEntries(policy.Secrets), refused: policy.OnRefusal, told: map[Refusal]bool{}}
			if len(policy.ProviderKey) > 0 {
				p.guard.key = bytes.Clone(policy.ProviderKey)
			}
		}
	}
}

// is reports whether value is the session's own credential, in constant time.
func (g *credentialGuard) is(value string) bool {
	sum := sha256.Sum256([]byte(value))
	return subtle.ConstantTimeCompare(sum[:], g.digest[:]) == 1
}

// credentialValue is the credential a header value carries: a bearer's token without its
// scheme, any other value whole. scheme is what precedes the credential ("Bearer ").
func credentialValue(name, value string) (scheme, credential string) {
	value = strings.TrimSpace(value)
	if name == "Authorization" {
		if s, rest, ok := strings.Cut(value, " "); ok && strings.EqualFold(s, "bearer") {
			return s + " ", strings.TrimSpace(rest)
		}
	}
	return "", value
}

// foreign returns the first place on the request that carries a credential other than
// the session's (a header name, or "URL" for the key query parameter), or "" when every
// one present is it (or none is). An absent or empty value is no credential. With a key
// held, the session's own token in the URL is refused too (token is then true): the key
// goes only into a header.
func (g *credentialGuard) foreign(r *http.Request) (where string, token bool) {
	for _, name := range credentialHeaders {
		for _, value := range r.Header.Values(name) {
			if _, credential := credentialValue(name, value); credential != "" && !g.is(credential) {
				return name, false
			}
		}
	}
	_, held := g.heldKey()
	for _, value := range r.URL.Query()[credentialQuery] {
		switch {
		case value == "":
		case !g.is(value):
			return "URL", false
		case held:
			return "URL", true
		}
	}
	return "", false
}

// swap puts the provider key in place of the session's token in the credential headers
// that carry it, keeping a bearer's scheme, and returns the token it replaced ("" for
// none): the answer's scrubber puts it back wherever the answer repeats the key. It never
// writes the key into a URL (foreign refuses the token there) and adds it nowhere else: a
// request with no token is forwarded with none. Without a key it changes nothing.
func (g *credentialGuard) swap(r *http.Request) (token string) {
	key, held := g.heldKey()
	if !held {
		return ""
	}
	for _, name := range credentialHeaders {
		values := r.Header.Values(name)
		for i, value := range values {
			if scheme, credential := credentialValue(name, value); credential != "" && g.is(credential) {
				values[i] = scheme + key
				token = credential
			}
		}
	}
	return token
}

// heldKey is a copy of the provider key, and whether the guard holds one. The copy lets
// the proxy clear its own when it closes while a last request is still being sent.
func (g *credentialGuard) heldKey() (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return string(g.key), len(g.key) > 0
}

// carriesToken returns where a request carries the session's token, or "": "header" for
// any header value (whole, or a bearer's token), "URL" for any query value or path
// segment. The label is fixed, never a name the session chose. Only a guard holding a
// provider key looks: there the token stands for that key.
func (g *credentialGuard) carriesToken(r *http.Request) string {
	g.mu.Lock()
	held := len(g.key) > 0
	g.mu.Unlock()
	if !held {
		return ""
	}
	for _, values := range r.Header {
		for _, value := range values {
			if _, credential := credentialValue("Authorization", value); credential != "" && g.is(credential) {
				return "header"
			}
			if g.is(strings.TrimSpace(value)) {
				return "header"
			}
		}
	}
	for _, values := range r.URL.Query() {
		for _, value := range values {
			if value != "" && g.is(value) {
				return "URL"
			}
		}
	}
	for _, segment := range strings.Split(r.URL.Path, "/") {
		if segment != "" && g.is(segment) {
			return "URL"
		}
	}
	return ""
}

// refuse tells the policy's owner once per host, header and kind, and at most
// maxReportedRefusals times in all: a loop of refused requests is one finding, not one
// per request. A report that was not kept is made again by the next refusal.
func (g *credentialGuard) refuse(host, header string, token bool) {
	g.report(Refusal{Host: host, Header: header, Token: token})
}

// report is refuse for a refusal already written, a secret's included.
func (g *credentialGuard) report(r Refusal) {
	g.mu.Lock()
	first := !g.told[r] && len(g.told) < maxReportedRefusals
	if first {
		g.told[r] = true
	}
	g.mu.Unlock()
	if !first || g.refused == nil {
		return
	}
	if g.refused(r) != nil {
		g.mu.Lock()
		delete(g.told, r)
		g.mu.Unlock()
	}
}

// forget clears the provider key from the guard's memory when the proxy closes, and drops
// its secrets' entries: a stand-in means nothing once its session's proxy is gone.
func (g *credentialGuard) forget() {
	if g == nil {
		return
	}
	g.mu.Lock()
	clear(g.key)
	g.key = nil
	g.secrets = nil
	g.mu.Unlock()
}
