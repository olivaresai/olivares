// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

const egressDLPAuditTimeout = 5 * time.Second

// EgressInspectionTarget carries non-sensitive session context for resolving a
// per-session egress content inspection policy. It holds references only — never
// credentials, prompts, or secret values.
type EgressInspectionTarget struct {
	TenantID     model.TenantID
	RunRef       string
	WorkspaceRef string
	Driver       string
	Actor        string
	ActorKind    string
}

// EgressInspectionBinding holds the resolved per-session egress proxy hooks.
// Leaving a field nil keeps that hook disabled with zero runtime overhead.
type EgressInspectionBinding struct {
	Content  egress.EgressContentInspector
	Response egress.ResponseStreamInspector
}

// EgressContentPolicySource resolves optional per-session DLP and prompt-injection
// inspection hooks for the session's egress proxy. Higher editions wire this port
// from the composition root; Community leaves it nil so sessions incur zero overhead.
type EgressContentPolicySource interface {
	ResolveEgressInspection(
		ctx context.Context,
		target EgressInspectionTarget,
		auditSink func(context.Context, egress.InspectionAuditEvent) error,
	) (EgressInspectionBinding, error)
}

// EgressContentPolicyFunc adapts a function to EgressContentPolicySource.
type EgressContentPolicyFunc func(
	ctx context.Context,
	target EgressInspectionTarget,
	auditSink func(context.Context, egress.InspectionAuditEvent) error,
) (EgressInspectionBinding, error)

// ResolveEgressInspection invokes f.
func (f EgressContentPolicyFunc) ResolveEgressInspection(
	ctx context.Context,
	target EgressInspectionTarget,
	auditSink func(context.Context, egress.InspectionAuditEvent) error,
) (EgressInspectionBinding, error) {
	return f(ctx, target, auditSink)
}

// WithEgressContentPolicies wires the optional per-session egress DLP and
// prompt-injection policy source. Community leaves this unwired for zero overhead.
func WithEgressContentPolicies(src EgressContentPolicySource) Option {
	return func(m *Module) {
		if src != nil {
			m.rt.EgressContentPolicies = src
		}
	}
}

// WithEgressContentEdition wires the live edition check gating per-session egress
// content inspection. When EgressContentPolicies is configured without an edition
// check, attachEgressInspector fails closed; when the check returns an edition-refusal
// error, inspection is bypassed with a structured warning so lower editions remain
// zero-overhead pass-through.
func WithEgressContentEdition(check func() error) Option {
	return func(m *Module) {
		if check != nil {
			m.rt.EgressContentEdition = check
		}
	}
}

// attachEgressInspector wires any edition-permitted per-session DLP and prompt-injection
// inspectors onto p before the proxy starts. In Community (or when no policy source is
// wired, or when the resolved inspector mode is off), p is left completely untouched so
// session requests incur zero inspection overhead. If a policy source is wired without an
// edition check, attachEgressInspector fails closed and refuses the session launch.
func (m *Module) attachEgressInspector(ctx context.Context, tenant model.TenantID, runRef string, params CreateRunParams, p *egress.Policy) error {
	if p == nil || m.rt == nil || m.rt.EgressContentPolicies == nil {
		return nil
	}
	if m.rt.EgressContentEdition == nil {
		return errors.New("egress content policy wired without an edition check")
	}
	if err := m.rt.EgressContentEdition(); err != nil {
		m.warnf("sessions: egress content inspection skipped by edition check",
			"run_ref", runRef, "err", redactErr(err))
		return nil
	}
	actor := strings.TrimSpace(params.Actor)
	actorKind := strings.TrimSpace(params.ActorKind)
	if actor == "" {
		actor = "engine:sessions"
		actorKind = model.ActorSystem
	} else if actorKind == "" {
		actorKind = model.ActorUser
	}
	var driver string
	if params.ProviderHome != nil {
		driver = launchDriverKey(params)
	}
	target := EgressInspectionTarget{
		TenantID:     tenant,
		RunRef:       runRef,
		WorkspaceRef: strings.TrimSpace(params.WorkspaceRef),
		Driver:       driver,
		Actor:        actor,
		ActorKind:    actorKind,
	}
	auditSink := func(callCtx context.Context, ev egress.InspectionAuditEvent) error {
		return m.recordEgressDLPInspection(callCtx, tenant, runRef, actor, actorKind, ev)
	}
	binding, err := m.rt.EgressContentPolicies.ResolveEgressInspection(ctx, target, auditSink)
	if err != nil {
		return err
	}
	if binding.Content != nil {
		mode := binding.Content.Mode()
		if mode != "" && mode != egress.InspectionModeOff {
			p.ContentInspector = binding.Content
		}
	}
	if binding.Response != nil {
		p.ResponseInspector = binding.Response
	}
	return nil
}

// recordEgressDLPInspection appends one signed, non-sensitive audit entry for a session
// proxy content inspection event. Raw detected secrets and PII never reach this function
// or the audit chain.
func (m *Module) recordEgressDLPInspection(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	actor string,
	actorKind string,
	ev egress.InspectionAuditEvent,
) error {
	if m.Data == nil {
		return nil
	}
	wctx, cancel := context.WithTimeout(api.EngineAuthority(context.WithoutCancel(ctx)), egressDLPAuditTimeout)
	defer cancel()

	action := "sessions.proxy.policy_inspect"
	switch ev.Action {
	case egress.ActionBlock:
		action = "sessions.proxy.policy_block"
	case egress.ActionRedact:
		action = "sessions.proxy.policy_redact"
	case egress.ActionObserve:
		action = "sessions.proxy.policy_observe"
	}

	meta := egressDLPAuditMetadata(runRef, ev)
	err := m.runtimeData(wctx).Mutate(wctx, tenant, func(sc store.Scope) error {
		var targetID model.ID
		if runs, err := sc.Ext(runKind); err == nil {
			if rec, err := findRunRec(wctx, runs, runRef); err == nil {
				targetID = model.ID(rec.String(model.ColID))
			}
		}
		_, err := sc.Audit().Append(wctx, model.AuditDraft{
			Actor:      actor,
			ActorKind:  actorKind,
			Action:     action,
			TargetKind: runKind,
			TargetID:   targetID,
			Meta:       meta,
		})
		return err
	})
	if err != nil {
		m.warnf("sessions: an egress content inspection event was not recorded in the audit chain",
			"run_ref", runRef, "action", action, "err", redactErr(err))
	}
	return err
}

// egressDLPAuditMetadata formats strictly non-sensitive inspection metadata (detector
// classes, rule counts, SHA-256 prefix, byte count, oversize flag). It never includes
// raw payload text or detected secret/PII values.
func egressDLPAuditMetadata(runRef string, ev egress.InspectionAuditEvent) map[string]any {
	meta := map[string]any{
		"run_ref":       runRef,
		"host":          ev.Host,
		"path":          ev.Path,
		"method":        ev.Method,
		"mode":          string(ev.Mode),
		"action":        string(ev.Action),
		"total_matches": ev.TotalMatches,
		"payload_bytes": ev.PayloadBytes,
	}
	if ev.RequestID != "" {
		meta["request_id"] = ev.RequestID
	}
	if len(ev.DetectorClasses) > 0 {
		meta["detector_classes"] = ev.DetectorClasses
	}
	if ev.ContentSHA256Prefix != "" {
		meta["content_sha256_prefix"] = ev.ContentSHA256Prefix
	}
	if ev.Oversized {
		meta["oversized"] = true
	}
	if ev.Reason != "" {
		meta["reason"] = ev.Reason
	}
	if len(ev.Findings) > 0 {
		rules := make([]map[string]any, 0, len(ev.Findings))
		for _, f := range ev.Findings {
			entry := map[string]any{
				"detector_class": f.DetectorClass,
				"rule":           f.Rule,
				"count":          f.Count,
			}
			if f.SensitivityClass != "" {
				entry["sensitivity_class"] = f.SensitivityClass
			}
			if f.Severity != "" {
				entry["severity"] = f.Severity
			}
			rules = append(rules, entry)
		}
		meta["findings"] = rules
	}
	return meta
}
