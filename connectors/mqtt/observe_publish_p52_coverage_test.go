// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mqtt

import (
	"crypto/tls"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestSparkplugEdgesP52(t *testing.T) {
	obs := &observer{brokerRef: "broker.local:1883"}
	at := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	stateEdges := obs.sparkplugEdges(sparkTopic{
		group:    "plant-a",
		verb:     "STATE",
		edgeNode: "scada-1",
		isState:  true,
	}, at)
	if len(stateEdges) != 2 {
		t.Fatalf("STATE edges len = %d, want 2", len(stateEdges))
	}
	if stateEdges[0].OriginKind != kindGroup || stateEdges[0].ResourceKind != kindEdgeNode || stateEdges[0].ToolRef != "STATE" {
		t.Fatalf("unexpected STATE edge[0]: %+v", stateEdges[0])
	}
	if stateEdges[1].OriginKind != kindEdgeNode || stateEdges[1].ResourceKind != kindBroker || stateEdges[1].ResourceRef != "broker.local:1883" {
		t.Fatalf("unexpected STATE edge[1]: %+v", stateEdges[1])
	}

	nodeEdges := obs.sparkplugEdges(sparkTopic{
		group:    "plant-a",
		verb:     "NBIRTH",
		edgeNode: "edge-1",
	}, at)
	if len(nodeEdges) != 2 {
		t.Fatalf("NBIRTH edges len = %d, want 2", len(nodeEdges))
	}
	if nodeEdges[1].OriginKind != kindEdgeNode || nodeEdges[1].OriginRef != "edge-1" || nodeEdges[1].ResourceKind != kindBroker {
		t.Fatalf("unexpected NBIRTH edge[1]: %+v", nodeEdges[1])
	}

	devEdges := obs.sparkplugEdges(sparkTopic{
		group:    "plant-a",
		verb:     "DDATA",
		edgeNode: "edge-1",
		device:   "plc-4",
	}, at)
	if len(devEdges) != 3 {
		t.Fatalf("DDATA edges len = %d, want 3", len(devEdges))
	}
	if devEdges[1].OriginKind != kindEdgeNode || devEdges[1].ResourceKind != kindDevice || devEdges[1].ResourceRef != "plc-4" {
		t.Fatalf("unexpected DDATA edge[1]: %+v", devEdges[1])
	}
	if devEdges[2].OriginKind != kindDevice || devEdges[2].OriginRef != "plc-4" || devEdges[2].ResourceKind != kindBroker {
		t.Fatalf("unexpected DDATA edge[2]: %+v", devEdges[2])
	}
}

func TestGenericEdgesAndCloudEventP52(t *testing.T) {
	obs := &observer{brokerRef: "broker.local:1883"}
	at := time.Date(2026, 6, 15, 10, 5, 0, 0, time.UTC)

	plain := Publish{Topic: "factory/line1/temp"}
	if _, ok := recognizeCloudEvent(plain); ok {
		t.Fatalf("recognizeCloudEvent(plain) = true, want false")
	}
	edges := obs.genericEdges(plain, at)
	if len(edges) != 1 {
		t.Fatalf("plain genericEdges len = %d, want 1", len(edges))
	}
	if edges[0].OriginKind != kindBroker || edges[0].ResourceKind != kindTopic || edges[0].ResourceRef != "factory/line1/temp" {
		t.Fatalf("unexpected plain edge: %+v", edges[0])
	}

	missingSource := Publish{
		Topic:     "factory/events",
		UserProps: map[string]string{"id": "evt-1", "type": "com.example.sensor"},
	}
	if _, ok := recognizeCloudEvent(missingSource); ok {
		t.Fatalf("recognizeCloudEvent(missingSource) = true, want false")
	}

	missingID := Publish{
		Topic:     "factory/events",
		UserProps: map[string]string{"source": "urn:sensor:1", "type": "com.example.sensor"},
	}
	if _, ok := recognizeCloudEvent(missingID); ok {
		t.Fatalf("recognizeCloudEvent(missingID) = true, want false")
	}

	validCE := Publish{
		Topic: "factory/events",
		UserProps: map[string]string{
			"specversion": "1.0",
			"id":          "evt-42",
			"source":      "urn:sensor:42",
			"type":        "com.example.reading",
		},
		ContentType: "application/json",
	}
	ev, ok := recognizeCloudEvent(validCE)
	if !ok {
		t.Fatalf("recognizeCloudEvent(validCE) = false, want true")
	}
	if ev.Source != "urn:sensor:42" || ev.Type != "com.example.reading" {
		t.Fatalf("unexpected CloudEvent: %+v", ev)
	}
	ceEdges := obs.genericEdges(validCE, at)
	if len(ceEdges) != 2 {
		t.Fatalf("CE genericEdges len = %d, want 2", len(ceEdges))
	}
	if ceEdges[1].OriginKind != "identity" || ceEdges[1].OriginRef != "urn:sensor:42" || ceEdges[1].Mode != model.ModeWrite || ceEdges[1].Confidence != model.ConfidenceApproximate {
		t.Fatalf("unexpected CE producer edge: %+v", ceEdges[1])
	}
}

func TestReaderConfigAndPacketLimitP52(t *testing.T) {
	validCfg := sdk.Config{Settings: map[string]string{"broker": "tcp://broker.local:1883"}}

	badTopics := []string{"", "sensors/+/temp", "sensors/#", "bad\x00topic", string([]byte{0xff, 0xfe})}
	for _, topic := range badTopics {
		if _, err := readerConfig(validCfg, topic, "probe"); err == nil {
			t.Fatalf("readerConfig(topic=%q) succeeded, want error", topic)
		}
	}

	badBrokers := []string{
		"tcp://user:pass@broker.local:1883",
		"tcp://broker.local:1883?foo=bar",
		"tcp://broker.local:1883#frag",
	}
	for _, broker := range badBrokers {
		cfg := sdk.Config{Settings: map[string]string{"broker": broker}}
		if _, err := readerConfig(cfg, "sensors/temp", "probe"); err == nil {
			t.Fatalf("readerConfig(broker=%q) succeeded, want error", broker)
		}
	}

	if _, err := readerConfig(sdk.Config{Settings: map[string]string{}}, "sensors/temp", "probe"); err == nil {
		t.Fatalf("readerConfig(missing broker) succeeded, want error")
	}

	longCred := strings.Repeat("a", 65536)
	if _, err := readerConfig(sdk.Config{Settings: map[string]string{
		"broker":   "tcp://broker.local:1883",
		"username": longCred,
	}}, "sensors/temp", "probe"); err == nil {
		t.Fatalf("readerConfig(oversized username) succeeded, want error")
	}

	got, err := readerConfig(validCfg, "sensors/temp", "probe")
	if err != nil {
		t.Fatalf("readerConfig(valid) error: %v", err)
	}
	if len(got.topics) != 1 || got.topics[0] != "sensors/temp" {
		t.Fatalf("got.topics = %v, want [sensors/temp]", got.topics)
	}

	r := &PublishReader{topic: "sensors/temp", maxPayload: 1024}
	wantLimit := 1024 + len("sensors/temp") + packetOverhead
	if lim := r.packetLimit(); lim != wantLimit {
		t.Fatalf("packetLimit() = %d, want %d", lim, wantLimit)
	}
}

func TestBuildTLSConfigP52(t *testing.T) {
	cfg, err := buildTLSConfig(sdk.Config{Settings: map[string]string{}}, false)
	if err != nil {
		t.Fatalf("buildTLSConfig(disabled) error: %v", err)
	}
	if cfg != nil {
		t.Fatalf("buildTLSConfig(disabled) = %+v, want nil", cfg)
	}

	cfg, err = buildTLSConfig(sdk.Config{Settings: map[string]string{
		"tls_insecure_skip_verify": "true",
	}}, true)
	if err != nil {
		t.Fatalf("buildTLSConfig(enabled) error: %v", err)
	}
	if cfg == nil || cfg.MinVersion != tls.VersionTLS12 || !cfg.InsecureSkipVerify {
		t.Fatalf("unexpected enabled TLS config: %+v", cfg)
	}

	missingCA := filepath.Join(t.TempDir(), "missing-ca.pem")
	if _, err := buildTLSConfig(sdk.Config{Settings: map[string]string{
		"tls_ca_file": missingCA,
	}}, true); err == nil {
		t.Fatalf("buildTLSConfig(missing CA) succeeded, want error")
	}
}
