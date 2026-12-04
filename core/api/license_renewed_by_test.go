// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// fileRenewedLicense is the display of a valid license nothing on this server renews.
type fileRenewedLicense struct{ stubLicenseService }

func (fileRenewedLicense) LicenseDisplay() api.LicenseDisplayInfo {
	return api.LicenseDisplayInfo{Status: "valid", LicensedEdition: "business", RenewedBy: "file"}
}

// A license renewed by file: the console banner every administrator sees reads
// server-info, so server-info's license object says how the next term reaches this server.
func TestServerInfoSaysHowTheLicenceIsRenewed(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) { o.License = fileRenewedLicense{} })
	r := h.do("GET", "/v1/server-info", "", nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("server-info = %d %s", r.code, r.raw)
	}
	lic, _ := r.body["license"].(map[string]any)
	if lic["renewed_by"] != "file" {
		t.Fatalf("server-info license = %v, want renewed_by file", lic)
	}

	h = newHarnessOpts(t, func(o *api.Options) { o.License = businessLicense{} })
	r = h.do("GET", "/v1/server-info", "", nil, nil)
	lic, _ = r.body["license"].(map[string]any)
	if _, ok := lic["renewed_by"]; ok {
		t.Fatalf("server-info license = %v, want no renewed_by when the engine says nothing", lic)
	}
}

// The published schema names renewed_by on both answers and renewal_note on the license card's,
// each a JSON field the Go type really sends.
func TestOpenAPINamesRenewedBy(t *testing.T) {
	schemas := api.OpenAPIDocument()["components"].(map[string]any)["schemas"].(map[string]any)
	props := schemas["LicenseStatus"].(map[string]any)["properties"].(map[string]any)
	sent := map[string]bool{}
	typ := reflect.TypeOf(api.LicenseStatus{})
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		sent[name] = true
	}
	renewedBy, ok := props["renewed_by"].(map[string]any)
	if !ok || !sent["renewed_by"] || renewedBy["type"] != "string" ||
		!reflect.DeepEqual(renewedBy["enum"], []any{"service", "file"}) || renewedBy["description"] == "" {
		t.Fatalf("LicenseStatus renewed_by = %v (sent %v); want a described string enum service|file", renewedBy, sent["renewed_by"])
	}
	note, ok := props["renewal_note"].(map[string]any)
	if !ok || !sent["renewal_note"] || note["type"] != "string" || note["description"] == "" {
		t.Fatalf("LicenseStatus renewal_note = %v (sent %v); want a described string", note, sent["renewal_note"])
	}

	serverInfo := schemas["ServerInfo"].(map[string]any)["properties"].(map[string]any)
	licProps := serverInfo["license"].(map[string]any)["properties"].(map[string]any)
	if got, ok := licProps["renewed_by"].(map[string]any); !ok || !reflect.DeepEqual(got["enum"], []any{"service", "file"}) {
		t.Fatalf("server-info license renewed_by = %v; want the same enum", licProps["renewed_by"])
	}
}
