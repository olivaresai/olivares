// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
)

func TestDecodePublisherRegistryEmptyAndAbsent(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]any
	}{
		{name: "nil settings", settings: nil},
		{name: "empty settings", settings: map[string]any{}},
		{name: "absent key", settings: map[string]any{"other": "value"}},
		{name: "nil registry value", settings: map[string]any{orgSettingPublishers: nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg, err := decodePublisherRegistry(tc.settings)
			if err != nil {
				t.Fatalf("decodePublisherRegistry(%v) unexpected error: %v", tc.settings, err)
			}
			if len(reg.Publishers) != 0 {
				t.Fatalf("len(Publishers) = %d, want 0", len(reg.Publishers))
			}
		})
	}
}

func TestEncodeAndDecodePublisherRegistryRoundTrip(t *testing.T) {
	want := SETPublisherRegistry{
		Publishers: []SETPublisher{
			{
				ID:                  "idp-primary",
				Enabled:             true,
				Issuer:              "https://idp.example.com",
				Audiences:           []string{"https://app.example.com", "aud-2"},
				Keys:                []SETVerificationKey{{Kid: "k1", Alg: "ES256", PEM: "-----BEGIN PUBLIC KEY-----\nTEST\n-----END PUBLIC KEY-----"}},
				MaxClockSkewSeconds: 30,
				MaxAgeSeconds:       600,
			},
			{
				ID:      "idp-disabled",
				Enabled: false,
				Issuer:  "https://secondary.example.com",
			},
		},
	}

	encoded, err := encodeRegistry(want)
	if err != nil {
		t.Fatalf("encodeRegistry: %v", err)
	}
	if _, ok := encoded.(map[string]any); !ok {
		t.Fatalf("encodeRegistry returned %T, want map[string]any", encoded)
	}

	got, err := decodePublisherRegistry(map[string]any{orgSettingPublishers: encoded})
	if err != nil {
		t.Fatalf("decodePublisherRegistry: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestEncodeRegistryEmpty(t *testing.T) {
	encoded, err := encodeRegistry(SETPublisherRegistry{})
	if err != nil {
		t.Fatalf("encodeRegistry empty: %v", err)
	}
	got, err := decodePublisherRegistry(map[string]any{orgSettingPublishers: encoded})
	if err != nil {
		t.Fatalf("decodePublisherRegistry empty: %v", err)
	}
	if len(got.Publishers) != 0 {
		t.Fatalf("len(Publishers) = %d, want 0", len(got.Publishers))
	}
}

func TestDecodePublisherRegistrySurfacesCorruptData(t *testing.T) {
	cases := []struct {
		name      string
		raw       any
		checkType func(t *testing.T, err error)
	}{
		{
			name: "non-marshalable channel",
			raw:  make(chan int),
			checkType: func(t *testing.T, err error) {
				var ute *json.UnsupportedTypeError
				if !errors.As(err, &ute) {
					t.Fatalf("err = %T (%v), want *json.UnsupportedTypeError", err, err)
				}
			},
		},
		{
			name: "non-marshalable NaN float",
			raw:  math.NaN(),
			checkType: func(t *testing.T, err error) {
				var uve *json.UnsupportedValueError
				if !errors.As(err, &uve) {
					t.Fatalf("err = %T (%v), want *json.UnsupportedValueError", err, err)
				}
			},
		},
		{
			name: "invalid raw JSON bytes",
			raw:  json.RawMessage(`{"publishers": [broken`),
			checkType: func(t *testing.T, err error) {
				var me *json.MarshalerError
				if !errors.As(err, &me) {
					t.Fatalf("err = %T (%v), want *json.MarshalerError", err, err)
				}
			},
		},
		{
			name: "top-level string instead of object",
			raw:  "corrupt-registry",
			checkType: func(t *testing.T, err error) {
				var ute *json.UnmarshalTypeError
				if !errors.As(err, &ute) {
					t.Fatalf("err = %T (%v), want *json.UnmarshalTypeError", err, err)
				}
			},
		},
		{
			name: "top-level number instead of object",
			raw:  42,
			checkType: func(t *testing.T, err error) {
				var ute *json.UnmarshalTypeError
				if !errors.As(err, &ute) {
					t.Fatalf("err = %T (%v), want *json.UnmarshalTypeError", err, err)
				}
			},
		},
		{
			name: "publishers field is not an array",
			raw:  map[string]any{"publishers": "not-a-slice"},
			checkType: func(t *testing.T, err error) {
				var ute *json.UnmarshalTypeError
				if !errors.As(err, &ute) {
					t.Fatalf("err = %T (%v), want *json.UnmarshalTypeError", err, err)
				}
			},
		},
		{
			name: "publisher enabled field has wrong type",
			raw: map[string]any{
				"publishers": []any{
					map[string]any{"id": "p1", "enabled": "yes"},
				},
			},
			checkType: func(t *testing.T, err error) {
				var ute *json.UnmarshalTypeError
				if !errors.As(err, &ute) {
					t.Fatalf("err = %T (%v), want *json.UnmarshalTypeError", err, err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodePublisherRegistry(map[string]any{orgSettingPublishers: tc.raw})
			if err == nil {
				t.Fatalf("decodePublisherRegistry(%v) succeeded, want error", tc.raw)
			}
			tc.checkType(t, err)
		})
	}
}
