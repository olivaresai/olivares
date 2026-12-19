// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package brokerobs

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestSignalConstantsNonEmptyAndDistinct(t *testing.T) {
	signals := []model.SignalSource{
		SignalKafka,
		SignalAMQP,
		SignalNATS,
		SignalMQTT,
		SignalSQS,
		SignalSNS,
		SignalEventBridge,
		SignalPubSub,
		SignalDebezium,
	}
	seen := make(map[model.SignalSource]bool, len(signals))
	for _, sig := range signals {
		if sig == "" {
			t.Fatal("found empty SignalSource constant")
		}
		if seen[sig] {
			t.Errorf("duplicate SignalSource constant: %q", sig)
		}
		seen[sig] = true
	}
}

func TestEdgeRedactsResourceAndToolRefs(t *testing.T) {
	at := time.Date(2026, 8, 10, 9, 30, 0, 0, time.UTC)

	tests := []struct {
		name     string
		obs      Observation
		source   model.SignalSource
		wantMode model.AccessMode
		wantConf model.Confidence
	}{
		{
			name: "write mode with explicit confidence",
			obs: Observation{
				OriginKind:   "identity",
				OriginRef:    "producer-1",
				ResourceKind: "nats.subject",
				ResourceRef:  "orders.sk-" + "ant-" + "abcdefghijklmnopqrstuvwxyz0123",
				Mode:         model.ModeWrite,
				Confidence:   model.ConfidenceAttributed,
				ToolRef:      "token=sk-" + "ant-" + "abcdefghijklmnopqrstuvwxyz0123",
				ObservedAt:   at,
			},
			source:   SignalNATS,
			wantMode: model.ModeWrite,
			wantConf: model.ConfidenceAttributed,
		},
		{
			name: "empty mode and confidence default safely",
			obs: Observation{
				OriginKind:   "device",
				OriginRef:    "sensor-7",
				ResourceKind: "mqtt.topic",
				ResourceRef:  "plant/line1/temp",
				ObservedAt:   at,
			},
			source:   SignalMQTT,
			wantMode: model.ModeUnknown,
			wantConf: model.ConfidenceApproximate,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.obs.Edge(tc.source)
			if got.Source != tc.source {
				t.Errorf("Source = %q, want %q", got.Source, tc.source)
			}
			if got.Mode != tc.wantMode {
				t.Errorf("Mode = %q, want %q", got.Mode, tc.wantMode)
			}
			if got.Confidence != tc.wantConf {
				t.Errorf("Confidence = %q, want %q", got.Confidence, tc.wantConf)
			}
			if strings.Contains(got.ResourceRef, "sk-ant-") || strings.Contains(got.ToolRef, "sk-ant-") {
				t.Fatalf("secret leaked into edge refs: resource=%q tool=%q", got.ResourceRef, got.ToolRef)
			}
		})
	}
}

func TestInstrumentationAttrsOptionalFieldsAndRedaction(t *testing.T) {
	tests := []struct {
		name        string
		inst        Instrumentation
		op          string
		destination string
		group       string
		batch       int
		wantKeys    map[string]string
		absentKeys  []string
	}{
		{
			name:       "enabled with all empty optional fields returns empty map",
			inst:       Instrumentation{Enabled: true, System: ""},
			op:         "",
			batch:      0,
			wantKeys:   map[string]string{},
			absentKeys: []string{AttrSystem, AttrOperationType, AttrDestinationName, AttrConsumerGroupName, AttrBatchMessageCount},
		},
		{
			name:        "negative batch omits batch count",
			inst:        Instrumentation{Enabled: true, System: "nats"},
			op:          OpSend,
			destination: "events.orders",
			group:       "",
			batch:       -2,
			wantKeys: map[string]string{
				AttrSystem:          "nats",
				AttrOperationType:   OpSend,
				AttrDestinationName: "events.orders",
			},
			absentKeys: []string{AttrConsumerGroupName, AttrBatchMessageCount},
		},
		{
			name:        "process op with positive batch",
			inst:        Instrumentation{Enabled: true, System: "rabbitmq"},
			op:          OpProcess,
			destination: "jobs.queue",
			group:       "workers",
			batch:       42,
			wantKeys: map[string]string{
				AttrSystem:            "rabbitmq",
				AttrOperationType:     OpProcess,
				AttrDestinationName:   "jobs.queue",
				AttrConsumerGroupName: "workers",
				AttrBatchMessageCount: "42",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.inst.Attrs(tc.op, tc.destination, tc.group, tc.batch)
			if got == nil {
				t.Fatal("enabled Instrumentation.Attrs() returned nil")
			}
			for k, wantV := range tc.wantKeys {
				if got[k] != wantV {
					t.Errorf("Attrs[%q] = %q, want %q", k, got[k], wantV)
				}
			}
			for _, k := range tc.absentKeys {
				if _, exists := got[k]; exists {
					t.Errorf("Attrs[%q] unexpectedly present: %q", k, got[k])
				}
			}
		})
	}

	// Destination and group are scrubbed through redact.Clean.
	inst := Instrumentation{Enabled: true, System: "kafka"}
	scrubbed := inst.Attrs(OpReceive, "topic-sk-"+"ant-"+"abcdefghijklmnopqrstuvwxyz0123", "grp-sk-"+"ant-"+"abcdefghijklmnopqrstuvwxyz0123", 1)
	if strings.Contains(scrubbed[AttrDestinationName], "sk-ant-") {
		t.Fatalf("secret leaked into destination attr: %q", scrubbed[AttrDestinationName])
	}
	if strings.Contains(scrubbed[AttrConsumerGroupName], "sk-ant-") {
		t.Fatalf("secret leaked into consumer group attr: %q", scrubbed[AttrConsumerGroupName])
	}
}

func TestItoaFormatting(t *testing.T) {
	tests := []struct {
		in   int
		want string
	}{
		{in: 0, want: "0"},
		{in: 1, want: "1"},
		{in: 10, want: "10"},
		{in: 123456, want: "123456"},
		{in: -1, want: "-1"},
		{in: -9876, want: "-9876"},
	}

	for _, tc := range tests {
		if got := itoa(tc.in); got != tc.want {
			t.Errorf("itoa(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestInstrumentationFromConfigPreservesSystem(t *testing.T) {
	got := InstrumentationFromConfig(fakeCfg{"otel_messaging": true}, "aws_sqs")
	if !got.Enabled || got.System != "aws_sqs" {
		t.Fatalf("InstrumentationFromConfig() = %+v, want Enabled=true System=aws_sqs", got)
	}
}
