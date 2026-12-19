// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package brokerobs

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type p34ConfigBool map[string]bool

func (m p34ConfigBool) GetBool(key string, def bool) bool {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

func TestInstrumentationFromConfigP34(t *testing.T) {
	t.Parallel()

	off := InstrumentationFromConfig(p34ConfigBool{}, "kafka")
	if off.Enabled || off.System != "kafka" {
		t.Fatalf("default gate = %+v, want Enabled=false System=kafka", off)
	}

	on := InstrumentationFromConfig(p34ConfigBool{gateKey: true}, "rabbitmq")
	if !on.Enabled || on.System != "rabbitmq" {
		t.Fatalf("enabled gate = %+v, want Enabled=true System=rabbitmq", on)
	}

	explicitOff := InstrumentationFromConfig(p34ConfigBool{gateKey: false}, "nats")
	if explicitOff.Enabled || explicitOff.System != "nats" {
		t.Fatalf("explicit off gate = %+v, want Enabled=false System=nats", explicitOff)
	}
}

func TestInstrumentationAttrsP34(t *testing.T) {
	t.Parallel()

	// Disabled returns nil unconditionally.
	if attrs := (Instrumentation{Enabled: false, System: "kafka"}).Attrs(OpReceive, "orders", "cg1", 5); attrs != nil {
		t.Fatalf("disabled Attrs() = %#v, want nil", attrs)
	}

	// Enabled with all fields populated.
	ins := Instrumentation{Enabled: true, System: "kafka"}
	attrs := ins.Attrs(OpProcess, "orders.events", "analytics-group", 12)
	if attrs[AttrSystem] != "kafka" ||
		attrs[AttrOperationType] != OpProcess ||
		attrs[AttrDestinationName] != "orders.events" ||
		attrs[AttrConsumerGroupName] != "analytics-group" ||
		attrs[AttrBatchMessageCount] != "12" {
		t.Errorf("unexpected attrs: %#v", attrs)
	}

	// Enabled with empty optional fields and non-positive batch omits those keys.
	minimal := (Instrumentation{Enabled: true}).Attrs("", "", "", 0)
	if len(minimal) != 0 {
		t.Errorf("minimal attrs = %#v, want empty map", minimal)
	}
	negBatch := (Instrumentation{Enabled: true, System: "mqtt"}).Attrs(OpSend, "sensors/temp", "", -3)
	if _, ok := negBatch[AttrBatchMessageCount]; ok {
		t.Errorf("negative batch should be omitted: %#v", negBatch)
	}
	if _, ok := negBatch[AttrConsumerGroupName]; ok {
		t.Errorf("empty group should be omitted: %#v", negBatch)
	}

	// Redaction applied to destination and consumer group.
	secretToken := "sk-ant-" + strings.Repeat("a", 32)
	scrubbed := ins.Attrs(OpReceive, "topic-"+secretToken, "group-"+secretToken, 1)
	if strings.Contains(scrubbed[AttrDestinationName], "sk-ant-") {
		t.Errorf("secret leaked into destination attr: %q", scrubbed[AttrDestinationName])
	}
	if strings.Contains(scrubbed[AttrConsumerGroupName], "sk-ant-") {
		t.Errorf("secret leaked into group attr: %q", scrubbed[AttrConsumerGroupName])
	}
}

func TestItoaHelperP34(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   int
		want string
	}{
		{in: 0, want: "0"},
		{in: 1, want: "1"},
		{in: 42, want: "42"},
		{in: 100000, want: "100000"},
		{in: -7, want: "-7"},
		{in: -12345, want: "-12345"},
	}
	for _, tc := range cases {
		if got := itoa(tc.in); got != tc.want {
			t.Errorf("itoa(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestObservationEdgeSignalSourcesP34(t *testing.T) {
	t.Parallel()

	sources := []model.SignalSource{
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
	at := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC)
	secretToken := "sk-ant-" + strings.Repeat("b", 32)

	for _, src := range sources {
		edge := Observation{
			OriginKind:   "service",
			OriginRef:    "svc-a",
			ResourceKind: "broker.dest",
			ResourceRef:  "dest-1",
			ToolRef:      "tool-" + secretToken,
			ObservedAt:   at,
		}.Edge(src)

		if edge.Source != src {
			t.Errorf("source = %q, want %q", edge.Source, src)
		}
		if edge.Mode != model.ModeUnknown {
			t.Errorf("default mode = %q, want %q", edge.Mode, model.ModeUnknown)
		}
		if edge.Confidence != model.ConfidenceApproximate {
			t.Errorf("default confidence = %q, want %q", edge.Confidence, model.ConfidenceApproximate)
		}
		if strings.Contains(edge.ToolRef, "sk-ant-") {
			t.Errorf("secret leaked into ToolRef: %q", edge.ToolRef)
		}
	}
}
