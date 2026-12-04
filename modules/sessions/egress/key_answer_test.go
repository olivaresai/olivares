// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The organization's key, which the proxy writes in place of
// the session's token on the bound endpoint, never reaches the session in an answer's BODY
// either. An endpoint that repeats the request's credential (an error page, a debug route, a
// gateway on the organization's network) hands the session the token back, in every form the
// proxy knows the key in (as it is, base64, URL-encoded): the token is worth nothing outside
// this proxy. The answer still streams.

// heldKeyForms are the spellings of the held key a search looks for in an answer.
func heldKeyForms() []string {
	return []string{heldKey, base64.StdEncoding.EncodeToString([]byte(heldKey)), base64.RawURLEncoding.EncodeToString([]byte(heldKey)), url.QueryEscape(heldKey)}
}

// answerHoldsAnyForm reports whether a response, headers and body, carries the key in any form.
func answerHoldsAnyForm(resp *http.Response, body []byte) bool {
	for _, form := range heldKeyForms() {
		for name, values := range resp.Header {
			if strings.Contains(strings.ToLower(name), strings.ToLower(form)) {
				return true
			}
			for _, v := range values {
				if strings.Contains(v, form) {
					return true
				}
			}
		}
		if strings.Contains(string(body), form) {
			return true
		}
	}
	return false
}

// echoed is the JSON an endpoint that repeats a credential writes for it.
func echoed(credential string) string {
	return fmt.Sprintf(`{"error":{"message":"invalid x-api-key %s","b64":"%s","url":"%s"}}`,
		credential, base64.StdEncoding.EncodeToString([]byte(credential)), url.QueryEscape(credential))
}

func TestAnswerWhoseBodyEchoesTheKeyCarriesTheTokenInstead(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		for _, status := range []int{http.StatusOK, http.StatusUnauthorized} {
			t.Run(fmt.Sprintf("%s/%d", scheme, status), func(t *testing.T) {
				var got atomic.Value
				echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
					got.Store(key)
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Content-Length", fmt.Sprint(len(echoed(key))))
					w.WriteHeader(status)
					_, _ = io.WriteString(w, echoed(key))
				})
				rig := newKeyRig(t, scheme, echo, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
				req, _ := http.NewRequest(http.MethodPost, rig.provider.URL+"/v1/messages", strings.NewReader(`{}`))
				req.Header.Set("Authorization", "Bearer "+sessionToken)
				resp, err := rig.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if key, _ := got.Load().(string); key != heldKey {
					t.Fatal("the endpoint did not receive the key in place of the token: this test measures nothing")
				}
				if answerHoldsAnyForm(resp, body) {
					t.Fatalf("an answer whose body echoes the key reached the session with it (status %d)", resp.StatusCode)
				}
				if resp.StatusCode != status || string(body) != echoed(sessionToken) {
					t.Fatalf("answer = %d %q, want %d with the token in every place of the key", resp.StatusCode, body, status)
				}
			})
		}
	}
}

// An event stream from the bound endpoint reaches the session event by event, while the endpoint
// still holds it open, and a key split across two of its writes is replaced all the same.
func TestStreamedAnswerKeepsStreamingAndCarriesNoKey(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			release := make(chan struct{})
			stream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				flusher := w.(http.Flusher)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "data: first\n\n")
				flusher.Flush()
				select {
				case <-release:
				case <-r.Context().Done():
					return
				case <-time.After(15 * time.Second):
					return
				}
				half := len(key) / 2
				_, _ = io.WriteString(w, `data: {"k":"`+key[:half])
				flusher.Flush()
				time.Sleep(50 * time.Millisecond)
				_, _ = io.WriteString(w, key[half:]+"\"}\n\n")
				flusher.Flush()
			})
			rig := newKeyRig(t, scheme, stream, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			client := *rig.client
			client.Timeout = 30 * time.Second
			req, _ := http.NewRequest(http.MethodPost, rig.provider.URL+"/v1/messages", strings.NewReader(`{"stream":true}`))
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := client.Do(req)
			if err != nil {
				close(release)
				t.Fatal(err)
			}
			defer resp.Body.Close()
			reader := bufio.NewReader(resp.Body)
			first := make(chan string, 1)
			go func() {
				line, _ := reader.ReadString('\n')
				first <- line
			}()
			select {
			case line := <-first:
				if line != "data: first\n" {
					close(release)
					t.Fatalf("first event = %q", line)
				}
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("the first event did not reach the session while the endpoint held the stream open: the answer is buffered")
			}
			close(release)
			rest, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("the stream ended with %v after %q", err, rest)
			}
			if want := "\ndata: {\"k\":\"" + sessionToken + "\"}\n\n"; string(rest) != want {
				t.Fatalf("the rest of the stream = %q, want %q", rest, want)
			}
			if answerHoldsAnyForm(resp, rest) {
				t.Fatal("the streamed answer carried the key")
			}
		})
	}
}

// An answer that ends, or whose copy stops, inside the key never hands the session the start of
// the key the scrubber held back: the token's same start goes in its place. A few bytes that only
// happen to begin like the key are text, and go as they are.
func TestKeyedAnswerCutInsideTheKeyHandsOnNoPartOfIt(t *testing.T) {
	cut := newAnswerScrubber(answerForms(heldKey, sessionToken))
	out := append(cut.next([]byte(`{"k":"`+heldKey[:18])), cut.endWithoutStarts(keyStartKept)...)
	if want := `{"k":"` + sessionToken[:18]; string(out) != want {
		t.Fatalf("an answer cut inside the key = %q, want %q", out, want)
	}
	text := newAnswerScrubber(answerForms(heldKey, sessionToken))
	out = append(text.next([]byte("three words, the last sk")), text.endWithoutStarts(keyStartKept)...)
	if string(out) != "three words, the last sk" {
		t.Fatalf("text ending like the key's first bytes = %q, want it as it is", out)
	}
}

// The session's own Accept-Encoding never reaches the bound endpoint: the transport asks for gzip
// itself and opens it, so the scrubber reads text. The session gets the answer opened.
func TestKeyedAnswerIsReadOpened(t *testing.T) {
	var asked atomic.Value
	compressed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		asked.Store(r.Header.Get("Accept-Encoding"))
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			_, _ = io.WriteString(w, echoed(key))
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = io.WriteString(gz, echoed(key))
		_ = gz.Close()
	})
	rig := newKeyRig(t, "https", compressed, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req, _ := http.NewRequest(http.MethodGet, rig.provider.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+sessionToken)
	// Set by hand, so the session's client does not open the answer itself either.
	req.Header.Set("Accept-Encoding", "br")
	resp, err := rig.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if got, _ := asked.Load().(string); strings.Contains(got, "br") {
		t.Fatalf("the endpoint was asked for %q: the session's Accept-Encoding was forwarded", got)
	}
	if answerHoldsAnyForm(resp, body) {
		t.Fatal("a compressed answer carried the key to the session")
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Encoding") != "" || string(body) != echoed(sessionToken) {
		t.Fatalf("answer = %d (Content-Encoding %q) %q, want the opened answer with the token", resp.StatusCode, resp.Header.Get("Content-Encoding"), body)
	}
}

// What the proxy cannot read for the key is not handed on: a body in an encoding it did not ask
// for, and a header that carries the key in a form other than as it is.
func TestKeyedAnswerTheProxyCannotScrubIsRefused(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"an encoding not asked for": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "br")
			_, _ = io.WriteString(w, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		},
		"a header with the key in base64": func(w http.ResponseWriter, r *http.Request) {
			key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			w.Header().Set("X-Debug-Credential", base64.StdEncoding.EncodeToString([]byte(key)))
			_, _ = io.WriteString(w, "ok")
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newKeyRig(t, "https", handler, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req, _ := http.NewRequest(http.MethodGet, rig.provider.URL+"/v1/models", nil)
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			resp, err := rig.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if answerHoldsAnyForm(resp, body) {
				t.Fatalf("%s reached the session with the key (status %d)", name, resp.StatusCode)
			}
			if resp.StatusCode != http.StatusBadGateway || !strings.HasPrefix(string(body), "session answer denied") {
				t.Fatalf("%s = %d %q, want 502 and the refusal", name, resp.StatusCode, body)
			}
		})
	}
}
