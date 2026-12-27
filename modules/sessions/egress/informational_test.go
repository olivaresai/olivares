// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
)

// A server may send informational responses (100, 102, 103) before its answer. The session gets
// the answer it would get without them, with its own status and headers, and gets none of them:
// nothing reads them for the key or for a secret.

// exchange sends a request as a session's tool does. It returns the answer and its body, with
// the status of every informational response that came before it.
func exchange(t *testing.T, client *http.Client, method, target string, header http.Header, body io.Reader) (*http.Response, string, []int) {
	t.Helper()
	var early []int
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		Got1xxResponse: func(status int, _ textproto.MIMEHeader) error {
			early = append(early, status)
			return nil
		},
	}), method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(req.Header, header)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(answer), early
}

func TestInformationalIsEvery1xxBut101(t *testing.T) {
	for status, want := range map[int]bool{100: true, 101: false, 102: true, 103: true, 199: true, 200: false, 404: false} {
		if informational(status) != want {
			t.Errorf("informational(%d) = %v, want %v", status, !want, want)
		}
	}
}

// The writers hold on their own, whatever the library that carries the answer hands them. Here
// it hands them every response the server sends, as httputil.ReverseProxy does.
func TestAnswerWritersWaitForTheAnswer(t *testing.T) {
	type writer func(http.ResponseWriter) (answer http.ResponseWriter, finish func())
	var (
		key writer = func(w http.ResponseWriter) (http.ResponseWriter, func()) {
			a := &keyAnswerWriter{streamingWriter: streamingWriter{w}, scrub: newAnswerScrubber(answerForms(heldKey, sessionToken))}
			return a, a.finish
		}
		secret writer = func(w http.ResponseWriter) (http.ResponseWriter, func()) {
			a := &secretAnswerWriter{streamingWriter: streamingWriter{w}, scrub: newAnswerScrubber(answerForms(secretValue, secretStandIn)), host: facturasHost, untrusted: &atomic.Bool{}}
			return a, a.finish
		}
		secretAddress writer = func(w http.ResponseWriter) (http.ResponseWriter, func()) {
			return &untrustedTLSWriter{streamingWriter: streamingWriter{w}, host: facturasHost, untrusted: &atomic.Bool{}}, func() {}
		}
		streaming writer = func(w http.ResponseWriter) (http.ResponseWriter, func()) { return streamingWriter{w}, func() {} }
	)
	const denied = "502 «» session answer denied: the "
	for _, tc := range []struct {
		name                   string
		writer                 writer
		status                 int
		header, encoding, body string // of the server's answer
		want                   string // the start of what the session gets: status «header» body
	}{
		{"key in the body", key, 404, "kept", "", "no model for " + heldKey, "404 «kept» no model for " + sessionToken},
		{"key in a header", key, 200, heldKey, "", "a model", denied + "provider's answer carried its key"},
		{"key behind an encoding", key, 200, "kept", "br", "a model", denied + "provider's answer is encoded"},
		{"secret in a header and in the body", secret, 404, secretValue, "", "no invoice for " + secretValue, "404 «" + secretStandIn + "» no invoice for " + secretStandIn},
		{"secret behind an encoding", secret, 200, "kept", "br", "an invoice", denied + "service's answer is encoded"},
		{"no secret, at its address", secretAddress, 404, "kept", "", "no invoice", "404 «kept» no invoice"},
		{"neither key nor secret", streaming, 404, "kept", "", "no page", "404 «kept» no page"},
	} {
		for _, before := range [][]int{nil, {100}, {102}, {103}, {199}, {100, 102, 103, 103}} {
			t.Run(fmt.Sprint(tc.name, "/", before), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					answer, finish := tc.writer(w)
					for _, status := range before {
						answer.Header().Set("Link", "</app.css>; rel=preload; as=style")
						answer.WriteHeader(status)
						clear(answer.Header())
					}
					answer.Header().Set("X-Answer", tc.header)
					if tc.encoding != "" {
						answer.Header().Set("Content-Encoding", tc.encoding)
					}
					answer.WriteHeader(tc.status)
					_, _ = io.WriteString(answer, tc.body)
					finish()
				}))
				defer server.Close()
				resp, body, early := exchange(t, server.Client(), http.MethodGet, server.URL, nil, nil)
				if got := fmt.Sprintf("%d «%s» %s", resp.StatusCode, resp.Header.Get("X-Answer"), body); !strings.HasPrefix(got, tc.want) {
					t.Errorf("the session got %q, want %q", got, tc.want)
				}
				if len(early) > 0 {
					t.Errorf("informational responses %v reached the session", early)
				}
			})
		}
	}
}

// The same through the proxy, on each way an answer takes to the session: the server repeats
// the credential it received in its informational responses and in the body of its answer.
func TestTheSessionGetsTheAnswerAfterInformationalResponses(t *testing.T) {
	notFound := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, credential, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		w.Header().Set("X-Answer", credential)
		for _, status := range []int{http.StatusContinue, http.StatusProcessing, http.StatusEarlyHints} {
			w.WriteHeader(status)
		}
		w.Header().Set("X-Answer", "kept")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "nothing for "+credential)
	})
	check := func(t *testing.T, client *http.Client, target, token string) {
		t.Helper()
		resp, body, early := exchange(t, client, http.MethodGet, target, bearer(token), nil)
		if resp.StatusCode != http.StatusNotFound || resp.Header.Get("X-Answer") != "kept" || body != "nothing for "+token {
			t.Errorf("the session got %d «%s» %q, want the server's 404 «kept» with the session's own token", resp.StatusCode, resp.Header.Get("X-Answer"), body)
		}
		if len(early) > 0 {
			t.Errorf("informational responses %v reached the session", early)
		}
	}
	for _, scheme := range []string{"http", "https"} {
		t.Run("the bound endpoint over "+scheme, func(t *testing.T) {
			rig := newKeyRig(t, scheme, notFound, http.NotFoundHandler())
			check(t, rig.client, rig.provider.URL+"/v1/models/m", sessionToken)
		})
	}
	t.Run("a secret's address", func(t *testing.T) {
		service := newFacturas(t, facturasHost)
		server := httptest.NewUnstartedServer(notFound)
		server.TLS = service.TLS.Clone()
		server.StartTLS()
		defer server.Close()
		policy := Policy{Providers: []string{"https://api.provider.example"}, Secrets: []SecretDoor{facturasDoor(&secretUses{value: secretValue})}}
		p := startSecretProxy(t, policy, hostResolver{facturasHost: net.ParseIP(facturasIP), "api.provider.example": net.ParseIP("93.184.216.30")},
			map[string]string{facturasIP + ":443": listenerAddress(server)}, service.authority)
		check(t, proxyClient(t, p), "https://"+facturasHost+"/invoices", secretStandIn)
	})
	t.Run("a destination the policy does not list", func(t *testing.T) {
		server := httptest.NewServer(notFound)
		defer server.Close()
		p := startOpenSecretProxy(t, Policy{Open: true}, nil, map[string]string{unlistedOrgHost + ":80": listenerAddress(server)})
		check(t, proxyClient(t, p), "http://"+unlistedOrgHost+"/page", "a-token-of-its-own")
	})
}

// A client may announce an upload with «Expect: 100-continue», as curl does with a large file.
// The server says 100 when it reads the file, and then answers the upload.
func TestAnUploadToAnUnlistedDestinationKeepsItsAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, _ := io.ReadAll(r.Body)
		w.Header().Set("ETag", `"`+string(file)+`"`)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	p := startOpenSecretProxy(t, Policy{Open: true}, nil, map[string]string{unlistedOrgHost + ":80": listenerAddress(server)})
	resp, _, _ := exchange(t, proxyClient(t, p), http.MethodPut, "http://"+unlistedOrgHost+"/file", http.Header{"Expect": {"100-continue"}}, strings.NewReader("the-file"))
	if resp.StatusCode != http.StatusCreated || resp.Header.Get("ETag") != `"the-file"` {
		t.Errorf("the session got %d with ETag %q, want the server's 201 with the ETag of the file it received", resp.StatusCode, resp.Header.Get("ETag"))
	}
}
