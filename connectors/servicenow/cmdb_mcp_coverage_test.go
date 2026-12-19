// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package servicenow

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestBasicAuthEncoding(t *testing.T) {
	if got := basicAuth("alice", "s3cr3t"); got != "YWxpY2U6czNjcjN0" {
		t.Fatalf("basicAuth = %q, want YWxpY2U6czNjcjN0", got)
	}
}

func TestNewCMDBClientValidation(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]string
		wantErr  string
	}{
		{
			name:     "invalid_url_with_path",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com/api", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid instance URL",
		},
		{
			name:     "invalid_url_with_query",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com?a=1", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid instance URL",
		},
		{
			name:     "non_loopback_http_requires_tls",
			settings: map[string]string{cfgInstanceURL: "http://inst.example.com", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "TLS is required",
		},
		{
			name:     "invalid_source_ref",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", "source_ref": "bad/ref", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid source or resource identifier",
		},
		{
			name:     "invalid_sys_id",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", "sys_id": "not-32-hex", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid source or resource identifier",
		},
		{
			name:     "basic_missing_password",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "u"},
			wantErr:  "basic credentials are required",
		},
		{
			name:     "basic_colon_in_username",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "u:bad", cfgPassword: "p"},
			wantErr:  "basic credentials are required",
		},
		{
			name:     "bearer_missing_token",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgAuthMode: authBearer},
			wantErr:  "bearer credential is required",
		},
		{
			name:     "bearer_crlf_rejected",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgAuthMode: authBearer, cfgToken: "tok\r\n"},
			wantErr:  "bearer credential is required",
		},
		{
			name:     "unknown_auth_mode",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgAuthMode: "oauth"},
			wantErr:  "invalid authentication mode",
		},
		{
			name:     "page_size_out_of_bounds",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "u", cfgPassword: "p", "page_size": "1001"},
			wantErr:  "invalid collection bounds",
		},
		{
			name:     "max_pages_zero",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "u", cfgPassword: "p", "max_pages": "0"},
			wantErr:  "invalid collection bounds",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newCMDBClient(sdk.Config{Settings: tc.settings})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	// Valid basic auth with loopback HTTP and default source_ref derivation.
	c, err := newCMDBClient(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "http://127.0.0.1:8443/",
		cfgUsername:    "svc",
		cfgPassword:    "pass",
	}})
	if err != nil {
		t.Fatalf("valid loopback client failed: %v", err)
	}
	if c.base != "http://127.0.0.1:8443" || !strings.HasPrefix(c.sourceRef, "servicenow-cmdb.") || !strings.HasPrefix(c.auth, "Basic ") {
		t.Fatalf("unexpected client fields: base=%q sourceRef=%q auth=%q", c.base, c.sourceRef, c.auth)
	}
}

func TestDecodeCMDBResourceEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"invalid_json", `{`, "invalid resource metadata"},
		{"bad_sys_id", `{"sys_id":"short","name":"srv","sys_class_name":"cmdb_ci","sys_updated_on":"2026-10-02 12:00:00"}`, "invalid resource metadata"},
		{"empty_name", `{"sys_id":"0123456789abcdef0123456789abcdef","name":"","sys_class_name":"cmdb_ci","sys_updated_on":"2026-10-02 12:00:00"}`, "invalid resource metadata"},
		{"bad_class", `{"sys_id":"0123456789abcdef0123456789abcdef","name":"srv","sys_class_name":"bad-class!","sys_updated_on":"2026-10-02 12:00:00"}`, "invalid resource metadata"},
		{"bad_timestamp", `{"sys_id":"0123456789abcdef0123456789abcdef","name":"srv","sys_class_name":"cmdb_ci","sys_updated_on":"2026/10/02"}`, "invalid resource update time"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeCMDBResource(json.RawMessage(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestCMDBSourceLifecycleAndReaderErrors(t *testing.T) {
	src := NewCMDBSource()
	desc := src.Descriptor()
	if desc.Name != "olivares.servicenow.cmdb" || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 8 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Gather(context.Background(), &cmdbSink{}); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Fatalf("Gather before Open err = %v, want not open", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close nil client: %v", err)
	}

	// NewCMDBReader without sys_id fails.
	_, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "https://inst.example.com",
		cfgAuthMode:    authBearer,
		cfgToken:       "tok",
	}})
	if err == nil || !strings.Contains(err.Error(), "configure one resource identifier") {
		t.Fatalf("NewCMDBReader missing sys_id err = %v", err)
	}

	// CMDBReader.Read rejects mismatched sys_id returned by upstream.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": cmdbRecord("ffffffffffffffffffffffffffffffff"),
		})
	}))
	defer srv.Close()

	reader, err := NewCMDBReader(cmdbConfig(srv.URL))
	if err != nil {
		t.Fatalf("NewCMDBReader: %v", err)
	}
	if _, err := reader.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "unexpected resource identifier") {
		t.Fatalf("Read mismatched sys_id err = %v", err)
	}
}

func TestServeCMDBMCPProtocolErrorsAndPing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	reader, err := NewCMDBReader(cmdbConfig(srv.URL))
	if err != nil {
		t.Fatalf("NewCMDBReader: %v", err)
	}

	lines := strings.Join([]string{
		`not-json`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"unknown/method"}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"wrong_tool","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"read_cmdb_resource","arguments":{"extra":1}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"read_cmdb_resource","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := reader.ServeCMDBMCP(context.Background(), strings.NewReader(lines), &out); err != nil {
		t.Fatalf("ServeCMDBMCP: %v", err)
	}

	respLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(respLines) != 8 {
		t.Fatalf("got %d responses, want 8 (notification skipped):\n%s", len(respLines), out.String())
	}

	var r0, r1, r2, r3, r5, r6, r7 map[string]any
	_ = json.Unmarshal([]byte(respLines[0]), &r0) // invalid json -> -32600
	_ = json.Unmarshal([]byte(respLines[1]), &r1) // ping -> result {}
	_ = json.Unmarshal([]byte(respLines[2]), &r2) // tools/list before init -> -32600
	_ = json.Unmarshal([]byte(respLines[3]), &r3) // unknown -> -32601
	_ = json.Unmarshal([]byte(respLines[5]), &r5) // wrong_tool -> -32602
	_ = json.Unmarshal([]byte(respLines[6]), &r6) // extra args -> -32602
	_ = json.Unmarshal([]byte(respLines[7]), &r7) // upstream 500 -> result.isError=true

	if r0["error"] == nil || r1["result"] == nil || r2["error"] == nil || r3["error"] == nil || r5["error"] == nil || r6["error"] == nil {
		t.Fatalf("unexpected protocol responses:\n%s", out.String())
	}
	res7, ok := r7["result"].(map[string]any)
	if !ok || res7["isError"] != true {
		t.Fatalf("expected isError=true on upstream 500, got %v", r7)
	}
}
