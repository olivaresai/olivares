// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package apiv1

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type p30FakeClientConn struct {
	methods []string
	err     error
}

func (f *p30FakeClientConn) Invoke(_ context.Context, method string, _ any, _ any, _ ...grpc.CallOption) error {
	f.methods = append(f.methods, method)
	return f.err
}

func (f *p30FakeClientConn) NewStream(_ context.Context, _ *grpc.StreamDesc, _ string, _ ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, errors.New("streaming not implemented")
}

func TestProtoMessageGettersAndNilSafetyP30(t *testing.T) {
	var nilInfo *ServerInfo
	if nilInfo.GetVersion() != "" || nilInfo.GetEngine() != "" || nilInfo.GetSetupRequired() ||
		nilInfo.GetLicenseStatus() != "" || nilInfo.GetLicenseLicensee() != "" ||
		nilInfo.GetLicensePlan() != "" || nilInfo.GetLicenseSupportTier() != "" {
		t.Fatal("nil ServerInfo getters returned non-zero values")
	}

	var nilAgent *Agent
	if nilAgent.GetId() != "" || nilAgent.GetTenantId() != "" || nilAgent.GetName() != "" ||
		nilAgent.GetKind() != "" || nilAgent.GetExternalId() != "" || nilAgent.GetStatus() != "" ||
		nilAgent.GetVersion() != 0 || nilAgent.GetCreatedAt() != "" || nilAgent.GetUpdatedAt() != "" {
		t.Fatal("nil Agent getters returned non-zero values")
	}

	var nilListReq *ListAgentsRequest
	if nilListReq.GetTenant() != "" || nilListReq.GetLimit() != 0 || nilListReq.GetCursor() != "" {
		t.Fatal("nil ListAgentsRequest getters returned non-zero values")
	}

	var nilListResp *ListAgentsResponse
	if nilListResp.GetAgents() != nil || nilListResp.GetCursor() != "" || nilListResp.GetHasMore() {
		t.Fatal("nil ListAgentsResponse getters returned non-zero values")
	}

	var nilGetReq *GetAgentRequest
	if nilGetReq.GetTenant() != "" || nilGetReq.GetId() != "" {
		t.Fatal("nil GetAgentRequest getters returned non-zero values")
	}

	var nilCreateReq *CreateAgentRequest
	if nilCreateReq.GetTenant() != "" || nilCreateReq.GetName() != "" || nilCreateReq.GetKind() != "" ||
		nilCreateReq.GetExternalId() != "" || nilCreateReq.GetStatus() != "" {
		t.Fatal("nil CreateAgentRequest getters returned non-zero values")
	}

	var nilVerifyReq *VerifyAuditRequest
	if nilVerifyReq.GetTenant() != "" || nilVerifyReq.GetFrom() != 0 {
		t.Fatal("nil VerifyAuditRequest getters returned non-zero values")
	}

	var nilVerifyResp *VerifyAuditResponse
	if nilVerifyResp.GetOk() || nilVerifyResp.GetChainOk() || nilVerifyResp.GetChecked() != 0 ||
		nilVerifyResp.GetCheckpointsOk() || nilVerifyResp.GetCheckpointCount() != 0 ||
		nilVerifyResp.GetLatestAttestedSeq() != 0 || nilVerifyResp.GetCheckpointStatus() != "" {
		t.Fatal("nil VerifyAuditResponse getters returned non-zero values")
	}

	var nilFolder *Folder
	if nilFolder.GetWorkspaceRef() != "" || nilFolder.GetResourceId() != "" || nilFolder.GetName() != "" ||
		nilFolder.GetRootPath() != "" || nilFolder.GetMountMode() != "" || nilFolder.GetState() != "" ||
		nilFolder.GetCreatedAt() != "" || nilFolder.GetUpdatedAt() != "" {
		t.Fatal("nil Folder getters returned non-zero values")
	}

	var nilListFoldersReq *ListFoldersRequest
	if nilListFoldersReq.GetTenant() != "" || nilListFoldersReq.GetLimit() != 0 || nilListFoldersReq.GetCursor() != "" {
		t.Fatal("nil ListFoldersRequest getters returned non-zero values")
	}

	var nilListFoldersResp *ListFoldersResponse
	if nilListFoldersResp.GetFolders() != nil || nilListFoldersResp.GetCursor() != "" || nilListFoldersResp.GetHasMore() {
		t.Fatal("nil ListFoldersResponse getters returned non-zero values")
	}

	var nilRegReq *RegisterFolderRequest
	if nilRegReq.GetTenant() != "" || nilRegReq.GetRootPath() != "" || nilRegReq.GetName() != "" || nilRegReq.GetMountMode() != "" {
		t.Fatal("nil RegisterFolderRequest getters returned non-zero values")
	}

	var nilRenameReq *RenameFolderRequest
	if nilRenameReq.GetTenant() != "" || nilRenameReq.GetWorkspaceRef() != "" || nilRenameReq.GetName() != "" {
		t.Fatal("nil RenameFolderRequest getters returned non-zero values")
	}

	var nilRemoveReq *RemoveFolderRequest
	if nilRemoveReq.GetTenant() != "" || nilRemoveReq.GetWorkspaceRef() != "" {
		t.Fatal("nil RemoveFolderRequest getters returned non-zero values")
	}

	var nilRemoveResp *RemoveFolderResponse
	if nilRemoveResp.GetRemoved() {
		t.Fatal("nil RemoveFolderResponse.GetRemoved returned true")
	}
}

func TestProtoRoundTripMarshalUnmarshalP30(t *testing.T) {
	info := &ServerInfo{
		Version:            "1.0.3",
		Engine:             "olivares",
		SetupRequired:      true,
		LicenseStatus:      "active",
		LicenseLicensee:    "Example Corp",
		LicensePlan:        "business",
		LicenseSupportTier: "standard",
	}
	raw, err := proto.Marshal(info)
	if err != nil {
		t.Fatalf("marshal ServerInfo: %v", err)
	}
	var gotInfo ServerInfo
	if err := proto.Unmarshal(raw, &gotInfo); err != nil {
		t.Fatalf("unmarshal ServerInfo: %v", err)
	}
	if !proto.Equal(info, &gotInfo) {
		t.Fatalf("round-trip ServerInfo mismatch: got %v, want %v", &gotInfo, info)
	}
	if gotInfo.GetVersion() != "1.0.3" || !gotInfo.GetSetupRequired() || gotInfo.GetLicensePlan() != "business" {
		t.Fatalf("unexpected ServerInfo getters: %+v", &gotInfo)
	}
	gotInfo.Reset()
	if gotInfo.GetVersion() != "" || gotInfo.GetSetupRequired() {
		t.Fatalf("Reset did not clear ServerInfo: %+v", &gotInfo)
	}

	agentsResp := &ListAgentsResponse{
		Agents: []*Agent{
			{
				Id:         "ag_1",
				TenantId:   "ten_1",
				Name:       "Reviewer",
				Kind:       "claude_code",
				ExternalId: "ext_1",
				Status:     "active",
				Version:    3,
				CreatedAt:  "2026-10-01T00:00:00Z",
				UpdatedAt:  "2026-10-02T00:00:00Z",
			},
		},
		Cursor:  "cur_next",
		HasMore: true,
	}
	rawAgents, err := proto.Marshal(agentsResp)
	if err != nil {
		t.Fatalf("marshal ListAgentsResponse: %v", err)
	}
	var gotAgents ListAgentsResponse
	if err := proto.Unmarshal(rawAgents, &gotAgents); err != nil {
		t.Fatalf("unmarshal ListAgentsResponse: %v", err)
	}
	if !proto.Equal(agentsResp, &gotAgents) || len(gotAgents.GetAgents()) != 1 || gotAgents.GetAgents()[0].GetVersion() != 3 {
		t.Fatalf("round-trip ListAgentsResponse mismatch: %+v", &gotAgents)
	}

	auditResp := &VerifyAuditResponse{
		Ok:                true,
		ChainOk:           true,
		Checked:           42,
		CheckpointsOk:     false,
		CheckpointCount:   0,
		LatestAttestedSeq: 12,
		CheckpointStatus:  "pending",
	}
	rawAudit, err := proto.Marshal(auditResp)
	if err != nil {
		t.Fatalf("marshal VerifyAuditResponse: %v", err)
	}
	var gotAudit VerifyAuditResponse
	if err := proto.Unmarshal(rawAudit, &gotAudit); err != nil {
		t.Fatalf("unmarshal VerifyAuditResponse: %v", err)
	}
	if !proto.Equal(auditResp, &gotAudit) || gotAudit.GetCheckpointStatus() != "pending" || gotAudit.GetChecked() != 42 {
		t.Fatalf("round-trip VerifyAuditResponse mismatch: %+v", &gotAudit)
	}

	foldersResp := &ListFoldersResponse{
		Folders: []*Folder{
			{
				WorkspaceRef: "ws_1",
				ResourceId:   "res_1",
				Name:         "Workspace",
				RootPath:     "/srv/work",
				MountMode:    "rw",
				State:        "active",
				CreatedAt:    "2026-10-01T00:00:00Z",
				UpdatedAt:    "2026-10-01T00:00:00Z",
			},
		},
		Cursor:  "f_cur",
		HasMore: false,
	}
	rawFolders, err := proto.Marshal(foldersResp)
	if err != nil {
		t.Fatalf("marshal ListFoldersResponse: %v", err)
	}
	var gotFolders ListFoldersResponse
	if err := proto.Unmarshal(rawFolders, &gotFolders); err != nil {
		t.Fatalf("unmarshal ListFoldersResponse: %v", err)
	}
	if !proto.Equal(foldersResp, &gotFolders) || gotFolders.GetFolders()[0].GetMountMode() != "rw" {
		t.Fatalf("round-trip ListFoldersResponse mismatch: %+v", &gotFolders)
	}

	rmResp := &RemoveFolderResponse{Removed: true}
	if !rmResp.GetRemoved() || rmResp.String() == "" || !rmResp.ProtoReflect().IsValid() {
		t.Fatalf("unexpected RemoveFolderResponse state: %+v", rmResp)
	}
	empty := &Empty{}
	empty.ProtoMessage()
	if !empty.ProtoReflect().IsValid() {
		t.Fatal("Empty.ProtoReflect should be valid")
	}
}

func TestProtoFileDescriptorAndServiceDescP30(t *testing.T) {
	if File_apiv1_api_proto == nil {
		t.Fatal("File_apiv1_api_proto is nil")
	}
	if got := string(File_apiv1_api_proto.Package()); got != "olivares.api.v1" {
		t.Fatalf("proto package = %q, want %q", got, "olivares.api.v1")
	}
	if n := File_apiv1_api_proto.Messages().Len(); n != 16 {
		t.Fatalf("proto message count = %d, want 16", n)
	}
	if ControlPlane_ServiceDesc.ServiceName != "olivares.api.v1.ControlPlane" {
		t.Fatalf("ServiceName = %q, want olivares.api.v1.ControlPlane", ControlPlane_ServiceDesc.ServiceName)
	}
	wantMethods := map[string]bool{
		"GetServerInfo":  false,
		"ListAgents":     false,
		"GetAgent":       false,
		"CreateAgent":    false,
		"VerifyAudit":    false,
		"ListFolders":    false,
		"RegisterFolder": false,
		"RenameFolder":   false,
		"RemoveFolder":   false,
	}
	for _, m := range ControlPlane_ServiceDesc.Methods {
		if _, ok := wantMethods[m.MethodName]; !ok {
			t.Errorf("unexpected method in ServiceDesc: %q", m.MethodName)
		}
		if m.Handler == nil {
			t.Errorf("method %q has nil handler", m.MethodName)
		}
		wantMethods[m.MethodName] = true
	}
	for name, seen := range wantMethods {
		if !seen {
			t.Errorf("missing method %q from ControlPlane_ServiceDesc", name)
		}
	}
}

func TestUnimplementedControlPlaneServerMethodsP30(t *testing.T) {
	var srv UnimplementedControlPlaneServer
	ctx := context.Background()

	calls := []struct {
		name string
		err  error
	}{
		{"GetServerInfo", func() error { _, err := srv.GetServerInfo(ctx, &Empty{}); return err }()},
		{"ListAgents", func() error { _, err := srv.ListAgents(ctx, &ListAgentsRequest{}); return err }()},
		{"GetAgent", func() error { _, err := srv.GetAgent(ctx, &GetAgentRequest{}); return err }()},
		{"CreateAgent", func() error { _, err := srv.CreateAgent(ctx, &CreateAgentRequest{}); return err }()},
		{"VerifyAudit", func() error { _, err := srv.VerifyAudit(ctx, &VerifyAuditRequest{}); return err }()},
		{"ListFolders", func() error { _, err := srv.ListFolders(ctx, &ListFoldersRequest{}); return err }()},
		{"RegisterFolder", func() error { _, err := srv.RegisterFolder(ctx, &RegisterFolderRequest{}); return err }()},
		{"RenameFolder", func() error { _, err := srv.RenameFolder(ctx, &RenameFolderRequest{}); return err }()},
		{"RemoveFolder", func() error { _, err := srv.RemoveFolder(ctx, &RemoveFolderRequest{}); return err }()},
	}
	for _, tc := range calls {
		if got := status.Code(tc.err); got != codes.Unimplemented {
			t.Errorf("%s: status code = %v, want Unimplemented", tc.name, got)
		}
	}
}

func TestControlPlaneClientInvokeAndErrorPropagationP30(t *testing.T) {
	ctx := context.Background()
	conn := &p30FakeClientConn{}
	client := NewControlPlaneClient(conn)

	if _, err := client.GetServerInfo(ctx, &Empty{}); err != nil {
		t.Fatalf("GetServerInfo: %v", err)
	}
	if _, err := client.ListAgents(ctx, &ListAgentsRequest{Tenant: "t1"}); err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if _, err := client.GetAgent(ctx, &GetAgentRequest{Tenant: "t1", Id: "a1"}); err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	if _, err := client.CreateAgent(ctx, &CreateAgentRequest{Tenant: "t1", Name: "n"}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if _, err := client.VerifyAudit(ctx, &VerifyAuditRequest{Tenant: "t1"}); err != nil {
		t.Fatalf("VerifyAudit: %v", err)
	}
	if _, err := client.ListFolders(ctx, &ListFoldersRequest{Tenant: "t1"}); err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	if _, err := client.RegisterFolder(ctx, &RegisterFolderRequest{Tenant: "t1", RootPath: "/tmp"}); err != nil {
		t.Fatalf("RegisterFolder: %v", err)
	}
	if _, err := client.RenameFolder(ctx, &RenameFolderRequest{Tenant: "t1", WorkspaceRef: "w1", Name: "n"}); err != nil {
		t.Fatalf("RenameFolder: %v", err)
	}
	if _, err := client.RemoveFolder(ctx, &RemoveFolderRequest{Tenant: "t1", WorkspaceRef: "w1"}); err != nil {
		t.Fatalf("RemoveFolder: %v", err)
	}

	want := []string{
		ControlPlane_GetServerInfo_FullMethodName,
		ControlPlane_ListAgents_FullMethodName,
		ControlPlane_GetAgent_FullMethodName,
		ControlPlane_CreateAgent_FullMethodName,
		ControlPlane_VerifyAudit_FullMethodName,
		ControlPlane_ListFolders_FullMethodName,
		ControlPlane_RegisterFolder_FullMethodName,
		ControlPlane_RenameFolder_FullMethodName,
		ControlPlane_RemoveFolder_FullMethodName,
	}
	if len(conn.methods) != len(want) {
		t.Fatalf("invoked %d methods, want %d", len(conn.methods), len(want))
	}
	for i, w := range want {
		if conn.methods[i] != w {
			t.Errorf("method[%d] = %q, want %q", i, conn.methods[i], w)
		}
	}

	wantErr := errors.New("transport unavailable")
	errClient := NewControlPlaneClient(&p30FakeClientConn{err: wantErr})
	if _, err := errClient.GetServerInfo(ctx, &Empty{}); !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}
	if _, err := errClient.RemoveFolder(ctx, &RemoveFolderRequest{}); !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}
}
