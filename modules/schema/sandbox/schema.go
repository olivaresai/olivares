// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package sandbox declares the tables of modules/sandbox. It is a Community package:
// a build that withholds modules/sandbox registers the same tables through its
// registry placeholder, so a binary swap between editions finds them.
package sandbox

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and tables. All within the 40-char module-table cap:
// the longest, sandbox_comparison, is 18 chars. A SCENARIO is the mutable fixture; a
// RUN is mutable (running→terminal — updated at completion); OUTPUTS and COMPARISONS
// are APPEND-ONLY because they are immutable evidence (a per-step output and a
// deploy decision, docs/SECURITY-HARDENING.md) a later run/decision is compared against.
const (
	ScenarioKind    model.Kind = "sandbox.scenario"
	ScenarioTable              = "sandbox_scenario"
	RunKind         model.Kind = "sandbox.run"
	RunTable                   = "sandbox_run"
	OutputKind      model.Kind = "sandbox.output"
	OutputTable                = "sandbox_output"
	ComparisonKind  model.Kind = "sandbox.comparison"
	ComparisonTable            = "sandbox_comparison"
	// A SANDBOX is a throwaway machine a person starts from an image, with limits and
	// a time to live; it is mutable (its state moves) and is deleted when it is removed
	// or expires. A COMMAND is one command run in a sandbox, created running and updated
	// with its exit code and duration; it goes with its sandbox.
	MachineKind  model.Kind = "sandbox.machine"
	MachineTable            = "sandbox_machine"
	CommandKind  model.Kind = "sandbox.command"
	CommandTable            = "sandbox_command"
)

// sandbox_scenario columns — a synthetic, operator-authored fixture (steps + mocks).
const (
	ColName        = "name"
	ColDescription = "description"
	ColSubjectKind = "subject_kind"
	ColSteps       = "steps" // json: synthetic input sequence
	ColMocks       = "mocks" // json: simulated MCP/resource responses (no secrets)
	ColSpecHash    = "spec_hash"
	ColScenStatus  = "status" // "active" | "archived"
)

// sandbox_run columns — one execution's lifecycle aggregate (mutable: running→
// terminal). NOT append-only: it is updated when the run terminates.
const (
	ColScenarioRef = "scenario_ref"
	ColKind        = "kind" // "scenario" | "replay" | "compare"
	ColSubjectRef  = "subject_ref"
	ColLiveRef     = "live_ref"
	ColVariant     = "variant"
	ColRunner      = "runner" // "inproc-mock" | "container" | ...
	ColIsolated    = "isolated"
	ColRunStatus   = "run_status" // "running" | "completed" | "degraded" | "error"
	ColStepsTotal  = "steps_total"
	ColStepsOK     = "steps_ok"
	ColStepsError  = "steps_error"
	ColOutputsHash = "outputs_hash"
	ColScore       = "score"
	ColPassed      = "passed"
	ColSuiteRef    = "suite_ref"
	ColDestroyed   = "destroyed"
	ColStartedAt   = "started_at"
	ColFinishedAt  = "finished_at"
	ColLaunchedBy  = "launched_by"
)

// sandbox_output columns — one per-step output (append-only evidence).
const (
	ColRunRef     = "run_ref"
	ColStepKey    = "step_key"
	ColOutput     = "output" // synthetic from mocks; a real backend hashes/clamps/scrubs
	ColMockHit    = "mock_hit"
	ColOccurredAt = "occurred_at"
)

// sandbox_comparison columns — one pre/post-deploy verdict (append-only decision).
const (
	ColBaselineRun   = "baseline_run_ref"
	ColCandidateRun  = "candidate_run_ref"
	ColVerdict       = "verdict" // "improved" | "regressed" | "unchanged" | "inconclusive"
	ColBaselineScore = "baseline_score"
	ColCandScore     = "candidate_score"
	ColDelta         = "delta"
	ColDecidedBy     = "decided_by"
)

// sandbox_machine columns — one throwaway machine (name and started_at are shared above).
const (
	ColImage       = "image"
	ColMemoryMB    = "memory_mb"
	ColCPUs        = "cpus"
	ColNetwork     = "network" // "none" | "organization"
	ColTTLSeconds  = "ttl_seconds"
	ColExpiresAt   = "expires_at"
	ColState       = "state" // machine: "ready" | "stopped" | "failed"; command: "running" | "finished" | "failed" | "timed_out" | "interrupted"
	ColStateReason = "state_reason"
	ColContainer   = "container"
	ColRuntime     = "runtime" // the container program that created it: "podman" | "docker"
	ColOwner       = "owner"
	ColStoppedAt   = "stopped_at"
)

// sandbox_command columns — one command run in a sandbox (output, started_at and
// finished_at are shared above).
const (
	ColSandboxRef      = "sandbox_ref"
	ColCommand         = "command"
	ColExitCode        = "exit_code"
	ColDurationMS      = "duration_ms"
	ColOutputTruncated = "output_truncated"
	ColRunBy           = "run_by"
)

// Principal declarations shared by more than one column below.
var (
	// pdeclNoneDigest is a one-way hex digest; nothing reads a principal back out.
	pdeclNoneDigest = model.None("a one-way SHA-256 hex digest: helpers.go:149-152, scenarios.go:79, runs.go:77")
	// pdeclNoneFixture is synthetic scenario text that only the isolated runner matches and echoes.
	pdeclNoneFixture = model.None("synthetic fixture text, matched and echoed only by the isolated runner: ports.go:111-123, cmd/olivares/sandboxrt.go:75-89")
	// pdeclNoneScenarioRef is the id of a sandbox scenario row.
	pdeclNoneScenarioRef = model.None("the id of a sandbox scenario row: runs.go:230, compare.go:72, runs.go:131-133")
	// pdeclNoneRunRef is the id of a sandbox run row.
	pdeclNoneRunRef = model.None("the id of a sandbox run row: runs.go:148, runs.go:156, compare.go:157")
	// pdeclNoneSubjectRef is a scenario id, a session external id or a live-row id.
	pdeclNoneSubjectRef = model.None("a scenario id, a session external id or a live-row id, never an account: runs.go:223, runs.go:287-289, compare.go:92, compare.go:102-104, modules/sessions/export.go:362")
	// pdeclNoneLiveRef is the id of a sessions live row.
	pdeclNoneLiveRef = model.None("the id of a sessions live row: history_target.go:26-31, modules/sessions/export.go:371")
	// pdeclNoneSuiteRef is the id of an evals suite row.
	pdeclNoneSuiteRef = model.None("the id of an evals suite row: modules/evals/scoreoutputs.go:68, modules/evals/scoreoutputs.go:80")
	// pdeclNoneSandboxRef is the id of a sandbox machine row.
	pdeclNoneSandboxRef = model.None("the id of a sandbox machine row: machines.go:616, commands.go:153")
	// pdeclNoneStepKey is a step key, operator-chosen or generated from the step position.
	pdeclNoneStepKey = model.None("a step key, operator-chosen or generated from the step position: scenarios.go:259-262, cmd/olivares/sessionadapters.go:206-211")
)

// StepDTO / MockDTO are the wire shapes of a scenario's synthetic fixture. They are
// clamped before persistence; no secrets (docs/SECURITY-HARDENING.md).
type StepDTO struct {
	Key   string `json:"key"`
	Input string `json:"input"`
}

type MockDTO struct {
	Resource string `json:"resource"`
	Response string `json:"response"`
}

// Register declares the module's six owned entities (the SchemaProvider seam).
// The engine creates the tables, injects base columns and attaches the tenant/audit/
// append-only guards; a module cannot opt out of isolation.
//
// Minimal data (docs/SECURITY-HARDENING.md): a scenario's steps/mocks are synthetic, operator-authored
// fixtures (no secrets); an output stores the synthetic mock text with the in-proc
// runner, but an OS-level backend backing a real target hashes/clamps/scrubs before
// persisting — sandbox_output NEVER stores raw text of a real target.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  ScenarioKind,
		Table: ScenarioTable,
		Fields: []model.FieldSpec{
			{Name: ColName, Kind: model.KindText, Indexed: true, Principal: model.None("an operator-chosen scenario name, rendered only: scenarios.go:70, scenarios.go:46")},
			{Name: ColDescription, Kind: model.KindText, Nullable: true, Principal: model.None("operator prose, rendered only: scenarios.go:89, scenarios.go:46")},
			{Name: ColSubjectKind, Kind: model.KindText, Nullable: true, Principal: model.None("a subject-kind label, forwarded to the scorer and rendered, never resolved to an account: scenarios.go:90, scenarios.go:47, runs.go:224")},
			{Name: ColSteps, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]StepDTO(nil), model.ClassEvidence,
				model.Leaf("[].key", pdeclNoneStepKey),
				model.Leaf("[].input", pdeclNoneFixture),
			)},
			{Name: ColMocks, Kind: model.KindJSON, Nullable: true, Principal: model.Nested([]MockDTO(nil), model.ClassEvidence,
				model.Leaf("[].resource", pdeclNoneFixture),
				model.Leaf("[].response", pdeclNoneFixture),
			)},
			{Name: ColSpecHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
			{Name: ColScenStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a closed status set active|archived: scenarios.go:92, scenarios.go:203")},
		},
		Indexes: []model.IndexSpec{{
			// One scenario per (tenant, name). Unique index leads with tenant_id.
			Name:    "sandbox_scenario_uniq",
			Columns: []string{model.ColTenantID, ColName},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:  RunKind,
		Table: RunTable, // mutable: a run is created running and updated to a terminal state
		Fields: []model.FieldSpec{
			{Name: ColScenarioRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneScenarioRef},
			{Name: ColKind, Kind: model.KindText, Indexed: true, Principal: model.None("a closed run-kind set: runs.go:21-25")},
			{Name: ColSubjectRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneSubjectRef},
			{Name: ColLiveRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneLiveRef},
			{Name: ColVariant, Kind: model.KindText, Nullable: true, Principal: model.None("a variant label, recorded and rendered only: runs.go:134-136, runs.go:335")},
			{Name: ColRunner, Kind: model.KindText, Indexed: true, Principal: model.None("the runner backend name: ports.go:68, runs.go:54")},
			{Name: ColIsolated, Kind: model.KindBool},
			{Name: ColRunStatus, Kind: model.KindText, Indexed: true, Principal: model.None("a closed status set completed|degraded|error: runs.go:54, runs.go:58, runs.go:101, runs.go:284")},
			{Name: ColStepsTotal, Kind: model.KindInt},
			{Name: ColStepsOK, Kind: model.KindInt},
			{Name: ColStepsError, Kind: model.KindInt},
			{Name: ColOutputsHash, Kind: model.KindText, Nullable: true, Principal: pdeclNoneDigest},
			{Name: ColScore, Kind: model.KindFloat, Nullable: true},
			{Name: ColPassed, Kind: model.KindBool, Nullable: true},
			{Name: ColSuiteRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneSuiteRef},
			{Name: ColDestroyed, Kind: model.KindBool},
			{Name: ColStartedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColFinishedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColLaunchedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       OutputKind,
		Table:      OutputTable,
		AppendOnly: true, // immutable per-step evidence
		Fields: []model.FieldSpec{
			{Name: ColRunRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneRunRef},
			{Name: ColStepKey, Kind: model.KindText, Indexed: true, Principal: pdeclNoneStepKey},
			{Name: ColOutput, Kind: model.KindText, Nullable: true, Principal: model.None("runner output text, clamped, then rendered and scored only: runs.go:157, runs.go:91, runs.go:431")},
			{Name: ColMockHit, Kind: model.KindBool},
			{Name: ColOccurredAt, Kind: model.KindTimestamp},
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       ComparisonKind,
		Table:      ComparisonTable,
		AppendOnly: true, // immutable deploy-decision evidence (docs/SECURITY-HARDENING.md)
		Fields: []model.FieldSpec{
			{Name: ColScenarioRef, Kind: model.KindUUID, Nullable: true, Indexed: true, Principal: pdeclNoneScenarioRef},
			{Name: ColBaselineRun, Kind: model.KindUUID, Principal: pdeclNoneRunRef},
			{Name: ColCandidateRun, Kind: model.KindUUID, Principal: pdeclNoneRunRef},
			{Name: ColSubjectRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSubjectRef},
			{Name: ColLiveRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneLiveRef},
			{Name: ColSuiteRef, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneSuiteRef},
			{Name: ColVerdict, Kind: model.KindText, Indexed: true, Principal: model.None("a closed verdict set: compare.go:21-26")},
			{Name: ColBaselineScore, Kind: model.KindFloat},
			{Name: ColCandScore, Kind: model.KindFloat},
			{Name: ColDelta, Kind: model.KindFloat},
			{Name: ColDecidedBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColOccurredAt, Kind: model.KindTimestamp},
		},
	}); err != nil {
		return err
	}

	// A sandbox belongs to the person who started it: the owner is the only reader of
	// its commands, and the reference is kept as the actor string the audit uses.
	if err := reg.Register(model.EntityDescriptor{
		Kind:  MachineKind,
		Table: MachineTable,
		Fields: []model.FieldSpec{
			{Name: ColName, Kind: model.KindText, Indexed: true, Principal: model.None("a person-chosen sandbox name, rendered only: machines.go:164-172")},
			{Name: ColImage, Kind: model.KindText, Principal: model.None("a container image reference the runtime resolves locally: machines.go:164-172, container.go:121-140")},
			{Name: ColMemoryMB, Kind: model.KindInt},
			{Name: ColCPUs, Kind: model.KindFloat},
			{Name: ColNetwork, Kind: model.KindText, Principal: model.None("a closed network set none|organization: machines.go:277-310, container.go:121-140")},
			{Name: ColTTLSeconds, Kind: model.KindInt},
			{Name: ColExpiresAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColState, Kind: model.KindText, Indexed: true, Principal: model.None("a closed state set ready|stopped|failed: machines.go:176-190")},
			{Name: ColStateReason, Kind: model.KindText, Nullable: true, Principal: model.None("the runtime's own words on a failure, clamped and rendered only: machines.go:164-172")},
			{Name: ColContainer, Kind: model.KindText, Principal: model.None("the container name the engine gave the sandbox: machines.go:485, machines.go:586")},
			{Name: ColRuntime, Kind: model.KindText, Principal: model.None("the container program that created the sandbox, podman or docker: machines.go:164-172")},
			{Name: ColOwner, Kind: model.KindText, Indexed: true, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColStartedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColStoppedAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			// One sandbox per (tenant, owner, name). Unique index leads with tenant_id.
			Name:    "sandbox_machine_uniq",
			Columns: []string{model.ColTenantID, ColOwner, ColName},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  CommandKind,
		Table: CommandTable, // mutable: a command is created running and updated when it ends
		Fields: []model.FieldSpec{
			{Name: ColSandboxRef, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneSandboxRef},
			{Name: ColCommand, Kind: model.KindText, Principal: model.None("the command line its owner typed, run by sh in the sandbox and rendered only: commands.go:253, container.go:193-197")},
			{Name: ColState, Kind: model.KindText, Indexed: true, Principal: model.None("a closed state set running|finished|failed|timed_out|interrupted: commands.go:113-131")},
			{Name: ColExitCode, Kind: model.KindInt, Nullable: true},
			{Name: ColDurationMS, Kind: model.KindInt, Nullable: true},
			{Name: ColOutput, Kind: model.KindText, Nullable: true, Principal: model.None("the last bytes the command wrote, clamped and rendered only to the sandbox's owner: commands.go:113-131")},
			{Name: ColOutputTruncated, Kind: model.KindBool},
			{Name: ColRunBy, Kind: model.KindText, Principal: model.Ref(model.EncodeUserRef, model.ClassEvidence)},
			{Name: ColStartedAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColFinishedAt, Kind: model.KindTimestamp, Nullable: true},
		},
	})
}
