// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestComponentTypeValidTable(t *testing.T) {
	cases := []struct {
		name string
		typ  sdk.ComponentType
		want bool
	}{
		{name: "source", typ: sdk.TypeSource, want: true},
		{name: "output", typ: sdk.TypeOutput, want: true},
		{name: "content_source", typ: sdk.TypeContentSource, want: true},
		{name: "module", typ: sdk.TypeModule, want: true},
		{name: "empty", typ: "", want: false},
		{name: "uppercase_source", typ: "SOURCE", want: false},
		{name: "padded_module", typ: " module ", want: false},
		{name: "unknown", typ: "connector", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.typ.Valid(); got != tc.want {
				t.Errorf("ComponentType(%q).Valid() = %v, want %v", tc.typ, got, tc.want)
			}
		})
	}
}

func TestConfigGetAndLookupCoverage(t *testing.T) {
	cases := []struct {
		name       string
		cfg        sdk.Config
		key        string
		wantVal    string
		wantExists bool
	}{
		{
			name:       "nil_settings_map",
			cfg:        sdk.Config{},
			key:        "endpoint",
			wantVal:    "",
			wantExists: false,
		},
		{
			name:       "present_non_empty",
			cfg:        sdk.Config{Settings: map[string]string{"endpoint": "https://example.invalid"}},
			key:        "endpoint",
			wantVal:    "https://example.invalid",
			wantExists: true,
		},
		{
			name:       "present_empty_string",
			cfg:        sdk.Config{Settings: map[string]string{"prefix": ""}},
			key:        "prefix",
			wantVal:    "",
			wantExists: true,
		},
		{
			name:       "absent_key",
			cfg:        sdk.Config{Settings: map[string]string{"other": "value"}},
			key:        "missing",
			wantVal:    "",
			wantExists: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.Get(tc.key); got != tc.wantVal {
				t.Errorf("Get(%q) = %q, want %q", tc.key, got, tc.wantVal)
			}
			gotVal, gotOK := tc.cfg.Lookup(tc.key)
			if gotVal != tc.wantVal || gotOK != tc.wantExists {
				t.Errorf("Lookup(%q) = (%q, %v), want (%q, %v)", tc.key, gotVal, gotOK, tc.wantVal, tc.wantExists)
			}
		})
	}
}

func TestConfigGetIntCoverage(t *testing.T) {
	cases := []struct {
		name string
		cfg  sdk.Config
		key  string
		def  int
		want int
	}{
		{name: "nil_map", cfg: sdk.Config{}, key: "n", def: 12, want: 12},
		{name: "missing_key", cfg: sdk.Config{Settings: map[string]string{}}, key: "n", def: 5, want: 5},
		{name: "zero_value", cfg: sdk.Config{Settings: map[string]string{"n": "0"}}, key: "n", def: 5, want: 0},
		{name: "negative_value", cfg: sdk.Config{Settings: map[string]string{"n": "-42"}}, key: "n", def: 5, want: -42},
		{name: "positive_value", cfg: sdk.Config{Settings: map[string]string{"n": "1024"}}, key: "n", def: 5, want: 1024},
		{name: "empty_string", cfg: sdk.Config{Settings: map[string]string{"n": ""}}, key: "n", def: 9, want: 9},
		{name: "whitespace_padded", cfg: sdk.Config{Settings: map[string]string{"n": " 10 "}}, key: "n", def: 9, want: 9},
		{name: "float_rejected", cfg: sdk.Config{Settings: map[string]string{"n": "3.14"}}, key: "n", def: 9, want: 9},
		{name: "overflow_rejected", cfg: sdk.Config{Settings: map[string]string{"n": "999999999999999999999999"}}, key: "n", def: 7, want: 7},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.GetInt(tc.key, tc.def); got != tc.want {
				t.Errorf("GetInt(%q, %d) = %d, want %d", tc.key, tc.def, got, tc.want)
			}
		})
	}
}

func TestConfigGetBoolCoverage(t *testing.T) {
	cases := []struct {
		name string
		cfg  sdk.Config
		key  string
		def  bool
		want bool
	}{
		{name: "nil_map_default_true", cfg: sdk.Config{}, key: "b", def: true, want: true},
		{name: "nil_map_default_false", cfg: sdk.Config{}, key: "b", def: false, want: false},
		{name: "true_lower", cfg: sdk.Config{Settings: map[string]string{"b": "true"}}, key: "b", def: false, want: true},
		{name: "false_lower", cfg: sdk.Config{Settings: map[string]string{"b": "false"}}, key: "b", def: true, want: false},
		{name: "numeric_one", cfg: sdk.Config{Settings: map[string]string{"b": "1"}}, key: "b", def: false, want: true},
		{name: "numeric_zero", cfg: sdk.Config{Settings: map[string]string{"b": "0"}}, key: "b", def: true, want: false},
		{name: "single_T", cfg: sdk.Config{Settings: map[string]string{"b": "T"}}, key: "b", def: false, want: true},
		{name: "single_F", cfg: sdk.Config{Settings: map[string]string{"b": "F"}}, key: "b", def: true, want: false},
		{name: "invalid_yes", cfg: sdk.Config{Settings: map[string]string{"b": "yes"}}, key: "b", def: false, want: false},
		{name: "invalid_empty", cfg: sdk.Config{Settings: map[string]string{"b": ""}}, key: "b", def: true, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.GetBool(tc.key, tc.def); got != tc.want {
				t.Errorf("GetBool(%q, %v) = %v, want %v", tc.key, tc.def, got, tc.want)
			}
		})
	}
}

func TestConfigGetDurationCoverage(t *testing.T) {
	cases := []struct {
		name string
		cfg  sdk.Config
		key  string
		def  time.Duration
		want time.Duration
	}{
		{name: "nil_map", cfg: sdk.Config{}, key: "d", def: 5 * time.Second, want: 5 * time.Second},
		{name: "milliseconds", cfg: sdk.Config{Settings: map[string]string{"d": "250ms"}}, key: "d", def: time.Second, want: 250 * time.Millisecond},
		{name: "compound_duration", cfg: sdk.Config{Settings: map[string]string{"d": "1h30m"}}, key: "d", def: time.Second, want: 90 * time.Minute},
		{name: "zero_duration", cfg: sdk.Config{Settings: map[string]string{"d": "0s"}}, key: "d", def: 10 * time.Second, want: 0},
		{name: "negative_duration", cfg: sdk.Config{Settings: map[string]string{"d": "-5s"}}, key: "d", def: time.Second, want: -5 * time.Second},
		{name: "missing_unit", cfg: sdk.Config{Settings: map[string]string{"d": "30"}}, key: "d", def: 15 * time.Second, want: 15 * time.Second},
		{name: "empty_string", cfg: sdk.Config{Settings: map[string]string{"d": ""}}, key: "d", def: 2 * time.Minute, want: 2 * time.Minute},
		{name: "garbage", cfg: sdk.Config{Settings: map[string]string{"d": "forever"}}, key: "d", def: 3 * time.Second, want: 3 * time.Second},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.GetDuration(tc.key, tc.def); got != tc.want {
				t.Errorf("GetDuration(%q, %v) = %v, want %v", tc.key, tc.def, got, tc.want)
			}
		})
	}
}

func TestComponentConstantsAndDescriptorFields(t *testing.T) {
	if sdk.APIVersion != "v1" {
		t.Fatalf("APIVersion = %q, want %q", sdk.APIVersion, "v1")
	}

	fieldTypes := []struct {
		got  sdk.ConfigFieldType
		want sdk.ConfigFieldType
	}{
		{sdk.FieldString, "string"},
		{sdk.FieldInt, "int"},
		{sdk.FieldBool, "bool"},
		{sdk.FieldDuration, "duration"},
	}
	for _, ft := range fieldTypes {
		if ft.got != ft.want {
			t.Errorf("ConfigFieldType = %q, want %q", ft.got, ft.want)
		}
	}

	desc := sdk.Descriptor{
		Name:        "vendor.sample",
		Version:     "1.0.0",
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeSource,
		Title:       "Sample Source",
		Description: "Collects sample observations.",
		ConfigFields: []sdk.ConfigField{
			{Key: "endpoint", Type: sdk.FieldString, Required: true, Description: "Target URL"},
			{Key: "interval", Type: sdk.FieldDuration, Default: "30s", Description: "Poll interval"},
		},
		Surfaces: []string{"observation.edge"},
	}
	if !desc.Type.Valid() {
		t.Errorf("descriptor type %q should be valid", desc.Type)
	}
	if len(desc.ConfigFields) != 2 || len(desc.Surfaces) != 1 {
		t.Errorf("unexpected descriptor slices: fields=%d surfaces=%d", len(desc.ConfigFields), len(desc.Surfaces))
	}
}
