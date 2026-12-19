// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

type fakeOutputConnector struct {
	desc       sdk.Descriptor
	openErr    error
	notifyErr  error
	closeErr   error
	openedCfg  sdk.Config
	lastNotify sdk.Notification
	closed     bool
}

func (f *fakeOutputConnector) Descriptor() sdk.Descriptor { return f.desc }

func (f *fakeOutputConnector) Open(_ context.Context, cfg sdk.Config) error {
	f.openedCfg = cfg
	return f.openErr
}

func (f *fakeOutputConnector) Notify(_ context.Context, n sdk.Notification) error {
	f.lastNotify = n
	return f.notifyErr
}

func (f *fakeOutputConnector) Close(_ context.Context) error {
	f.closed = true
	return f.closeErr
}

type fakeOutputServiceClient struct {
	describeResp *pb.DescribeResponse
	describeErr  error
	openErr      error
	notifyResp   *pb.NotifyResponse
	notifyErr    error
	closeErr     error
	lastOpen     *pb.OpenRequest
	lastNotify   *pb.NotifyRequest
}

func (f *fakeOutputServiceClient) Describe(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.DescribeResponse, error) {
	return f.describeResp, f.describeErr
}

func (f *fakeOutputServiceClient) Open(_ context.Context, in *pb.OpenRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	f.lastOpen = in
	if f.openErr != nil {
		return nil, f.openErr
	}
	return &pb.Empty{}, nil
}

func (f *fakeOutputServiceClient) Notify(_ context.Context, in *pb.NotifyRequest, _ ...grpc.CallOption) (*pb.NotifyResponse, error) {
	f.lastNotify = in
	return f.notifyResp, f.notifyErr
}

func (f *fakeOutputServiceClient) Close(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.Empty, error) {
	if f.closeErr != nil {
		return nil, f.closeErr
	}
	return &pb.Empty{}, nil
}

func TestOutputServerDescribeOpenClose(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	wantDesc := sdk.Descriptor{
		Name:       "olivares.fake-output",
		Version:    "1.2.3",
		APIVersion: sdk.APIVersion,
		Type:       sdk.TypeOutput,
		Title:      "Fake Output",
	}

	impl := &fakeOutputConnector{desc: wantDesc}
	srv := &outputServer{impl: impl}

	descResp, err := srv.Describe(ctx, &pb.Empty{})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	gotDesc := descriptorFromPB(descResp.GetDescriptor_())
	if gotDesc.Name != wantDesc.Name || gotDesc.Type != sdk.TypeOutput {
		t.Fatalf("Describe mismatch: got %+v, want %+v", gotDesc, wantDesc)
	}

	if _, err := srv.Open(ctx, &pb.OpenRequest{Config: configToPB(sdk.Config{Settings: map[string]string{"url": "https://example.test"}})}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if impl.openedCfg.Get("url") != "https://example.test" {
		t.Errorf("opened url = %q, want https://example.test", impl.openedCfg.Get("url"))
	}

	if _, err := srv.Close(ctx, &pb.Empty{}); err != nil || !impl.closed {
		t.Fatalf("Close: err=%v closed=%v", err, impl.closed)
	}

	errImpl := &fakeOutputConnector{
		openErr:  errors.New("bad config"),
		closeErr: errors.New("close failed"),
	}
	errSrv := &outputServer{impl: errImpl}
	if _, err := errSrv.Open(ctx, &pb.OpenRequest{}); err == nil {
		t.Error("Open should propagate impl error")
	}
	if _, err := errSrv.Close(ctx, &pb.Empty{}); err == nil {
		t.Error("Close should propagate impl error")
	}
}

func TestOutputServerNotifyOutcomesTable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	req := &pb.NotifyRequest{
		Notification: notificationToPB(sdk.Notification{
			Type:     "finding.reported",
			Title:    "Alert",
			Body:     "Details",
			Severity: model.SeverityHigh,
			Tenant:   "tenant-1",
			Time:     time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC),
		}),
	}

	cases := []struct {
		name              string
		notifyErr         error
		wantOutcome       sdk.DeliveryOutcome
		wantSent          int32
		wantRejected      int32
		wantLocator       sdk.RejectionLocator
		wantFirstRejected int32
		wantCode          int32
		wantMsgNonEmpty   bool
	}{
		{
			name:            "success",
			notifyErr:       nil,
			wantOutcome:     sdk.OutcomeDelivered,
			wantMsgNonEmpty: false,
		},
		{
			name:              "plain_error_becomes_indeterminate",
			notifyErr:         errors.New("connection refused"),
			wantOutcome:       sdk.OutcomeIndeterminate,
			wantSent:          0,
			wantRejected:      -1,
			wantLocator:       sdk.LocatorNone,
			wantFirstRejected: -1,
			wantMsgNonEmpty:   true,
		},
		{
			name: "structured_delivery_error_preserved",
			notifyErr: sdk.NewDeliveryError(sdk.DeliveryReport{
				Outcome:       sdk.OutcomePartial,
				Sent:          10,
				Rejected:      2,
				Locator:       sdk.LocatorOrdinal,
				FirstRejected: 3,
				Code:          400,
			}, errors.New("two records invalid")),
			wantOutcome:       sdk.OutcomePartial,
			wantSent:          10,
			wantRejected:      2,
			wantLocator:       sdk.LocatorOrdinal,
			wantFirstRejected: 3,
			wantCode:          400,
			wantMsgNonEmpty:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &outputServer{impl: &fakeOutputConnector{notifyErr: tc.notifyErr}}
			resp, err := srv.Notify(ctx, req)
			if err != nil {
				t.Fatalf("Notify RPC returned transport error: %v", err)
			}
			if sdk.DeliveryOutcome(resp.GetOutcome()) != tc.wantOutcome {
				t.Errorf("Outcome = %v, want %v", sdk.DeliveryOutcome(resp.GetOutcome()), tc.wantOutcome)
			}
			if resp.GetSent() != tc.wantSent || resp.GetRejected() != tc.wantRejected {
				t.Errorf("Sent/Rejected = %d/%d, want %d/%d", resp.GetSent(), resp.GetRejected(), tc.wantSent, tc.wantRejected)
			}
			if sdk.RejectionLocator(resp.GetLocator()) != tc.wantLocator || resp.GetFirstRejected() != tc.wantFirstRejected {
				t.Errorf("Locator/FirstRejected = %v/%d, want %v/%d",
					sdk.RejectionLocator(resp.GetLocator()), resp.GetFirstRejected(), tc.wantLocator, tc.wantFirstRejected)
			}
			if resp.GetCode() != tc.wantCode {
				t.Errorf("Code = %d, want %d", resp.GetCode(), tc.wantCode)
			}
			if hasMsg := resp.GetErrorMessage() != ""; hasMsg != tc.wantMsgNonEmpty {
				t.Errorf("ErrorMessage = %q, wantNonEmpty=%v", resp.GetErrorMessage(), tc.wantMsgNonEmpty)
			}
		})
	}
}

func TestOutputClientLifecycleAndNotifyTable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	desc := sdk.Descriptor{Name: "olivares.out", Version: "1.0.0", Type: sdk.TypeOutput}

	t.Run("descriptor_open_close", func(t *testing.T) {
		fc := &fakeOutputServiceClient{}
		client := &outputClient{client: fc, desc: desc}
		if client.Descriptor().Name != desc.Name {
			t.Errorf("Descriptor().Name = %q, want %q", client.Descriptor().Name, desc.Name)
		}
		if err := client.Open(ctx, sdk.Config{Settings: map[string]string{"k": "v"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if fc.lastOpen == nil || configFromPB(fc.lastOpen.GetConfig()).Get("k") != "v" {
			t.Errorf("Open did not forward config: %+v", fc.lastOpen)
		}
		if err := client.Close(ctx); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	cases := []struct {
		name          string
		resp          *pb.NotifyResponse
		rpcErr        error
		wantErr       bool
		wantDelivery  bool
		wantOutcome   sdk.DeliveryOutcome
		wantCode      int
		wantErrSubstr string
	}{
		{
			name:    "delivered_without_error",
			resp:    &pb.NotifyResponse{Outcome: uint32(sdk.OutcomeDelivered)},
			wantErr: false,
		},
		{
			name:          "transport_error_wraps_plugin_notify",
			rpcErr:        errors.New("eof"),
			wantErr:       true,
			wantDelivery:  false,
			wantOutcome:   sdk.OutcomeIndeterminate,
			wantErrSubstr: "plugin notify",
		},
		{
			name: "application_rejection_rebuilt_as_delivery_error",
			resp: &pb.NotifyResponse{
				Outcome:       uint32(sdk.OutcomeRejected),
				Sent:          1,
				Rejected:      1,
				Locator:       uint32(sdk.LocatorAggregateCount),
				FirstRejected: 99,
				Code:          422,
				ErrorMessage:  "invalid schema",
			},
			wantErr:       true,
			wantDelivery:  true,
			wantOutcome:   sdk.OutcomeRejected,
			wantCode:      422,
			wantErrSubstr: "invalid schema",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &outputClient{
				client: &fakeOutputServiceClient{notifyResp: tc.resp, notifyErr: tc.rpcErr},
				desc:   desc,
			}
			err := client.Notify(ctx, sdk.Notification{Title: "hello"})
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("Notify() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Notify() error = nil, want error")
			}
			if tc.wantErrSubstr != "" && !strings.Contains(err.Error(), tc.wantErrSubstr) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErrSubstr)
			}
			var de *sdk.DeliveryError
			isDelivery := errors.As(err, &de)
			if isDelivery != tc.wantDelivery {
				t.Fatalf("errors.As(DeliveryError) = %v, want %v (err=%v)", isDelivery, tc.wantDelivery, err)
			}
			report := sdk.ReportFor(err)
			if report.Outcome != tc.wantOutcome || report.Code != tc.wantCode {
				t.Errorf("ReportFor() = %+v, want outcome=%v code=%d", report, tc.wantOutcome, tc.wantCode)
			}
			if isDelivery && report.Locator == sdk.LocatorAggregateCount && report.FirstRejected != -1 {
				t.Errorf("LocatorAggregateCount should normalize FirstRejected to -1, got %d", report.FirstRejected)
			}
		})
	}
}
