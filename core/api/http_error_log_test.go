// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// A browser that does not trust the server's certificate yet ends the handshake: nothing
// failed on the server, so its log has no ERROR line. What net/http reports of the server
// itself stays an ERROR.
func TestARefusedCertificateIsNotAServerError(t *testing.T) {
	out := &lockedLog{}
	s := &Server{log: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Config = s.NewHTTPServer("")
	srv.StartTLS()
	defer srv.Close()

	// The default client does not know the test server's authority.
	if res, err := http.Get(srv.URL); err == nil {
		_ = res.Body.Close()
		t.Fatal("the client accepted a certificate it does not trust")
	}
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), "TLS handshake error"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the refused handshake left no line: %q", out)
		}
	}
	if got := out.String(); !strings.Contains(got, "level=INFO") || strings.Contains(got, "level=ERROR") {
		t.Fatalf("log = %q, want the handshake at INFO", got)
	}

	srv.Config.ErrorLog.Print("http: Accept error: too many open files; retrying in 5ms")
	if got := out.String(); !strings.Contains(got, `level=ERROR msg="http: Accept error: too many open files; retrying in 5ms"`) {
		t.Fatalf("log = %q, want the server's own error at ERROR", got)
	}
}
