// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudevents

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestEventValidateAndAttributeNamesP35(t *testing.T) {
	cases := []struct {
		name    string
		ev      Event
		wantErr bool
	}{
		{name: "valid minimal", ev: Event{ID: "1", Source: "/src", Type: "ai.olivares.test"}, wantErr: false},
		{name: "missing id", ev: Event{Source: "/src", Type: "t"}, wantErr: true},
		{name: "missing source", ev: Event{ID: "1", Type: "t"}, wantErr: true},
		{name: "missing type", ev: Event{ID: "1", Source: "/src"}, wantErr: true},
		{name: "reserved extension id", ev: Event{ID: "1", Source: "/src", Type: "t", Extensions: map[string]string{"id": "x"}}, wantErr: true},
		{name: "reserved extension data_base64", ev: Event{ID: "1", Source: "/src", Type: "t", Extensions: map[string]string{"data_base64": "x"}}, wantErr: true},
		{name: "uppercase extension", ev: Event{ID: "1", Source: "/src", Type: "t", Extensions: map[string]string{"Tenant": "x"}}, wantErr: true},
		{name: "hyphen extension", ev: Event{ID: "1", Source: "/src", Type: "t", Extensions: map[string]string{"tenant-id": "x"}}, wantErr: true},
		{name: "empty extension name", ev: Event{ID: "1", Source: "/src", Type: "t", Extensions: map[string]string{"": "x"}}, wantErr: true},
		{name: "valid alphanumeric extension", ev: Event{ID: "1", Source: "/src", Type: "t", Extensions: map[string]string{"tenantref1": "acme"}}, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.ev.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestStructuredAndHTTPBinaryRoundTripP35(t *testing.T) {
	ts := time.Date(2026, 6, 15, 14, 30, 0, 0, time.UTC)
	ev := Event{
		ID:              "evt-p35-1",
		Source:          "/olivares/core",
		Type:            "ai.olivares.finding.reported",
		Subject:         "agent/alpha",
		Time:            ts,
		DataContentType: "application/json",
		DataSchema:      "https://olivares.ai/schemas/finding/v1",
		Data:            json.RawMessage(`{"title":"drift"}`),
		Extensions:      map[string]string{"severity": "high", "tenantref": "acme"},
	}

	ct, body, err := ev.StructuredHTTP()
	if err != nil {
		t.Fatalf("StructuredHTTP: %v", err)
	}
	if ct != ContentTypeStructured {
		t.Fatalf("contentType = %q, want %q", ct, ContentTypeStructured)
	}
	sb, err := ev.StructuredBytes()
	if err != nil || !bytes.Equal(sb, body) {
		t.Fatalf("StructuredBytes mismatch: err=%v", err)
	}

	parsed, err := Parse(body)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.ID != ev.ID || parsed.Source != ev.Source || parsed.Type != ev.Type || parsed.Subject != ev.Subject || parsed.DataSchema != ev.DataSchema || !parsed.Time.Equal(ts) {
		t.Fatalf("parsed mismatch: %+v", parsed)
	}
	if parsed.Extensions["severity"] != "high" || parsed.Extensions["tenantref"] != "acme" {
		t.Fatalf("parsed extensions mismatch: %v", parsed.Extensions)
	}

	headers, hBody, err := ev.BinaryHTTP()
	if err != nil {
		t.Fatalf("BinaryHTTP: %v", err)
	}
	if headers["Content-Type"] != "application/json" || headers["ce-subject"] != "agent/alpha" || headers["ce-dataschema"] != ev.DataSchema || headers["ce-severity"] != "high" {
		t.Fatalf("unexpected BinaryHTTP headers: %v", headers)
	}
	if string(hBody) != `{"title":"drift"}` {
		t.Fatalf("unexpected BinaryHTTP body: %q", string(hBody))
	}

	// Invalid event fails StructuredHTTP and BinaryHTTP.
	invalid := Event{ID: "only-id"}
	if _, _, err := invalid.StructuredHTTP(); err == nil {
		t.Fatal("expected StructuredHTTP error for invalid event")
	}
	if _, _, err := invalid.BinaryHTTP(); err == nil {
		t.Fatal("expected BinaryHTTP error for invalid event")
	}
}

func TestBrokerBindingsAndFromBinaryP35(t *testing.T) {
	ts := time.Date(2026, 6, 15, 16, 0, 0, 0, time.UTC)
	ev := Event{
		ID:              "evt-broker-1",
		Source:          "/olivares/broker",
		Type:            "ai.olivares.policy.drift",
		Subject:         "policy/1",
		Time:            ts,
		DataContentType: "application/json",
		DataSchema:      "https://olivares.ai/schemas/drift",
		Data:            json.RawMessage(`{"ok":true}`),
		Extensions:      map[string]string{PartitionKeyExtension: "tenant-a", "region": "eu"},
	}

	t.Run("KafkaBinary maps partitionkey and content-type", func(t *testing.T) {
		hdrs, key, body, err := ev.KafkaBinary()
		if err != nil {
			t.Fatalf("KafkaBinary: %v", err)
		}
		if string(key) != "tenant-a" {
			t.Fatalf("Kafka key = %q, want tenant-a", string(key))
		}
		if string(hdrs["content-type"]) != "application/json" || string(hdrs["ce_id"]) != ev.ID || string(hdrs["ce_region"]) != "eu" {
			t.Fatalf("unexpected Kafka headers: %v", hdrs)
		}
		if string(body) != `{"ok":true}` {
			t.Fatalf("unexpected Kafka body: %q", string(body))
		}
	})

	t.Run("AMQPBinary and MQTTBinary round-trip through FromBinary", func(t *testing.T) {
		amqpProps, amqpCT, amqpBody, err := ev.AMQPBinary()
		if err != nil {
			t.Fatalf("AMQPBinary: %v", err)
		}
		// Include an unrelated property to verify prefix filtering.
		amqpProps["unrelated"] = "ignored"
		gotAMQP, err := FromBinary(AMQPPrefix, amqpProps, amqpCT, amqpBody)
		if err != nil {
			t.Fatalf("FromBinary AMQP: %v", err)
		}
		if gotAMQP.ID != ev.ID || gotAMQP.Subject != ev.Subject || gotAMQP.DataSchema != ev.DataSchema || !gotAMQP.Time.Equal(ts) {
			t.Fatalf("AMQP round-trip mismatch: %+v", gotAMQP)
		}
		if _, leaked := gotAMQP.Extensions["unrelated"]; leaked {
			t.Fatalf("unrelated property leaked into extensions: %v", gotAMQP.Extensions)
		}

		mqttProps, mqttCT, mqttBody, err := ev.MQTTBinary()
		if err != nil {
			t.Fatalf("MQTTBinary: %v", err)
		}
		gotMQTT, err := FromBinary(MQTTPrefix, mqttProps, mqttCT, mqttBody)
		if err != nil {
			t.Fatalf("FromBinary MQTT: %v", err)
		}
		if gotMQTT.ID != ev.ID || gotMQTT.Extensions["region"] != "eu" {
			t.Fatalf("MQTT round-trip mismatch: %+v", gotMQTT)
		}
	})

	t.Run("Parse and FromBinary error branches", func(t *testing.T) {
		if _, err := Parse([]byte("{not-json")); err == nil {
			t.Fatal("expected Parse JSON error")
		}
		if _, err := Parse([]byte(`{"id":"1"}`)); err == nil {
			t.Fatal("expected Parse validation error when source/type missing")
		}
		if _, err := FromBinary(KafkaPrefix, map[string]string{"ce_id": "1"}, "", nil); err == nil {
			t.Fatal("expected FromBinary validation error when source/type missing")
		}
		if _, _, _, err := (Event{}).KafkaBinary(); err == nil {
			t.Fatal("expected KafkaBinary validation error")
		}
	})
}

func TestFromNotificationP35(t *testing.T) {
	ts := time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)

	ev, err := FromNotification("n-1", "/olivares/test", sdk.Notification{
		Type:     "",
		Title:    "Generic alert",
		Body:     "Details",
		Severity: model.SeverityMedium,
		Tenant:   "acme",
		Time:     ts,
		Fields:   map[string]string{"k": "v"},
	})
	if err != nil {
		t.Fatalf("FromNotification: %v", err)
	}
	if ev.Type != "ai.olivares.notification" {
		t.Fatalf("empty notification type = %q, want ai.olivares.notification", ev.Type)
	}
	if ev.Extensions["severity"] != string(model.SeverityMedium) || ev.Extensions["tenantref"] != "acme" {
		t.Fatalf("unexpected notification extensions: %v", ev.Extensions)
	}

	ev2, err := FromNotification("n-2", "/olivares/test", sdk.Notification{
		Type: "finding.reported",
	})
	if err != nil {
		t.Fatalf("FromNotification typed: %v", err)
	}
	if ev2.Type != "ai.olivares.finding.reported" || len(ev2.Extensions) != 0 {
		t.Fatalf("unexpected typed event: %+v", ev2)
	}

	if _, err := FromNotification("", "/olivares/test", sdk.Notification{}); err == nil {
		t.Fatal("expected error for empty event id")
	}
	if _, err := FromNotification("n-3", "", sdk.Notification{}); err == nil {
		t.Fatal("expected error for empty event source")
	}
}
