// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"maps"
	"net"
	"net/http"
)

// previewWriter is where the preview's proxy writes the app's answer. The proxy gets a
// header map of its own and never the engine's: httputil.ReverseProxy clears the map it was
// given after every informational (1xx) response, and would take the engine's headers from
// the answer that follows. The app's headers join the engine's once, when the answer begins,
// and only those the preview passes on (previewResponseHeaders).
//
// It has no Unwrap: http.ResponseController would find the engine's writer past it.
type previewWriter struct {
	engine http.ResponseWriter
	app    http.Header // what the proxy sees as the answer's headers
	begun  bool
}

func (p *previewWriter) Header() http.Header { return p.app }

// begin settles the answer's headers. The preview's isolation goes last, so it holds
// whatever the two maps say.
func (p *previewWriter) begin() {
	if p.begun {
		return
	}
	p.begun = true
	h := p.engine.Header()
	for name, values := range p.app {
		if previewResponseHeaders[name] {
			h[name] = append(h[name], values...)
		}
	}
	isolatePreview(h)
}

// WriteHeader passes on no informational response: no filter saw its headers, as the proxy
// runs ModifyResponse on the final answer only, and a preview needs none. 101 is final.
func (p *previewWriter) WriteHeader(status int) {
	if status >= 100 && status <= 199 && status != http.StatusSwitchingProtocols {
		return
	}
	p.begin()
	p.engine.WriteHeader(status)
}

func (p *previewWriter) Write(b []byte) (int, error) {
	p.begin()
	return p.engine.Write(b)
}

// Flush keeps a live-reload stream arriving as the app sends it.
func (p *previewWriter) Flush() {
	p.begin()
	_ = http.NewResponseController(p.engine).Flush()
}

// Hijack hands over the connection for an upgrade (a WebSocket). The proxy then writes the
// 101 to it from Header, so the engine's headers go there.
func (p *previewWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(p.engine).Hijack()
	if err == nil {
		maps.Copy(p.app, p.engine.Header())
	}
	return conn, rw, err
}
