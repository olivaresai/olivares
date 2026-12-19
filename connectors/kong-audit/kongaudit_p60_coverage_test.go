// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kongaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkP60 struct {
	obs []model.Observation
	err error
}

func (s *sinkP60) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func floatPtrP60(v float64) *float64 { return &v }

func TestRecordsFromBytesShapesAndFilteringP60(t *testing.T) {
	if recs := recordsFromBytes([]byte("  \n\t ")); len(recs) != 0 {
		t.Fatalf("blank input = %+v, want empty", recs)
	}

	arrJSON := `[
		{"method":"GET","path":"/services","request_timestamp":1700000000,"client_ip":"10.0.0.1"},
		{"unrelated":"skip"},
		{"dao_name":"routes","operation":"create","entity_key":"r1"}
	]`
	recs := recordsFromBytes([]byte(arrJSON))
	if len(recs) != 2 || recs[0].kind() != streamRequests || recs[1].kind() != streamObjects {
		t.Fatalf("array parse = %+v, want 1 request + 1 object", recs)
	}

	singleObj := `{"method":"POST","path":"/plugins","request_timestamp":1700000001,"rbac_user_name":"alice"}`
	one := recordsFromBytes([]byte(singleObj))
	if len(one) != 1 || one[0].kind() != streamRequests {
		t.Fatalf("single object = %+v, want 1 request", one)
	}

	ndjson := "\nnot-json\n{\"foo\":1}\n{\"dao_name\":\"services\",\"operation\":\"delete\",\"method\":\"DELETE\",\"path\":\"/services/1\"}\n"
	nd := recordsFromBytes([]byte(ndjson))
	if len(nd) != 1 || nd[0].kind() != streamObjects {
		t.Fatalf("ndjson precedence = %+v, want 1 streamObjects record", nd)
	}
}

func TestRecordRBACUserAndTimestampsP60(t *testing.T) {
	r := record{RBACUserID: " id-1 ", RBACUserName: "name-1", RBACUser: "alias-1"}
	if got := r.rbacUser(); got != "id-1" {
		t.Errorf("rbacUser ID precedence = %q, want id-1", got)
	}
	r.RBACUserID = "  "
	if got := r.rbacUser(); got != "name-1" {
		t.Errorf("rbacUser Name precedence = %q, want name-1", got)
	}
	r.RBACUserName = ""
	if got := r.rbacUser(); got != "alias-1" {
		t.Errorf("rbacUser alias fallback = %q, want alias-1", got)
	}
	r.RBACUser = ""
	if got := r.rbacUser(); got != "" {
		t.Errorf("rbacUser empty = %q, want empty", got)
	}

	if _, ok := (record{}).requestTime(); ok {
		t.Fatal("missing request_timestamp must return ok=false")
	}
	rt, ok := (record{RequestTimestamp: floatPtrP60(1700000000.5)}).requestTime()
	if !ok || rt.Unix() != 1700000000 || rt.Nanosecond() != 500_000_000 {
		t.Fatalf("requestTime fractional = (%v, %v)", rt, ok)
	}

	ot1, ok := (record{Expire: floatPtrP60(2000), TTL: floatPtrP60(300)}).objectTime()
	if !ok || ot1.Unix() != 1700 {
		t.Fatalf("objectTime expire-ttl = (%v, %v), want 1700", ot1, ok)
	}
	ot2, ok := (record{RequestTimestamp: floatPtrP60(1800)}).objectTime()
	if !ok || ot2.Unix() != 1800 {
		t.Fatalf("objectTime request_timestamp fallback = (%v, %v), want 1800", ot2, ok)
	}
	if _, ok := (record{}).objectTime(); ok {
		t.Fatal("objectTime absent must return ok=false")
	}
}

func TestRequestEdgeAndChangeFindingEdgeCasesP60(t *testing.T) {
	fixed := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	// Missing timestamp -> skipped.
	if _, ok := s.requestEdge(record{Method: "GET", Path: "/a", ClientIP: "1.2.3.4"}); ok {
		t.Fatal("requestEdge without timestamp must be skipped")
	}
	// Missing origin -> skipped.
	if _, ok := s.requestEdge(record{Method: "GET", Path: "/a", RequestTimestamp: floatPtrP60(1700000000)}); ok {
		t.Fatal("requestEdge without origin must be skipped")
	}
	// Blank path -> skipped.
	if _, ok := s.requestEdge(record{Method: "GET", Path: "  ", ClientIP: "1.2.3.4", RequestTimestamp: floatPtrP60(1700000000)}); ok {
		t.Fatal("requestEdge with blank path must be skipped")
	}

	// Lowercase method normalized to uppercase; PATCH -> readwrite.
	edge, ok := s.requestEdge(record{
		Method:           " patch ",
		Path:             " /routes/1 ",
		ClientIP:         "10.1.2.3",
		RequestTimestamp: floatPtrP60(1700000000),
	})
	if !ok || edge.ToolRef != "PATCH" || edge.Mode != model.ModeReadWrite || edge.ResourceRef != "/routes/1" || edge.Confidence != model.ConfidenceApproximate {
		t.Fatalf("unexpected requestEdge: (%+v, %v)", edge, ok)
	}

	// changeFinding: empty EntityKey falls back to dao; missing user -> "unknown"; missing time -> clock.
	f, ok := s.changeFinding(record{DAOName: "upstreams", Operation: "UPDATE", RequestID: "req-9"})
	if !ok {
		t.Fatal("changeFinding should succeed")
	}
	if f.SubjectRef != "upstreams:upstreams" || f.Title != "kong update upstreams by unknown" || !f.OccurredAt.Equal(fixed) {
		t.Fatalf("unexpected changeFinding: %+v", f)
	}
	if _, ok := s.changeFinding(record{Operation: "create"}); ok {
		t.Fatal("changeFinding with empty dao and key must return ok=false")
	}
}

func TestGatherDirectoryFilteringAndSortingP60(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "02.log"), []byte(`{"method":"DELETE","path":"/b","client_ip":"10.0.0.2","request_timestamp":1700000002}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01.json"), []byte(`{"method":"GET","path":"/a","client_ip":"10.0.0.1","request_timestamp":1700000001}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte(`{"method":"GET","path":"/skip","client_ip":"10.0.0.3","request_timestamp":1700000003}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &sinkP60{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("got %d observations, want 2: %+v", len(sink.obs), sink.obs)
	}
	first := sink.obs[0].(model.EdgeObservation)
	second := sink.obs[1].(model.EdgeObservation)
	if first.ResourceRef != "/a" || second.ResourceRef != "/b" {
		t.Fatalf("order wrong: got %q then %q", first.ResourceRef, second.ResourceRef)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestGatherCancellationAndErrorsP60(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "audit.jsonl")
	if err := os.WriteFile(f, []byte(`{"method":"GET","path":"/x","client_ip":"10.0.0.1","request_timestamp":1700000001}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": f}}); err != nil {
		t.Fatal(err)
	}

	wantErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &sinkP60{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP60{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.jsonl")}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &sinkP60{}); err == nil {
		t.Fatal("missing file must error")
	}
}
