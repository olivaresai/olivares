// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package debezium

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/brokerobs"
	"github.com/olivaresai/olivares/connectors/internal/kafkawire"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type consumerP60 struct {
	recs []kafkawire.Record
	err  error
	done bool
}

func (c *consumerP60) Topology(context.Context) (kafkawire.Topology, error) {
	return kafkawire.Topology{}, nil
}

func (c *consumerP60) Poll(ctx context.Context) ([]kafkawire.Record, error) {
	if c.err != nil {
		return nil, c.err
	}
	if !c.done {
		c.done = true
		return c.recs, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c *consumerP60) Close() {}

type sinkP60 struct {
	edges []model.EdgeObservation
	err   error
}

func (s *sinkP60) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := o.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestParseChangeMongoAndTimestampFallbackP60(t *testing.T) {
	mongoEnv := `{"op":"c","source":{"connector":"mongodb","name":"mongo-prod","db":"catalog","collection":"items","ts_ms":1700000000123}}`
	ch, ok := parseChange([]byte(mongoEnv))
	if !ok {
		t.Fatal("mongodb envelope should parse")
	}
	if ch.Op != opCreate || ch.Connector != "mongodb" || ch.Server != "mongo-prod" {
		t.Fatalf("unexpected change metadata: %+v", ch)
	}
	if ch.Table != "items" || ch.tableRef() != "catalog.items" {
		t.Fatalf("expected collection fallback to table=items, got %+v ref=%q", ch, ch.tableRef())
	}
	if ch.TSMs != 1700000000123 {
		t.Fatalf("TSMs = %d, want fallback to source.ts_ms", ch.TSMs)
	}

	if _, ok := parseChange([]byte("{bad json")); ok {
		t.Fatal("invalid JSON must not parse")
	}
	if _, ok := parseChange([]byte(`{"payload":{"source":{"table":"t"}}}`)); ok {
		t.Fatal("payload without op must not parse")
	}
}

func TestModeForOpTableRefAndSourceRefP60(t *testing.T) {
	modeCases := []struct {
		op   string
		want model.AccessMode
	}{
		{opRead, model.ModeRead},
		{opCreate, model.ModeWrite},
		{opUpdate, model.ModeWrite},
		{opDelete, model.ModeWrite},
		{opTruncate, model.ModeWrite},
		{opMessage, model.ModeUnknown},
		{"", model.ModeUnknown},
	}
	for _, tc := range modeCases {
		if got := modeForOp(tc.op); got != tc.want {
			t.Errorf("modeForOp(%q) = %q, want %q", tc.op, got, tc.want)
		}
	}

	if got := (change{DB: "d", Schema: "s", Table: "t"}).tableRef(); got != "d.s.t" {
		t.Errorf("tableRef full = %q, want d.s.t", got)
	}
	if got := (change{Table: "only"}).tableRef(); got != "only" {
		t.Errorf("tableRef table-only = %q, want only", got)
	}
	if got := (change{}).tableRef(); got != "" {
		t.Errorf("tableRef empty = %q, want empty", got)
	}

	sourceCases := []struct {
		ch   change
		want string
	}{
		{change{Connector: "postgresql", Server: "inv"}, "postgresql:inv"},
		{change{Server: "inv"}, "inv"},
		{change{Connector: "mysql"}, "mysql"},
		{change{}, "debezium"},
	}
	for _, tc := range sourceCases {
		if got := tc.ch.sourceRef(); got != tc.want {
			t.Errorf("sourceRef(%+v) = %q, want %q", tc.ch, got, tc.want)
		}
	}
}

func TestEdgesMessageAndEmptyTableSkippedP60(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if edges := (change{Op: opMessage, Table: "orders"}).edges(now); len(edges) != 0 {
		t.Fatalf("opMessage must yield no edges, got %+v", edges)
	}
	if edges := (change{Op: opCreate, DB: "shop"}).edges(now); len(edges) != 0 {
		t.Fatalf("empty table must yield no edges, got %+v", edges)
	}

	ch := change{Op: opRead, Connector: "postgresql", Server: "core", DB: "app", Schema: "public", Table: "users"}
	edges := ch.edges(now)
	if len(edges) != 1 {
		t.Fatalf("want 1 edge, got %d", len(edges))
	}
	e := edges[0]
	if e.OriginKind != kindCDCSource || e.OriginRef != "postgresql:core" ||
		e.ResourceKind != kindCDCTable || e.ResourceRef != "app.public.users" ||
		e.Mode != model.ModeRead || e.Confidence != model.ConfidenceApproximate ||
		e.ToolRef != opRead || e.Source != brokerobs.SignalDebezium || !e.ObservedAt.Equal(now) {
		t.Fatalf("unexpected edge: %+v", e)
	}
}

func TestOpenDefaultsSASLAndSplitCSVP60(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) == 0 {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	for _, mech := range []string{"", "PLAIN", " scram-sha-256 ", "SCRAM-SHA-512"} {
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"brokers":        "b1:9092, b2:9092",
			"topics":         "t1, , t2",
			"sasl_mechanism": mech,
		}})
		if err != nil {
			t.Fatalf("Open(sasl_mechanism=%q) failed: %v", mech, err)
		}
		if s.cfg.group != "olivares-debezium-observer" {
			t.Errorf("default group = %q, want olivares-debezium-observer", s.cfg.group)
		}
		if clusterRef(s.cfg) != "b1:9092" {
			t.Errorf("clusterRef = %q, want b1:9092", clusterRef(s.cfg))
		}
	}
	if got := clusterRef(config{}); got != "" {
		t.Errorf("empty clusterRef = %q, want empty", got)
	}
	if got := splitCSV("   "); got != nil {
		t.Errorf("splitCSV empty = %v, want nil", got)
	}
	if got := splitCSV("  ,  "); len(got) != 0 {
		t.Errorf("splitCSV commas-only = %v, want empty", got)
	}
	got := splitCSV(" a , , b ")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("splitCSV = %v, want [a b]", got)
	}
}

func TestGatherErrorsAndSinkFailureP60(t *testing.T) {
	factoryErr := errors.New("dial failed")
	s := New()
	s.newConsumer = func(config) (kafkawire.Consumer, error) { return nil, factoryErr }
	if err := s.Gather(context.Background(), &sinkP60{}); !errors.Is(err, factoryErr) {
		t.Fatalf("factory error = %v, want %v", err, factoryErr)
	}

	pollErr := errors.New("poll failed")
	s.newConsumer = func(config) (kafkawire.Consumer, error) { return &consumerP60{err: pollErr}, nil }
	if err := s.Gather(context.Background(), &sinkP60{}); !errors.Is(err, pollErr) {
		t.Fatalf("poll error = %v, want %v", err, pollErr)
	}

	sinkErr := errors.New("sink failed")
	rec := kafkawire.Record{Value: []byte(`{"op":"c","source":{"connector":"mysql","name":"db1","db":"s","table":"t"}}`)}
	s.newConsumer = func(config) (kafkawire.Consumer, error) { return &consumerP60{recs: []kafkawire.Record{rec}}, nil }
	if err := s.Gather(context.Background(), &sinkP60{err: sinkErr}); !errors.Is(err, sinkErr) {
		t.Fatalf("sink error = %v, want %v", err, sinkErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.newConsumer = func(config) (kafkawire.Consumer, error) { return &consumerP60{}, nil }
	if err := s.Gather(ctx, &sinkP60{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled gather = %v, want context.Canceled", err)
	}
}
