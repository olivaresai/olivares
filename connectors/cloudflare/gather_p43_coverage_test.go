// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type roundTripFuncP43 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP43) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type sinkP43 struct {
	obs     []model.Observation
	emitErr error
}

func (s *sinkP43) Emit(_ context.Context, obs model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, obs)
	return nil
}

func jsonRespP43(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func newTestSourceP43(rt http.RoundTripper) *Source {
	return &Source{
		cfg: config{
			apiToken:  "cf-tok-p43",
			accountID: "acct-p43",
			zoneID:    "zone-p43",
			apiBase:   "https://cf.example.test/client/v4",
			timeout:   5 * time.Second,
		},
		cl: newClient("https://cf.example.test/client/v4", "cf-tok-p43", &http.Client{Transport: rt}),
	}
}

func TestEmitOrFindingSuccessAndErrorP43(t *testing.T) {
	at := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	src := newTestSourceP43(nil)

	t.Run("sorts rows by resRef before emitting", func(t *testing.T) {
		sink := &sinkP43{}
		err := src.emitOrFinding(context.Background(), sink, originAccount, "acct-p43", "list failed", func() ([]edgeRow, error) {
			return []edgeRow{
				{originKind: originAccount, originRef: "acct-p43", resKind: resWorker, resRef: "zeta"},
				{originKind: originAccount, originRef: "acct-p43", resKind: resWorker, resRef: "alpha"},
			}, nil
		}, at)
		if err != nil {
			t.Fatalf("emitOrFinding: %v", err)
		}
		if len(sink.obs) != 2 {
			t.Fatalf("emitted %d obs, want 2", len(sink.obs))
		}
		e0 := sink.obs[0].(model.EdgeObservation)
		e1 := sink.obs[1].(model.EdgeObservation)
		if e0.ResourceRef != "alpha" || e1.ResourceRef != "zeta" {
			t.Fatalf("order = [%q, %q], want [alpha, zeta]", e0.ResourceRef, e1.ResourceRef)
		}
	})

	t.Run("emits health finding on list error", func(t *testing.T) {
		sink := &sinkP43{}
		err := src.emitOrFinding(context.Background(), sink, originAccount, "acct-p43", "list failed", func() ([]edgeRow, error) {
			return nil, errors.New("upstream 500")
		}, at)
		if err != nil {
			t.Fatalf("emitOrFinding: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("emitted %d obs, want 1 finding", len(sink.obs))
		}
		f, ok := sink.obs[0].(model.FindingReport)
		if !ok || f.Kind != "health" || f.Title != "list failed" {
			t.Fatalf("got %#v, want health finding", sink.obs[0])
		}
	})

	t.Run("returns ctx.Err on canceled context without finding", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		sink := &sinkP43{}
		err := src.emitOrFinding(ctx, sink, originAccount, "acct-p43", "list failed", func() ([]edgeRow, error) {
			return nil, errors.New("canceled")
		}, at)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(sink.obs) != 0 {
			t.Fatalf("emitted %d obs on cancel, want 0", len(sink.obs))
		}
	})

	t.Run("propagates sink Emit error", func(t *testing.T) {
		sink := &sinkP43{emitErr: errors.New("sink full")}
		err := src.emitOrFinding(context.Background(), sink, originAccount, "acct-p43", "list failed", func() ([]edgeRow, error) {
			return []edgeRow{{originKind: originAccount, originRef: "acct-p43", resKind: resWorker, resRef: "w1"}}, nil
		}, at)
		if err == nil || !strings.Contains(err.Error(), "sink full") {
			t.Fatalf("err = %v, want sink full", err)
		}
	})
}

func TestGatherWorkersAndRoutesDecodeP43(t *testing.T) {
	at := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)

	t.Run("workers skips empty id and handles malformed item", func(t *testing.T) {
		src := newTestSourceP43(roundTripFuncP43(func(req *http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `{"success":true,"result":[{"id":""},{"id":"worker-b"},{"id":"worker-a"}]}`), nil
		}))
		sink := &sinkP43{}
		if err := src.gatherWorkers(context.Background(), sink, at); err != nil {
			t.Fatalf("gatherWorkers: %v", err)
		}
		if len(sink.obs) != 2 {
			t.Fatalf("emitted %d obs, want 2", len(sink.obs))
		}
		if e := sink.obs[0].(model.EdgeObservation); e.ResourceRef != "worker-a" || e.ResourceKind != resWorker {
			t.Fatalf("first edge = %#v", e)
		}

		badSrc := newTestSourceP43(roundTripFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `{"success":true,"result":[123]}`), nil
		}))
		badSink := &sinkP43{}
		if err := badSrc.gatherWorkers(context.Background(), badSink, at); err != nil {
			t.Fatalf("gatherWorkers bad item: %v", err)
		}
		if len(badSink.obs) != 1 {
			t.Fatalf("bad item emitted %d obs, want 1 health finding", len(badSink.obs))
		}
		if f, ok := badSink.obs[0].(model.FindingReport); !ok || f.Kind != "health" {
			t.Fatalf("got %#v, want health finding", badSink.obs[0])
		}
	})

	t.Run("worker routes skips empty pattern and sets toolRef", func(t *testing.T) {
		src := newTestSourceP43(roundTripFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `{"success":true,"result":[{"id":"1","pattern":"","script":"ignored"},{"id":"2","pattern":"api.example.test/*","script":"edge-fn"}]}`), nil
		}))
		sink := &sinkP43{}
		if err := src.gatherWorkerRoutes(context.Background(), sink, at); err != nil {
			t.Fatalf("gatherWorkerRoutes: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("emitted %d obs, want 1", len(sink.obs))
		}
		e := sink.obs[0].(model.EdgeObservation)
		if e.OriginKind != originZone || e.ResourceKind != resWorkerRoute || e.ResourceRef != "api.example.test/*" || e.ToolRef != "edge-fn" {
			t.Fatalf("route edge = %#v", e)
		}
	})
}

func TestGatherR2BucketsUnwrapAndSkipP43(t *testing.T) {
	at := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	src := newTestSourceP43(roundTripFuncP43(func(*http.Request) (*http.Response, error) {
		return jsonRespP43(http.StatusOK, `{"success":true,"result":{"buckets":[{"name":""},{"name":"bucket-z"},{"name":"bucket-a"}]}}`), nil
	}))
	sink := &sinkP43{}
	if err := src.gatherR2Buckets(context.Background(), sink, at); err != nil {
		t.Fatalf("gatherR2Buckets: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d obs, want 2", len(sink.obs))
	}
	if e := sink.obs[0].(model.EdgeObservation); e.ResourceKind != resR2Bucket || e.ResourceRef != "bucket-a" {
		t.Fatalf("first bucket edge = %#v", e)
	}
}

func TestLogpushRowsAndGatherLogpushP43(t *testing.T) {
	at := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	src := newTestSourceP43(roundTripFuncP43(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/client/v4/accounts/acct-p43/logpush/jobs":
			return jsonRespP43(http.StatusOK, `{"success":true,"result":[{"id":42,"dataset":"audit_logs","destination_conf":"https://user:pass@logs.example.test/ingest?token=secret123"}]}`), nil
		case "/client/v4/zones/zone-p43/logpush/jobs":
			return jsonRespP43(http.StatusOK, `{"success":true,"result":[{"id":7,"dataset":"http_requests","destination_conf":"s3://my-bucket/logs?region=us-east-1"}]}`), nil
		default:
			return jsonRespP43(http.StatusOK, `{"success":true,"result":["not-an-object"]}`), nil
		}
	}))

	sink := &sinkP43{}
	if err := src.gatherAccountLogpush(context.Background(), sink, at); err != nil {
		t.Fatalf("gatherAccountLogpush: %v", err)
	}
	if err := src.gatherZoneLogpush(context.Background(), sink, at); err != nil {
		t.Fatalf("gatherZoneLogpush: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d obs, want 2", len(sink.obs))
	}
	acctEdge := sink.obs[0].(model.EdgeObservation)
	if acctEdge.OriginKind != originAccount || acctEdge.ResourceRef != "audit_logs#42" {
		t.Fatalf("acct logpush edge = %#v", acctEdge)
	}
	if strings.Contains(acctEdge.ToolRef, "pass") || strings.Contains(acctEdge.ToolRef, "secret123") {
		t.Fatalf("destination credentials leaked in ToolRef: %q", acctEdge.ToolRef)
	}
	zoneEdge := sink.obs[1].(model.EdgeObservation)
	if zoneEdge.OriginKind != originZone || zoneEdge.ResourceRef != "http_requests#7" {
		t.Fatalf("zone logpush edge = %#v", zoneEdge)
	}

	if _, err := src.logpushRows(context.Background(), "/bad", originAccount, "acct-p43"); err == nil || !strings.Contains(err.Error(), "decode logpush job") {
		t.Fatalf("bad logpushRows err = %v, want decode logpush job", err)
	}
}
