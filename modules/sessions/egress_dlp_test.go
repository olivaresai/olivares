// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// stubEgressContentInspector is a lightweight untagged Community test stub for
// egress.EgressContentInspector that never depends on the enterprise detector engine.
type stubEgressContentInspector struct {
	mode    egress.InspectionMode
	canary  string
	onAudit func(context.Context, egress.InspectionAuditEvent) error
}

func (s *stubEgressContentInspector) Mode() egress.InspectionMode { return s.mode }

func (s *stubEgressContentInspector) InspectRequest(ctx context.Context, req *egress.InspectionRequest) (*egress.InspectionResult, error) {
	if s.mode == egress.InspectionModeOff || req == nil {
		return &egress.InspectionResult{Action: egress.ActionAllow}, nil
	}
	if s.canary != "" && bytes.Contains(req.Body, []byte(s.canary)) {
		sum := sha256.Sum256(req.Body)
		ev := egress.InspectionAuditEvent{
			RequestID:           req.RequestID,
			Host:                req.Host,
			Path:                req.Path,
			Method:              req.Method,
			Mode:                s.mode,
			Action:              egress.ActionBlock,
			DetectorClasses:     []string{egress.DetectorClassSecrets},
			TotalMatches:        1,
			PayloadBytes:        len(req.Body),
			ContentSHA256Prefix: hex.EncodeToString(sum[:])[:16],
			Reason:              "session request denied by egress content policy: detected secrets",
			Findings: []egress.FindingMetadata{
				{
					DetectorClass:    egress.DetectorClassSecrets,
					SensitivityClass: "secret.credential",
					Rule:             "aws-access-key",
					Count:            1,
					Severity:         "high",
				},
			},
		}
		if s.onAudit != nil {
			if err := s.onAudit(ctx, ev); err != nil {
				return nil, err
			}
		}
		return &egress.InspectionResult{
			Action:       egress.ActionBlock,
			Findings:     ev.Findings,
			TotalMatches: 1,
			Reason:       ev.Reason,
			Audit:        &ev,
		}, nil
	}
	return &egress.InspectionResult{Action: egress.ActionAllow}, nil
}

type stubResponseStreamWriter struct {
	http.ResponseWriter
}

func (stubResponseStreamWriter) Finish() {}

type stubResponseStreamInspector struct{}

func (stubResponseStreamInspector) WrapResponse(_ context.Context, _ egress.ResponseStreamContext, w http.ResponseWriter) egress.ResponseStreamWriter {
	return stubResponseStreamWriter{ResponseWriter: w}
}

func TestAttachEgressInspectorEditionGatingAndZeroOverhead(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tnt_test")
	params := CreateRunParams{
		WorkspaceRef: "ws_1",
		Actor:        "user:dev1",
		ActorKind:    model.ActorUser,
		ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude},
	}

	t.Run("community default with no policy source leaves policy untouched", func(t *testing.T) {
		m := New()
		pol := &egress.Policy{Providers: []string{"https://api.example.invalid"}}
		if err := m.attachEgressInspector(ctx, tenant, "run_1", params, pol); err != nil {
			t.Fatalf("attachEgressInspector: %v", err)
		}
		if pol.ContentInspector != nil || pol.ResponseInspector != nil {
			t.Fatalf("expected nil inspectors for Community default, got content=%v resp=%v", pol.ContentInspector, pol.ResponseInspector)
		}
	})

	t.Run("missing edition check fails closed with error and skips policy source", func(t *testing.T) {
		called := false
		m := New(
			WithEgressContentPolicies(EgressContentPolicyFunc(func(context.Context, EgressInspectionTarget, func(context.Context, egress.InspectionAuditEvent) error) (EgressInspectionBinding, error) {
				called = true
				return EgressInspectionBinding{
					Content:  &stubEgressContentInspector{mode: egress.InspectionModeBlock},
					Response: stubResponseStreamInspector{},
				}, nil
			})),
		)
		pol := &egress.Policy{Providers: []string{"https://api.example.invalid"}}
		err := m.attachEgressInspector(ctx, tenant, "run_nil_edition", params, pol)
		if err == nil {
			t.Fatal("expected fail-closed error when EgressContentEdition is nil")
		}
		if !strings.Contains(err.Error(), "egress content policy wired without an edition check") {
			t.Fatalf("unexpected error when EgressContentEdition is nil: %v", err)
		}
		if called {
			t.Fatal("policy source must not be invoked when EgressContentEdition is nil")
		}
		if pol.ContentInspector != nil || pol.ResponseInspector != nil {
			t.Fatal("expected nil inspectors when EgressContentEdition is nil (fail-closed)")
		}
	})

	t.Run("edition refusal skips policy source for zero overhead and logs warning", func(t *testing.T) {
		called := false
		var logBuf bytes.Buffer
		m := New(
			WithEgressContentEdition(func() error { return errors.New("engineer required") }),
			WithEgressContentPolicies(EgressContentPolicyFunc(func(context.Context, EgressInspectionTarget, func(context.Context, egress.InspectionAuditEvent) error) (EgressInspectionBinding, error) {
				called = true
				return EgressInspectionBinding{}, nil
			})),
		)
		m.log = slog.New(slog.NewTextHandler(&logBuf, nil))
		pol := &egress.Policy{Providers: []string{"https://api.example.invalid"}}
		if err := m.attachEgressInspector(ctx, tenant, "run_2", params, pol); err != nil {
			t.Fatalf("attachEgressInspector: %v", err)
		}
		if called {
			t.Fatal("policy source should not be invoked when edition check refuses")
		}
		if pol.ContentInspector != nil {
			t.Fatal("expected nil ContentInspector when edition check refuses")
		}
		logOut := logBuf.String()
		if !strings.Contains(logOut, "egress content inspection skipped by edition check") || !strings.Contains(logOut, "run_2") {
			t.Fatalf("expected structured warning on edition refusal, got log: %q", logOut)
		}
	})

	t.Run("mode off inspector is not attached to keep zero proxy overhead", func(t *testing.T) {
		offInsp := &stubEgressContentInspector{mode: egress.InspectionModeOff}
		m := New(
			WithEgressContentEdition(func() error { return nil }),
			WithEgressContentPolicies(EgressContentPolicyFunc(func(context.Context, EgressInspectionTarget, func(context.Context, egress.InspectionAuditEvent) error) (EgressInspectionBinding, error) {
				return EgressInspectionBinding{Content: offInsp}, nil
			})),
		)
		pol := &egress.Policy{Providers: []string{"https://api.example.invalid"}}
		if err := m.attachEgressInspector(ctx, tenant, "run_3", params, pol); err != nil {
			t.Fatalf("attachEgressInspector: %v", err)
		}
		if pol.ContentInspector != nil {
			t.Fatal("expected nil ContentInspector when resolved mode is off")
		}
	})

	t.Run("active edition attaches inspector and withoutHeldKey strips it for helper processes", func(t *testing.T) {
		blockInsp := &stubEgressContentInspector{mode: egress.InspectionModeBlock}
		var gotTarget EgressInspectionTarget
		m := New(
			WithEgressContentEdition(func() error { return nil }),
			WithEgressContentPolicies(EgressContentPolicyFunc(func(_ context.Context, target EgressInspectionTarget, _ func(context.Context, egress.InspectionAuditEvent) error) (EgressInspectionBinding, error) {
				gotTarget = target
				return EgressInspectionBinding{
					Content:  blockInsp,
					Response: stubResponseStreamInspector{},
				}, nil
			})),
		)
		pol := &egress.Policy{Providers: []string{"https://api.example.invalid"}}
		if err := m.attachEgressInspector(ctx, tenant, "run_4", params, pol); err != nil {
			t.Fatalf("attachEgressInspector: %v", err)
		}
		if pol.ContentInspector == nil || pol.ResponseInspector == nil {
			t.Fatal("expected ContentInspector and ResponseInspector to be attached")
		}
		if gotTarget.RunRef != "run_4" || gotTarget.WorkspaceRef != "ws_1" || gotTarget.Driver != providerDriverClaude || gotTarget.Actor != "user:dev1" {
			t.Errorf("unexpected EgressInspectionTarget: %+v", gotTarget)
		}
		stripped := withoutHeldKey(pol)
		if stripped.ContentInspector != nil || stripped.ResponseInspector != nil {
			t.Fatal("withoutHeldKey must strip inspection hooks from non-tool helper policies")
		}
	})

	t.Run("nil provider home leaves driver empty without panicking", func(t *testing.T) {
		var gotTarget EgressInspectionTarget
		m := New(
			WithEgressContentEdition(func() error { return nil }),
			WithEgressContentPolicies(EgressContentPolicyFunc(func(_ context.Context, target EgressInspectionTarget, _ func(context.Context, egress.InspectionAuditEvent) error) (EgressInspectionBinding, error) {
				gotTarget = target
				return EgressInspectionBinding{Content: &stubEgressContentInspector{mode: egress.InspectionModeOff}}, nil
			})),
		)
		nilHomeParams := CreateRunParams{
			WorkspaceRef: "ws_1",
			Actor:        "user:dev1",
			ActorKind:    model.ActorUser,
		}
		pol := &egress.Policy{Providers: []string{"https://api.example.invalid"}}
		if err := m.attachEgressInspector(ctx, tenant, "run_nil_home", nilHomeParams, pol); err != nil {
			t.Fatalf("attachEgressInspector: %v", err)
		}
		if gotTarget.Driver != "" {
			t.Fatalf("expected empty driver for nil ProviderHome, got %q", gotTarget.Driver)
		}
		if pol.ContentInspector != nil {
			t.Fatal("expected nil ContentInspector when resolved mode is off")
		}
	})
}

func TestEgressDLPPrepareChildAuditChainAndTerminalStripping(t *testing.T) {
	ctx := context.Background()
	m, tenant, runner, _, _, _, prof := boundHarness(t)

	canaryAWS := "AKIA" + "IOSFODNN7EXAMPLE"
	var wiredInspector egress.EgressContentInspector
	m.rt.EgressContentEdition = func() error { return nil }
	m.rt.EgressContentPolicies = EgressContentPolicyFunc(func(
		_ context.Context,
		_ EgressInspectionTarget,
		auditSink func(context.Context, egress.InspectionAuditEvent) error,
	) (EgressInspectionBinding, error) {
		insp := &stubEgressContentInspector{
			mode:    egress.InspectionModeBlock,
			canary:  canaryAWS,
			onAudit: auditSink,
		}
		wiredInspector = insp
		return EgressInspectionBinding{
			Content:  insp,
			Response: stubResponseStreamInspector{},
		}, nil
	})

	// 1. Verify prepareChild wires ContentInspector and ResponseInspector onto LaunchSpec.NetworkPolicy.
	dto, err := m.createRun(ctx, tenant, CreateRunParams{
		Transport:          TransportStreamJSON,
		Isolation:          IsolationNative,
		Actor:              "user:dev1",
		ActorKind:          model.ActorUser,
		ProviderProfileRef: prof.Ref,
		Model:              "lab-ok",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	spec := runner.lastSpec()
	if spec.NetworkPolicy == nil {
		t.Fatal("expected non-nil NetworkPolicy on launched session")
	}
	if spec.NetworkPolicy.ContentInspector == nil || spec.NetworkPolicy.ResponseInspector == nil {
		t.Fatalf("prepareChild did not wire egress inspectors onto LaunchSpec.NetworkPolicy: %+v", spec.NetworkPolicy)
	}

	// 2. Inject an actual AKIA... secret into an inspected request and prove recordEgressDLPInspection
	// writes a verified signed audit-chain entry without leaking the raw secret.
	secretPayload := []byte(`{"model":"lab-ok","messages":[{"role":"user","content":"key=` + canaryAWS + `"}]}`)
	res, err := wiredInspector.InspectRequest(ctx, &egress.InspectionRequest{
		RequestID:   "req_chain_1",
		Host:        "api.example.invalid",
		Path:        "/v1/messages",
		Method:      http.MethodPost,
		ContentType: "application/json",
		Body:        secretPayload,
	})
	if err != nil {
		t.Fatalf("InspectRequest: %v", err)
	}
	if res.Action != egress.ActionBlock {
		t.Fatalf("action = %q, want block", res.Action)
	}

	wantSum := sha256.Sum256(secretPayload)
	wantPrefix := hex.EncodeToString(wantSum[:])[:16]
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit store does not implement CanonicalWalker")
		}
		found := 0
		if err := walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, canonical string, _ []byte) error {
			if strings.Contains(canonical, canaryAWS) {
				t.Fatalf("audit chain leaked raw secret canary %q: %s", canaryAWS, canonical)
			}
			if ev.Action == "sessions.proxy.policy_block" {
				found++
				if ev.TargetKind != runKind || ev.TargetID.IsZero() {
					t.Errorf("unexpected audit target: kind=%q id=%q", ev.TargetKind, ev.TargetID)
				}
				if !strings.Contains(canonical, wantPrefix) || !strings.Contains(canonical, "aws-access-key") {
					t.Errorf("audit canonical entry missing expected metadata: %s", canonical)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if found != 1 {
			t.Fatalf("found %d sessions.proxy.policy_block audit events, want 1", found)
		}
		report, err := sc.Audit().Verify(ctx, 0)
		if err != nil {
			return err
		}
		if !report.OK {
			t.Fatalf("audit chain verification failed: %s", report.Reason)
		}
		return nil
	}); err != nil {
		t.Fatalf("audit chain view: %v", err)
	}

	// 3. Verify terminalNetwork strips ContentInspector and ResponseInspector from the terminal's policy.
	launcherID := model.NewID()
	const wsRef = "ws_term_strip"
	const termRunRef = "run_term_strip"
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		coreWS, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = runs.Create(ctx, model.Record{
			colRunRef:              termRunRef,
			colState:               stateRunning,
			colTransport:           string(TransportStreamJSON),
			colPermissionMode:      "default",
			colIsolation:           string(IsolationNative),
			colLastEventSeq:        int64(0),
			colWorkspaceRef:        wsRef,
			colRunAuthzWorkspaceID: coreWS.ID.String(),
			colRunLauncherUserID:   launcherID.String(),
		})
		return err
	}); err != nil {
		t.Fatalf("seed terminal run: %v", err)
	}
	m.rt.putLive(&liveRun{
		tenant:    tenant,
		runRef:    termRunRef,
		transport: TransportStreamJSON,
		ring:      newOutputRing(8, 1024),
		companion: LaunchSpec{
			NetworkPolicy: &egress.Policy{
				Providers:         []string{"https://api.example.invalid/"},
				ContentInspector:  wiredInspector,
				ResponseInspector: stubResponseStreamInspector{},
			},
		},
	})
	t.Cleanup(func() { m.rt.dropLive(tenant, termRunRef) })

	termPol, err := m.terminalNetwork(ctx, tenant, &resolvedWorkspace{ref: wsRef}, termRunRef, launcherID)
	if err != nil {
		t.Fatalf("terminalNetwork: %v", err)
	}
	if termPol == nil {
		t.Fatal("terminalNetwork returned nil policy")
	}
	if termPol.ContentInspector != nil || termPol.ResponseInspector != nil {
		t.Fatalf("terminalNetwork must strip inspection hooks: content=%v response=%v", termPol.ContentInspector, termPol.ResponseInspector)
	}

	// 4. Verify prepareChild fails closed if policy resolution returns an error.
	m.rt.EgressContentPolicies = EgressContentPolicyFunc(func(context.Context, EgressInspectionTarget, func(context.Context, egress.InspectionAuditEvent) error) (EgressInspectionBinding, error) {
		return EgressInspectionBinding{}, errors.New("policy backend unavailable")
	})
	if _, err := m.createRun(ctx, tenant, CreateRunParams{
		Transport:          TransportStreamJSON,
		Isolation:          IsolationNative,
		Actor:              "user:dev1",
		ActorKind:          model.ActorUser,
		ProviderProfileRef: prof.Ref,
		Model:              "lab-ok",
	}); err == nil {
		t.Fatal("expected createRun to fail closed when EgressContentPolicies returns an error")
	}
	_ = dto
}
