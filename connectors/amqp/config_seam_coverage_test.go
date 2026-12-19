// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package amqp

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"testing"
	"time"

	goamqp "github.com/Azure/go-amqp"

	"github.com/olivaresai/olivares/connectors/internal/cloudevents"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigSchemesAndOptionsCoverage(t *testing.T) {
	tests := []struct {
		name         string
		settings     map[string]string
		wantErr      bool
		wantNS       string
		wantSource   string
		wantBinary   bool
		wantAnon     bool
		wantOtel     bool
		wantTimeout  time.Duration
		wantNonNilTL bool
	}{
		{
			name:     "empty_addr_rejected",
			settings: map[string]string{},
			wantErr:  true,
		},
		{
			name:     "http_scheme_rejected",
			settings: map[string]string{"addr": "http://rabbit:5672"},
			wantErr:  true,
		},
		{
			name:        "amqp_plain_defaults",
			settings:    map[string]string{"addr": "  amqp://rabbit:5672  "},
			wantNS:      "amqp://rabbit:5672",
			wantSource:  "/olivares/olivares",
			wantTimeout: defaultTimeout,
		},
		{
			name: "amqp_ssl_custom_fields",
			settings: map[string]string{
				"addr":           "amqp+ssl://bus.example:5671",
				"namespace_ref":  "prod-bus",
				"egress_source":  "/custom/source",
				"binary_egress":  "true",
				"sasl_anonymous": "true",
				"otel_messaging": "true",
				"timeout":        "15s",
				"tls":            "true",
			},
			wantNS:       "prod-bus",
			wantSource:   "/custom/source",
			wantBinary:   true,
			wantAnon:     true,
			wantOtel:     true,
			wantTimeout:  15 * time.Second,
			wantNonNilTL: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.namespaceRef != tc.wantNS {
				t.Errorf("namespaceRef = %q, want %q", c.namespaceRef, tc.wantNS)
			}
			if c.egressSource != tc.wantSource {
				t.Errorf("egressSource = %q, want %q", c.egressSource, tc.wantSource)
			}
			if c.binaryEgress != tc.wantBinary || c.saslAnonymous != tc.wantAnon || c.otelMessaging != tc.wantOtel {
				t.Errorf("bools = binary:%v anon:%v otel:%v", c.binaryEgress, c.saslAnonymous, c.otelMessaging)
			}
			if c.timeout != tc.wantTimeout {
				t.Errorf("timeout = %v, want %v", c.timeout, tc.wantTimeout)
			}
			if (c.tls != nil) != tc.wantNonNilTL {
				t.Errorf("tls non-nil = %v, want %v", c.tls != nil, tc.wantNonNilTL)
			}
		})
	}
}

func TestConnOptionsCoverage(t *testing.T) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	tests := []struct {
		name string
		cfg  config
	}{
		{"anonymous_default_no_user", config{}},
		{"anonymous_explicit_even_with_user", config{saslAnonymous: true, saslUser: "u", saslPass: "p"}},
		{"plain_with_user_and_tls", config{saslUser: "u", saslPass: "p", tls: tlsCfg}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := connOptions(tc.cfg)
			if opts == nil || opts.SASLType == nil {
				t.Fatalf("connOptions returned nil opts or SASLType: %+v", opts)
			}
			if opts.TLSConfig != tc.cfg.tls {
				t.Errorf("TLSConfig pointer mismatch")
			}
		})
	}
}

func TestToNeutralAndIDToStringCoverage(t *testing.T) {
	t.Run("idToString", func(t *testing.T) {
		tests := []struct {
			name string
			in   any
			want string
		}{
			{"nil", nil, ""},
			{"string", "msg-1", "msg-1"},
			{"bytes", []byte("msg-bytes"), "msg-bytes"},
			{"uint64", uint64(42), "42"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := idToString(tc.in); got != tc.want {
					t.Errorf("idToString(%v) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("toNeutral_metadata_only", func(t *testing.T) {
		to := "orders.queue"
		subj := "order.created"
		grp := "grp-1"
		m := &goamqp.Message{
			Data: [][]byte{[]byte("sensitive-body-must-never-copy")},
			Properties: &goamqp.MessageProperties{
				To:        &to,
				Subject:   &subj,
				MessageID: "id-99",
				UserID:    []byte("svc-orders"),
				GroupID:   &grp,
			},
			ApplicationProperties: map[string]any{
				"cloudEvents_type": "com.example.Order",
				"numeric_ignored":  12345,
			},
		}
		got := toNeutral(m)
		if got.To != to || got.Subject != subj || got.MessageID != "id-99" || got.UserID != "svc-orders" || got.GroupID != grp {
			t.Errorf("toNeutral properties = %+v", got)
		}
		if len(got.AppProps) != 1 || got.AppProps["cloudEvents_type"] != "com.example.Order" {
			t.Errorf("toNeutral AppProps = %+v, want only string entries", got.AppProps)
		}
	})

	t.Run("toNeutral_empty_message", func(t *testing.T) {
		got := toNeutral(&goamqp.Message{})
		if got.To != "" || got.UserID != "" || got.AppProps != nil {
			t.Errorf("expected empty neutral message, got %+v", got)
		}
	})
}

func TestDescriptorsAndCloseCoverage(t *testing.T) {
	s := New()
	sd := s.Descriptor()
	if sd.Name != SourceName || sd.Type != sdk.TypeSource || len(sd.ConfigFields) == 0 {
		t.Fatalf("Source.Descriptor = %+v", sd)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Source.Close: %v", err)
	}

	o := NewOutput()
	od := o.Descriptor()
	if od.Name != OutputName || od.Type != sdk.TypeOutput || len(od.ConfigFields) == 0 {
		t.Fatalf("Output.Descriptor = %+v", od)
	}
	if err := o.Close(context.Background()); err != nil {
		t.Errorf("Output.Close before Open: %v", err)
	}
}

type errSink struct{ err error }

func (e *errSink) Emit(context.Context, model.Observation) error { return e.err }

func TestSourceGatherAndOutputNotifyErrorPathsCoverage(t *testing.T) {
	t.Run("receiver_factory_error", func(t *testing.T) {
		s := New()
		s.newReceiver = func(config) (receiver, error) {
			return nil, errors.New("dial failed")
		}
		if err := s.Gather(context.Background(), &capSink{}); err == nil || !strings.Contains(err.Error(), "dial failed") {
			t.Fatalf("expected dial error, got %v", err)
		}
	})

	t.Run("sink_emit_error_aborts_gather", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fr := &fakeReceiver{cancel: cancel, msgs: []Message{{To: "q1"}}}
		s := newTestSource(config{namespaceRef: "ns", observationAddress: "obs"}, fr)
		wantErr := errors.New("sink full")
		if err := s.Gather(ctx, &errSink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
	})

	t.Run("output_notify_when_not_open", func(t *testing.T) {
		o := NewOutput()
		if err := o.Notify(context.Background(), sdk.Notification{Type: "t"}); err == nil || !strings.Contains(err.Error(), "not open") {
			t.Fatalf("expected not-open error, got %v", err)
		}
	})

	t.Run("newEventID_unique_32_hex", func(t *testing.T) {
		id1, err := newEventID()
		if err != nil || len(id1) != 32 {
			t.Fatalf("newEventID() = (%q, %v), want 32-char hex", id1, err)
		}
		id2, err := newEventID()
		if err != nil || id1 == id2 {
			t.Fatalf("newEventID() duplicate or err: %q vs %q (%v)", id1, id2, err)
		}
	})
}

func TestRecognizeCloudEventEdgeCasesCoverage(t *testing.T) {
	tests := []struct {
		name   string
		props  map[string]string
		wantOK bool
	}{
		{"nil_props", nil, false},
		{"no_ce_markers", map[string]string{"foo": "bar"}, false},
		{
			name: "missing_required_source_or_type",
			props: map[string]string{
				cloudevents.AMQPPrefix + "id": "1",
			},
			wantOK: false,
		},
		{
			name: "valid_binary_ce",
			props: map[string]string{
				cloudevents.AMQPPrefix + "specversion": "1.0",
				cloudevents.AMQPPrefix + "id":          "evt-1",
				cloudevents.AMQPPrefix + "source":      "/svc/a",
				cloudevents.AMQPPrefix + "type":        "com.example.Ping",
			},
			wantOK: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := recognizeCloudEvent(Message{AppProps: tc.props})
			if ok != tc.wantOK {
				t.Errorf("recognizeCloudEvent = %v, want %v", ok, tc.wantOK)
			}
		})
	}
}
