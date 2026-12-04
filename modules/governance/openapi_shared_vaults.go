// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// governanceVaultResponses is the responses object of the shared vault routes (EDITIONS X7,
// Olivares AI Business). Every build publishes what the Business build answers, so the licensed
// console reads them through the generated contract; a Community build answers each with 501
// business_required (shared_vaults_noenterprise.go).
func governanceVaultResponses(method, pattern string) (map[string]any, bool) {
	responses := api.GenericModuleResponses()
	ok := func(description string, schema map[string]any) {
		responses["200"] = oas.JSONRespSchema("An Olivares AI Business feature: "+description, schema)
	}
	switch method + " " + pattern {
	case http.MethodGet + " /vaults":
		ok("the shared vaults the caller holds a role at; the organization's owner sees every vault, with no role where it holds none",
			governanceClosedObject(oas.Obj("vaults", oas.Obj("type", "array", "items", governanceVaultDTOSchema())), "vaults"))
	case http.MethodPost + " /vaults":
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema("An Olivares AI Business feature: the new vault, its maker its owner", governanceVaultDTOSchema())
	case http.MethodGet + " /vaults/{id}/shares":
		ok("whom the vault is shared with, each share named where the caller may be told", governanceClosedObject(oas.Obj(
			"vault", oas.Obj("type", "string"),
			"name", oas.Obj("type", "string"),
			"kind", governanceSecretKindSchema(),
			"share_by", governanceVaultShareBySchema(),
			"shares", oas.Obj("type", "array", "items", governanceVaultShareDTOSchema()),
		), "vault", "name", "kind", "share_by", "shares"))
	case http.MethodPut + " /vaults/{id}/shares":
		ok("the share as stored", governanceVaultShareDTOSchema())
	case http.MethodDelete + " /vaults/{id}/shares":
		delete(responses, "200")
		responses["204"] = oas.Obj("description", "An Olivares AI Business feature: the share is ended")
	case http.MethodGet + " /vaults/{id}/candidates":
		text := oas.Obj("type", "string")
		ok("whom the caller may share the vault with, and the roles it may give", governanceClosedObject(oas.Obj(
			"vault", text,
			"roles", oas.Obj("type", "array", "items", governanceVaultRoleSchema()),
			"people", oas.Obj("type", "array", "items", governanceClosedObject(oas.Obj(
				"id", text,
				"name", text,
				"email", text,
				"active", oas.Obj("type", "boolean", "description", "False for a suspended or disabled account: a share opens nothing until it can act."),
				"department", text,
			), "id", "name", "email", "active")),
			"departments", oas.Obj("type", "array", "description", "The departments of the organization, each shared with by its own id: the share reaches every person in it or in one below it.", "items", governanceClosedObject(oas.Obj(
				"id", text,
				"name", text,
			), "id", "name")),
			"groups", oas.Obj("type", "array", "items", governanceClosedObject(oas.Obj(
				"id", text,
				"name", text,
				"department", oas.Obj("type", "string", "description", "The department the group is filed in."),
			), "id", "name")),
		), "vault", "roles", "people", "groups"))
	default:
		return nil, false
	}
	return responses, true
}

func governanceVaultRoleSchema() map[string]any {
	return oas.Obj("type", "string", "enum", oas.Enum("viewer", "editor", "owner"))
}

func governanceVaultShareBySchema() map[string]any {
	return oas.Obj("type", "string", "enum", oas.Enum("owner", "editor"))
}

// governanceSecretKindSchema is a vault's kind of secret: one that people read.
func governanceSecretKindSchema() map[string]any {
	return oas.Obj("type", "string", "description", "people_read: a secret that people read, never handed to a session.")
}

// governanceVaultDTOSchema is a vault as the vault routes answer it. role is absent for the
// organization's owner holding none at the vault.
func governanceVaultDTOSchema() map[string]any {
	return governanceClosedObject(oas.Obj(
		"id", oas.Obj("type", "string"),
		"name", oas.Obj("type", "string"),
		"kind", governanceSecretKindSchema(),
		"role", governanceVaultRoleSchema(),
		"share_by", governanceVaultShareBySchema(),
	), "id", "name", "kind", "share_by")
}

// governanceVaultShareDTOSchema is one share of a vault: whom it was given to, by name where the
// caller may be told (not for a subject outside the department the caller is confined to), the
// department it names or a group is filed in, and the role.
func governanceVaultShareDTOSchema() map[string]any {
	return governanceClosedObject(oas.Obj(
		"subject_kind", oas.Obj("type", "string", "enum", oas.Enum("user", "group", "department")),
		"subject_ref", oas.Obj("type", "string"),
		"name", oas.Obj("type", "string"),
		"department", oas.Obj("type", "string"),
		"role", governanceVaultRoleSchema(),
		"granted_by", oas.Obj("type", "string"),
	), "subject_kind", "subject_ref", "role")
}
