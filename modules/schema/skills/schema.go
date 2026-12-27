// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package skills declares the skills catalog tables for both editions. The
// Community export withholds modules/skills; its registry placeholder delegates
// schema registration here, as does the skills module itself.
package skills

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	PackKind       model.Kind = "skills.pack"
	RevisionKind   model.Kind = "skills.revision"
	ReceiptKind    model.Kind = "skills.import_receipt"
	AssignmentKind model.Kind = "skills.assignment"
	ProposalKind   model.Kind = "skills.proposal"
	ProposalTable             = "skills_proposal"
)

// The columns that say what an assignment's skills are given to.
const (
	ColTargetKind = "target_kind"
	ColTargetID   = "target_id"
	// TargetUser is the kind of a person of the organization.
	TargetUser = "user"
)

// PdeclAssignmentTarget declares what an assignment names: a person when its kind is
// user, whose sessions then receive its skills, and never an account otherwise. A group of
// people is not one: whoever leaves it, or the organization, stops receiving its skills.
var PdeclAssignmentTarget = model.KindRef(ColTargetKind, model.ClassAuthority)

type packShape struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	State            string `json:"state"`
	LatestRevisionID string `json:"latest_revision_id"`
	LatestRevision   int64  `json:"latest_revision"`
	Version          int64  `json:"version"`
	CreatedBy        string `json:"created_by"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
}

type sourceShape struct {
	Kind                string `json:"kind"`
	Origin              string `json:"origin,omitempty"`
	RequestedRef        string `json:"requested_ref,omitempty"`
	Subdir              string `json:"subdir,omitempty"`
	ResolvedCommit      string `json:"resolved_commit,omitempty"`
	RegistrationVersion int64  `json:"registration_version,omitempty"`
	SourceDigest        string `json:"source_digest"`
	PublisherVerified   bool   `json:"publisher_verified"`
}

type fileEntryShape struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	Digest string `json:"sha256"`
}

type memberShape struct {
	Kind          string            `json:"kind,omitempty"`
	Name          string            `json:"name"`
	Directory     string            `json:"directory"`
	Description   string            `json:"description"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	SkillDigest   string            `json:"skill_digest"`
	ContentDigest string            `json:"content_digest"`
	Extensions    []string          `json:"unsupported_extensions"`
	Scripts       []string          `json:"scripts"`
	Active        []string          `json:"active_content,omitempty"`
}

type revisionShape struct {
	ID             string           `json:"id"`
	PackID         string           `json:"pack_id"`
	Number         int64            `json:"number"`
	Source         sourceShape      `json:"source"`
	ManifestDigest string           `json:"manifest_digest"`
	Manifest       []fileEntryShape `json:"manifest"`
	Members        []memberShape    `json:"members"`
	Validator      string           `json:"validator"`
	ActiveRules    int              `json:"active_rules,omitempty"`
	CreatedBy      string           `json:"created_by"`
	CreatedAt      string           `json:"created_at"`
}

type proposalFileShape struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
}

type proposalPayloadShape struct {
	Name      string              `json:"name"`
	Rationale string              `json:"rationale,omitempty"`
	Files     []proposalFileShape `json:"files"`
}

type proposalFindingShape struct {
	Code       string   `json:"code"`
	Severity   string   `json:"severity"`
	Verdict    string   `json:"verdict"`
	Path       string   `json:"path,omitempty"`
	Summary    string   `json:"summary"`
	DetailHash string   `json:"detail_hash,omitempty"`
	OWASP      []string `json:"owasp,omitempty"`
}

// Register declares the skills catalog entities and their workspace lineage.
func Register(reg store.ExtensionRegistry) error {
	none := model.None("catalog identifiers, bounded labels and content hashes are rendered or compared, never resolved to a principal: catalog.go:140, assignment.go:115")
	actor := model.Ref(model.EncodeUserRef, model.ClassEvidence)
	text := model.Scan(model.ClassThirdPartyText)
	revision := model.Nested(revisionShape{}, model.ClassEvidence,
		model.Leaf("id", none), model.Leaf("pack_id", none), model.Leaf("source.kind", none), model.Leaf("source.origin", text), model.Leaf("source.requested_ref", none), model.Leaf("source.subdir", text), model.Leaf("source.resolved_commit", none), model.Leaf("source.source_digest", none),
		model.Leaf("manifest_digest", none), model.Leaf("manifest[].path", text), model.Leaf("manifest[].sha256", none),
		model.Leaf("members[].kind", none), model.Leaf("members[].name", text), model.Leaf("members[].directory", text), model.Leaf("members[].description", text), model.Leaf("members[].license", text), model.Leaf("members[].compatibility", text), model.Leaf("members[].metadata{}", text), model.Leaf("members[].metadata{key}", text), model.Leaf("members[].skill_digest", none), model.Leaf("members[].content_digest", none), model.Leaf("members[].unsupported_extensions[]", text), model.Leaf("members[].scripts[]", text), model.Leaf("members[].active_content[]", text),
		model.Leaf("validator", none), model.Leaf("created_by", actor), model.Leaf("created_at", none))
	pack := model.Nested(packShape{}, model.ClassEvidence, model.Leaf("id", none), model.Leaf("name", text), model.Leaf("state", none), model.Leaf("latest_revision_id", none), model.Leaf("created_by", actor), model.Leaf("created_at", none), model.Leaf("updated_at", none))
	proposalNone := model.None("proposal scan metadata, digests, verdicts and state labels are compared or rendered, never resolved to a principal: core/proposalscan/scan.go:88")
	proposalPayload := model.Nested(proposalPayloadShape{}, model.ClassEvidence,
		model.Leaf("name", text), model.Leaf("rationale", text),
		model.Leaf("files[].path", text), model.Leaf("files[].content", text), model.Leaf("files[].sha256", proposalNone))
	proposalFindings := model.Nested([]proposalFindingShape{}, model.ClassEvidence,
		model.Leaf("[].code", proposalNone), model.Leaf("[].severity", proposalNone), model.Leaf("[].verdict", proposalNone),
		model.Leaf("[].path", text), model.Leaf("[].summary", text), model.Leaf("[].detail_hash", proposalNone),
		model.Leaf("[].owasp[]", proposalNone))
	catalogLineage := model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetMeansDefault}
	for _, d := range []model.EntityDescriptor{
		{Kind: PackKind, Table: "skills_pack", WorkspaceLineage: catalogLineage, WorkspaceConfinedReadOnly: true, Fields: []model.FieldSpec{
			{Name: "workspace_id", Kind: model.KindUUID, Nullable: true, Principal: none},
			{Name: "name", Kind: model.KindText, Principal: text}, {Name: "state", Kind: model.KindText, Held: model.HeldCurrent, Principal: none}, {Name: "latest_revision_id", Kind: model.KindUUID, Held: model.HeldCurrent, Principal: none}, {Name: "latest_revision", Kind: model.KindInt, Held: model.HeldGrows}, {Name: "created_by", Kind: model.KindText, Principal: actor},
		}, Indexes: []model.IndexSpec{{Name: "name_uniq", Columns: []string{model.ColTenantID, "name"}, Unique: true}}},
		{Kind: RevisionKind, Table: "skills_revision", AppendOnly: true, WorkspaceLineage: catalogLineage, WorkspaceConfinedReadOnly: true, Fields: []model.FieldSpec{
			{Name: "workspace_id", Kind: model.KindUUID, Nullable: true, Principal: none},
			{Name: "pack_id", Kind: model.KindUUID, Indexed: true, Principal: none}, {Name: "payload", Kind: model.KindJSON, Principal: revision}, {Name: "created_by", Kind: model.KindText, Principal: actor},
		}},
		{Kind: ReceiptKind, Table: "skills_import_receipt", Fields: []model.FieldSpec{
			{Name: "key_hash", Kind: model.KindText, Principal: none}, {Name: "request_digest", Kind: model.KindText, Principal: none}, {Name: "pack_id", Kind: model.KindUUID, Principal: none}, {Name: "revision_id", Kind: model.KindUUID, Principal: none}, {Name: "pack_snapshot", Kind: model.KindJSON, Principal: pack},
		}, Indexes: []model.IndexSpec{{Name: "key_uniq", Columns: []string{model.ColTenantID, "key_hash"}, Unique: true}}},
		{Kind: AssignmentKind, Table: "skills_assignment", WorkspaceLineage: model.WorkspaceLineageSpec{Column: "workspace_id", Encoding: model.WorkspaceLineageID, Unset: model.WorkspaceUnsetHidden}, Fields: []model.FieldSpec{
			{Name: ColTargetKind, Kind: model.KindText, Principal: none}, {Name: ColTargetID, Kind: model.KindText, Principal: PdeclAssignmentTarget}, {Name: "target_version", Kind: model.KindInt},
			{Name: "workspace_id", Kind: model.KindUUID, Nullable: true, Principal: none}, {Name: "pack_id", Kind: model.KindUUID, Indexed: true, Principal: none}, {Name: "revision_id", Kind: model.KindUUID, Principal: none},
			{Name: "members", Kind: model.KindJSON, Principal: model.Nested([]string{}, model.ClassEvidence, model.Leaf("[]", text))}, {Name: "created_by", Kind: model.KindText, Principal: actor},
		}, Indexes: []model.IndexSpec{{Name: "target_pack_uniq", Columns: []string{model.ColTenantID, "target_kind", "target_id", "pack_id"}, Unique: true}}},
		{Kind: ProposalKind, Table: ProposalTable, WorkspaceLineage: catalogLineage, Fields: []model.FieldSpec{
			{Name: "workspace_id", Kind: model.KindUUID, Nullable: true, Principal: proposalNone},
			{Name: "proposer_user_id", Kind: model.KindText, Indexed: true, Principal: actor},
			{Name: "proposer_session_ref", Kind: model.KindText, Indexed: true, Principal: proposalNone},
			{Name: "target_pack_id", Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: proposalNone},
			{Name: "skill_name", Kind: model.KindText, Indexed: true, Principal: text},
			{Name: "content_sha256", Kind: model.KindText, Indexed: true, Principal: proposalNone},
			{Name: "payload_json", Kind: model.KindJSON, Principal: proposalPayload},
			{Name: "unified_diff", Kind: model.KindText, Nullable: true, Principal: text},
			{Name: "scan_verdict", Kind: model.KindText, Indexed: true, Principal: proposalNone},
			{Name: "scan_findings_json", Kind: model.KindJSON, Nullable: true, Principal: proposalFindings},
			{Name: "approval_id", Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: proposalNone},
			{Name: "state", Kind: model.KindText, Indexed: true, Principal: proposalNone},
			{Name: "decided_by", Kind: model.KindText, Nullable: true, Principal: actor},
			{Name: "decided_at", Kind: model.KindTimestamp, Nullable: true},
			{Name: "applied_revision_id", Kind: model.KindUUID, Nullable: true, Principal: proposalNone},
			{Name: "expires_at", Kind: model.KindTimestamp, Indexed: true},
			{Name: "idempotency_key", Kind: model.KindText, Nullable: true, Principal: proposalNone},
		}},
	} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}
