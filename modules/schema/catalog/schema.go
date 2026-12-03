// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package catalog

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	EntryKind     model.Kind = "catalog.entry"
	EntryTable               = "catalog_entry"
	InstanceKind  model.Kind = "catalog.instance"
	InstanceTable            = "catalog_instance"
)

const (
	ColEntryKind   = "entry_kind"
	ColName        = "name"
	ColSlug        = "slug"
	ColVersion     = "semver"
	ColStatus      = "status"
	ColSummary     = "summary"
	ColSpec        = "spec"
	ColOwnerRef    = "owner_ref"
	ColContentHash = "content_hash"
	ColSignature   = "signature"
	ColSigAlg      = "sig_alg"
	ColSignedBy    = "signed_by"
	ColApprovedBy  = "approved_by"
	ColApprovedAt  = "approved_at"
)

const (
	ColEntryID      = "entry_id"
	ColEntrySlug    = "entry_slug"
	ColEntryVersion = "entry_version"
	ColInstName     = "name"
	ColTargetRef    = "target_ref"
	ColInstStatus   = "status"
	ColRequestedBy  = "requested_by"
	ColDecidedBy    = "decided_by"
	ColNote         = "note"
)

const (
	MCPAdmissionPolicyKind model.Kind = "catalog.mcp_admission_policy"
	MCPAdmissionKind       model.Kind = "catalog.mcp_admission"
)

const (
	MCPAdmissionPolicyTable = "catalog_mcp_admission_policy"
	MCPAdmissionTable       = "catalog_mcp_admission"
)

const (
	ColMAPScope         = "policy_scope"
	ColMAPRequire       = "require_signed"
	ColMAPRequireDigest = "require_subject_digest"
	ColMAPIdentities    = "allowed_identities"
	ColMAPIssuers       = "allowed_issuers"
	ColMAPKeys          = "trusted_keys"
	ColMAPRoots         = "trusted_roots"
	ColMAPPredicates    = "allowed_predicates"
	ColMAPNote          = "note"
	ColMAPAttestedBy    = "attested_by"
	ColMAPAttestedAt    = "attested_at"
)

const (
	ColMAdmEntry     = "entry_ref"
	ColMAdmSubject   = "subject_name"
	ColMAdmDigest    = "subject_digest"
	ColMAdmPredicate = "predicate_type"
	ColMAdmMethod    = "method"
	ColMAdmIdentity  = "signer_identity"
	ColMAdmIssuer    = "signer_issuer"
	ColMAdmRoots     = "signer_roots"
	ColMAdmVerified  = "signature_verified"
	ColMAdmArtifact  = "artifact_verified"
	ColMAdmTLogSeen  = "tlog_present"
	ColMAdmTLogOK    = "tlog_verified"
	ColMAdmCoverage  = "coverage_note"
	ColMAdmReason    = "reason"
	ColMAdmNote      = "note"
	ColMAdmAttBy     = "attested_by"
	ColMAdmAttAt     = "attested_at"
)

const (
	ConnectorAdmissionPolicyKind model.Kind = "catalog.connector_admission_policy"
	ConnectorAdmissionKind       model.Kind = "catalog.connector_admission"
)

const (
	ConnectorAdmissionPolicyTable = "catalog_connector_admission_policy"
	ConnectorAdmissionTable       = "catalog_connector_admission"
)

const (
	ColCAPScope         = "policy_scope"
	ColCAPRequire       = "require_signed"
	ColCAPRequireDigest = "require_subject_digest"
	ColCAPIdentities    = "allowed_identities"
	ColCAPIssuers       = "allowed_issuers"
	ColCAPKeys          = "trusted_keys"
	ColCAPRoots         = "trusted_roots"
	ColCAPPredicates    = "allowed_predicates"
	ColCAPNote          = "note"
	ColCAPAttestedBy    = "attested_by"
	ColCAPAttestedAt    = "attested_at"
)

const (
	ColCAdmEntry     = "entry_ref"
	ColCAdmSubject   = "subject_name"
	ColCAdmDigest    = "subject_digest"
	ColCAdmPredicate = "predicate_type"
	ColCAdmMethod    = "method"
	ColCAdmIdentity  = "signer_identity"
	ColCAdmIssuer    = "signer_issuer"
	ColCAdmRoots     = "signer_roots"
	ColCAdmVerified  = "signature_verified"
	ColCAdmArtifact  = "artifact_verified"
	ColCAdmTLogSeen  = "tlog_present"
	ColCAdmTLogOK    = "tlog_verified"
	ColCAdmCoverage  = "coverage_note"
	ColCAdmReason    = "reason"
	ColCAdmNote      = "note"
	ColCAdmAttBy     = "attested_by"
	ColCAdmAttAt     = "attested_at"
)

var (
	// pdeclActorEvidence is the acting principal's audit actor string ("user:<id>"
	// or "token:<id>"), recorded as provenance and only rendered.
	pdeclActorEvidence = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	pdeclNoneEntryKind = model.None("a curated entry kind from a closed set: entries.go:23, entries.go:47-50, instances.go:101")
	// Attestation admission (MCP and connector entries): the policy's public trust
	// material and the verifier's recorded verdict. A signer identity is an
	// external certificate identity the verifier matches against the policy; no
	// reader resolves it to an account.
	pdeclNoneEntryRef      = model.None("a catalog entry row id, used only as a lookup filter: mcpadmission.go:540, connectoradmission.go:633")
	pdeclNonePolicyScope   = model.None("the admission policy singleton marker, a constant: mcpadmission.go:73, connectoradmission.go:76")
	pdeclNoneAdmitNote     = model.None("operator prose, only rendered: mcpadmission.go:170, mcpadmission.go:307, connectoradmission.go:187, connectoradmission.go:324")
	pdeclNoneAttestedAt    = model.None("a timestamp the writer formats: mcpadmission.go:241, mcpadmission.go:416, connectoradmission.go:258, connectoradmission.go:511")
	pdeclNoneSubjectName   = model.None("the signed in-toto subject name set by the verifier, only rendered: core/secure/modelsign/attestation.go:74, core/secure/modelsign/attestation.go:94")
	pdeclNoneSubjectDigest = model.None("a sha256 digest set by the verifier, only rendered: core/secure/modelsign/attestation.go:75, core/secure/modelsign/attestation.go:95")
	pdeclNonePredicate     = model.None("the in-toto predicate type, checked only against the allow-list: core/secure/modelsign/attestation.go:61-69")
	pdeclNoneMethod        = model.None("a signing method from a closed set: core/secure/modelsign/modelsign.go:41-45, core/secure/modelsign/modelsign.go:727")
	pdeclNoneSignerID      = model.None("the artifact signer's certificate SAN, subject DN or key fingerprint, compared only with the trust policy: core/secure/modelsign/modelsign.go:449, core/secure/modelsign/modelsign.go:464, core/secure/modelsign/modelsign.go:484, core/secure/modelsign/modelsign.go:752")
	pdeclNoneSignerIssuer  = model.None("an OIDC issuer URL, compared only with the trust policy: core/secure/modelsign/modelsign.go:459, core/secure/modelsign/modelsign.go:756")
	pdeclNoneCoverage      = model.None("verifier coverage prose, only rendered: mcpadmission.go:476-485")
	pdeclNoneVerdictReason = model.None("verifier prose, only rendered in a refusal: mcpadmission.go:549-553, connectoradmission.go:642")
	pdeclSignerRoots       = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a CA root fingerprint marker, compared only with the policy's roots: core/secure/modelsign/modelsign.go:640-643, core/secure/modelsign/modelsign.go:746")))
	pdeclAllowedIdentities = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a signer-identity regexp matched only against certificate SANs: core/secure/modelsign/modelsign.go:554-562, core/secure/modelsign/modelsign.go:586-594, core/secure/modelsign/modelsign.go:752")))
	pdeclAllowedIssuers = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("an OIDC issuer URL compared only with the certificate issuer: core/secure/modelsign/modelsign.go:465, core/secure/modelsign/modelsign.go:756")))
	pdeclTrustedKeys = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a PEM public key, private keys refused, parsed only by the verifier: mcpadmission.go:130-134, connectoradmission.go:147-151, core/secure/modelsign/modelsign.go:477-484")))
	pdeclTrustedRoots = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a PEM CA certificate, private keys refused, loaded only as a root pool: mcpadmission.go:135-139, connectoradmission.go:152-156, core/secure/modelsign/modelsign.go:392-397")))
	pdeclAllowedPredicates = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("an in-toto predicate type URI compared only with the statement type: core/secure/modelsign/attestation.go:66-69")))
)

// Register declares the catalog tables used by each edition.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  EntryKind,
		Table: EntryTable,
		Fields: []model.FieldSpec{
			{Name: ColEntryKind, Kind: model.KindText, Indexed: true, Principal: pdeclNoneEntryKind},
			{Name: ColName, Kind: model.KindText, Principal: model.None("an entry display name, hashed and rendered only: entries.go:51-54, sign.go:35-39, entries.go:83")},
			{Name: ColSlug, Kind: model.KindText, Indexed: true, Principal: model.None("a lowercase identifier slug, validated and matched only: entries.go:55-58, entries.go:126")},
			{Name: ColVersion, Kind: model.KindText, Principal: model.None("a semantic version string, validated: entries.go:59-62")},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: model.None("an entry lifecycle status from a closed set: entries.go:176, entries.go:347-352, entries.go:405-409, entries.go:456")},
			{Name: ColSummary, Kind: model.KindText, Nullable: true, Principal: model.None("entry summary prose, hashed and rendered only: sign.go:35-39, entries.go:85; activation verifies its hash and pins the deploy spec: instances.go")},
			{Name: ColSpec, Kind: model.KindJSON, Nullable: true, Principal: model.None("a free-form curated spec; readers take only a model version ref and an artifact digest from it, hash it and render it: modeladmission.go:86, connectoradmission.go:667, sign.go:35-39, entries.go:85; activation verifies its hash and pins the deploy spec: instances.go")},
			// A caller-declared owner label in no fixed encoding, hashed and
			// rendered only, so it is evidence.
			{Name: ColOwnerRef, Kind: model.KindText, Nullable: true, Principal: model.Scan(model.ClassEvidence)},
			{Name: ColContentHash, Kind: model.KindText, Nullable: true, Principal: model.None("a hex SHA-256 content pin, recomputed and compared only: sign.go:35-44, sign.go:99, entries.go:455")},
			{Name: ColSignature, Kind: model.KindText, Nullable: true, Principal: model.None("a base64 Ed25519 signature over the content pin, verified only: sign.go:50-53, sign.go:104-106")},
			{Name: ColSigAlg, Kind: model.KindText, Nullable: true, Principal: model.None("a signature algorithm label fixed in code: entries.go:464, entries.go:469")},
			{Name: ColSignedBy, Kind: model.KindText, Nullable: true, Principal: model.None("a base64 Ed25519 public key, used only to verify and fingerprint: sign.go:54, sign.go:103-107, entries.go:91-92")},
			{Name: ColApprovedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColApprovedAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "catalog_entry_uniq",
			Columns: []string{model.ColTenantID, ColEntryKind, ColSlug, ColVersion},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	// signed MCP-entry admission (policy + verdicts; mcpadmission.go).
	if err := registerMCPAdmissionSchemas(reg); err != nil {
		return err
	}

	// S142: signed CONNECTOR-entry admission (policy + verdicts; connectoradmission.go).
	// Own kinds/tables, same shape as the MCP pair — evidence is counted by kind.
	if err := registerConnectorAdmissionSchemas(reg); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  InstanceKind,
		Table: InstanceTable,
		Fields: []model.FieldSpec{
			{Name: ColEntryID, Kind: model.KindUUID, Indexed: true, Principal: model.None("the source catalog entry row id, written and rendered only: instances.go:100, instances.go:37")},
			{Name: ColEntryKind, Kind: model.KindText, Principal: pdeclNoneEntryKind},
			{Name: ColEntrySlug, Kind: model.KindText, Principal: model.None("the source entry's slug, copied and rendered only: instances.go:102, instances.go:38")},
			{Name: ColEntryVersion, Kind: model.KindText, Principal: model.None("the source entry's semantic version, copied and rendered only: instances.go:103, instances.go:39")},
			{Name: ColInstName, Kind: model.KindText, Principal: model.None("an instance name, unique per entry, only rendered: instances.go:104, instances.go:39")},
			{Name: ColTargetRef, Kind: model.KindText, Nullable: true, Principal: model.None("a deployment definition reference, never an account; activation validates it as a UUID before routing to deploy: cmd/olivares/catalogdeploy.go:27-31")},
			{Name: ColInstStatus, Kind: model.KindText, Indexed: true, Principal: model.None("an instance status from a closed set: instances.go:209-212, instances.go:227")},
			{Name: ColRequestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColDecidedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, only rendered: instances.go:108, instances.go:42")},
		},
		Indexes: []model.IndexSpec{{
			// One instance name per source entry. Unique index leads with tenant_id.
			Name:    "catalog_instance_uniq",
			Columns: []string{model.ColTenantID, ColEntryID, ColInstName},
			Unique:  true,
		}},
	})
}

func registerMCPAdmissionSchemas(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind: MCPAdmissionPolicyKind, Table: MCPAdmissionPolicyTable,
		Fields: []model.FieldSpec{
			{Name: ColMAPScope, Kind: model.KindText, Indexed: true, Principal: pdeclNonePolicyScope},
			{Name: ColMAPRequire, Kind: model.KindBool, Indexed: true},
			{Name: ColMAPRequireDigest, Kind: model.KindBool},
			{Name: ColMAPIdentities, Kind: model.KindJSON, Nullable: true, Principal: pdeclAllowedIdentities},
			{Name: ColMAPIssuers, Kind: model.KindJSON, Nullable: true, Principal: pdeclAllowedIssuers},
			{Name: ColMAPKeys, Kind: model.KindJSON, Nullable: true, Principal: pdeclTrustedKeys},
			{Name: ColMAPRoots, Kind: model.KindJSON, Nullable: true, Principal: pdeclTrustedRoots},
			{Name: ColMAPPredicates, Kind: model.KindJSON, Nullable: true, Principal: pdeclAllowedPredicates},
			{Name: ColMAPNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmitNote},
			{Name: ColMAPAttestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColMAPAttestedAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttestedAt},
		},
		Indexes: []model.IndexSpec{{Name: "catalog_mcp_admission_policy_uniq", Columns: []string{model.ColTenantID, ColMAPScope}, Unique: true}},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind: MCPAdmissionKind, Table: MCPAdmissionTable,
		Fields: []model.FieldSpec{
			{Name: ColMAdmEntry, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneEntryRef},
			{Name: ColMAdmSubject, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSubjectName},
			{Name: ColMAdmDigest, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSubjectDigest},
			{Name: ColMAdmPredicate, Kind: model.KindText, Nullable: true, Principal: pdeclNonePredicate},
			{Name: ColMAdmMethod, Kind: model.KindText, Nullable: true, Principal: pdeclNoneMethod},
			{Name: ColMAdmIdentity, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSignerID},
			{Name: ColMAdmIssuer, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSignerIssuer},
			{Name: ColMAdmRoots, Kind: model.KindJSON, Nullable: true, Principal: pdeclSignerRoots},
			{Name: ColMAdmVerified, Kind: model.KindBool, Indexed: true},
			{Name: ColMAdmArtifact, Kind: model.KindBool},
			{Name: ColMAdmTLogSeen, Kind: model.KindBool},
			{Name: ColMAdmTLogOK, Kind: model.KindBool},
			{Name: ColMAdmCoverage, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCoverage},
			{Name: ColMAdmReason, Kind: model.KindText, Nullable: true, Principal: pdeclNoneVerdictReason},
			{Name: ColMAdmNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmitNote},
			{Name: ColMAdmAttBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColMAdmAttAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttestedAt},
		},
		// One verdict per catalog entry (per tenant); re-admit upserts.
		Indexes: []model.IndexSpec{{Name: "catalog_mcp_admission_uniq", Columns: []string{model.ColTenantID, ColMAdmEntry}, Unique: true}},
	})
}

func registerConnectorAdmissionSchemas(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind: ConnectorAdmissionPolicyKind, Table: ConnectorAdmissionPolicyTable,
		Fields: []model.FieldSpec{
			{Name: ColCAPScope, Kind: model.KindText, Indexed: true, Principal: pdeclNonePolicyScope},
			{Name: ColCAPRequire, Kind: model.KindBool, Indexed: true},
			{Name: ColCAPRequireDigest, Kind: model.KindBool},
			{Name: ColCAPIdentities, Kind: model.KindJSON, Nullable: true, Principal: pdeclAllowedIdentities},
			{Name: ColCAPIssuers, Kind: model.KindJSON, Nullable: true, Principal: pdeclAllowedIssuers},
			{Name: ColCAPKeys, Kind: model.KindJSON, Nullable: true, Principal: pdeclTrustedKeys},
			{Name: ColCAPRoots, Kind: model.KindJSON, Nullable: true, Principal: pdeclTrustedRoots},
			{Name: ColCAPPredicates, Kind: model.KindJSON, Nullable: true, Principal: pdeclAllowedPredicates},
			{Name: ColCAPNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmitNote},
			{Name: ColCAPAttestedBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColCAPAttestedAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttestedAt},
		},
		Indexes: []model.IndexSpec{{Name: "catalog_connector_admission_policy_uniq", Columns: []string{model.ColTenantID, ColCAPScope}, Unique: true}},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind: ConnectorAdmissionKind, Table: ConnectorAdmissionTable,
		Fields: []model.FieldSpec{
			{Name: ColCAdmEntry, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneEntryRef},
			{Name: ColCAdmSubject, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSubjectName},
			{Name: ColCAdmDigest, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSubjectDigest},
			{Name: ColCAdmPredicate, Kind: model.KindText, Nullable: true, Principal: pdeclNonePredicate},
			{Name: ColCAdmMethod, Kind: model.KindText, Nullable: true, Principal: pdeclNoneMethod},
			{Name: ColCAdmIdentity, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSignerID},
			{Name: ColCAdmIssuer, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSignerIssuer},
			{Name: ColCAdmRoots, Kind: model.KindJSON, Nullable: true, Principal: pdeclSignerRoots},
			{Name: ColCAdmVerified, Kind: model.KindBool, Indexed: true},
			{Name: ColCAdmArtifact, Kind: model.KindBool},
			{Name: ColCAdmTLogSeen, Kind: model.KindBool},
			{Name: ColCAdmTLogOK, Kind: model.KindBool},
			{Name: ColCAdmCoverage, Kind: model.KindText, Nullable: true, Principal: pdeclNoneCoverage},
			{Name: ColCAdmReason, Kind: model.KindText, Nullable: true, Principal: pdeclNoneVerdictReason},
			{Name: ColCAdmNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAdmitNote},
			{Name: ColCAdmAttBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColCAdmAttAt, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttestedAt},
		},
		// One verdict per catalog entry (per tenant); re-admit upserts.
		Indexes: []model.IndexSpec{{Name: "catalog_connector_admission_uniq", Columns: []string{model.ColTenantID, ColCAdmEntry}, Unique: true}},
	})
}
