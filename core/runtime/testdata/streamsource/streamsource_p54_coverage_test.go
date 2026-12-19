// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type recordingSinkP54 struct {
	emitted []model.Observation
	onEmit  func()
	err     error
}

func (s *recordingSinkP54) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.emitted = append(s.emitted, obs)
	if s.onEmit != nil {
		s.onEmit()
	}
	return nil
}

func TestStreamSourceDescriptorP54(t *testing.T) {
	desc := (&streamSource{}).Descriptor()
	if desc.Name != "olivares.test-stream" {
		t.Fatalf("Descriptor().Name = %q, want olivares.test-stream", desc.Name)
	}
	if desc.Type != sdk.TypeSource {
		t.Fatalf("Descriptor().Type = %q, want %q", desc.Type, sdk.TypeSource)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
}

func TestStreamSourceOpenSettingsP54(t *testing.T) {
	cases := []struct {
		name      string
		settings  map[string]string
		wantFail  bool
		wantCrash bool
	}{
		{"empty", nil, false, false},
		{"fail enabled", map[string]string{"fail": "1"}, true, false},
		{"crash enabled", map[string]string{"crash": "1"}, false, true},
		{"both enabled", map[string]string{"fail": "1", "crash": "1"}, true, true},
		{"zero values disabled", map[string]string{"fail": "0", "crash": "0"}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var src streamSource
			if err := src.Open(context.Background(), sdk.Config{Settings: tc.settings}); err != nil {
				t.Fatalf("Open() = %v, want nil", err)
			}
			if src.fail != tc.wantFail || src.crash != tc.wantCrash {
				t.Fatalf("after Open: fail=%v crash=%v, want fail=%v crash=%v",
					src.fail, src.crash, tc.wantFail, tc.wantCrash)
			}
		})
	}
}

func TestStreamSourceGatherFailModeP54(t *testing.T) {
	var src streamSource
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"fail": "1"}}); err != nil {
		t.Fatal(err)
	}
	sink := &recordingSinkP54{}
	err := src.Gather(context.Background(), sink)
	if err == nil || !strings.Contains(err.Error(), "gather failed on request") {
		t.Fatalf("Gather(fail=1) = %v, want gather failed error", err)
	}
	if len(sink.emitted) != 0 {
		t.Fatalf("Gather(fail=1) emitted %d observations, want 0", len(sink.emitted))
	}
}

func TestStreamSourceGatherEmitsEdgeAndHonorsCancelP54(t *testing.T) {
	var src streamSource
	if err := src.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sink := &recordingSinkP54{onEmit: cancel}
	err := src.Gather(ctx, sink)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather() = %v, want %v", err, context.Canceled)
	}
	if len(sink.emitted) != 1 {
		t.Fatalf("emitted %d observations, want 1", len(sink.emitted))
	}
	edge, ok := sink.emitted[0].(model.EdgeObservation)
	if !ok {
		t.Fatalf("emitted observation type = %T, want model.EdgeObservation", sink.emitted[0])
	}
	wantResource := "pid-" + strconv.Itoa(os.Getpid())
	if edge.OriginKind != "agent" || edge.OriginRef != "stream-fixture" ||
		edge.ResourceKind != "test.process" || edge.ResourceRef != wantResource ||
		edge.Mode != model.ModeRead || edge.Source != model.SignalOTEL ||
		edge.Confidence != model.ConfidenceApproximate || edge.ObservedAt.IsZero() {
		t.Fatalf("unexpected EdgeObservation: %+v", edge)
	}
}

func TestStreamSourceGatherSinkErrorAndCloseP54(t *testing.T) {
	var src streamSource
	if err := src.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("sink closed")
	sink := &recordingSinkP54{err: wantErr}
	if err := src.Gather(context.Background(), sink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather(sink err) = %v, want %v", err, wantErr)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
}
