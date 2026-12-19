// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package brokerobs

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type p64ConfigBool map[string]bool

func (c p64ConfigBool) GetBool(key string, def bool) bool {
	if v, ok := c[key]; ok {
		return v
	}
	return def
}

func TestSignalSourceConstantsDistinctP64(t *testing.T) {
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
	for _, s := range signals {
		if s == "" {
			t.Fatal("SignalSource constant must not be empty")
		}
		if seen[s] {
			t.Fatalf("duplicate SignalSource constant: %q", s)
		}
		seen[s] = true
	}
}

func TestEdgeRedactsResourceAndToolRefsP64(t *testing.T) {
	at := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	secret := "sk-" + "ant-" + "abcdefghijklmnopqrstuvwxyz0123"
	obs := Observation{
		OriginKind:   "service",
		OriginRef:    "worker-1",
		ResourceKind: "nats.subject",
		ResourceRef:  "events." + secret,
		Mode:         model.ModeWrite,
		Confidence:   model.ConfidenceAttributed,
		ToolRef:      "client=" + secret,
		ObservedAt:   at,
	}
	edge := obs.Edge(SignalNATS)
	if edge.OriginKind != "service" || edge.ResourceKind != "nats.subject" {
		t.Fatalf("kinds not preserved: %+v", edge)
	}
	if edge.Mode != model.ModeWrite || edge.Source != SignalNATS {
		t.Fatalf("mode/source = %q/%q", edge.Mode, edge.Source)
	}
	if strings.Contains(edge.ResourceRef, "sk-ant-") {
		t.Fatalf("secret leaked into ResourceRef: %q", edge.ResourceRef)
	}
	if strings.Contains(edge.ToolRef, "sk-ant-") {
		t.Fatalf("secret leaked into ToolRef: %q", edge.ToolRef)
	}
}

func TestInstrumentationAttrsOmitsEmptyAndRedactsP64(t *testing.T) {
	i := Instrumentation{Enabled: true, System: ""}
	attrs := i.Attrs("", "", "", 0)
	if attrs == nil {
		t.Fatal("enabled Instrumentation.Attrs must return non-nil map")
	}
	if len(attrs) != 0 {
		t.Fatalf("expected empty map when all optional fields empty/zero, got %v", attrs)
	}

	i2 := Instrumentation{Enabled: true, System: "nats"}
	secret := "sk-" + "ant-" + "abcdefghijklmnopqrstuvwxyz0123"
	attrs2 := i2.Attrs(OpSend, "subj."+secret, "grp."+secret, -3)
	if attrs2[AttrSystem] != "nats" || attrs2[AttrOperationType] != OpSend {
		t.Fatalf("unexpected system/op attrs: %v", attrs2)
	}
	if _, ok := attrs2[AttrBatchMessageCount]; ok {
		t.Fatalf("negative batch count must be omitted, got %v", attrs2)
	}
	if strings.Contains(attrs2[AttrDestinationName], "sk-ant-") {
		t.Fatalf("secret leaked into destination attr: %q", attrs2[AttrDestinationName])
	}
	if strings.Contains(attrs2[AttrConsumerGroupName], "sk-ant-") {
		t.Fatalf("secret leaked into consumer group attr: %q", attrs2[AttrConsumerGroupName])
	}
}

func TestItoaFormattingP64(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{1, "1"},
		{42, "42"},
		{100000, "100000"},
		{-1, "-1"},
		{-9876, "-9876"},
	}
	for _, tc := range cases {
		if got := itoa(tc.in); got != tc.want {
			t.Errorf("itoa(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestInstrumentationFromConfigPreservesSystemP64(t *testing.T) {
	off := InstrumentationFromConfig(p64ConfigBool{"otel_messaging": false}, "rabbitmq")
	if off.Enabled || off.System != "rabbitmq" {
		t.Fatalf("off = %+v, want Enabled=false System=rabbitmq", off)
	}
	on := InstrumentationFromConfig(p64ConfigBool{"otel_messaging": true}, "aws_sqs")
	if !on.Enabled || on.System != "aws_sqs" {
		t.Fatalf("on = %+v, want Enabled=true System=aws_sqs", on)
	}
}
