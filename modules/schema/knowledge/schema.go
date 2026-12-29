// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package knowledge

import (
	"embed"
	"io/fs"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Namespace is the module's store and API namespace.
const Namespace = "knowledge"

// MigrationsFS carries the module's file migrations (per-engine subdirs).
//
//go:embed migrations/postgres/*.sql migrations/sqlite/*.sql
var MigrationsFS embed.FS

// Owned entity kinds and their physical tables. All stay within the 40-char
// module-table cap: the longest, knowledge_sensitivity_label, is 27 chars.
// Every edition registers them so what an Engineer or higher server stored stays in
// the store and in a backup where the build does not carry modules/knowledge; its
// readers live in modules/knowledge, which the bare citations below name.
const (
	BaseKind            model.Kind = "knowledge.base"
	BaseTable                      = "knowledge_base"
	DocumentKind        model.Kind = "knowledge.document"
	DocumentTable                  = "knowledge_document"
	ChunkKind           model.Kind = "knowledge.chunk"
	ChunkTable                     = "knowledge_chunk"
	PromptKind          model.Kind = "knowledge.prompt"
	PromptTable                    = "knowledge_prompt"
	RevisionKind        model.Kind = "knowledge.prompt_revision"
	RevisionTable                  = "knowledge_prompt_revision"
	MemoryKind          model.Kind = "knowledge.memory"
	MemoryTable                    = "knowledge_memory"
	CtxPolicyKind       model.Kind = "knowledge.context_policy"
	CtxPolicyTable                 = "knowledge_context_policy"
	LineageKind         model.Kind = "knowledge.lineage"
	LineageTable                   = "knowledge_lineage"
	LabelKind           model.Kind = "knowledge.sensitivity_label"
	LabelTable                     = "knowledge_sensitivity_label"
	PIIScanKind         model.Kind = "knowledge.pii_scan"
	PIIScanTable                   = "knowledge_pii_scan"
	DLPRuleKind         model.Kind = "knowledge.dlp_rule"
	DLPRuleTable                   = "knowledge_dlp_rule"
	DLPEventKind        model.Kind = "knowledge.dlp_event"
	DLPEventTable                  = "knowledge_dlp_event"
	ScopedMemoryKind    model.Kind = "knowledge.memory_scoped"
	ScopedMemoryTable              = "knowledge_memory_scoped"
	SyncStateKind       model.Kind = "knowledge.sync_state"
	SyncStateTable                 = "knowledge_sync_state"
	ExtLabelKind        model.Kind = "knowledge.external_label"
	ExtLabelTable                  = "knowledge_external_label"
	DataProductKind     model.Kind = "knowledge.data_product"
	DataProductTable               = "knowledge_data_product"
	DataContractKind    model.Kind = "knowledge.data_contract"
	DataContractTable              = "knowledge_data_contract"
	DPEventKind         model.Kind = "knowledge.dp_event"
	DPEventTable                   = "knowledge_dp_event"
	MemoryProposalKind  model.Kind = "knowledge.memory_proposal"
	MemoryProposalTable            = "knowledge_memory_proposal"
	// AccessHistoryKind keeps the readers and the classification that a change replaced while a
	// legal hold covered the row. It is written once and kept by the same hold. It is not
	// declared AppendOnly: the store pins its append-only tables, so a new one would make it
	// refuse to open a database that an earlier release created.
	AccessHistoryKind  model.Kind = "knowledge.access_history"
	AccessHistoryTable string     = "knowledge_access_history"
	// GroupClearanceKind keeps the source labels an administrator clears the members of a
	// directory group for. A group is a row of governance.collection, which every sync of its
	// directory replaces, so the administrator's list is not kept there.
	GroupClearanceKind  model.Kind = "knowledge.group_clearance"
	GroupClearanceTable string     = "knowledge_group_clearance"
)

// Column names across the knowledge entities.
const (
	colName        = "name"
	colClassif     = "classification"
	colResidency   = "residency_region"
	colEmbedPolicy = "embed_policy"
	colEmbedModel  = "embed_model"
	colDim         = "dim"
	colDefaultACL  = "default_acl"
	colOwnerRef    = "owner_ref"
	colStatus      = "status"
	colDocCount    = "doc_count"
	colChunkCount  = "chunk_count"

	colKBRef          = "kb_ref"
	colSourceKind     = "source_kind"
	colSourceRef      = "source_ref"
	colSourceMode     = "source_mode"
	colSourceDocID    = "source_doc_id"
	colSourceModified = "source_modified"
	colTitle          = "title"
	colContentType    = "content_type"
	colACL            = "acl"
	colContentHash    = "content_hash"
	colRedactCount    = "redaction_count"
	colSpaceRef       = "space_ref"
	colDocChunkCnt    = "chunk_count"
	// colLastKnownACL has the readers a document had before its source could not say who reads
	// it, while its acl says that nobody does.
	colLastKnownACL = "last_known_acl"

	colDocRef     = "doc_ref"
	colChunkRef   = "chunk_ref"
	colChunkIndex = "chunk_index"
	colText       = "text"
	colEmbedding  = "embedding"
	colTokenCount = "token_count"
	colIndexed    = "indexed"

	colCurrentRev = "current_rev"
	colLatestHash = "latest_hash"

	colPromptRef    = "prompt_ref"
	colRevNum       = "rev_num"
	colLabel        = "label"
	colTemplate     = "template"
	colTemplateHash = "template_hash"
	colNote         = "note"
	colCreatedBy    = "created_by"

	colAgentRef  = "agent_ref"
	colMemKey    = "mkey"
	colContent   = "content"
	colExpiresAt = "expires_at"
	colUserRef   = "user_ref"

	colScopeKind = "scope_kind"
	colScopeRef  = "scope_ref"
	colMaxTokens = "max_tokens"
	colStrategy  = "strategy"
	colRedactReq = "redaction_required"
	colSpec      = "spec"
	colEffect    = "effect"

	colSessionRef     = "session_ref"
	colQueryHash      = "query_hash"
	colChunkRefs      = "chunk_refs"
	colSourceRefs     = "source_refs"
	colDecision       = "decision"
	colReason         = "reason"
	colEgress         = "egress"
	colEgressProvider = "egress_provider"
	colResultCount    = "result_count"
	colOccurredAt     = "occurred_at"

	colSubjectKind = "subject_kind"
	colSubjectRef  = "subject_ref"
	colClasses     = "classes"
	colMaxSeverity = "max_severity"
	colRecommended = "recommended_classification"
	colBasis       = "basis"
	colDetectorVer = "detector_version"
	colScannedAt   = "scanned_at"

	colDocsScanned   = "docs_scanned"
	colChunksScanned = "chunks_scanned"
	colDocsWithHits  = "docs_with_hits"
	colHitSummary    = "hit_summary"
	colRedactedSeen  = "redacted_markers"

	colClass  = "class"
	colAction = "action"

	colDLPAction  = "dlp_action"
	colDLPClasses = "dlp_classes"
	colChunksHeld = "chunks_withheld"
	colLineageRef = "lineage_ref"

	colSourceName     = "source_name"
	colSyncToken      = "sync_token"
	colLastSyncAt     = "last_sync_at"
	colLastSyncStatus = "last_sync_status"
	colDocsSynced     = "docs_synced"
	colDocsDeleted    = "docs_deleted"
	colACLsRefreshed  = "acls_refreshed"
	colSyncErrors     = "sync_errors"
	colSyncRetry      = "sync_retry"

	colLabels = "labels"

	colGroupRef = "group_ref"

	colDescription         = "description"
	colTags                = "tags"
	colFreshnessSLASeconds = "freshness_sla_seconds"
	colAvailabilityTarget  = "availability_target"
	colQualityScore        = "quality_score"
	colUsageCount          = "usage_count"
	colEnforcementMode     = "enforcement_mode"
	colLastIngestAt        = "last_ingest_at"
	colLastHealthAt        = "last_health_at"

	colProductRef               = "product_ref"
	colContractVersion          = "contract_version"
	colSchemaDefinition         = "schema_definition"
	colValidationMode           = "validation_mode"
	colCompletenessThreshold    = "completeness_threshold"
	colFreshnessOverrideSeconds = "freshness_override_seconds"

	colContractRef = "contract_ref"
	colEventType   = "event_type"
	colSeverity    = "severity"
	colDetails     = "details"

	colProposerUserID     = "proposer_user_id"
	colProposerSessionRef = "proposer_session_ref"
	colScopeUserRef       = "scope_user_ref"
	colScopeSessionRef    = "scope_session_ref"
	colMemoryKey          = "memory_key"
	colProposedContent    = "proposed_content"
	colContentSHA256      = "content_sha256"
	colUnifiedDiff        = "unified_diff"
	colTTLSeconds         = "ttl_seconds"
	colScanVerdict        = "scan_verdict"
	colScanFindingsJSON   = "scan_findings_json"
	colApprovalID         = "approval_id"
	colState              = "state"
	colDecidedBy          = "decided_by"
	colDecidedAt          = "decided_at"
	colAppliedMemoryID    = "applied_memory_id"
	colIdempotencyKey     = "idempotency_key"
)

type chunkRef struct {
	ChunkID     string `json:"chunk_id"`
	KBRef       string `json:"kb_ref"`
	DocRef      string `json:"doc_ref"`
	SourceKind  string `json:"source_kind"`
	SourceRef   string `json:"source_ref"`
	SourceMode  string `json:"source_mode"`
	ContentHash string `json:"content_hash"`
}

type classHit struct {
	Class    string `json:"class"`
	Rule     string `json:"rule"`
	Count    int    `json:"count"`
	Severity string `json:"severity"`
}

type memoryProposalFinding struct {
	Code       string   `json:"code"`
	Severity   string   `json:"severity"`
	Verdict    string   `json:"verdict"`
	Path       string   `json:"path,omitempty"`
	Summary    string   `json:"summary"`
	DetailHash string   `json:"detail_hash,omitempty"`
	OWASP      []string `json:"owasp,omitempty"`
}

var (
	pdeclActorEvidence = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	pdeclNoneDigest    = model.None("a hex SHA-256 digest produced by hashHex, only compared or rendered: helpers.go:187-190")
	pdeclNoneClassif   = model.None("a classification label from a closed ladder; the only comparer fails closed on any other value: vector.go:33-35, vector.go:51-61")
	pdeclNoneRegion    = model.None("a data-residency region label; readers compare it with a region pin or render it: retrieval.go:348, query.go:193, documents.go:45, lineage.go:49")
	pdeclNoneEmbedder  = model.None("the wired embedder's model ref, recorded and rendered only: kb.go:238, ingest.go:848, kb.go:72")
	pdeclNoneKBRef     = model.None("a knowledge base row id, used only as a lookup filter: documents.go:59, retrieval.go:187, discovery.go:223, external_labels.go:23, sync.go:205")
	pdeclNoneDocRef    = model.None("a knowledge document row id, used only as a lookup key: ingest.go:766, retrieval.go:199, external_labels.go:44")
	pdeclNoneProduct   = model.None("a data product row id, used only as a lookup filter: dataproduct.go:756, dataproduct.go:952")
	pdeclNoneSource    = model.None("a content source kind label: connectors/contentsource/contentsource.go:17-38, ingest.go:816")
	pdeclNoneBasis     = model.None("a scan basis from a closed set: discovery.go:42-45")
	pdeclNoneDetector  = model.None("the classifier catalog version, only rendered: ports.go:169-171, discovery.go:572")
	pdeclNoneSensClass = model.None("a sensitivity class id from the classifier catalog, compared only with DLP rule classes: ports.go:140-151, dlp.go:67-81")
	pdeclACL           = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a permission reference, matched only against the reader's resolved group refs: vector.go:63-80, retrieval.go:195, ingest.go:492, cmd/olivares/knowledgeguard.go:195-200")))
	pdeclSensClasses      = model.Nested([]string{}, model.ClassEvidence, model.Leaf("[]", pdeclNoneSensClass))
	pdeclChunkProvenance  = model.None("a chunk provenance field (row ids and source labels), recorded and rendered only: query.go:304-307, lineage.go:43-44")
	pdeclNoneMemAgent     = model.None("a caller-declared agent namespace ref, matched only for equality and used as the agent hold subject: memory.go:178, memory.go:306, memory.go:579")
	pdeclNoneMemKey       = model.None("a caller-chosen memory key, matched only for upsert and rendered: memory.go:178, memory.go:105")
	pdeclNoneMemContent   = model.None("redacted memory content, integrity-checked and returned only: memory.go:161, memory_integrity.go:189-190, memory.go:105")
	pdeclNoneMemRegion    = model.None("a data-residency region label, defaulted and rendered only: memory.go:696-699, memory.go:106")
	pdeclNoneProposalMeta = model.None("proposal scan metadata, digests, verdicts and state labels are compared or rendered, never resolved to a principal: core/proposalscan/scan.go:88")
	pdeclProposalFindings = model.Nested([]memoryProposalFinding{}, model.ClassEvidence,
		model.Leaf("[].code", pdeclNoneProposalMeta),
		model.Leaf("[].severity", pdeclNoneProposalMeta),
		model.Leaf("[].verdict", pdeclNoneProposalMeta),
		model.Leaf("[].path", model.Scan(model.ClassThirdPartyText)),
		model.Leaf("[].summary", model.Scan(model.ClassThirdPartyText)),
		model.Leaf("[].detail_hash", pdeclNoneProposalMeta),
		model.Leaf("[].owasp[]", pdeclNoneProposalMeta))
)

// Register declares the knowledge module's owned entities. The module's RegisterSchema
// and the Community placeholder call it once, at store construction, before any Scope
// exists.
func Register(reg store.ExtensionRegistry) error {
	for _, d := range []model.EntityDescriptor{
		{
			Kind:  BaseKind,
			Table: BaseTable,
			Fields: []model.FieldSpec{
				{Name: colName, Kind: model.KindText, Indexed: true, Principal: model.None("a knowledge base display name, unique per tenant, only matched and rendered: kb.go:231, kb.go:70")},
				{Name: colClassif, Kind: model.KindText, Held: model.HeldCurrent, Principal: pdeclNoneClassif},
				{Name: colResidency, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRegion},
				{Name: colEmbedPolicy, Kind: model.KindText, Principal: model.None("an embed policy from a closed set: kb.go:80-96")},
				{Name: colEmbedModel, Kind: model.KindText, Nullable: true, Principal: pdeclNoneEmbedder},
				{Name: colDim, Kind: model.KindInt},
				{Name: colDefaultACL, Kind: model.KindJSON, Nullable: true, Held: model.HeldCurrent, Principal: pdeclACL},
				{Name: colOwnerRef, Kind: model.KindText, Principal: pdeclActorEvidence},
				{Name: colStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a knowledge base status from a closed set: kb.go:36-39, kb.go:191")},
				{Name: colDocCount, Kind: model.KindInt, Held: model.HeldGrows},
				{Name: colChunkCount, Kind: model.KindInt, Held: model.HeldGrows},
			},
			Indexes: []model.IndexSpec{{
				Name: "knowledge_base_uniq", Columns: []string{model.ColTenantID, colName}, Unique: true,
			}},
		},
		{
			Kind:  DocumentKind,
			Table: DocumentTable,
			Fields: []model.FieldSpec{
				{Name: colKBRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colSourceKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSource},
				{Name: colSourceRef, Kind: model.KindText, Nullable: true, Principal: model.None("the legacy source reference, written as the source kind: ingest.go:816")},
				{Name: colSourceMode, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("a source mode from a closed set: source_mode.go:14-18, source_mode.go:41-55")},
				{Name: colSourceDocID, Kind: model.KindText, Indexed: true, Principal: model.None("the source system's natural document id, matched only for upsert and rendered: ingest.go:643, documents.go:44")},
				{Name: colTitle, Kind: model.KindText, Principal: model.None("a source document title, only rendered: documents.go:44, query.go:301")},
				{Name: colContentType, Kind: model.KindText, Principal: model.None("a MIME-like content type hint, defaulted and rendered only: ingest.go:957-962, documents.go:45")},
				{Name: colClassif, Kind: model.KindText, Indexed: true, Held: model.HeldCurrent, Principal: pdeclNoneClassif},
				{Name: colResidency, Kind: model.KindText, Principal: pdeclNoneRegion},
				{Name: colACL, Kind: model.KindJSON, Nullable: true, Held: model.HeldCurrent, Principal: pdeclACL},
				{Name: colContentHash, Kind: model.KindText, Principal: pdeclNoneDigest},
				{Name: colRedactCount, Kind: model.KindInt},
				{Name: colSpaceRef, Kind: model.KindText, Nullable: true, Principal: model.None("the source container reference, provenance only: connectors/contentsource/contentsource.go:100-103, documents.go:47")},
				{Name: colDocChunkCnt, Kind: model.KindInt},
				{Name: colStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a document status from a closed set: ingest.go:27-30, ingest.go:811-814")},
				{Name: colLastKnownACL, Kind: model.KindJSON, Nullable: true, Held: model.HeldCurrent, Principal: pdeclACL},
				// Empty for a direct upload, NULL for a document stored before sources were named here.
				{Name: colSourceName, Kind: model.KindText, Nullable: true, Indexed: true, Held: model.HeldFills, Principal: model.None("the configured name of the source that owns the document, matched only for equality: ingest.go:653, sync.go:756")},
				{Name: colSourceModified, Kind: model.KindText, Nullable: true, Held: model.HeldCurrent, Principal: model.None("the modification time the source listed, or a mark that the source has another text, compared only for equality: sync.go:757, sync.go:1085")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_document_source_uniq",
				Columns: []string{model.ColTenantID, colKBRef, colSourceKind, colSourceName, colSourceDocID},
				Unique:  true,
			}},
		},
		{
			Kind:  ChunkKind,
			Table: ChunkTable,
			Fields: []model.FieldSpec{
				{Name: colKBRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colDocRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneDocRef},
				{Name: colChunkIndex, Kind: model.KindInt},
				{Name: colText, Kind: model.KindText, Principal: model.None("redacted document content, only ranked and returned as retrieval text: query.go:286, query.go:300-302")},
				{Name: colEmbedding, Kind: model.KindBytes, Nullable: true, Held: model.HeldFills, Principal: model.None("a magic-prefixed float32 vector, only decoded for ranking: vector.go:94-120")},
				{Name: colEmbedModel, Kind: model.KindText, Nullable: true, Held: model.HeldFills, Principal: pdeclNoneEmbedder},
				{Name: colDim, Kind: model.KindInt, Held: model.HeldFills},
				{Name: colTokenCount, Kind: model.KindInt},
				{Name: colContentHash, Kind: model.KindText, Principal: pdeclNoneDigest},
				{Name: colClassif, Kind: model.KindText, Indexed: true, Held: model.HeldCurrent, Principal: pdeclNoneClassif},
				{Name: colACL, Kind: model.KindJSON, Nullable: true, Held: model.HeldCurrent, Principal: pdeclACL},
				{Name: colIndexed, Kind: model.KindBool, Indexed: true, Held: model.HeldFills},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_chunk_uniq",
				Columns: []string{model.ColTenantID, colDocRef, colChunkIndex},
				Unique:  true,
			}},
		},
		{
			Kind:  PromptKind,
			Table: PromptTable,
			Fields: []model.FieldSpec{
				{Name: colName, Kind: model.KindText, Indexed: true, Principal: model.None("a prompt name, unique per tenant, only matched and rendered: prompt.go:115, prompt.go:67")},
				{Name: colCurrentRev, Kind: model.KindInt},
				{Name: colLatestHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
				{Name: colOwnerRef, Kind: model.KindText, Principal: pdeclActorEvidence},
				{Name: colStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a prompt status from a closed set: prompt.go:21-24, prompt.go:122")},
			},
			Indexes: []model.IndexSpec{{
				Name: "knowledge_prompt_uniq", Columns: []string{model.ColTenantID, colName}, Unique: true,
			}},
		},
		{
			Kind:       RevisionKind,
			Table:      RevisionTable,
			AppendOnly: true,
			Fields: []model.FieldSpec{
				{Name: colPromptRef, Kind: model.KindUUID, Indexed: true, Principal: model.None("a prompt row id, written and rendered only: prompt.go:210, prompt.go:74")},
				{Name: colRevNum, Kind: model.KindInt, Indexed: true},
				{Name: colLabel, Kind: model.KindText, Nullable: true, Principal: model.None("an operator revision tag, only rendered: prompt.go:74")},
				{Name: colTemplate, Kind: model.KindText, Principal: model.None("a redacted prompt template, only returned: prompt.go:89, prompt.go:75")},
				{Name: colTemplateHash, Kind: model.KindText, Principal: pdeclNoneDigest},
				{Name: colNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator revision prose, only rendered: prompt.go:75")},
				{Name: colCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_prompt_revision_uniq",
				Columns: []string{model.ColTenantID, colPromptRef, colRevNum},
				Unique:  true,
			}},
		},
		{
			Kind:  MemoryKind,
			Table: MemoryTable,
			Fields: []model.FieldSpec{
				{Name: colAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMemAgent},
				{Name: colMemKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMemKey},
				{Name: colContent, Kind: model.KindText, Principal: pdeclNoneMemContent},
				{Name: colContentHash, Kind: model.KindText, Principal: pdeclNoneDigest},
				{Name: colClassif, Kind: model.KindText, Principal: pdeclNoneClassif},
				{Name: colResidency, Kind: model.KindText, Principal: pdeclNoneMemRegion},
				{Name: colExpiresAt, Kind: model.KindTimestamp, Nullable: true, Indexed: true},
				{Name: colCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_memory_uniq",
				Columns: []string{model.ColTenantID, colAgentRef, colMemKey},
				Unique:  true,
			}},
		},
		{
			Kind:  ScopedMemoryKind,
			Table: ScopedMemoryTable,
			Fields: []model.FieldSpec{
				{Name: colAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMemAgent},
				{Name: colUserRef, Kind: model.KindText, Indexed: true, Principal: model.Scan(model.ClassEvidence)},
				{Name: colSessionRef, Kind: model.KindText, Indexed: true, Principal: model.None("a caller-declared session namespace ref, matched only for equality and used as the session hold subject: memory_integrity.go:124-125, memory.go:583")},
				{Name: colMemKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMemKey},
				{Name: colContent, Kind: model.KindText, Principal: pdeclNoneMemContent},
				{Name: colContentHash, Kind: model.KindText, Principal: pdeclNoneDigest},
				{Name: colClassif, Kind: model.KindText, Principal: pdeclNoneClassif},
				{Name: colResidency, Kind: model.KindText, Principal: pdeclNoneMemRegion},
				{Name: colExpiresAt, Kind: model.KindTimestamp, Nullable: true, Indexed: true},
				{Name: colCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_memory_scoped_uniq",
				Columns: []string{model.ColTenantID, colAgentRef, colUserRef, colSessionRef, colMemKey},
				Unique:  true,
			}},
		},
		{
			Kind:  CtxPolicyKind,
			Table: CtxPolicyTable,
			Fields: []model.FieldSpec{
				{Name: colScopeKind, Kind: model.KindText, Indexed: true, Principal: model.None("a policy scope kind from a closed set: context.go:49-52, context.go:103")},
				{Name: colScopeRef, Kind: model.KindText, Indexed: true, Principal: model.KindRef(colScopeKind, model.ClassRestrict)},
				{Name: colMaxTokens, Kind: model.KindInt},
				{Name: colStrategy, Kind: model.KindText, Principal: model.None("a compaction strategy from a closed set: context.go:118-123")},
				{Name: colRedactReq, Kind: model.KindBool},
				{Name: colSpec, Kind: model.KindJSON, Nullable: true, Principal: model.None("a free-form policy document; the resolver reads only excluded_sources as source names and otherwise renders it: context.go:309-310, context.go:444-470, context.go:87-88")},
				{Name: colEffect, Kind: model.KindText, Nullable: true, Principal: model.None("a policy effect from a closed set: context.go:111-117, context.go:376-381")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_context_policy_uniq",
				Columns: []string{model.ColTenantID, colScopeKind, colScopeRef},
				Unique:  true,
			}},
		},
		{
			Kind:       LineageKind,
			Table:      LineageTable,
			AppendOnly: true,
			Fields: []model.FieldSpec{
				{Name: colKBRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colAgentRef, Kind: model.KindText, Indexed: true, Principal: model.None("the authenticated agent's identity ref, recorded and used only as a filter: query.go:128, retrieval.go:292, lineage.go:65")},
				{Name: colSessionRef, Kind: model.KindText, Nullable: true, Principal: model.None("a caller-declared session ref, recorded and rendered only: retrieval.go:292, lineage.go:48")},
				{Name: colQueryHash, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDigest},
				{Name: colChunkRefs, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]chunkRef{}, model.ClassEvidence,
					model.Leaf("[].chunk_id", pdeclChunkProvenance),
					model.Leaf("[].kb_ref", pdeclChunkProvenance),
					model.Leaf("[].doc_ref", pdeclChunkProvenance),
					model.Leaf("[].source_kind", pdeclChunkProvenance),
					model.Leaf("[].source_ref", pdeclChunkProvenance),
					model.Leaf("[].source_mode", pdeclChunkProvenance),
					model.Leaf("[].content_hash", pdeclNoneDigest))},
				{Name: colSourceRefs, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
					model.Leaf("[]", model.None("a knowledge document row id, recorded and rendered only: query.go:308, query.go:367, lineage.go:49")))},
				{Name: colResidency, Kind: model.KindText, Principal: pdeclNoneRegion},
				{Name: colDecision, Kind: model.KindText, Indexed: true, Principal: model.None("a retrieval decision from a closed set: retrieval.go:24-25")},
				{Name: colReason, Kind: model.KindText, Nullable: true, Principal: model.None("a generated decision reason, only rendered: query.go:315-354, lineage.go:50")},
				{Name: colEgress, Kind: model.KindBool},
				{Name: colEgressProvider, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
				{Name: colResultCount, Kind: model.KindInt},
				{Name: colOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			},
		},
		{
			Kind:  LabelKind,
			Table: LabelTable,
			Fields: []model.FieldSpec{
				{Name: colSubjectKind, Kind: model.KindText, Indexed: true, Principal: model.None("a label subject kind from a closed set: discovery.go:36-39, discovery.go:288-291")},
				{Name: colSubjectRef, Kind: model.KindText, Indexed: true, Principal: model.None("a document row id or a source document path, matched only for upsert and lookup: discovery.go:37-38, discovery.go:184, discovery.go:233")},
				{Name: colKBRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colClasses, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]classHit{}, model.ClassEvidence,
					model.Leaf("[].class", pdeclNoneSensClass),
					model.Leaf("[].rule", model.None("a named classifier rule, only rendered: ports.go:140-151, discovery.go:570")),
					model.Leaf("[].severity", model.None("a rule severity, only ranked: discovery.go:138-147")))},
				{Name: colMaxSeverity, Kind: model.KindText, Nullable: true, Principal: model.None("a severity label, only ranked and rendered: discovery.go:138-147, discovery.go:570")},
				{Name: colRecommended, Kind: model.KindText, Nullable: true, Principal: model.None("an advisory classification from a closed set: discovery.go:154-165")},
				{Name: colBasis, Kind: model.KindText, Principal: pdeclNoneBasis},
				{Name: colContentHash, Kind: model.KindText, Principal: pdeclNoneDigest},
				{Name: colDetectorVer, Kind: model.KindText, Principal: pdeclNoneDetector},
				{Name: colScannedAt, Kind: model.KindTimestamp},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_sensitivity_label_uniq",
				Columns: []string{model.ColTenantID, colSubjectKind, colSubjectRef},
				Unique:  true,
			}},
		},
		{
			Kind:       PIIScanKind,
			Table:      PIIScanTable,
			AppendOnly: true,
			Fields: []model.FieldSpec{
				{Name: colScopeKind, Kind: model.KindText, Indexed: true, Principal: model.None("a scan scope kind from a closed set: discovery.go:48-51")},
				{Name: colScopeRef, Kind: model.KindText, Indexed: true, Principal: model.None("a knowledge base id or a registered source name: discovery.go:462, discovery.go:519")},
				{Name: colBasis, Kind: model.KindText, Principal: pdeclNoneBasis},
				{Name: colDocsScanned, Kind: model.KindInt},
				{Name: colChunksScanned, Kind: model.KindInt},
				{Name: colDocsWithHits, Kind: model.KindInt},
				{Name: colHitSummary, Kind: model.KindJSON, Nullable: true, Principal: model.Nested(map[string]int{}, model.ClassEvidence,
					model.Leaf("{key}", pdeclNoneSensClass))},
				{Name: colRedactedSeen, Kind: model.KindInt},
				{Name: colDetectorVer, Kind: model.KindText, Principal: pdeclNoneDetector},
				{Name: colOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			},
		},
		{
			Kind:  DLPRuleKind,
			Table: DLPRuleTable,
			Fields: []model.FieldSpec{
				{Name: colClass, Kind: model.KindText, Indexed: true, Principal: model.None("a sensitivity class id or a reserved class, compared only with label classes: dlp.go:42-47, dlp.go:67-81")},
				{Name: colAction, Kind: model.KindText, Principal: model.None("a DLP action from a closed set: dlp.go:205-208")},
				{Name: colNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator rule prose, only rendered: dlp.go:163")},
				{Name: colCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			},
			Indexes: []model.IndexSpec{{
				Name: "knowledge_dlp_rule_uniq", Columns: []string{model.ColTenantID, colClass}, Unique: true,
			}},
		},
		{
			Kind:       DLPEventKind,
			Table:      DLPEventTable,
			AppendOnly: true,
			Fields: []model.FieldSpec{
				{Name: colKBRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colDLPAction, Kind: model.KindText, Indexed: true, Principal: model.None("a DLP event action from a closed set: dlp.go:50-53")},
				{Name: colDLPClasses, Kind: model.KindJSON, Nullable: true, Principal: pdeclSensClasses},
				{Name: colChunksHeld, Kind: model.KindInt},
				{Name: colAgentRef, Kind: model.KindText, Nullable: true, Principal: model.None("the retrieving agent's identity ref copied from its lineage row, written only: dlp.go:124, retrieval.go:306-307")},
				{Name: colLineageRef, Kind: model.KindText, Nullable: true, Principal: model.None("a lineage row id, written only: dlp.go:124, retrieval.go:306-307")},
				{Name: colReason, Kind: model.KindText, Nullable: true, Principal: model.None("a generated enforcement reason, written only: dlp.go:125, ingest.go:943")},
				{Name: colOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			},
		},
		{
			Kind:  SyncStateKind,
			Table: SyncStateTable,
			Fields: []model.FieldSpec{
				{Name: colKBRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colSourceName, Kind: model.KindText, Indexed: true, Principal: model.None("a registered content source name, matched only as a filter: sync.go:205, sync.go:243")},
				{Name: colSyncToken, Kind: model.KindText, Nullable: true, Principal: model.None("the source's opaque delta cursor, only handed back to the source: sync.go:499")},
				{Name: colLastSyncAt, Kind: model.KindTimestamp, Nullable: true},
				{Name: colLastSyncStatus, Kind: model.KindText, Principal: model.None("a sync status from a closed set: sync.go:33-38")},
				{Name: colDocsSynced, Kind: model.KindInt},
				{Name: colDocsDeleted, Kind: model.KindInt},
				{Name: colACLsRefreshed, Kind: model.KindInt},
				{Name: colSyncErrors, Kind: model.KindText, Nullable: true, Principal: model.None("generated sync error lines, stored only: sync.go:228-232")},
				{Name: colSyncRetry, Kind: model.KindText, Nullable: true, Principal: model.None("the ids and titles of source documents the last sync could not store, only handed back to the source: sync.go:171-175")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_sync_state_uniq",
				Columns: []string{model.ColTenantID, colKBRef, colSourceName},
				Unique:  true,
			}},
		},
		{
			Kind:  ExtLabelKind,
			Table: ExtLabelTable,
			Fields: []model.FieldSpec{
				{Name: colDocRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneDocRef},
				{Name: colKBRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colLabels, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
					model.Leaf("[]", model.None("a source sensitivity label, compared only with label clearances: external_labels.go:55-88")))},
				{Name: colSourceKind, Kind: model.KindText, Principal: pdeclNoneSource},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_external_label_uniq",
				Columns: []string{model.ColTenantID, colDocRef},
				Unique:  true,
			}},
		},
		{
			Kind:  DataProductKind,
			Table: DataProductTable,
			Fields: []model.FieldSpec{
				{Name: colName, Kind: model.KindText, Indexed: true, Principal: model.None("a data product name, unique per tenant, only matched and rendered: dataproduct.go:477, dataproduct.go:182")},
				{Name: colDescription, Kind: model.KindText, Nullable: true, Principal: model.None("operator description prose, only rendered: dataproduct.go:183")},
				{Name: colOwnerRef, Kind: model.KindText, Indexed: true, Principal: model.Scan(model.ClassEvidence)},
				{Name: colStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a data product status from a closed set: dataproduct.go:27-30, dataproduct.go:288-291")},
				{Name: colKBRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colTags, Kind: model.KindJSON, Nullable: true, Principal: model.None("free-form operator tags, only rendered: dataproduct.go:249-254, dataproduct.go:187")},
				{Name: colFreshnessSLASeconds, Kind: model.KindInt},
				{Name: colAvailabilityTarget, Kind: model.KindText, Nullable: true, Principal: model.None("an operator availability label, only rendered: dataproduct.go:189")},
				{Name: colQualityScore, Kind: model.KindInt},
				{Name: colUsageCount, Kind: model.KindInt},
				{Name: colEnforcementMode, Kind: model.KindText, Principal: model.None("an enforcement mode from a closed set: dataproduct.go:32-34, dataproduct.go:284-286")},
				{Name: colLastIngestAt, Kind: model.KindTimestamp, Nullable: true},
				{Name: colLastHealthAt, Kind: model.KindTimestamp, Nullable: true},
			},
			Indexes: []model.IndexSpec{{
				Name: "knowledge_data_product_uniq", Columns: []string{model.ColTenantID, colName}, Unique: true,
			}},
		},
		{
			Kind:  DataContractKind,
			Table: DataContractTable,
			Fields: []model.FieldSpec{
				{Name: colProductRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneProduct},
				{Name: colContractVersion, Kind: model.KindInt, Indexed: true},
				{Name: colSchemaDefinition, Kind: model.KindJSON, Nullable: true, Principal: model.None("a caller-supplied JSON Schema, used only to validate documents and rendered: dataproduct.go:1537-1545, dataproduct.go:203")},
				{Name: colValidationMode, Kind: model.KindText, Principal: model.None("a validation mode from a closed set: dataproduct.go:36-38, dataproduct.go:798-807")},
				{Name: colCompletenessThreshold, Kind: model.KindInt},
				{Name: colFreshnessOverrideSeconds, Kind: model.KindInt},
				{Name: colStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a contract status from a closed set: dataproduct.go:40-41")},
				{Name: colCreatedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
				{Name: colNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator contract prose, only rendered: dataproduct.go:209")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_data_contract_uniq",
				Columns: []string{model.ColTenantID, colProductRef, colContractVersion},
				Unique:  true,
			}},
		},
		{
			Kind:       DPEventKind,
			Table:      DPEventTable,
			AppendOnly: true,
			Fields: []model.FieldSpec{
				{Name: colProductRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneProduct},
				{Name: colContractRef, Kind: model.KindText, Nullable: true, Principal: model.None("a data contract row id, recorded and rendered only: dataproduct.go:1259, dataproduct.go:217")},
				{Name: colEventType, Kind: model.KindText, Indexed: true, Principal: model.None("an event type from a closed set: dataproduct.go:43-48")},
				{Name: colSeverity, Kind: model.KindText, Principal: model.None("a severity from a closed set: dataproduct.go:50-53")},
				{Name: colSubjectKind, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("an event subject kind fixed in code: dataproduct.go:55-57, dataproduct.go:700")},
				{Name: colSubjectRef, Kind: model.KindText, Nullable: true, Principal: model.None("a data product id, a source document id or a query digest: dataproduct.go:700, dataproduct.go:1316, dataproduct.go:1377")},
				{Name: colDetails, Kind: model.KindJSON, Nullable: true, Principal: model.None("a generated map of labels, counts and validation errors, only rendered: dataproduct.go:1263-1264, dataproduct.go:222")},
				{Name: colOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			},
		},
		{
			Kind:  MemoryProposalKind,
			Table: MemoryProposalTable,
			Fields: []model.FieldSpec{
				{Name: colProposerUserID, Kind: model.KindText, Indexed: true, Principal: pdeclActorEvidence},
				{Name: colProposerSessionRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneProposalMeta},
				{Name: colAgentRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMemAgent},
				{Name: colScopeKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneProposalMeta},
				{Name: colScopeUserRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.Scan(model.ClassEvidence)},
				{Name: colScopeSessionRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneProposalMeta},
				{Name: colMemoryKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneMemKey},
				{Name: colProposedContent, Kind: model.KindText, Principal: pdeclNoneMemContent},
				{Name: colContentSHA256, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDigest},
				{Name: colUnifiedDiff, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassThirdPartyText)},
				{Name: colClassif, Kind: model.KindText, Principal: pdeclNoneClassif},
				{Name: colTTLSeconds, Kind: model.KindInt},
				{Name: colScanVerdict, Kind: model.KindText, Indexed: true, Principal: pdeclNoneProposalMeta},
				{Name: colScanFindingsJSON, Kind: model.KindJSON, Nullable: true, Principal: pdeclProposalFindings},
				{Name: colApprovalID, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneProposalMeta},
				{Name: colState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneProposalMeta},
				{Name: colDecidedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
				{Name: colDecidedAt, Kind: model.KindTimestamp, Nullable: true},
				{Name: colAppliedMemoryID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneProposalMeta},
				{Name: colExpiresAt, Kind: model.KindTimestamp, Indexed: true},
				{Name: colIdempotencyKey, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProposalMeta},
			},
		},
		{
			Kind:  AccessHistoryKind,
			Table: AccessHistoryTable,
			Fields: []model.FieldSpec{
				{Name: colKBRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneKBRef},
				{Name: colDocRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneDocRef},
				{Name: colChunkRef, Kind: model.KindUUID, Nullable: true, Principal: model.None("a chunk row id, written only: held_access.go:82")},
				{Name: colACL, Kind: model.KindJSON, Nullable: true, Principal: pdeclACL},
				{Name: colClassif, Kind: model.KindText, Principal: pdeclNoneClassif},
				{Name: colContentHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
				{Name: colOccurredAt, Kind: model.KindTimestamp, Indexed: true},
			},
		},
		{
			Kind:  GroupClearanceKind,
			Table: GroupClearanceTable,
			Fields: []model.FieldSpec{
				{Name: colGroupRef, Kind: model.KindText, Principal: model.None("a directory group ref, a lookup key and a rendered label: label_clearances.go:115-122, label_clearances_api.go:180")},
				{Name: colLabels, Kind: model.KindJSON, Principal: model.Nested([]string{}, model.ClassEvidence,
					model.Leaf("[]", model.None("a source label a group is cleared for, compared only with the labels of documents: external_labels.go:77-95")))},
			},
			Indexes: []model.IndexSpec{{
				Name:    "knowledge_group_clearance_uniq",
				Columns: []string{model.ColTenantID, colGroupRef},
				Unique:  true,
			}},
		},
	} {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	sub, err := fs.Sub(MigrationsFS, "migrations")
	if err != nil {
		return err
	}
	return reg.Migrations(Namespace, sub)
}
