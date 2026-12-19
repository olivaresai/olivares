// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package models holds the table declarations of the models module (Olivares AI Engineer),
// which the Community export withholds, and its account-retirement step
// over them. Both builds register the same tables: the licensed build through the module,
// which delegates here, and a Community build through the module's registry stand-in.
package models

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds.
const (
	AvailabilityKind          model.Kind = "models.availability"
	KeyRefKind                model.Kind = "models.key_ref"
	OwnedModelKind            model.Kind = "models.owned_model"
	ModelVersionKind          model.Kind = "models.model_version"
	InferenceDeploymentKind   model.Kind = "models.inference_deployment"
	FinetuneJobKind           model.Kind = "models.finetune_job"
	GPAIPostureKind           model.Kind = "models.gpai_posture"
	AdmissionPolicyKind       model.Kind = "models.admission_policy"
	ModelAdmissionKind        model.Kind = "models.model_admission"
	DatasetKind               model.Kind = "models.dataset"
	AIBOMKind                 model.Kind = "models.aibom"
	AgentAIBOMKind            model.Kind = "models.agent_aibom"
	AgentArtifactKind         model.Kind = "models.agent_artifact"
	WorkspaceResidencyKind    model.Kind = "models.workspace_residency"
	AccessTierEntitlementKind model.Kind = "models.access_tier_entitlement"
	ModelGroupKind            model.Kind = "models.model_group"
	ModelAccessKind           model.Kind = "models.model_access"
)

// Physical tables.
const (
	availabilityTable          = "models_availability"
	keyRefTable                = "models_key_ref"
	ownedModelTable            = "models_owned_model"
	modelVersionTable          = "models_model_version"
	inferenceDeploymentTable   = "models_inference_deployment"
	finetuneJobTable           = "models_finetune_job"
	gpaiPostureTable           = "models_gpai_posture"
	admissionPolicyTable       = "models_admission_policy"
	modelAdmissionTable        = "models_model_admission"
	datasetTable               = "models_dataset"
	aibomTable                 = "models_aibom"
	agentAIBOMTable            = "models_agent_aibom"
	agentArtifactTable         = "models_agent_artifact"
	workspaceResidencyTable    = "models_workspace_residency"
	accessTierEntitlementTable = "models_access_tier_entitlement"
	modelGroupTable            = "models_model_group"
	modelAccessTable           = "models_model_access"
)

// key-ref columns.
const (
	ColProviderRef  = "provider_ref"
	ColRefKind      = "ref_kind"
	ColExtID        = "ext_id"
	ColKeyName      = "name"
	ColWorkspaceRef = "workspace_ref"
	ColKeyStatus    = "status"
	ColHint         = "hint"
	ColOwnerRef     = "owner_ref"
	ColCreatedAt    = "ref_created_at"
)

// owned_model columns.
const (
	colOwnedName       = "name"
	colOwnedKind       = "model_kind"
	colOwnedBase       = "base_ref"
	colOwnedProvider   = "provider_ref"
	colOwnedVisibility = "visibility"
	colOwnedStatus     = "om_status"
	colOwnedOwner      = "owner_ref"
	colOwnedNote       = "note"
)

// model_version columns.
const (
	colVerOwned    = "owned_ref"
	colVerVersion  = "ver"
	colVerArtifact = "artifact_ref"
	colVerStatus   = "mv_status"
	colVerParent   = "parent_ref"
	colVerSource   = "source_ref"
	colVerNote     = "note"
)

// inference_deployment columns.
const (
	colDepName     = "name"
	colDepRuntime  = "runtime"
	colDepEndpoint = "endpoint_ref"
	colDepOwned    = "owned_ref"
	colDepVersion  = "version_ref"
	colDepStatus   = "dep_status"
	colDepGoverned = "governed"
	colDepNote     = "note"
	colDepType     = "deployment_type"
)

// finetune_job columns.
const (
	colJobName    = "name"
	colJobBase    = "base_ref"
	colJobDataset = "dataset_ref"
	colJobRuntime = "runtime"
	colJobStatus  = "job_status"
	colJobResult  = "result_version_ref"
	colJobStarted = "started_at"
	colJobEnded   = "ended_at"
	colJobNote    = "note"
)

// GPAI posture columns.
const (
	colGPAIProvider       = "provider_ref"
	colGPAICoP            = "cop_signatory"
	colGPAITechDocs       = "technical_docs"
	colGPAITrainData      = "training_data_summary"
	colGPAICopyright      = "copyright_policy"
	colGPAIDownstream     = "downstream_info"
	colGPAISystemic       = "systemic_risk"
	colGPAISafety         = "safety_report"
	colGPAIVerified       = "verified"
	colGPAIMethod         = "verification_method"
	colGPAIAttestedBy     = "attested_by"
	colGPAIAttestedAt     = "attested_at"
	colGPAILastVerifiedAt = "last_verified_at"
	colGPAIReviewDueAt    = "review_due_at"
	colGPAINote           = "note"
)

// admission_policy columns.
const (
	colAPScope      = "policy_scope"
	colAPRequire    = "require_signed"
	colAPRequireDig = "require_artifact_digests"
	colAPIdentities = "allowed_identities"
	colAPIssuers    = "allowed_issuers"
	colAPKeys       = "trusted_keys"
	colAPRoots      = "trusted_roots"
	colAPNote       = "note"
	colAPAttestedBy = "attested_by"
	colAPAttestedAt = "attested_at"
)

// model_admission columns.
const (
	colAdmVersion   = "version_ref"
	colAdmModelRef  = "model_ref"
	colAdmSubject   = "subject_name"
	colAdmDigest    = "subject_digest"
	colAdmPredicate = "predicate_type"
	colAdmMethod    = "method"
	colAdmIdentity  = "signer_identity"
	colAdmIssuer    = "signer_issuer"
	colAdmRoots     = "signer_roots"
	colAdmVerified  = "signature_verified"
	colAdmArtifact  = "artifact_verified"
	colAdmTLogSeen  = "tlog_present"
	colAdmTLogOK    = "tlog_verified"
	colAdmResources = "resource_count"
	colAdmCoverage  = "coverage_note"
	colAdmAIBOM     = "aibom_ref"
	colAdmReason    = "reason"
	colAdmNote      = "note"
	colAdmAttBy     = "attested_by"
	colAdmAttAt     = "attested_at"
)

// dataset columns.
const (
	colDSName        = "name"
	colDSOwned       = "owned_ref"
	colDSClass       = "classification"
	colDSGovernance  = "governance"
	colDSSource      = "source_ref"
	colDSContentHash = "content_hash"
	colDSContentAlg  = "content_alg"
	colDSVerified    = "verified"
	colDSAttestedBy  = "attested_by"
	colDSAttestedAt  = "attested_at"
	colDSNote        = "note"
)

// sealed AIBOM columns (shared by models.aibom and models.agent_aibom).
const (
	colAIOwned      = "owned_ref"
	colAISerial     = "serial_number"
	colAIContentHsh = "content_hash"
	colAISpecVer    = "spec_version"
	colAICompCount  = "component_count"
	colAILedgerSeq  = "ledger_seq"
	colAILedgerHash = "ledger_hash"
	colAIScopeNote  = "scope_note"
	colAIGenBy      = "generated_by"
	colAIGenAt      = "generated_at"
)

// agent_artifact columns.
const (
	colAAClass       = "artifact_class"
	colAAName        = "name"
	colAAVersion     = "artifact_version"
	colAAProvenance  = "provenance"
	colAASource      = "source_ref"
	colAAContentHash = "content_hash"
	colAAContentAlg  = "content_alg"
	colAAGrade       = "posture_grade"
	colAAIssues      = "posture_issues"
	colAAScanned     = "posture_scanned"
	colAAVerified    = "verified"
	colAAAttestedBy  = "attested_by"
	colAAAttestedAt  = "attested_at"
	colAANote        = "note"
)

// workspace_residency columns.
const (
	colWSWorkspaceRef = "workspace_ref"
	colWSAllowedGeos  = "allowed_geos"
	colWSDefaultGeo   = "default_geo"
	colWSWorkspaceGeo = "workspace_geo"
	colWSAsOf         = "as_of"
)

// access_tier_entitlement columns.
const (
	colATETier      = "tier"
	colATEState     = "state"
	colATENote      = "note"
	colATEAsOf      = "as_of"
	colATEUpdatedBy = "updated_by"
)

// model_group columns.
const (
	colMGName     = "name"
	colMGMembers  = "member_refs"
	colMGFamilies = "family_selectors"
	colMGTiers    = "tier_selectors"
	colMGDesc     = "descr"
)

// model_access columns and values.
const (
	ColMASubjectKind = "subject_kind"
	ColMASubjectRef  = "subject_ref"
	ColMATargetKind  = "target_kind"
	ColMATargetRef   = "target_ref"
	ColMAWorkspace   = "workspace_ref"
	ColMASurfaces    = "surfaces"
	ColMABudgetRef   = "budget_ref"
	ColMADesc        = "descr"
	ColMAEffect      = "effect"

	EffectAllow  = "allow"
	EffectForbid = "forbid"
	SubjectUser  = "user"
)

// PdeclModelAccessSubject declares a model-access rule's subject reference: an
// account id when the subject kind is user. The write seam and the retirement
// step read this one declaration.
var PdeclModelAccessSubject = model.KindRef(ColMASubjectKind, model.ClassAuthority)

// Principal declarations shared by columns of more than one descriptor in this package.
var (
	pdeclActorEvidence  = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	pdeclNoneSealSerial = model.None("a urn:uuid serial the seal writer generates at aibom.go:134, agentartifacts.go:306")
	pdeclNoneSealHash   = model.None("a sha256 hex of the canonical BOM computed at aibom.go:388-401, written at aibom.go:553, agentartifacts.go:418")
	pdeclNoneSealSpec   = model.None("the BOM spec version constant set at aibom.go:133, agentartifacts.go:305")
	pdeclNoneSealLedger = model.None("the hex audit-chain head hash written at aibom.go:546, agentartifacts.go:411")
	pdeclNoneSealScope  = model.None("a fixed disclaimer constant written at aibom.go:555, agentartifacts.go:420")
	pdeclNoneSealGenAt  = model.None("a timestamp the seal writer formats at aibom.go:556, agentartifacts.go:421")
)

// Register declares the models module's owned entities: the module registers them
// through it, and so does its registry stand-in where a build withholds the module.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind: AvailabilityKind, Table: availabilityTable, Audited: true,
		Fields: []model.FieldSpec{
			{Name: "source_ref", Kind: model.KindText, Principal: model.None("provider/profile/tool-login reference, not a user: availability.go:270")},
			{Name: "revision", Kind: model.KindText, Principal: model.None("non-secret configuration digest: availability.go:298")},
			{Name: "snapshot", Kind: model.KindJSON, Principal: model.Scan(model.ClassEvidence)},
		},
		Indexes: []model.IndexSpec{{Name: "models_availability_source_uniq", Columns: []string{model.ColTenantID, "source_ref"}, Unique: true}},
	}); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:  KeyRefKind,
		Table: keyRefTable,
		Fields: []model.FieldSpec{
			{Name: ColProviderRef, Kind: model.KindText, Indexed: true, Principal: model.None("the provider the reference belongs to, never an account: required at keys.go:50-53, only filtered and rendered at keys.go:91, keys.go:109-110")},
			{Name: ColRefKind, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at keys.go:45-49")},
			{Name: ColExtID, Kind: model.KindText, Principal: model.None("the provider's own id of the key or workspace, required at keys.go:54-57, only rendered at keys.go:92")},
			{Name: ColKeyName, Kind: model.KindText, Principal: model.None("a display label only rendered at keys.go:93")},
			{Name: ColWorkspaceRef, Kind: model.KindText, Nullable: true, Principal: model.None("the provider-side workspace handle, not a core workspace (core/model/descriptor.go:144-146), only rendered at keys.go:94")},
			{Name: ColKeyStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a lifecycle label defaulted at keys.go:61-63, only filtered and rendered at keys.go:95, keys.go:112-113")},
			{Name: ColHint, Kind: model.KindText, Nullable: true, Principal: model.None("a masked credential partial bounded at keys.go:58-60, only rendered at keys.go:96")},
			{Name: ColOwnerRef, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColCreatedAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "models_key_ref_uniq",
			Columns: []string{model.ColTenantID, ColRefKind, ColProviderRef, ColExtID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}
	if err := registerOwnedSchemas(reg); err != nil {
		return err
	}
	if err := registerGPAISchema(reg); err != nil {
		return err
	}
	if err := registerAdmissionSchemas(reg); err != nil {
		return err
	}
	if err := registerDatasetSchema(reg); err != nil {
		return err
	}
	if err := registerAIBOMSchema(reg); err != nil {
		return err
	}
	if err := registerAgentArtifactSchema(reg); err != nil {
		return err
	}
	if err := registerWorkspaceResidencySchema(reg); err != nil {
		return err
	}
	if err := registerAccessTierEntitlementSchema(reg); err != nil {
		return err
	}
	return registerModelGovernanceSchema(reg)
}

func registerOwnedSchemas(reg store.ExtensionRegistry) error {
	descs := []model.EntityDescriptor{
		{
			Kind: OwnedModelKind, Table: ownedModelTable,
			Fields: []model.FieldSpec{
				{Name: colOwnedName, Kind: model.KindText, Indexed: true, Principal: model.None("the model's display name, required at owned.go:277-280, only rendered at owned.go:310")},
				{Name: colOwnedKind, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:281-284")},
				{Name: colOwnedBase, Kind: model.KindText, Nullable: true, Principal: model.None("a base-model reference only rendered at owned.go:311, aibom.go:171-172")},
				{Name: colOwnedProvider, Kind: model.KindText, Nullable: true, Principal: model.None("a model-provider reference matched only against posture rows at aibom.go:310, inventory.go:93")},
				{Name: colOwnedVisibility, Kind: model.KindText, Principal: model.None("closed set refused otherwise at owned.go:285-290")},
				{Name: colOwnedStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:291-296")},
				{Name: colOwnedOwner, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassEvidence)},
				{Name: colOwnedNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at owned.go:313, modelcard.go:130-131")},
			},
			Indexes: []model.IndexSpec{{Name: "models_owned_model_uniq", Columns: []string{model.ColTenantID, colOwnedName}, Unique: true}},
		},
		{
			Kind: ModelVersionKind, Table: modelVersionTable,
			Fields: []model.FieldSpec{
				{Name: colVerOwned, Kind: model.KindText, Indexed: true, Principal: model.None("an owned-model id resolved at owned.go:534, filtered at aibom.go:239")},
				{Name: colVerVersion, Kind: model.KindText, Principal: model.None("a version label required at owned.go:458-461, only rendered at owned.go:481")},
				{Name: colVerArtifact, Kind: model.KindText, Nullable: true, Principal: model.None("an artifact URI only rendered at owned.go:482, aibom.go:191-192")},
				{Name: colVerStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:462-467")},
				{Name: colVerParent, Kind: model.KindText, Nullable: true, Principal: model.None("a lineage reference only rendered at owned.go:483, aibom.go:188-189")},
				{Name: colVerSource, Kind: model.KindText, Nullable: true, Principal: model.None("a lineage source reference only rendered at owned.go:483, aibom.go:185-186")},
				{Name: colVerNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at owned.go:483")},
			},
			Indexes: []model.IndexSpec{{Name: "models_model_version_uniq", Columns: []string{model.ColTenantID, colVerOwned, colVerVersion}, Unique: true}},
		},
		{
			Kind: InferenceDeploymentKind, Table: inferenceDeploymentTable,
			Fields: []model.FieldSpec{
				{Name: colDepName, Kind: model.KindText, Indexed: true, Principal: model.None("the deployment's display name, required at owned.go:583-586, only rendered at owned.go:652")},
				{Name: colDepRuntime, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:587-590")},
				{Name: colDepEndpoint, Kind: model.KindText, Nullable: true, Principal: model.None("an inference endpoint reference checked at owned.go:629-631, only rendered at owned.go:654")},
				{Name: colDepOwned, Kind: model.KindText, Nullable: true, Principal: model.None("an owned-model id resolved at owned.go:738, owned.go:818")},
				{Name: colDepVersion, Kind: model.KindText, Nullable: true, Principal: model.None("a model-version id resolved at owned.go:741, owned.go:704")},
				{Name: colDepStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:594-596")},
				{Name: colDepGoverned, Kind: model.KindBool},
				{Name: colDepNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at owned.go:655")},
				{Name: colDepType, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:610-612, resolved at owned.go:569-577")},
			},
			Indexes: []model.IndexSpec{{Name: "models_inference_deployment_uniq", Columns: []string{model.ColTenantID, colDepName}, Unique: true}},
		},
		{
			Kind: FinetuneJobKind, Table: finetuneJobTable,
			Fields: []model.FieldSpec{
				{Name: colJobName, Kind: model.KindText, Indexed: true, Principal: model.None("the job's display name, required at owned.go:867-870, only rendered at owned.go:902")},
				{Name: colJobBase, Kind: model.KindText, Nullable: true, Principal: model.None("a base-model reference only rendered at owned.go:902")},
				{Name: colJobDataset, Kind: model.KindText, Nullable: true, Principal: model.None("a dataset URI or registry path only rendered at owned.go:903")},
				{Name: colJobRuntime, Kind: model.KindText, Nullable: true, Principal: model.None("closed set refused otherwise at owned.go:879-881")},
				{Name: colJobStatus, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at owned.go:874-876")},
				{Name: colJobResult, Kind: model.KindText, Nullable: true, Principal: model.None("a model-version id resolved at owned.go:949, owned.go:1016")},
				{Name: colJobStarted, Kind: model.KindTimestamp, Nullable: true},
				{Name: colJobEnded, Kind: model.KindTimestamp, Nullable: true},
				{Name: colJobNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at owned.go:905")},
			},
			Indexes: []model.IndexSpec{{Name: "models_finetune_job_uniq", Columns: []string{model.ColTenantID, colJobName}, Unique: true}},
		},
	}
	for _, d := range descs {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}

func registerGPAISchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  GPAIPostureKind,
		Table: gpaiPostureTable,
		Fields: []model.FieldSpec{
			{Name: colGPAIProvider, Kind: model.KindText, Indexed: true, Principal: model.None("a model-provider reference required at gpai.go:176-180, matched only at aibom.go:310, inventory.go:93")},
			{Name: colGPAICoP, Kind: model.KindBool},
			{Name: colGPAITechDocs, Kind: model.KindBool},
			{Name: colGPAITrainData, Kind: model.KindBool},
			{Name: colGPAICopyright, Kind: model.KindBool},
			{Name: colGPAIDownstream, Kind: model.KindBool},
			{Name: colGPAISystemic, Kind: model.KindBool},
			{Name: colGPAISafety, Kind: model.KindBool},
			{Name: colGPAIVerified, Kind: model.KindBool, Indexed: true},
			{Name: colGPAIMethod, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at gpai.go:133")},
			{Name: colGPAIAttestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colGPAIAttestedAt, Kind: model.KindText, Nullable: true, Principal: model.None("a timestamp the writer formats at gpai.go:158")},
			{Name: colGPAILastVerifiedAt, Kind: model.KindText, Nullable: true, Principal: model.None("an optional ISO 8601 date or timestamp, only rendered: gpai.go:155")},
			{Name: colGPAIReviewDueAt, Kind: model.KindText, Nullable: true, Principal: model.None("an optional ISO 8601 date or timestamp, only rendered and compared for overdue status: gpai.go:147")},
			{Name: colGPAINote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at gpai.go:134")},
		},
		Indexes: []model.IndexSpec{{
			Name: "models_gpai_posture_uniq", Columns: []string{model.ColTenantID, colGPAIProvider}, Unique: true,
		}},
	})
}

func registerAdmissionSchemas(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind: AdmissionPolicyKind, Table: admissionPolicyTable,
		Fields: []model.FieldSpec{
			{Name: colAPScope, Kind: model.KindText, Indexed: true, Principal: model.None("the singleton marker constant admission.go:68, written at admission.go:178")},
			{Name: colAPRequire, Kind: model.KindBool, Indexed: true},
			{Name: colAPRequireDig, Kind: model.KindBool},
			{Name: colAPIdentities, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("a signer-identity regexp matched only against certificate SANs by the verifier at core/secure/modelsign/modelsign.go:554-561, core/secure/modelsign/modelsign.go:586-594, core/secure/modelsign/modelsign.go:752")))},
			{Name: colAPIssuers, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("an OIDC issuer URL compared only with the certificate issuer extension at core/secure/modelsign/modelsign.go:465, core/secure/modelsign/modelsign.go:756")))},
			{Name: colAPKeys, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("a PEM public key, private keys refused at admission.go:163-167, parsed only by the verifier at core/secure/modelsign/modelsign.go:477-484")))},
			{Name: colAPRoots, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("a PEM CA certificate, private keys refused at admission.go:168-172, loaded only as a root pool at core/secure/modelsign/modelsign.go:392-397")))},
			{Name: colAPNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at admission.go:190")},
			{Name: colAPAttestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colAPAttestedAt, Kind: model.KindText, Nullable: true, Principal: model.None("a timestamp the writer formats at admission.go:278")},
		},
		Indexes: []model.IndexSpec{{Name: "models_admission_policy_uniq", Columns: []string{model.ColTenantID, colAPScope}, Unique: true}},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind: ModelAdmissionKind, Table: modelAdmissionTable,
		Fields: []model.FieldSpec{
			{Name: colAdmVersion, Kind: model.KindText, Indexed: true, Principal: model.None("a model-version id resolved at admission.go:390, filtered at admission.go:496")},
			{Name: colAdmModelRef, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("a served-model reference only rendered at admission.go:334")},
			{Name: colAdmSubject, Kind: model.KindText, Nullable: true, Principal: model.None("the signed in-toto subject name set by the verifier at core/secure/modelsign/modelsign.go:244, only rendered at admission.go:335")},
			{Name: colAdmDigest, Kind: model.KindText, Nullable: true, Principal: model.None("a sha256 digest set by the verifier at core/secure/modelsign/modelsign.go:245, emitted as a hash at aibom.go:287")},
			{Name: colAdmPredicate, Kind: model.KindText, Nullable: true, Principal: model.None("the in-toto predicate type compared with a constant at core/secure/modelsign/modelsign.go:238-239")},
			{Name: colAdmMethod, Kind: model.KindText, Nullable: true, Principal: model.None("closed set of signing methods core/secure/modelsign/modelsign.go:41-45, compared at core/secure/modelsign/modelsign.go:727")},
			{Name: colAdmIdentity, Kind: model.KindText, Nullable: true, Principal: model.None("the artifact signer certificate SAN, subject DN or key fingerprint set at core/secure/modelsign/modelsign.go:449, core/secure/modelsign/modelsign.go:464, core/secure/modelsign/modelsign.go:484, compared only with the trust policy at core/secure/modelsign/modelsign.go:729, core/secure/modelsign/modelsign.go:752")},
			{Name: colAdmIssuer, Kind: model.KindText, Nullable: true, Principal: model.None("an OIDC issuer URL set at core/secure/modelsign/modelsign.go:459, compared only with the trust policy at core/secure/modelsign/modelsign.go:756")},
			{Name: colAdmRoots, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("a CA root fingerprint marker produced at core/secure/modelsign/modelsign.go:640-643, compared at core/secure/modelsign/modelsign.go:746")))},
			{Name: colAdmVerified, Kind: model.KindBool, Indexed: true},
			{Name: colAdmArtifact, Kind: model.KindBool},
			{Name: colAdmTLogSeen, Kind: model.KindBool},
			{Name: colAdmTLogOK, Kind: model.KindBool},
			{Name: colAdmResources, Kind: model.KindInt},
			{Name: colAdmCoverage, Kind: model.KindText, Nullable: true, Principal: model.None("verifier coverage prose built at admission.go:463-472, only rendered at aibom.go:291-292")},
			{Name: colAdmAIBOM, Kind: model.KindText, Nullable: true, Principal: model.None("an AIBOM reference only rendered at admission.go:340")},
			{Name: colAdmReason, Kind: model.KindText, Nullable: true, Principal: model.None("verifier prose only rendered at admission.go:504-509, aibom.go:294-295")},
			{Name: colAdmNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at admission.go:341")},
			{Name: colAdmAttBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colAdmAttAt, Kind: model.KindText, Nullable: true, Principal: model.None("a timestamp the writer formats at admission.go:412")},
		},
		Indexes: []model.IndexSpec{{Name: "models_model_admission_uniq", Columns: []string{model.ColTenantID, colAdmVersion}, Unique: true}},
	})
}

func registerDatasetSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind: DatasetKind, Table: datasetTable,
		Fields: []model.FieldSpec{
			{Name: colDSName, Kind: model.KindText, Indexed: true, Principal: model.None("the dataset's display name, required at dataset.go:83-86, only rendered at aibom.go:219")},
			{Name: colDSOwned, Kind: model.KindText, Nullable: true, Indexed: true, Principal: model.None("an owned-model id resolved at dataset.go:158, filtered at aibom.go:208")},
			{Name: colDSClass, Kind: model.KindText, Nullable: true, Principal: model.None("closed set refused otherwise at dataset.go:91-93")},
			{Name: colDSGovernance, Kind: model.KindText, Nullable: true, Principal: model.None("a governance label only rendered at aibom.go:220")},
			{Name: colDSSource, Kind: model.KindText, Nullable: true, Principal: model.None("a dataset URI or registry path only rendered at aibom.go:226-227")},
			{Name: colDSContentHash, Kind: model.KindText, Nullable: true, Principal: model.None("a content digest emitted only as a validated hash at aibom.go:222, aibom.go:366")},
			{Name: colDSContentAlg, Kind: model.KindText, Nullable: true, Principal: model.None("a hash algorithm name defaulted at dataset.go:94-96, mapped at aibom.go:324-352")},
			{Name: colDSVerified, Kind: model.KindBool, Indexed: true},
			{Name: colDSAttestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colDSAttestedAt, Kind: model.KindText, Nullable: true, Principal: model.None("a timestamp the writer formats at dataset.go:144")},
			{Name: colDSNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at dataset.go:114")},
		},
		Indexes: []model.IndexSpec{{Name: "models_dataset_uniq", Columns: []string{model.ColTenantID, colDSName}, Unique: true}},
	})
}

func registerAIBOMSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind: AIBOMKind, Table: aibomTable, AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: colAIOwned, Kind: model.KindText, Indexed: true, Principal: model.None("the owned-model id written at aibom.go:553, filtered at aibom.go:574-575")},
			{Name: colAISerial, Kind: model.KindText, Principal: pdeclNoneSealSerial},
			{Name: colAIContentHsh, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSealHash},
			{Name: colAISpecVer, Kind: model.KindText, Principal: pdeclNoneSealSpec},
			{Name: colAICompCount, Kind: model.KindInt},
			{Name: colAILedgerSeq, Kind: model.KindInt},
			{Name: colAILedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealLedger},
			{Name: colAIScopeNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealScope},
			{Name: colAIGenBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colAIGenAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealGenAt},
		},
	})
}

func registerAgentArtifactSchema(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind: AgentAIBOMKind, Table: agentAIBOMTable, AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: colAIOwned, Kind: model.KindText, Indexed: true, Principal: model.None("the constant subject agentartifacts.go:89 written at agentartifacts.go:418")},
			{Name: colAISerial, Kind: model.KindText, Principal: pdeclNoneSealSerial},
			{Name: colAIContentHsh, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSealHash},
			{Name: colAISpecVer, Kind: model.KindText, Principal: pdeclNoneSealSpec},
			{Name: colAICompCount, Kind: model.KindInt},
			{Name: colAILedgerSeq, Kind: model.KindInt},
			{Name: colAILedgerHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealLedger},
			{Name: colAIScopeNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealScope},
			{Name: colAIGenBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colAIGenAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealGenAt},
		},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind: AgentArtifactKind, Table: agentArtifactTable,
		Fields: []model.FieldSpec{
			{Name: colAAClass, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at agentartifacts.go:166-169")},
			{Name: colAAName, Kind: model.KindText, Indexed: true, Principal: model.None("the artifact's display name, required at agentartifacts.go:170-173, only rendered at agentartifacts.go:322")},
			{Name: colAAVersion, Kind: model.KindText, Nullable: true, Principal: model.None("a version label only rendered at agentartifacts.go:324-326")},
			{Name: colAAProvenance, Kind: model.KindText, Nullable: true, Principal: model.None("a provenance label only rendered at agentartifacts.go:335-337")},
			{Name: colAASource, Kind: model.KindText, Nullable: true, Principal: model.None("a source reference only rendered at agentartifacts.go:338-340")},
			{Name: colAAContentHash, Kind: model.KindText, Nullable: true, Principal: model.None("a content digest emitted only as a validated hash at agentartifacts.go:327, aibom.go:366")},
			{Name: colAAContentAlg, Kind: model.KindText, Nullable: true, Principal: model.None("a hash algorithm name defaulted at agentartifacts.go:193-195, mapped at aibom.go:324-352")},
			{Name: colAAGrade, Kind: model.KindText, Nullable: true, Principal: model.None("closed set refused otherwise at agentartifacts.go:185-186")},
			{Name: colAAIssues, Kind: model.KindInt},
			{Name: colAAScanned, Kind: model.KindBool},
			{Name: colAAVerified, Kind: model.KindBool, Indexed: true},
			{Name: colAAAttestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: colAAAttestedAt, Kind: model.KindText, Nullable: true, Principal: model.None("a timestamp the writer formats at agentartifacts.go:266")},
			{Name: colAANote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at agentartifacts.go:216")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "models_agent_artifact_uniq",
			Columns: []string{model.ColTenantID, colAAClass, colAAName},
			Unique:  true,
		}},
	})
}

func registerWorkspaceResidencySchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  WorkspaceResidencyKind,
		Table: workspaceResidencyTable,
		Fields: []model.FieldSpec{
			{Name: colWSWorkspaceRef, Kind: model.KindText, Indexed: true, Principal: model.None("the provider workspace id, compared only with cost-sample workspace ids at modules/compliance/residency.go:320-331")},
			{Name: colWSAllowedGeos, Kind: model.KindText, Nullable: true, Principal: model.None("comma-separated geo codes normalized at residency.go:92-108, compared only as geos at modules/compliance/residency.go:321-327")},
			{Name: colWSDefaultGeo, Kind: model.KindText, Nullable: true, Principal: model.None("a geo code lowercased at residency.go:118, only rendered at residency.go:129")},
			{Name: colWSWorkspaceGeo, Kind: model.KindText, Nullable: true, Principal: model.None("a geo code lowercased at residency.go:119, only rendered at residency.go:130")},
			{Name: colWSAsOf, Kind: model.KindText, Nullable: true, Principal: model.None("a capture-time label defaulted to the writer's timestamp at residency.go:111-114, residency.go:189, only rendered at residency.go:131")},
		},
		Indexes: []model.IndexSpec{{
			Name: "models_workspace_residency_uniq", Columns: []string{model.ColTenantID, colWSWorkspaceRef}, Unique: true,
		}},
	})
}

func registerAccessTierEntitlementSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  AccessTierEntitlementKind,
		Table: accessTierEntitlementTable,
		Fields: []model.FieldSpec{
			{Name: colATETier, Kind: model.KindText, Indexed: true, Principal: model.None("an access-tier name normalized at entitlements.go:78-81, read only as a tier at entitlements.go:188")},
			{Name: colATEState, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at entitlements.go:82-85")},
			{Name: colATENote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at entitlements.go:110")},
			{Name: colATEAsOf, Kind: model.KindText, Nullable: true, Principal: model.None("a capture-time label defaulted to the writer's timestamp at entitlements.go:92-95, entitlements.go:169, only rendered at entitlements.go:111")},
			{Name: colATEUpdatedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
		},
		Indexes: []model.IndexSpec{{
			Name: "models_access_tier_entitlement_uniq", Columns: []string{model.ColTenantID, colATETier}, Unique: true,
		}},
	})
}

func registerModelGovernanceSchema(reg store.ExtensionRegistry) error {
	descs := []model.EntityDescriptor{
		{
			Kind: ModelGroupKind, Table: modelGroupTable,
			Fields: []model.FieldSpec{
				{Name: colMGName, Kind: model.KindText, Indexed: true, Principal: model.None("a model-group name required at modelgovernance.go:194-197, read only as a group key at modelaccessgate.go:428, modelaccessgate.go:468")},
				{Name: colMGMembers, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("a model ref matched only against model refs at modelaccessgate.go:494-498")))},
				{Name: colMGFamilies, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("a catalog family name matched only at modelaccessgate.go:506")))},
				{Name: colMGTiers, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("an access-tier name matched only at modelaccessgate.go:509")))},
				{Name: colMGDesc, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at modelgovernance.go:225")},
			},
			Indexes: []model.IndexSpec{{Name: "models_model_group_uniq", Columns: []string{model.ColTenantID, colMGName}, Unique: true}},
		},
		{
			Kind: ModelAccessKind, Table: modelAccessTable,
			Fields: []model.FieldSpec{
				{Name: ColMASubjectKind, Kind: model.KindText, Indexed: true, Principal: model.None("closed set refused otherwise at modelgovernance.go:434-437")},
				{Name: ColMASubjectRef, Kind: model.KindText, Indexed: true, Principal: PdeclModelAccessSubject},
				{Name: ColMATargetKind, Kind: model.KindText, Principal: model.None("closed set refused otherwise at modelgovernance.go:442-445")},
				{Name: ColMATargetRef, Kind: model.KindText, Indexed: true, Principal: model.None("a model ref or model-group name validated at modelgovernance.go:509-516, matched only against models at modelaccessgate.go:463-472")},
				{Name: ColMAWorkspace, Kind: model.KindText, Nullable: true, Principal: model.None("a workspace slug validated at modelgovernance.go:518-525, compared only with the actor workspace at modelaccessgate.go:518-523")},
				{Name: ColMASurfaces, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string(nil), model.ClassEvidence, model.Leaf("[]", model.None("closed gateway vocabulary refused otherwise at modelgovernance.go:461-470, matched at modelaccessgate.go:529-537")))},
				{Name: ColMABudgetRef, Kind: model.KindText, Nullable: true, Principal: model.None("a budget reference kept as metadata and never read by the decision (modelaccessgate.go:13-15), only rendered at modelgovernance.go:489")},
				{Name: ColMADesc, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose only rendered at modelgovernance.go:489")},
				{Name: ColMAEffect, Kind: model.KindText, Nullable: true, Principal: model.None("closed set refused otherwise at modelgovernance.go:454-460")},
			},
			Indexes: []model.IndexSpec{{
				Name:    "models_model_access_uniq",
				Columns: []string{model.ColTenantID, ColMASubjectKind, ColMASubjectRef, ColMATargetKind, ColMATargetRef, ColMAWorkspace},
				Unique:  true,
			}},
		},
	}
	for _, d := range descs {
		if err := reg.Register(d); err != nil {
			return err
		}
	}
	return nil
}
