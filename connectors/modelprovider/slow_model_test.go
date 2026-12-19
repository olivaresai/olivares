// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelprovider

import (
	"context"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/boundedhttp/boundedhttptest"
)

// A model may think before its first byte, and answer for as long as it has something to say.
// The server passes a client of its own, which has no timeout: it waits the same.
func TestClientsWaitForASlowModel(t *testing.T) {
	ctx := context.Background()
	for name, doer := range map[string]func() Doer{
		"default client": func() Doer { return nil },
		"given client":   func() Doer { return &http.Client{Transport: http.DefaultTransport} },
	} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				answer http.HandlerFunc
				call   func(d Doer) error
				want   time.Duration
				ok     bool
			}{
				{"first byte of a stream after 25 s", boundedhttptest.JSON(25*time.Second, 1, 0), stream, 25 * time.Second, true},
				{"a stream of 90 s", boundedhttptest.JSON(0, 46, 2*time.Second), stream, 90 * time.Second, true},
				{"a stream of two hours", boundedhttptest.JSON(0, 121, time.Minute), stream, 2 * time.Hour, true},
				{"a whole answer after 60 s", boundedhttptest.JSON(time.Minute, 1, 0), whole, time.Minute, true},
				{"a usage page after 60 s", boundedhttptest.JSON(time.Minute, 1, 0), func(d Doer) error {
					return NewClient("http://model.example", d, AuthNone, "", nil).GetJSON(ctx, "/v1/usage", nil, nil)
				}, time.Minute, true},
				{"a model that never answers", boundedhttptest.JSON(time.Hour, 1, 0), whole, 10 * time.Minute, false},
				{"a stream that stops", boundedhttptest.JSON(0, 2, time.Hour), stream, 10 * time.Minute, false},
				{"a batch result that stops", boundedhttptest.JSON(0, 2, time.Hour), results, 10 * time.Minute, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						boundedhttptest.Serve(t, tc.answer)
						start := time.Now()
						err := tc.call(doer())
						if took := time.Since(start); (err == nil) != tc.ok || took != tc.want {
							t.Errorf("after %s: %v; want ok = %v after %s", took, err, tc.ok, tc.want)
						}
					})
				})
			}
		})
	}
}

func stream(d Doer) error {
	body, err := NewInferenceClient("http://model.example", d, AuthNone, "", nil).PostStream(context.Background(), "/v1", map[string]any{}, nil)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	_, err = io.Copy(io.Discard, body)
	return err
}

func whole(d Doer) error {
	return NewInferenceClient("http://model.example", d, AuthNone, "", nil).PostJSON(context.Background(), "/v1", map[string]any{}, nil, nil)
}

func results(d Doer) error {
	_, err := NewInferenceClient("http://model.example", d, AuthNone, "", nil).GetBytes(context.Background(), "/v1/results", nil)
	return err
}
