// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// durable tool pins. The enterprise verifier keeps pins in memory, which
// meant a restart cleared every pin and the next tools/list re-legitimated a
// rug-pull through compatibility TOFU. This file gives pins a tenant-scoped
// table in the engine store (the data belongs to the tenant) behind the
// connector's ToolPinPersistence seam. The community build registers the schema
// (deterministic across editions) but binds no verifier, so nothing writes:
// enforcement remains enterprise-only and the licensing posture is unchanged.

// toolPinKind is the entity kind and is a model.Kind; everything below is a plain
// name. They were one const group, where a single explicit type on the first line
// reads as though it governed the rest (SA9004) — it does not, since each line has
// its own value, so the names were already untyped strings. Splitting the groups
// states that on purpose instead of leaving it to be inferred, and changes no type.
const toolPinKind model.Kind = "mcp.tool_pin"

const (
	toolPinTable = "mcp_tool_pins"

	colTPTool        = "tool"
	colTPFingerprint = "fingerprint"
	colTPPinnedAt    = "pinned_at"
	colTPPinCount    = "pin_count"
	colTPDriftFp     = "drift_fingerprint"
	colTPDriftAt     = "drift_at"
)

// pdeclToolPinDigest is why no reader resolves a pinned or drifted tool
// fingerprint to a principal: it is a SHA-256 of the tool definition.
var pdeclToolPinDigest = model.None("a SHA-256 of the tool definition: connectors/mcp/toolpin.go:74")

// registerToolPinSchema declares the tool-pin entity. Called from the boot's
// composite schema registrar alongside the module fan-out.
func registerToolPinSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  toolPinKind,
		Table: toolPinTable,
		Fields: []model.FieldSpec{
			{Name: colTPTool, Kind: model.KindText, Indexed: true,
				Principal: model.None("the name of the pinned MCP tool: connectors/mcp/toolpin.go:205, connectors/mcp/toolpin.go:239")},
			{Name: colTPFingerprint, Kind: model.KindText, Principal: pdeclToolPinDigest},
			{Name: colTPPinnedAt, Kind: model.KindTimestamp},
			// The pin's UpdatedAt maps to the engine-stamped base updated_at:
			// the row is only ever written when the pin changes, so the two
			// instants are the same event.
			{Name: colTPPinCount, Kind: model.KindInt},
			{Name: colTPDriftFp, Kind: model.KindText, Nullable: true, Principal: pdeclToolPinDigest},
			{Name: colTPDriftAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "mcp_tool_pin_uniq",
			Columns: []string{model.ColTenantID, colTPTool},
			Unique:  true,
		}},
	})
}
