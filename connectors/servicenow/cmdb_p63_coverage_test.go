// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package servicenow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p63RoundTripFunc func(*http.Request) (*http.Response, error)

func (f p63RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type p63CMDBSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p63CMDBSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func p63JSONResp(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCMDBClientConfigValidationP63(t *testing.T) {
	validSysID := "0123456789abcdef0123456789abcdef"

	cases := []struct {
		name     string
		settings map[string]string
		wantErr  string
	}{
		{
			name:     "missing_url",
			settings: map[string]string{cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid instance URL",
		},
		{
			name:     "url_with_path",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com/sub", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid instance URL",
		},
		{
			name:     "url_with_query",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com?a=1", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid instance URL",
		},
		{
			name:     "non_loopback_http",
			settings: map[string]string{cfgInstanceURL: "http://inst.example.com", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "TLS is required",
		},
		{
			name:     "invalid_source_ref",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "u", cfgPassword: "p", "source_ref": "bad/ref"},
			wantErr:  "invalid source or resource identifier",
		},
		{
			name:     "invalid_sys_id",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "u", cfgPassword: "p", "sys_id": "not-32-hex"},
			wantErr:  "invalid source or resource identifier",
		},
		{
			name:     "basic_colon_in_user",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgUsername: "a:b", cfgPassword: "p"},
			wantErr:  "basic credentials are required",
		},
		{
			name:     "bearer_crlf_token",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgAuthMode: authBearer, cfgToken: "tok\r\n"},
			wantErr:  "bearer credential is required",
		},
		{
			name:     "unknown_auth_mode",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.com", cfgAuthMode: "oauth"},
			wantErr:  "invalid authentication mode",
		},
		{
			name:     "page_size_out_of_range",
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
				t.Fatalf("newCMDBClient = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	// Valid loopback HTTP + bearer + derived sourceRef
	c, err := newCMDBClient(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "http://127.0.0.1:8443/",
		cfgAuthMode:    authBearer,
		cfgToken:       "tok-value",
		"sys_id":       validSysID,
		"page_size":    "50",
		"max_pages":    "5",
	}})
	if err != nil {
		t.Fatalf("newCMDBClient valid loopback: %v", err)
	}
	if c.base != "http://127.0.0.1:8443" {
		t.Fatalf("base = %q, want trimmed URL", c.base)
	}
	if !strings.HasPrefix(c.sourceRef, "servicenow-cmdb.") {
		t.Fatalf("derived sourceRef = %q, want servicenow-cmdb. prefix", c.sourceRef)
	}
	if c.auth != "Bearer tok-value" || c.pageSize != 50 || c.maxPages != 5 {
		t.Fatalf("unexpected client fields: auth=%q pageSize=%d maxPages=%d", c.auth, c.pageSize, c.maxPages)
	}
}

func TestDecodeCMDBResourceAndBasicAuthP63(t *testing.T) {
	if got := basicAuth("svc", "pw"); got != "c3ZjOnB3" {
		t.Fatalf("basicAuth = %q, want c3ZjOnB3", got)
	}

	good := json.RawMessage(`{"sys_id":"0123456789abcdef0123456789abcdef","name":"app-01","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 14:15:16"}`)
	res, err := decodeCMDBResource(good)
	if err != nil {
		t.Fatalf("decodeCMDBResource(good): %v", err)
	}
	if res.SysID != "0123456789abcdef0123456789abcdef" || res.Name != "app-01" || res.Class != "cmdb_ci_server" {
		t.Fatalf("unexpected resource: %+v", res)
	}
	if res.UpdatedAt.Format("2006-01-02 15:04:05") != "2026-06-03 14:15:16" {
		t.Fatalf("UpdatedAt = %v", res.UpdatedAt)
	}

	badPayloads := []string{
		`not-json`,
		`{"sys_id":"UPPERCASE0123456789abcdef0123456","name":"a","sys_class_name":"c","sys_updated_on":"2026-06-03 14:15:16"}`,
		`{"sys_id":"0123456789abcdef0123456789abcdef","name":"","sys_class_name":"c","sys_updated_on":"2026-06-03 14:15:16"}`,
		`{"sys_id":"0123456789abcdef0123456789abcdef","name":"` + strings.Repeat("x", 513) + `","sys_class_name":"c","sys_updated_on":"2026-06-03 14:15:16"}`,
		`{"sys_id":"0123456789abcdef0123456789abcdef","name":"a","sys_class_name":"bad-class","sys_updated_on":"2026-06-03 14:15:16"}`,
		`{"sys_id":"0123456789abcdef0123456789abcdef","name":"a","sys_class_name":"cmdb_ci","sys_updated_on":"2026-06-03T14:15:16Z"}`,
	}
	for i, raw := range badPayloads {
		if _, err := decodeCMDBResource(json.RawMessage(raw)); err == nil {
			t.Errorf("badPayload[%d]: got nil, want error", i)
		}
	}
}

func TestCMDBSourceGatherPaginationAndErrorsP63(t *testing.T) {
	src := NewCMDBSource()
	if desc := src.Descriptor(); desc.Name != "olivares.servicenow.cmdb" || desc.Type != sdk.TypeSource {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if err := src.Gather(context.Background(), &p63CMDBSink{}); err == nil {
		t.Fatal("Gather before Open: got nil, want error")
	}

	cfg := sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "https://inst.example.com",
		cfgUsername:    "svc",
		cfgPassword:    "sec",
		"source_ref":   "sn.prod",
		"page_size":    "2",
		"max_pages":    "3",
	}}
	if err := src.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}

	id1 := "11111111111111111111111111111111"
	id2 := "22222222222222222222222222222222"
	calls := 0
	src.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			// Short page (1 item returned out of total=3 due to ACL filter), must advance to page 2.
			body := `{"result":[{"sys_id":"` + id1 + `","name":"srv-1","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 10:00:00"}]}`
			return p63JSONResp(http.StatusOK, body, map[string]string{"X-Total-Count": "3"}), nil
		}
		body := `{"result":[{"sys_id":"` + id2 + `","name":"srv-2","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 10:05:00"}]}`
		return p63JSONResp(http.StatusOK, body, map[string]string{"X-Total-Count": "3"}), nil
	})

	sink := &p63CMDBSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather paginated: %v", err)
	}
	if calls != 2 || len(sink.edges) != 2 {
		t.Fatalf("calls=%d edges=%d, want 2 and 2", calls, len(sink.edges))
	}
	if sink.edges[0].OriginRef != "sn.prod" || sink.edges[0].Mode != model.ModeUnknown || !strings.HasSuffix(sink.edges[0].ResourceRef, id1) {
		t.Fatalf("unexpected edge[0]: %+v", sink.edges[0])
	}

	// Duplicate sys_id across pages must fail
	src.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"result":[{"sys_id":"` + id1 + `","name":"srv-1","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 10:00:00"}]}`
		return p63JSONResp(http.StatusOK, body, map[string]string{"X-Total-Count": "3"}), nil
	})
	if err := src.Gather(context.Background(), &p63CMDBSink{}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate Gather = %v, want duplicate error", err)
	}

	// Changing X-Total-Count must fail
	calls = 0
	src.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			body := `{"result":[{"sys_id":"` + id1 + `","name":"srv-1","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 10:00:00"}]}`
			return p63JSONResp(http.StatusOK, body, map[string]string{"X-Total-Count": "3"}), nil
		}
		body := `{"result":[{"sys_id":"` + id2 + `","name":"srv-2","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 10:05:00"}]}`
		return p63JSONResp(http.StatusOK, body, map[string]string{"X-Total-Count": "4"}), nil
	})
	if err := src.Gather(context.Background(), &p63CMDBSink{}); err == nil || !strings.Contains(err.Error(), "incomplete or changing") {
		t.Fatalf("changing total Gather = %v, want incomplete or changing error", err)
	}

	// Sink emit error propagation
	wantErr := errors.New("emit failed")
	src.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"result":[{"sys_id":"` + id1 + `","name":"srv-1","sys_class_name":"cmdb_ci_server","sys_updated_on":"2026-06-03 10:00:00"}]}`
		return p63JSONResp(http.StatusOK, body, map[string]string{"X-Total-Count": "1"}), nil
	})
	if err := src.Gather(context.Background(), &p63CMDBSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("sink error Gather = %v, want %v", err, wantErr)
	}

	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if src.client != nil {
		t.Fatal("Close did not clear client")
	}
}

func TestCMDBReaderReadAndValidationP63(t *testing.T) {
	if _, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "https://inst.example.com",
		cfgUsername:    "u",
		cfgPassword:    "p",
	}}); err == nil || !strings.Contains(err.Error(), "configure one resource identifier") {
		t.Fatalf("NewCMDBReader without sys_id = %v", err)
	}

	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	otherID := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	reader, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "https://inst.example.com",
		cfgAuthMode:    authBearer,
		cfgToken:       "t1",
		"sys_id":       id,
	}})
	if err != nil {
		t.Fatalf("NewCMDBReader: %v", err)
	}

	// Mismatched sys_id in response
	reader.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"result":{"sys_id":"` + otherID + `","name":"srv","sys_class_name":"cmdb_ci","sys_updated_on":"2026-06-03 10:00:00"}}`
		return p63JSONResp(http.StatusOK, body, nil), nil
	})
	if _, err := reader.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "unexpected resource identifier") {
		t.Fatalf("Read mismatched sys_id = %v", err)
	}

	// Non-200 HTTP status
	reader.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return p63JSONResp(http.StatusForbidden, `{}`, nil), nil
	})
	if _, err := reader.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "read refused") {
		t.Fatalf("Read 403 = %v", err)
	}

	// Valid read
	reader.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer t1" {
			t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
		}
		body := `{"result":{"sys_id":"` + id + `","name":"db-prod","sys_class_name":"cmdb_ci_db","sys_updated_on":"2026-06-03 12:00:00"}}`
		return p63JSONResp(http.StatusOK, body, nil), nil
	})
	item, err := reader.Read(context.Background())
	if err != nil || item.SysID != id || item.Name != "db-prod" {
		t.Fatalf("Read valid = (%+v, %v)", item, err)
	}
}

func TestServeCMDBMCPProtocolFlowP63(t *testing.T) {
	id := "cccccccccccccccccccccccccccccccc"
	reader, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "https://inst.example.com",
		cfgUsername:    "u",
		cfgPassword:    "p",
		"sys_id":       id,
	}})
	if err != nil {
		t.Fatalf("NewCMDBReader: %v", err)
	}
	reader.client.http.Transport = p63RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"result":{"sys_id":"` + id + `","name":"web-1","sys_class_name":"cmdb_ci_web","sys_updated_on":"2026-06-03 15:00:00"}}`
		return p63JSONResp(http.StatusOK, body, nil), nil
	})

	input := strings.Join([]string{
		`not-json`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"read_cmdb_resource","arguments":{"extra":1}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"read_cmdb_resource","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"unknown/method"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := reader.ServeCMDBMCP(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeCMDBMCP: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 8 {
		t.Fatalf("got %d responses, want 8 (notification produces none): %s", len(lines), out.String())
	}

	var resp map[string]any
	// Line 0: invalid JSON -> -32600
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil || resp["error"] == nil {
		t.Fatalf("line 0 = %s", lines[0])
	}
	// Line 1: tools/list before initialize -> error
	resp = nil
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil || resp["error"] == nil {
		t.Fatalf("line 1 = %s", lines[1])
	}
	// Line 6: tools/call success -> result.isError == false
	resp = nil
	if err := json.Unmarshal([]byte(lines[6]), &resp); err != nil {
		t.Fatalf("unmarshal line 6: %v", err)
	}
	resMap, ok := resp["result"].(map[string]any)
	if !ok || resMap["isError"] != false || resMap["structuredContent"] == nil {
		t.Fatalf("line 6 result = %+v", resp["result"])
	}
	// Line 7: unknown method -> -32601
	resp = nil
	if err := json.Unmarshal([]byte(lines[7]), &resp); err != nil || resp["error"] == nil {
		t.Fatalf("line 7 = %s", lines[7])
	}
}
