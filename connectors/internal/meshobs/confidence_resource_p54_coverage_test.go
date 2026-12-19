// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package meshobs

import (
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestRecordConfidenceP54(t *testing.T) {
	if got := (Record{OriginVerified: true}).confidence(); got != model.ConfidenceAttributed {
		t.Fatalf("verified confidence = %q, want %q", got, model.ConfidenceAttributed)
	}
	if got := (Record{OriginVerified: false}).confidence(); got != model.ConfidenceApproximate {
		t.Fatalf("unverified confidence = %q, want %q", got, model.ConfidenceApproximate)
	}
}

func TestRecordResourceP54(t *testing.T) {
	cases := []struct {
		name     string
		rec      Record
		wantKind string
		wantRef  string
	}{
		{
			name:     "http request lowercases and trims fqdn",
			rec:      Record{FQDN: "  API.Example.COM  ", Method: "GET", Port: 443},
			wantKind: ResourceKindHTTPAPI,
			wantRef:  "api.example.com",
		},
		{
			name:     "l4 without port",
			rec:      Record{FQDN: "db.internal", Port: 0},
			wantKind: ResourceKindNetEndpoint,
			wantRef:  "tcp://db.internal",
		},
		{
			name:     "l4 with ipv4 or host port",
			rec:      Record{FQDN: "db.internal", Port: 5432},
			wantKind: ResourceKindNetEndpoint,
			wantRef:  "tcp://db.internal:5432",
		},
		{
			name:     "l4 with ipv6 brackets host",
			rec:      Record{FQDN: "2001:db8::1", Port: 8443},
			wantKind: ResourceKindNetEndpoint,
			wantRef:  "tcp://[2001:db8::1]:8443",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, ref := tc.rec.resource()
			if kind != tc.wantKind || ref != tc.wantRef {
				t.Fatalf("resource() = (%q, %q), want (%q, %q)", kind, ref, tc.wantKind, tc.wantRef)
			}
		})
	}
}

func TestMethodToModeAndOriginP54(t *testing.T) {
	modes := map[string]model.AccessMode{
		"":         model.ModeReadWrite,
		" get ":    model.ModeRead,
		"HEAD":     model.ModeRead,
		"OPTIONS":  model.ModeRead,
		"TRACE":    model.ModeRead,
		"POST":     model.ModeReadWrite,
		"PUT":      model.ModeReadWrite,
		"PATCH":    model.ModeReadWrite,
		"DELETE":   model.ModeWrite,
		"CONNECT":  model.ModeReadWrite,
		"PROPFIND": model.ModeUnknown,
	}
	for method, want := range modes {
		if got := MethodToMode(method); got != want {
			t.Fatalf("MethodToMode(%q) = %q, want %q", method, got, want)
		}
	}

	if got := (Record{OriginRef: "   "}).origin(); got != "unknown" {
		t.Fatalf("blank origin = %q, want unknown", got)
	}
	if got := (Record{OriginRef: " spiffe://mesh.local/sa/worker "}).origin(); got != "spiffe://mesh.local/sa/worker" {
		t.Fatalf("trimmed origin = %q", got)
	}
}

func TestDenyFindingAndObservationsP54(t *testing.T) {
	now := time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)

	if obs := (Record{FQDN: "   ", Verdict: VerdictAllowed}).Observations(); obs != nil {
		t.Fatalf("expected nil observations for blank FQDN, got %d", len(obs))
	}

	denied := Record{
		OriginRef:    "spiffe://mesh.local/sa/agent",
		FQDN:         "Blocked.Example.COM",
		Verdict:      VerdictDenied,
		DenyReason:   "fqdn not in allowlist",
		DenySeverity: model.Severity("not-valid"),
		OWASPLLM:     []string{"LLM06"},
		OWASPASI:     []string{"ASI02"},
		ATLAS:        []string{"AML.T0051"},
		ObservedAt:   now,
	}
	finding := denied.DenyFinding()
	if finding.Kind != DefaultDenyKind || finding.Severity != model.SeverityMedium {
		t.Fatalf("unexpected kind/severity: %q / %q", finding.Kind, finding.Severity)
	}
	if finding.SubjectKind != "net.egress" || finding.SubjectRef != "blocked.example.com" {
		t.Fatalf("unexpected subject: %q / %q", finding.SubjectKind, finding.SubjectRef)
	}
	if finding.DetailHash == "" || !finding.OccurredAt.Equal(now) {
		t.Fatalf("unexpected detail hash or timestamp: hash=%q at=%v", finding.DetailHash, finding.OccurredAt)
	}
	if !reflect.DeepEqual(finding.OWASPLLM, []string{"LLM06"}) ||
		!reflect.DeepEqual(finding.OWASPASI, []string{"ASI02"}) ||
		!reflect.DeepEqual(finding.ATLAS, []string{"AML.T0051"}) {
		t.Fatalf("taxonomy fields not preserved: %+v", finding)
	}

	obs := denied.Observations()
	if len(obs) != 1 {
		t.Fatalf("denied Observations() len = %d, want 1", len(obs))
	}
	if _, ok := obs[0].(model.FindingReport); !ok {
		t.Fatalf("expected FindingReport for denied record, got %T", obs[0])
	}

	allowed := denied
	allowed.Verdict = VerdictUnknown
	allowed.OriginVerified = true
	allowed.Method = "GET"
	obs = allowed.Observations()
	if len(obs) != 1 {
		t.Fatalf("allowed Observations() len = %d, want 1", len(obs))
	}
	edge, ok := obs[0].(model.EdgeObservation)
	if !ok {
		t.Fatalf("expected EdgeObservation for allowed record, got %T", obs[0])
	}
	if edge.Confidence != model.ConfidenceAttributed || edge.Mode != model.ModeRead {
		t.Fatalf("unexpected edge confidence/mode: %q / %q", edge.Confidence, edge.Mode)
	}
}
