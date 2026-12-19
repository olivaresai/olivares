// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

type p41ByteReader struct {
	data     []byte
	pos      int
	trailErr error
	closed   bool
}

func (r *p41ByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		if r.trailErr != nil {
			return 0, r.trailErr
		}
		return 0, io.EOF
	}
	p[0] = r.data[r.pos]
	r.pos++
	return 1, nil
}

func (r *p41ByteReader) Close() error {
	r.closed = true
	return nil
}

type p41RoundTripperFunc func(*http.Request) (*http.Response, error)

func (f p41RoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestConfigUnmarshalAndValidateSourceP41(t *testing.T) {
	var validStore Config
	if err := json.Unmarshal([]byte(`{"mcp_source":"store","mcp":null,"session_tools":false}`), &validStore); err != nil {
		t.Fatalf("valid store config failed: %v", err)
	}
	if validStore.MCPSource != "store" {
		t.Fatalf("MCPSource = %q, want store", validStore.MCPSource)
	}

	invalidPayloads := []string{
		`[]`,
		`{"mcp_source":"invalid"}`,
		`{"mcp_source":"file","mcp_source":"store"}`,
		`{"mcp_source":"store","mcp":{"resource":"https://example.invalid"}}`,
		`{"mcp_source":"store","session_tools":true}`,
	}
	for _, raw := range invalidPayloads {
		var cfg Config
		if err := json.Unmarshal([]byte(raw), &cfg); err == nil {
			t.Errorf("Unmarshal(%s) succeeded, want error", raw)
		}
	}

	if err := ValidateSource(Config{MCPSource: ""}); err != nil {
		t.Errorf("ValidateSource(empty) = %v, want nil", err)
	}
	if err := ValidateSource(Config{MCPSource: "file", SessionTools: true}); err != nil {
		t.Errorf("ValidateSource(file) = %v, want nil", err)
	}
	if err := ValidateSource(Config{MCPSource: "store", SessionTools: true}); err == nil {
		t.Error("ValidateSource(store + session_tools) = nil, want error")
	}
	if err := ValidateSource(Config{MCPSource: "other"}); err == nil {
		t.Error("ValidateSource(other) = nil, want error")
	}
}

func TestCredentialPatternsValidationAndExtractionP41(t *testing.T) {
	if patterns, err := CredentialPatterns(""); err != nil || len(patterns) != 0 {
		t.Fatalf("CredentialPatterns(empty) = (%v, %v), want (nil, nil)", patterns, err)
	}

	bearer, err := CredentialPatterns("  Bearer supersecretvalue  ")
	if err != nil {
		t.Fatalf("CredentialPatterns(Bearer) error: %v", err)
	}
	for _, want := range []string{"  Bearer supersecretvalue  ", "Bearer supersecretvalue", "supersecretvalue"} {
		if !slices.Contains(bearer, want) {
			t.Errorf("Bearer patterns %v missing %q", bearer, want)
		}
	}

	rawPair := "alice:s3cr3tpass"
	encoded := base64.StdEncoding.EncodeToString([]byte(rawPair))
	basic, err := CredentialPatterns("Basic " + encoded)
	if err != nil {
		t.Fatalf("CredentialPatterns(Basic) error: %v", err)
	}
	for _, want := range []string{"Basic " + encoded, encoded, rawPair, "s3cr3tpass"} {
		if !slices.Contains(basic, want) {
			t.Errorf("Basic patterns %v missing %q", basic, want)
		}
	}

	if _, err := CredentialPatterns("Basic %%%not-base64%%%"); !errors.Is(err, mcpc.ErrUpstreamCredentialInvalid) {
		t.Errorf("invalid Basic error = %v, want ErrUpstreamCredentialInvalid", err)
	}
	if _, err := CredentialPatterns("Bearer short7"); !errors.Is(err, mcpc.ErrUpstreamCredentialTooShort) {
		t.Errorf("short Bearer error = %v, want ErrUpstreamCredentialTooShort", err)
	}
}

func TestCredentialResponseReaderChunkedLiteralAndJSONEscapeP41(t *testing.T) {
	secret := "topsecret123"
	patterns, err := CredentialPatterns("Bearer " + secret)
	if err != nil {
		t.Fatalf("CredentialPatterns: %v", err)
	}

	literalReader := NewCredentialResponseReader(&p41ByteReader{data: []byte("prefix " + secret + " suffix")}, patterns)
	if _, err := io.ReadAll(literalReader); !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		t.Fatalf("literal chunked read error = %v, want ErrUpstreamCredentialDisclosure", err)
	}
	if _, err := literalReader.Read(make([]byte, 8)); !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		t.Fatalf("sticky refusal error = %v, want ErrUpstreamCredentialDisclosure", err)
	}

	// Escape the first letter 't' (\u0074) so literal KMP does not match and JSON decode must catch it.
	escaped := "data: {\"msg\":\"\\u0074opsecret123\"}\n"
	escapedReader := NewCredentialResponseReader(&p41ByteReader{data: []byte(escaped)}, patterns)
	if _, err := io.ReadAll(escapedReader); !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		t.Fatalf("escaped JSON read error = %v, want ErrUpstreamCredentialDisclosure", err)
	}

	// Underlying transport read error leaking the secret must be replaced with disclosure sentinel.
	errBody := &p41ByteReader{data: []byte("ok"), trailErr: errors.New("upstream failed with " + secret)}
	errReader := NewCredentialResponseReader(errBody, patterns)
	if _, err := io.ReadAll(errReader); !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		t.Fatalf("leaking read error = %v, want ErrUpstreamCredentialDisclosure", err)
	}
	if err := errReader.Close(); err != nil || !errBody.closed {
		t.Fatalf("Close() err=%v closed=%v, want nil and true", err, errBody.closed)
	}
}

func TestCredentialTransportURLBasicAuthAndErrorRedactionP41(t *testing.T) {
	called := false
	tr := CredentialTransport{
		Inner: p41RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			if !strings.HasPrefix(req.Header.Get("Authorization"), "Basic ") {
				t.Errorf("expected materialized Basic Authorization header, got %q", req.Header.Get("Authorization"))
			}
			return nil, errors.New("dial error containing urlpass12345")
		}),
	}

	req := &http.Request{
		Method: http.MethodPost,
		URL:    &url.URL{Scheme: "https", Host: "example.invalid", User: url.UserPassword("svc", "urlpass12345")},
		Header: make(http.Header),
	}
	if _, err := tr.RoundTrip(req); !errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure) {
		t.Fatalf("RoundTrip leaking error = %v, want ErrUpstreamCredentialDisclosure", err)
	}
	if !called {
		t.Fatal("expected Inner RoundTrip to be invoked")
	}

	// Short credential must fail before calling Inner.
	called = false
	shortReq := &http.Request{
		Method: http.MethodPost,
		URL:    &url.URL{Scheme: "https", Host: "example.invalid"},
		Header: http.Header{"Authorization": {"Bearer tiny"}},
	}
	if _, err := tr.RoundTrip(shortReq); !errors.Is(err, mcpc.ErrUpstreamCredentialTooShort) {
		t.Fatalf("short credential error = %v, want ErrUpstreamCredentialTooShort", err)
	}
	if called {
		t.Fatal("Inner RoundTrip must not be called for a refused short credential")
	}
}

func TestGateAuditorToolCallActionAndBeforeEffectGuardsP41(t *testing.T) {
	if got := mcpToolCallAction("keyed"); got != "mcp.tool.call.keyed" {
		t.Errorf("mcpToolCallAction(keyed) = %q", got)
	}
	if got := mcpToolCallAction("request_instance"); got != "mcp.tool.call.request_instance" {
		t.Errorf("mcpToolCallAction(request_instance) = %q", got)
	}
	if got := mcpToolCallAction("other"); got != "mcp.tool.call" {
		t.Errorf("mcpToolCallAction(other) = %q", got)
	}

	if got := mcpEffectAction(mcpc.ToolDecision{EffectAction: "  mcp.task.cancel.keyed  ", OperationIDKind: "keyed"}); got != "mcp.task.cancel.keyed" {
		t.Errorf("mcpEffectAction(explicit) = %q", got)
	}
	if got := mcpEffectAction(mcpc.ToolDecision{EffectAction: "   ", OperationIDKind: "request_instance"}); got != "mcp.tool.call.request_instance" {
		t.Errorf("mcpEffectAction(fallback) = %q", got)
	}

	tid, err := model.ParseTenantID("11111111-1111-1111-1111-111111111111")
	if err != nil {
		t.Fatalf("parse tenant: %v", err)
	}
	other, err := model.ParseTenantID("22222222-2222-2222-2222-222222222222")
	if err != nil {
		t.Fatalf("parse other tenant: %v", err)
	}

	aud := GateAuditor{
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenant: tid,
	}
	if got, ok := aud.enforcedTenant(""); !ok || got != tid {
		t.Errorf("enforcedTenant(empty) = (%q, %v), want (%q, true)", got, ok, tid)
	}
	if got, ok := aud.enforcedTenant(tid.String()); !ok || got != tid {
		t.Errorf("enforcedTenant(same) = (%q, %v), want (%q, true)", got, ok, tid)
	}
	if _, ok := aud.enforcedTenant(other.String()); ok {
		t.Error("enforcedTenant(other) = true, want false")
	}
	if _, ok := aud.enforcedTenant("not-a-tenant"); ok {
		t.Error("enforcedTenant(invalid) = true, want false")
	}
	if _, ok := (GateAuditor{}).enforcedTenant(""); ok {
		t.Error("enforcedTenant with zero configured tenant = true, want false")
	}

	binding := sdk.EvidenceBinding{OperationID: "op-41", EffectDigest: "sha256:abcd"}
	rec := refusedMCPGateRecord(binding, sdk.EvidenceFaultWriteError, sdk.FailureReplay)
	if rec.State != mcpc.GateRecordRefused || rec.FailureClass != sdk.FailureReplay || rec.Receipt.Fault != sdk.EvidenceFaultWriteError {
		t.Fatalf("unexpected refused GateRecord: %+v", rec)
	}

	unwired := aud.BeforeEffect(context.Background(), mcpc.GateRecord{Binding: binding, FenceToken: "1"})
	if unwired.Fault != sdk.EvidenceFaultLedgerUnwired {
		t.Errorf("BeforeEffect(nil store) fault = %q, want %q", unwired.Fault, sdk.EvidenceFaultLedgerUnwired)
	}
}
