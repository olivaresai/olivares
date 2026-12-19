// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mqtt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestSkipPropertyP41(t *testing.T) {
	// 0x01 Payload Format Indicator: 1 byte.
	if adv, err := skipProperty(0x01, []byte{0x01}, 0); err != nil || adv != 1 {
		t.Errorf("0x01 -> (%d, %v), want (1, nil)", adv, err)
	}
	// 0x0B Subscription Identifier: VBI (2 bytes for 128).
	vbi := encodeVBI(nil, 128)
	if adv, err := skipProperty(0x0B, vbi, 0); err != nil || adv != 2 {
		t.Errorf("0x0B -> (%d, %v), want (2, nil)", adv, err)
	}
	// 0x02 Message Expiry Interval: 4 bytes.
	if adv, err := skipProperty(0x02, make([]byte, 4), 0); err != nil || adv != 4 {
		t.Errorf("0x02 -> (%d, %v), want (4, nil)", adv, err)
	}
	// 0x23 Topic Alias: 2 bytes.
	if adv, err := skipProperty(0x23, make([]byte, 2), 0); err != nil || adv != 2 {
		t.Errorf("0x23 -> (%d, %v), want (2, nil)", adv, err)
	}
	// 0x08 Response Topic and 0x09 Correlation Data: 2-byte length + bytes.
	strProp := appendString(nil, "reply/topic")
	if adv, err := skipProperty(0x08, strProp, 0); err != nil || adv != len(strProp) {
		t.Errorf("0x08 -> (%d, %v), want (%d, nil)", adv, err, len(strProp))
	}
	if _, err := skipProperty(0x09, []byte{0x00}, 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("0x09 truncated -> %v, want io.ErrUnexpectedEOF", err)
	}
	// Unsupported property ID must fail closed.
	if _, err := skipProperty(0xFF, []byte{0x00}, 0); err == nil {
		t.Errorf("unsupported property 0xFF should return error")
	}
}

func TestBuildSubscribeOptionsAndReadPacketMaxP41(t *testing.T) {
	pkt := buildSubscribeOptions(0x1234, []string{"sensors/#", "alerts/+"}, 0x05)
	pType, flags, body, err := readPacketMax(bufio.NewReader(bytes.NewReader(pkt)), len(pkt))
	if err != nil {
		t.Fatalf("readPacketMax failed: %v", err)
	}
	if pType != pktSUBSCRIBE || flags != 0x02 {
		t.Fatalf("header = (type=%d, flags=0x%x), want (%d, 0x2)", pType, flags, pktSUBSCRIBE)
	}
	if len(body) < 3 || body[0] != 0x12 || body[1] != 0x34 || body[2] != 0x00 {
		t.Fatalf("unexpected SUBSCRIBE variable header: %x", body[:min(3, len(body))])
	}
	if body[len(body)-1] != 0x05 {
		t.Fatalf("last subscription options byte = 0x%02x, want 0x05", body[len(body)-1])
	}

	// Exceeding limit returns errRemainingTooLarge without allocating body.
	_, _, _, err = readPacketMax(bufio.NewReader(bytes.NewReader(pkt)), 2)
	if !errors.Is(err, errRemainingTooLarge) {
		t.Fatalf("readPacketMax over limit = %v, want errRemainingTooLarge", err)
	}

	// Truncated body returns io.ErrUnexpectedEOF.
	truncated := pkt[:len(pkt)-2]
	_, _, _, err = readPacketMax(bufio.NewReader(bytes.NewReader(truncated)), 1024)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("readPacketMax truncated = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestConnReadAckAndConnackP41(t *testing.T) {
	// readAck rejects wrong packet type and non-zero flags.
	wrongType := frame(pktPUBLISH, 0, []byte{0x00, 0x00, 0x00})
	c := &conn{r: bufio.NewReader(bytes.NewReader(wrongType))}
	if _, err := c.readAck(pktCONNACK); err == nil {
		t.Errorf("readAck should reject wrong packet type")
	}

	badFlags := frame(pktCONNACK, 0x01, []byte{0x00, 0x00, 0x00})
	c = &conn{r: bufio.NewReader(bytes.NewReader(badFlags))}
	if _, err := c.readAck(pktCONNACK); err == nil {
		t.Errorf("readAck should reject non-zero flags")
	}

	// Valid clean-start CONNACK succeeds.
	okConnack := frame(pktCONNACK, 0, []byte{0x00, 0x00, 0x00})
	c = &conn{r: bufio.NewReader(bytes.NewReader(okConnack))}
	if err := c.readConnack(); err != nil {
		t.Errorf("valid readConnack failed: %v", err)
	}

	// Short body, non-zero session flags, bad property length, and refused reason codes.
	c = &conn{r: bufio.NewReader(bytes.NewReader(frame(pktCONNACK, 0, []byte{0x00, 0x00})))}
	if err := c.readConnack(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short CONNACK = %v, want io.ErrUnexpectedEOF", err)
	}

	c = &conn{r: bufio.NewReader(bytes.NewReader(frame(pktCONNACK, 0, []byte{0x01, 0x00, 0x00})))}
	if err := c.readConnack(); err == nil {
		t.Errorf("non-zero session flags should fail")
	}

	c = &conn{r: bufio.NewReader(bytes.NewReader(frame(pktCONNACK, 0, []byte{0x00, 0x00, 0x05})))}
	if err := c.readConnack(); err == nil {
		t.Errorf("mismatched CONNACK property length should fail")
	}

	// connackError classification.
	for _, tc := range []struct {
		reason byte
		want   error
	}{
		{0x86, ErrBrokerCredentials},
		{0x87, ErrBrokerCredentials},
		{0x88, ErrBrokerUnavailable},
		{0x89, ErrBrokerUnavailable},
		{0x97, ErrBrokerUnavailable},
		{0x80, ErrBrokerRefused},
	} {
		c = &conn{r: bufio.NewReader(bytes.NewReader(frame(pktCONNACK, 0, []byte{0x00, tc.reason, 0x00})))}
		err := c.readConnack()
		if !errors.Is(err, tc.want) {
			t.Errorf("CONNACK reason 0x%02x -> %v, want %v", tc.reason, err, tc.want)
		}
	}
}

func TestConnReadSubackAndReadDeadlineP41(t *testing.T) {
	// Valid SUBACK for packetID 7 with 2 topics granted at QoS 0.
	okSuback := frame(pktSUBACK, 0, []byte{0x00, 0x07, 0x00, 0x00, 0x00})
	c := &conn{r: bufio.NewReader(bytes.NewReader(okSuback))}
	if err := c.readSuback(7, 2); err != nil {
		t.Errorf("valid readSuback failed: %v", err)
	}

	// Packet ID mismatch.
	c = &conn{r: bufio.NewReader(bytes.NewReader(okSuback))}
	if err := c.readSuback(8, 2); err == nil {
		t.Errorf("SUBACK packet ID mismatch should fail")
	}

	// Topic count mismatch.
	c = &conn{r: bufio.NewReader(bytes.NewReader(okSuback))}
	if err := c.readSuback(7, 1); err == nil {
		t.Errorf("SUBACK topic count mismatch should fail")
	}

	// Granted QoS 1 rejected (observer requests QoS 0).
	qos1Suback := frame(pktSUBACK, 0, []byte{0x00, 0x07, 0x00, 0x01})
	c = &conn{r: bufio.NewReader(bytes.NewReader(qos1Suback))}
	if err := c.readSuback(7, 1); err == nil {
		t.Errorf("SUBACK granted QoS 1 should fail")
	}

	// Refused subscription reason (>2) maps via connackError.
	refusedSuback := frame(pktSUBACK, 0, []byte{0x00, 0x07, 0x00, 0x87})
	c = &conn{r: bufio.NewReader(bytes.NewReader(refusedSuback))}
	if err := c.readSuback(7, 1); !errors.Is(err, ErrBrokerCredentials) {
		t.Errorf("SUBACK 0x87 -> %v, want ErrBrokerCredentials", err)
	}

	// readDeadline picks the earliest of floor (1s), nextPing, and ctx deadline.
	now := time.Now()
	soonPing := now.Add(200 * time.Millisecond)
	cPing := &conn{keepalive: time.Second, nextPing: soonPing}
	if dl := cPing.readDeadline(context.Background()); !dl.Equal(soonPing) {
		t.Errorf("readDeadline with soon nextPing = %v, want %v", dl, soonPing)
	}

	soonerCtx := now.Add(50 * time.Millisecond)
	ctx, cancel := context.WithDeadline(context.Background(), soonerCtx)
	defer cancel()
	if dl := cPing.readDeadline(ctx); !dl.Equal(soonerCtx) {
		t.Errorf("readDeadline with sooner ctx = %v, want %v", dl, soonerCtx)
	}
}
