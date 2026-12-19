// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package meshobs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/meshobs"
	"github.com/olivaresai/olivares/connectors/internal/tracecontext"
	"github.com/olivaresai/olivares/sdk/model"
)

type covErrSink struct {
	err   error
	calls int
}

func (s *covErrSink) Emit(_ context.Context, _ model.Observation) error {
	s.calls++
	return s.err
}

func TestMethodToModeWhitespaceAndCaseCoverage(t *testing.T) {
	cases := []struct {
		method string
		want   model.AccessMode
	}{
		{"   ", model.ModeReadWrite},
		{"  get  ", model.ModeRead},
		{"\tOptions\n", model.ModeRead},
		{"  trace ", model.ModeRead},
		{"  post ", model.ModeReadWrite},
		{"  put ", model.ModeReadWrite},
		{"  patch ", model.ModeReadWrite},
		{"  delete ", model.ModeWrite},
		{"  connect ", model.ModeReadWrite},
		{"  CUSTOM ", model.ModeUnknown},
	}
	for _, tc := range cases {
		if got := meshobs.MethodToMode(tc.method); got != tc.want {
			t.Errorf("MethodToMode(%q) = %q, want %q", tc.method, got, tc.want)
		}
	}
}

func TestEdgeNonHTTPPortAndIPv6Coverage(t *testing.T) {
	cases := []struct {
		name    string
		rec     meshobs.Record
		wantRef string
	}{
		{
			name:    "non-HTTP without port omits colon",
			rec:     meshobs.Record{FQDN: "  DB.Internal  ", Port: 0, Source: testSource, ObservedAt: ts()},
			wantRef: "tcp://db.internal",
		},
		{
			name:    "non-HTTP IPv6 brackets host with port",
			rec:     meshobs.Record{FQDN: "2001:db8::1", Port: 443, Source: testSource, ObservedAt: ts()},
			wantRef: "tcp://[2001:db8::1]:443",
		},
		{
			name:    "non-HTTP negative port treated as no port",
			rec:     meshobs.Record{FQDN: "cache.internal", Port: -1, Source: testSource, ObservedAt: ts()},
			wantRef: "tcp://cache.internal",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := tc.rec.Edge()
			if e.ResourceKind != meshobs.ResourceKindNetEndpoint {
				t.Fatalf("ResourceKind = %q, want %q", e.ResourceKind, meshobs.ResourceKindNetEndpoint)
			}
			if e.ResourceRef != tc.wantRef {
				t.Errorf("ResourceRef = %q, want %q", e.ResourceRef, tc.wantRef)
			}
		})
	}
}

func TestDenyFindingEdgeCasesCoverage(t *testing.T) {
	t.Run("invalid severity falls back to medium and OWASPASI is preserved", func(t *testing.T) {
		r := meshobs.Record{
			OriginRef:    "   svc-a  ",
			FQDN:         "  BLOCKED.Example ",
			Verdict:      meshobs.VerdictDenied,
			DenySeverity: model.Severity("not-a-valid-severity"),
			DenyReason:   "   ",
			OWASPASI:     []string{"ASI01"},
			ObservedAt:   ts(),
		}
		f := r.DenyFinding()
		if f.Severity != model.SeverityMedium {
			t.Errorf("Severity = %q, want %q", f.Severity, model.SeverityMedium)
		}
		if f.SubjectRef != "blocked.example" {
			t.Errorf("SubjectRef = %q, want blocked.example", f.SubjectRef)
		}
		if f.Title != "egress denied: svc-a -> blocked.example" {
			t.Errorf("Title = %q", f.Title)
		}
		if len(f.OWASPASI) != 1 || f.OWASPASI[0] != "ASI01" {
			t.Errorf("OWASPASI = %v, want [ASI01]", f.OWASPASI)
		}
	})

	t.Run("empty vs whitespace DenyReason produce identical hash", func(t *testing.T) {
		r1 := meshobs.Record{OriginRef: "svc", FQDN: "dst.example", Verdict: meshobs.VerdictDenied, ObservedAt: ts()}
		r2 := meshobs.Record{OriginRef: "svc", FQDN: "dst.example", Verdict: meshobs.VerdictDenied, DenyReason: "   \t ", ObservedAt: ts()}
		if r1.DenyFinding().DetailHash != r2.DenyFinding().DetailHash {
			t.Error("whitespace-only DenyReason should hash identically to empty DenyReason")
		}
	})
}

func TestObservationsTraceAndVerdictCoverage(t *testing.T) {
	t.Run("whitespace-only FQDN yields nil", func(t *testing.T) {
		r := meshobs.Record{FQDN: "   \t ", Method: "GET", ObservedAt: ts()}
		if obs := r.Observations(); obs != nil {
			t.Fatalf("Observations() = %v, want nil", obs)
		}
	})

	t.Run("malformed traceparent does not invoke correlator", func(t *testing.T) {
		rc := &recCorrelator{}
		r := meshobs.Record{
			OriginRef:  "svc",
			FQDN:       "dst.example",
			Method:     "GET",
			Verdict:    meshobs.VerdictAllowed,
			Trace:      tracecontext.TraceContext{TraceParent: "not-a-valid-traceparent"},
			Correlator: rc,
			ObservedAt: ts(),
		}
		obs := r.Observations()
		if len(obs) != 1 {
			t.Fatalf("len(obs) = %d, want 1", len(obs))
		}
		if rc.n != 0 {
			t.Errorf("correlator called %d times for malformed traceparent, want 0", rc.n)
		}
	})

	t.Run("valid traceparent with nil correlator uses NopCorrelator safely", func(t *testing.T) {
		r := meshobs.Record{
			OriginRef:  "svc",
			FQDN:       "dst.example",
			Method:     "GET",
			Trace:      tracecontext.TraceContext{TraceParent: sampleTP},
			Correlator: nil,
			ObservedAt: ts(),
		}
		obs := r.Observations()
		if len(obs) != 1 {
			t.Fatalf("len(obs) = %d, want 1", len(obs))
		}
	})
}

func TestEmitSinkErrorAndEmptyFJDNCoverage(t *testing.T) {
	wantErr := errors.New("sink failed")
	sink := &covErrSink{err: wantErr}

	// Empty FQDN emits nothing and does not call sink.
	empty := meshobs.Record{FQDN: "", Method: "GET"}
	if err := empty.Emit(context.Background(), sink); err != nil {
		t.Fatalf("Emit(empty FQDN) = %v, want nil", err)
	}
	if sink.calls != 0 {
		t.Fatalf("sink called %d times for empty FQDN, want 0", sink.calls)
	}

	// Non-empty FQDN propagates sink error.
	rec := meshobs.Record{FQDN: "api.example", Method: "POST", Source: testSource, ObservedAt: ts()}
	if err := rec.Emit(context.Background(), sink); !errors.Is(err, wantErr) {
		t.Fatalf("Emit() = %v, want %v", err, wantErr)
	}
	if sink.calls != 1 {
		t.Fatalf("sink.calls = %d, want 1", sink.calls)
	}
}
