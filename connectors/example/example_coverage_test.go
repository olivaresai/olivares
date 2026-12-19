// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package example

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type recordingSink struct {
	edges []model.EdgeObservation
	errAt int // 1-based emit index to fail on; 0 disables failure
	err   error
}

func (s *recordingSink) Emit(_ context.Context, obs model.Observation) error {
	if s.errAt > 0 && len(s.edges)+1 == s.errAt {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestDescriptorMetadata(t *testing.T) {
	src := New()
	d := src.Descriptor()
	if d.Name != Name {
		t.Fatalf("Name = %q, want %q", d.Name, Name)
	}
	if d.Type != sdk.TypeSource {
		t.Errorf("Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if d.APIVersion != sdk.APIVersion {
		t.Errorf("APIVersion = %q, want %q", d.APIVersion, sdk.APIVersion)
	}
	if len(d.ConfigFields) != 2 {
		t.Fatalf("len(ConfigFields) = %d, want 2", len(d.ConfigFields))
	}

	wantFields := []struct {
		key  string
		typ  sdk.ConfigFieldType
		dflt string
	}{
		{key: "count", typ: sdk.FieldInt, dflt: "1"},
		{key: "resource", typ: sdk.FieldString, dflt: "demo.customers"},
	}
	for i, wf := range wantFields {
		got := d.ConfigFields[i]
		if got.Key != wf.key || got.Type != wf.typ || got.Default != wf.dflt {
			t.Errorf("ConfigFields[%d] = %+v, want key=%q type=%q default=%q", i, got, wf.key, wf.typ, wf.dflt)
		}
	}
}

func TestOpenAndGatherTable(t *testing.T) {
	tests := []struct {
		name         string
		settings     map[string]string
		wantCount    int
		wantResource string
	}{
		{
			name:         "defaults when config empty",
			settings:     nil,
			wantCount:    1,
			wantResource: "demo.customers",
		},
		{
			name:         "custom count and resource",
			settings:     map[string]string{"count": "3", "resource": "billing.invoices"},
			wantCount:    3,
			wantResource: "billing.invoices",
		},
		{
			name:         "zero count emits nothing",
			settings:     map[string]string{"count": "0", "resource": "demo.orders"},
			wantCount:    0,
			wantResource: "demo.orders",
		},
		{
			name:         "invalid count falls back to default",
			settings:     map[string]string{"count": "not-an-int", "resource": "demo.accounts"},
			wantCount:    1,
			wantResource: "demo.accounts",
		},
		{
			name:         "empty resource preserves default",
			settings:     map[string]string{"count": "2", "resource": ""},
			wantCount:    2,
			wantResource: "demo.customers",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := New()
			if err := src.Open(context.Background(), sdk.Config{Settings: tt.settings}); err != nil {
				t.Fatalf("Open: %v", err)
			}
			sk := &recordingSink{}
			if err := src.Gather(context.Background(), sk); err != nil {
				t.Fatalf("Gather: %v", err)
			}
			if len(sk.edges) != tt.wantCount {
				t.Fatalf("emitted %d edges, want %d", len(sk.edges), tt.wantCount)
			}
			for i, e := range sk.edges {
				if e.ResourceRef != tt.wantResource {
					t.Errorf("edge[%d].ResourceRef = %q, want %q", i, e.ResourceRef, tt.wantResource)
				}
				if e.OriginKind != "agent" || e.OriginRef != "claude-code" {
					t.Errorf("edge[%d] origin = %s:%s, want agent:claude-code", i, e.OriginKind, e.OriginRef)
				}
				if e.ResourceKind != "demo.table" || e.ToolRef != "demo.query" {
					t.Errorf("edge[%d] resourceKind=%q toolRef=%q", i, e.ResourceKind, e.ToolRef)
				}
				if e.Mode != model.ModeRead || e.Source != model.SignalOTEL || e.Confidence != model.ConfidenceApproximate {
					t.Errorf("edge[%d] mode=%v source=%v confidence=%v", i, e.Mode, e.Source, e.Confidence)
				}
				if e.ObservedAt.IsZero() {
					t.Errorf("edge[%d].ObservedAt is zero", i)
				}
			}
			if err := src.Close(context.Background()); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
	}
}

func TestGatherCancellationAndSinkErrors(t *testing.T) {
	t.Run("canceled context stops before emit", func(t *testing.T) {
		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"count": "5"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		sk := &recordingSink{}
		err := src.Gather(ctx, sk)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Gather err = %v, want context.Canceled", err)
		}
		if len(sk.edges) != 0 {
			t.Errorf("emitted %d edges after cancellation, want 0", len(sk.edges))
		}
	})

	t.Run("sink error aborts gather immediately", func(t *testing.T) {
		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"count": "4"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		wantErr := errors.New("sink unavailable")
		sk := &recordingSink{errAt: 2, err: wantErr}
		err := src.Gather(context.Background(), sk)
		if !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
		if len(sk.edges) != 1 {
			t.Errorf("emitted %d edges before error, want 1", len(sk.edges))
		}
	})
}
