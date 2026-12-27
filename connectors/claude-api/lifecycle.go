// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// This file models MODEL LIFECYCLE per deployment surface (ANT2-03): retirement is
// PER-PLATFORM, not global. The Anthropic-operated surfaces (first-party API, Claude
// Platform on AWS, Foundry) retire a model on a different date than Bedrock and
// Vertex: Sonnet 4 retired 2026-06-15 first-party, 2026-09-14 on Vertex and
// 2026-10-14 on Bedrock. A single "retired" flag would give a false migration
// deadline on half the estate. The registry carries the published schedule (per
// surface: when the model was deprecated there and when it is retired there, and the
// recommended replacement) and a state evaluator (LifecycleStateFor) the gather uses
// to flag deprecated/retired models still IN USE. It also models the param
// DEPRECATION (temperature/top_p/top_k → 400 on Claude 4.7 and later): per
// this is Anthropic's deprecation, NOT a product bug, so the connector PRE-ADVISES (an
// informational finding + the inference client withholds the params), it does not
// "fix" anything. All dates are DECLARED reference data, AsOf-stamped; no retirement
// date is fabricated for a model/surface whose schedule the authority did not publish
// — absence is absence, and a registry hit with no date is "deprecated",
// never a guessed "retired" (deny-closed).
//
// Authority (read 2026-12-22): Anthropic's model-deprecations page for the
// Anthropic-operated surfaces, Amazon Bedrock's "Model lifecycle" page (Legacy and EOL
// dates) for bedrock-runtime, and Google Cloud's partner-model deprecations page.
package claudeapi

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// subjectModelLifecycle is the FindingReport subject for lifecycle/param pre-advice.
const subjectModelLifecycle = "anthropic.model_lifecycle"

// lifecycleAsOf stamps the lifecycle schedule with the day it was last read against the
// providers' pages named at the top of this file.
const lifecycleAsOf = "2026-12-22"

// retirementEntry is a declared lifecycle schedule for a model family, matched by id
// prefix. Only surfaces with a VERIFIED schedule appear in perSurface; a surface absent
// from it has no published retirement date (NOT "never" — unknown, ARCHITECTURE.md).
type retirementEntry struct {
	prefix string
	// perSurface maps surface -> its published dates.
	perSurface surfaceSchedules
	// replacement is the recommended replacement the deprecations page PUBLISHES for
	// the family (carried onto ModelRetirement.ReplacementRef / LifecycleInfo). Empty
	// when it names none.
	replacement string
	// toConfirm lists surfaces where the family is VERIFIED to be deprecated/served
	// but whose retirement date the operating authority has NOT published. It is
	// DESCRIPTIVE only — LifecycleReference materializes it as explicit
	// "to-confirm" rows (empty date) so the matrix never renders absence as "never
	// retires" — and it NEVER feeds the deny-closed evaluators (RetirementsFor /
	// LifecycleStateFor stay date-driven: a surface absent from perSurface is an
	// honest unknown, ARCHITECTURE.md).
	toConfirm []model.Gateway
	// exempt marks a carve-out entry: a LONGER prefix that wins the longest-prefix
	// match purely to shield a still-active id from a broader family entry (e.g.
	// claude-sonnet-4-6 inside the claude-sonnet-4 family). An exempt hit means "no
	// lifecycle schedule", never a date.
	exempt bool
}

// schedule is what one operator published for a family on its surface. An empty date
// means "not published": a retirement can be announced with no date yet
// (claude-mythos-preview), and a partner's retirement date can be known without the day
// it announced it (Sonnet 4 on Vertex).
type schedule struct {
	deprecatedOn string // ISO-8601
	retiresOn    string // ISO-8601
}

// surfaceSchedules maps a surface to its operator's schedule.
type surfaceSchedules map[model.Gateway]schedule

// anthropicOperated builds the schedule of the Anthropic-operated surfaces (direct
// Claude API, Claude Platform on AWS, Foundry): the deprecations page applies to exactly
// those three. Bedrock and Vertex set their own dates and are added with bedrock/vertex.
func anthropicOperated(deprecatedOn, retiresOn string) surfaceSchedules {
	d := schedule{deprecatedOn: deprecatedOn, retiresOn: retiresOn}
	return surfaceSchedules{
		model.GatewayDirect:            d,
		model.GatewayClaudePlatformAWS: d,
		model.GatewayFoundry:           d,
	}
}

// bedrock adds AWS's dates, "Legacy" and "EOL", for the bedrock-runtime endpoint. AWS
// publishes them per region: the EOL recorded here is the LAST commercial region's, so a
// model reads "retired" only once no commercial region serves it. AWS GovCloud (US) can
// differ by a few weeks. bedrock-mantle has served none of the models listed below, so it
// has no dates.
func (s surfaceSchedules) bedrock(legacyOn, eolOn string) surfaceSchedules {
	s[model.GatewayBedrockLegacy] = schedule{deprecatedOn: legacyOn, retiresOn: eolOn}
	return s
}

// vertex adds Google Cloud's dates.
func (s surfaceSchedules) vertex(deprecatedOn, shutDownOn string) surfaceSchedules {
	s[model.GatewayVertex] = schedule{deprecatedOn: deprecatedOn, retiresOn: shutDownOn}
	return s
}

// retirementSchedule is the declared, verified-only lifecycle reference. A date an
// authority did not publish is ABSENT (to-confirm), never fabricated.
var retirementSchedule = []retirementEntry{
	{
		prefix:      "claude-opus-4-5",
		perSurface:  anthropicOperated("2026-11-23", "2027-01-22").bedrock("2026-11-23", "2027-05-23").vertex("2026-11-23", "2027-01-22"),
		replacement: "claude-opus-5-6",
	},
	{
		prefix:      "claude-sonnet-4-5",
		perSurface:  anthropicOperated("2026-09-30", "2026-11-30").bedrock("2026-10-08", "2027-04-08").vertex("2026-09-29", "2026-12-08"),
		replacement: "claude-sonnet-5-6",
	},
	{
		// Covers the alias claude-opus-4-1 and the dated claude-opus-4-1-20250805.
		// Vertex lists claude-opus-4-1@20250805 as deprecated; no date was found
		// → to-confirm (absence, not "never").
		prefix:      "claude-opus-4-1",
		perSurface:  anthropicOperated("2026-06-05", "2026-08-05").bedrock("2026-07-08", "2027-01-08"),
		replacement: "claude-opus-4-8",
		toConfirm:   []model.Gateway{model.GatewayVertex},
	},
	{
		// The dated claude-opus-4-20250514. The "-2025" tail keeps the prefix from
		// catching claude-opus-4-8/4-7/4-6/4-5 (they share "claude-opus-4-", so
		// longest-prefix alone cannot separate them). Vertex lists
		// claude-opus-4@20250514 as deprecated; no date was found → to-confirm.
		prefix:      "claude-opus-4-2025",
		perSurface:  anthropicOperated("2026-04-14", "2026-06-15"),
		replacement: "claude-opus-4-8",
		toConfirm:   []model.Gateway{model.GatewayVertex},
	},
	{
		// The alias claude-opus-4-0 (same model as claude-opus-4-20250514).
		prefix:      "claude-opus-4-0",
		perSurface:  anthropicOperated("2026-04-14", "2026-06-15"),
		replacement: "claude-opus-4-8",
		toConfirm:   []model.Gateway{model.GatewayVertex},
	},
	{
		// Sonnet 4 (claude-sonnet-4-20250514 / alias claude-sonnet-4-0): three
		// operators, three dates. 4.5 has its own entry and 4.6 is shielded below.
		prefix:      "claude-sonnet-4",
		perSurface:  anthropicOperated("2026-04-14", "2026-06-15").bedrock("2026-04-14", "2026-10-14").vertex("", "2026-09-14"),
		replacement: "claude-sonnet-5-5",
	},
	// Carve-out: claude-sonnet-4-6 is active. This longer prefix wins the longest-prefix
	// match so the claude-sonnet-4 family entry never marks it deprecated.
	{prefix: "claude-sonnet-4-6", exempt: true},
	{
		// Deprecated 2026-06-09; its retirement date is "to be announced".
		prefix:      "claude-mythos-preview",
		perSurface:  anthropicOperated("2026-06-09", ""),
		replacement: "claude-mythos-5",
	},
	{
		prefix:      "claude-3-7-sonnet",
		perSurface:  anthropicOperated("2025-10-28", "2026-02-19").bedrock("2026-10-10", "2026-11-13").vertex("2025-11-11", "2026-05-11"),
		replacement: "claude-sonnet-5-5",
	},
	{
		// AWS's lifecycle page no longer lists it, so its date there is to-confirm.
		prefix:      "claude-3-5-haiku",
		perSurface:  anthropicOperated("2025-12-19", "2026-02-19").vertex("2026-01-05", "2026-07-05"),
		replacement: "claude-haiku-4-5-20251001",
		toConfirm:   []model.Gateway{model.GatewayBedrockLegacy},
	},
	{
		prefix:      "claude-3-haiku",
		perSurface:  anthropicOperated("2026-02-19", "2026-04-20").bedrock("2026-03-10", "2026-11-27").vertex("2026-02-23", "2026-08-23"),
		replacement: "claude-haiku-4-5-20251001",
	},
	{
		prefix:      "claude-3-opus",
		perSurface:  anthropicOperated("2025-06-30", "2026-01-05").vertex("2025-06-30", "2025-08-01"),
		replacement: "claude-opus-4-8",
	},
	{
		// Covers both dated ids (20241022 and 20240620) — same schedule.
		prefix:      "claude-3-5-sonnet",
		perSurface:  anthropicOperated("2025-08-13", "2025-10-28").bedrock("2026-10-10", "2026-11-13").vertex("2025-08-20", "2026-02-19"),
		replacement: "claude-sonnet-5-5",
	},
	{
		prefix:      "claude-3-sonnet",
		perSurface:  anthropicOperated("2025-01-21", "2025-07-21").bedrock("2026-10-10", "2026-11-27"),
		replacement: "claude-sonnet-5-5",
	},
	{
		// claude-2.0 / claude-2.1.
		prefix:      "claude-2.",
		perSurface:  anthropicOperated("2025-01-21", "2025-07-21"),
		replacement: "claude-opus-4-8",
	},
}

// lifecycleEntryFor resolves a model id to its lifecycle schedule entry by the
// LONGEST matching prefix. ok is false when the model has no schedule — the common case.
func lifecycleEntryFor(modelID string) (retirementEntry, bool) {
	id := strings.TrimSpace(modelID)
	best := -1
	for i, e := range retirementSchedule {
		if strings.HasPrefix(id, e.prefix) {
			if best < 0 || len(e.prefix) > len(retirementSchedule[best].prefix) {
				best = i
			}
		}
	}
	if best < 0 {
		return retirementEntry{}, false
	}
	e := retirementSchedule[best]
	// An exempt carve-out is not retiring: no schedule (so claude-sonnet-4-6 never
	// reports its predecessor's sunset).
	if e.exempt {
		return retirementEntry{}, false
	}
	return e, true
}

// RetirementsFor returns the per-surface lifecycle schedule for a model id, matched
// by the longest family prefix. Empty when no schedule is known (the common case: a
// model with no published sunset). Each entry is AsOf-stamped so a migration plan
// can weigh staleness, and carries the deprecation date of THAT surface and the
// published replacement.
func RetirementsFor(modelID string) []modelprovider.ModelRetirement {
	e, ok := lifecycleEntryFor(modelID)
	if !ok {
		return nil
	}
	out := make([]modelprovider.ModelRetirement, 0, len(e.perSurface))
	for surface, d := range e.perSurface {
		out = append(out, modelprovider.ModelRetirement{
			Surface:        surface,
			DeprecatedOn:   d.deprecatedOn,
			RetiresOn:      d.retiresOn,
			ReplacementRef: e.replacement,
			AsOf:           lifecycleAsOf,
		})
	}
	sortRetirements(out)
	return out
}

// sortRetirements orders the schedule by surface for a stable, diff-friendly catalog.
func sortRetirements(rs []modelprovider.ModelRetirement) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0 && rs[j-1].Surface > rs[j].Surface; j-- {
			rs[j-1], rs[j] = rs[j], rs[j-1]
		}
	}
}

// LifecycleState is the lifecycle vocabulary of model-deprecations.md
// (Active/Legacy/Deprecated/Retired) collapsed to the three states governance acts
// on: a "legacy" model is not on the deprecations schedule and evaluates as active.
type LifecycleState string

const (
	// LifecycleActive: no registry hit — the model has no published sunset.
	LifecycleActive LifecycleState = "active"
	// LifecycleDeprecated: on the schedule, before the surface's retirement date —
	// or with NO date published for the queried surface (deny-closed: a missing
	// date never escalates to retired).
	LifecycleDeprecated LifecycleState = "deprecated"
	// LifecycleRetired: on/after the surface's retirement date — requests FAIL.
	LifecycleRetired LifecycleState = "retired"
)

// LifecycleInfo is the schedule detail behind a LifecycleStateFor verdict, for the
// queried surface. Empty fields mean "not published" (ARCHITECTURE.md), never zero-values
// invented by the evaluator.
type LifecycleInfo struct {
	// DeprecatedOn is the queried surface's deprecation date ("" = not published for it).
	DeprecatedOn string
	// RetiresOn is the queried surface's retirement date ("" = not published for it).
	RetiresOn string
	// ReplacementRef is the published recommended replacement ("" = none named).
	ReplacementRef string
	// AsOf stamps when the schedule was recorded.
	AsOf string
}

// LifecycleStateFor evaluates the declared lifecycle registry for a model id on one
// deployment surface at a given instant. No registry hit = active. A hit is
// deprecated until the queried surface's retirement date and retired on/after it;
// a hit with no date for the queried surface stays deprecated — deny-closed, the
// evaluator never guesses a retirement the authority did not publish (ARCHITECTURE.md).
func LifecycleStateFor(modelID string, surface model.Gateway, now time.Time) (LifecycleState, LifecycleInfo) {
	e, ok := lifecycleEntryFor(modelID)
	if !ok {
		return LifecycleActive, LifecycleInfo{}
	}
	info := LifecycleInfo{
		DeprecatedOn:   e.perSurface[surface].deprecatedOn,
		RetiresOn:      e.perSurface[surface].retiresOn,
		ReplacementRef: e.replacement,
		AsOf:           lifecycleAsOf,
	}
	if info.RetiresOn != "" {
		if d, err := time.Parse("2006-01-02", info.RetiresOn); err == nil && !now.Before(d) {
			return LifecycleRetired, info
		}
	}
	return LifecycleDeprecated, info
}

// lifecycleRetirementSoon is the migration-urgency window: a deprecated model whose
// retirement date falls within this horizon grades High instead of Medium (the
// deprecations policy guarantees >=60 days notice; 30 days marks the late half).
const lifecycleRetirementSoon = 30 * 24 * time.Hour

// deprecatedModelFinding builds the ONE deprecated_model_in_use finding for a model
// observed in use whose lifecycle state on the connector's surface is deprecated or
// retired. Severity grades the migration urgency: retired = Critical
// (requests FAIL), deprecated with retirement within lifecycleRetirementSoon = High,
// otherwise Medium (including a hit with no published date — deny-closed). The title
// is short and non-sensitive (model id + dates only); the schedule tuple travels as
// a hash. ok is false for an active model.
func deprecatedModelFinding(modelID string, surface model.Gateway, now time.Time) (model.FindingReport, bool) {
	state, info := LifecycleStateFor(modelID, surface, now)
	if state == LifecycleActive {
		return model.FindingReport{}, false
	}
	sev := model.SeverityMedium
	var title string
	switch {
	case state == LifecycleRetired:
		sev = model.SeverityCritical
		title = "Retired model still in use: " + modelID + " retired " + info.RetiresOn + " on " + string(surface)
	case info.RetiresOn != "":
		title = "Deprecated model in use: " + modelID + " retires " + info.RetiresOn + " on " + string(surface)
		if d, err := time.Parse("2006-01-02", info.RetiresOn); err == nil && !d.After(now.Add(lifecycleRetirementSoon)) {
			sev = model.SeverityHigh
		}
	default:
		title = "Deprecated model in use: " + modelID + " (retirement date unpublished) on " + string(surface)
	}
	if info.ReplacementRef != "" {
		title += " (replacement: " + info.ReplacementRef + ")"
	}
	return model.FindingReport{
		Kind:        "deprecated_model_in_use",
		Severity:    sev,
		SubjectKind: subjectModelLifecycle,
		SubjectRef:  modelID,
		Title:       title,
		DetailHash: redact.Hash(modelID + "|" + string(surface) + "|" + info.DeprecatedOn + "|" +
			info.RetiresOn + "|" + info.ReplacementRef + "|" + string(state)),
		OccurredAt: now,
	}, true
}

// modelRecorder wraps the gather sink and records the DISTINCT model id of every
// CostSample that passes through it — the usage rows, billed cost rows and Claude
// Code model_breakdown spans all emit CostSamples — so the lifecycle check after the
// pulls covers exactly the models observed IN USE this gather. It records and
// forwards; it never mutates an observation.
type modelRecorder struct {
	sink sdk.Sink
	seen map[string]struct{}
}

// newModelRecorder wraps sink with model-id recording.
func newModelRecorder(sink sdk.Sink) *modelRecorder {
	return &modelRecorder{sink: sink, seen: map[string]struct{}{}}
}

// Emit records a CostSample's model ref and forwards the observation unchanged.
func (r *modelRecorder) Emit(ctx context.Context, o model.Observation) error {
	if cs, ok := o.(model.CostSample); ok && cs.ModelRef != "" {
		r.seen[cs.ModelRef] = struct{}{}
	}
	return r.sink.Emit(ctx, o)
}

// models returns the recorded ids SORTED, so finding emission is deterministic.
func (r *modelRecorder) models() []string {
	out := make([]string, 0, len(r.seen))
	for id := range r.seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// emitLifecycleFindings emits one deprecated_model_in_use finding per observed model
// whose lifecycle state on the connector's configured surface is deprecated or
// retired. modelIDs must be the recorder's sorted set (deterministic order).
func (s *Source) emitLifecycleFindings(ctx context.Context, sink sdk.Sink, modelIDs []string) error {
	at := s.clock().UTC()
	surface := s.surface().Gateway
	for _, id := range modelIDs {
		f, ok := deprecatedModelFinding(id, surface, at)
		if !ok {
			continue
		}
		if err := sink.Emit(ctx, f); err != nil {
			return err
		}
	}
	return nil
}

// RejectsSamplingParams reports whether a model rejects a non-default temperature/
// top_p/top_k with a 400 (ANT2-03 param-deprecation): "Claude 4.7 and later models and
// Claude Mythos Preview", in the words of the deprecations page. It is the signal the
// inference client uses to WITHHOLD those params (pre-advice), and the catalog uses to
// emit the informational deprecation finding — it is Anthropic's deprecation, not a
// product bug, so it is surfaced, never silently worked around. An id that
// names no version returns false.
func RejectsSamplingParams(modelID string) bool {
	id := strings.TrimSpace(modelID)
	if strings.HasPrefix(id, "claude-mythos-preview") {
		return true
	}
	major, minor, ok := claudeVersion(id)
	return ok && (major > 4 || major == 4 && minor >= 7)
}

// claudeVersion reads the version from "claude-<family>-<major>[-<minor>][-<date>]", the
// form of every Claude id since Claude 4 (claude-opus-4-8, claude-sonnet-5,
// claude-haiku-5-5-20261001). A snapshot date is not a minor version: claude-sonnet-5
// and claude-sonnet-5-20260630 are both 5.0. ok is false for any other form, which
// includes the older claude-3-5-sonnet.
func claudeVersion(id string) (major, minor int, ok bool) {
	rest, ok := strings.CutPrefix(id, "claude-")
	if !ok {
		return 0, 0, false
	}
	rest, _, _ = strings.Cut(rest, "@") // Google's form puts the date after an "@"
	parts := strings.Split(rest, "-")
	if len(parts) < 2 || isDigits(parts[0]) || !isVersionPart(parts[1]) {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(parts[1])
	if len(parts) > 2 && isVersionPart(parts[2]) {
		minor, _ = strconv.Atoi(parts[2])
	}
	return major, minor, true
}

// isVersionPart reports whether s is a major or minor version and not a snapshot date.
func isVersionPart(s string) bool { return isDigits(s) && len(s) <= 2 }

// samplingRejectors names, for people, the models RejectsSamplingParams answers true for.
const samplingRejectors = "Claude 4.7 and later, Claude Mythos Preview"

// samplingDeprecationFinding emits an informational PRE-ADVICE finding when the
// declared catalog contains models that reject non-default temperature/top_p/top_k
// (samplingRejectors) — so an operator migrating a model id is warned
// BEFORE the 400, not after (ANT2-03). It is Anthropic's deprecation, not a product
// bug: the finding informs, it does not claim a fix. It is independent
// of any credential (declared knowledge), so it is emitted even in offline mode. ok
// is false when no declared model is affected.
func samplingDeprecationFinding(at time.Time) (model.FindingReport, bool) {
	var affected []string
	for _, d := range declaredModelIDs {
		if RejectsSamplingParams(d.id) {
			affected = append(affected, d.id)
		}
	}
	if len(affected) == 0 {
		return model.FindingReport{}, false
	}
	return model.FindingReport{
		Kind:        "deprecation",
		Severity:    model.SeverityInfo,
		SubjectKind: subjectModelLifecycle,
		SubjectRef:  "sampling_params",
		Title:       "Models reject non-default temperature/top_p/top_k (" + samplingRejectors + ") — withhold these params",
		DetailHash:  redact.Hash("claude-4.7+/mythos-preview reject temperature/top_p/top_k with 400; affected=" + strings.Join(affected, ",") + " (ANT2-03; Anthropic deprecation, not a product bug)"),
		OccurredAt:  at,
	}, true
}
