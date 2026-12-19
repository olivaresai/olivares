// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
	"github.com/olivaresai/olivares/connectors/modelprovider"
)

// A signed AWS request waits for a slow model as every other request does, whether the
// server passes a client of its own (its tracing one, which has no timeout) or none.
func TestSignedRequestsWaitForASlowModel(t *testing.T) {
	for name, inner := range map[string]func() modelprovider.Doer{
		"default client": func() modelprovider.Doer { return nil },
		"given client":   func() modelprovider.Doer { return &http.Client{Transport: http.DefaultTransport} },
	} {
		for _, tc := range []struct {
			name   string
			answer http.HandlerFunc
			want   time.Duration
			ok     bool
		}{
			{"whole answer after 60 s", boundedhttptest.JSON(time.Minute, 1, 0), time.Minute, true},
			{"answer of two hours", boundedhttptest.JSON(0, 121, time.Minute), 2 * time.Hour, true},
			{"no answer", boundedhttptest.JSON(time.Hour, 1, 0), 10 * time.Minute, false},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					boundedhttptest.Serve(t, tc.answer)
					inf := NewInference(InferenceConfig{
						BaseURL: "http://aws.example",
						Doer:    NewSigV4Doer(inner(), "AKID", "SECRET", "", "aws-external-anthropic", "us-east-1", nil),
					})
					start := time.Now()
					_, err := inf.CreateMessage(context.Background(), MessageRequest{
						Model: "claude", MaxTokens: 1,
						Messages: []Message{{Role: "user", Content: []ContentBlock{TextBlock("hi")}}},
					})
					if took := time.Since(start); (err == nil) != tc.ok || took != tc.want {
						t.Errorf("after %s: %v; want ok = %v after %s", took, err, tc.ok, tc.want)
					}
				})
			})
		}
	}
}
