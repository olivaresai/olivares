// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kafkawire

import (
	"context"
	"crypto/tls"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kmsg"
)

func p39EncodeAssignment(topics ...string) []byte {
	a := kmsg.NewConsumerMemberAssignment()
	for _, topic := range topics {
		a.Topics = append(a.Topics, kmsg.ConsumerMemberAssignmentTopic{
			Topic:      topic,
			Partitions: []int32{0, 1},
		})
	}
	return a.AppendTo(nil)
}

func TestOptsAllCombinationsP39(t *testing.T) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13}

	cases := []struct {
		name        string
		cfg         Config
		wantLen     int
		wantErrPart string
	}{
		{
			name:    "empty brokers no tls no sasl",
			cfg:     Config{},
			wantLen: 1,
		},
		{
			name:    "multiple brokers no tls no sasl",
			cfg:     Config{Brokers: []string{"b1:9092", "b2:9092", "b3:9092"}},
			wantLen: 1,
		},
		{
			name:    "tls only",
			cfg:     Config{Brokers: []string{"b1:9093"}, TLS: tlsCfg},
			wantLen: 2,
		},
		{
			name:    "plain without tls",
			cfg:     Config{Brokers: []string{"b1:9092"}, SASLMech: "plain", SASLUser: "u", SASLPass: "p"},
			wantLen: 2,
		},
		{
			name:    "scram-sha-256 without tls",
			cfg:     Config{Brokers: []string{"b1:9092"}, SASLMech: "scram-sha-256", SASLUser: "u", SASLPass: "p"},
			wantLen: 2,
		},
		{
			name:    "scram-sha-512 without tls",
			cfg:     Config{Brokers: []string{"b1:9092"}, SASLMech: "scram-sha-512", SASLUser: "u", SASLPass: "p"},
			wantLen: 2,
		},
		{
			name:    "tls with plain",
			cfg:     Config{Brokers: []string{"b1:9093"}, TLS: tlsCfg, SASLMech: "plain", SASLUser: "u", SASLPass: "p"},
			wantLen: 3,
		},
		{
			name:    "tls with scram-sha-256",
			cfg:     Config{Brokers: []string{"b1:9093"}, TLS: tlsCfg, SASLMech: "scram-sha-256", SASLUser: "u", SASLPass: "p"},
			wantLen: 3,
		},
		{
			name:    "tls with scram-sha-512",
			cfg:     Config{Brokers: []string{"b1:9093"}, TLS: tlsCfg, SASLMech: "scram-sha-512", SASLUser: "u", SASLPass: "p"},
			wantLen: 3,
		},
		{
			name:        "uppercase plain rejected",
			cfg:         Config{Brokers: []string{"b1:9092"}, SASLMech: "PLAIN"},
			wantErrPart: "unsupported sasl mechanism",
		},
		{
			name:        "whitespace sasl rejected",
			cfg:         Config{Brokers: []string{"b1:9092"}, SASLMech: " "},
			wantErrPart: "unsupported sasl mechanism",
		},
		{
			name:        "gssapi rejected",
			cfg:         Config{Brokers: []string{"b1:9092"}, SASLMech: "gssapi"},
			wantErrPart: "unsupported sasl mechanism",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := Opts(tc.cfg)
			if tc.wantErrPart != "" {
				if err == nil {
					t.Fatalf("Opts() error = nil, want substring %q", tc.wantErrPart)
				}
				if !strings.Contains(err.Error(), tc.wantErrPart) {
					t.Fatalf("Opts() error = %q, want substring %q", err.Error(), tc.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("Opts() unexpected error: %v", err)
			}
			if len(opts) != tc.wantLen {
				t.Fatalf("len(Opts()) = %d, want %d", len(opts), tc.wantLen)
			}
		})
	}
}

func TestTopicsFromMembersEdgeCasesP39(t *testing.T) {
	cases := []struct {
		name    string
		members []kmsg.DescribeGroupsResponseGroupMember
		want    []string
	}{
		{
			name:    "nil slice",
			members: nil,
			want:    nil,
		},
		{
			name:    "empty slice",
			members: []kmsg.DescribeGroupsResponseGroupMember{},
			want:    nil,
		},
		{
			name: "zero topics in valid assignment",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m1", MemberAssignment: p39EncodeAssignment()},
			},
			want: nil,
		},
		{
			name: "corrupt bytes only",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m1", MemberAssignment: []byte{0x01, 0x02}},
				{MemberID: "m2", MemberAssignment: []byte{0xff, 0xfe, 0xfd}},
			},
			want: nil,
		},
		{
			name: "duplicate topics within same member",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m1", MemberAssignment: p39EncodeAssignment("alpha", "alpha", "beta")},
			},
			want: []string{"alpha", "beta"},
		},
		{
			name: "mixed empty corrupt and overlapping members",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m0", MemberAssignment: nil},
				{MemberID: "m1", MemberAssignment: p39EncodeAssignment("events", "audit")},
				{MemberID: "m2", MemberAssignment: []byte{0x00}},
				{MemberID: "m3", MemberAssignment: p39EncodeAssignment("audit", "metrics", "events")},
			},
			want: []string{"events", "audit", "metrics"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := topicsFromMembers(tc.members)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("topicsFromMembers() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestConstructorsAndCanceledContextPathsP39(t *testing.T) {
	badCfg := Config{Brokers: []string{"127.0.0.1:19092"}, SASLMech: "unsupported"}
	if c, err := NewConsumer(badCfg); err == nil || c != nil {
		t.Fatalf("NewConsumer(bad) = (%v, %v), want (nil, error)", c, err)
	}
	if p, err := NewProducer(badCfg); err == nil || p != nil {
		t.Fatalf("NewProducer(bad) = (%v, %v), want (nil, error)", p, err)
	}

	// Nil-client Close safety.
	(&franzConsumer{}).Close()
	(&franzProducer{}).Close()

	// Valid consumer and producer with an already-canceled context return immediately.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c, err := NewConsumer(Config{
		Brokers:    []string{"127.0.0.1:19092"},
		ClusterRef: "test-cluster",
		Group:      "p39-group",
		Topics:     []string{"p39-topic"},
	})
	if err != nil {
		t.Fatalf("NewConsumer() unexpected error: %v", err)
	}
	defer c.Close()

	if _, err := c.Poll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Poll(canceled) error = %v, want context.Canceled", err)
	}
	if _, err := c.Topology(ctx); err == nil || !strings.Contains(err.Error(), "kafkawire: metadata:") {
		t.Fatalf("Topology(canceled) error = %v, want metadata error", err)
	}

	p, err := NewProducer(Config{Brokers: []string{"127.0.0.1:19092"}})
	if err != nil {
		t.Fatalf("NewProducer() unexpected error: %v", err)
	}
	defer p.Close()

	err = p.Produce(ctx, "p39-topic", []byte("k"), []byte("v"), map[string][]byte{"h1": []byte("v1")})
	if err == nil || !strings.Contains(err.Error(), "kafkawire: produce to p39-topic:") {
		t.Fatalf("Produce(canceled) error = %v, want produce error", err)
	}
}
