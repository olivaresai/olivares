// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kafkawire

import (
	"crypto/tls"
	"reflect"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestOptsCoverage(t *testing.T) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}

	tests := []struct {
		name        string
		cfg         Config
		wantLen     int
		wantErrPart string
	}{
		{
			name:    "seed brokers only",
			cfg:     Config{Brokers: []string{"broker1:9092", "broker2:9092"}},
			wantLen: 1,
		},
		{
			name:    "tls without sasl",
			cfg:     Config{Brokers: []string{"broker1:9093"}, TLS: tlsCfg},
			wantLen: 2,
		},
		{
			name: "tls with plain sasl",
			cfg: Config{
				Brokers:  []string{"broker1:9093"},
				TLS:      tlsCfg,
				SASLMech: "plain",
				SASLUser: "alice",
				SASLPass: "pass-value",
			},
			wantLen: 3,
		},
		{
			name: "tls with scram-sha-256",
			cfg: Config{
				Brokers:  []string{"broker1:9093"},
				TLS:      tlsCfg,
				SASLMech: "scram-sha-256",
				SASLUser: "bob",
				SASLPass: "pass-value",
			},
			wantLen: 3,
		},
		{
			name: "tls with scram-sha-512",
			cfg: Config{
				Brokers:  []string{"broker1:9093"},
				TLS:      tlsCfg,
				SASLMech: "scram-sha-512",
				SASLUser: "carol",
				SASLPass: "pass-value",
			},
			wantLen: 3,
		},
		{
			name:        "unsupported mechanism case sensitive",
			cfg:         Config{Brokers: []string{"broker1:9092"}, SASLMech: "PLAIN"},
			wantErrPart: "unsupported sasl mechanism",
		},
		{
			name:        "unsupported mechanism oauthbearer",
			cfg:         Config{Brokers: []string{"broker1:9092"}, SASLMech: "oauthbearer"},
			wantErrPart: "unsupported sasl mechanism",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts, err := Opts(tt.cfg)
			if tt.wantErrPart != "" {
				if err == nil {
					t.Fatalf("Opts() = nil error, want error containing %q", tt.wantErrPart)
				}
				if !strings.Contains(err.Error(), tt.wantErrPart) {
					t.Fatalf("Opts() error = %q, want substring %q", err.Error(), tt.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("Opts() unexpected error: %v", err)
			}
			if len(opts) != tt.wantLen {
				t.Errorf("len(Opts()) = %d, want %d", len(opts), tt.wantLen)
			}
		})
	}
}

func encodeAssignment(topics ...string) []byte {
	a := kmsg.NewConsumerMemberAssignment()
	for _, topic := range topics {
		a.Topics = append(a.Topics, kmsg.ConsumerMemberAssignmentTopic{
			Topic:      topic,
			Partitions: []int32{0},
		})
	}
	return a.AppendTo(nil)
}

func TestTopicsFromMembersCoverage(t *testing.T) {
	tests := []struct {
		name    string
		members []kmsg.DescribeGroupsResponseGroupMember
		want    []string
	}{
		{
			name:    "empty members slice",
			members: nil,
			want:    nil,
		},
		{
			name: "empty and malformed assignments skipped",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m1", MemberAssignment: nil},
				{MemberID: "m2", MemberAssignment: []byte{0xff}},
			},
			want: nil,
		},
		{
			name: "single member multiple topics",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m1", MemberAssignment: encodeAssignment("orders", "payments")},
			},
			want: []string{"orders", "payments"},
		},
		{
			name: "multiple members deduplicates topics preserving order",
			members: []kmsg.DescribeGroupsResponseGroupMember{
				{MemberID: "m1", MemberAssignment: encodeAssignment("orders", "audit")},
				{MemberID: "m2", MemberAssignment: []byte{0x00}},
				{MemberID: "m3", MemberAssignment: encodeAssignment("audit", "billing")},
			},
			want: []string{"orders", "audit", "billing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := topicsFromMembers(tt.members)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("topicsFromMembers() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestConstructorsRejectUnsupportedSASLAndNilClose(t *testing.T) {
	badCfg := Config{
		Brokers:  []string{"127.0.0.1:9092"},
		Group:    "cg-test",
		Topics:   []string{"events"},
		SASLMech: "kerberos",
	}
	if _, err := NewConsumer(badCfg); err == nil {
		t.Error("NewConsumer() with unsupported SASL = nil, want error")
	}
	if _, err := NewProducer(badCfg); err == nil {
		t.Error("NewProducer() with unsupported SASL = nil, want error")
	}

	// Nil-client Close must not panic.
	(&franzConsumer{}).Close()
	(&franzProducer{}).Close()
}
