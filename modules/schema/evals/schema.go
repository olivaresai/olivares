// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package evals declares the tables of modules/evals. It is a Community package: a
// build that withholds modules/evals registers the same tables through its registry
// placeholder, so a binary swap between editions finds them.
package evals

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and tables. All within the 40-char module-table cap:
// the longest, evals_calib_report, is 18 chars. A SUITE is the mutable definition; a
// CASE and a CASE_RESULT are APPEND-ONLY (immutable golden evidence per version — a
// fix is a new suite_version, not an edit); a RUN is MUTABLE (it transitions
// running→terminal, in practice created already-terminal); a BASELINE is mutable
// (re-pinnable, the change self-audited with old/new run refs).
//
// Adds four tables: a CALIB_ITEM is
// a human-labeled reference item (mutable — re-labeling is an audited correction); a
// CALIB_REPORT is one measured judge↔human calibration (append-only evidence); a
// GATE is one CI gate evaluation (mutable only for the governed override, audited);
// a JUDGE_CACHE row is one cached judge verdict keyed by input-hash + judge-model
// pin (append-only; the model pin and prompt version live inside the hash).
const (
	SuiteKind     model.Kind = "evals.suite"
	SuiteTable               = "evals_suite"
	CaseKind      model.Kind = "evals.case"
	CaseTable                = "evals_case"
	RunKind       model.Kind = "evals.run"
	RunTable                 = "evals_run"
	ResultKind    model.Kind = "evals.case_result"
	ResultTable              = "evals_case_result"
	BaseKind      model.Kind = "evals.baseline"
	BaseTable                = "evals_baseline"
	CalItemKind   model.Kind = "evals.calib_item"
	CalItemTable             = "evals_calib_item"
	CalReportKind model.Kind = "evals.calib_report"
	CalReportTbl             = "evals_calib_report"
	GateKind      model.Kind = "evals.gate"
	GateTable                = "evals_gate"
	CacheKind     model.Kind = "evals.judge_cache"
	CacheTable               = "evals_judge_cache"
)

// evals_suite columns — a versioned golden dataset definition (mutable). NOTE:
// "suite_version" NOT "version" — "version" is the engine's reserved optimistic-
// concurrency counter and Register would reject it (docs §2.1).
const (
	ColName       = "name"
	ColDescr      = "description"
	ColSubjKind   = "subject_kind" // agent|model|prompt|session|sandbox_run
	ColScorer     = "scorer"       // id of the default scorer
	ColCriterion  = "criterion"    // rubric/criterion text (no PII/secrets)
	ColPassThresh = "pass_threshold"
	ColRegThresh  = "regression_threshold"
	ColJudgeModel = "judge_model" // model for llm_judge (nullable)
	ColSuiteVer   = "suite_version"
	ColSuiteStat  = "status" // active|archived
)

// evals_case columns — one golden input→expected/criterion case (append-only).
const (
	ColSuiteRef = "suite_ref"
	ColCaseKey  = "case_key"
	ColInput    = "input"    // bounded fixture text (no PII/secrets)
	ColExpected = "expected" // bounded, nullable
	ColWeight   = "weight"
	ColCaseMeta = "metadata"
)

// evals_run columns — one execution of a suite against a subject's outputs
// (mutable: running→terminal).
const (
	ColModelRef    = "model_ref"      // nullable
	ColVariant     = "prompt_variant" // A/B label, nullable
	ColRunStatus   = "status"         // running|completed|degraded|error
	ColTotal       = "total"
	ColPassed      = "passed"
	ColFailed      = "failed"
	ColErrors      = "errors"
	ColSkipped     = "skipped"
	ColScore       = "score"     // mean of scored cases, 0..1
	ColPassRate    = "pass_rate" // passed/(passed+failed)
	ColBaselineRef = "baseline_ref"
	ColRegressed   = "regressed"
	ColDrift       = "drift"
	ColStartedAt   = "started_at"
	ColFinishedAt  = "finished_at" // nullable
	ColLaunchedBy  = "launched_by"
)

// evals_case_result columns — one case outcome within a run (append-only). The raw
// candidate output is NEVER stored: only a one-way detail hash + a clamped label.
const (
	ColRunRef     = "run_ref"
	ColResScorer  = "scorer"
	ColOutcome    = "outcome" // pass|fail|error|skipped
	ColResScore   = "score"
	ColPassedFlag = "passed"
	ColDetailHash = "detail_hash" // one-way hash of output|expected|reason
	ColLabel      = "label"       // short, clamped+scrubbed, for UI
	ColOccurredAt = "occurred_at"
)

// evals_baseline columns — a pinned baseline run per (suite, subject) (mutable).
const (
	ColBaseRunRef = "run_ref"
	ColSubjectRef = "subject_ref"
	ColPinnedBy   = "pinned_by"
)

// evals_calib_item columns — one human-labeled reference item (mutable, audited).
// Like a suite case, the input/output/expected text is an operator-authorized,
// opt-in, NON-PRODUCTION fixture (the contract §2.1 carve-out), clamped before
// Create; the human label is the reference the judge is measured against.
const (
	ColSetName     = "set_name"
	ColOutput      = "output"
	ColHumanPassed = "human_passed"
	ColHumanScore  = "human_score" // optional graded label, nullable
	ColLabeledBy   = "labeled_by"
	ColNotes       = "notes"
)

// evals_calib_report columns — one measured judge↔human calibration (append-only
// evidence). agreement/kappa/sensitivity/specificity are MEASURED on the labeled
// set, never fabricated; *_defined flags mark degenerate statistics as unmeasured
// instead of reporting a fake zero.
const (
	ColItemsTotal  = "items_total"
	ColItemsScored = "items_scored"
	ColItemsError  = "items_error"
	ColAgreement   = "agreement"
	ColAgreeLo     = "agreement_lo"
	ColAgreeHi     = "agreement_hi"
	ColKappa       = "kappa"
	ColKappaOK     = "kappa_defined"
	ColSens        = "sensitivity"
	ColSensN       = "sensitivity_n"
	ColSpec        = "specificity"
	ColSpecN       = "specificity_n"
	ColMeanAbsErr  = "mean_abs_err"
	ColVerbCorr    = "verbosity_corr"
	ColVerbCorrOK  = "verbosity_corr_defined"
	ColTarget      = "target"
	ColKappaFloor  = "kappa_floor"
	ColMeets       = "meets_target"
)

// evals_gate columns — one CI gate evaluation (mutable ONLY for the governed
// override; everything else is written once). reasons is the verdict's structured
// explanation; seed/sampled record the deterministic subset so a re-run is
// reproducible.
const (
	ColStoppedComparison = "stopped_comparison"
	ColVerdict           = "verdict" // pass|fail|warn
	ColReasons           = "reasons" // JSON array of reason codes
	ColSampled           = "sampled"
	ColSeed              = "seed"
	ColCalibRef          = "calibration_ref" // nullable: the report the gate trusted
	ColOverridden        = "overridden"
	ColOverrideBy        = "override_by"
	ColOverrideReason    = "override_reason"
)

// evals_judge_cache columns — one cached judge verdict (append-only). input_hash is
// hashHex(cache-version|judge-model|criterion|input|expected|output): the judge
// model PIN and the prompt version are part of the key, so a model or prompt change
// can never serve a stale verdict.
const (
	ColCacheProtocol = "protocol_evidence"
	ColInputHash     = "input_hash"
	ColReason        = "reason"
)

// Principal declarations shared by several columns below. Each cited line holds
// for every column that uses the declaration.
var (
	// pdeclActorEvidence is the launching or deciding principal's audit actor
	// string ("user:<id>", "token:<id>", or a fixed module/system actor), recorded
	// as provenance and only rendered.
	pdeclActorEvidence  = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	pdeclNoneSuiteRef   = model.None("a suite row id used only for case and pin selection: runs.go:531, baselines.go:114")
	pdeclNoneRunRef     = model.None("an evaluation run id used for result filters, baseline lookups and DTO projection: runs.go:630, comparison.go:131, gate.go:133")
	pdeclNoneSubjectRef = model.None("an evaluated-object ref grouped and projected into eval/finding records, never account resolution: scorecards.go:118, runs.go:209, runs.go:230")
	pdeclNoneScorer     = model.None("a scorer id resolved only in the registered scorer map: scorers.go:103, runs.go:88")
	pdeclNoneJudgeModel = model.None("a judge model ref passed to the Judge and hashed in a cache key: scorers.go:255, gate.go:501")
	pdeclNoneCaseKey    = model.None("a fixture case key clamped and matched as a calibration row key: suites.go:281, calibration.go:164")
	pdeclNoneFixture    = model.None("operator-authored fixture text clamped and passed to a scorer or judge: suites.go:311, runs.go:89, calibration.go:449")
	pdeclNoneSetName    = model.None("a calibration set name matched only as a filter: calibration.go:309")
	pdeclNoneRunStatus  = model.None("a terminal execution status projected into the run DTO and calibration aggregate: runs.go:354, calibration.go:480")
)

// Register declares the ten entities of modules/evals. The module's RegisterSchema, or
// its registry placeholder in a build that withholds it, calls it (the SchemaProvider
// seam). The engine creates the tables, injects base columns and attaches the
// tenant/audit/append-only guards; a module cannot opt out of isolation.
//
// Minimal data (docs/SECURITY-HARDENING.md): the suite criterion and a case input/expected are
// operator-authorized, opt-in, NON-PRODUCTION fixtures (a new carve-out analogous to
// the auth partition, see contract §2.1), bounded by the handler before Create;
// a case result carries only a hash of the candidate output + a clamped label, never
// the raw output (from any source).
func Register(reg store.ExtensionRegistry) error {
	if err := registerComparisonSchema(reg); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind:    SuiteKind,
		Table:   SuiteTable,
		Audited: true, // suite lifecycle (create/archive) is auditable evidence
		Fields: []model.FieldSpec{
			{Name: ColName, Kind: model.KindText, Indexed: true, Principal: model.None("a suite name clamped and projected to the DTO: suites.go:73, suites.go:48")},
			{Name: ColDescr, Kind: model.KindText, Nullable: true, Principal: model.None("suite description prose clamped and projected to the DTO: suites.go:104, suites.go:48")},
			{Name: ColSubjKind, Kind: model.KindText, Principal: model.None("an evaluated-subject kind validated against a closed set: suites.go:79")},
			{Name: ColScorer, Kind: model.KindText, Indexed: true, Principal: pdeclNoneScorer},
			{Name: ColCriterion, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFixture},
			{Name: ColPassThresh, Kind: model.KindFloat},
			{Name: ColRegThresh, Kind: model.KindFloat},
			{Name: ColJudgeModel, Kind: model.KindText, Nullable: true, Principal: pdeclNoneJudgeModel},
			{Name: ColSuiteVer, Kind: model.KindInt},
			{Name: ColSuiteStat, Kind: model.KindText, Indexed: true, Principal: model.None("a suite lifecycle status set to active or archived: suites.go:109, suites.go:221")},
		},
		Indexes: []model.IndexSpec{{
			// One suite per (tenant, name, version). Unique index leads with tenant_id.
			Name:    "evals_suite_uniq",
			Columns: []string{model.ColTenantID, ColName, ColSuiteVer},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       CaseKind,
		Table:      CaseTable,
		AppendOnly: true, // immutable golden evidence per version
		Fields: []model.FieldSpec{
			{Name: ColSuiteRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneSuiteRef},
			{Name: ColSuiteVer, Kind: model.KindInt, Indexed: true},
			{Name: ColCaseKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCaseKey},
			{Name: ColInput, Kind: model.KindText, Principal: pdeclNoneFixture},
			{Name: ColExpected, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFixture},
			{Name: ColWeight, Kind: model.KindFloat},
			{Name: ColCaseMeta, Kind: model.KindJSON, Nullable: true, Principal: model.None("free-form scorer configuration passed to ScoreInput and projected to the case DTO: runs.go:90, suites.go:257")},
		},
		Indexes: []model.IndexSpec{{
			// One case per (tenant, suite, case_key). Unique index leads with tenant_id.
			Name:    "evals_case_uniq",
			Columns: []string{model.ColTenantID, ColSuiteRef, ColCaseKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  RunKind,
		Table: RunTable,
		// MUTABLE (not append-only): a run transitions running→terminal; the canonical
		// immutable evidence is the per-case results + the core EvalResult.
		Fields: []model.FieldSpec{
			{Name: ColSuiteRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneSuiteRef},
			{Name: ColSuiteVer, Kind: model.KindInt},
			{Name: ColSubjKind, Kind: model.KindText, Principal: model.None("an evaluated-object kind projected into scorecards and run DTOs: runs.go:353, scorecards.go:156")},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColModelRef, Kind: model.KindText, Nullable: true, Principal: model.None("a declared candidate model clamped and projected to the run DTO: runs.go:173, runs.go:353")},
			{Name: ColVariant, Kind: model.KindText, Nullable: true, Principal: model.None("an A/B variant label clamped and grouped in scorecards: runs.go:174, scorecards.go:118")},
			{Name: ColScorer, Kind: model.KindText, Principal: pdeclNoneScorer},
			{Name: ColRunStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRunStatus},
			{Name: ColTotal, Kind: model.KindInt},
			{Name: ColPassed, Kind: model.KindInt},
			{Name: ColFailed, Kind: model.KindInt},
			{Name: ColErrors, Kind: model.KindInt},
			{Name: ColSkipped, Kind: model.KindInt},
			{Name: ColScore, Kind: model.KindFloat},
			{Name: ColPassRate, Kind: model.KindFloat},
			{Name: ColBaselineRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneRunRef},
			{Name: ColRegressed, Kind: model.KindBool},
			{Name: ColDrift, Kind: model.KindFloat},
			{Name: ColStartedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColFinishedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColLaunchedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       ResultKind,
		Table:      ResultTable,
		AppendOnly: true, // immutable per-case evidence (hash + label, never raw output)
		Fields: []model.FieldSpec{
			{Name: ColRunRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneRunRef},
			{Name: ColCaseKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCaseKey},
			{Name: ColResScorer, Kind: model.KindText, Principal: pdeclNoneScorer},
			{Name: ColOutcome, Kind: model.KindText, Indexed: true, Principal: model.None("a scorer outcome used only to aggregate results: runs.go:97")},
			{Name: ColResScore, Kind: model.KindFloat},
			{Name: ColPassedFlag, Kind: model.KindBool},
			{Name: ColDetailHash, Kind: model.KindText, Nullable: true, Principal: model.None("a result digest computed from output/expected/reason and projected to the result DTO: runs.go:95, runs.go:682")},
			{Name: ColLabel, Kind: model.KindText, Nullable: true, Principal: model.None("a scorer reason scrubbed and projected as a result label: runs.go:95, runs.go:255, runs.go:683")},
			{Name: ColOccurredAt, Kind: model.KindTimestamp},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:    BaseKind,
		Table:   BaseTable,
		Audited: true, // a baseline pin is a decision; re-pinning is auditable
		Fields: []model.FieldSpec{
			{Name: ColSuiteRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneSuiteRef},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColBaseRunRef, Kind: model.KindUUID, Principal: pdeclNoneRunRef},
			{Name: ColPinnedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
		},
		Indexes: []model.IndexSpec{{
			// One pinned baseline per (tenant, suite, subject). Leads with tenant_id.
			Name:    "evals_baseline_uniq",
			Columns: []string{model.ColTenantID, ColSuiteRef, ColSubjectRef},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:    CalItemKind,
		Table:   CalItemTable,
		Audited: true, // labeling and RE-labeling the human reference are decisions
		Fields: []model.FieldSpec{
			{Name: ColSetName, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSetName},
			{Name: ColCaseKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCaseKey},
			{Name: ColInput, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFixture},
			{Name: ColOutput, Kind: model.KindText, Principal: pdeclNoneFixture},
			{Name: ColExpected, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFixture},
			{Name: ColCriterion, Kind: model.KindText, Nullable: true, Principal: pdeclNoneFixture},
			{Name: ColHumanPassed, Kind: model.KindBool},
			{Name: ColHumanScore, Kind: model.KindFloat, Nullable: true},
			{Name: ColLabeledBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColNotes, Kind: model.KindText, Nullable: true, Principal: model.None("labeler prose clamped and projected to the calibration item DTO: calibration.go:149, calibration.go:76")},
		},
		Indexes: []model.IndexSpec{{
			// One item per (tenant, set, case_key); re-labeling updates in place.
			Name:    "evals_calib_item_uniq",
			Columns: []string{model.ColTenantID, ColSetName, ColCaseKey},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       CalReportKind,
		Table:      CalReportTbl,
		AppendOnly: true, // a measured calibration is immutable evidence
		Fields: []model.FieldSpec{
			{Name: ColSetName, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSetName},
			{Name: ColJudgeModel, Kind: model.KindText, Indexed: true, Principal: pdeclNoneJudgeModel},
			{Name: ColRunStatus, Kind: model.KindText, Principal: pdeclNoneRunStatus},
			{Name: ColItemsTotal, Kind: model.KindInt},
			{Name: ColItemsScored, Kind: model.KindInt},
			{Name: ColItemsError, Kind: model.KindInt},
			{Name: ColAgreement, Kind: model.KindFloat},
			{Name: ColAgreeLo, Kind: model.KindFloat},
			{Name: ColAgreeHi, Kind: model.KindFloat},
			{Name: ColKappa, Kind: model.KindFloat},
			{Name: ColKappaOK, Kind: model.KindBool},
			{Name: ColSens, Kind: model.KindFloat},
			{Name: ColSensN, Kind: model.KindInt},
			{Name: ColSpec, Kind: model.KindFloat},
			{Name: ColSpecN, Kind: model.KindInt},
			{Name: ColMeanAbsErr, Kind: model.KindFloat},
			{Name: ColVerbCorr, Kind: model.KindFloat},
			{Name: ColVerbCorrOK, Kind: model.KindBool},
			{Name: ColTarget, Kind: model.KindFloat},
			{Name: ColKappaFloor, Kind: model.KindFloat},
			{Name: ColMeets, Kind: model.KindBool},
			{Name: ColLaunchedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:    GateKind,
		Table:   GateTable,
		Audited: true, // a gate evaluation and (especially) its override are decisions
		Fields: []model.FieldSpec{
			{Name: ColSuiteRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneSuiteRef},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColRunRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneRunRef},
			{Name: ColBaselineRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneRunRef},
			{Name: ColStoppedComparison, Kind: model.KindJSON, Nullable: true, Principal: comparisonDeclaration()},
			{Name: ColVerdict, Kind: model.KindText, Indexed: true, Principal: model.None("a gate verdict mapped to an effective verdict and projected to the DTO: gate.go:143, gate.go:132")},
			{Name: ColReasons, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]string{}, model.ClassEvidence,
				model.Leaf("[]", model.None("bounded gate reasons appended from comparison diagnostics and projected to the DTO: gate.go:394, gate.go:132")))},
			{Name: ColSampled, Kind: model.KindInt},
			{Name: ColTotal, Kind: model.KindInt},
			{Name: ColSeed, Kind: model.KindText, Nullable: true, Principal: model.None("a sampling seed hashed only to order fixture cases: gate.go:445")},
			{Name: ColJudgeModel, Kind: model.KindText, Nullable: true, Principal: pdeclNoneJudgeModel},
			{Name: ColCalibRef, Kind: model.KindUUID, Nullable: true, Principal: model.None("a calibration report row id written as evidence and projected to the DTO: gate.go:341, gate.go:140")},
			{Name: ColOverridden, Kind: model.KindBool},
			{Name: ColOverrideBy, Kind: model.KindText, Nullable: true, Principal: pdeclActorEvidence},
			{Name: ColOverrideReason, Kind: model.KindText, Nullable: true, Principal: model.None("operator override prose stored and projected to the gate DTO: gate.go:707, gate.go:136")},
			{Name: ColLaunchedBy, Kind: model.KindText, Principal: pdeclActorEvidence},
			{Name: ColOccurredAt, Kind: model.KindTimestamp, Indexed: true},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:       CacheKind,
		Table:      CacheTable,
		AppendOnly: true, // a verdict for a (hash, model-pin) never changes; new prompt ⇒ new hash
		Fields: []model.FieldSpec{
			{Name: ColCacheProtocol, Kind: model.KindJSON, Nullable: true, Principal: model.Nested(cacheProtocolEvidenceDTO{}, model.ClassEvidence,
				model.Leaf("protocol.implementation", model.None("cached scoring protocol compared structurally to the configured protocol: gate.go:532")),
				model.Leaf("protocol.version", model.None("cached scoring protocol compared structurally to the configured protocol: gate.go:532")),
				model.Leaf("protocol.provider", model.None("cached scoring protocol compared structurally to the configured protocol: gate.go:532")),
				model.Leaf("protocol.model", model.None("cached scoring protocol compared structurally to the configured protocol: gate.go:532")),
				model.Leaf("protocol.config_digest", model.None("cached scoring protocol compared structurally to the configured protocol: gate.go:532")),
				model.Leaf("observed_model", model.None("cached observed model retained then compared to the declared scoring model: gate.go:531, comparison.go:282")))},
			{Name: ColInputHash, Kind: model.KindText, Principal: model.None("a judge-input digest used only for a cache lookup: gate.go:501, gate.go:517")},
			{Name: ColJudgeModel, Kind: model.KindText, Principal: pdeclNoneJudgeModel},
			{Name: ColResScore, Kind: model.KindFloat},
			{Name: ColPassedFlag, Kind: model.KindBool},
			{Name: ColReason, Kind: model.KindText, Nullable: true, Principal: model.None("a cached judge reason projected into a verdict and clamped on persistence: gate.go:525, gate.go:570")},
			{Name: ColOccurredAt, Kind: model.KindTimestamp},
		},
		Indexes: []model.IndexSpec{{
			// One cached verdict per (tenant, input_hash); the hash embeds the model
			// pin + prompt version. A duplicate Create is a benign conflict.
			Name:    "evals_judge_cache_uniq",
			Columns: []string{model.ColTenantID, ColInputHash},
			Unique:  true,
		}},
	})
}

const (
	ComparisonKind        = model.Kind("evals.comparison")
	ColComparisonKey      = "comparison_key"
	ColEligible           = "eligible"
	ColComparisonEvidence = "evidence"
)

func comparisonDeclaration() *model.ColumnDecl {
	identity := model.None("comparison identity hashed for equality, never principal resolution: comparison_identity.go:166")
	projection := model.None("immutable receipt provenance projected as JSON, never principal resolution: comparison_store.go:17")
	decision := model.None("typed comparison diagnostics consumed by gate verdict selection: gate.go:389, gate.go:394, gate.go:423")
	mode := model.None("experiment mode selects candidate equality rules: comparison_identity.go:169")
	selection := model.None("selection label controls explicit or pinned baseline resolution: comparison.go:136")
	baseline := model.None("evaluation run reference resolved only in the scoped run repository: comparison.go:150")
	population := model.None("scored population digest compared to the selected fixture population: comparison.go:293")
	observed := model.None("observed provider model compared only to the declared scoring model: comparison.go:301")
	seed := model.None("sampling seed hashes fixture keys to select cases: gate.go:448")
	leaves := []model.LeafDecl{
		model.Leaf("status", decision),
		model.Leaf("reason", decision),
		model.Leaf("mode", mode),
		model.Leaf("selection", selection),
		model.Leaf("baseline_ref", baseline),
		model.Leaf("baseline_evidence_ref", projection),
		model.Leaf("identity.tenant", identity),
		model.Leaf("identity.suite", identity),
		model.Leaf("identity.subject_kind", identity),
		model.Leaf("identity.candidate.subject", identity),
		model.Leaf("identity.candidate.model", identity),
		model.Leaf("identity.candidate.model_source", projection),
		model.Leaf("identity.candidate.variant", identity),
		model.Leaf("identity.protocol.implementation", identity),
		model.Leaf("identity.protocol.version", identity),
		model.Leaf("identity.protocol.provider", identity),
		model.Leaf("identity.protocol.model", identity),
		model.Leaf("identity.protocol.config_digest", identity),
		model.Leaf("identity.rubric_digest", identity),
		model.Leaf("identity.full.digest", identity),
		model.Leaf("identity.selected.digest", identity),
		model.Leaf("identity.seed", seed),
		model.Leaf("identity.sampling", projection),
		model.Leaf("scored.digest", population),
		model.Leaf("changed[]", projection),
		model.Leaf("observed_models[]", observed),
		model.Leaf("cache_basis", projection),
	}
	return model.Nested(comparisonEvidenceDTO{}, model.ClassEvidence, leaves...)
}
func registerComparisonSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{Kind: ComparisonKind, Table: "evals_comparison", AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: ColRunRef, Kind: model.KindUUID, Principal: pdeclNoneRunRef},
			{Name: ColComparisonKey, Kind: model.KindText, Principal: model.None("an identity digest used only as a bounded lookup key: comparison.go:173")},
			{Name: ColEligible, Kind: model.KindBool},
			{Name: ColFinishedAt, Kind: model.KindTimestamp},
			{Name: ColComparisonEvidence, Kind: model.KindJSON, Principal: comparisonDeclaration()},
		}, Indexes: []model.IndexSpec{
			{Name: "evals_comparison_run", Columns: []string{model.ColTenantID, ColRunRef}, Unique: true},
			{Name: "evals_comparison_select", Columns: []string{model.ColTenantID, ColComparisonKey, ColEligible, ColFinishedAt, model.ColID}},
		}})
}

// The wire shapes the principal declarations sample. Each has the fields and JSON names of
// the type modules/evals decodes the stored value into: ComparisonEvidence
// (comparison.go) and cacheProtocolEvidence (gate.go), with their nested types.

type comparisonEvidenceDTO struct {
	Version             int                   `json:"version"`
	Status              string                `json:"status"`
	Reason              string                `json:"reason"`
	Mode                string                `json:"mode"`
	Selection           string                `json:"selection"`
	BaselineRef         string                `json:"baseline_ref,omitempty"`
	BaselineEvidenceRef string                `json:"baseline_evidence_ref,omitempty"`
	Identity            comparisonIdentityDTO `json:"identity"`
	Known               bool                  `json:"known"`
	FirstRun            bool                  `json:"first_run"`
	Complete            bool                  `json:"complete"`
	Scored              populationIdentityDTO `json:"scored"`
	Score               float64               `json:"score"`
	PassRate            float64               `json:"pass_rate"`
	Errors              int                   `json:"errors"`
	Skipped             int                   `json:"skipped"`
	BaselineScore       float64               `json:"baseline_score,omitempty"`
	Drift               float64               `json:"drift"`
	Regressed           bool                  `json:"regressed"`
	PassRateDiff        *passRateDiffDTO      `json:"pass_rate_diff,omitempty"`
	Changed             []string              `json:"changed,omitempty"`
	ObservedModels      []string              `json:"observed_models,omitempty"`
	CacheHits           int                   `json:"cache_hits"`
	CacheBasis          string                `json:"cache_basis,omitempty"`
}

type comparisonIdentityDTO struct {
	Tenant              string                `json:"tenant"`
	Suite               string                `json:"suite"`
	SuiteVersion        int64                 `json:"suite_version"`
	SubjectKind         string                `json:"subject_kind"`
	Candidate           candidateIdentityDTO  `json:"candidate"`
	Protocol            scoringProtocolDTO    `json:"protocol"`
	RubricDigest        string                `json:"rubric_digest"`
	Full                populationIdentityDTO `json:"full"`
	Selected            populationIdentityDTO `json:"selected"`
	Seed                string                `json:"seed,omitempty"`
	SampleSize          int                   `json:"sample_size"`
	Sampling            string                `json:"sampling"`
	PassThreshold       float64               `json:"pass_threshold"`
	RegressionThreshold float64               `json:"regression_threshold"`
}

type candidateIdentityDTO struct {
	Subject     string `json:"subject"`
	Model       string `json:"model"`
	ModelSource string `json:"model_source"`
	Variant     string `json:"variant"`
}

type scoringProtocolDTO struct {
	Implementation string `json:"implementation"`
	Version        string `json:"version"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	ConfigDigest   string `json:"config_digest"`
}

type populationIdentityDTO struct {
	Count  int    `json:"count"`
	Digest string `json:"digest"`
}

type passRateDiffDTO struct {
	BaselinePassed int     `json:"baseline_passed"`
	BaselineN      int     `json:"baseline_n"`
	Passed         int     `json:"passed"`
	N              int     `json:"n"`
	Drop           float64 `json:"drop"`
	DropCI         ciDTO   `json:"drop_ci"`
}

type ciDTO struct {
	Lo float64 `json:"lo"`
	Hi float64 `json:"hi"`
}

type cacheProtocolEvidenceDTO struct {
	Version       int                `json:"version"`
	Protocol      scoringProtocolDTO `json:"protocol"`
	ObservedModel string             `json:"observed_model,omitempty"`
	Known         bool               `json:"known"`
}
