// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"bufio"
	"io"
	"net/http"
	"testing"
	"time"
)

// The endpoint's answer streams to the session while the session's request is still going up:
// the endpoint answers first, the session sends the rest of its request only once it has the
// first event, and the endpoint then reads the whole request and answers with it. The proxy
// carries both ways at once over HTTP and HTTPS, and the answer reaches its end.
func TestTheAnswerStreamsWhileTheRequestIsStillGoingUp(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			endpoint := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// A provider that streams while it receives (the stand-in asks Go's server for it).
				_ = http.NewResponseController(w).EnableFullDuplex()
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "data: first\n\n")
				w.(http.Flusher).Flush()
				body, err := io.ReadAll(r.Body)
				if err != nil {
					_, _ = io.WriteString(w, "data: request broken\n\n")
					return
				}
				_, _ = io.WriteString(w, "data: request="+string(body)+"\n\n")
			})
			rig := newKeyRig(t, scheme, endpoint, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			client := *rig.client
			client.Timeout = testHangBound
			upload, more := io.Pipe()
			req, _ := http.NewRequest(http.MethodPost, rig.provider.URL+"/v1/messages", upload)
			req.Header.Set("Authorization", "Bearer "+sessionToken)
			go func() { _, _ = io.WriteString(more, `{"stream":`) }()
			type answer struct {
				resp *http.Response
				err  error
			}
			got := make(chan answer, 1)
			go func() { resp, err := client.Do(req); got <- answer{resp, err} }()
			var a answer
			select {
			case a = <-got:
			case <-time.After(testHangBound):
				_ = more.CloseWithError(io.ErrUnexpectedEOF)
				t.Fatal("no answer while the request was still going up: the proxy waited for the whole request")
			}
			if a.err != nil {
				_ = more.Close()
				t.Fatal(a.err)
			}
			defer a.resp.Body.Close()
			reader := bufio.NewReader(a.resp.Body)
			if line, err := reader.ReadString('\n'); err != nil || line != "data: first\n" {
				_ = more.Close()
				t.Fatalf("first event = %q, %v", line, err)
			}
			if _, err := io.WriteString(more, `true}`); err != nil {
				t.Fatalf("the rest of the request did not go up after the first event: %v", err)
			}
			_ = more.Close()
			rest, err := io.ReadAll(reader)
			if want := "\ndata: request={\"stream\":true}\n\n"; err != nil || string(rest) != want {
				t.Fatalf("the rest of the answer = %q, %v; want %q", rest, err, want)
			}
		})
	}
}
