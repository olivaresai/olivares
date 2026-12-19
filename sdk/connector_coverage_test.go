// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type connCovSink struct {
	emitted []model.Observation
	emitErr error
}

func (s *connCovSink) Emit(_ context.Context, obs model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.emitted = append(s.emitted, obs)
	return nil
}

type connCovSource struct {
	desc      sdk.Descriptor
	openErr   error
	checkErr  error
	gatherErr error
	closeErr  error
	toEmit    []model.Observation
	openedCfg sdk.Config
	closed    bool
}

func (s *connCovSource) Descriptor() sdk.Descriptor { return s.desc }

func (s *connCovSource) Open(_ context.Context, cfg sdk.Config) error {
	s.openedCfg = cfg
	return s.openErr
}

func (s *connCovSource) Check(_ context.Context) error {
	return s.checkErr
}

func (s *connCovSource) Gather(ctx context.Context, sink sdk.Sink) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, obs := range s.toEmit {
		if err := sink.Emit(ctx, obs); err != nil {
			return err
		}
	}
	return s.gatherErr
}

func (s *connCovSource) Close(_ context.Context) error {
	s.closed = true
	return s.closeErr
}

type connCovOutput struct {
	desc      sdk.Descriptor
	openErr   error
	notifyErr error
	closeErr  error
	received  []sdk.Notification
	closed    bool
}

func (o *connCovOutput) Descriptor() sdk.Descriptor { return o.desc }

func (o *connCovOutput) Open(_ context.Context, _ sdk.Config) error {
	return o.openErr
}

func (o *connCovOutput) Notify(_ context.Context, n sdk.Notification) error {
	if o.notifyErr != nil {
		return o.notifyErr
	}
	o.received = append(o.received, n)
	return nil
}

func (o *connCovOutput) Close(_ context.Context) error {
	o.closed = true
	return o.closeErr
}

func TestConnectorIdempotencyKeyAndNotificationTableCoverage(t *testing.T) {
	if sdk.IdempotencyKeyField != "idempotency_key" {
		t.Fatalf("IdempotencyKeyField = %q, want %q", sdk.IdempotencyKeyField, "idempotency_key")
	}

	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name         string
		notification sdk.Notification
		wantActions  int
		wantKey      string
	}{
		{
			name: "plain notification without actions",
			notification: sdk.Notification{
				Type:     "finding.reported",
				Title:    "Policy alert",
				Body:     "Access drift detected",
				Severity: model.SeverityMedium,
				Tenant:   "tenant-a",
				Fields:   map[string]string{sdk.IdempotencyKeyField: "deliv-1"},
				Time:     now,
			},
			wantActions: 0,
			wantKey:     "deliv-1",
		},
		{
			name: "interactive notification with approve and deny actions",
			notification: sdk.Notification{
				Type:     "approval.requested",
				Title:    "Approval required",
				Body:     "Approve temporary access",
				Severity: model.SeverityHigh,
				Tenant:   "tenant-b",
				Fields: map[string]string{
					sdk.IdempotencyKeyField: "deliv-2",
					"approval_id":           "apr-42",
				},
				Time: now,
				Actions: []sdk.NotificationAction{
					{Label: "Approve", ID: "approve", Value: "approve:apr-42", Style: "primary"},
					{Label: "Deny", ID: "deny", Value: "deny:apr-42", Style: "danger"},
					{Label: "Details", ID: "details", Value: "apr-42", Style: ""},
				},
			},
			wantActions: 3,
			wantKey:     "deliv-2",
		},
		{
			name: "critical severity minimal notification",
			notification: sdk.Notification{
				Type:     "finding.reported",
				Title:    "Critical exposure",
				Severity: model.SeverityCritical,
			},
			wantActions: 0,
			wantKey:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.notification.Actions) != tc.wantActions {
				t.Fatalf("Actions len = %d, want %d", len(tc.notification.Actions), tc.wantActions)
			}
			if got := tc.notification.Fields[sdk.IdempotencyKeyField]; got != tc.wantKey {
				t.Fatalf("Fields[%q] = %q, want %q", sdk.IdempotencyKeyField, got, tc.wantKey)
			}
		})
	}
}

func TestSourceConnectorAndCheckerLifecycleCoverage(t *testing.T) {
	openSentinel := errors.New("missing config")
	checkSentinel := errors.New("target unreachable")
	sinkSentinel := errors.New("sink closed")
	gatherSentinel := errors.New("poll failed")

	edge := model.EdgeObservation{
		OriginKind:   "agent",
		OriginRef:    "agent-1",
		ResourceKind: "postgres.table",
		ResourceRef:  "public.orders",
		Mode:         model.ModeRead,
		Source:       model.SignalPGAudit,
		Confidence:   model.ConfidenceAttributed,
	}

	cases := []struct {
		name        string
		openErr     error
		checkErr    error
		sinkErr     error
		gatherErr   error
		cancelCtx   bool
		wantEmitted int
		wantErr     error
	}{
		{
			name:        "full lifecycle emits observations",
			wantEmitted: 1,
		},
		{
			name:    "open error aborts before gather",
			openErr: openSentinel,
			wantErr: openSentinel,
		},
		{
			name:     "check error surfaces on probe",
			checkErr: checkSentinel,
			wantErr:  checkSentinel,
		},
		{
			name:    "sink error is fatal to gather",
			sinkErr: sinkSentinel,
			wantErr: sinkSentinel,
		},
		{
			name:      "gather fault returns error",
			gatherErr: gatherSentinel,
			wantErr:   gatherSentinel,
		},
		{
			name:      "canceled context stops gather",
			cancelCtx: true,
			wantErr:   context.Canceled,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &connCovSource{
				desc: sdk.Descriptor{
					Name:       "acme.audit-source",
					Version:    "1.0.0",
					APIVersion: sdk.APIVersion,
					Type:       sdk.TypeSource,
				},
				openErr:   tc.openErr,
				checkErr:  tc.checkErr,
				gatherErr: tc.gatherErr,
				toEmit:    []model.Observation{edge},
			}

			var _ sdk.SourceConnector = src
			var _ sdk.SourceChecker = src

			if src.Descriptor().Type != sdk.TypeSource {
				t.Fatalf("Descriptor().Type = %q, want %q", src.Descriptor().Type, sdk.TypeSource)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			err := src.Open(ctx, sdk.Config{Settings: map[string]string{"endpoint": "https://example.invalid"}})
			if tc.openErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Open() err = %v, want %v", err, tc.wantErr)
				}
				if closeErr := src.Close(ctx); closeErr != nil {
					t.Fatalf("Close() after failed Open = %v, want nil", closeErr)
				}
				if !src.closed {
					t.Fatal("expected Close to mark source closed")
				}
				return
			}
			if err != nil {
				t.Fatalf("Open() unexpected err: %v", err)
			}

			if err := src.Check(ctx); tc.checkErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Check() err = %v, want %v", err, tc.wantErr)
				}
				return
			} else if err != nil {
				t.Fatalf("Check() unexpected err: %v", err)
			}

			if tc.cancelCtx {
				cancel()
			}
			sink := &connCovSink{emitErr: tc.sinkErr}
			var _ sdk.Sink = sink

			err = src.Gather(ctx, sink)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Gather() err = %v, want %v", err, tc.wantErr)
				}
			} else {
				if err != nil {
					t.Fatalf("Gather() unexpected err: %v", err)
				}
				if len(sink.emitted) != tc.wantEmitted {
					t.Fatalf("emitted = %d, want %d", len(sink.emitted), tc.wantEmitted)
				}
			}

			if err := src.Close(context.Background()); err != nil {
				t.Fatalf("Close() unexpected err: %v", err)
			}
			if !src.closed {
				t.Fatal("expected Close to run")
			}
		})
	}
}

func TestOutputConnectorLifecycleCoverage(t *testing.T) {
	openErr := errors.New("bad webhook url")
	notifyErr := errors.New("downstream 503")

	cases := []struct {
		name      string
		openErr   error
		notifyErr error
		wantErr   error
		wantCount int
	}{
		{
			name:      "open notify close succeeds",
			wantCount: 1,
		},
		{
			name:    "open failure still allows close",
			openErr: openErr,
			wantErr: openErr,
		},
		{
			name:      "notify failure propagates",
			notifyErr: notifyErr,
			wantErr:   notifyErr,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := &connCovOutput{
				desc: sdk.Descriptor{
					Name:       "acme.webhook-out",
					Version:    "1.0.0",
					APIVersion: sdk.APIVersion,
					Type:       sdk.TypeOutput,
				},
				openErr:   tc.openErr,
				notifyErr: tc.notifyErr,
			}
			var _ sdk.OutputConnector = out

			if out.Descriptor().Type != sdk.TypeOutput {
				t.Fatalf("Descriptor().Type = %q, want %q", out.Descriptor().Type, sdk.TypeOutput)
			}

			ctx := context.Background()
			if err := out.Open(ctx, sdk.Config{Settings: map[string]string{"url": "https://example.invalid/hook"}}); err != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Open() err = %v, want %v", err, tc.wantErr)
				}
				if err := out.Close(ctx); err != nil {
					t.Fatalf("Close() after failed Open = %v, want nil", err)
				}
				return
			}

			err := out.Notify(ctx, sdk.Notification{
				Type:     "finding.reported",
				Title:    "Alert",
				Severity: model.SeverityHigh,
				Fields:   map[string]string{sdk.IdempotencyKeyField: "key-1"},
			})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Notify() err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("Notify() unexpected err: %v", err)
			}

			if len(out.received) != tc.wantCount {
				t.Fatalf("received = %d, want %d", len(out.received), tc.wantCount)
			}
			if err := out.Close(ctx); err != nil {
				t.Fatalf("Close() unexpected err: %v", err)
			}
			if !out.closed {
				t.Fatal("expected Close to mark output closed")
			}
		})
	}
}
