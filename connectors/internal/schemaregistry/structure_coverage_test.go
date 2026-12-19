// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package schemaregistry

import (
	"reflect"
	"sort"
	"testing"
)

func TestStructureFullNameCoverage(t *testing.T) {
	tests := []struct {
		name string
		s    Structure
		want string
	}{
		{name: "namespace_and_name", s: Structure{Namespace: "com.acme", Name: "OrderCreated"}, want: "com.acme.OrderCreated"},
		{name: "name_only", s: Structure{Name: "OrderCreated"}, want: "OrderCreated"},
		{name: "namespace_without_name", s: Structure{Namespace: "com.acme"}, want: ""},
		{name: "both_empty", s: Structure{}, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.s.FullName(); got != tc.want {
				t.Errorf("FullName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStructuralRefsRoutingCoverage(t *testing.T) {
	tests := []struct {
		name     string
		schema   Schema
		wantName string
		wantNS   string
		wantFlds []string
	}{
		{
			name:     "lowercase_protobuf",
			schema:   Schema{Type: "protobuf", Definition: "package acme.v1;\nmessage Invoice {\n  optional string id = 1;\n  required int64 total = 2;\n}\n"},
			wantName: "Invoice",
			wantNS:   "acme.v1",
			wantFlds: []string{"id", "total"},
		},
		{
			name:     "mixed_case_json",
			schema:   Schema{Type: "Json", Definition: `{"title":"Customer","properties":{"id":{"type":"string"},"tier":{"type":"string"}}}`},
			wantName: "Customer",
			wantFlds: []string{"id", "tier"},
		},
		{
			name:     "empty_type_defaults_to_avro",
			schema:   Schema{Type: "", Definition: `{"type":"record","name":"AuditEvent","namespace":"sec","fields":[{"name":"actor"},{"name":""},{"name":"action"}]}`},
			wantName: "AuditEvent",
			wantNS:   "sec",
			wantFlds: []string{"actor", "action"},
		},
		{
			name:     "avro_union_picks_first_record",
			schema:   Schema{Type: "AVRO", Definition: `["null", {"type":"record","name":"UnionItem","namespace":"ns","fields":[{"name":"sku"}]}]`},
			wantName: "UnionItem",
			wantNS:   "ns",
			wantFlds: []string{"sku"},
		},
		{
			name:     "avro_union_without_object_yields_empty",
			schema:   Schema{Type: "AVRO", Definition: `["null", "string"]`},
			wantName: "",
		},
		{
			name:     "empty_and_malformed_definitions_are_tolerant",
			schema:   Schema{Type: "AVRO", Definition: "   "},
			wantName: "",
		},
		{
			name:     "malformed_json_schema_yields_empty",
			schema:   Schema{Type: "JSON", Definition: "{bad-json"},
			wantName: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := StructuralRefs(tc.schema)
			if got.Name != tc.wantName || got.Namespace != tc.wantNS {
				t.Fatalf("StructuralRefs() = (%q, %q), want (%q, %q)", got.Name, got.Namespace, tc.wantName, tc.wantNS)
			}
			gotFields := append([]string(nil), got.Fields...)
			wantFields := append([]string(nil), tc.wantFlds...)
			sort.Strings(gotFields)
			sort.Strings(wantFields)
			if len(gotFields) == 0 && len(wantFields) == 0 {
				return
			}
			if !reflect.DeepEqual(gotFields, wantFields) {
				t.Errorf("Fields = %v, want %v", gotFields, wantFields)
			}
		})
	}
}

func TestProtobufStructureAndMessageBodyCoverage(t *testing.T) {
	t.Run("package_only_no_message", func(t *testing.T) {
		got := protobufStructure("syntax = \"proto3\";\npackage acme.empty;\n")
		if got.Namespace != "acme.empty" || got.Name != "" || len(got.Fields) != 0 {
			t.Fatalf("protobufStructure(no message) = %+v", got)
		}
	})

	t.Run("nested_braces_bounded_to_first_message", func(t *testing.T) {
		proto := `
syntax = "proto3";
package acme.orders;
message Outer {
  message Inner {
    string inner_id = 1;
  }
  string outer_id = 2;
  map<string, string> labels = 3;
}
message Second {
  string leaked = 1;
}
`
		got := protobufStructure(proto)
		if got.Namespace != "acme.orders" || got.Name != "Outer" {
			t.Fatalf("Outer header = %+v", got)
		}
		for _, f := range got.Fields {
			if f == "leaked" {
				t.Fatalf("second message field leaked into Outer: %v", got.Fields)
			}
		}
		if len(got.Fields) < 2 {
			t.Fatalf("expected fields from Outer, got %v", got.Fields)
		}
	})

	t.Run("messageBody_edge_cases", func(t *testing.T) {
		if got := messageBody("no braces here"); got != "" {
			t.Errorf("messageBody(no braces) = %q, want empty", got)
		}
		if got := messageBody("{ unclosed { inner }"); got != " unclosed { inner }" {
			t.Errorf("messageBody(unclosed) = %q", got)
		}
		if got := messageBody("{ a { b } c } trailing"); got != " a { b } c " {
			t.Errorf("messageBody(balanced) = %q", got)
		}
	})
}
