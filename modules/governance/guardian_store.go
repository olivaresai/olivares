// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// guardian-agent loops: operator-authored, semi-autonomous containment over the
// product-wide finding rail. A rule matches high-risk findings and fires one containment
// action, automatically or behind a single-human approval that the guardian sweep executes.
//
// Guardian loops are AI runtime security, Olivares AI Business: the rules, their
// routes, the containment they fire and the sweep live with the R27 add-on (the licensed build's
// module overlay, beside the circuit breaker that counts on the same rule model). This file is
// what every build keeps of them:
//   - the vocabulary and the stored views of a rule and of an action, which the tables
//     (schema.go) hold in every build, so stored rules and actions stay in the store, and the
//     kill switch's evidence pack (killswitch_evidence.go) still names the actions bound to a
//     stop;
//   - the approval prefix of a queued containment, which the approval engine recognizes;
//   - the finding handler: it never reacts to the control plane's own findings, runs the
//     built-in risk-tier floors (risk_tier_floor.go, every edition), and then the
//     operator-authored rules when the R27 add-on is in the build (guardianRuleLoop);
//   - the seam the R27 add-on mounts the guardian routes through (guardianRoutes).

// Guardian rule vocabulary.
const (
	gaActionStopAgent     = "stop_agent"     //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaActionQuarantineNHI = "quarantine_nhi" //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaActionStopEstate    = "stop_estate"    //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	// gaActionSuspendAgent suspends the agent's inference for a time once the rule's
	// count of findings is reached in its window. It is the circuit breaker (Business):
	// the breaker engine evaluates these rules, and this loop never fires them.
	gaActionSuspendAgent = "suspend_agent" //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go

	gaModeAuto     = "auto"     //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaModeApproval = "approval" //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go

	gaStatusPending  = "pending"  //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaStatusExecuted = "executed" //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaStatusRejected = "rejected" //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaStatusExpired  = "expired"  //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	gaStatusFailed   = "failed"   //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
)

// guardianApprovalPrefix + action names the HITL confirmation of a queued
// containment. Deliberately OUTSIDE the "security.killswitch." CRITICAL family:
// confirming a protective block is a HIGH action (one human, no AAL3) — the
// risk asymmetry of a containment confirmation is the opposite of a re-enable.
const guardianApprovalPrefix = "security.guardian."

// guardianSelfPrefixes are the finding-kind prefixes the loop never matches.
// The invariant is broader than "its own emissions": the guardian reacts to
// THREAT findings from external detectors (security/redteam/forensic guardrails,
// the ssf connector's caep_* signals — none of which carry these prefixes),
// NEVER to the control plane's own OPERATIONAL/lifecycle findings. The governance
// module emits four such families — killswitch_* and guardian_* (the loop's own
// output, the direct escalation spiral) AND governance_* (approval/break-glass
// lifecycle) and nhi_* (NHI lifecycle). Excluding all four closes the
// self-amplification the prefix-only check missed: the guardian's own
// approval-mode containment escalates after 15m → a governance_approval_escalated
// (HIGH) finding → an any-match stop_estate rule would fire an estate stop on its
// own queued action (and on every unrelated benign approval escalation). Rules
// cannot opt out: create/update reject these prefixes in match_kinds too. If a
// governance_*/nhi_* kind is ever genuinely a containment trigger, it must be a
// deliberate, dedicated re-design — never reachable through the any-match default.
var guardianSelfPrefixes = []string{"killswitch_", "guardian_", "governance_", "nhi_"}

// sevRank orders the shared severity scale for the rule floor comparison.
// Unknown severities rank lowest (deny-closed for matching: an unknown
// severity never satisfies a floor).
func sevRank(s string) int {
	switch sdkmodel.Severity(strings.ToLower(strings.TrimSpace(s))) {
	case sdkmodel.SeverityInfo:
		return 1
	case sdkmodel.SeverityLow:
		return 2
	case sdkmodel.SeverityMedium:
		return 3
	case sdkmodel.SeverityHigh:
		return 4
	case sdkmodel.SeverityCritical:
		return 5
	default:
		return 0
	}
}

// guardianRuleDTO is the rule view.
type guardianRuleDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	MatchKinds  string `json:"match_kinds,omitempty"`
	MinSeverity string `json:"min_severity"`
	Action      string `json:"action"`
	Mode        string `json:"mode"`
	AgentTier   string `json:"agent_tier,omitempty"`
	CreatedBy   string `json:"created_by,omitempty"`
	Note        string `json:"note,omitempty"`
	// Threshold, WindowSeconds and SuspendSeconds are present on a rule that counts
	// findings or suspends (Business); absent on a rule that fires on one finding.
	Threshold      *int64 `json:"threshold,omitempty"`
	WindowSeconds  *int64 `json:"window_seconds,omitempty"`
	SuspendSeconds *int64 `json:"suspend_seconds,omitempty"`
}

func toGuardianRuleDTO(rec model.Record) guardianRuleDTO { //nolint:unused // used by enterprise overlay module-overlay/governance/guardian_enterprise.go
	optional := func(col string) *int64 {
		if rec.IsNull(col) {
			return nil
		}
		v := rec.Int(col)
		return &v
	}
	return guardianRuleDTO{
		ID: rec.String(model.ColID), Name: rec.String(colGRName), Enabled: rec.Bool(colGREnabled),
		MatchKinds: rec.String(colGRMatchKinds), MinSeverity: rec.String(colGRMinSeverity),
		Action: rec.String(colGRAction), Mode: rec.String(colGRMode),
		AgentTier: rec.String(colGRAgentTier),
		CreatedBy: rec.String(colGRCreatedBy), Note: rec.String(colGRNote),
		Threshold: optional(colGRThreshold), WindowSeconds: optional(colGRWindowSeconds),
		SuspendSeconds: optional(colGRSuspendSeconds),
	}
}

// guardianActionDTO is one trail entry: what a rule did (or queued) for one finding.
type guardianActionDTO struct {
	ID           string `json:"id"`
	RuleID       string `json:"rule_id"`
	RuleName     string `json:"rule_name"`
	FindingKind  string `json:"finding_kind"`
	FindingRef   string `json:"finding_ref"`
	Severity     string `json:"finding_severity"`
	TargetKind   string `json:"target_kind"`
	TargetRef    string `json:"target_ref,omitempty"`
	Action       string `json:"action"`
	Mode         string `json:"mode"`
	Status       string `json:"status"`
	ApprovalID   string `json:"approval_id,omitempty"`
	KillswitchID string `json:"killswitch_id,omitempty"`
	Detail       string `json:"detail,omitempty"`
	ExecutedAt   string `json:"executed_at,omitempty"`
}

func toGuardianActionDTO(rec model.Record) guardianActionDTO {
	return guardianActionDTO{
		ID: rec.String(model.ColID), RuleID: rec.String(colGARule), RuleName: rec.String(colGARuleName),
		FindingKind: rec.String(colGAFindingKind), FindingRef: rec.String(colGAFindingRef),
		Severity: rec.String(colGASeverity), TargetKind: rec.String(colGATargetKind),
		TargetRef: rec.String(colGATargetRef), Action: rec.String(colGAAction), Mode: rec.String(colGAMode),
		Status: rec.String(colGAStatus), ApprovalID: rec.String(colGAApprovalID),
		KillswitchID: rec.String(colGAKillswitchID), Detail: rec.String(colGADetail),
		ExecutedAt: rec.String(colGAExecutedAt),
	}
}

// --- rule authoring -----------------------------------------------------------

// guardianFindingRef is the dedup identity of a finding: its DetailHash when
// the producer set one, else a stable hash of its identifying fields.
func guardianFindingRef(f sdkmodel.FindingReport) string {
	if ref := strings.TrimSpace(f.DetailHash); ref != "" {
		return ref
	}
	sum := sha256.Sum256([]byte(f.Kind + "|" + f.SubjectKind + "|" + f.SubjectRef + "|" + f.Title))
	return hex.EncodeToString(sum[:])
}

// guardianRoutes mounts the five guardian routes on the governance namespace. The R27 add-on
// sets it in the licensed build that carries it; it is nil in every other build, which mounts
// none of them.
var guardianRoutes func(m *Module, reg api.RouteRegistrar)

// guardianRequestBodyDeclaration and guardianResponses document the guardian routes' request
// bodies and responses for the API documents, in the build that mounts them: the R27 add-on sets
// them; every other build's documents describe none of the guardian routes, which it does not serve.
var (
	guardianRequestBodyDeclaration func(method, pattern string) (governanceRequestBodyDeclaration, bool)
	guardianResponses              func(method, pattern string, responses map[string]any) (map[string]any, bool)
)

// guardianRuleLoop runs the operator-authored guardian rules on a finding of kind for tenant.
// The R27 add-on sets it in the licensed build that carries it; it is nil in every other build,
// where only the built-in tier floors act.
var guardianRuleLoop func(m *Module, ctx context.Context, tenant model.TenantID, kind string, f sdkmodel.FindingReport)

// onGuardianFinding reacts to a reported finding: never to the control plane's own
// (guardianSelfPrefixes), the built-in tier floors first, so a floor stop applies even with no
// rule, and then the operator-authored rules where the build carries them. It returns the error
// of a tier floor that could not be stored.
func (m *Module) onGuardianFinding(ctx context.Context, e event.Event) error {
	if m.data == nil {
		return nil
	}
	f, ok := event.FindingOf(e)
	if !ok {
		return nil
	}
	kind := strings.ToLower(strings.TrimSpace(f.Kind))
	for _, p := range guardianSelfPrefixes {
		if strings.HasPrefix(kind, p) {
			return nil // never react to our own containment's findings
		}
	}
	tenant, ok := tenantOf(e.Tenant)
	if !ok {
		return nil
	}
	// built-in tier floor check — fires BEFORE any operator-authored guardian rule, so a
	// floor stop applies even with no matching rules.
	err := m.checkTierFloor(ctx, tenant, f)
	if guardianRuleLoop != nil {
		guardianRuleLoop(m, ctx, tenant, kind, f)
	}
	return err
}
