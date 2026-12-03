// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
)

// A JOB'S EGRESS PROXY AND ITS GUEST RELAY SERVE THAT JOB ONLY.
//
// The proxy listens on 127.0.0.1 and the relay on a socket at a path. Every session and
// terminal runs as the engine's one user, any of them on the host's network can connect to
// 127.0.0.1, and Landlock does not govern connect(2) to a socket at a path. So without a key,
// any such process could send traffic to the job's allowed destinations, recorded as the job's.
//
// Each proxy therefore makes a key of its own (32 random bytes, the key a session's egress
// proxy has for the same reason), held in the engine's memory. The guest gets it in
// the one place it already reads its proxy from: the proxy URL, as its credential
// (http://sandbox:<key>@127.0.0.1:<port>, in the job's proxy_url, HTTP(S)_PROXY and the
// microVM's sandbox.proxy). An HTTP client sends a proxy URL's credential on every request
// and every CONNECT as Proxy-Authorization, so a guest harness presents it without a change.
// The proxy and the relay compare it in constant time; a request without it is answered 407
// and closed before it is served, before a byte of it is forwarded, and it is logged once,
// without the key. The key travels in no argv and no host process's environment. At rest it
// is in the instance's spec files (job.json, config.json, the microVM's config) inside its
// 0700 instance directory, under a root the composition root keeps in the data directory
// unless the operator names another (cmd/olivares, sandboxInstanceRoot): no confined session
// is granted the data directory, so only the engine's user and the guest read them.

// jobKeyLength is the length of a job's key: 32 random bytes in hexadecimal.
const jobKeyLength = 64

// jobKeyUser is the user name of the proxy credential. Only the password, the key, is checked.
const jobKeyUser = "sandbox"

// keylessAnswer is what a request without the job's key gets, from the proxy or the relay.
const keylessAnswer = "HTTP/1.1 407 Proxy Authentication Required\r\n" +
	"Proxy-Authenticate: Basic realm=\"olivares sandbox job\"\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"

// newJobKey makes a job's key.
func newJobKey() (string, error) {
	raw := make([]byte, jobKeyLength/2)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// presentsJobKey reports whether a request's Proxy-Authorization is the Basic credential of
// key. A key of the wrong length admits nobody.
func presentsJobKey(h http.Header, key string) bool {
	const scheme = "Basic "
	auth := h.Get("Proxy-Authorization")
	if len(key) != jobKeyLength || len(auth) < len(scheme) || !strings.EqualFold(auth[:len(scheme)], scheme) {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(auth[len(scheme):])
	if err != nil {
		return false
	}
	_, presented, ok := strings.Cut(string(raw), ":")
	return ok && subtle.ConstantTimeCompare([]byte(presented), []byte(key)) == 1
}

// logKeyless logs that a listener of the job refused a request without the job's key:
// another process of the engine's user tried to use it. Callers log it once per job.
func logKeyless(listener string) {
	slog.Warn("sandboxrt: refused a request that did not present the sandbox job's key (another process of the engine's user tried to use the job's " + listener + ")")
}
