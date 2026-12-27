// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"context"
	"strconv"

	"github.com/olivaresai/olivares/connectors/claude"
	claudeapi "github.com/olivaresai/olivares/connectors/claude-api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// claudehookfirewall.go is the AGPL glue for the OPTIONAL commercial
// hooks-hardening DLP firewall (enterprise/hookhardening — the on-prem half of the
// content firewall applied to the Claude Code HOOKS path). It is the hook-path sibling of
// contentinspectorgate.go (which wires the same kind of inspector into the inline /v1/messages
// proxy): it reduces the unbounded tool_input to the shared content-inspection channels
// (connectors/claude.ExtractToolContent), runs the injected inspector, and translates the
// verdict into the governed PEP's primitives — a tool-call DENY, published posture findings, a
// per-inspection metering CostSample on the bus, and an OPENED governed approval via the
// existing bridge.
//
// The default AGPL build injects a nil inspector (wire_noenterprise.go), so this glue is inert:
// the governed hooks PEP keeps its exact prior behavior (allow/ask/deny disposition, PDP
// overlay, kill-switch, NHI, rewrite) — NO rug-pull. Under `-tags enterprise` with a firewall
// config, wire_enterprise.go injects the real inspector (hookhardening.Inspector), composed by
// cmd, never imported by the AGPL decider.
//
// HONESTY: verified-deployed inspection AT THE HOOK only. A session running without the managed
// PEP hook, or a tool-call that never reaches the PEP, evades it — the same caveat as the inline
// proxy (claudehookpep.go runs the firewall as a further-restrict overlay; a clean verdict never
// widens the disposition).

// hookFirewallSignalSource is the Event.Source label for findings/meter this surface emits.
const hookFirewallSignalSource = "hooks_pep"

// runHookFirewall extracts the tool_input content, inspects it via the commercial firewall,
// publishes its findings + per-inspection meter, opens a governed approval for a held detection,
// and returns the verdict. A nil inspector or empty content is a clean pass (Forward true) — so
// the default AGPL build is fully inert. It is the hook-path analog of
// inferenceProxyDecider.runContentInspector.
//
// The firewall's actor is the agent the credential proves, never the declared hint: a hint
// that selected an agent-scoped policy would let any credential of the tenant borrow another
// agent's exemption by naming it. A request whose agent cannot be proven (resolveHookAgent) is
// handed over as unbindable, so an agent-scoped policy denies it instead of falling through to
// a broader one.
func (d *Decider) runHookFirewall(ctx context.Context, tenant model.TenantID, actor string, agent hookAgent, in claude.HookDecisionInput) claudeapi.ContentInspectionDecision {
	// Ask once: a settings change between the nil check and the call must not swap it.
	inspector := d.Inspector
	if d.InspectorLive != nil {
		inspector = d.InspectorLive()
	}
	if inspector == nil {
		return claudeapi.ContentInspectionDecision{Forward: true}
	}
	collected := claude.ExtractToolContent(in.Tool, in.RewriteBase())
	// Always consult the inspector when one is wired — even for a content-free tool-call. A
	// MISCONFIG deny-all inspector (set-but-unreadable config) must deny EVERY governed tool-call
	// until fixed, including the many hook calls that carry no inspectable arguments; short-
	// circuiting empty content here would silently exempt them from the fail-closed posture. A
	// healthy inspector returns its own no-op (Forward, zero meter) for empty content, so this
	// costs nothing in the normal case (no spurious finding or billable meter is emitted).
	// The run is named only when the credential proved it: a payload's own session id is
	// the caller's word (Decide replaces it with the proven run for a session bearer).
	scope, _ := ctx.Value(sessionHookScopeKey{}).(auth.SessionScope)
	dec := inspector.Inspect(ctx, claudeapi.ContentInspectionInput{
		Tenant:          tenant.String(),
		ActorRef:        agent.proven,
		UnbindableAgent: agent.unbindable,
		Direction:       claudeapi.InspectDirectionRequest,
		Channels:        collected.Channels,
		Unscanned:       collected.Unscanned,
		SessionRef:      scope.RunRef,
	})
	d.publishHookInspectionFindings(ctx, tenant, scope.SessionRef, agent.proven, in.Tool, dec.Findings)
	d.emitHookInspectionMeter(ctx, tenant, in.Tool, dec.Meter)
	if !dec.Forward {
		d.openHookInspectionApproval(ctx, tenant, actor, dec.ApprovalIntent)
	}
	return dec
}

// publishHookInspectionFindings turns the firewall's posture findings into bus FindingReports,
// each naming the session and the agent the credential proved ("" when it proved none).
// Minimal data: the decider hashes Detail into DetailHash; no argument value is stored. nil bus
// ⇒ no-op.
func (d *Decider) publishHookInspectionFindings(ctx context.Context, tenant model.TenantID, sessionRef, agentRef, tool string, fs []claudeapi.ContentInspectionFinding) {
	for _, f := range fs {
		d.publishHookObs(ctx, tenant, sdkmodel.FindingReport{
			Kind:        firstNonEmpty(f.Kind, "hook_firewall"),
			Severity:    inspectionSeverity(f.Severity),
			SubjectKind: "claude.tool",
			SubjectRef:  d.retainedHookText(ctx, firstNonEmpty(f.Detector, tool)),
			Title:       d.retainedHookText(ctx, f.Title),
			DetailHash:  hexSHA(tool + "|" + f.Channel + "|" + f.Detail),
			OccurredAt:  d.Clock().UTC(),
			SessionRef:  sessionRef,
			AgentRef:    agentRef,
			OWASPLLM:    f.OWASPLLM,
			OWASPASI:    f.OWASPASI,
		})
	}
}

// emitHookInspectionMeter publishes the per-inspection metering as a CostSample (the billable
// add-on quantity). CostType "hook_inspection" tags it; the COUNT of these samples is the
// metered unit. CostMicroUSD is 0 — the price is applied downstream, NEVER fabricated here. A
// zero-Inspections meter emits nothing. nil bus ⇒ no-op.
func (d *Decider) emitHookInspectionMeter(ctx context.Context, tenant model.TenantID, tool string, m claudeapi.ContentInspectionMeter) {
	if m.Inspections <= 0 {
		return
	}
	d.publishHookObs(ctx, tenant, sdkmodel.CostSample{
		ProviderRef:  "anthropic",
		CostType:     "hook_inspection",
		CostMicroUSD: 0, // unpriced here; the metered unit is the sample count
		Gateway:      sdkmodel.GatewayDirect,
		Provenance:   sdkmodel.ProvenanceEstimated,
		OccurredAt:   d.Clock().UTC(),
		Labels: map[string]string{
			"tool":      d.retainedHookText(ctx, tool),
			"channels":  strconv.Itoa(m.Channels),
			"detectors": strconv.Itoa(m.Detectors),
		},
	})
}

// openHookInspectionApproval opens (or idempotently reuses) a governed approval for a held
// (hitl) detection via the existing bridge, so a future HITL plane can release it.
// Best-effort + nil-safe: no bridge or no intent ⇒ the deny stands with its finding only. The
// PEP is synchronous, so this NEVER changes the verdict.
func (d *Decider) openHookInspectionApproval(ctx context.Context, tenant model.TenantID, actor string, intent *claudeapi.ContentInspectionApprovalIntent) {
	if d.Bridge == nil || intent == nil {
		return
	}
	// This legacy inspection queue has no generated-span provenance port.
	// A secret-bearing subject or reason cannot become a different policy
	// question or an altered preview. Withhold it; the inspection deny stands.
	_, actionMasks, actionErr := d.exactHookMask(ctx, intent.Action)
	_, subjectMasks, subjectErr := d.exactHookMask(ctx, intent.Subject)
	reason, reasonMasks, reasonErr := d.exactHookMask(ctx, intent.Reason)
	if actionErr != nil || subjectErr != nil || reasonErr != nil || len(actionMasks)+len(subjectMasks)+len(reasonMasks) != 0 {
		if d.Log != nil {
			d.Log.Warn("hook-pep: content-firewall approval input withheld; the denial stands")
		}
		return
	}
	requestedBy := firstNonEmpty(actor, model.ActorSystem)
	if _, _, _, err := d.Bridge.GateOnceForSession(ctx, tenant, intent.Action, "claude.tool", intent.Subject, intent.PlanHash, reason, requestedBy, ""); err != nil && d.Log != nil {
		d.Log.Warn("hook-pep: content-firewall approval intent could not be opened (verdict stands)", "err", d.retainedHookText(ctx, err.Error()))
	}
}

type sessionObservationPrincipalKey struct{}

// publishHookObs publishes one observation (finding/meter) on the engine bus. nil bus ⇒ no-op.
func (d *Decider) publishHookObs(ctx context.Context, tenant model.TenantID, obs sdkmodel.Observation) {
	if principal, managed := ctx.Value(sessionObservationPrincipalKey{}).(auth.Principal); managed {
		// Tool edges, costs and session findings use the same owning bridge. Other
		// firewall findings have no session subject and retain their existing path.
		_, edge := obs.(sdkmodel.EdgeObservation)
		_, cost := obs.(sdkmodel.CostSample)
		finding, isFinding := obs.(sdkmodel.FindingReport)
		if edge || cost || isFinding && finding.SubjectKind == "session" {
			if d.SessionObservation == nil {
				return
			}
			if err := d.SessionObservation(ctx, principal, obs); err != nil && d.Log != nil {
				d.Log.Warn("hook-pep: managed observation refused (verdict stands)", "err", err)
			}
			return // A refused generation never falls back to a legacy row.
		}
	}
	if d.Bus == nil {
		return
	}
	if err := d.Bus.Publish(ctx, event.FromObservation(tenant.String(), hookFirewallSignalSource, obs)); err != nil && d.Log != nil {
		d.Log.Warn("hook-pep: firewall bus publish failed (best-effort)", "err", d.retainedHookText(ctx, err.Error()))
	}
}
