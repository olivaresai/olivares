// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package onepassword

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type errDoerCoverage struct {
	err    error
	status int
	body   string
	gotReq *http.Request
}

func (d *errDoerCoverage) Do(req *http.Request) (*http.Response, error) {
	d.gotReq = req
	if d.err != nil {
		return nil, d.err
	}
	return &http.Response{
		StatusCode: d.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(d.body)),
		Request:    req,
	}, nil
}

type errSinkCoverage struct{ err error }

func (s *errSinkCoverage) Emit(context.Context, model.Observation) error { return s.err }

func TestOnePasswordCloseClockAndTransportCoverage(t *testing.T) {
	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	if s.transport() != keyguard.DefaultClient {
		t.Fatal("default transport must be http.DefaultClient")
	}
	custom := &errDoerCoverage{}
	s.doer = custom
	if s.transport() != custom {
		t.Fatal("injected transport not returned")
	}
}

func TestOnePasswordGatherContextCancelAndBadTimestampCoverage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	s := openSource(t, newStub(t), map[string]string{"events_token": testToken})
	if err := s.Gather(ctx, &captureSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Gather err = %v, want context.Canceled", err)
	}

	d := newStub(t)
	d.on(http.MethodPost, "/api/v2/itemusages", `{"cursor":"","has_more":false,"items":[
		{"uuid":"u1","timestamp":"not-a-timestamp","vault_uuid":"v1","item_uuid":"i1","action":"reveal","user":{"uuid":"usr1"}},
		{"uuid":"u2","timestamp":"2026-06-11T09:00:00Z","vault_uuid":"v1","item_uuid":"i2","action":"fill","user":{"uuid":"usr2"}}
	]}`)
	s = openSource(t, d, map[string]string{"events_token": testToken})
	sink := &captureSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather = %v", err)
	}
	es := edges(t, sink)
	if len(es) != 1 || es[0].OriginRef != "usr2" || es[0].ResourceRef != "v1/i2" {
		t.Fatalf("unexpected edges: %+v", es)
	}
}

func TestOnePasswordGatherSinkErrorCoverage(t *testing.T) {
	d := newStub(t)
	d.on(http.MethodPost, "/api/v2/itemusages", `{"cursor":"","has_more":false,"items":[
		{"uuid":"u1","timestamp":"2026-06-11T09:00:00Z","vault_uuid":"v1","item_uuid":"i1","action":"reveal","user":{"uuid":"usr1"}}
	]}`)
	s := openSource(t, d, map[string]string{"events_token": testToken})
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &errSinkCoverage{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather err = %v, want %v", err, wantErr)
	}
}

func TestOnePasswordPostJSONErrorPathsCoverage(t *testing.T) {
	t.Run("transport error", func(t *testing.T) {
		s := New()
		s.doer = &errDoerCoverage{err: errors.New("dial failed")}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"events_token": testToken}}); err != nil {
			t.Fatal(err)
		}
		var out usagesResponse
		err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 10}, &out)
		if err == nil || !strings.Contains(err.Error(), "dial failed") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("invalid JSON decode", func(t *testing.T) {
		s := New()
		s.doer = &errDoerCoverage{status: http.StatusOK, body: "{broken"}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"events_token": testToken}}); err != nil {
			t.Fatal(err)
		}
		var out usagesResponse
		err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 10}, &out)
		if err == nil || !strings.Contains(err.Error(), "decode") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("invalid URL build error", func(t *testing.T) {
		s := New()
		s.baseURL = "http://[::1]:namedport"
		s.doer = &errDoerCoverage{status: http.StatusOK, body: `{}`}
		var out usagesResponse
		err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 10}, &out)
		if err == nil || !strings.Contains(err.Error(), "build request") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("empty token omits Authorization header", func(t *testing.T) {
		doer := &errDoerCoverage{status: http.StatusOK, body: `{"cursor":"","has_more":false,"items":[]}`}
		s := New()
		s.doer = doer
		var out usagesResponse
		if err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 5}, &out); err != nil {
			t.Fatalf("postJSON = %v", err)
		}
		if doer.gotReq == nil || doer.gotReq.Header.Get("Authorization") != "" {
			t.Fatalf("expected no Authorization header, got %q", doer.gotReq.Header.Get("Authorization"))
		}
	})
}
