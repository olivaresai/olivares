// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package reporting declares the tables of modules/reporting. It is a Community
// package: a build that withholds modules/reporting registers the same tables
// through its registry placeholder, so a binary swap between editions finds them.
package reporting

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The tables hold scheduled reports, their run history, per-tenant branding and
// operator-uploaded custom templates. Both editions register them, so an in-place
// swap between editions on the same data directory never lands in a partial
// upgrade. The store-backed providers over these tables are Business; a Community
// build wires none, so the tables stay empty there.

const (
	ScheduleKind    model.Kind = "reporting.schedule"
	ScheduleTable              = "reporting_schedule"
	ScheduleRunKind model.Kind = "reporting.schedule_run"
	ScheduleRunTbl             = "reporting_schedule_run" // 22 chars (< 40 cap)
	BrandingKind    model.Kind = "reporting.branding"
	BrandingTable              = "reporting_branding"
	TemplateKind    model.Kind = "reporting.template"
	TemplateTable              = "reporting_template"
	// The e-mail of scheduled reports (schedule_mail.go) adds two tables rather
	// than columns: an existing entity never changes.
	RecipientKind  model.Kind = "reporting.schedule_recipient"
	RecipientTable            = "reporting_schedule_recipient" // 28 chars
	DeliveryKind   model.Kind = "reporting.schedule_delivery"
	DeliveryTable             = "reporting_schedule_delivery" // 27 chars
)

// reporting.schedule columns.
const (
	ColSchedReportType = "report_type"
	ColSchedFormat     = "format"
	ColSchedCron       = "cron"
	ColSchedFramework  = "framework"
	ColSchedTeam       = "team"
	ColSchedLocale     = "locale"
	ColSchedEnabled    = "enabled"
)

// reporting.schedule_run columns.
const (
	ColRunScheduleID = "schedule_id"
	ColRunReportType = "report_type"
	ColRunFormat     = "format"
	ColRunRanAt      = "ran_at"
	ColRunStatus     = "status"
	ColRunError      = "error"
	ColRunOutput     = "output"
)

// reporting.schedule_recipient columns (one row per (schedule, member)).
const (
	ColRcptScheduleID = "schedule_id"
	ColRcptUserID     = "user_id"
)

// reporting.schedule_delivery columns (one row per run that had recipients).
const (
	ColDlvRunID      = "run_id"
	ColDlvScheduleID = "schedule_id"
	ColDlvStatus     = "status"
	ColDlvRecipients = "recipients"
	ColDlvSent       = "sent"
	ColDlvFailed     = "failed"
	ColDlvAttempts   = "attempts"
	ColDlvReason     = "reason"
)

// reporting.branding columns (one row per tenant).
const (
	ColBrandLogo      = "logo_path"
	ColBrandPrimary   = "primary_color"
	ColBrandSecondary = "secondary_color"
	ColBrandFooter    = "footer_text"
	ColBrandCompany   = "company_name"
)

// reporting.template columns (one row per (tenant, report_type)).
const (
	ColTmplReportType = "report_type"
	ColTmplHTML       = "html"
)

// Principal declarations shared by more than one column below.
var (
	// pdeclNoneReportType is a built-in report type from a closed set.
	pdeclNoneReportType = model.None("a closed report-type set: api.go:29-34, enterprise.go:183, enterprise.go:336")
	// pdeclNoneBranding is a branding display value, only placed into rendered reports or returned by the branding read.
	pdeclNoneBranding = model.None("a stored branding display value returned by the branding read, never resolved to a principal: enterprise.go:270, enterprise.go:277")
)

// Register declares the reporting tables. Additive (new tables only); it never
// alters an existing entity.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ScheduleKind,
		Table: ScheduleTable,
		Fields: []model.FieldSpec{
			{Name: ColSchedReportType, Kind: model.KindText, Indexed: true, Principal: pdeclNoneReportType},
			{Name: ColSchedFormat, Kind: model.KindText, Principal: model.None("a closed format set html|pdf: enterprise.go:187-189, types.go:29-30")},
			{Name: ColSchedCron, Kind: model.KindText, Principal: model.None("a cron spec, validated before storage: enterprise.go:190, cron.go:24")},
			{Name: ColSchedFramework, Kind: model.KindText, Nullable: true, Principal: model.None("a stored framework filter returned in schedule metadata, never resolved to a principal: types.go:228, enterprise.go:170")},
			{Name: ColSchedTeam, Kind: model.KindText, Nullable: true, Principal: model.None("a stored team filter returned in schedule metadata, never resolved to a principal: types.go:229, enterprise.go:170")},
			{Name: ColSchedLocale, Kind: model.KindText, Nullable: true, Principal: model.None("a stored locale key returned in schedule metadata, never resolved to a principal: types.go:230, enterprise.go:170")},
			{Name: ColSchedEnabled, Kind: model.KindBool},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:         ScheduleRunKind,
		Preservation: model.PreservationMaterial,
		Table:        ScheduleRunTbl,
		Fields: []model.FieldSpec{
			{Name: ColRunScheduleID, Kind: model.KindText, Indexed: true, Principal: model.None("a schedule row id or a reserved digest-cadence id: enterprise.go:482, enterprise.go:455")},
			{Name: ColRunReportType, Kind: model.KindText, Principal: model.None("a report type rendered in run metadata, never resolved to a principal: enterprise.go:483, enterprise.go:457, enterprise.go:234")},
			{Name: ColRunFormat, Kind: model.KindText, Principal: model.None("a closed format set html|pdf|json: enterprise.go:484, enterprise.go:187-189, enterprise.go:458")},
			{Name: ColRunRanAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColRunStatus, Kind: model.KindText, Principal: model.None("a closed status set ok|failed: enterprise.go:461-468, enterprise.go:489-493")},
			{Name: ColRunError, Kind: model.KindText, Nullable: true, Principal: model.None("a render or gather error message, listed only: enterprise.go:461-466, enterprise.go:489-491, enterprise.go:232")},
			{Name: ColRunOutput, Kind: model.KindBytes, Nullable: true, Principal: model.Scan(model.ClassEvidence)},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  RecipientKind,
		Table: RecipientTable,
		Fields: []model.FieldSpec{
			{Name: ColRcptScheduleID, Kind: model.KindText, Indexed: true, Principal: model.None("a schedule row id: enterprise.go:253")},
			// Not counted: a recipient holds no authority or duty in the tenant. The
			// id is resolved at every send and mails only an active, unsuspended
			// member (schedule_mail.go:168-178), so a retired account's id reaches no one.
			{Name: ColRcptUserID, Kind: model.KindText, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:         DeliveryKind,
		Preservation: model.PreservationMaterial,
		Table:        DeliveryTable,
		Fields: []model.FieldSpec{
			{Name: ColDlvRunID, Kind: model.KindText, Indexed: true, Principal: model.None("a schedule run row id, listed with its run: enterprise.go:277-294")},
			{Name: ColDlvScheduleID, Kind: model.KindText, Indexed: true, Principal: model.None("a schedule row id, for the cascade on delete: enterprise.go:277-294")},
			{Name: ColDlvStatus, Kind: model.KindText, Principal: model.None("a closed delivery status set: schedule_mail.go:34-39")},
			{Name: ColDlvRecipients, Kind: model.KindInt},
			{Name: ColDlvSent, Kind: model.KindInt},
			{Name: ColDlvFailed, Kind: model.KindInt},
			{Name: ColDlvAttempts, Kind: model.KindInt},
			{Name: ColDlvReason, Kind: model.KindText, Nullable: true, Principal: model.None("a closed delivery reason set: schedule_mail.go:42-49")},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  BrandingKind,
		Table: BrandingTable,
		Fields: []model.FieldSpec{
			{Name: ColBrandLogo, Kind: model.KindText, Nullable: true, Principal: pdeclNoneBranding},
			{Name: ColBrandPrimary, Kind: model.KindText, Nullable: true, Principal: pdeclNoneBranding},
			{Name: ColBrandSecondary, Kind: model.KindText, Nullable: true, Principal: pdeclNoneBranding},
			{Name: ColBrandFooter, Kind: model.KindText, Nullable: true, Principal: pdeclNoneBranding},
			{Name: ColBrandCompany, Kind: model.KindText, Nullable: true, Principal: pdeclNoneBranding},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  TemplateKind,
		Table: TemplateTable,
		Fields: []model.FieldSpec{
			{Name: ColTmplReportType, Kind: model.KindText, Indexed: true, Principal: pdeclNoneReportType},
			{Name: ColTmplHTML, Kind: model.KindText, Principal: model.None("stored operator-authored report markup returned as bytes, never resolved to a principal: enterprise.go:314, enterprise.go:323-325")},
		},
	})
}
