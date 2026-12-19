// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/olivaresai/olivares/sdk"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

type csCovBaseSource struct {
	desc     sdk.Descriptor
	openErr  error
	listFn   func(ctx context.Context, cursor string) ([]sdk.DocRef, string, error)
	fetchDoc sdk.Document
	fetchErr error
	closeErr error
}

func (s *csCovBaseSource) Descriptor() sdk.Descriptor { return s.desc }

func (s *csCovBaseSource) Open(_ context.Context, _ sdk.Config) error { return s.openErr }

func (s *csCovBaseSource) List(ctx context.Context, cursor string) ([]sdk.DocRef, string, error) {
	if s.listFn != nil {
		return s.listFn(ctx, cursor)
	}
	return nil, "", nil
}

func (s *csCovBaseSource) Fetch(_ context.Context, _ string) (sdk.Document, error) {
	if s.fetchErr != nil {
		return sdk.Document{}, s.fetchErr
	}
	return s.fetchDoc, nil
}

func (s *csCovBaseSource) Close(_ context.Context) error { return s.closeErr }

type csCovDeltaSource struct {
	csCovBaseSource
	deltaPage sdk.DeltaPage
	deltaErr  error
	aclRes    sdk.ACLResult
	aclErr    error
}

func (s *csCovDeltaSource) DeltaList(_ context.Context, _ string) (sdk.DeltaPage, error) {
	if s.deltaErr != nil {
		return sdk.DeltaPage{}, s.deltaErr
	}
	return s.deltaPage, nil
}

func (s *csCovDeltaSource) FetchACL(_ context.Context, _ string) (sdk.ACLResult, error) {
	if s.aclErr != nil {
		return sdk.ACLResult{}, s.aclErr
	}
	return s.aclRes, nil
}

type csCovListServerStream struct {
	grpc.ServerStream
	ctx     context.Context
	sent    []*pb.ContentDocRef
	sendErr error
	failAt  int
}

func (s *csCovListServerStream) Context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

func (s *csCovListServerStream) Send(m *pb.ContentDocRef) error {
	if s.sendErr != nil && (s.failAt == 0 || len(s.sent)+1 >= s.failAt) {
		return s.sendErr
	}
	s.sent = append(s.sent, m)
	return nil
}

type csCovDeltaServerStream struct {
	grpc.ServerStream
	ctx     context.Context
	sent    []*pb.ContentChange
	sendErr error
}

func (s *csCovDeltaServerStream) Context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

func (s *csCovDeltaServerStream) Send(m *pb.ContentChange) error {
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sent = append(s.sent, m)
	return nil
}

type csCovListClientStream struct {
	grpc.ClientStream
	msgs    []*pb.ContentDocRef
	idx     int
	recvErr error
}

func (s *csCovListClientStream) Recv() (*pb.ContentDocRef, error) {
	if s.idx < len(s.msgs) {
		m := s.msgs[s.idx]
		s.idx++
		return m, nil
	}
	if s.recvErr != nil {
		return nil, s.recvErr
	}
	return nil, io.EOF
}

type csCovDeltaClientStream struct {
	grpc.ClientStream
	msgs    []*pb.ContentChange
	idx     int
	recvErr error
}

func (s *csCovDeltaClientStream) Recv() (*pb.ContentChange, error) {
	if s.idx < len(s.msgs) {
		m := s.msgs[s.idx]
		s.idx++
		return m, nil
	}
	if s.recvErr != nil {
		return nil, s.recvErr
	}
	return nil, io.EOF
}

type csCovServiceClient struct {
	openErr     error
	listStream  grpc.ServerStreamingClient[pb.ContentDocRef]
	listErr     error
	fetchResp   *pb.ContentDocument
	fetchErr    error
	aclResp     *pb.ContentACLResult
	aclErr      error
	deltaStream grpc.ServerStreamingClient[pb.ContentChange]
	deltaErr    error
	closeErr    error
}

func (c *csCovServiceClient) Describe(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.DescribeResponse, error) {
	return &pb.DescribeResponse{}, nil
}

func (c *csCovServiceClient) Open(_ context.Context, _ *pb.OpenRequest, _ ...grpc.CallOption) (*pb.Empty, error) {
	if c.openErr != nil {
		return nil, c.openErr
	}
	return &pb.Empty{}, nil
}

func (c *csCovServiceClient) List(_ context.Context, _ *pb.ContentListRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.ContentDocRef], error) {
	if c.listErr != nil {
		return nil, c.listErr
	}
	return c.listStream, nil
}

func (c *csCovServiceClient) Fetch(_ context.Context, _ *pb.ContentFetchRequest, _ ...grpc.CallOption) (*pb.ContentDocument, error) {
	if c.fetchErr != nil {
		return nil, c.fetchErr
	}
	return c.fetchResp, nil
}

func (c *csCovServiceClient) FetchACL(_ context.Context, _ *pb.ContentFetchRequest, _ ...grpc.CallOption) (*pb.ContentACLResult, error) {
	if c.aclErr != nil {
		return nil, c.aclErr
	}
	return c.aclResp, nil
}

func (c *csCovServiceClient) DeltaList(_ context.Context, _ *pb.ContentDeltaRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.ContentChange], error) {
	if c.deltaErr != nil {
		return nil, c.deltaErr
	}
	return c.deltaStream, nil
}

func (c *csCovServiceClient) Close(_ context.Context, _ *pb.Empty, _ ...grpc.CallOption) (*pb.Empty, error) {
	if c.closeErr != nil {
		return nil, c.closeErr
	}
	return &pb.Empty{}, nil
}

func TestContentRefWireSizeAndHasCapabilityTableCoverage(t *testing.T) {
	wireCases := []struct {
		name string
		ref  *pb.ContentDocRef
		want int64
	}{
		{name: "nil ref", ref: nil, want: 0},
		{name: "empty ref", ref: &pb.ContentDocRef{}, want: 0},
		{
			name: "populated ref",
			ref: &pb.ContentDocRef{
				DocId:       "doc-1",
				Title:       "Guide",
				ContentType: "text/plain",
			},
			want: int64(len("doc-1") + len("Guide") + len("text/plain")),
		},
	}

	for _, tc := range wireCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentRefWireSize(tc.ref); got != tc.want {
				t.Fatalf("contentRefWireSize() = %d, want %d", got, tc.want)
			}
		})
	}

	capCases := []struct {
		name string
		caps []string
		want string
		ok   bool
	}{
		{name: "nil slice", caps: nil, want: sdk.CapabilityContentDelta, ok: false},
		{name: "empty slice", caps: []string{}, want: sdk.CapabilityContentDelta, ok: false},
		{name: "exact single match", caps: []string{sdk.CapabilityContentDelta}, want: sdk.CapabilityContentDelta, ok: true},
		{name: "match in second position", caps: []string{"other", sdk.CapabilityContentDelta}, want: sdk.CapabilityContentDelta, ok: true},
		{name: "case mismatch", caps: []string{"CONTENT.DELTA"}, want: sdk.CapabilityContentDelta, ok: false},
	}

	for _, tc := range capCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasCapability(tc.caps, tc.want); got != tc.ok {
				t.Fatalf("hasCapability(%v, %q) = %v, want %v", tc.caps, tc.want, got, tc.ok)
			}
		})
	}
}

func TestContentSourceServerLifecycleAndLimitsCoverage(t *testing.T) {
	sentinel := errors.New("boom")
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	t.Run("describe capabilities for base vs delta source", func(t *testing.T) {
		baseSrv := &contentSourceServer{impl: &csCovBaseSource{desc: sdk.Descriptor{Name: "acme.base"}}}
		resp, err := baseSrv.Describe(context.Background(), &pb.Empty{})
		if err != nil {
			t.Fatalf("base Describe err: %v", err)
		}
		if len(resp.GetCapabilities()) != 0 {
			t.Fatalf("base capabilities = %v, want empty", resp.GetCapabilities())
		}

		deltaSrv := &contentSourceServer{impl: &csCovDeltaSource{csCovBaseSource: csCovBaseSource{desc: sdk.Descriptor{Name: "acme.delta"}}}}
		resp, err = deltaSrv.Describe(context.Background(), &pb.Empty{})
		if err != nil {
			t.Fatalf("delta Describe err: %v", err)
		}
		if !hasCapability(resp.GetCapabilities(), sdk.CapabilityContentDelta) {
			t.Fatalf("delta capabilities = %v, want %q", resp.GetCapabilities(), sdk.CapabilityContentDelta)
		}
	})

	t.Run("non-delta source refuses FetchACL and DeltaList", func(t *testing.T) {
		baseSrv := &contentSourceServer{impl: &csCovBaseSource{}}
		if _, err := baseSrv.FetchACL(context.Background(), &pb.ContentFetchRequest{DocId: "d1"}); err == nil || !strings.Contains(err.Error(), sdk.CapabilityContentDelta) {
			t.Fatalf("FetchACL err = %v, want capability refusal", err)
		}
		stream := &csCovDeltaServerStream{}
		if err := baseSrv.DeltaList(&pb.ContentDeltaRequest{}, stream); err == nil || !strings.Contains(err.Error(), sdk.CapabilityContentDelta) {
			t.Fatalf("DeltaList err = %v, want capability refusal", err)
		}
	})

	t.Run("open fetch close error propagation", func(t *testing.T) {
		srv := &contentSourceServer{impl: &csCovBaseSource{
			openErr:  sentinel,
			fetchErr: sentinel,
			closeErr: sentinel,
		}}
		if _, err := srv.Open(context.Background(), &pb.OpenRequest{}); !errors.Is(err, sentinel) {
			t.Fatalf("Open err = %v, want %v", err, sentinel)
		}
		if _, err := srv.Fetch(context.Background(), &pb.ContentFetchRequest{DocId: "d1"}); !errors.Is(err, sentinel) {
			t.Fatalf("Fetch err = %v, want %v", err, sentinel)
		}
		if _, err := srv.Close(context.Background(), &pb.Empty{}); !errors.Is(err, sentinel) {
			t.Fatalf("Close err = %v, want %v", err, sentinel)
		}
	})

	listCases := []struct {
		name           string
		req            *pb.ContentListRequest
		listFn         func(context.Context, string) ([]sdk.DocRef, string, error)
		sendErr        error
		wantErr        error
		wantFrames     int
		wantNextCursor string
	}{
		{
			name: "stops at maxItems boundary with resume terminator",
			req:  &pb.ContentListRequest{MaxItems: 2},
			listFn: func(_ context.Context, _ string) ([]sdk.DocRef, string, error) {
				return []sdk.DocRef{
					{DocID: "d1", Title: "One", ContentType: "text/plain", ModifiedAt: now},
					{DocID: "d2", Title: "Two", ContentType: "text/plain", ModifiedAt: now},
				}, "cur-2", nil
			},
			wantFrames:     3,
			wantNextCursor: "cur-2",
		},
		{
			name: "stops at maxBytes boundary with resume terminator",
			req:  &pb.ContentListRequest{MaxBytes: 10},
			listFn: func(_ context.Context, _ string) ([]sdk.DocRef, string, error) {
				return []sdk.DocRef{
					{DocID: "doc-123456", Title: "Big", ContentType: "text/plain"},
				}, "cur-bytes", nil
			},
			wantFrames:     2,
			wantNextCursor: "cur-bytes",
		},
		{
			name: "impl list error propagates",
			req:  &pb.ContentListRequest{},
			listFn: func(_ context.Context, _ string) ([]sdk.DocRef, string, error) {
				return nil, "", sentinel
			},
			wantErr: sentinel,
		},
		{
			name: "stream send error propagates",
			req:  &pb.ContentListRequest{},
			listFn: func(_ context.Context, _ string) ([]sdk.DocRef, string, error) {
				return []sdk.DocRef{{DocID: "d1"}}, "", nil
			},
			sendErr: sentinel,
			wantErr: sentinel,
		},
	}

	for _, tc := range listCases {
		t.Run("list/"+tc.name, func(t *testing.T) {
			srv := &contentSourceServer{impl: &csCovBaseSource{listFn: tc.listFn}}
			stream := &csCovListServerStream{sendErr: tc.sendErr}
			err := srv.List(tc.req, stream)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("List err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("List unexpected err: %v", err)
			}
			if len(stream.sent) != tc.wantFrames {
				t.Fatalf("sent frames = %d, want %d", len(stream.sent), tc.wantFrames)
			}
			last := stream.sent[len(stream.sent)-1]
			if last.GetDocId() != "" || last.GetNextCursor() != tc.wantNextCursor {
				t.Fatalf("terminator = (doc=%q, next=%q), want (\"\", %q)", last.GetDocId(), last.GetNextCursor(), tc.wantNextCursor)
			}
		})
	}

	deltaCases := []struct {
		name       string
		page       sdk.DeltaPage
		deltaErr   error
		sendErr    error
		wantFrames int
		wantErr    error
	}{
		{
			name:       "empty page without metadata sends nothing",
			page:       sdk.DeltaPage{},
			wantFrames: 0,
		},
		{
			name:       "empty page with expired flag sends metadata frame",
			page:       sdk.DeltaPage{Expired: true, ResumeToken: "res-1"},
			wantFrames: 1,
		},
		{
			name: "changes page streams each change",
			page: sdk.DeltaPage{
				Changes: []sdk.Change{
					{DocRef: sdk.DocRef{DocID: "d1"}, ChangeKind: sdk.ChangeContent},
					{DocRef: sdk.DocRef{DocID: "d2"}, ChangeKind: sdk.ChangeDeleted},
				},
				ResumeToken: "res-2",
			},
			wantFrames: 2,
		},
		{
			name:     "delta impl error propagates",
			deltaErr: sentinel,
			wantErr:  sentinel,
		},
		{
			name: "delta stream send error propagates",
			page: sdk.DeltaPage{
				Changes: []sdk.Change{{DocRef: sdk.DocRef{DocID: "d1"}, ChangeKind: sdk.ChangeACL}},
			},
			sendErr: sentinel,
			wantErr: sentinel,
		},
	}

	for _, tc := range deltaCases {
		t.Run("delta/"+tc.name, func(t *testing.T) {
			srv := &contentSourceServer{impl: &csCovDeltaSource{
				deltaPage: tc.page,
				deltaErr:  tc.deltaErr,
			}}
			stream := &csCovDeltaServerStream{sendErr: tc.sendErr}
			err := srv.DeltaList(&pb.ContentDeltaRequest{Cursor: "c0"}, stream)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("DeltaList err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("DeltaList unexpected err: %v", err)
			}
			if len(stream.sent) != tc.wantFrames {
				t.Fatalf("sent = %d, want %d", len(stream.sent), tc.wantFrames)
			}
		})
	}
}

func TestContentSourceClientListPageAndDeltaCoverage(t *testing.T) {
	sentinel := errors.New("rpc failed")

	listCases := []struct {
		name         string
		maxItems     int
		maxBytes     int
		listErr      error
		msgs         []*pb.ContentDocRef
		recvErr      error
		wantRefs     int
		wantNext     string
		wantComplete bool
		wantErr      error
	}{
		{
			name:         "clean EOF with no terminator reports complete",
			msgs:         []*pb.ContentDocRef{{DocId: "d1", Title: "A"}},
			wantRefs:     1,
			wantNext:     "",
			wantComplete: true,
		},
		{
			name: "terminator carries resume cursor and complete true",
			msgs: []*pb.ContentDocRef{
				{DocId: "d1", Title: "A"},
				{DocId: "", NextCursor: "next-tok"},
			},
			wantRefs:     1,
			wantNext:     "next-tok",
			wantComplete: true,
		},
		{
			name:         "hostile server exceeding hardBytes returns complete false",
			maxBytes:     5,
			msgs:         []*pb.ContentDocRef{{DocId: "doc-0123456789", Title: "Oversize"}},
			wantRefs:     1,
			wantNext:     "",
			wantComplete: false,
		},
		{
			name:    "stream open error propagates",
			listErr: sentinel,
			wantErr: sentinel,
		},
		{
			name:    "stream recv error propagates",
			recvErr: sentinel,
			wantErr: sentinel,
		},
	}

	for _, tc := range listCases {
		t.Run("listpage/"+tc.name, func(t *testing.T) {
			cli := &contentSourceClient{
				desc: sdk.Descriptor{Name: "acme.docs"},
				client: &csCovServiceClient{
					listErr:    tc.listErr,
					listStream: &csCovListClientStream{msgs: tc.msgs, recvErr: tc.recvErr},
				},
			}
			if cli.Descriptor().Name != "acme.docs" {
				t.Fatalf("Descriptor().Name = %q, want %q", cli.Descriptor().Name, "acme.docs")
			}

			refs, next, complete, err := cli.ListPage(context.Background(), "c0", tc.maxItems, tc.maxBytes)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ListPage err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ListPage unexpected err: %v", err)
			}
			if len(refs) != tc.wantRefs || next != tc.wantNext || complete != tc.wantComplete {
				t.Fatalf("ListPage = (refs=%d, next=%q, complete=%v), want (%d, %q, %v)",
					len(refs), next, complete, tc.wantRefs, tc.wantNext, tc.wantComplete)
			}
		})
	}

	t.Run("delta client DeltaList and FetchACL", func(t *testing.T) {
		deltaCli := &deltaContentSourceClient{
			contentSourceClient: &contentSourceClient{
				client: &csCovServiceClient{
					deltaStream: &csCovDeltaClientStream{
						msgs: []*pb.ContentChange{
							{
								Kind:        string(sdk.ChangeContent),
								Ref:         &pb.ContentDocRef{DocId: "d1", Title: "Doc 1"},
								NextToken:   "nt-1",
								ResumeToken: "rt-1",
							},
						},
					},
					aclResp: &pb.ContentACLResult{
						Acl:            []string{"group:eng"},
						Classification: "internal",
					},
				},
			},
		}

		page, err := deltaCli.DeltaList(context.Background(), "")
		if err != nil {
			t.Fatalf("DeltaList unexpected err: %v", err)
		}
		if len(page.Changes) != 1 || page.NextToken != "nt-1" || page.ResumeToken != "rt-1" {
			t.Fatalf("DeltaList = %+v, want 1 change with nt-1/rt-1", page)
		}

		acl, err := deltaCli.FetchACL(context.Background(), "d1")
		if err != nil {
			t.Fatalf("FetchACL unexpected err: %v", err)
		}
		if len(acl.ACL) != 1 || acl.ACL[0] != "group:eng" || acl.Classification != "internal" {
			t.Fatalf("FetchACL = %+v", acl)
		}

		errCli := &deltaContentSourceClient{
			contentSourceClient: &contentSourceClient{
				client: &csCovServiceClient{
					deltaErr: sentinel,
					aclErr:   sentinel,
					fetchErr: sentinel,
					openErr:  sentinel,
					closeErr: sentinel,
				},
			},
		}
		if _, err := errCli.DeltaList(context.Background(), ""); !errors.Is(err, sentinel) {
			t.Fatalf("DeltaList err = %v, want %v", err, sentinel)
		}
		if _, err := errCli.FetchACL(context.Background(), "d1"); !errors.Is(err, sentinel) {
			t.Fatalf("FetchACL err = %v, want %v", err, sentinel)
		}
		if _, err := errCli.Fetch(context.Background(), "d1"); !errors.Is(err, sentinel) {
			t.Fatalf("Fetch err = %v, want %v", err, sentinel)
		}
		if err := errCli.Open(context.Background(), sdk.Config{}); !errors.Is(err, sentinel) {
			t.Fatalf("Open err = %v, want %v", err, sentinel)
		}
		if err := errCli.Close(context.Background()); !errors.Is(err, sentinel) {
			t.Fatalf("Close err = %v, want %v", err, sentinel)
		}
	})
}
