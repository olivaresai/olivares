// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/modelprovider"
)

type stubCostHook struct {
	res      Reservation
	resErr   error
	reserved Estimate
	commits  int
	releases int
}

func (h *stubCostHook) Reserve(_ context.Context, est Estimate) (Reservation, error) {
	h.reserved = est
	return h.res, h.resErr
}

func (h *stubCostHook) Commit(context.Context, Reservation, Usage) error {
	h.commits++
	return nil
}

func (h *stubCostHook) Release(context.Context, Reservation) error {
	h.releases++
	return nil
}

func TestNopCostHookAndHookOrNopCoverage(t *testing.T) {
	var nop NopCostHook
	res, err := nop.Reserve(context.Background(), Estimate{Model: "m1", MaxTokens: 128})
	if err != nil {
		t.Fatalf("NopCostHook.Reserve unexpected error: %v", err)
	}
	if !res.Allowed || res.Handle != "nop" {
		t.Fatalf("NopCostHook.Reserve = %+v, want Allowed=true Handle=nop", res)
	}
	if err := nop.Commit(context.Background(), res, Usage{InputTokens: 10, OutputTokens: 5}); err != nil {
		t.Fatalf("NopCostHook.Commit unexpected error: %v", err)
	}
	if err := nop.Release(context.Background(), res); err != nil {
		t.Fatalf("NopCostHook.Release unexpected error: %v", err)
	}

	if _, ok := hookOrNop(nil).(NopCostHook); !ok {
		t.Fatalf("hookOrNop(nil) did not return NopCostHook")
	}
	custom := &stubCostHook{}
	if hookOrNop(custom) != custom {
		t.Fatalf("hookOrNop(custom) did not return custom hook")
	}
}

func TestEstimateOfAndReserveOrDenyCoverage(t *testing.T) {
	req := MessageRequest{
		Model:     "claude-sonnet",
		Messages:  []Message{{Role: "user", Content: "hi"}},
		MaxTokens: 256,
	}
	est := estimateOf(req)
	if est.Model != "claude-sonnet" || est.MaxTokens != 256 {
		t.Fatalf("estimateOf = %+v, want Model=claude-sonnet MaxTokens=256", est)
	}

	t.Run("allowed", func(t *testing.T) {
		h := &stubCostHook{res: Reservation{Allowed: true, Handle: "r-1"}}
		got, err := reserveOrDeny(context.Background(), h, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Handle != "r-1" || h.reserved != est {
			t.Fatalf("got=%+v reserved=%+v", got, h.reserved)
		}
	})

	t.Run("denied_with_reason", func(t *testing.T) {
		h := &stubCostHook{res: Reservation{Allowed: false, Reason: "monthly cap reached"}}
		_, err := reserveOrDeny(context.Background(), h, req)
		var ge *Error
		if !errors.As(err, &ge) {
			t.Fatalf("expected *Error, got %v", err)
		}
		if ge.Code != CodeBudgetDenied || ge.HTTPStatus != 402 || ge.Message != "monthly cap reached" {
			t.Fatalf("unexpected error: %+v", ge)
		}
	})

	t.Run("denied_default_reason", func(t *testing.T) {
		h := &stubCostHook{res: Reservation{Allowed: false}}
		_, err := reserveOrDeny(context.Background(), h, req)
		var ge *Error
		if !errors.As(err, &ge) {
			t.Fatalf("expected *Error, got %v", err)
		}
		if ge.Code != CodeBudgetDenied || ge.HTTPStatus != 402 || ge.Message != "budget denied" {
			t.Fatalf("unexpected error: %+v", ge)
		}
	})

	t.Run("reserve_error_mapped", func(t *testing.T) {
		h := &stubCostHook{resErr: context.Canceled}
		_, err := reserveOrDeny(context.Background(), h, req)
		var ge *Error
		if !errors.As(err, &ge) {
			t.Fatalf("expected *Error, got %v", err)
		}
		if ge.Code != CodeCanceled {
			t.Fatalf("code = %q, want %q", ge.Code, CodeCanceled)
		}
	})
}

func TestHTTPDriverDescriptorAndAuthSchemeCoverage(t *testing.T) {
	if _, err := newHTTPDriver(Config{BaseURL: "   "}, DriverOpenAICompat, ProtocolOpenAICompat, "/v1/chat/completions", nil); err == nil {
		t.Fatal("expected error for blank BaseURL")
	}

	cases := []struct {
		name           DriverName
		protocol       Protocol
		wantScheme     modelprovider.AuthScheme
		wantTransports int
	}{
		{DriverOpenAICompat, ProtocolOpenAICompat, modelprovider.AuthBearer, 2},
		{DriverAnthropic, ProtocolAnthropic, modelprovider.AuthAnthropicKey, 2},
		{DriverOllama, ProtocolOllama, modelprovider.AuthNone, 1},
	}
	for _, tc := range cases {
		d, err := newHTTPDriver(Config{BaseURL: " https://example.invalid/// ", Credential: "tok"}, tc.name, tc.protocol, "/p", nil)
		if err != nil {
			t.Fatalf("newHTTPDriver(%s): %v", tc.name, err)
		}
		if d.base != "https://example.invalid" {
			t.Errorf("%s base = %q, want trimmed URL", tc.name, d.base)
		}
		if d.scheme != tc.wantScheme {
			t.Errorf("%s scheme = %v, want %v", tc.name, d.scheme, tc.wantScheme)
		}
		desc := d.Descriptor()
		if desc.Driver != tc.name || desc.Protocol != tc.protocol || len(desc.Transports) != tc.wantTransports {
			t.Errorf("%s descriptor = %+v", tc.name, desc)
		}
	}
}

func TestDecodeJSONAndValidateRequestCoverage(t *testing.T) {
	var parsed struct {
		OK bool `json:"ok"`
	}
	if err := decodeJSON(json.RawMessage(`{"ok":true}`), &parsed); err != nil || !parsed.OK {
		t.Fatalf("decodeJSON valid: parsed=%+v err=%v", parsed, err)
	}
	err := decodeJSON(json.RawMessage(`{invalid`), &parsed)
	var ge *Error
	if !errors.As(err, &ge) || ge.Code != CodeInternal || ge.HTTPStatus != 502 {
		t.Fatalf("decodeJSON invalid: got %v, want internal/502", err)
	}

	validReq := MessageRequest{
		Model:     "m",
		Messages:  []Message{{Role: "user", Content: "hi"}},
		MaxTokens: 16,
	}
	if err := ValidateRequest(validReq); err != nil {
		t.Fatalf("ValidateRequest(valid) = %v", err)
	}
	for _, bad := range []MessageRequest{
		{Messages: validReq.Messages, MaxTokens: 16},
		{Model: "m", MaxTokens: 16},
		{Model: "m", Messages: validReq.Messages, MaxTokens: 0},
		{Model: "m", Messages: validReq.Messages, MaxTokens: -1},
	} {
		if err := ValidateRequest(bad); err == nil {
			t.Errorf("ValidateRequest(%+v) = nil, want error", bad)
		}
	}
}

func TestMatrixCoverageComplete(t *testing.T) {
	cells := Matrix()
	if len(cells) != 9 {
		t.Fatalf("Matrix() returned %d cells, want 9", len(cells))
	}
	for i, c := range cells {
		if c.Driver == "" || c.Protocol == "" || c.Transport == "" || c.Notes == "" {
			t.Errorf("cell[%d] has empty required field: %+v", i, c)
		}
		if c.Status != StatusTested && c.Status != StatusImplemented && c.Status != StatusDesignOnly {
			t.Errorf("cell[%d] has unexpected status %q", i, c.Status)
		}
	}
}
