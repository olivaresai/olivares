// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// workspaceDTO is the API shape of one registered workspace. It carries no file
// content and no secret — only the operator-chosen configuration and references.
type workspaceDTO struct {
	personalRoot       string                  // allocation witness used when filtering a listing
	transferred        bool                    // the folder came to its owner from a person who left (ownership.go)
	ResourceID         model.ID                `json:"resource_id"` // Stored Resource anchor, reported so a grant or filter can name the folder; never read from a request.
	Backup             bool                    `json:"backup"`
	SetupCommand       string                  `json:"setup_command"`
	SetupCommandSHA256 string                  `json:"setup_command_sha256"`
	SetupApproval      *workspaceSetupApproval `json:"setup_approval,omitempty"`
	SetupApproved      bool                    `json:"setup_approved"`
	SetupNotice        string                  `json:"setup_notice,omitempty"`
	WorkspaceRef       string                  `json:"workspace_ref"`
	Name               string                  `json:"name,omitempty"`
	// Personal marks a person's own folder (My files), which the engine made for them and
	// which keeps its name.
	Personal          bool     `json:"personal"`
	RootPath          string   `json:"root_path"`
	MountMode         string   `json:"mount_mode"`
	ContainerTarget   string   `json:"container_target,omitempty"`
	AllowSubpaths     []string `json:"allow_subpaths,omitempty"`
	ReadOnlyFolders   []string `json:"read_only_folders"`
	MaxReadBytes      int64    `json:"max_read_bytes"`
	DataClass         string   `json:"data_class"`
	RetentionDays     int64    `json:"retention_days"`
	DLPMode           string   `json:"dlp_mode"`
	DefaultPermission string   `json:"default_permission,omitempty"`
	State             string   `json:"state"`
	CreatedAt         string   `json:"created_at,omitempty"`
	UpdatedAt         string   `json:"updated_at,omitempty"`
	// Access, OwnerName and PersonalKind are set on a listing, for the caller
	// (folder_access.go); a single folder's read leaves them out, except for a folder
	// the caller only manages, which it reads as the listing shows it. PersonalKind says
	// whose a personal folder (Personal) is: the caller's own or another person's.
	Access       string `json:"access,omitempty"`
	OwnerName    string `json:"owner_name,omitempty"`
	PersonalKind string `json:"personal_kind,omitempty"`
	// OwnerLeft marks the «My files» of a person who left the organization (removed,
	// suspended or deactivated), set where it is shown to an administrator of folders to
	// manage: hand it over or deregister it. Its content stays its owner's.
	OwnerLeft bool `json:"owner_left,omitempty"`
}

func toWorkspaceDTOForOwner(rec model.Record, owner string) (workspaceDTO, error) {
	subpaths, err := decodeSubpaths(rec)
	if err != nil {
		return workspaceDTO{}, err
	}
	folders, err := decodeWorkspaceReadOnlyFolders(rec)
	if err != nil {
		return workspaceDTO{}, err
	}
	command, approval := rec.String(colWsSetupCommand), storedSetupApproval(rec)
	rootPath := rec.String(colWsRootPath)
	name := strings.TrimSpace(rec.String(colWsName))
	if name == "" {
		name = defaultWorkspaceName(rootPath)
	}
	return workspaceDTO{
		ResourceID:         model.ID(rec.String(model.ColID)),
		Backup:             rec.IsNull(colWsBackup) || rec.Bool(colWsBackup),
		SetupCommand:       command,
		SetupCommandSHA256: sha256Hex([]byte(command)),
		SetupApproval:      approval,
		SetupApproved:      command != "" && approval.coversFor(command, owner),
		SetupNotice:        rec.String(colWsSetupNotice),
		WorkspaceRef:       rec.String(colWsRef),
		Name:               name,
		RootPath:           rootPath,
		personalRoot:       rec.String(colWsPersonalRoot),
		transferred:        rec.Bool(colWsTransferred),
		Personal:           rec.String(colWsPersonalRoot) != "",
		MountMode:          rec.String(colWsMountMode),
		ContainerTarget:    rec.String(colWsContainerTgt),
		AllowSubpaths:      subpaths,
		ReadOnlyFolders:    folders,
		MaxReadBytes:       workspaceMaxRead(rec),
		DataClass:          rec.String(colWsDataClass),
		RetentionDays:      rec.Int(colWsRetentionDays),
		DLPMode:            rec.String(colWsDLPMode),
		DefaultPermission:  rec.String(colWsDefaultPermission),
		State:              rec.String(colWsState),
		CreatedAt:          rec.String(model.ColCreatedAt),
		UpdatedAt:          rec.String(model.ColUpdatedAt),
	}, nil
}

// workspaceMaxRead returns the configured per-read cap, or the default when NULL/0.
// defaultWorkspaceName returns the folder's own basename when a registration
// omits an explicit name ("Left empty, the folder's own name."), or "" when
// the basename is absent or does not satisfy validFolderName.
func defaultWorkspaceName(rootPath string) string {
	trimmed := strings.TrimSpace(rootPath)
	if trimmed == "" {
		return ""
	}
	base := filepath.Base(filepath.Clean(trimmed))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}
	name, err := validFolderName(base)
	if err != nil {
		return ""
	}
	return name
}

func workspaceMaxRead(rec model.Record) int64 {
	if rec.IsNull(colWsMaxReadBytes) {
		return defaultMaxReadBytes
	}
	if v := rec.Int(colWsMaxReadBytes); v > 0 {
		return v
	}
	return defaultMaxReadBytes
}

// createWorkspaceRequest is the POST /workspaces body.
type createWorkspaceRequest struct {
	WorkspaceID     string   `json:"workspace_id"`
	Backup          *bool    `json:"backup"`
	Name            string   `json:"name"`
	RootPath        string   `json:"root_path"`
	MountMode       string   `json:"mount_mode"`
	ContainerTarget string   `json:"container_target"`
	AllowSubpaths   []string `json:"allow_subpaths"`
	ReadOnlyFolders []string `json:"read_only_folders"`
	MaxReadBytes    int64    `json:"max_read_bytes"`
	DataClass       string   `json:"data_class"`
	DLPMode         string   `json:"dlp_mode"`
	// Owner is the id of the person the folder belongs to, as a personal folder does: its
	// content is theirs alone. Empty registers an ordinary folder.
	Owner string `json:"owner"`
}

// moveRequest is the POST /workspaces/{ref}/files/move body.
type moveRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// fileListResponse is the paginated directory listing.
type fileListResponse struct {
	Path    string      `json:"path"`
	Entries []fileEntry `json:"entries"`
	Cursor  string      `json:"cursor,omitempty"`
	HasMore bool        `json:"has_more"`
}

// fileReadResponse is the governed read of one file. Content is UTF-8 text when the
// file is text; binary content is base64. sensitivity carries the DLP labels (never
// the matched values). Truncated marks a read clipped at the size cap.
type fileReadResponse struct {
	Path        string           `json:"path"`
	Size        int64            `json:"size"`
	Encoding    string           `json:"encoding"` // utf-8 | base64
	Content     string           `json:"content"`
	Truncated   bool             `json:"truncated,omitempty"`
	Sensitivity []SensitivityHit `json:"sensitivity,omitempty"`
	SHA256      string           `json:"sha256,omitempty"`
	// ETag is the version a replace sends back as If-Match (workspace_precondition.go);
	// a rev=HEAD read has none.
	ETag string `json:"etag,omitempty"`
}

// writeResponse confirms a write (the content is anchored by hash, never echoed).
// Sensitivity carries the DLP labels a read of the same bytes would show, never the matched values.
type writeResponse struct {
	Path        string           `json:"path"`
	Size        int64            `json:"size"`
	SHA256      string           `json:"sha256"`
	Created     bool             `json:"created"`
	Sensitivity []SensitivityHit `json:"sensitivity,omitempty"`
	ETag        string           `json:"etag,omitempty"`
}

// movedDTO is the answer of a file move: the file or folder is at its new path.
type movedDTO struct {
	Moved bool `json:"moved"`
}
