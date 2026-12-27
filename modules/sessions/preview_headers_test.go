// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// previewBrowser is a client of the engine over TLS that speaks one HTTP version, as a
// browser does.
type previewBrowser struct {
	version int
	client  *http.Client
	origin  string
}

// previewEngine serves previews through the API server's own handler chain to a browser that
// speaks HTTP/1.1 and to one that speaks HTTP/2, in that order.
type previewEngine struct {
	m        *Module
	browsers []previewBrowser
}

func newPreviewEngine(t *testing.T) *previewEngine {
	t.Helper()
	m := New()
	h := newHarness(t, m, func(o *api.Options) { o.SessionPreview = http.HandlerFunc(m.ServePreviewHTTP) })
	h.adminLogin() // past first-run setup, which would answer before the route
	// The clock stands still, so no request looks the app's port up again.
	m.clock = &testClock{now: time.Now()}
	e := &previewEngine{m: m}
	for _, version := range []int{1, 2} {
		srv := httptest.NewUnstartedServer(h.srv.Handler())
		srv.EnableHTTP2 = version == 2
		srv.StartTLS()
		t.Cleanup(srv.Close)
		// A body that waits for «100 Continue» leaves when the engine asks for it, and only then.
		srv.Client().Transport.(*http.Transport).ExpectContinueTimeout = testHangBound
		e.browsers = append(e.browsers, previewBrowser{version: version, client: srv.Client(), origin: srv.URL})
	}
	return e
}

// open serves app on a port of a live session and returns the path of its preview. The
// preview speaks HTTP/1.1 to an app; with version 2, the same proxy speaks HTTP/2 to it.
func (e *previewEngine) open(t *testing.T, version int, app http.HandlerFunc) string {
	t.Helper()
	protocols := new(http.Protocols)
	protocols.SetHTTP1(version == 1)
	protocols.SetUnencryptedHTTP2(version == 2)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != version {
			t.Errorf("the app was asked over %s, want HTTP/%d", r.Proto, version)
		}
		app(w, r)
	}))
	srv.Config.Protocols = protocols
	srv.Start()
	t.Cleanup(srv.Close)

	lr := &liveRun{tenant: model.NewTenantID(), runRef: model.NewID().String(), transport: TransportStreamJSON,
		proc: &previewTestProc{pid: 4711}, ring: newOutputRing(8, 1024)}
	e.m.rt.putLive(lr)
	t.Cleanup(func() { e.m.rt.dropLive(lr.tenant, lr.runRef) })
	now := e.m.now()
	grant := &previewGrant{tenant: lr.tenant, runRef: lr.runRef, proc: lr.proc, port: 5173,
		expires: now.Add(previewTTL), address: srv.Listener.Addr().String(), checked: now}
	grant.proxy = e.m.newPreviewProxy(grant)
	grant.proxy.Transport.(*http.Transport).Protocols = protocols
	token := model.NewID().String()
	if !e.m.previews.put(token, grant, now, e.m.previewLive) {
		t.Fatal("preview grant refused")
	}
	return api.SessionPreviewPathPrefix + token + "/"
}

// do sends one request and returns its final response, with the status of every
// informational response that came before it.
func (b previewBrowser) do(t *testing.T, method, path string, header http.Header, body io.Reader) (*http.Response, []int) {
	t.Helper()
	var informational []int
	ctx, cancel := context.WithTimeout(t.Context(), testHangBound)
	t.Cleanup(cancel)
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		Got1xxResponse: func(status int, _ textproto.MIMEHeader) error {
			informational = append(informational, status)
			return nil
		},
	})
	req, err := http.NewRequestWithContext(ctx, method, b.origin+path, body)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(req.Header, header)
	resp, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp, informational
}

// actOnTheOrigin sets headers with which an app would act on the engine's origin.
func actOnTheOrigin(h http.Header) {
	h.Set("Content-Security-Policy", "default-src *")
	h.Set("X-Content-Type-Options", "off")
	h.Set("X-Frame-Options", "ALLOWALL")
	h.Set("Referrer-Policy", "unsafe-url")
	h.Set("Strict-Transport-Security", "max-age=0")
	h.Set("Access-Control-Allow-Origin", "https://app.example")
	h.Set("Clear-Site-Data", `"cookies"`)
	h.Set("Link", "</app.css>; rel=preload; as=style")
	h.Set("Set-Cookie", "app=1; Path=/")
}

// checkEngineHeaders fails unless h carries each header the engine sets on a preview, once
// and as the engine set it, and nothing of actOnTheOrigin.
func checkEngineHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for name, want := range map[string]string{
		"Content-Security-Policy":     previewCSP,
		"X-Content-Type-Options":      "nosniff",
		"Referrer-Policy":             "no-referrer",
		"Strict-Transport-Security":   "max-age=63072000; includeSubDomains",
		"Access-Control-Allow-Origin": "*",
	} {
		if got := h.Values(name); !slices.Equal(got, []string{want}) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if h.Get("X-Request-ID") == "" {
		t.Error("the response has no X-Request-ID")
	}
	for _, name := range []string{"X-Frame-Options", "Clear-Site-Data", "Link", "Set-Cookie"} {
		if got := h.Values(name); len(got) != 0 {
			t.Errorf("%s = %q, want none", name, got)
		}
	}
}

// Whatever an app sends before its page and with it, the page reaches the browser under the
// engine's own headers, over either HTTP version on either side.
func TestPreviewPageKeepsTheEnginesHeaders(t *testing.T) {
	e := newPreviewEngine(t)
	before := map[string][]int{
		"nothing": nil,
		"100":     {http.StatusContinue},
		"102":     {http.StatusProcessing},
		"103":     {http.StatusEarlyHints},
		"199":     {199},
		"several": {http.StatusContinue, http.StatusProcessing, http.StatusEarlyHints, http.StatusEarlyHints},
	}
	for _, version := range []int{1, 2} {
		url := e.open(t, version, func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			for _, status := range before[strings.TrimPrefix(r.URL.Path, "/")] {
				actOnTheOrigin(h)
				w.WriteHeader(status)
				clear(h)
			}
			actOnTheOrigin(h)
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Etag", `"v1"`)
			_, _ = io.WriteString(w, previewTestPage)
		})
		for _, browser := range e.browsers {
			for _, name := range slices.Sorted(maps.Keys(before)) {
				t.Run(fmt.Sprintf("browser HTTP %d, app HTTP %d, %s before the page", browser.version, version, name), func(t *testing.T) {
					resp, informational := browser.do(t, http.MethodGet, url+name, nil, nil)
					body, err := io.ReadAll(resp.Body)
					if err != nil || resp.StatusCode != http.StatusOK || string(body) != previewTestPage+previewPick {
						t.Fatalf("page = %d %q, %v", resp.StatusCode, body, err)
					}
					if resp.ProtoMajor != browser.version {
						t.Fatalf("the engine answered over %s, want HTTP/%d", resp.Proto, browser.version)
					}
					checkEngineHeaders(t, resp.Header)
					if resp.Header.Get("Content-Type") != "text/html; charset=utf-8" || resp.Header.Get("Etag") != `"v1"` {
						t.Errorf("the app's description of its page was lost: %v", resp.Header)
					}
					if len(informational) != 0 {
						t.Errorf("the app's informational responses reached the browser: %v", informational)
					}
				})
			}
		}
	}
}

// An app that breaks off before its page leaves the engine's own error page, under the same
// headers.
func TestPreviewErrorKeepsTheEnginesHeaders(t *testing.T) {
	e := newPreviewEngine(t)
	url := e.open(t, 1, func(w http.ResponseWriter, _ *http.Request) {
		actOnTheOrigin(w.Header())
		w.WriteHeader(http.StatusEarlyHints)
		panic(http.ErrAbortHandler)
	})
	for _, browser := range e.browsers {
		t.Run(fmt.Sprintf("browser HTTP %d", browser.version), func(t *testing.T) {
			resp, _ := browser.do(t, http.MethodGet, url, nil, nil)
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "did not answer on port 5173") {
				t.Fatalf("broken app = %d %q", resp.StatusCode, body)
			}
			checkEngineHeaders(t, resp.Header)
			if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
				t.Errorf("Content-Type = %q", got)
			}
		})
	}
}

// An upload that waits for «100 Continue» gets it from the engine, once, whatever the app's
// server sends.
func TestPreviewUploadWaitsForTheEnginesContinue(t *testing.T) {
	e := newPreviewEngine(t)
	url := e.open(t, 1, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusContinue)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.Copy(w, r.Body)
	})
	for _, browser := range e.browsers {
		t.Run(fmt.Sprintf("browser HTTP %d", browser.version), func(t *testing.T) {
			resp, informational := browser.do(t, http.MethodPost, url+"upload", http.Header{"Expect": {"100-continue"}}, strings.NewReader("the file"))
			if body, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != http.StatusOK || string(body) != "the file" {
				t.Fatalf("upload = %d %q, %v", resp.StatusCode, body, err)
			}
			checkEngineHeaders(t, resp.Header)
			if !slices.Equal(informational, []int{http.StatusContinue}) {
				t.Errorf("informational responses = %v, want the engine's own 100", informational)
			}
		})
	}
}

// The preview's list of response headers holds for trailers too, which arrive after the page.
func TestPreviewPassesOnNoTrailers(t *testing.T) {
	e := newPreviewEngine(t)
	url := e.open(t, 1, func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Trailer", "Set-Cookie, Content-Security-Policy")
		_, _ = io.WriteString(w, previewTestPage)
		actOnTheOrigin(h)
		h.Set(http.TrailerPrefix+"Clear-Site-Data", `"cookies"`)
	})
	for _, browser := range e.browsers {
		t.Run(fmt.Sprintf("browser HTTP %d", browser.version), func(t *testing.T) {
			resp, _ := browser.do(t, http.MethodGet, url, nil, nil)
			if body, err := io.ReadAll(resp.Body); err != nil || string(body) != previewTestPage+previewPick {
				t.Fatalf("page = %q, %v", body, err)
			}
			checkEngineHeaders(t, resp.Header)
			if len(resp.Trailer) != 0 {
				t.Errorf("the app's trailers reached the browser: %v", resp.Trailer)
			}
		})
	}
}

// A live-reload stream arrives as the app sends it: its headers before any event, and each
// event while the response is still open.
func TestPreviewStreamsEventsAsTheAppSendsThem(t *testing.T) {
	e := newPreviewEngine(t)
	for _, browser := range e.browsers {
		t.Run(fmt.Sprintf("browser HTTP %d", browser.version), func(t *testing.T) {
			events := make(chan string)
			url := e.open(t, 1, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusEarlyHints)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				for {
					_ = http.NewResponseController(w).Flush()
					select {
					case event := <-events:
						_, _ = io.WriteString(w, event)
					case <-r.Context().Done():
						return
					}
				}
			})
			resp, _ := browser.do(t, http.MethodGet, url+"events", nil, nil)
			checkEngineHeaders(t, resp.Header)
			for _, event := range []string{"data: one\n\n", "data: two\n\n"} {
				select {
				case events <- event:
				case <-time.After(testHangBound):
					t.Fatal("the app is not waiting for an event to send")
				}
				got := make([]byte, len(event))
				if _, err := io.ReadFull(resp.Body, got); err != nil || string(got) != event {
					t.Fatalf("event = %q, %v; want %q", got, err, event)
				}
			}
		})
	}
}

// A dev server's WebSocket opens through the preview and carries bytes both ways. The proxy
// writes this answer to the connection itself, past the writer's WriteHeader.
func TestPreviewOpensAWebSocket(t *testing.T) {
	e := newPreviewEngine(t)
	url := e.open(t, 1, func(w http.ResponseWriter, _ *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 103 Early Hints\r\nSet-Cookie: early=1\r\n\r\n" +
			"HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n" +
			"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\nSet-Cookie: app=1\r\nX-Frame-Options: ALLOWALL\r\n\r\n")
		_ = rw.Flush()
		_, _ = io.Copy(conn, rw)
	})
	resp, informational := e.browsers[0].do(t, http.MethodGet, url+"live", http.Header{
		"Connection": {"Upgrade"}, "Upgrade": {"websocket"},
		"Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
	}, nil)
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Upgrade") != "websocket" ||
		resp.Header.Get("Sec-Websocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("upgrade = %d %v", resp.StatusCode, resp.Header)
	}
	checkEngineHeaders(t, resp.Header)
	if len(informational) != 0 {
		t.Errorf("the app's informational responses reached the browser: %v", informational)
	}
	conn, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		t.Fatalf("the upgraded connection is a %T", resp.Body)
	}
	for _, message := range []string{"ping", "pong"} {
		if _, err := io.WriteString(conn, message); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(message))
		if _, err := io.ReadFull(conn, got); err != nil || string(got) != message {
			t.Fatalf("echo = %q, %v; want %q", got, err, message)
		}
	}
}
