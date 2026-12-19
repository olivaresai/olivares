// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package wsclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func readMaskedClientFrameP70(t *testing.T, r io.Reader) (opcode byte, fin bool, payload []byte) {
	t.Helper()
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		t.Fatalf("read client frame header: %v", err)
	}
	fin = hdr[0]&0x80 != 0
	opcode = hdr[0] & 0x0f
	if hdr[1]&0x80 == 0 {
		t.Fatalf("client frame must have mask bit set")
	}
	length := uint64(hdr[1] & 0x7f)
	switch length {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			t.Fatalf("read 16-bit length: %v", err)
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			t.Fatalf("read 64-bit length: %v", err)
		}
		length = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		t.Fatalf("read mask: %v", err)
	}
	payload = make([]byte, int(length))
	if _, err := io.ReadFull(r, payload); err != nil {
		t.Fatalf("read masked payload: %v", err)
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return opcode, fin, payload
}

func writeServerFrameP70(t *testing.T, w io.Writer, fin bool, opcode byte, payload []byte) {
	t.Helper()
	first := opcode & 0x0f
	if fin {
		first |= 0x80
	}
	var hdr []byte
	hdr = append(hdr, first)
	n := len(payload)
	switch {
	case n <= 125:
		hdr = append(hdr, byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, b[:]...)
	}
	if _, err := w.Write(hdr); err != nil {
		t.Fatalf("write server frame header: %v", err)
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("write server frame payload: %v", err)
		}
	}
}

func TestAcceptKeyRFC6455VectorP70(t *testing.T) {
	const rfcKey = "dGhlIH" + "NhbXBsZSBub25jZQ=="
	const rfcWant = "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="

	if got := acceptKey(rfcKey); got != rfcWant {
		t.Fatalf("acceptKey(%q) = %q, want %q", rfcKey, got, rfcWant)
	}
	if other := acceptKey("AAAAAAAAAAAAAAAAAAAAAA=="); other == rfcWant || other == "" {
		t.Errorf("distinct key produced unexpected accept value %q", other)
	}
}

func TestCloseIdempotentAndTruncatesLongPayloadP70(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	defer func() { _ = serverSide.Close() }()

	c := &Conn{
		conn:            clientSide,
		br:              bufio.NewReader(clientSide),
		maxMessageBytes: defaultMaxMessageBytes,
	}

	done := make(chan struct{})
	var gotOp byte
	var gotFin bool
	var gotPayload []byte
	go func() {
		defer close(done)
		gotOp, gotFin, gotPayload = readMaskedClientFrameP70(t, serverSide)
	}()

	longReason := bytes.Repeat([]byte("z"), 200)
	if err := c.closeWithPayload(longReason); err != nil {
		t.Fatalf("closeWithPayload: %v", err)
	}
	<-done

	if gotOp != opClose || !gotFin {
		t.Fatalf("close frame opcode=0x%x fin=%v, want 0x%x true", gotOp, gotFin, opClose)
	}
	if len(gotPayload) != 125 {
		t.Errorf("close payload len = %d, want 125", len(gotPayload))
	}
	if err := c.Close(); err != nil {
		t.Errorf("second Close() returned error: %v", err)
	}
}

func TestReadMessageInterleavedPingDuringFragmentationP70(t *testing.T) {
	clientSide, serverSide := net.Pipe()

	c := &Conn{
		conn:            clientSide,
		br:              bufio.NewReader(clientSide),
		maxMessageBytes: defaultMaxMessageBytes,
	}
	// Close serverSide first (LIFO defer) so c.Close() does not block on net.Pipe().
	defer func() { _ = c.Close() }()
	defer func() { _ = serverSide.Close() }()

	pongCh := make(chan []byte, 1)
	go func() {
		writeServerFrameP70(t, serverSide, false, opBinary, []byte("part-1:"))
		writeServerFrameP70(t, serverSide, true, opPing, []byte("keepalive"))
		op, fin, payload := readMaskedClientFrameP70(t, serverSide)
		if op == opPong && fin {
			pongCh <- payload
		}
		writeServerFrameP70(t, serverSide, true, opContinuation, []byte("part-2"))
	}()

	msg, err := c.ReadMessage(context.Background())
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if string(msg) != "part-1:part-2" {
		t.Errorf("assembled message = %q, want %q", string(msg), "part-1:part-2")
	}

	select {
	case pong := <-pongCh:
		if string(pong) != "keepalive" {
			t.Errorf("pong payload = %q, want %q", string(pong), "keepalive")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for interleaved pong")
	}
}

func TestReadMessageUnsolicitedPongAndContextCancelP70(t *testing.T) {
	clientSide, serverSide := net.Pipe()

	c := &Conn{
		conn:            clientSide,
		br:              bufio.NewReader(clientSide),
		maxMessageBytes: defaultMaxMessageBytes,
	}
	defer func() { _ = c.Close() }()
	defer func() { _ = serverSide.Close() }()

	go func() {
		writeServerFrameP70(t, serverSide, true, opPong, []byte("unsolicited"))
		writeServerFrameP70(t, serverSide, true, opText, []byte("after-pong"))
	}()

	got, err := c.ReadMessage(context.Background())
	if err != nil {
		t.Fatalf("ReadMessage after unsolicited pong: %v", err)
	}
	if string(got) != "after-pong" {
		t.Errorf("got %q, want %q", string(got), "after-pong")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ReadMessage(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadMessage(canceled) err = %v, want context.Canceled", err)
	}
	if err := c.WriteText(canceledCtx, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Errorf("WriteText(canceled) err = %v, want context.Canceled", err)
	}
}

func TestWriteTextEmptyAndMediumFrameMaskingP70(t *testing.T) {
	clientSide, serverSide := net.Pipe()

	c := &Conn{
		conn:            clientSide,
		br:              bufio.NewReader(clientSide),
		maxMessageBytes: defaultMaxMessageBytes,
	}
	defer func() { _ = c.Close() }()
	defer func() { _ = serverSide.Close() }()

	medium := bytes.Repeat([]byte("ab"), 63) // 126 bytes -> 16-bit extended length
	type received struct {
		op      byte
		fin     bool
		payload []byte
	}
	gotCh := make(chan received, 2)
	go func() {
		for i := 0; i < 2; i++ {
			op, fin, p := readMaskedClientFrameP70(t, serverSide)
			gotCh <- received{op: op, fin: fin, payload: p}
		}
	}()

	if err := c.WriteText(context.Background(), nil); err != nil {
		t.Fatalf("WriteText(empty): %v", err)
	}
	if err := c.WriteText(context.Background(), medium); err != nil {
		t.Fatalf("WriteText(medium): %v", err)
	}

	first := <-gotCh
	if first.op != opText || !first.fin || len(first.payload) != 0 {
		t.Errorf("empty frame = (op=0x%x fin=%v len=%d), want text/fin/0", first.op, first.fin, len(first.payload))
	}
	second := <-gotCh
	if second.op != opText || !second.fin || !bytes.Equal(second.payload, medium) {
		t.Errorf("medium frame mismatch: op=0x%x fin=%v len=%d", second.op, second.fin, len(second.payload))
	}
}
