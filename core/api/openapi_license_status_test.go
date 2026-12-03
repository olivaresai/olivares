// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// The license card (GET /v1/console/license) sends the activation and the instance lease
// renewal fields, and the published schema names them, each one a JSON field the Go type really
// sends: a client generated from the spec reads them, and a rename on either side fails here.
func TestOpenAPILicenseStatusNamesTheActivationAndRenewalFields(t *testing.T) {
	schemas := api.OpenAPIDocument()["components"].(map[string]any)["schemas"].(map[string]any)
	props, ok := schemas["LicenseStatus"].(map[string]any)["properties"].(map[string]any)
	if !ok {
		t.Fatal("LicenseStatus has no properties")
	}
	sent := map[string]bool{}
	typ := reflect.TypeOf(api.LicenseStatus{})
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		sent[name] = true
	}
	for _, want := range []struct {
		name, typ, format string
		enum              []any
	}{
		{"activation", "string", "", []any{"not_activated"}},
		{"activation_command", "string", "", nil},
		{"renewal", "string", "", []any{"failing", "refused", "not_renewed"}},
		{"renewal_warning", "string", "", nil},
		{"instance_lease_until", "string", "date-time", nil},
	} {
		got, ok := props[want.name].(map[string]any)
		if !ok {
			t.Errorf("LicenseStatus has no %q property", want.name)
			continue
		}
		if !sent[want.name] {
			t.Errorf("%q is in the schema but api.LicenseStatus has no such JSON field", want.name)
		}
		format, _ := got["format"].(string)
		enum, _ := got["enum"].([]any)
		if got["type"] != want.typ || format != want.format || !reflect.DeepEqual(enum, want.enum) {
			t.Errorf("%q = %v; want type %s, format %q, enum %v", want.name, got, want.typ, want.format, want.enum)
		}
		if desc, _ := got["description"].(string); desc == "" {
			t.Errorf("%q has no description", want.name)
		}
	}
}

// C21a row 11: a Community build lists the four business families and says which the license
// holds, from LicenseStatus.addons (the family ids of the add-on grants of a verified license).
func TestOpenAPILicenseStatusNamesTheAddonFamilies(t *testing.T) {
	schemas := api.OpenAPIDocument()["components"].(map[string]any)["schemas"].(map[string]any)
	props := schemas["LicenseStatus"].(map[string]any)["properties"].(map[string]any)
	addons, ok := props["addons"].(map[string]any)
	if !ok {
		t.Fatal("LicenseStatus has no addons property")
	}
	if addons["type"] != "array" {
		t.Errorf("addons type = %v; want array", addons["type"])
	}
	items, _ := addons["items"].(map[string]any)
	if items["type"] != "string" || !reflect.DeepEqual(items["enum"], []any{"regulated", "ai-runtime-security", "compliance-packs", "identity-scale"}) {
		t.Errorf("addons items = %v; want the four family ids", items)
	}
	if desc, _ := addons["description"].(string); desc == "" {
		t.Error("addons has no description")
	}
	sent := false
	typ := reflect.TypeOf(api.LicenseStatus{})
	for i := 0; i < typ.NumField(); i++ {
		if name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); name == "addons" {
			sent = true
		}
	}
	if !sent {
		t.Error("addons is in the schema but api.LicenseStatus has no such JSON field")
	}
}

// A license is active on one server at a time and nothing counts servers (EDITIONS.md rule 6, F8):
// the license card reads active_on_this_server, a boolean, while an instance lease runs here. The
// schema and the Go type name it the same way, and neither carries a count of instances.
func TestOpenAPILicenseStatusSaysActiveOnThisServerAndCountsNoInstances(t *testing.T) {
	schemas := api.OpenAPIDocument()["components"].(map[string]any)["schemas"].(map[string]any)
	props := schemas["LicenseStatus"].(map[string]any)["properties"].(map[string]any)
	if _, ok := props["instances"]; ok {
		t.Error("LicenseStatus still names instances: a count of the servers a license runs on")
	}
	here, ok := props["active_on_this_server"].(map[string]any)
	if !ok {
		t.Fatal("LicenseStatus has no active_on_this_server property")
	}
	if got := here["type"]; got != "boolean" {
		t.Errorf("active_on_this_server type = %v; want boolean", got)
	}
	if desc, _ := here["description"].(string); desc == "" {
		t.Error("active_on_this_server has no description")
	}
	sent := map[string]bool{}
	typ := reflect.TypeOf(api.LicenseStatus{})
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		sent[name] = true
	}
	if !sent["active_on_this_server"] {
		t.Error("active_on_this_server is in the schema but api.LicenseStatus has no such JSON field")
	}
	if sent["instances"] {
		t.Error("api.LicenseStatus still sends instances")
	}
}
