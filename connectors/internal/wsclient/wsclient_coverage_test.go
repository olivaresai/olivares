// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package wsclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCoverageOptionsDefaultsAndCustom(t *testing.T) {
	var zero Options
	assert.Equal(t, int64(defaultMaxMessageBytes), zero.maxMessageBytes())
	assert.Equal(t, defaultHandshake, zero.handshakeTimeout())

	neg := Options{MaxMessageBytes: -5, HandshakeTimeout: -time.Second}
	assert.Equal(t, int64(defaultMaxMessageBytes), neg.maxMessageBytes())
	assert.Equal(t, defaultHandshake, neg.handshakeTimeout())

	custom := Options{MaxMessageBytes: 2048, HandshakeTimeout: 3 * time.Second}
	assert.Equal(t, int64(2048), custom.maxMessageBytes())
	assert.Equal(t, 3*time.Second, custom.handshakeTimeout())
}

func TestCoverageDialValidation(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		rawURL string
		want   string
	}{
		{name: "invalid url", rawURL: "://bad", want: "parse url"},
		{name: "http scheme", rawURL: "http://127.0.0.1:8080/ws", want: "unsupported scheme"},
		{name: "https scheme", rawURL: "https://127.0.0.1:8080/ws", want: "unsupported scheme"},
		{name: "missing host", rawURL: "ws:///chat", want: "missing host"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Dial(ctx, tc.rawURL, nil, Options{})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestCoverageDialAddress(t *testing.T) {
	cases := []struct {
		rawURL string
		want   string
	}{
		{"ws://example.com/socket", "example.com:80"},
		{"wss://example.com/socket", "example.com:443"},
		{"ws://example.com:8080/socket", "example.com:8080"},
		{"wss://example.com:8443/socket", "example.com:8443"},
		{"wss://[::1]/socket", "[::1]:443"},
	}
	for _, tc := range cases {
		u, err := url.Parse(tc.rawURL)
		require.NoError(t, err)
		assert.Equal(t, tc.want, dialAddress(u))
	}
}

func TestCoverageHandshakeRequestAndCopyHeaders(t *testing.T) {
	u, err := url.Parse("wss://example.com/v1/stream?a=1")
	require.NoError(t, err)

	extra := http.Header{
		"X-Trace":                  []string{"t1", "t2"},
		"Sec-WebSocket-Protocol":   []string{"chat"},
		"Sec-WebSocket-Extensions": []string{"permessage-deflate"},
	}
	req, err := handshakeRequest(u, "dGhlIH"+"NhbXBsZSBub25jZQ==", extra)
	require.NoError(t, err)
	assert.Equal(t, "https", req.URL.Scheme)
	assert.Equal(t, "Upgrade", req.Header.Get("Connection"))
	assert.Equal(t, "websocket", req.Header.Get("Upgrade"))
	assert.Equal(t, "13", req.Header.Get("Sec-WebSocket-Version"))
	assert.Equal(t, "dGhlIH"+"NhbXBsZSBub25jZQ==", req.Header.Get("Sec-WebSocket-Key"))
	assert.Equal(t, []string{"t1", "t2"}, req.Header.Values("X-Trace"))
	assert.Empty(t, req.Header.Get("Sec-WebSocket-Protocol"))
	assert.Empty(t, req.Header.Get("Sec-WebSocket-Extensions"))
}

func TestCoverageVerifyHandshakeErrorsAndSuccess(t *testing.T) {
	key := "dGhlIH" + "NhbXBsZSBub25jZQ=="
	validAccept := acceptKey(key)

	validResp := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusSwitchingProtocols,
			Header: func() http.Header {
				h := http.Header{}
				h.Set("Upgrade", "WebSocket")
				h.Set("Connection", "keep-alive, Upgrade")
				h.Set("Sec-WebSocket-Accept", validAccept)
				return h
			}(),
		}
	}

	require.NoError(t, verifyHandshake(validResp(), key))

	rStatus := validResp()
	rStatus.StatusCode = http.StatusOK
	require.ErrorContains(t, verifyHandshake(rStatus, key), "handshake status 200")

	rUpgrade := validResp()
	rUpgrade.Header.Del("Upgrade")
	require.ErrorContains(t, verifyHandshake(rUpgrade, key), "missing websocket upgrade")

	rConn := validResp()
	rConn.Header.Set("Connection", "keep-alive")
	require.ErrorContains(t, verifyHandshake(rConn, key), "missing connection upgrade")

	rExt := validResp()
	rExt.Header.Set("Sec-WebSocket-Extensions", "permessage-deflate")
	require.ErrorContains(t, verifyHandshake(rExt, key), "unexpected websocket extension")

	rAccept := validResp()
	rAccept.Header.Set("Sec-WebSocket-Accept", "wrong")
	require.ErrorContains(t, verifyHandshake(rAccept, key), "bad websocket accept")
}

func TestCoverageHeaderToken(t *testing.T) {
	assert.True(t, headerToken("Upgrade", "upgrade"))
	assert.True(t, headerToken("keep-alive, UPGRADE , close", "upgrade"))
	assert.False(t, headerToken("keep-alive, close", "upgrade"))
	assert.False(t, headerToken("", "upgrade"))
}

func TestCoverageReadMessageProtocolErrorsAndControl(t *testing.T) {
	t.Run("binary and pong ignored", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			if err := writeServerFrame(sc.conn, opPong, []byte("ok"), true, false, 0); err != nil {
				return err
			}
			return writeServerFrame(sc.conn, opBinary, []byte{0x01, 0x02, 0x03}, true, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{})
		require.NoError(t, err)
		defer c.Close()

		msg, err := c.ReadMessage(ctx)
		require.NoError(t, err)
		assert.Equal(t, []byte{0x01, 0x02, 0x03}, msg)
		srv.wait(t)
	})

	t.Run("unexpected continuation", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			return writeServerFrame(sc.conn, opContinuation, []byte("orphan"), true, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{})
		require.NoError(t, err)

		_, err = c.ReadMessage(ctx)
		require.ErrorContains(t, err, "unexpected continuation")
		srv.waitAfterClientReject(t)
	})

	t.Run("data frame while fragmented open", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			if err := writeServerFrame(sc.conn, opText, []byte("part1"), false, false, 0); err != nil {
				return err
			}
			return writeServerFrame(sc.conn, opText, []byte("part2"), true, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{})
		require.NoError(t, err)

		_, err = c.ReadMessage(ctx)
		require.ErrorContains(t, err, "data frame while fragmented message open")
		srv.waitAfterClientReject(t)
	})

	t.Run("continuation exceeds maxMessageBytes", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			if err := writeServerFrame(sc.conn, opText, []byte("ab"), false, false, 0); err != nil {
				return err
			}
			return writeServerFrame(sc.conn, opContinuation, []byte("cde"), true, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{MaxMessageBytes: 4})
		require.NoError(t, err)

		_, err = c.ReadMessage(ctx)
		require.ErrorContains(t, err, "exceeds 4 bytes")
		srv.waitAfterClientReject(t)
	})

	t.Run("unsupported opcode", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			return writeServerFrame(sc.conn, 0x5, []byte("x"), true, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{})
		require.NoError(t, err)

		_, err = c.ReadMessage(ctx)
		require.ErrorContains(t, err, "unsupported opcode")
		srv.waitAfterClientReject(t)
	})

	t.Run("fragmented control frame", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			return writeServerFrame(sc.conn, opPing, []byte("p"), false, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{})
		require.NoError(t, err)

		_, err = c.ReadMessage(ctx)
		require.ErrorContains(t, err, "fragmented control frame")
		srv.waitAfterClientReject(t)
	})

	t.Run("oversized control frame", func(t *testing.T) {
		srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
			return writeServerFrame(sc.conn, opPing, bytes.Repeat([]byte("a"), 126), true, false, 0)
		})
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := Dial(ctx, srv.url, nil, Options{})
		require.NoError(t, err)

		_, err = c.ReadMessage(ctx)
		require.ErrorContains(t, err, "oversized control frame")
		srv.waitAfterClientReject(t)
	})
}

func TestCoverageExtendedLengthsAndWriteControlLimit(t *testing.T) {
	// 126-byte (16-bit extended length) write + read round-trip.
	payload126 := []byte(strings.Repeat("x", 300))
	srv := newWSTestServer(t, wsTestOptions{}, func(sc *serverConn) error {
		f, err := readClientFrame(sc.br)
		if err != nil {
			return err
		}
		if f.opcode != opText || !bytes.Equal(f.payload, payload126) {
			return io.ErrUnexpectedEOF
		}
		if err := writeServerFrame(sc.conn, opText, payload126, true, false, 0); err != nil {
			return err
		}
		_, _ = readClientFrame(sc.br)
		return nil
	})

	ctx, cancel := testContext(t)
	defer cancel()
	c, err := Dial(ctx, srv.url, nil, Options{})
	require.NoError(t, err)

	// Control frame > 125 bytes is rejected by writeFrame.
	err = c.writeFrame(opPing, bytes.Repeat([]byte("p"), 126))
	require.ErrorContains(t, err, "control payload too large")

	require.NoError(t, c.WriteText(ctx, payload126))
	got, err := c.ReadMessage(ctx)
	require.NoError(t, err)
	assert.Equal(t, payload126, got)

	// closeWithPayload truncates payloads > 125 bytes and Close is idempotent.
	require.NoError(t, c.closeWithPayload(bytes.Repeat([]byte("z"), 200)))
	require.NoError(t, c.Close())
	srv.wait(t)
}

func TestCoverageReadPayloadLen64BitAndOverflow(t *testing.T) {
	var valid8 [8]byte
	binary.BigEndian.PutUint64(valid8[:], 70000)
	c := &Conn{br: bufio.NewReader(bytes.NewReader(valid8[:]))}
	n, err := c.readPayloadLen(127)
	require.NoError(t, err)
	assert.Equal(t, uint64(70000), n)

	var overflow8 [8]byte
	binary.BigEndian.PutUint64(overflow8[:], ^uint64(0))
	c2 := &Conn{br: bufio.NewReader(bytes.NewReader(overflow8[:]))}
	_, err = c2.readPayloadLen(127)
	require.ErrorContains(t, err, "payload too large")
}

func TestCoverageApplyDeadlineVariants(t *testing.T) {
	var deadlines []time.Time
	set := func(ts time.Time) error {
		deadlines = append(deadlines, ts)
		return nil
	}

	// Background context (Done() == nil)
	cleanup := applyDeadline(context.Background(), set)
	cleanup()
	require.Len(t, deadlines, 2)
	assert.True(t, deadlines[0].IsZero())
	assert.True(t, deadlines[1].IsZero())

	// Context with deadline
	deadlines = nil
	dl := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), dl)
	defer cancel()
	cleanup = applyDeadline(ctx, set)
	cleanup()
	require.GreaterOrEqual(t, len(deadlines), 2)
	assert.True(t, deadlines[0].Equal(dl))
	assert.True(t, deadlines[len(deadlines)-1].IsZero())
}
