// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package inferenceproxy declares the tables of the inference proxy module (its per-tenant
// config, the inference-egress DLP rules and the apps gateway's device grants). Every
// edition registers them, so what a person stored stays in the store and in a backup where
// the build does not carry the module; its readers live in modules/inferenceproxy and the
// composition root, which the citations below name.
package inferenceproxy

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds.
const (
	ConfigKind      model.Kind = "inferenceproxy.config"
	DLPRuleKind     model.Kind = "inferenceproxy.dlp_rule"
	DeviceGrantKind model.Kind = "inferenceproxy.device_grant"
)

// Their physical tables.
const (
	ConfigTable      = "inferenceproxy_config"
	DLPRuleTable     = "inferenceproxy_dlp_rule"
	DeviceGrantTable = "inferenceproxy_device_grant"
)

// config columns. The config row is a per-tenant SINGLETON (the unique index leads
// with — and is only — tenant_id). Every gate flag defaults to ENABLED so the
// safe behavior is "all gates on"; a tenant relaxes a specific gate explicitly. The
// gate flags are stored only to let a tenant TURN OFF a gate. DLP starts with tunable
// secret/unscanned deny rules; other underlying gates retain their native activation
// semantics (model-access until the first grant, residency only when region-pinned,
// budget until an enforcing budget). fail_open is the proxy-DOWN posture (per-tenant knob,
// default fail-CLOSED) — a security proxy that cannot decide must not forward.
const (
	ColFailOpen        = "fail_open"           // proxy decision-plane unavailable ⇒ allow (default false = deny)
	ColResponseDLPMode = "response_dlp_mode"   // off | flag | buffer (default buffer)
	ColRecordMandatory = "record_mandatory"    // privileged: no ledger evidence ⇒ deny the forward
	ColGateModelAccess = "gate_model_access"   // run EvaluateModelAccess (default true)
	ColGateBudget      = "gate_budget"         // run CheckBudget (default true)
	ColGateResidency   = "gate_residency"      // run InferenceGeoCompatible (default true)
	ColGateContextWin  = "gate_context_window" // run CheckContextWindowForSurface (default true)
	ColGateDLPRequest  = "gate_dlp_request"    // scan the prompt before forward (default true)
	ColGateDLPResponse = "gate_dlp_response"   // scan the response (default true; mode per ColResponseDLPMode)
	ColUpdatedBy       = "updated_by"

	ColCeilingsEnforce         = "ceilings_enforce"
	ColCeilingMaxTokens        = "ceiling_max_tokens"
	ColCeilingMaxToolUses      = "ceiling_max_tool_uses"
	ColCeilingTaskBudgetTokens = "ceiling_task_budget_tokens"

	// ColRecordMandatoryChosen answers the question ColRecordMandatory cannot: did the
	// operator CHOOSE an evidence posture, or is the value just the default?
	//
	// The precedence rule — a default must not override an explicit operator choice —
	// was first implemented over `Configured`, which only means "this tenant has a
	// config row". A tenant that set the DLP mode and nothing else has it true, so the
	// rule refused to yield for somebody who had never chosen anything: the rule was
	// right and its signal was wrong.
	//
	// NULL is the whole point and it is why this is a new column rather than a widened
	// one: NULL means nobody has decided, and no default may fabricate a decision.
	// Appended LAST and nullable, which is this schema's expand-only growth vehicle
	// (see the note above Register) — the existing columns are untouched.
	ColRecordMandatoryChosen = "record_mandatory_chosen"
)

// dlp_rule columns (the inference-egress DLP policy algebra). class is a
// sensitivity class id (or the reserved "*" / "unscanned"); action is allow | deny.
const (
	ColClass     = "class"
	ColAction    = "action"
	ColNote      = "note"
	ColCreatedBy = "created_by"
)

// device_grant columns. The row carries no bearer material: device_code is an
// opaque polling handle, user_code is the short human approval code, and tenant is
// filled only when an authenticated approver binds the grant to a tenant.
const (
	ColDeviceCode   = "device_code"
	ColUserCode     = "user_code"
	ColGrantState   = "state"
	ColGrantExpires = "expires_at"
	ColApprovedBy   = "approved_by"
	ColGrantTenant  = "tenant"
	ColLastPollAt   = "last_poll_at"
)

// Principal declarations of the text columns above: what each stored value says
// about accounts, with the reader lines that show it. The *_by columns hold the
// writing principal's actor string and are evidence only.
var (
	pdeclNoneResponseDLPMode = model.None("a response-DLP mode from a closed set: policy.go:29, policy.go:324")
	pdeclNoneDLPClass        = model.None("a sensitivity class id, compared only with detected content classes: policy.go:79, policy.go:317")
	pdeclNoneDLPAction       = model.None("a rule action, allow or deny: api.go:340, policy.go:36")
	pdeclNoneDLPNote         = model.None("operator prose, length-bounded and rendered only: api.go:344, api.go:294")
	pdeclNoneDeviceCode      = model.None("an opaque random polling handle, compared only for lookup: cmd/olivares/appsgateway.go:640, devicegrant.go:308")
	pdeclNoneUserCode        = model.None("a random short approval code, compared only for lookup: cmd/olivares/appsgateway.go:648, devicegrant.go:320")
	pdeclNoneGrantState      = model.None("a device grant state from a closed set: devicegrant.go:20, devicegrant.go:124")
	pdeclNoneGrantTenant     = model.None("the approving tenant id, not an account: devicegrant.go:275, cmd/olivares/appsgateway.go:305")
)

// Register declares the module's owned entities. The module's RegisterSchema (the
// engine-side runtime.SchemaProvider seam) and the Community registry placeholder call it
// once, at store construction, before any Scope exists (S02 §7 /). The engine creates
// the tables, injects the base columns and attaches the tenant guards.
//
// Both tables are MINIMAL-DATA by construction: no column can hold a prompt, response,
// secret or matched PII value — only toggles, a class id and an action (docs/SECURITY-HARDENING.md).
// New columns are appended last and nullable when added after release, per the expand-only
// growth vehicle (the boot reconcile, reconcileColumns in sqlstore, ALTER TABLE ADD
// COLUMNs missing nullable fields on an already-migrated DB — for module tables as well as
// core ones). Nullable bool/text/int fields are reconcile-safe; non-nullable additions need
// a hand-authored migration or a safe read-time default.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ConfigKind,
		Table: ConfigTable,
		Fields: []model.FieldSpec{
			{Name: ColFailOpen, Kind: model.KindBool},
			{Name: ColResponseDLPMode, Kind: model.KindText, Principal: pdeclNoneResponseDLPMode},
			{Name: ColRecordMandatory, Kind: model.KindBool},
			{Name: ColGateModelAccess, Kind: model.KindBool},
			{Name: ColGateBudget, Kind: model.KindBool},
			{Name: ColGateResidency, Kind: model.KindBool},
			{Name: ColGateContextWin, Kind: model.KindBool},
			{Name: ColGateDLPRequest, Kind: model.KindBool},
			{Name: ColGateDLPResponse, Kind: model.KindBool},
			{Name: ColUpdatedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColCeilingsEnforce, Kind: model.KindBool, Nullable: true},
			{Name: ColCeilingMaxTokens, Kind: model.KindInt, Nullable: true},
			{Name: ColCeilingMaxToolUses, Kind: model.KindInt, Nullable: true},
			{Name: ColCeilingTaskBudgetTokens, Kind: model.KindInt, Nullable: true},
			{Name: ColRecordMandatoryChosen, Kind: model.KindBool, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			// One config row per tenant (a singleton). The unique index is tenant_id
			// alone — exactly one row per tenant — so an upsert reads/updates the same row.
			Name:    "inferenceproxy_config_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:  DLPRuleKind,
		Table: DLPRuleTable,
		Fields: []model.FieldSpec{
			{Name: ColClass, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDLPClass},
			{Name: ColAction, Kind: model.KindText, Principal: pdeclNoneDLPAction},
			{Name: ColNote, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDLPNote},
			{Name: ColCreatedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
		},
		Indexes: []model.IndexSpec{{
			// One rule per (tenant, class). Leads with tenant_id.
			Name:    "inferenceproxy_dlp_rule_uniq",
			Columns: []string{model.ColTenantID, ColClass},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind:  DeviceGrantKind,
		Table: DeviceGrantTable,
		Fields: []model.FieldSpec{
			{Name: ColDeviceCode, Kind: model.KindText, Indexed: true, Principal: pdeclNoneDeviceCode},
			{Name: ColUserCode, Kind: model.KindText, Indexed: true, Principal: pdeclNoneUserCode},
			{Name: ColGrantState, Kind: model.KindText, Indexed: true, Principal: pdeclNoneGrantState},
			{Name: ColGrantExpires, Kind: model.KindTimestamp},
			{Name: ColApprovedBy, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColGrantTenant, Kind: model.KindText, Nullable: true, Principal: pdeclNoneGrantTenant},
			{Name: ColLastPollAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{
			{
				Name:    "inferenceproxy_device_grant_device_uniq",
				Columns: []string{model.ColTenantID, ColDeviceCode},
				Unique:  true,
			},
			{
				Name:    "inferenceproxy_device_grant_user_uniq",
				Columns: []string{model.ColTenantID, ColUserCode},
				Unique:  true,
			},
		},
	})
}
