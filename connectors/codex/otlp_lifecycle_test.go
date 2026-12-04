// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0
//
// The receiver's LIFECYCLE: off by default, bound in Open, closed in Close.
//
// ⛔ It exists because a half-wired receiver goes unnoticed. It compiles, its unit tests pass and
// the port never opens — or worse, it opens and nobody closes it. These cells test the WIRE, not the
// component.
package codex

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

// OFF BY DEFAULT. A connector that opens a port without anyone asking is a new surface
// that nobody decided: Codex telemetry is enabled, not inherited.
func TestOTLPReceiverIsOffByDefault(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	if s.otlp != nil {
		t.Fatal("the receiver came up without being asked")
	}
	if n, d := s.drainOTLP(); n != 0 || d != 0 {
		t.Fatalf("drain with the receiver off returned %d/%d", n, d)
	}
}

// BOUND IN Open and SERVING: checked with a real request, not with `s.otlp != nil`. A pointer
// does not prove the port accepts.
func TestOTLPReceiverBindsAndServesWhenEnabled(t *testing.T) {
	s := New()
	cfg := sdk.Config{Settings: map[string]string{
		"otlp_http":      "true",
		"otlp_http_addr": "127.0.0.1:0",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	if s.otlpLis == nil {
		t.Fatal("no listener was bound")
	}
	addr := s.otlpLis.Addr().String()
	resp, err := http.Post("http://"+addr+"/", "application/x-protobuf",
		nil)
	if err != nil {
		t.Fatalf("el puerto no acepta: %v", err)
	}
	_ = resp.Body.Close()

	// ⛔ AND IT REALLY CLOSES. A Close that does not close leaves the port taken until the
	//    process dies, and the next start fails with «address already in use» without saying why —
	//    exactly what happened to me while bringing up test engines.
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("the port still accepts after Close")
	}
}
