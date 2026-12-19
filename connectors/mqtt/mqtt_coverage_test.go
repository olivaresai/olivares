// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mqtt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestCovMQTTParseBroker(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantHost   string
		wantScheme string
		wantErr    bool
	}{
		{name: "bare_host_port", raw: "broker.local:1883", wantHost: "broker.local:1883", wantScheme: "tcp"},
		{name: "tcp_default_port", raw: "tcp://broker.local", wantHost: "broker.local:1883", wantScheme: "tcp"},
		{name: "mqtt_explicit_port", raw: "mqtt://broker.local:1884", wantHost: "broker.local:1884", wantScheme: "mqtt"},
		{name: "tls_default_port", raw: "tls://broker.local", wantHost: "broker.local:8883", wantScheme: "tls"},
		{name: "ssl_default_port", raw: "ssl://broker.local", wantHost: "broker.local:8883", wantScheme: "ssl"},
		{name: "mqtts_explicit_port", raw: "mqtts://broker.local:8884", wantHost: "broker.local:8884", wantScheme: "mqtts"},
		{name: "missing_host", raw: "tcp:///path", wantErr: true},
		{name: "unsupported_scheme", raw: "http://broker.local:1883", wantErr: true},
		{name: "malformed_url", raw: "tcp://[::1", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host, scheme, err := parseBroker(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseBroker(%q) succeeded (%q, %q), want error", tc.raw, host, scheme)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseBroker(%q) error: %v", tc.raw, err)
			}
			if host != tc.wantHost || scheme != tc.wantScheme {
				t.Fatalf("parseBroker(%q) = (%q, %q), want (%q, %q)", tc.raw, host, scheme, tc.wantHost, tc.wantScheme)
			}
		})
	}
}

func TestCovMQTTSplitCSV(t *testing.T) {
	if got := splitCSV(""); got != nil {
		t.Fatalf("splitCSV(\"\") = %v, want nil", got)
	}
	if got := splitCSV("   "); got != nil {
		t.Fatalf("splitCSV(whitespace) = %v, want nil", got)
	}
	got := splitCSV(" spBv1.0/# , , sensors/+/temp , ")
	if len(got) != 2 || got[0] != "spBv1.0/#" || got[1] != "sensors/+/temp" {
		t.Fatalf("splitCSV() = %v, want [spBv1.0/# sensors/+/temp]", got)
	}
}

func TestCovMQTTLoadConfigAndDescriptorFields(t *testing.T) {
	// Missing broker fails.
	if _, err := loadConfig(sdk.Config{}); err == nil {
		t.Fatal("loadConfig(empty) succeeded, want error")
	}

	// Plain broker applies defaults.
	plain, err := loadConfig(sdk.Config{Settings: map[string]string{
		"broker":    "tcp://broker.example.com",
		"keepalive": "-5s",
	}})
	if err != nil {
		t.Fatalf("loadConfig(plain) error: %v", err)
	}
	if plain.host != "broker.example.com:1883" || plain.brokerRef != "broker.example.com:1883" {
		t.Fatalf("host/brokerRef = (%q, %q), want broker.example.com:1883", plain.host, plain.brokerRef)
	}
	if plain.useTLS || plain.tls != nil {
		t.Fatal("expected plain broker to have TLS disabled")
	}
	if plain.clientID != defaultClientID {
		t.Fatalf("clientID = %q, want %q", plain.clientID, defaultClientID)
	}
	if len(plain.topics) != 1 || plain.topics[0] != defaultTopic {
		t.Fatalf("topics = %v, want [%s]", plain.topics, defaultTopic)
	}
	if plain.keepalive != defaultKeepalive {
		t.Fatalf("keepalive = %v, want %v", plain.keepalive, defaultKeepalive)
	}

	// TLS scheme enables TLS and honors explicit overrides.
	secure, err := loadConfig(sdk.Config{Settings: map[string]string{
		"broker":         "tls://broker.example.com",
		"broker_ref":     "plant-broker",
		"client_id":      "obs-01",
		"topics":         "a/#, b/c",
		"keepalive":      "15s",
		"otel_messaging": "true",
	}})
	if err != nil {
		t.Fatalf("loadConfig(tls) error: %v", err)
	}
	if !secure.useTLS || secure.tls == nil {
		t.Fatal("expected tls:// broker to enable TLS")
	}
	if secure.brokerRef != "plant-broker" || secure.clientID != "obs-01" {
		t.Fatalf("overrides not applied: brokerRef=%q clientID=%q", secure.brokerRef, secure.clientID)
	}
	if len(secure.topics) != 2 || secure.topics[0] != "a/#" || secure.topics[1] != "b/c" {
		t.Fatalf("topics = %v, want [a/# b/c]", secure.topics)
	}
	if secure.keepalive != 15*time.Second || !secure.otelMessaging {
		t.Fatalf("keepalive=%v otelMessaging=%v, want 15s / true", secure.keepalive, secure.otelMessaging)
	}

	// Descriptor fields include required broker and secret password.
	fields := descriptorFields()
	var sawBroker, sawPassword bool
	for _, f := range fields {
		if f.Key == "broker" && f.Required {
			sawBroker = true
		}
		if f.Key == "password" && f.Secret {
			sawPassword = true
		}
	}
	if !sawBroker || !sawPassword {
		t.Fatalf("descriptorFields missing expected metadata: sawBroker=%v sawPassword=%v", sawBroker, sawPassword)
	}
}

func TestCovMQTTServeTemperatureMCPProtocol(t *testing.T) {
	reader := &TemperatureReader{}
	input := strings.Join([]string{
		`not-json`,
		`{"jsonrpc":"1.0","id":0,"method":"ping"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"other","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"read_temperature","arguments":{"extra":1}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"unknown/method"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := reader.ServeTemperatureMCP(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeTemperatureMCP() error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 10 input lines minus 1 notification = 9 responses.
	if len(lines) != 9 {
		t.Fatalf("got %d response lines, want 9:\n%s", len(lines), out.String())
	}

	type rpcResp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  map[string]any  `json:"result"`
		Error   *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	parse := func(line string) rpcResp {
		t.Helper()
		var r rpcResp
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("unmarshal response %q: %v", line, err)
		}
		return r
	}

	// Invalid JSON and wrong jsonrpc version both return -32600.
	if r := parse(lines[0]); r.Error == nil || r.Error.Code != -32600 {
		t.Fatalf("line 0 = %+v, want error -32600", r)
	}
	if r := parse(lines[1]); r.Error == nil || r.Error.Code != -32600 {
		t.Fatalf("line 1 = %+v, want error -32600", r)
	}
	// ping succeeds with empty result.
	if r := parse(lines[2]); r.Error != nil || r.Result == nil {
		t.Fatalf("ping response = %+v, want result", r)
	}
	// tools/list before initialize returns -32600.
	if r := parse(lines[3]); r.Error == nil || r.Error.Code != -32600 {
		t.Fatalf("tools/list pre-init = %+v, want -32600", r)
	}
	// initialize succeeds.
	if r := parse(lines[4]); r.Error != nil || r.Result["protocolVersion"] != "2025-11-25" {
		t.Fatalf("initialize = %+v, want protocolVersion 2025-11-25", r)
	}
	// tools/list after initialize returns tools array.
	if r := parse(lines[5]); r.Error != nil || r.Result["tools"] == nil {
		t.Fatalf("tools/list post-init = %+v, want tools", r)
	}
	// tools/call with wrong name or non-empty arguments returns -32602.
	if r := parse(lines[6]); r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("tools/call wrong name = %+v, want -32602", r)
	}
	if r := parse(lines[7]); r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("tools/call extra args = %+v, want -32602", r)
	}
	// Unknown method returns -32601.
	if r := parse(lines[8]); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown method = %+v, want -32601", r)
	}

	// Canceled context stops immediately and returns ctx.Err().
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := reader.ServeTemperatureMCP(ctx, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), &bytes.Buffer{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ServeTemperatureMCP(canceled) = %v, want context.Canceled", err)
	}
}
