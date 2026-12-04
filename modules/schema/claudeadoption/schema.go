// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package claudeadoption declares the tables of modules/claudeadoption. It is a Community package:
// a build that withholds modules/claudeadoption registers the same tables through its
// registry placeholder, so a binary swap between editions finds every table.
package claudeadoption

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// AdoptionMetricKind is the module's owned read-model entity: one row per
// (subject, metric, day, dimension-tuple), the dedup/upsert guard AND the by-name
// aggregation substrate. The table is NOT audited — it is high-frequency automated bus
// ingestion (like the FinOps cost read-model), and its reads are RBAC-gated at the API.
const AdoptionMetricKind model.Kind = "adoption.metric"

// AdoptionMetricTable is part of the table declarations of this package.
const AdoptionMetricTable = "adoption_metric"

// AdoptionDiscrepancyCheckKind is the module-owned ingest-time dedup marker for the
// official-vs-observed comparison. It is intentionally tiny: one row per tenant/day,
// stamped after the previous UTC day has been evaluated, with only a coarse verdict
// summary. The detailed per-metric tuple is used only to hash the emitted finding detail.
const AdoptionDiscrepancyCheckKind model.Kind = "adoption.discrepancy_check"

// AdoptionDiscrepancyCheckTable is part of the table declarations of this package.
const AdoptionDiscrepancyCheckTable = "adoption_discrepancy_check"

// Read-model columns.
const (
	// ColNK is the natural key (subject_kind/subject_ref/metric_name/day + canonical
	// dimensions) — the unique upsert guard so a re-pulled day or a re-delivered delta
	// folds onto the SAME row instead of double-counting.
	ColNK          = "nk"
	ColSubjectKind = "subject_kind"
	ColSubjectRef  = "subject_ref"
	ColMetricName  = "metric_name"
	ColDay         = "day" // UTC calendar day, YYYY-MM-DD
	// Promoted dimensions (the axes the dashboard slices on; nullable — a metric carries
	// only the ones that apply). dim_type = added/removed | input/output/cacheRead/
	// cacheCreation | user/cli; dim_tool = Edit/MultiEdit/Write/NotebookEdit; dim_decision
	// = accept/reject; dim_model = the model id (token-mix).
	ColDimType     = "dim_type"
	ColDimTool     = "dim_tool"
	ColDimDecision = "dim_decision"
	ColDimModel    = "dim_model"
	// ColTeam is the operator-supplied team label (from OTEL_RESOURCE_ATTRIBUTES);
	// empty when the source carries no team (the Analytics per-developer feed does not).
	ColTeam = "team"
	// ColSource is the originating connector (provenance/coverage display); not in the key.
	ColSource = "source"
	ColUnit   = "unit"
	// ColValue is the accumulated (delta SUM) or snapshot (latest/max) measure.
	ColValue = "value"
	// ColAdditive is 1 when the row sums delta increments, 0 when it holds a snapshot.
	ColAdditive = "additive"
	// ColLastAt is the high-water of contributing datapoint instants: an additive sample
	// older-or-equal is a duplicate/out-of-order re-delivery and is dropped (idempotency).
	ColLastAt = "last_at"

	// Discrepancy-check marker columns. ColCheckDay is the natural key within a tenant;
	// ColCheckVerdict stores coarse JSON such as material_count/worst_metric, never the
	// raw per-metric comparison tuple that feeds the FindingReport.DetailHash.
	ColCheckDay       = "day"
	ColCheckEvaluated = "evaluated_at"
	ColCheckVerdict   = "verdict_summary"
)

// Principal declarations of the text and JSON columns above: what each stored
// value says about accounts, with the reader lines that show it.
var (
	PdeclNoneNK          = model.None("a SHA-256 digest of the natural key, compared only for dedup: ingest.go:144, ingest.go:131")
	PdeclNoneSubjectKind = model.None("a metric subject class, compared only with the fixed lens kinds: aggregate.go:83, api.go:233")
	// A developer subject is a reported email or key name; other subjects are
	// session or organization references. It is matched against every alias.
	PdeclScanSubjectRef  = model.Scan(model.ClassEvidence)
	PdeclNoneMetricName  = model.None("a metric name from the closed recognized set: contract.go:32, ingest.go:37")
	PdeclNoneDay         = model.None("a UTC calendar day (YYYY-MM-DD): ingest.go:40, ingest.go:81")
	PdeclNoneDimType     = model.None("a breakdown type compared only with fixed type values: aggregate.go:42, aggregate.go:73")
	PdeclNoneDimTool     = model.None("a tool name, tallied and rendered only: aggregate.go:54, aggregate.go:126")
	PdeclNoneDimDecision = model.None("an edit decision compared only with the reject value: aggregate.go:60")
	PdeclNoneDimModel    = model.None("a model id, summed per model and rendered: aggregate.go:79, aggregate.go:106")
	PdeclNoneTeam        = model.None("an operator team label, grouped and rendered only: aggregate.go:86, api.go:140")
	PdeclNoneSource      = model.None("the name of the publishing connector, written only: adoption.go:111, ingest.go:121")
	PdeclNoneUnit        = model.None("a measure unit label, written only: ingest.go:122")
	PdeclVerdictSummary  = model.Nested(DiscrepancyVerdictSummary{}, model.ClassEvidence,
		model.Leaf("day", model.None("the evaluated UTC day: discrepancy.go:80, discrepancy.go:339")),
		model.Leaf("worst_metric", model.None("a metric name from the fixed comparison set: discrepancy.go:47, discrepancy.go:340")),
		model.Leaf("severity", model.None("a finding severity from a closed set: discrepancy.go:265, sdk/model/enums.go:153")),
		model.Leaf("directions{key}", model.None("a comparison direction from a closed set, or the truncation marker: discrepancy.go:30, discrepancy.go:109, discrepancy.go:334")),
		model.Leaf("thresholds.floor{key}", model.None("a metric name from the fixed comparison set: discrepancy.go:47, discrepancy.go:372")),
	)
)

// Register declares the adoption read-model entity. One unique row per natural
// key (per tenant), so a re-pulled Analytics day or a re-delivered OTLP delta is an
// upsert, never a second row that double-counts.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  AdoptionMetricKind,
		Table: AdoptionMetricTable,
		Fields: []model.FieldSpec{
			{Name: ColNK, Kind: model.KindText, Principal: PdeclNoneNK},
			{Name: ColSubjectKind, Kind: model.KindText, Indexed: true, Principal: PdeclNoneSubjectKind},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: PdeclScanSubjectRef},
			{Name: ColMetricName, Kind: model.KindText, Indexed: true, Principal: PdeclNoneMetricName},
			{Name: ColDay, Kind: model.KindText, Indexed: true, Principal: PdeclNoneDay},
			{Name: ColDimType, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDimType},
			{Name: ColDimTool, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDimTool},
			{Name: ColDimDecision, Kind: model.KindText, Nullable: true, Principal: PdeclNoneDimDecision},
			{Name: ColDimModel, Kind: model.KindText, Nullable: true, Indexed: true, Principal: PdeclNoneDimModel},
			{Name: ColTeam, Kind: model.KindText, Nullable: true, Indexed: true, Principal: PdeclNoneTeam},
			{Name: ColSource, Kind: model.KindText, Nullable: true, Principal: PdeclNoneSource},
			{Name: ColUnit, Kind: model.KindText, Nullable: true, Principal: PdeclNoneUnit},
			{Name: ColValue, Kind: model.KindInt},
			{Name: ColAdditive, Kind: model.KindInt},
			{Name: ColLastAt, Kind: model.KindTimestamp},
		},
		Indexes: []model.IndexSpec{{
			// One row per natural key — the ingestion dedup/upsert guard. Leads with
			// tenant_id so it never couples tenants.
			Name:    "adoption_metric_uniq",
			Columns: []string{model.ColTenantID, ColNK},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  AdoptionDiscrepancyCheckKind,
		Table: AdoptionDiscrepancyCheckTable,
		Fields: []model.FieldSpec{
			{Name: ColCheckDay, Kind: model.KindText, Indexed: true, Principal: PdeclNoneDay},
			{Name: ColCheckEvaluated, Kind: model.KindTimestamp},
			{Name: ColCheckVerdict, Kind: model.KindJSON, Principal: PdeclVerdictSummary},
		},
		Indexes: []model.IndexSpec{{
			// One marker per tenant/day. The ingest hook creates this before doing the
			// bounded previous-day comparison; a concurrent unique-key conflict means
			// another writer won and this ingest skips the secondary work.
			Name:    "adoption_discrepancy_check_uniq",
			Columns: []string{model.ColTenantID, ColCheckDay},
			Unique:  true,
		}},
	})
}

// DiscrepancyVerdictSummary is part of the table declarations of this package.
type DiscrepancyVerdictSummary struct {
	Day           string             `json:"day"`
	Material      bool               `json:"material"`
	MaterialCount int                `json:"material_count"`
	MetricCount   int                `json:"metric_count"`
	WorstMetric   string             `json:"worst_metric,omitempty"`
	WorstRatio    float64            `json:"worst_ratio,omitempty"`
	Severity      sdkmodel.Severity  `json:"severity,omitempty"`
	Directions    map[string]int     `json:"directions,omitempty"`
	Thresholds    DiscrepancySummary `json:"thresholds"`
}

// DiscrepancySummary is part of the table declarations of this package.
type DiscrepancySummary struct {
	Ratio float64          `json:"ratio"`
	Floor map[string]int64 `json:"floor"`
}
