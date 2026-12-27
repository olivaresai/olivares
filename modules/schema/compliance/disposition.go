// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"fmt"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The store's disposition policy over the stored legal holds (store.DispositionPolicy):
// every update, replacement or delete of a kind a hold can protect runs through
// CheckDisposition in its own transaction, after the row lock and the tenant's
// disposition lock, and a tenant purge through CheckTenantDisposition. It is every
// edition's: Register gives it to the store, so a hold a Business engine stored keeps
// vetoing a destruction in a build that withholds modules/compliance, which places and
// releases the holds.

// Disposition is the policy. HoldReadPermission is the permission under which a
// refusal (store.HeldError) names the covering hold; "" names none, as in a build
// without the hold routes.
type Disposition struct {
	HoldReadPermission string
}

// HoldRelease is what an approved release of a hold hands the store: the hold, its
// version and the plan the quorum approved. Only that update of that hold passes.
type HoldRelease struct {
	Tenant  model.TenantID
	ID      model.ID
	Version int64
	Plan    string
}

type holdReleaseKey struct{}

// WithHoldRelease returns ctx carrying the approved release r for the hold's update.
func WithHoldRelease(ctx context.Context, r HoldRelease) context.Context {
	return context.WithValue(ctx, holdReleaseKey{}, r)
}

// HoldPlanHash is the digest of what a hold names, the plan its release is approved for.
func HoldPlanHash(rec model.Record) string {
	return hashHex("hold|" + rec.String(model.ColID) + "|" + rec.String(ColLHMatterRef) + "|" +
		rec.String(ColLHScopeKind) + "|" + rec.String(ColDataClass) + "|" +
		rec.String(ColSubjectKind) + "|" + rec.String(ColSubjectRef))
}

// CheckTenantDisposition evaluates all scopes: even a subject-only hold must
// survive retirement of its tenant.
func (p Disposition) CheckTenantDisposition(ctx context.Context, sc store.Scope) error {
	holds, err := ActiveHoldRows(ctx, sc)
	if err != nil || len(holds) == 0 {
		return err
	}
	return &store.HeldError{ReadPermission: p.HoldReadPermission, Tenant: sc.Tenant(), HoldID: model.ID(holds[0].String(model.ColID)),
		Kind: "core.org", Target: model.ID(sc.Tenant())}
}

// CheckDisposition runs after the tenant fence and row lock. The old stored
// subject identifies the evidence even when the replacement changes identity.
func (p Disposition) CheckDisposition(ctx context.Context, sc store.Scope, kind model.Kind, old, next model.Record) error {
	id := model.ID(old.String(model.ColID))
	if kind == LegalHoldKind {
		proof, approved := ctx.Value(holdReleaseKey{}).(HoldRelease)
		if approved && proof.Tenant == sc.Tenant() && proof.ID == id &&
			proof.Version == old.Int(model.ColVersion) && proof.Plan == HoldPlanHash(old) &&
			old.String(ColStatus) == HoldStatusActive && next.String(ColStatus) == HoldStatusReleased {
			return nil
		}
		return &store.HeldError{ReadPermission: p.HoldReadPermission, Tenant: sc.Tenant(), HoldID: id, Kind: kind, Target: id}
	}
	subjects := []HoldSubject{{Kind: string(kind), Ref: id.String()}}
	switch kind {
	case SubjectKeyKind:
		key, err := subjectKeyOf(sc.Tenant(), old)
		if err != nil {
			return err
		}
		subjects = key.HoldSubjects()
	case RiskKind:
		subjects = append(subjects, HoldSubject{Kind: old.String(ColSubjectKind), Ref: old.String(ColSubjectRef)})
	case "recording.session":
		subjects = append(subjects, HoldSubject{DataClass: ClassRecording, Kind: SubjectKindSession, Ref: id.String()},
			HoldSubject{Kind: SubjectKindUser, Ref: old.String("subject_user")})
	case "knowledge.base":
		subjects = append(subjects, HoldSubject{DataClass: ClassKnowledgeContent, Kind: SubjectKindKB, Ref: id.String()})
	case "knowledge.document", "knowledge.chunk", "knowledge.access_history":
		doc := old.String("doc_ref")
		if kind == "knowledge.document" {
			doc = id.String()
		}
		subjects = append(subjects, HoldSubject{DataClass: ClassKnowledgeContent, Kind: SubjectKindKB, Ref: old.String("kb_ref")},
			HoldSubject{Kind: SubjectKindDocument, Ref: doc})
	case "reporting.schedule_run", "reporting.schedule_delivery":
		subjects = append(subjects, HoldSubject{Kind: "reporting.schedule", Ref: old.String("schedule_id")})
		if kind == "reporting.schedule_delivery" {
			subjects = append(subjects, HoldSubject{Kind: "reporting.schedule_run", Ref: old.String("run_id")})
		}
	case AimsPackKind, FedRAMPKSIKind, SectorPackKind, UsStateLawPackKind, DoraIncidentKind, DoraRegisterKind, Nis2IncidentKind, EUAIActAnnexIVKind, ResidencyKind, GdprRopaKind, GdprDpiaKind, GdprDsarKind:
	default:
		if !p.ClassifiesMaterial(kind) {
			return store.ErrUnknownEntity
		}
	}
	class := DispositionClass(kind)
	holds, err := ActiveHoldRows(ctx, sc)
	if err != nil {
		return err
	}
	for _, hold := range holds {
		if class != nil && class.ID != ClassRecording && class.ID != ClassKnowledgeContent {
			skip, refs := ClassifyHoldsForClass([]model.Record{hold}, *class)
			if skip || SubjectHeld(old, *class, refs) {
				return &store.HeldError{Tenant: sc.Tenant(), HoldID: model.ID(hold.String(model.ColID)), ReadPermission: p.HoldReadPermission, Kind: kind, Target: id}
			}
		}
		for _, sub := range subjects {
			if holdCovers(hold, sub) {
				return &store.HeldError{ReadPermission: p.HoldReadPermission, Tenant: sc.Tenant(), HoldID: model.ID(hold.String(model.ColID)), Kind: kind, Target: id}
			}
		}
	}
	return nil
}

// allowsAdditiveMaterialUpdate lists the audited PreservationMaterial kinds whose
// descriptors may attach a PreservesMaterialOnUpdate predicate: whether an update of
// theirs preserves depends on several columns at once (a recording sealed, a session
// ended, a template the product ships). Every other kind says it column by column
// (model.FieldSpec.Held).
func allowsAdditiveMaterialUpdate(kind model.Kind) bool {
	switch kind {
	case "recording.session", "sessions.live", "sessions.template":
		return true
	default:
		return false
	}
}

// ValidateMaterial checks the protected families independently of descriptor
// registration. A new mutable kind in one of them requires a disposition.
func (p Disposition) ValidateMaterial(d model.EntityDescriptor) error {
	if d.PreservesMaterialOnUpdate != nil && !allowsAdditiveMaterialUpdate(d.Kind) {
		return fmt.Errorf("%w: unclassified material projection for %s", store.ErrInvalidDescriptor, d.Kind)
	}
	var expected model.PreservationRole
	switch d.Kind {
	case LegalHoldKind:
		expected = model.PreservationAuthority
	case SubjectKeyKind, RiskKind, ResidencyKind, AimsPackKind, FedRAMPKSIKind, SectorPackKind, UsStateLawPackKind, DoraIncidentKind, DoraRegisterKind, Nis2IncidentKind, EUAIActAnnexIVKind, GdprRopaKind, GdprDpiaKind, GdprDsarKind,
		"recording.session", "reporting.schedule_run", "reporting.schedule_delivery":
		expected = model.PreservationMaterial
	case OscalProfileKind, RetentionPolicyKind, ErasureRequestKind, Nis2SLAAlertKind,
		"recording.config", "reporting.schedule", "reporting.branding", "reporting.template", "reporting.schedule_recipient":
	default:
		switch d.Kind.Namespace() {
		case "compliance", "recording", "reporting":
			if !d.AppendOnly {
				return fmt.Errorf("%w: no disposition for %s", store.ErrUnknownEntity, d.Kind)
			}
		}
	}
	if !d.AppendOnly && p.ClassifiesMaterial(d.Kind) {
		expected = model.PreservationMaterial
	}
	if d.Preservation != expected {
		return fmt.Errorf("%w: incorrect disposition for %s", store.ErrInvalidDescriptor, d.Kind)
	}
	return nil
}

// ClassifiesMaterial reports whether a data class of the registry protects kind, or kind is
// what an organization wrote itself, which belongs to no data class: a hold over the whole
// organization, or over the row, keeps it.
func (p Disposition) ClassifiesMaterial(kind model.Kind) bool {
	switch kind {
	case "models.dataset", "models.agent_artifact", "sessions.template", "skills.pack":
		return true
	}
	return DispositionClass(kind) != nil
}

// DispositionClass is the data class of the registry whose kinds include kind, or nil.
func DispositionClass(kind model.Kind) *DataClass {
	for i := range DataClassRegistry {
		if slices.Contains(DataClassRegistry[i].ExtKinds, kind) {
			return &DataClassRegistry[i]
		}
	}
	return nil
}

// ClassifyHoldsForClass applies the §6 order to one class: a tenant or matching
// data_class hold — or a RELATED subject-kind hold the registry maps no column for
// — skips the WHOLE class (conservative over-preservation); mapped subject holds
// are returned as column → held refs for the per-row exclusion (SubjectHeld).
func ClassifyHoldsForClass(holds []model.Record, dc DataClass) (skip bool, heldRefs map[string]map[string]bool) {
	related := map[string]bool{}
	for _, k := range dc.SubjectKinds {
		related[k] = true
	}
	for _, h := range holds {
		switch h.String(ColLHScopeKind) {
		case HoldScopeTenant:
			return true, nil
		case HoldScopeClass:
			if h.String(ColDataClass) == dc.ID {
				return true, nil
			}
		case HoldScopeSubject:
			kind := h.String(ColSubjectKind)
			if !related[kind] {
				continue
			}
			col, mapped := dc.SubjectColumns[kind]
			if !mapped {
				return true, nil // related subject kind without a column mapping
			}
			if heldRefs == nil {
				heldRefs = map[string]map[string]bool{}
			}
			if heldRefs[col] == nil {
				heldRefs[col] = map[string]bool{}
			}
			heldRefs[col][h.String(ColSubjectRef)] = true
		}
	}
	return false, heldRefs
}

// SubjectHeld reports whether a row is excluded by a mapped subject hold.
func SubjectHeld(rec model.Record, dc DataClass, heldRefs map[string]map[string]bool) bool {
	if len(heldRefs) == 0 {
		return false
	}
	for _, col := range dc.SubjectColumns {
		if refs := heldRefs[col]; refs != nil && refs[rec.String(col)] {
			return true
		}
	}
	return false
}
