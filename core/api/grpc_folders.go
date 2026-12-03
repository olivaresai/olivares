// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
)

// grpc_folders.go serves the registered folders (journey 4) on gRPC.
//
// A folder is the sessions module's (modules/sessions/workspace_api.go), and core never
// imports a module. Each RPC therefore sends its REST twin through this server's own
// handler chain, in process, with the caller's own credential: authentication, the
// tenant, the rate limit, admission, the refusals (a path that holds the server's data
// or another person's folder, a link that leads there) and the record are the REST
// call's, so the two surfaces cannot differ.

// foldersPath is the REST collection the folder RPCs are served by.
const foldersPath = "/v1/m/sessions/workspaces"

// maxRESTReply bounds what one in-process REST reply may hold.
const maxRESTReply = 8 << 20

type folderJSON struct {
	WorkspaceRef string `json:"workspace_ref"`
	ResourceID   string `json:"resource_id"`
	Name         string `json:"name"`
	RootPath     string `json:"root_path"`
	MountMode    string `json:"mount_mode"`
	State        string `json:"state"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

func (f folderJSON) pb() *apiv1.Folder {
	return &apiv1.Folder{
		WorkspaceRef: f.WorkspaceRef, ResourceId: f.ResourceID, Name: f.Name, RootPath: f.RootPath,
		MountMode: f.MountMode, State: f.State, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt,
	}
}

func (g *grpcService) ListFolders(ctx context.Context, req *apiv1.ListFoldersRequest) (*apiv1.ListFoldersResponse, error) {
	q := url.Values{"pagination": {"cursor"}}
	if req.GetLimit() > 0 {
		q.Set("limit", strconv.Itoa(int(req.GetLimit())))
	}
	if req.GetCursor() != "" {
		q.Set("cursor", req.GetCursor())
	}
	var page struct {
		Items   JSONArray[folderJSON] `json:"items"`
		Cursor  string                `json:"cursor"`
		HasMore bool                  `json:"has_more"`
	}
	if err := g.s.grpcREST(ctx, http.MethodGet, foldersPath+"?"+q.Encode(), req.GetTenant(), nil, http.StatusOK, &page); err != nil {
		return nil, err
	}
	out := &apiv1.ListFoldersResponse{Cursor: page.Cursor, HasMore: page.HasMore}
	for _, f := range page.Items {
		out.Folders = append(out.Folders, f.pb())
	}
	return out, nil
}

func (g *grpcService) RegisterFolder(ctx context.Context, req *apiv1.RegisterFolderRequest) (*apiv1.Folder, error) {
	body := map[string]any{"root_path": req.GetRootPath(), "name": req.GetName()}
	if req.GetMountMode() != "" {
		body["mount_mode"] = req.GetMountMode()
	}
	var f folderJSON
	if err := g.s.grpcREST(ctx, http.MethodPost, foldersPath, req.GetTenant(), body, http.StatusCreated, &f); err != nil {
		return nil, err
	}
	return f.pb(), nil
}

func (g *grpcService) RenameFolder(ctx context.Context, req *apiv1.RenameFolderRequest) (*apiv1.Folder, error) {
	var f folderJSON
	if err := g.s.grpcREST(ctx, http.MethodPatch, foldersPath+"/"+url.PathEscape(req.GetWorkspaceRef()), req.GetTenant(), map[string]any{"name": req.GetName()}, http.StatusOK, &f); err != nil {
		return nil, err
	}
	return f.pb(), nil
}

func (g *grpcService) RemoveFolder(ctx context.Context, req *apiv1.RemoveFolderRequest) (*apiv1.RemoveFolderResponse, error) {
	var out struct {
		Deleted bool `json:"deleted"`
	}
	if err := g.s.grpcREST(ctx, http.MethodDelete, foldersPath+"/"+url.PathEscape(req.GetWorkspaceRef()), req.GetTenant(), nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	return &apiv1.RemoveFolderResponse{Removed: out.Deleted}, nil
}

// grpcREST serves one gRPC call as its REST twin method target through this server's
// handler, as the caller: the bearer of the call's metadata, its tenant field as
// X-Olivares-Tenant, its peer as the remote address. A reply with status want is decoded
// into out; any other is the gRPC status of the same refusal, keeping the REST code and
// message.
func (s *Server) grpcREST(ctx context.Context, method, target, tenant string, body any, want int, out any) error {
	reader := io.Reader(http.NoBody)
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return grpcErrorFor(ctx, err)
		}
		reader = bytes.NewReader(raw)
	}
	// A fresh route context and no principal, as for every in-process loopback
	// (ServeSession): the handler chain authenticates the credential itself.
	inner := context.WithValue(DetachRequestContext(ctx), chi.RouteCtxKey, nil)
	r, err := http.NewRequestWithContext(inner, method, target, reader)
	if err != nil {
		return grpcErrorFor(ctx, err)
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if v := md.Get("authorization"); len(v) > 0 {
			r.Header.Set("Authorization", v[0])
		}
	}
	if tenant != "" {
		r.Header.Set("X-Olivares-Tenant", tenant)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		r.RemoteAddr = p.Addr.String()
	}
	reply := &restReply{header: http.Header{}}
	s.handler.ServeHTTP(reply, r)
	if reply.status() != want {
		return reply.grpcStatus()
	}
	if err := json.Unmarshal(reply.body.Bytes(), out); err != nil {
		return grpcErrorFor(ctx, err)
	}
	return nil
}

// restReply is the response of one in-process REST call: its status, headers and at
// most maxRESTReply bytes of body.
type restReply struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (r *restReply) Header() http.Header { return r.header }

func (r *restReply) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}

func (r *restReply) Write(p []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if room := maxRESTReply - r.body.Len(); len(p) > room {
		r.body.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return r.body.Write(p)
}

func (r *restReply) status() int {
	if r.code == 0 {
		return http.StatusOK
	}
	return r.code
}

// grpcStatus is the gRPC status of a refused REST reply: the code the shared table gives
// its HTTP status, and the REST envelope's code and message.
func (r *restReply) grpcStatus() error {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.body.Bytes(), &envelope)
	code, message := envelope.Error.Code, envelope.Error.Message
	if code == "" {
		code = strings.ToLower(strings.ReplaceAll(http.StatusText(r.status()), " ", "_"))
	}
	if message == "" {
		message = http.StatusText(r.status())
	}
	return status.Error(grpcCode(r.status(), code), code+": "+message)
}
