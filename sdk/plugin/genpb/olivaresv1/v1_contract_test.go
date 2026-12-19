// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package olivaresv1_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

func TestComponentTypeEnumValues(t *testing.T) {
	cases := []struct {
		enum pb.ComponentType
		num  int32
		name string
	}{
		{pb.ComponentType_COMPONENT_TYPE_UNSPECIFIED, 0, "COMPONENT_TYPE_UNSPECIFIED"},
		{pb.ComponentType_COMPONENT_TYPE_SOURCE, 1, "COMPONENT_TYPE_SOURCE"},
		{pb.ComponentType_COMPONENT_TYPE_OUTPUT, 2, "COMPONENT_TYPE_OUTPUT"},
		{pb.ComponentType_COMPONENT_TYPE_MODULE, 3, "COMPONENT_TYPE_MODULE"},
		{pb.ComponentType_COMPONENT_TYPE_CONTENT_SOURCE, 4, "COMPONENT_TYPE_CONTENT_SOURCE"},
	}

	if len(pb.ComponentType_name) != len(cases) {
		t.Fatalf("ComponentType_name has %d entries, want %d", len(pb.ComponentType_name), len(cases))
	}
	if len(pb.ComponentType_value) != len(cases) {
		t.Fatalf("ComponentType_value has %d entries, want %d", len(pb.ComponentType_value), len(cases))
	}

	for _, tc := range cases {
		if int32(tc.enum) != tc.num {
			t.Errorf("%s = %d, want %d", tc.name, int32(tc.enum), tc.num)
		}
		if got := tc.enum.String(); got != tc.name {
			t.Errorf("ComponentType(%d).String() = %q, want %q", tc.num, got, tc.name)
		}
		if got, ok := pb.ComponentType_value[tc.name]; !ok || got != tc.num {
			t.Errorf("ComponentType_value[%q] = (%d, %v), want (%d, true)", tc.name, got, ok, tc.num)
		}
		if got, ok := pb.ComponentType_name[tc.num]; !ok || got != tc.name {
			t.Errorf("ComponentType_name[%d] = (%q, %v), want (%q, true)", tc.num, got, ok, tc.name)
		}
	}
}

func TestObservationProtoRoundTrip(t *testing.T) {
	ts := timestamppb.New(time.Date(2026, 7, 1, 12, 30, 0, 0, time.UTC))

	cases := []struct {
		name string
		msg  *pb.Observation
	}{
		{
			name: "empty",
			msg:  &pb.Observation{},
		},
		{
			name: "edge",
			msg: &pb.Observation{
				Payload: &pb.Observation_Edge{
					Edge: &pb.EdgeObservation{
						OriginKind:   "agent",
						OriginRef:    "agent-1",
						ResourceKind: "postgres.table",
						ResourceRef:  "public.orders",
						Mode:         "read",
						Source:       "pg_audit",
						Confidence:   "attributed",
						ToolRef:      "sql_query",
						ObservedAt:   ts,
						Labels:       map[string]string{"env": "prod"},
					},
				},
			},
		},
		{
			name: "cost",
			msg: &pb.Observation{
				Payload: &pb.Observation_Cost{
					Cost: &pb.CostSample{
						ProviderRef:            "anthropic",
						ModelRef:               "claude-sonnet-4",
						SessionRef:             "sess-42",
						InputTokens:            1200,
						OutputTokens:           350,
						CostMicroUsd:           4800,
						OccurredAt:             ts,
						CacheReadTokens:        200,
						CacheCreation_1HTokens: 100,
						CacheCreation_5MTokens: 50,
						WorkspaceRef:           "ws-1",
						ApiKeyRef:              "key-1",
						ServiceTier:            "standard",
						ContextWindow:          "200k",
						InferenceGeo:           "us",
						Gateway:                "direct",
						Provenance:             "billed",
						CostType:               "tokens",
						Actor:                  "dev@example.com",
						Labels:                 map[string]string{"team": "core"},
						Speed:                  "standard",
					},
				},
			},
		},
		{
			name: "finding",
			msg: &pb.Observation{
				Payload: &pb.Observation_Finding{
					Finding: &pb.FindingReport{
						Kind:        "finops_budget_cap",
						Severity:    "high",
						SubjectKind: "budget",
						SubjectRef:  "budget-1",
						Title:       "Monthly cap exceeded",
						DetailHash:  "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
						OccurredAt:  ts,
						OwaspLlm:    []string{"LLM01"},
						OwaspAsi:    []string{"ASI01"},
						Atlas:       []string{"AML.T0051"},
						BudgetEvidence: &pb.BudgetAlertEvidenceSummary{
							SchemaVersion: 1,
							AlertId:       "alert-1",
							AmountClass:   "exact",
							Crossing:      "proven",
							Causes:        []string{"cost_read_failed"},
							DigestVersion: 1,
						},
					},
				},
			},
		},
		{
			name: "metric",
			msg: &pb.Observation{
				Payload: &pb.Observation_Metric{
					Metric: &pb.MetricSample{
						Name:        "agent.tool_calls.count",
						Value:       17,
						Unit:        "calls",
						SubjectKind: "agent",
						SubjectRef:  "agent-1",
						OccurredAt:  ts,
						Dimensions:  map[string]string{"tool": "search"},
						Labels:      map[string]string{"env": "staging"},
						Additive:    true,
					},
				},
			},
		},
		{
			name: "collection_start",
			msg: &pb.Observation{
				Payload: &pb.Observation_CollectionStart{
					CollectionStart: &pb.InventoryCollectionStart{
						Scope: &pb.InventoryScope{
							Contract:  "azure-resource-graph/2022-10-01/id-v1",
							Family:    "azure.resource",
							Selectors: []string{"sub-1", "sub-2"},
						},
						ObservedAt: ts,
					},
				},
			},
		},
		{
			name: "collection_member",
			msg: &pb.Observation{
				Payload: &pb.Observation_CollectionMember{
					CollectionMember: &pb.InventoryCollectionMember{
						Edge: &pb.EdgeObservation{
							OriginKind:   "azure.subscription",
							OriginRef:    "sub-1",
							ResourceKind: "azure.resource",
							ResourceRef:  "/subscriptions/sub-1/providers/test/things/a",
							Source:       "azure",
							ObservedAt:   ts,
						},
					},
				},
			},
		},
		{
			name: "collection_report",
			msg: &pb.Observation{
				Payload: &pb.Observation_CollectionReport{
					CollectionReport: &pb.InventoryCollectionReport{
						State:          "complete",
						Reason:         "exhausted",
						RequestedScope: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
						FulfilledScope: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
						Count:          12,
						ObservedUntil:  ts,
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := proto.Marshal(tc.msg)
			if err != nil {
				t.Fatalf("proto.Marshal: %v", err)
			}
			var got pb.Observation
			if err := proto.Unmarshal(raw, &got); err != nil {
				t.Fatalf("proto.Unmarshal: %v", err)
			}
			if !proto.Equal(tc.msg, &got) {
				t.Fatalf("round-trip mismatch:\ngot:  %v\nwant: %v", &got, tc.msg)
			}
		})
	}
}

func TestEventProtoRoundTrip(t *testing.T) {
	ts := timestamppb.New(time.Date(2026, 7, 2, 8, 15, 0, 0, time.UTC))

	cases := []struct {
		name string
		msg  *pb.Event
	}{
		{
			name: "edge_with_metadata",
			msg: &pb.Event{
				Id:     "evt-1",
				Type:   "edge.observed",
				Tenant: "tenant-a",
				Source: "src-a",
				Time:   ts,
				Payload: &pb.Event_Edge{
					Edge: &pb.EdgeObservation{ResourceRef: "public.users", Mode: "read"},
				},
				SourceRegistration: &pb.SourceRegistration{
					SourceId:       "reg-1",
					SourceRevision: 3,
					EnvironmentRef: "env-local",
					BindingRef:     "bind-1",
				},
				InventoryMember: &pb.InventoryMember{
					RunId:   "run-1",
					Ordinal: 4,
					Digest:  "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				},
				SessionProjection: true,
			},
		},
		{
			name: "cost",
			msg: &pb.Event{
				Id:     "evt-2",
				Type:   "cost.sampled",
				Tenant: "tenant-a",
				Source: "src-cost",
				Time:   ts,
				Payload: &pb.Event_Cost{
					Cost: &pb.CostSample{ProviderRef: "openai", CostMicroUsd: 250},
				},
			},
		},
		{
			name: "finding",
			msg: &pb.Event{
				Id:     "evt-3",
				Type:   "finding.reported",
				Tenant: "tenant-a",
				Source: "src-sec",
				Time:   ts,
				Payload: &pb.Event_Finding{
					Finding: &pb.FindingReport{Kind: "prompt_injection", Severity: "critical"},
				},
			},
		},
		{
			name: "metric",
			msg: &pb.Event{
				Id:     "evt-4",
				Type:   "metric.sampled",
				Tenant: "tenant-a",
				Source: "src-metric",
				Time:   ts,
				Payload: &pb.Event_Metric{
					Metric: &pb.MetricSample{Name: "sessions.count", Value: 5},
				},
			},
		},
		{
			name: "json_payload",
			msg: &pb.Event{
				Id:      "evt-5",
				Type:    "custom.event",
				Tenant:  "tenant-a",
				Source:  "mod-custom",
				Time:    ts,
				Payload: &pb.Event_JsonPayload{JsonPayload: []byte(`{"ok":true}`)},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := proto.Marshal(tc.msg)
			if err != nil {
				t.Fatalf("proto.Marshal: %v", err)
			}
			var got pb.Event
			if err := proto.Unmarshal(raw, &got); err != nil {
				t.Fatalf("proto.Unmarshal: %v", err)
			}
			if !proto.Equal(tc.msg, &got) {
				t.Fatalf("round-trip mismatch:\ngot:  %v\nwant: %v", &got, tc.msg)
			}
		})
	}
}

func TestControlAndContentMessagesProtoRoundTrip(t *testing.T) {
	ts := timestamppb.New(time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC))

	cases := []struct {
		name string
		msg  proto.Message
		zero func() proto.Message
	}{
		{
			name: "descriptor",
			msg: &pb.Descriptor{
				Name:        "olivares.example",
				Version:     "1.0.0",
				ApiVersion:  "v1",
				Type:        pb.ComponentType_COMPONENT_TYPE_SOURCE,
				Title:       "Example Source",
				Description: "Collects example observations",
				ConfigFields: []*pb.ConfigField{
					{Key: "endpoint", Type: "string", Required: true, Default: "https://example.invalid", Secret: false, Description: "API URL"},
				},
				Surfaces: []string{"observation.edge"},
			},
			zero: func() proto.Message { return &pb.Descriptor{} },
		},
		{
			name: "config",
			msg:  &pb.Config{Settings: map[string]string{"workers": "4", "enabled": "true"}},
			zero: func() proto.Message { return &pb.Config{} },
		},
		{
			name: "notification",
			msg: &pb.Notification{
				Type:     "finding.reported",
				Title:    "Alert",
				Body:     "Review required",
				Severity: "high",
				Tenant:   "tenant-1",
				Fields:   map[string]string{"idempotency_key": "tok-1"},
				Time:     ts,
				Actions: []*pb.NotificationAction{
					{Label: "Approve", Id: "approve", Value: "approve:1", Style: "primary"},
				},
			},
			zero: func() proto.Message { return &pb.Notification{} },
		},
		{
			name: "notify_response",
			msg: &pb.NotifyResponse{
				Outcome:       4,
				Sent:          10,
				Rejected:      2,
				Locator:       2,
				FirstRejected: 3,
				Code:          400,
				ErrorMessage:  "2 records rejected",
			},
			zero: func() proto.Message { return &pb.NotifyResponse{} },
		},
		{
			name: "content_list_request",
			msg:  &pb.ContentListRequest{Cursor: "cur-1", MaxItems: 50, MaxBytes: 65536},
			zero: func() proto.Message { return &pb.ContentListRequest{} },
		},
		{
			name: "content_doc_ref",
			msg: &pb.ContentDocRef{
				DocId:       "doc-1",
				Title:       "Runbook",
				ContentType: "text/markdown",
				ModifiedAt:  ts,
				NextCursor:  "cur-2",
			},
			zero: func() proto.Message { return &pb.ContentDocRef{} },
		},
		{
			name: "content_document",
			msg: &pb.ContentDocument{
				Source:         "confluence",
				DocId:          "doc-1",
				Title:          "Runbook",
				Body:           []byte("# Runbook\n"),
				ContentType:    "text/markdown",
				Acl:            []string{"group:eng"},
				Classification: "internal",
				SpaceRef:       "ENG",
				ModifiedAt:     ts,
				Attributes:     map[string]string{"lang": "en"},
				ExternalLabels: []string{"tier-1"},
			},
			zero: func() proto.Message { return &pb.ContentDocument{} },
		},
		{
			name: "ingest_envelope",
			msg: &pb.IngestEnvelope{
				Tenant: "tenant-1",
				Source: "collector-1",
				Observation: &pb.Observation{
					Payload: &pb.Observation_Metric{
						Metric: &pb.MetricSample{Name: "heartbeat", Value: 1},
					},
				},
			},
			zero: func() proto.Message { return &pb.IngestEnvelope{} },
		},
		{
			name: "ingest_summary",
			msg:  &pb.IngestSummary{Accepted: 42},
			zero: func() proto.Message { return &pb.IngestSummary{} },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := proto.Marshal(tc.msg)
			if err != nil {
				t.Fatalf("proto.Marshal: %v", err)
			}
			got := tc.zero()
			if err := proto.Unmarshal(raw, got); err != nil {
				t.Fatalf("proto.Unmarshal: %v", err)
			}
			if !proto.Equal(tc.msg, got) {
				t.Fatalf("round-trip mismatch:\ngot:  %v\nwant: %v", got, tc.msg)
			}
		})
	}
}

func TestNilMessageGetterSafety(t *testing.T) {
	var desc *pb.Descriptor
	if desc.GetName() != "" || desc.GetType() != pb.ComponentType_COMPONENT_TYPE_UNSPECIFIED || desc.GetConfigFields() != nil {
		t.Fatal("nil Descriptor getters did not return zero values")
	}

	var obs *pb.Observation
	if obs.GetPayload() != nil || obs.GetEdge() != nil || obs.GetCost() != nil || obs.GetFinding() != nil || obs.GetMetric() != nil {
		t.Fatal("nil Observation getters did not return zero values")
	}

	var ev *pb.Event
	if ev.GetId() != "" || ev.GetSourceRegistration() != nil || ev.GetInventoryMember() != nil || ev.GetSessionProjection() {
		t.Fatal("nil Event getters did not return zero values")
	}

	var notif *pb.Notification
	if notif.GetTitle() != "" || notif.GetFields() != nil || notif.GetActions() != nil {
		t.Fatal("nil Notification getters did not return zero values")
	}

	var nr *pb.NotifyResponse
	if nr.GetOutcome() != 0 || nr.GetErrorMessage() != "" {
		t.Fatal("nil NotifyResponse getters did not return zero values")
	}

	var env *pb.IngestEnvelope
	if env.GetTenant() != "" || env.GetObservation() != nil {
		t.Fatal("nil IngestEnvelope getters did not return zero values")
	}

	var sum *pb.IngestSummary
	if sum.GetAccepted() != 0 {
		t.Fatal("nil IngestSummary getter did not return zero")
	}
}

func TestGRPCServiceDescriptorsAndUnimplementedServers(t *testing.T) {
	serviceDescs := []struct {
		name        string
		serviceName string
		methods     int
		streams     int
	}{
		{"source", pb.SourceService_ServiceDesc.ServiceName, len(pb.SourceService_ServiceDesc.Methods), len(pb.SourceService_ServiceDesc.Streams)},
		{"output", pb.OutputService_ServiceDesc.ServiceName, len(pb.OutputService_ServiceDesc.Methods), len(pb.OutputService_ServiceDesc.Streams)},
		{"content_source", pb.ContentSourceService_ServiceDesc.ServiceName, len(pb.ContentSourceService_ServiceDesc.Methods), len(pb.ContentSourceService_ServiceDesc.Streams)},
		{"ingest", pb.IngestService_ServiceDesc.ServiceName, len(pb.IngestService_ServiceDesc.Methods), len(pb.IngestService_ServiceDesc.Streams)},
	}
	wantNames := map[string]string{
		"source":         "olivares.sdk.v1.SourceService",
		"output":         "olivares.sdk.v1.OutputService",
		"content_source": "olivares.sdk.v1.ContentSourceService",
		"ingest":         "olivares.sdk.v1.IngestService",
	}
	for _, sd := range serviceDescs {
		if sd.serviceName != wantNames[sd.name] {
			t.Errorf("%s ServiceName = %q, want %q", sd.name, sd.serviceName, wantNames[sd.name])
		}
		if sd.methods+sd.streams == 0 {
			t.Errorf("%s service descriptor has no methods or streams", sd.name)
		}
	}

	ctx := context.Background()
	unimplErrs := []struct {
		name string
		err  error
	}{
		{"SourceService.Describe", func() error { _, err := (pb.UnimplementedSourceServiceServer{}).Describe(ctx, &pb.Empty{}); return err }()},
		{"SourceService.Open", func() error {
			_, err := (pb.UnimplementedSourceServiceServer{}).Open(ctx, &pb.OpenRequest{})
			return err
		}()},
		{"SourceService.Close", func() error { _, err := (pb.UnimplementedSourceServiceServer{}).Close(ctx, &pb.Empty{}); return err }()},
		{"OutputService.Describe", func() error { _, err := (pb.UnimplementedOutputServiceServer{}).Describe(ctx, &pb.Empty{}); return err }()},
		{"OutputService.Notify", func() error {
			_, err := (pb.UnimplementedOutputServiceServer{}).Notify(ctx, &pb.NotifyRequest{})
			return err
		}()},
		{"ContentSourceService.Fetch", func() error {
			_, err := (pb.UnimplementedContentSourceServiceServer{}).Fetch(ctx, &pb.ContentFetchRequest{})
			return err
		}()},
		{"ContentSourceService.FetchACL", func() error {
			_, err := (pb.UnimplementedContentSourceServiceServer{}).FetchACL(ctx, &pb.ContentFetchRequest{})
			return err
		}()},
		{"IngestService.Push", (pb.UnimplementedIngestServiceServer{}).Push(nil)},
	}
	for _, tc := range unimplErrs {
		if got := status.Code(tc.err); got != codes.Unimplemented {
			t.Errorf("%s returned gRPC code %v, want %v", tc.name, got, codes.Unimplemented)
		}
	}
}
