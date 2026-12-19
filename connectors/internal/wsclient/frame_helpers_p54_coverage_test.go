// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package wsclient

import (
	"bufio"
	"encoding/base64"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestRandomKeyP54(t *testing.T) {
	k1, err := randomKey()
	if err != nil {
		t.Fatalf("randomKey() error: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(k1)
	if err != nil {
		t.Fatalf("randomKey() not valid base64: %v", err)
	}
	if len(raw) != 16 {
		t.Fatalf("decoded key length = %d, want 16", len(raw))
	}
	k2, err := randomKey()
	if err != nil {
		t.Fatalf("second randomKey() error: %v", err)
	}
	if k1 == k2 {
		t.Fatalf("consecutive randomKey() calls collided: %q", k1)
	}
}

func TestCopyHeadersP54(t *testing.T) {
	src := http.Header{
		"X-Trace":                  []string{"a", "b"},
		"Authorization":            []string{"Bearer redacted"},
		"Sec-WebSocket-Protocol":   []string{"chat"},
		"sec-websocket-extensions": []string{"permessage-deflate"},
	}
	dst := http.Header{}
	copyHeaders(dst, src)

	if got := dst.Values("X-Trace"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("X-Trace = %v, want [a b]", got)
	}
	if got := dst.Get("Authorization"); got != "Bearer redacted" {
		t.Fatalf("Authorization = %q, want %q", got, "Bearer redacted")
	}
	if dst.Get("Sec-WebSocket-Protocol") != "" {
		t.Fatal("Sec-WebSocket-Protocol should be stripped")
	}
	if dst.Get("Sec-WebSocket-Extensions") != "" {
		t.Fatal("Sec-WebSocket-Extensions should be stripped")
	}
}

func TestIsControlP54(t *testing.T) {
	for _, op := range []byte{opClose, opPing, opPong} {
		if !isControl(op) {
			t.Fatalf("isControl(0x%x) = false, want true", op)
		}
	}
	for _, op := range []byte{opContinuation, opText, opBinary, 0x3, 0xf} {
		if isControl(op) {
			t.Fatalf("isControl(0x%x) = true, want false", op)
		}
	}
}

func readFrameFromBytesP54(t *testing.T, maxBytes int64, wire []byte) (frame, error) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	go func() {
		_, _ = serverConn.Write(wire)
		_ = serverConn.Close()
	}()
	c := &Conn{
		conn:            clientConn,
		br:              bufio.NewReader(clientConn),
		maxMessageBytes: maxBytes,
	}
	return c.readFrame()
}

func TestReadFrameValidationP54(t *testing.T) {
	f, err := readFrameFromBytesP54(t, 64, []byte{0x80 | opText, 0x02, 'o', 'k'})
	if err != nil {
		t.Fatalf("valid text frame failed: %v", err)
	}
	if !f.fin || f.opcode != opText || string(f.payload) != "ok" {
		t.Fatalf("unexpected frame: %+v", f)
	}

	cases := []struct {
		name     string
		maxBytes int64
		wire     []byte
		wantErr  string
	}{
		{
			name:     "rsv bits set",
			maxBytes: 64,
			wire:     []byte{0xc0 | opText, 0x00},
			wantErr:  "rsv bits set",
		},
		{
			name:     "masked server frame",
			maxBytes: 64,
			wire:     []byte{0x80 | opText, 0x80},
			wantErr:  "masked server frame",
		},
		{
			name:     "fragmented control frame",
			maxBytes: 64,
			wire:     []byte{opPing, 0x00},
			wantErr:  "fragmented control frame",
		},
		{
			name:     "oversized control frame",
			maxBytes: 256,
			wire:     []byte{0x80 | opPing, 126, 0x00, 126},
			wantErr:  "oversized control frame",
		},
		{
			name:     "data frame exceeds max",
			maxBytes: 4,
			wire:     []byte{0x80 | opBinary, 5, 1, 2, 3, 4, 5},
			wantErr:  "exceeds 4 bytes",
		},
		{
			name:     "truncated header",
			maxBytes: 64,
			wire:     []byte{0x81},
			wantErr:  "read frame header",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readFrameFromBytesP54(t, tc.maxBytes, tc.wire)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("readFrame() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
