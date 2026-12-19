// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/sdk"
)

type sweepTestKillSwitch struct {
	mu    sync.Mutex
	state governance.StopState
	err   error
	calls int
}

func (k *sweepTestKillSwitch) KillSwitchState(_ context.Context, _ model.TenantID) (governance.StopState, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls++
	return k.state, k.err
}

type sweepTestUpstream struct {
	mu      sync.Mutex
	cancels []mcpc.UpstreamRequest
	failErr error
}

func (u *sweepTestUpstream) Forward(_ context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.cancels = append(u.cancels, req)
	if u.failErr != nil {
		return mcpc.UpstreamResult{State: mcpc.DispatchNotSent}, u.failErr
	}
	return mcpc.UpstreamResult{
		Result: json.RawMessage(`{"resultType":"complete"}`),
		State:  mcpc.DispatchCompleted,
	}, nil
}

type sweepTestAuditor struct {
	mu  sync.Mutex
	seq int
}

func (a *sweepTestAuditor) Record(_ context.Context, _ mcpc.ToolDecision, binding sdk.EvidenceBinding) mcpc.GateRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq++
	receipt := sdk.EvidenceReceipt{
		OperationID:  binding.OperationID,
		EffectDigest: binding.EffectDigest,
		EvidenceRef:  fmt.Sprintf("sweep-ev-%d", a.seq),
	}
	return mcpc.GateRecord{
		Binding:    binding,
		Receipt:    receipt,
		State:      mcpc.GateRecordFresh,
		FenceToken: "sweep-fence-1",
	}
}

func (a *sweepTestAuditor) BeforeEffect(_ context.Context, rec mcpc.GateRecord) sdk.EvidenceReceipt {
	return rec.Receipt
}

func (a *sweepTestAuditor) Settle(_ context.Context, out mcpc.GateOutcome) mcpc.GateSettlement {
	ref := out.Record.Receipt.EvidenceRef + "-settle"
	return mcpc.GateSettlement{
		Outcome: mcpc.RecordedOutcome{
			State:        out.State,
			ResultDigest: out.ResultDigest,
			OutcomeRef:   ref,
		},
		EvidenceRef: ref,
	}
}

type sweepTestDurableStore struct {
	tasks []mcpc.DurableTaskView
}

func (s *sweepTestDurableStore) Register(_ context.Context, _ mcpc.DurableTaskIntent) (mcpc.DurableTaskRef, error) {
	return mcpc.DurableTaskRef{}, errors.New("not implemented")
}

func (s *sweepTestDurableStore) Get(_ context.Context, _ mcpc.TaskOwner, _ string, _ int64) (mcpc.DurableTaskView, error) {
	return mcpc.DurableTaskView{}, errors.New("not implemented")
}

func (s *sweepTestDurableStore) UpdateObservation(_ context.Context, _ mcpc.TaskOwner, _ mcpc.DurableTaskObservation) error {
	return nil
}

func (s *sweepTestDurableStore) List(_ context.Context, _ mcpc.TaskOwner, cursor string, _ int) (mcpc.DurableTaskPage, error) {
	if cursor != "" {
		return mcpc.DurableTaskPage{}, nil
	}
	return mcpc.DurableTaskPage{Tasks: s.tasks}, nil
}

func newSweepTestResourceServer(t *testing.T, tenant model.TenantID, up mcpc.Upstream, taskSubjects map[string]string) *mcpc.ResourceServer {
	t.Helper()
	now := time.Now().UTC()
	var views []mcpc.DurableTaskView
	var gen int64
	for taskID, subject := range taskSubjects {
		gen++
		views = append(views, mcpc.DurableTaskView{
			Ref: mcpc.DurableTaskRef{
				TaskID:     taskID,
				Generation: gen,
				BindingID:  "bind-" + taskID,
				WorkItemID: "work-" + taskID,
				SID:        "sid-" + taskID,
			},
			Intent: mcpc.DurableTaskIntent{
				Owner: mcpc.TaskOwner{
					Tenant:  tenant.String(),
					Issuer:  "https://auth.example.com",
					Subject: subject,
				},
				TaskID:        taskID,
				Tool:          "search",
				RequiredScope: "tools:read",
				CreatedAt:     now,
			},
			Observation: mcpc.DurableTaskObservation{
				TaskID:     taskID,
				Generation: gen,
				Kind:       mcpc.DurableTaskObservationRegister,
				Verdict:    mcpc.DurableTaskVerdictClean,
				ObservedAt: now,
			},
		})
	}
	rs, err := mcpc.NewResourceServer(mcpc.ResourceServerConfig{
		Resource:             "https://mcp.example.com",
		AuthorizationServers: []string{"https://auth.example.com"},
		Issuers: []mcpc.IssuerTrust{
			{
				Issuer:  "https://auth.example.com",
				JWKSURL: "https://auth.example.com/.well-known/jwks.json",
			},
		},
		Tenant:           tenant.String(),
		DurableTaskStore: &sweepTestDurableStore{tasks: views},
		Upstream:         up,
		Auditor:          &sweepTestAuditor{},
	})
	if err != nil {
		t.Fatalf("NewResourceServer: %v", err)
	}
	return rs
}

func TestLoadMCPTaskKillSwitchSweepInterval(t *testing.T) {
	const defaultInterval = 5 * time.Second

	cases := []struct {
		name     string
		envVal   string
		want     time.Duration
		wantWarn bool
	}{
		{
			name:   "empty uses default",
			envVal: "",
			want:   defaultInterval,
		},
		{
			name:   "whitespace-only uses default",
			envVal: "   \t ",
			want:   defaultInterval,
		},
		{
			name:   "valid positive duration overrides default",
			envVal: " 250ms ",
			want:   250 * time.Millisecond,
		},
		{
			name:   "zero duration disables sweep",
			envVal: "0s",
			want:   0,
		},
		{
			name:   "bare zero disables sweep",
			envVal: "0",
			want:   0,
		},
		{
			name:     "negative duration falls back to default with warning",
			envVal:   "-1s",
			want:     defaultInterval,
			wantWarn: true,
		},
		{
			name:     "unparseable duration falls back to default with warning",
			envVal:   "not-a-duration",
			want:     defaultInterval,
			wantWarn: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			got := loadMCPTaskKillSwitchSweepInterval(func(key string) string {
				if key == envMCPTaskKillSwitchSweep {
					return tc.envVal
				}
				return ""
			}, defaultInterval, logger)

			if got != tc.want {
				t.Errorf("interval = %s, want %s", got, tc.want)
			}
			hasWarn := strings.Contains(logs.String(), "invalid task kill-switch sweep interval")
			if hasWarn != tc.wantWarn {
				t.Errorf("warn logged = %t, want %t (logs: %q)", hasWarn, tc.wantWarn, logs.String())
			}
		})
	}
}

func TestStartTaskKillSwitchSweepGuardsAndShutdown(t *testing.T) {
	tenant := model.NewTenantID()
	up := &sweepTestUpstream{}
	rs := newSweepTestResourceServer(t, tenant, up, nil)
	guard := &sweepTestKillSwitch{}

	nilCases := []struct {
		name   string
		srv    *http.Server
		rs     *mcpc.ResourceServer
		guard  KillSwitch
		tenant model.TenantID
		env    string
	}{
		{name: "nil server", srv: nil, rs: rs, guard: guard, tenant: tenant},
		{name: "nil resource server", srv: &http.Server{}, rs: nil, guard: guard, tenant: tenant},
		{name: "nil guard", srv: &http.Server{}, rs: rs, guard: nil, tenant: tenant},
		{name: "zero tenant", srv: &http.Server{}, rs: rs, guard: guard, tenant: ""},
		{name: "disabled via env 0", srv: &http.Server{}, rs: rs, guard: guard, tenant: tenant, env: "0"},
	}

	for _, tc := range nilCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envMCPTaskKillSwitchSweep, tc.env)
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			if ch := StartTaskKillSwitchSweep(tc.srv, tc.rs, tc.guard, tc.tenant, time.Second, logger); ch != nil {
				t.Fatalf("StartTaskKillSwitchSweep() = non-nil channel, want nil")
			}
		})
	}

	t.Run("active sweep runs and stops cleanly on server shutdown", func(t *testing.T) {
		t.Setenv(envMCPTaskKillSwitchSweep, "5ms")
		srv := &http.Server{}
		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		done := StartTaskKillSwitchSweep(srv, rs, guard, tenant, time.Second, logger)
		if done == nil {
			t.Fatal("StartTaskKillSwitchSweep() = nil, want active channel")
		}
		if err := srv.Shutdown(context.Background()); err != nil {
			t.Fatalf("srv.Shutdown: %v", err)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("sweep goroutine did not exit after server shutdown")
		}
		if !strings.Contains(logs.String(), "task kill-switch sweep wired") {
			t.Errorf("expected wired log message, got %q", logs.String())
		}
	})
}

func TestSweepMCPTasksForKillSwitchCoverage(t *testing.T) {
	t.Run("guard error logs error and cancels nothing", func(t *testing.T) {
		tenant := model.NewTenantID()
		up := &sweepTestUpstream{}
		rs := newSweepTestResourceServer(t, tenant, up, map[string]string{"task-1": "agent:a"})
		guard := &sweepTestKillSwitch{err: errors.New("store offline")}

		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		sweepMCPTasksForKillSwitch(context.Background(), rs, guard, tenant, logger)

		if len(up.cancels) != 0 {
			t.Fatalf("upstream cancels = %d, want 0", len(up.cancels))
		}
		if !strings.Contains(logs.String(), "could not read stop state") {
			t.Errorf("expected error log, got %q", logs.String())
		}
	})

	t.Run("no active stop leaves tasks untouched", func(t *testing.T) {
		tenant := model.NewTenantID()
		up := &sweepTestUpstream{}
		rs := newSweepTestResourceServer(t, tenant, up, map[string]string{"task-1": "agent:a"})
		guard := &sweepTestKillSwitch{state: governance.StopState{}}

		sweepMCPTasksForKillSwitch(context.Background(), rs, guard, tenant, nil)
		if len(up.cancels) != 0 {
			t.Fatalf("upstream cancels = %d, want 0", len(up.cancels))
		}
	})

	t.Run("estate stop cancels all active tasks for the tenant", func(t *testing.T) {
		tenant := model.NewTenantID()
		stopID := model.NewID()
		up := &sweepTestUpstream{}
		rs := newSweepTestResourceServer(t, tenant, up, map[string]string{
			"task-a": "agent:alpha",
			"task-b": "agent:beta",
		})
		guard := &sweepTestKillSwitch{
			state: governance.StopState{
				EstateStopped: true,
				EstateStopID:  stopID,
			},
		}

		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		sweepMCPTasksForKillSwitch(context.Background(), rs, guard, tenant, logger)

		if len(up.cancels) != 2 {
			t.Fatalf("upstream cancels = %d, want 2", len(up.cancels))
		}
		if !strings.Contains(logs.String(), "scope=estate") || !strings.Contains(logs.String(), "cancelled=2") { //nolint:misspell // matches the log key emitted by sweep.go
			t.Errorf("unexpected estate sweep log: %q", logs.String())
		}
	})

	t.Run("agent stop cancels only targeted subject and skips blank refs", func(t *testing.T) {
		tenant := model.NewTenantID()
		stopID := model.NewID()
		up := &sweepTestUpstream{}
		rs := newSweepTestResourceServer(t, tenant, up, map[string]string{
			"task-alpha": "agent:alpha",
			"task-beta":  "agent:beta",
		})
		guard := &sweepTestKillSwitch{
			state: governance.StopState{
				AgentRefs: map[string]model.ID{
					"   ":           model.NewID(),
					" agent:alpha ": stopID,
				},
			},
		}

		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		sweepMCPTasksForKillSwitch(context.Background(), rs, guard, tenant, logger)

		if len(up.cancels) != 1 {
			t.Fatalf("upstream cancels = %d, want 1", len(up.cancels))
		}
		if up.cancels[0].Subject != "agent:alpha" {
			t.Errorf("canceled subject = %q, want agent:alpha", up.cancels[0].Subject)
		}
		if !strings.Contains(logs.String(), "scope=agent") || !strings.Contains(logs.String(), "subject=agent:alpha") {
			t.Errorf("unexpected agent sweep log: %q", logs.String())
		}
	})
}

func TestLogMCPSweepResult(t *testing.T) {
	tenant := model.NewTenantID()

	cases := []struct {
		name         string
		nilLogger    bool
		scope        string
		subject      string
		canceled     int
		err          error
		wantContains []string
		wantEmpty    bool
	}{
		{
			name:      "nil logger is a no-op",
			nilLogger: true,
			scope:     "estate",
			canceled:  2,
			wantEmpty: true,
		},
		{
			name:      "zero canceled and nil error emits no log",
			scope:     "estate",
			canceled:  0,
			wantEmpty: true,
		},
		{
			name:         "canceled count logs info with subject when set",
			scope:        "agent",
			subject:      "agent:a",
			canceled:     3,
			wantContains: []string{"canceled active tasks", "scope=agent", "subject=agent:a", "cancelled=3"}, //nolint:misspell // matches the log key emitted by sweep.go
		},
		{
			name:         "cancellation error logs warn",
			scope:        "estate",
			canceled:     1,
			err:          errors.New("upstream timeout"),
			wantContains: []string{"completed with cancellation errors", "scope=estate", "cancelled=1", "upstream timeout"}, //nolint:misspell // matches the log key emitted by sweep.go
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			var logger *slog.Logger
			if !tc.nilLogger {
				logger = slog.New(slog.NewTextHandler(&logs, nil))
			}
			logMCPSweepResult(logger, tenant, tc.scope, tc.subject, tc.canceled, tc.err)
			out := logs.String()
			if tc.wantEmpty {
				if out != "" {
					t.Errorf("got log %q, want empty", out)
				}
				return
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(out, sub) {
					t.Errorf("log %q missing %q", out, sub)
				}
			}
		})
	}
}
