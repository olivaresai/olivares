// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// netfolderKind is one registered network folder (NFSv4 export or SMB/CIFS share) on the host.
// The table is registered in every edition so an in-place upgrade or license lapse preserves
// stored metadata and lets administrators read and remove stored folders below Engineer.
// SMB passwords are NEVER stored in this table.
const netfolderKind model.Kind = "sessions.network_folder"

// netfolderTable is the physical table for registered network folders.
const netfolderTable = "sessions_network_folder"

// sessions.network_folder columns. No column holds SMB passwords, tokens, or file content.
const (
	colNFName          = "name"
	colNFProtocol      = "protocol"
	colNFSource        = "source"
	colNFMountPoint    = "mount_point"
	colNFWorkspaceRef  = "workspace_ref"
	colNFMountMode     = "mount_mode"
	colNFMountOptions  = "mount_options"
	colNFSMBUsername   = "smb_username"
	colNFOwnerUserID   = "owner_user_id"
	colNFIncludeBackup = "include_backup"
	colNFCreatedBy     = "created_by"
)

// Supported network folder protocols.
const (
	netfolderProtoNFS4 = "nfs4"
	netfolderProtoCIFS = "cifs"
)

// defaultNetfolderMountRoot is where host network-folder mount points live by default.
const defaultNetfolderMountRoot = "/srv/olivares/mnt"

// registerNetfolderSchema declares the network folder registry entity. The engine creates
// the table, injects the base columns (id/tenant_id/created_at/updated_at/version), and
// attaches tenant isolation guards. Called from RegisterSchema (schema.go).
func (m *Module) registerNetfolderSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  netfolderKind,
		Table: netfolderTable,
		Fields: []model.FieldSpec{
			{Name: colNFName, Kind: model.KindText, Principal: model.None("validated lower-case alphanumeric network folder name, never an account: netfolder_api.go:149-154, netfolder_api.go:747")},
			{Name: colNFProtocol, Kind: model.KindText, Principal: model.None("network folder mount protocol, a closed set (nfs4 or cifs): netfolder_schema.go:38-39, netfolder_api.go:763")},
			{Name: colNFSource, Kind: model.KindText, Principal: model.None("validated mount source (server:/export or //server/share), never an account: netfolder_api.go:159-194, netfolder_api.go:764")},
			{Name: colNFMountPoint, Kind: model.KindText, Principal: model.None("canonical host mount directory path under the network-folder mount root: netfolder_api.go:199-220, netfolder_api.go:765")},
			{Name: colNFWorkspaceRef, Kind: model.KindText, Nullable: true, Principal: model.None("linked sessions.workspace opaque workspace_ref, never an account: netfolder_api.go:447, netfolder_api.go:766")},
			{Name: colNFMountMode, Kind: model.KindText, Principal: model.None("folder mount mode, a closed set (rw, ro, write_no_delete): workspace_schema.go:60-62, netfolder_api.go:767")},
			{Name: colNFMountOptions, Kind: model.KindText, Nullable: true, Principal: model.None("validated non-secret mount options allowlist, never credentials or an account: netfolder_api.go:226-254, netfolder_api.go:768")},
			{Name: colNFSMBUsername, Kind: model.KindText, Nullable: true, Principal: model.None("non-secret SMB login display hint on the file server, never an Olivares account or password: netfolder_api.go:356-358, netfolder_api.go:769")},
			{Name: colNFOwnerUserID, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
			{Name: colNFIncludeBackup, Kind: model.KindBool},
			{Name: colNFCreatedBy, Kind: model.KindText, Principal: pdeclActorRef},
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "sessions_network_folder_name_uniq",
				Columns: []string{model.ColTenantID, colNFName},
				Unique:  true,
			},
			{
				Name:    "sessions_network_folder_ws_idx",
				Columns: []string{model.ColTenantID, colNFWorkspaceRef},
			},
		},
	})
}
