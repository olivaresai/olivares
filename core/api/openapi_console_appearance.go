// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import "github.com/olivaresai/olivares/core/api/oas"

// addAppearanceContracts describes the routes of the console's look (console_appearance.go) as
// a build without one serves them: who may ask, and how each refuses. What they take and answer
// is described by the build that carries the look (describeAppearance).
func addAppearanceContracts(paths, schemas map[string]any) {
	operation := func(id, summary string, security []any) map[string]any {
		responses := oas.Obj()
		for code, text := range map[string]string{
			"401": "Not signed in",
			"403": "edition_required: the running edition does not hold it. forbidden: the caller is not an administrator of the server.",
			"408": requestAbandonedDescription,
			"429": "Rate limited",
		} {
			responses[code] = oas.JSONRespSchema(text, oas.Obj("$ref", "#/components/schemas/Error"))
		}
		return oas.Obj("operationId", id, "x-stability", string(StabilityStable), "summary", summary,
			"tags", []string{"console"}, "security", security, "responses", responses)
	}
	slot := []any{oas.Param("slot", "path", "Which image of the branding.", true, oas.Obj("type", "string"))}
	for _, route := range []struct {
		path, name, what string
		parameters       []any
	}{
		{"/v1/console/styling", "ConsoleStyling", "the console's styling", nil},
		{"/v1/console/branding", "ConsoleBranding", "the organization's console branding", nil},
		{"/v1/console/branding/assets/{slot}", "ConsoleBrandingAsset", "an image of the organization's console branding", slot},
	} {
		item := oas.Obj(
			"get", operation("get"+route.name, "Read "+route.what, oaBearer()),
			"put", operation("set"+route.name, "Set "+route.what, oaBearer()),
			"delete", operation("remove"+route.name, "Remove "+route.what, oaBearer()))
		if route.parameters != nil {
			item["parameters"] = route.parameters
		}
		paths[route.path] = item
	}
	// Everyone sees the console's look, on the sign-in page too.
	public := operation("getBrandingAsset", "Read an image of the organization's console branding, as everyone sees it", []any{oas.Obj()})
	delete(public["responses"].(map[string]any), "401")
	paths["/v1/branding/assets/{slot}"] = oas.Obj("parameters", slot, "get", public)
	describeAppearance(paths, schemas)
}
