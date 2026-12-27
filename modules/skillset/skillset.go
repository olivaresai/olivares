// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package skillset holds the values and limits a session shares with the skills catalog:
// what a launch pins (Selection), the stored targets it resolves from, the files delivered
// to the tool and the skills found in a tool's own folders. The catalog itself (packs,
// imports, assignments) is modules/skills, which keeps aliases of these names; the
// sessions module and the composition read them from here, so they do not import the
// catalog to describe what a session carries.
package skillset

import (
	"io/fs"

	"github.com/olivaresai/olivares/core/model"
)

// Import and selection limits. The catalog's import validator enforces them; a session
// reads a tool's own skills folders within the same bounds.
const (
	MaxSourceBytes     = 32 << 20
	MaxExpandedBytes   = 64 << 20
	MaxFileBytes       = 8 << 20
	MaxSkillBytes      = 128 << 10
	MaxFiles           = 4096
	MaxDepth           = 16
	MaxMembers         = 128
	MaxSelectedMembers = 64
	// MaxSelectionGroups bounds the agent groups one launch names: an agent
	// belongs to few groups, and a larger list is refused, never truncated. The groups
	// of a person are bounded by MaxSelectedMembers: each one brings a skill at least.
	MaxSelectionGroups = 16
)

// Target identifies a stored native target, never a vendor conversation ID.
type Target struct {
	Kind string `json:"target_kind"`
	ID   string `json:"target_id"`
}

// StoredTarget is a Target read from its stored row, with the version and workspace the
// row held when it was read.
type StoredTarget struct {
	Target
	Version     int64
	WorkspaceID model.ID
	// Tool is the driver key every session of the target runs (a profile's, a session's
	// own) and Remote whether that session runs on a remote node: what RefuseDelivery
	// judges a pin on the target by. Tool is empty for a target sessions of any tool
	// inherit.
	Tool   string
	Remote bool
}

// Assignment is a pack revision, or some of its members, assigned to a target.
type Assignment struct {
	ID string `json:"id"`
	Target
	PackID        string   `json:"pack_id"`
	RevisionID    string   `json:"pack_revision_id"`
	Members       []string `json:"members"`
	Version       int64    `json:"version"`
	TargetVersion int64    `json:"target_version"`
	CreatedBy     string   `json:"created_by"`
}

// SelectionOrigin is the assignment, and the target version, that put a member in a
// selection.
type SelectionOrigin struct {
	Target
	TargetVersion     int64  `json:"target_version"`
	AssignmentID      string `json:"assignment_id"`
	AssignmentVersion int64  `json:"assignment_version"`
}

// SelectedMember is one pinned skill, command or agent of a selection.
type SelectedMember struct {
	Kind           string            `json:"kind,omitempty"`
	PackID         string            `json:"pack_id"`
	RevisionID     string            `json:"pack_revision_id"`
	ManifestDigest string            `json:"manifest_digest"`
	Name           string            `json:"name"`
	Directory      string            `json:"directory"`
	SkillDigest    string            `json:"skill_digest"`
	ContentDigest  string            `json:"content_digest"`
	Origins        []SelectionOrigin `json:"origins"`
	// Overrides names the skills of the same name this one replaced, from broader
	// targets: what a preview and the delivery audit show of a precedence rule.
	Overrides []SelectionOverride `json:"overrides,omitempty"`
}

// SelectionOverride is a pinned skill a narrower target's skill of the same name
// replaced, with the target that pinned it.
type SelectionOverride struct {
	Target
	PackID     string `json:"pack_id"`
	RevisionID string `json:"pack_revision_id"`
}

// Selection is the serializable immutable run/intent snapshot. The runtime
// owner persists it with admission before spawning and retains it on resume.
// Digest includes stored assignment and target versions, not just file hashes.
// No path, native discovery claim or client-asserted authority is included.
type Selection struct {
	Digest  string           `json:"digest"`
	Members []SelectedMember `json:"members"`
}

// DeliveryFile is a verified regular file relative to the native skills folder.
// The runtime writes these original bytes without interpreting or executing them.
type DeliveryFile struct {
	Kind    string
	Scoped  bool
	Imports bool
	Path    string
	Bytes   []byte
	Mode    fs.FileMode
}

// DetectedSkill describes existing native instructions without importing them.
type DetectedSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Path        string `json:"path"`
	Hash        string `json:"sha256"`
	Driver      string `json:"driver"`
	ProfileRef  string `json:"profile_ref,omitempty"`
}

// DetectedSkillParser reads one SKILL.md found in a tool's own folder as the catalog
// reads an imported one: its front matter and digest. The skills catalog supplies it to
// the scan that finds them (modules/skills ParseDetectedSkill).
type DetectedSkillParser = func(dir string, body []byte) (DetectedSkill, error)

// ImportError deliberately excludes raw source/parser/transport errors, which
// may contain secrets or terminal controls. Detail is a bounded safe path/field.
type ImportError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

func (e *ImportError) Error() string { return e.Message }
