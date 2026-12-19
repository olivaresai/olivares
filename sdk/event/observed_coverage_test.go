// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package event_test

import (
	"testing"

	"github.com/olivaresai/olivares/sdk/event"
)

func TestGuardrailObservedBuilderCoverage(t *testing.T) {
	cases := []struct {
		name   string
		tenant string
		source string
		obs    event.ObservedText
	}{
		{
			name:   "input surface with full context",
			tenant: "tenant-1",
			source: "proxy-in",
			obs: event.ObservedText{
				Surface:     "input",
				Text:        "redacted prompt excerpt",
				AgentRef:    "agent-a",
				SessionRef:  "sess-1",
				ResourceRef: "model/claude",
			},
		},
		{
			name:   "output surface with minimal context",
			tenant: "tenant-2",
			source: "proxy-out",
			obs: event.ObservedText{
				Surface: "output",
				Text:    "redacted response excerpt",
			},
		},
		{
			name:   "tool_args surface with empty tenant and source",
			tenant: "",
			source: "",
			obs: event.ObservedText{
				Surface:     "tool_args",
				Text:        "redacted args",
				ResourceRef: "tool/sql",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := event.GuardrailObserved(tc.tenant, tc.source, tc.obs)
			if ev.Type != event.TypeGuardrailObserved {
				t.Errorf("Type = %q, want %q", ev.Type, event.TypeGuardrailObserved)
			}
			if ev.Tenant != tc.tenant {
				t.Errorf("Tenant = %q, want %q", ev.Tenant, tc.tenant)
			}
			if ev.Source != tc.source {
				t.Errorf("Source = %q, want %q", ev.Source, tc.source)
			}
			if ev.ID != "" {
				t.Errorf("ID = %q, want empty", ev.ID)
			}
			if !ev.Time.IsZero() {
				t.Errorf("Time = %v, want zero", ev.Time)
			}
			got, ok := event.ObservedTextOf(ev)
			if !ok {
				t.Fatalf("ObservedTextOf() = false, want true")
			}
			if got != tc.obs {
				t.Errorf("ObservedTextOf() = %+v, want %+v", got, tc.obs)
			}
		})
	}
}

func TestObservedTextOfTableCoverage(t *testing.T) {
	sample := event.ObservedText{
		Surface:     "input",
		Text:        "sanitized text",
		AgentRef:    "agent-1",
		SessionRef:  "sess-9",
		ResourceRef: "res-2",
	}

	cases := []struct {
		name   string
		ev     event.Event
		want   event.ObservedText
		wantOK bool
	}{
		{
			name: "value payload with matching type",
			ev: event.Event{
				Type:    event.TypeGuardrailObserved,
				Payload: sample,
			},
			want:   sample,
			wantOK: true,
		},
		{
			name: "pointer payload with matching type",
			ev: event.Event{
				Type:    event.TypeGuardrailObserved,
				Payload: &sample,
			},
			want:   sample,
			wantOK: true,
		},
		{
			name: "matching type with nil payload",
			ev: event.Event{
				Type:    event.TypeGuardrailObserved,
				Payload: nil,
			},
			wantOK: false,
		},
		{
			name: "matching type with string payload",
			ev: event.Event{
				Type:    event.TypeGuardrailObserved,
				Payload: "not an ObservedText",
			},
			wantOK: false,
		},
		{
			name: "wrong type with value payload",
			ev: event.Event{
				Type:    event.Type("edge.observed"),
				Payload: sample,
			},
			wantOK: false,
		},
		{
			name: "empty type with pointer payload",
			ev: event.Event{
				Type:    "",
				Payload: &sample,
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := event.ObservedTextOf(tc.ev)
			if ok != tc.wantOK {
				t.Fatalf("ObservedTextOf() ok = %v, want %v", ok, tc.wantOK)
			}
			if got != tc.want {
				t.Errorf("ObservedTextOf() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
