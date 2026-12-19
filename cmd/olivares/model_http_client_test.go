// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	claudeapi "github.com/olivaresai/olivares/connectors/claude-api"
	"github.com/olivaresai/olivares/connectors/modelprovider"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
)

// slowModel sends the headers of an answer and the answer itself, each after its own wait.
type slowModel struct{ headers, body time.Duration }

func (m slowModel) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := modelWait(req.Context(), m.headers); err != nil {
		return nil, err
	}
	answer := strings.NewReader(`{"id":"m","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: req, Body: &slowAnswer{req.Context(), m.body, answer}}, nil
}

type slowAnswer struct {
	ctx  context.Context
	wait time.Duration
	io.Reader
}

func (a *slowAnswer) Read(p []byte) (int, error) {
	if err := modelWait(a.ctx, a.wait); err != nil {
		return 0, err
	}
	a.wait = 0
	return a.Reader.Read(p)
}

func (a *slowAnswer) Close() error { return nil }

func modelWait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// A model request has the same limits with trace export on and off, signed for AWS or not.
func TestModelHTTPClientLimitsAreTheSameWithTracing(t *testing.T) {
	ctx := context.Background()
	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer collector.Close()
	for name, export := range map[string]bool{"tracing off": false, "tracing on": true} {
		tracer, err := obstrace.New(ctx, obstrace.Config{Enabled: export, Endpoint: collector.URL, Protocol: obstrace.ProtocolHTTP, Insecure: true, SampleRatio: 1})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tracer.Shutdown(ctx) }()
		for path, doer := range map[string]func() modelprovider.Doer{
			"direct": func() modelprovider.Doer { return modelHTTPClient(tracer) },
			"aws": func() modelprovider.Doer {
				return claudeapi.NewSigV4Doer(modelHTTPClient(tracer), "AKID", "SECRET", "", "aws-external-anthropic", "us-east-1", nil)
			},
		} {
			for answer, tc := range map[string]struct {
				model slowModel
				want  time.Duration
				ok    bool
			}{
				"long answer":  {slowModel{9 * time.Minute, 9 * time.Minute}, 18 * time.Minute, true},
				"no answer":    {slowModel{time.Hour, 0}, 10 * time.Minute, false},
				"answer stops": {slowModel{time.Minute, time.Hour}, 11 * time.Minute, false},
			} {
				t.Run(name+"/"+path+"/"+answer, func(t *testing.T) {
					if tracer.Enabled() != export {
						t.Skip("this build has no trace export")
					}
					old := http.DefaultTransport
					http.DefaultTransport = tc.model
					defer func() { http.DefaultTransport = old }()
					synctest.Test(t, func(t *testing.T) {
						start := time.Now()
						_, err := claudeapi.NewInference(claudeapi.InferenceConfig{BaseURL: "https://model.example", Doer: doer()}).CreateMessage(ctx, claudeapi.MessageRequest{
							Model: "claude", MaxTokens: 1,
							Messages: []claudeapi.Message{{Role: "user", Content: []claudeapi.ContentBlock{claudeapi.TextBlock("hi")}}},
						})
						if took := time.Since(start); (err == nil) != tc.ok || took != tc.want {
							t.Errorf("after %s: %v; want ok = %v after %s", took, err, tc.ok, tc.want)
						}
					})
				})
			}
		}
	}
}
