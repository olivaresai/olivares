// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package slack

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/delivery"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerFuncP43 func(*http.Request) (*http.Response, error)

func (f doerFuncP43) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func httpRespP43(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestSortStringsP43(t *testing.T) {
	cases := []struct {
		in   []string
		want []string
	}{
		{in: nil, want: nil},
		{in: []string{"only"}, want: []string{"only"}},
		{in: []string{"c", "a", "b", "a"}, want: []string{"a", "a", "b", "c"}},
		{in: []string{"z", "y", "x"}, want: []string{"x", "y", "z"}},
	}
	for _, tc := range cases {
		got := append([]string(nil), tc.in...)
		sortStrings(got)
		if len(got) != len(tc.want) {
			t.Fatalf("len mismatch: got %v, want %v", got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("sortStrings(%v) = %v, want %v", tc.in, got, tc.want)
				break
			}
		}
	}
}

func TestWebhookAndAPIPayloadSplitP43(t *testing.T) {
	o := New()
	o.username = "GuardBot"
	o.channel = "#alerts"

	plain := sdk.Notification{
		Title:    "Alert",
		Body:     "Details",
		Severity: model.SeverityMedium,
		Time:     time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
	}
	whPlain := o.webhookPayload(plain)
	if whPlain.Username != "GuardBot" || len(whPlain.Attachments) != 1 || len(whPlain.Blocks) != 0 {
		t.Fatalf("webhookPayload plain = %#v", whPlain)
	}
	apiPlain := o.apiPayload(plain)
	if apiPlain.Channel != "#alerts" || len(apiPlain.Attachments) != 1 || len(apiPlain.Blocks) != 0 {
		t.Fatalf("apiPayload plain = %#v", apiPlain)
	}

	interactive := plain
	interactive.Actions = []sdk.NotificationAction{
		{ID: "approve", Label: "Approve", Value: "approve:req-1", Style: "primary"},
	}
	whAct := o.webhookPayload(interactive)
	if len(whAct.Blocks) == 0 || len(whAct.Attachments) != 0 {
		t.Fatalf("webhookPayload interactive = %#v", whAct)
	}
	apiAct := o.apiPayload(interactive)
	if apiAct.Channel != "#alerts" || len(apiAct.Blocks) == 0 || len(apiAct.Attachments) != 0 {
		t.Fatalf("apiPayload interactive = %#v", apiAct)
	}
}

func TestNotifyWebhookRedactsURLOnErrorP43(t *testing.T) {
	secretURL := "https://hooks.example.test/services/T1/B2/secret-path-p43"
	o := New()
	o.webhookURL = secretURL
	o.client = delivery.New(doerFuncP43(func(*http.Request) (*http.Response, error) {
		return httpRespP43(http.StatusOK, "ok"), nil
	}), delivery.Options{MaxAttempts: 1})

	if err := o.notifyWebhook(context.Background(), sdk.Notification{Title: "ok"}); err != nil {
		t.Fatalf("notifyWebhook 200: %v", err)
	}

	o.client = delivery.New(doerFuncP43(func(*http.Request) (*http.Response, error) {
		return httpRespP43(http.StatusBadRequest, "bad payload "+secretURL), nil
	}), delivery.Options{MaxAttempts: 1})

	err := o.notifyWebhook(context.Background(), sdk.Notification{Title: "fail"})
	if err == nil {
		t.Fatalf("expected error on 400, got nil")
	}
	if !strings.Contains(err.Error(), "status 400") {
		t.Errorf("err = %q, want status 400", err.Error())
	}
	if strings.Contains(err.Error(), "secret-path-p43") {
		t.Errorf("webhook secret URL leaked in error: %q", err.Error())
	}
}

func TestNotifyAPILogicalAndDecodeErrorsP43(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "ok true", status: http.StatusOK, body: `{"ok":true}`, wantErr: ""},
		{name: "ok false with code", status: http.StatusOK, body: `{"ok":false,"error":"channel_not_found"}`, wantErr: "channel_not_found"},
		{name: "ok false empty error", status: http.StatusOK, body: `{"ok":false}`, wantErr: "unknown_error"},
		{name: "unparseable 200 body", status: http.StatusOK, body: `not-json`, wantErr: "unparseable body"},
		{name: "http 401 failure", status: http.StatusUnauthorized, body: `unauthorized`, wantErr: "api delivery failed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := New()
			o.mode = modeAPI
			o.channel = "#ops"
			o.botToken = "tok-p43"
			o.client = delivery.New(doerFuncP43(func(*http.Request) (*http.Response, error) {
				return httpRespP43(tc.status, tc.body), nil
			}), delivery.Options{MaxAttempts: 1})

			err := o.notifyAPI(context.Background(), sdk.Notification{Title: "test"})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
