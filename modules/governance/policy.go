// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
)

// Policy kinds this module authors over the core Policy entity.
const (
	policyKindABAC        = "abac"
	policyKindApproval    = "approval"
	policyKindGrantExpiry = auth.PolicyKindGrantExpiry
)

// Bounds on a policy spec — a typed, bounded, re-marshaled spec is the guarantee
// that no secret/credential can be round-tripped into a policy (docs/SECURITY-HARDENING.md),
// mirroring capabilities' secret_refs caps.
const (
	maxABACRules     = 64
	maxMatchLen      = 128
	maxApprovalCount = 64
	maxSeconds       = int64(365 * 24 * 3600) // a year, the cap on expiry/escalation windows
)

// abacRule is one DENY rule. v1 keys only on the attributes that actually reach
// the core PolicyEvaluator (principal kind + permission/verb/resource); a
// resource-attribute rule (sensitivity) would need a core resource-attrs seam and
// is intentionally NOT part of the grammar so the module never ships syntax that
// silently never fires.
type abacRule struct {
	// Deny must be true: v1 supports only deny rules (the seam can only restrict).
	Deny bool `json:"deny"`
	// Permission matches the full permission string, e.g. "agent:write" or
	// "governance:policy:admin" (exact match).
	Permission string `json:"permission,omitempty"`
	// Verb matches the trailing verb: read | write | admin.
	Verb string `json:"verb,omitempty"`
	// Resource matches the resource segment (the segment before the verb).
	Resource string `json:"resource,omitempty"`
	// PrincipalKind matches the caller kind: user | token.
	PrincipalKind string `json:"principal_kind,omitempty"`
	// MinAAL matches a principal whose session assurance is BELOW the
	// given level (1-3): the rule denies an under-assured caller, expressing
	// "this surface needs an AAL3 step-up" as tenant policy. A token principal
	// has assurance 0 (no human assurance) and is denied by any min_aal rule —
	// scope the rule with principal_kind "user" to gate only humans.
	MinAAL int `json:"min_aal,omitempty"`
}

// abacSpec is the spec of an "abac" policy.
type abacSpec struct {
	Rules []abacRule `json:"rules"`
}

type grantExpirySpec struct {
	DefaultSeconds int64 `json:"default_seconds,omitempty"`
	MaximumSeconds int64 `json:"maximum_seconds,omitempty"`
}

// approvalMatch selects which requested actions a human-in-the-loop policy governs.
type approvalMatch struct {
	Action      string `json:"action,omitempty"`
	SubjectKind string `json:"subject_kind,omitempty"`
	// ChangeClass narrows the policy to a publication whose change is of that
	// class (docs_only, code, sensitive): Business.
	ChangeClass string `json:"change_class,omitempty"`
}

// approvalSpec is the spec of an "approval" policy: how many approvals an
// in-scope request needs, its timeout/escalation windows, and the
// action's explicit risk tier. An empty RiskTier defers to the built-in default
// classification (risktier.go); Community accepts review policies only, while
// Business also sets a tier or a quorum different from the default. A "critical" tier
// floors the threshold at two distinct human
// approvers regardless of RequiredApprovals.
type approvalSpec struct {
	RequiredApprovals int   `json:"required_approvals,omitempty"`
	ExpiresInSeconds  int64 `json:"expires_in_seconds,omitempty"`
	EscalateInSeconds int64 `json:"escalate_in_seconds,omitempty"`
	// FallbackGroup is the directory group, by its ID or its name, asked to decide a
	// request nobody has decided once EscalateInSeconds have passed. Business.
	FallbackGroup string        `json:"fallback_group,omitempty"`
	RiskTier      string        `json:"risk_tier,omitempty"`
	Match         approvalMatch `json:"match,omitempty"`
	// SensitivePaths are the globs that make a change sensitive for the actions
	// this policy governs (changeclass.go); no policy lists any, the defaults
	// apply. Business.
	SensitivePaths []string `json:"sensitive_paths,omitempty"`
	// RequireOtherThanLauncher refuses the decision of the person who launched
	// the session that proposed the change. Business.
	RequireOtherThanLauncher bool `json:"require_other_than_launcher,omitempty"`
	// ChangeRecord binds the policy to one named record in the change system of
	// record: an approval under it holds only while that record is in an approved
	// state (approval_changerecord.go). Business.
	ChangeRecord *changeRecordSpec `json:"change_record,omitempty"`
}

// usesChangeClass reports whether the spec uses what only Business offers:
// matching or deciding by what a change touches.
func (s approvalSpec) usesChangeClass() bool {
	return s.Match.ChangeClass != "" || len(s.SensitivePaths) > 0 || s.RequireOtherThanLauncher
}

// usesFallbackGroup reports whether the spec sends an unanswered request to a group, which
// only Business offers: groups exist only there.
func (s approvalSpec) usesFallbackGroup() bool { return s.FallbackGroup != "" }

// usesChangeRecord reports whether the spec binds approvals to a change record,
// which only Business offers.
func (s approvalSpec) usesChangeRecord() bool { return s.ChangeRecord != nil }

// policyRequest is the create/update body. Spec is a raw message parsed against
// the typed spec for Kind (DisallowUnknownFields), so an unknown/free field is
// rejected and a value can never reach storage.
type policyRequest struct {
	Name    string          `json:"name"`
	Kind    string          `json:"kind"`
	Enabled bool            `json:"enabled"`
	Spec    json.RawMessage `json:"spec"`
}

// policyDTO is the stored policy view.
type policyDTO struct {
	ID      string         `json:"id,omitempty"`
	Name    string         `json:"name"`
	Kind    string         `json:"kind"`
	Enabled bool           `json:"enabled"`
	Spec    map[string]any `json:"spec"`
}

// builtinPolicyKinds is the one list of kinds this module validates itself. The
// published schema enum, the unknown-kind refusal and governancePolicyKind read it.
var builtinPolicyKinds = []string{policyKindABAC, policyKindApproval, policyKindGrantExpiry}

func governancePolicyKind(kind string) bool {
	return slices.Contains(builtinPolicyKinds, kind)
}

func toPolicyDTO(p model.Policy) policyDTO {
	spec := p.Spec
	if spec == nil {
		spec = map[string]any{}
	}
	return policyDTO{ID: p.ID.String(), Name: p.Name, Kind: p.Kind, Enabled: p.Enabled, Spec: spec}
}

// validateAndCanonicalize parses and bounds a policy request's spec against its
// kind and returns the canonical spec map to persist (re-marshaled through the
// typed struct, so unknown/free fields and any smuggled value are dropped). It
// returns a client-facing message on invalid input.
func (in *policyRequest) validateAndCanonicalize() (map[string]any, string) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, "name is required"
	}
	in.Kind = strings.TrimSpace(strings.ToLower(in.Kind))
	switch in.Kind {
	case policyKindABAC:
		return canonicalizeABAC(in.Spec)
	case policyKindApproval:
		return canonicalizeApproval(in.Spec)
	case policyKindGrantExpiry:
		return canonicalizeGrantExpiry(in.Spec)
	default:
		return nil, "kind must be one of " + strings.Join(builtinPolicyKinds, ", ")
	}
}

func canonicalizeGrantExpiry(raw json.RawMessage) (map[string]any, string) {
	var spec grantExpirySpec
	if len(raw) != 0 && string(raw) != "null" {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&spec); err != nil {
			return nil, "invalid grant_expiry spec: " + err.Error()
		}
	}
	if spec.DefaultSeconds < 0 || spec.DefaultSeconds > maxSeconds || spec.MaximumSeconds < 0 || spec.MaximumSeconds > maxSeconds {
		return nil, "default_seconds and maximum_seconds must be whole numbers from 0 to 31536000 (one year)."
	}
	if spec.MaximumSeconds > 0 && spec.DefaultSeconds > spec.MaximumSeconds {
		return nil, "default_seconds cannot exceed maximum_seconds"
	}
	return toMap(spec)
}

func canonicalizeABAC(raw json.RawMessage) (map[string]any, string) {
	spec, err := strictUnmarshalABAC(raw)
	if err != nil {
		return nil, "invalid abac spec: " + err.Error()
	}
	if len(spec.Rules) == 0 {
		return nil, "an abac policy needs at least one rule"
	}
	if len(spec.Rules) > maxABACRules {
		return nil, "too many rules"
	}
	for i := range spec.Rules {
		r := &spec.Rules[i]
		r.Permission = strings.TrimSpace(r.Permission)
		r.Verb = strings.TrimSpace(strings.ToLower(r.Verb))
		r.Resource = strings.TrimSpace(r.Resource)
		r.PrincipalKind = strings.TrimSpace(strings.ToLower(r.PrincipalKind))
		if !r.Deny {
			return nil, "every abac rule must be a deny rule (the engine seam can only restrict; an allow rule could never widen an RBAC grant)"
		}
		if r.Verb != "" && r.Verb != auth.VerbRead && r.Verb != auth.VerbWrite && r.Verb != auth.VerbAdmin {
			return nil, "rule verb must be one of read, write, admin"
		}
		if r.PrincipalKind != "" && r.PrincipalKind != string(auth.KindUser) && r.PrincipalKind != string(auth.KindToken) {
			return nil, "rule principal_kind must be one of user, token"
		}
		if len(r.Permission) > maxMatchLen || len(r.Resource) > maxMatchLen {
			return nil, "rule match value too long"
		}
		if containsInlineCredential(r.Permission) || containsInlineCredential(r.Resource) {
			return nil, "rule match value must not contain a credential"
		}
		if r.MinAAL < 0 || r.MinAAL > 3 {
			return nil, "rule min_aal must be between 1 and 3"
		}
		// min_aal counts as a selector: it narrows the rule to under-assured
		// principals (it can never become a deny-everything rule — an AAL3
		// session always passes it).
		if r.Permission == "" && r.Verb == "" && r.Resource == "" && r.PrincipalKind == "" && r.MinAAL == 0 {
			return nil, "a rule must select at least one of permission, verb, resource, principal_kind, min_aal (a rule with no selector would deny every request)"
		}
	}
	return toMap(spec)
}

func canonicalizeApproval(raw json.RawMessage) (map[string]any, string) {
	spec, err := strictUnmarshalApproval(raw)
	if err != nil {
		return nil, "invalid approval spec: " + err.Error()
	}
	if spec.RequiredApprovals < 0 || spec.RequiredApprovals > maxApprovalCount {
		sentence, _ := numericFieldSentence("required_approvals")
		return nil, sentence
	}
	if spec.ExpiresInSeconds < 0 || spec.ExpiresInSeconds > maxSeconds {
		sentence, _ := numericFieldSentence("expires_in_seconds")
		return nil, sentence
	}
	if spec.EscalateInSeconds < 0 || spec.EscalateInSeconds > maxSeconds {
		sentence, _ := numericFieldSentence("escalate_in_seconds")
		return nil, sentence
	}
	spec.FallbackGroup = strings.TrimSpace(spec.FallbackGroup)
	if msg := checkFallbackGroup(spec.FallbackGroup, spec.EscalateInSeconds); msg != "" {
		return nil, msg
	}
	spec.Match.Action = strings.TrimSpace(spec.Match.Action)
	spec.Match.SubjectKind = strings.TrimSpace(spec.Match.SubjectKind)
	if len(spec.Match.Action) > maxMatchLen || len(spec.Match.SubjectKind) > maxMatchLen {
		return nil, "match value too long"
	}
	spec.RiskTier = strings.TrimSpace(strings.ToLower(spec.RiskTier))
	if spec.RiskTier != "" && !validRiskTier(spec.RiskTier) {
		return nil, "risk_tier must be one of low, medium, high, critical"
	}
	spec.Match.ChangeClass = strings.TrimSpace(strings.ToLower(spec.Match.ChangeClass))
	if spec.Match.ChangeClass != "" && !validChangeClass(spec.Match.ChangeClass) {
		return nil, "match.change_class must be one of docs_only, code, sensitive"
	}
	if len(spec.SensitivePaths) > maxChangePaths {
		return nil, "sensitive_paths lists too many globs"
	}
	for i, g := range spec.SensitivePaths {
		spec.SensitivePaths[i] = strings.TrimSuffix(strings.TrimSpace(g), "/")
		if !validGlob(spec.SensitivePaths[i]) {
			return nil, "sensitive_paths holds an invalid glob: a repository-relative path with * ? [..], no . or .. segment and at most two ** segments"
		}
	}
	if spec.ChangeRecord != nil {
		if msg := spec.ChangeRecord.canonicalize(); msg != "" {
			return nil, msg
		}
	}
	// Authoring-time coherence: a policy cannot declare an action CRITICAL and
	// simultaneously set a sub-floor threshold. The create/decide floor would
	// override it anyway (deny-closed), but rejecting the contradiction here makes
	// the misconfiguration visible to its author instead of silently corrected.
	if spec.RiskTier == string(RiskTierCritical) &&
		spec.RequiredApprovals > 0 && spec.RequiredApprovals < criticalApprovalFloor {
		return nil, "a critical action requires at least 2 approvals (NIST AC-3(2) dual authorization); leave required_approvals unset or set it >= 2"
	}
	return toMap(spec)
}

// checkFallbackGroup is why a fallback group and the time it is asked after cannot be
// authored, or "". A group is asked only once a time has passed.
func checkFallbackGroup(group string, escalateIn int64) string {
	switch {
	case group == "":
		return ""
	case escalateIn <= 0:
		return "fallback_group needs escalate_in_seconds, the time after which that group is asked"
	case len(group) > maxMatchLen || strings.ContainsFunc(group, unicode.IsControl):
		return "fallback_group must be the ID or the name of a group, up to 128 characters on one line"
	case containsInlineCredential(group):
		return "fallback_group must not contain a credential"
	}
	return ""
}

// strictUnmarshalABAC / strictUnmarshalApproval decode a spec rejecting unknown
// fields. An absent spec ("" / null) is treated as an empty object so the
// kind-specific validation (which requires rules / bounds) produces the message.
func strictUnmarshalABAC(raw json.RawMessage) (abacSpec, error) {
	var s abacSpec
	if len(raw) == 0 || string(raw) == "null" {
		return s, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	err := dec.Decode(&s)
	return s, err
}

// numericFieldSentence is the one plain-English refusal for a numeric spec
// field (AR 09b hold07): the field and its allowed range as a sentence, never
// a Go type, struct or unmarshal detail. It covers both a value of the wrong
// shape (1.5) and one out of range (-1, 65).
func numericFieldSentence(field string) (string, bool) {
	switch field {
	case "required_approvals":
		return "required_approvals must be a whole number from 0 to 64.", true
	case "expires_in_seconds":
		return "expires_in_seconds must be a whole number from 0 to 31536000 (one year).", true
	case "escalate_in_seconds":
		return "escalate_in_seconds must be a whole number from 0 to 31536000 (one year).", true
	}
	return "", false
}

func strictUnmarshalApproval(raw json.RawMessage) (approvalSpec, error) {
	var s approvalSpec
	if len(raw) == 0 || string(raw) == "null" {
		return s, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			if sentence, ok := numericFieldSentence(typeErr.Field); ok {
				return approvalSpec{}, errors.New(sentence)
			}
		}
		return approvalSpec{}, err
	}
	return s, nil
}

// parseApprovalSpec re-parses a stored approval Policy.Spec map into the typed
// approval spec (the canonical round-trip written by canonicalizeApproval).
func parseApprovalSpec(spec map[string]any) (approvalSpec, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return approvalSpec{}, err
	}
	var out approvalSpec
	if err := json.Unmarshal(b, &out); err != nil {
		return approvalSpec{}, err
	}
	return out, nil
}

// toMap renders a typed spec to the canonical map[string]any persisted in
// Policy.Spec (so only typed fields ever reach storage).
func toMap(v any) (map[string]any, string) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, "could not encode spec"
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, "could not encode spec"
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, ""
}

// handleListPolicies lists governance policies, optionally filtered by kind/enabled.
func (m *Module) handleListPolicies(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	q := listQuery(w, r)
	if v := r.URL.Query().Get("kind"); v != "" {
		q.Filters = append(q.Filters, eq("kind", strings.ToLower(v)))
	}
	if v := r.URL.Query().Get("enabled"); v == "true" || v == "false" {
		q.Filters = append(q.Filters, eq("enabled", v == "true"))
	}
	out := listResponse[policyDTO]{Items: []policyDTO{}}
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		// Only the two governance kinds; other modules may store their own Policy
		// rows (finops budgets, models routing), which this view must not surface.
		list, page, err := sc.Policies().List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, p := range list {
			if m.ownsPolicyKind(p.Kind) {
				out.Items = append(out.Items, toPolicyDTO(p))
			}
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGetPolicy returns one governance policy.
func (m *Module) handleGetPolicy(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	var (
		out   policyDTO
		found bool
	)
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		p, err := sc.Policies().Get(r.Context(), id)
		if err != nil {
			return err
		}
		if !m.ownsPolicyKind(p.Kind) {
			return nil // not a governance policy — treat as not found below
		}
		found, out = true, toPolicyDTO(p)
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func ensureGrantExpiryPolicySingleton(ctx context.Context, sc store.Scope, candidate model.Policy) error {
	if candidate.Kind != policyKindGrantExpiry || !candidate.Enabled {
		return nil
	}
	policies, _, err := sc.Policies().List(ctx, model.Query{Filters: []model.Filter{
		{Column: "kind", Op: model.OpEq, Value: policyKindGrantExpiry},
		{Column: "enabled", Op: model.OpEq, Value: true},
	}, Limit: 2})
	if err != nil {
		return err
	}
	for _, policy := range policies {
		if policy.ID != candidate.ID {
			return store.ErrConflict
		}
	}
	return nil
}

// handleCreatePolicy authors a governance policy. Admin-tier and self-audited; the
// ABAC cache is invalidated AFTER the write commits.
func (m *Module) handleCreatePolicy(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in policyRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	canon, msg := m.canonicalizePolicy(r.Context(), mc.Tenant, &in)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
		return
	}
	if err := m.policyAuthoringError(in.Kind, canon); err != nil {
		writePolicyError(w, err)
		return
	}
	if !m.assignmentApproversReachable(w, r, mc.Tenant, &in, canon) || !m.fallbackGroupExists(w, r, mc.Tenant, &in, canon) {
		return
	}
	var (
		out      policyDTO
		advanced bool
	)
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		candidate := model.Policy{Name: in.Name, Kind: in.Kind, Spec: canon, Enabled: in.Enabled}
		if err := ensureGrantExpiryPolicySingleton(r.Context(), sc, candidate); err != nil {
			return err
		}
		advance, err := policyChangeAdvancesAuthorizationEpoch(nil, &candidate)
		if err != nil {
			return err
		}
		advanced = advance
		if advance {
			// The epoch CAS is the first effective write and shares this transaction
			// with the policy row and its audit event.
			if err := advancePolicyAuthorizationEpoch(r.Context(), sc); err != nil {
				return err
			}
		}
		p, err := sc.Policies().Create(r.Context(), candidate)
		if err != nil {
			return err
		}
		out = toPolicyDTO(p)
		return auditEvent(r.Context(), sc, mc, "governance.policy.create", model.Kind("core.policy"), p.ID, m.policyAuditMeta(p, map[string]any{"kind": in.Kind, "enabled": in.Enabled}))
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	m.eval.invalidate(mc.Tenant) // post-commit: the new rule takes effect on the next evaluate
	m.reloadGrantsAfterEpochAdvance(r.Context(), mc.Tenant, advanced)
	m.emitPolicyChanged(r.Context(), mc.Tenant, model.ID(out.ID), in.Kind, event.PolicyOpCreated, in.Enabled)
	writeJSON(w, http.StatusCreated, out)
}

// handleUpdatePolicy updates a governance policy in place (kind is immutable).
// Admin-tier, self-audited; invalidates the ABAC cache after commit.
func (m *Module) handleUpdatePolicy(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	var in policyRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	canon, msg := m.canonicalizePolicy(r.Context(), mc.Tenant, &in)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
		return
	}
	if in.Enabled {
		if err := m.policyAuthoringError(in.Kind, canon); err != nil {
			writePolicyError(w, err)
			return
		}
		if !m.assignmentApproversReachable(w, r, mc.Tenant, &in, canon) || !m.fallbackGroupExists(w, r, mc.Tenant, &in, canon) {
			return
		}
	}
	var (
		out      policyDTO
		changed  bool
		advanced bool
	)
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		p, err := sc.Policies().Get(r.Context(), id)
		if err != nil {
			return err
		}
		if !m.ownsPolicyKind(p.Kind) {
			return store.ErrNotFound // not a governance policy
		}
		if p.Kind != in.Kind {
			return validationError("policy kind is immutable")
		}
		candidate := p
		candidate.Name, candidate.Spec, candidate.Enabled = in.Name, canon, in.Enabled
		// Decide from the stored row in the same transaction as the update.
		// Removing its effect is available after lapse; replacing its contents is authoring.
		disable, err := in.keepsDisabledPolicy(p, canon)
		if err != nil {
			return err
		}
		if disable {
			candidate.Spec = p.Spec
		} else {
			if err := m.policyAuthoringError(in.Kind, canon); err != nil {
				return err
			}
			if err := m.policyAuthoringError(p.Kind, p.Spec); err != nil {
				return err
			}
		}
		equal, err := policiesCanonicallyEqual(p, candidate)
		if err != nil {
			return policyAuthorizationEpochUnavailable("compare policy replay", err)
		}
		if equal {
			out = toPolicyDTO(p)
			return nil
		}
		if err := ensureGrantExpiryPolicySingleton(r.Context(), sc, candidate); err != nil {
			return err
		}
		advance, err := policyChangeAdvancesAuthorizationEpoch(&p, &candidate)
		if err != nil {
			return err
		}
		advanced = advance
		if advance {
			// Reads above establish impact; the epoch CAS remains the first write.
			if err := advancePolicyAuthorizationEpoch(r.Context(), sc); err != nil {
				return err
			}
		}
		p, err = sc.Policies().Update(r.Context(), candidate)
		if err != nil {
			return err
		}
		changed = true
		out = toPolicyDTO(p)
		return auditEvent(r.Context(), sc, mc, "governance.policy.update", model.Kind("core.policy"), p.ID, m.policyAuditMeta(p, map[string]any{"kind": in.Kind, "enabled": in.Enabled}))
	})
	if err != nil {
		writePolicyError(w, err)
		return
	}
	if changed {
		m.eval.invalidate(mc.Tenant)
		m.reloadGrantsAfterEpochAdvance(r.Context(), mc.Tenant, advanced)
		m.emitPolicyChanged(r.Context(), mc.Tenant, id, in.Kind, event.PolicyOpUpdated, in.Enabled)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeletePolicy deletes a governance policy. Admin-tier, self-audited;
// invalidates the ABAC cache after commit.
func (m *Module) handleDeletePolicy(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid id"))
		return
	}
	// The kind is read inside the transaction; captured so the post-commit
	// policy.changed event can carry it.
	var (
		deletedKind string
		advanced    bool
	)
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		p, err := sc.Policies().Get(r.Context(), id)
		if err != nil {
			return err
		}
		if !m.ownsPolicyKind(p.Kind) {
			return store.ErrNotFound
		}
		deletedKind = p.Kind
		advance, err := policyChangeAdvancesAuthorizationEpoch(&p, nil)
		if err != nil {
			return err
		}
		advanced = advance
		if advance {
			// The policy read determines impact; the epoch CAS is the first write.
			if err := advancePolicyAuthorizationEpoch(r.Context(), sc); err != nil {
				return err
			}
		}
		if err := sc.Policies().Delete(r.Context(), id); err != nil {
			return err
		}
		return auditEvent(r.Context(), sc, mc, "governance.policy.delete", model.Kind("core.policy"), id, m.policyAuditMeta(p, map[string]any{"kind": p.Kind}))
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	m.eval.invalidate(mc.Tenant)
	m.reloadGrantsAfterEpochAdvance(r.Context(), mc.Tenant, advanced)
	m.emitPolicyChanged(r.Context(), mc.Tenant, id, deletedKind, event.PolicyOpDeleted, false)
	writeJSON(w, http.StatusNoContent, nil)
}

// reloadGrantsAfterEpochAdvance re-captures the live grant engine after a policy
// write advanced the tenant authorization epoch. The typed evidence path rejects a
// generation older than the stored epoch, so without this every read that asks for a
// receipt answers "undecided" until the process restarts. Every other writer of the
// epoch (inheritance filters, scoped grants, retirement, PDP disable) does the same.
func (m *Module) reloadGrantsAfterEpochAdvance(ctx context.Context, tenant model.TenantID, advanced bool) {
	if advanced {
		m.reloadTenantGrantsLogged(ctx, tenant, FreshnessRecord{})
	}
}

// A replay of a disable preserves the original stored representation too. Older
// policies may omit fields that today's validator expands on the wire.
func (in *policyRequest) keepsDisabledPolicy(stored model.Policy, canon map[string]any) (bool, error) {
	if in.Enabled || in.Name != stored.Name || in.Kind != stored.Kind {
		return false, nil
	}
	equal, err := canonicalPolicySpecsEqual(stored.Spec, canon)
	if equal || err != nil || len(in.Spec) == 0 {
		return equal, err
	}
	var submitted map[string]any
	if err := json.Unmarshal(in.Spec, &submitted); err != nil {
		return false, err
	}
	return canonicalPolicySpecsEqual(stored.Spec, submitted)
}

type unavailablePolicyShape string

func (e unavailablePolicyShape) Error() string { return string(e) }

func writePolicyError(w http.ResponseWriter, err error) {
	var missing unavailablePolicyShape
	if errors.As(err, &missing) {
		writeJSON(w, http.StatusForbidden, api.EditionRequiredBody(license.EditionBusiness, missing.Error()))
	} else if msg, ok := asValidation(err); ok {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
	} else {
		writeStoreError(w, err)
	}
}

func (m *Module) policyAuthoringError(kind string, canon map[string]any) error {
	if kind == policyKindGrantExpiry {
		if !grantExpiryPolicyAvailable() {
			return unavailablePolicyShape("Time-boxed grant policies require Olivares AI Business.")
		}
		if m.grantEdition == nil || !license.EditionCovers(m.grantEdition(), license.EditionBusiness) {
			return api.NewEditionRequired(license.EditionBusiness, "scoped-grants", "Time-boxed grant policy authoring")
		}
		return nil
	}
	if kind != policyKindApproval {
		return nil
	}
	spec, err := parseApprovalSpec(canon)
	if err != nil {
		return validationError(err.Error())
	}
	if withinCommunityApprovalLine(spec) {
		return nil
	}
	if !approvalPolicyAvailable(spec) {
		msg := "Approval policies that change the risk tier or the approval count require Olivares AI Business."
		if spec.usesChangeClass() {
			msg = "Approval policies that depend on what a change touches require Olivares AI Business."
		}
		if spec.usesChangeRecord() {
			msg = "Approval policies bound to a change record require Olivares AI Business."
		}
		if spec.usesFallbackGroup() {
			msg = "Approval policies that send an unanswered request to a fallback group require Olivares AI Business."
		}
		return unavailablePolicyShape(msg)
	}
	if m.businessApprovals != nil {
		return m.businessApprovals()
	}
	return api.NewEditionRequired(license.EditionBusiness, "ent:approval-policies", "Advanced approval policy authoring")
}

// assignmentApprovalAction is the action an approval policy names to govern the assignments of
// provider profiles, provider keys and AI tools (modules/sourcescope AssignmentApprovalAction; a
// module cannot import another, so the strings must stay equal).
const assignmentApprovalAction = "sourcescope.assignment"

// assignmentApproversReachable refuses to save an enabled approval policy that governs the
// assignments of providers and tools (its action, or every action) and asks more distinct
// approvers than there are people who can approve one besides the requester: such a policy would
// hold every assignment for approvals that can never come. The answer names how many there are.
// A deployment that does not count them (UseAssignmentApprovers) saves it.
func (m *Module) assignmentApproversReachable(w http.ResponseWriter, r *http.Request, tenant model.TenantID, in *policyRequest, canon map[string]any) bool {
	if in.Kind != policyKindApproval || !in.Enabled || m.assignmentApprovers == nil {
		return true
	}
	spec, err := parseApprovalSpec(canon)
	if err != nil || spec.RequiredApprovals < 2 || !spec.appliesToAction(assignmentApprovalAction) {
		return true
	}
	approvers, err := m.assignmentApprovers(api.EngineAuthority(r.Context()), tenant)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("the people who can approve an assignment could not be counted, so this approval policy is not saved"))
		return false
	}
	if available := approvers - 1; int64(spec.RequiredApprovals) > available {
		if available < 0 {
			available = 0
		}
		writeJSON(w, http.StatusConflict, errorBodyCode("approvers_unavailable", fmt.Sprintf(
			"This policy asks %d people other than the requester to approve an assignment of a provider or a tool, and this organization has %d people who can approve one, so at most %d besides the requester. Ask for %d or fewer, or give more people that permission first.",
			spec.RequiredApprovals, approvers, available, available)))
		return false
	}
	return true
}

// withinCommunityApprovalLine is the Community line: a policy that asks for one review
// of the matched action. Changing the risk tier or the approval count from the
// action's default, in either direction, or deciding by what a change touches,
// is Business, and so are binding approvals to a change record and sending an
// unanswered request to a fallback group. An explicit tier or quorum equal to the
// default changes nothing. Every edition reads it: Community refuses what is beyond
// it, and the Business build asks its license gate for that.
func withinCommunityApprovalLine(spec approvalSpec) bool {
	if spec.usesChangeClass() || spec.usesChangeRecord() || spec.usesFallbackGroup() {
		return false
	}
	def := defaultActionRiskTier(spec.Match.Action)
	// The empty action matches every action, so no one default describes it.
	if spec.RiskTier != "" && (spec.Match.Action == "" || tierRank(spec.RiskTier) != tierRank(string(def))) {
		return false
	}
	return int64(spec.RequiredApprovals) <= floorRequiredApprovals(1, def)
}
