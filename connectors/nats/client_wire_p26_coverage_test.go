// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package nats

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

type p26TimeoutErr struct{}

func (p26TimeoutErr) Error() string   { return "i/o timeout" }
func (p26TimeoutErr) Timeout() bool   { return true }
func (p26TimeoutErr) Temporary() bool { return true }

func TestHostPortAndControlHelpersP26(t *testing.T) {
	cases := []struct {
		server   string
		wantAddr string
		wantTLS  bool
		wantErr  bool
	}{
		{"broker.local", "broker.local:4222", false, false},
		{"nats://broker.local:5222", "broker.local:5222", false, false},
		{"natss://secure.local", "secure.local:4222", true, false},
		{"tls://secure.local:4443", "secure.local:4443", true, false},
		{"nats://", "", false, true},
		{"://bad", "", false, true},
	}
	for _, tc := range cases {
		addr, tlsScheme, err := hostPort(tc.server)
		if (err != nil) != tc.wantErr {
			t.Fatalf("hostPort(%q) err=%v wantErr=%v", tc.server, err, tc.wantErr)
		}
		if !tc.wantErr && (addr != tc.wantAddr || tlsScheme != tc.wantTLS) {
			t.Fatalf("hostPort(%q) = (%q, %v), want (%q, %v)", tc.server, addr, tlsScheme, tc.wantAddr, tc.wantTLS)
		}
	}

	for _, code := range []string{"404", "408", "409", "100", "503"} {
		if !isStatusCode(code) {
			t.Fatalf("isStatusCode(%q) = false, want true", code)
		}
	}
	for _, code := range []string{"", "200", "500"} {
		if isStatusCode(code) {
			t.Fatalf("isStatusCode(%q) = true, want false", code)
		}
	}

	if v, a := parseControlLine("msg orders.created 1 5\r\n"); v != "MSG" || a != "orders.created 1 5" {
		t.Fatalf("parseControlLine(msg) = (%q, %q)", v, a)
	}
	if v, a := parseControlLine("ping\r\n"); v != "PING" || a != "" {
		t.Fatalf("parseControlLine(ping) = (%q, %q)", v, a)
	}

	inbox1, err := newInbox()
	if err != nil || !strings.HasPrefix(inbox1, "_INBOX.") {
		t.Fatalf("newInbox() = (%q, %v)", inbox1, err)
	}
	inbox2, err := newInbox()
	if err != nil || inbox1 == inbox2 {
		t.Fatalf("newInbox() collision or error: %q vs %q, err=%v", inbox1, inbox2, err)
	}

	if _, ok := deadlineCtx(0).Deadline(); ok {
		t.Fatal("deadlineCtx(0) should not have deadline")
	}
	if _, ok := deadlineCtx(50 * time.Millisecond).Deadline(); !ok {
		t.Fatal("deadlineCtx(>0) should have deadline")
	}
	if !isTimeout(p26TimeoutErr{}) {
		t.Fatal("isTimeout should be true for net.Error timeout")
	}
	if isTimeout(errors.New("plain")) {
		t.Fatal("isTimeout should be false for non-timeout error")
	}
}

func TestWireParsingAndFramingP26(t *testing.T) {
	if s, r, n, err := parseMsgArgs("events.a 1 12"); err != nil || s != "events.a" || r != "" || n != 12 {
		t.Fatalf("parseMsgArgs(3) = (%q,%q,%d,%v)", s, r, n, err)
	}
	if s, r, n, err := parseMsgArgs("events.a 1 _INBOX.1 7"); err != nil || s != "events.a" || r != "_INBOX.1" || n != 7 {
		t.Fatalf("parseMsgArgs(4) = (%q,%q,%d,%v)", s, r, n, err)
	}
	if _, _, _, err := parseMsgArgs("too-few 1"); err == nil {
		t.Fatal("expected error for malformed MSG args")
	}
	if _, _, _, err := parseMsgArgs("events.a 1 nan"); err == nil {
		t.Fatal("expected error for non-numeric MSG size")
	}

	if s, r, h, tot, err := parseHMsgArgs("events.a 1 20 25"); err != nil || s != "events.a" || r != "" || h != 20 || tot != 25 {
		t.Fatalf("parseHMsgArgs(4) = (%q,%q,%d,%d,%v)", s, r, h, tot, err)
	}
	if s, r, h, tot, err := parseHMsgArgs("events.a 1 reply.1 20 25"); err != nil || s != "events.a" || r != "reply.1" || h != 20 || tot != 25 {
		t.Fatalf("parseHMsgArgs(5) = (%q,%q,%d,%d,%v)", s, r, h, tot, err)
	}
	if _, _, _, _, err := parseHMsgArgs("bad 1 2"); err == nil {
		t.Fatal("expected error for malformed HMSG args")
	}
	if _, _, _, _, err := parseHMsgArgs("events.a 1 30 20"); err == nil {
		t.Fatal("expected error when hdrLen > totalLen")
	}

	st, hdr := parseHeaderBlock([]byte("NATS/1.0 404 No Messages\r\nce-source: urn:svc\r\n"))
	if st != "404" || hdr["ce-source"] != "urn:svc" {
		t.Fatalf("parseHeaderBlock(status+hdr) = (%q, %+v)", st, hdr)
	}
	st2, hdr2 := parseHeaderBlock([]byte("NATS/1.0 408\r\n"))
	if st2 != "408" || hdr2 != nil {
		t.Fatalf("parseHeaderBlock(status-only) = (%q, %+v)", st2, hdr2)
	}

	msgReader := bufio.NewReader(strings.NewReader("hello\r\n"))
	msg, err := readMsg(msgReader, "subj.1 1 5")
	if err != nil || msg.Subject != "subj.1" || string(msg.Data) != "hello" {
		t.Fatalf("readMsg = (%+v, %v)", msg, err)
	}

	hdrBlock := "NATS/1.0\r\nX-Test: ok\r\n\r\n"
	body := "payload"
	hReader := bufio.NewReader(strings.NewReader(hdrBlock + body + "\r\n"))
	hmsg, err := readHMsg(hReader, "subj.2 1 24 31")
	if err != nil || hmsg.Subject != "subj.2" || hmsg.Header["X-Test"] != "ok" || string(hmsg.Data) != "payload" {
		t.Fatalf("readHMsg = (%+v, %v)", hmsg, err)
	}

	if _, err := readBody(bufio.NewReader(strings.NewReader("ab")), 5); err == nil {
		t.Fatal("expected EOF error on short readBody")
	}
}

func TestReadInfoAwaitPongAndNatsConnNextP26(t *testing.T) {
	info, err := readInfo(bufio.NewReader(strings.NewReader(`INFO {"tls_required":true,"headers":true}` + "\r\n")))
	if err != nil || !info.TLSRequired || !info.Headers {
		t.Fatalf("readInfo(valid) = (%+v, %v)", info, err)
	}
	if _, err := readInfo(bufio.NewReader(strings.NewReader("PING\r\n"))); err == nil {
		t.Fatal("expected error when INFO line is not INFO")
	}
	if _, err := readInfo(bufio.NewReader(strings.NewReader("INFO {bad}\r\n"))); err == nil {
		t.Fatal("expected error for malformed INFO json")
	}

	if err := awaitPong(bufio.NewReader(strings.NewReader("+OK\r\nPING\r\nPONG\r\n"))); err != nil {
		t.Fatalf("awaitPong(valid) = %v", err)
	}
	if err := awaitPong(bufio.NewReader(strings.NewReader("-ERR 'Authorization Violation'\r\n"))); err == nil {
		t.Fatal("expected error on -ERR during awaitPong")
	}
	if err := awaitPong(bufio.NewReader(strings.NewReader("+OK\r\n+OK\r\n+OK\r\n+OK\r\n+OK\r\n+OK\r\n+OK\r\n+OK\r\n"))); err == nil {
		t.Fatal("expected error after 8 frames without PONG")
	}

	// Drive natsConn.Next over an in-memory net.Pipe.
	clientSide, serverSide := net.Pipe()
	defer serverSide.Close()

	nc := &natsConn{
		cfg:     config{expires: 200 * time.Millisecond},
		conn:    clientSide,
		r:       bufio.NewReader(clientSide),
		inbox:   "_INBOX.test",
		apiSubj: "$JS.API.CONSUMER.MSG.NEXT.STR.CON",
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		sr := bufio.NewReader(serverSide)
		// Read PUB line and request payload.
		_, _ = sr.ReadString('\n')
		_, _ = sr.ReadString('\n')
		// Send PING (client should reply PONG), one MSG, then a 404 HMSG status to terminate batch.
		_, _ = serverSide.Write([]byte("PING\r\n"))
		_, _ = sr.ReadString('\n') // PONG
		_, _ = serverSide.Write([]byte("MSG orders.new 1 4\r\ndata\r\n"))
		hdr := "NATS/1.0 404 No Messages\r\n\r\n"
		_, _ = serverSide.Write([]byte("HMSG _INBOX.test 1 28 28\r\n" + hdr + "\r\n"))
	}()

	msgs, err := nc.Next(context.Background(), 5)
	<-done
	if err != nil {
		t.Fatalf("nc.Next error: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Subject != "orders.new" || string(msgs[0].Data) != "data" {
		t.Fatalf("unexpected msgs from Next: %+v", msgs)
	}

	if err := nc.Close(); err != nil {
		t.Fatalf("nc.Close: %v", err)
	}
	if err := nc.Close(); err != nil {
		t.Fatalf("second nc.Close should be nil, got %v", err)
	}
	if _, err := nc.Next(context.Background(), 1); err == nil {
		t.Fatal("expected error calling Next on closed natsConn")
	}
}
