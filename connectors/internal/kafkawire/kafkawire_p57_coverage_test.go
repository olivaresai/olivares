// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kafkawire

import (
	"context"
	"crypto/tls"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestOptsTLSAndSASLCombinationsP57(t *testing.T) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}

	opts, err := Opts(Config{Brokers: []string{"broker-a:9093"}, TLS: tlsCfg})
	if err != nil {
		t.Fatalf("Opts with TLS: %v", err)
	}
	if len(opts) != 2 {
		t.Fatalf("got %d opts, want 2 (brokers + tls)", len(opts))
	}

	for _, mech := range []string{"plain", "scram-sha-256", "scram-sha-512"} {
		combined, err := Opts(Config{
			Brokers:  []string{"broker-a:9093", "broker-b:9093"},
			TLS:      tlsCfg,
			SASLMech: mech,
			SASLUser: "svc-user",
			SASLPass: "svc-pass",
		})
		if err != nil {
			t.Fatalf("Opts(%s): %v", mech, err)
		}
		if len(combined) != 3 {
			t.Fatalf("Opts(%s) len = %d, want 3", mech, len(combined))
		}
	}

	for _, bad := range []string{"PLAIN", "oauthbearer", "gssapi"} {
		if _, err := Opts(Config{Brokers: []string{"b:9092"}, SASLMech: bad}); err == nil {
			t.Fatalf("Opts(%s): expected error", bad)
		} else if !strings.Contains(err.Error(), bad) {
			t.Fatalf("Opts(%s) error = %q, want mechanism name", bad, err.Error())
		}
	}
}

func TestTopicsFromMembersP57(t *testing.T) {
	if got := topicsFromMembers(nil); len(got) != 0 {
		t.Fatalf("nil members = %v, want empty", got)
	}

	a1 := kmsg.NewConsumerMemberAssignment()
	a1.Version = 0
	a1.Topics = []kmsg.ConsumerMemberAssignmentTopic{
		{Topic: "audit.events", Partitions: []int32{0, 1}},
		{Topic: "cdc.users", Partitions: []int32{0}},
	}
	raw1 := a1.AppendTo(nil)

	a2 := kmsg.NewConsumerMemberAssignment()
	a2.Version = 0
	a2.Topics = []kmsg.ConsumerMemberAssignmentTopic{
		{Topic: "cdc.users", Partitions: []int32{1}},
		{Topic: "ai.prompts", Partitions: []int32{2}},
	}
	raw2 := a2.AppendTo(nil)

	members := []kmsg.DescribeGroupsResponseGroupMember{
		{MemberID: "empty", MemberAssignment: nil},
		{MemberID: "corrupt", MemberAssignment: []byte{0xff}},
		{MemberID: "m1", MemberAssignment: raw1},
		{MemberID: "m2", MemberAssignment: raw2},
	}

	got := topicsFromMembers(members)
	want := []string{"audit.events", "cdc.users", "ai.prompts"}
	if len(got) != len(want) {
		t.Fatalf("topicsFromMembers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNewConsumerAndProducerInvalidSASLP57(t *testing.T) {
	cfg := Config{
		Brokers:  []string{"127.0.0.1:9092"},
		Group:    "obs-group",
		Topics:   []string{"events"},
		SASLMech: "unsupported-mech",
	}
	if _, err := NewConsumer(cfg); err == nil || !strings.Contains(err.Error(), "unsupported sasl mechanism") {
		t.Fatalf("NewConsumer err = %v, want unsupported sasl mechanism", err)
	}
	if _, err := NewProducer(cfg); err == nil || !strings.Contains(err.Error(), "unsupported sasl mechanism") {
		t.Fatalf("NewProducer err = %v, want unsupported sasl mechanism", err)
	}
}

func TestNilClientCloseAndDataTypesP57(t *testing.T) {
	var c franzConsumer
	c.Close()

	var p franzProducer
	p.Close()

	ts := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	rec := Record{
		Topic:     "events",
		Partition: 2,
		Offset:    42,
		Timestamp: ts,
		Key:       []byte("k"),
		Value:     []byte("v"),
		Headers:   map[string][]byte{"ce_type": []byte("ai.call")},
	}
	topo := Topology{
		ClusterRef: "kafka-prod",
		Topics:     []string{rec.Topic},
		Groups:     []GroupInfo{{Group: "g1", Topics: []string{rec.Topic}, Members: 3}},
	}
	if topo.ClusterRef != "kafka-prod" || len(topo.Groups) != 1 || topo.Groups[0].Members != 3 {
		t.Fatalf("unexpected topology struct: %+v", topo)
	}
	if rec.Partition != 2 || rec.Offset != 42 || string(rec.Headers["ce_type"]) != "ai.call" {
		t.Fatalf("unexpected record struct: %+v", rec)
	}
}

func TestConsumerAndProducerCanceledContextP57(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cons, err := NewConsumer(Config{
		Brokers:    []string{"127.0.0.1:1"},
		ClusterRef: "local-test",
		Group:      "group-p57",
		Topics:     []string{"topic-p57"},
	})
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}
	defer cons.Close()

	if _, err := cons.Poll(ctx); err == nil {
		t.Fatalf("Poll with canceled context should return error")
	}
	if _, err := cons.Topology(ctx); err == nil || !strings.Contains(err.Error(), "kafkawire: metadata:") {
		t.Fatalf("Topology with canceled context = %v, want metadata error", err)
	}

	prod, err := NewProducer(Config{Brokers: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatalf("NewProducer: %v", err)
	}
	defer prod.Close()

	err = prod.Produce(ctx, "topic-p57", []byte("k"), []byte("v"), map[string][]byte{"h": []byte("1")})
	if err == nil || !strings.Contains(err.Error(), "kafkawire: produce to topic-p57:") {
		t.Fatalf("Produce with canceled context = %v, want produce error", err)
	}
}
