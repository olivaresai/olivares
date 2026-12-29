// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	olv1 "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// grpcService implements the ControlPlane gRPC service over the same Server, so
// gRPC reuses the exact authenticate → resolve-tenant → authorize path as REST.
type grpcService struct {
	s *Server
	apiv1.UnimplementedControlPlaneServer
}

// NewGRPCServer builds a *grpc.Server serving the ControlPlane service (and the
// standard health service) with the authentication interceptors installed — unary
// for the ControlPlane RPCs, streaming for the collector IngestService. When an
// ObservationPublisher was configured (Options.Ingest), the collector→core
// IngestService is registered too (CB-1 option C). The caller wraps it in TLS
// credentials and Serve()s it.
func (s *Server) NewGRPCServer(opts ...grpc.ServerOption) *grpc.Server {
	// Metrics first (outermost), so auth rejections and recovered panics are
	// measured too (gRPC SLIs); then panic recovery; then abandoned-request
	// tracking; then DR restore-maintenance refusal (before auth touches a closed
	// store); then authentication; then — only in the HA leader-routing layout —
	// the leader gate, so an invalid credential still reports Unauthenticated
	// rather than Unavailable (the REST chain orders them the same way).
	unary := []grpc.UnaryServerInterceptor{
		s.grpcMetricsUnaryInterceptor,
		s.grpcRecovererUnaryInterceptor,
		s.grpcAbandonedUnaryInterceptor,
		s.grpcRestoreMaintenanceUnaryInterceptor,
		s.grpcAuthInterceptor,
		s.grpcAuthorizationRecordingInterceptor,
	}
	stream := []grpc.StreamServerInterceptor{
		s.grpcIngestTakenInterceptor,
		s.grpcMetricsStreamInterceptor,
		s.grpcRecovererStreamInterceptor,
		s.grpcAbandonedStreamInterceptor,
		s.grpcRestoreMaintenanceStreamInterceptor,
		s.grpcStreamAuthInterceptor,
	}
	if s.leaderRouteGate {
		unary = append(unary, s.grpcLeaderGateUnaryInterceptor)
		stream = append(stream, s.grpcLeaderGateStreamInterceptor)
	}
	opts = append(opts,
		grpc.ChainUnaryInterceptor(unary...),
		grpc.ChainStreamInterceptor(stream...),
	)
	gs := grpc.NewServer(opts...)
	apiv1.RegisterControlPlaneServer(gs, &grpcService{s: s})
	if s.ingest != nil {
		olv1.RegisterIngestServiceServer(gs, &ingestService{s: s, pub: s.ingest})
	}
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(gs, hs)
	return gs
}

// grpcRecovererUnaryInterceptor turns a handler panic into codes.Internal and
// logs it so a single panicking RPC cannot crash the server (mirroring REST's
// recoverer middleware).
func (s *Server) grpcRecovererUnaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			if s.log != nil {
				s.log.Error("api: grpc handler panic", "panic", rec, "method", info.FullMethod)
			}
			resp = nil
			err = status.Error(codes.Internal, "internal: internal error")
		}
	}()
	return handler(ctx, req)
}

// grpcRecovererStreamInterceptor is the streaming counterpart of
// grpcRecovererUnaryInterceptor.
func (s *Server) grpcRecovererStreamInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			if s.log != nil {
				s.log.Error("api: grpc handler panic", "panic", rec, "method", info.FullMethod)
			}
			err = status.Error(codes.Internal, "internal: internal error")
		}
	}()
	return handler(srv, ss)
}

func (s *Server) restoreMaintenanceMessage() (string, bool) {
	svc := s.drSvc
	if svc == nil || !svc.restartRequired.Load() {
		return "", false
	}
	svc.smu.Lock()
	jobID := svc.maintenanceJob
	svc.smu.Unlock()
	job, ok := svc.jobs.get(jobID)
	switch {
	case !ok || job.Status == drJobPending || job.Status == drJobRunning:
		return "Restore is still running with the live store stopped. Wait for its result before restarting.", true
	case job.Status == drJobFailed && !job.restartSafe:
		return "Restore requires complete custody recovery. Do not restart until all custody keys from the bundle are restored, including keys not yet attempted; consult the restore job or DR runbook.", true
	default:
		return "The live store is stopped. Restart the engine to load the signing keys and module state before continuing.", true
	}
}

// grpcRestoreMaintenanceUnaryInterceptor mirrors REST's restoreMaintenance
// middleware: while a DR restore has stopped the live store and awaits restart,
// application RPCs fail closed with Unavailable before authentication touches
// the closed store. The standard gRPC health service stays reachable.
func (s *Server) grpcRestoreMaintenanceUnaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if !grpcLeaderGateExempt(info.FullMethod) {
		if msg, active := s.restoreMaintenanceMessage(); active {
			_ = grpc.SetHeader(ctx, metadata.Pairs("retry-after", "30"))
			return nil, status.Error(codes.Unavailable, "restore_restart_required: "+msg)
		}
	}
	return handler(ctx, req)
}

// grpcRestoreMaintenanceStreamInterceptor gates streaming RPCs on the DR
// restore-maintenance state both at stream creation and on every inbound message.
func (s *Server) grpcRestoreMaintenanceStreamInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if grpcLeaderGateExempt(info.FullMethod) {
		return handler(srv, ss)
	}
	if msg, active := s.restoreMaintenanceMessage(); active {
		_ = ss.SetHeader(metadata.Pairs("retry-after", "30"))
		return status.Error(codes.Unavailable, "restore_restart_required: "+msg)
	}
	return handler(srv, &restoreMaintenanceStream{ServerStream: ss, s: s})
}

type restoreMaintenanceStream struct {
	grpc.ServerStream
	s *Server
}

func (r *restoreMaintenanceStream) RecvMsg(m any) error {
	if msg, active := r.s.restoreMaintenanceMessage(); active {
		_ = r.SetHeader(metadata.Pairs("retry-after", "30"))
		return status.Error(codes.Unavailable, "restore_restart_required: "+msg)
	}
	return r.ServerStream.RecvMsg(m)
}

// grpcAbandoned is the same answer on gRPC: Canceled, the code a call its client
// canceled already has on the client's side.
func grpcAbandoned(ctx context.Context, err error) error {
	if err == nil || !auth.DecisionAbandoned(ctx) {
		return err
	}
	switch status.Code(err) {
	case codes.Internal, codes.Unknown, codes.Unimplemented, codes.DataLoss:
		return err
	}
	return status.Error(codes.Canceled, "request_abandoned: request abandoned")
}

func (s *Server) grpcAbandonedUnaryInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	ctx = auth.WithRequest(ctx)
	defer auth.EndRequest(ctx)
	resp, err := handler(ctx, req)
	return resp, grpcAbandoned(ctx, err)
}

func (s *Server) grpcAbandonedStreamInterceptor(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	ctx := auth.WithRequest(ss.Context())
	defer auth.EndRequest(ctx)
	return grpcAbandoned(ctx, handler(srv, &wrappedServerStream{ServerStream: ss, ctx: ctx}))
}

// grpcAuthInterceptor authenticates the bearer token in request metadata and puts
// the principal in the context. A present-but-invalid token is rejected; an absent
// one leaves the request anonymous (GetServerInfo allows it).
func (s *Server) grpcAuthInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	ctx, stop, err := s.grpcAuthenticate(ctx)
	if err != nil {
		return nil, err
	}
	defer stop()
	resp, err := handler(ctx, req)
	if why := standingEnded(ctx); why != nil {
		return nil, grpcStandingEnded(why)
	}
	return resp, err
}

// grpcStreamAuthInterceptor authenticates a streaming RPC's bearer token (the
// IngestService Push) identically to the unary path: a present-but-invalid token
// is rejected, an absent one leaves the stream anonymous (and a per-RPC authorize
// then denies it). The authenticated principal is threaded to the handler through
// a context-replacing stream wrapper.
func (s *Server) grpcStreamAuthInterceptor(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	ctx, stop, err := s.grpcAuthenticate(ss.Context())
	if err != nil {
		return err
	}
	defer stop()
	err = handler(srv, &standingWatchedStream{wrappedServerStream{ServerStream: ss, ctx: ctx}})
	if why := standingEnded(ctx); why != nil {
		return grpcStandingEnded(why)
	}
	return err
}

// standingWatchedStream ends a stream whose person lost their access while it was open
// (standing_watch.go): a message received or sent after that is refused, and the call ends
// Unauthenticated, as their next call would.
type standingWatchedStream struct {
	wrappedServerStream
}

func (w *standingWatchedStream) RecvMsg(m any) error {
	if why := standingEnded(w.ctx); why != nil {
		return grpcStandingEnded(why)
	}
	if err := w.ServerStream.RecvMsg(m); err != nil {
		return err
	}
	if why := standingEnded(w.ctx); why != nil {
		return grpcStandingEnded(why)
	}
	return nil
}

func (w *standingWatchedStream) SendMsg(m any) error {
	if why := standingEnded(w.ctx); why != nil {
		return grpcStandingEnded(why)
	}
	return w.ServerStream.SendMsg(m)
}

// grpcStandingEnded is the status of a call the standing watch ended: Unauthenticated for a
// lost access (the answer of the person's next call), Unavailable for standing that could
// not be proven.
func grpcStandingEnded(why error) error {
	if errors.Is(why, ErrStandingLost) {
		return grpcError(auth.ErrUnauthenticated)
	}
	return status.Error(codes.Unavailable, "the caller's standing could not be proven; retry")
}

// grpcAuthenticate applies the same header normalization as the HTTP transport.
// Empty values leave the caller anonymous; nonempty invalid credentials fail.
func (s *Server) grpcAuthenticate(ctx context.Context) (context.Context, func(), error) {
	md, _ := metadata.FromIncomingContext(ctx)
	vals := md.Get("authorization")
	if len(vals) == 0 {
		return ctx, func() {}, nil
	}
	header := strings.TrimSpace(vals[0])
	if header == "" {
		return ctx, func() {}, nil
	}
	token, hasPrefix := strings.CutPrefix(header, "Bearer ")
	if !hasPrefix {
		return nil, nil, grpcError(auth.ErrUnauthenticated)
	}
	p, err := s.authr.Authenticate(ctx, strings.TrimSpace(token))
	if err != nil && !errors.Is(err, auth.ErrUnauthenticated) && !auth.DecisionAbandoned(ctx) {
		// The credential could not be checked (a store outage, a busy SQLite
		// writer, a deadline): Unavailable, not Unauthenticated (the REST half is
		// middleware.go authenticate, the regression). The cause goes to the log,
		// as writeError does for REST; the client sees the curated text.
		err = uncheckableCredential(err)
		s.log.Error("api: store unavailable", "code", "store_unavailable", "transport", "grpc", "err", err)
		return nil, nil, grpcErrorFor(ctx, err)
	}
	if err != nil {
		return nil, nil, grpcError(auth.ErrUnauthenticated)
	}
	if err := auth.RequireOwnPassword(p); err != nil { // no gRPC method changes a password
		return nil, nil, grpcErrorFor(ctx, err)
	}
	// The call is watched while it is served, as a REST request is (standing_watch.go); the
	// organizations it acts in are noted as its messages name them (grpcAuthorizeResource).
	ctx, stop := s.watchStanding(ctx, p, strings.TrimSpace(token), "", false)
	return s.withStepUpPolicy(withPrincipal(ctx, p)), stop, nil
}

// grpcLeaderGateExempt reports whether a full gRPC method name is operational —
// the standard health service, which a probe/mesh must reach on EVERY pod exactly
// as the kubelet reaches /livez and /pod-readyz. Everything else is application
// surface and is subject to the leader gate.
func grpcLeaderGateExempt(fullMethod string) bool {
	return strings.HasPrefix(fullMethod, "/grpc.health.v1.Health/")
}

// grpcLeaderGateUnaryInterceptor is the gRPC half of the HA leader-routing backstop
// (stage-2; the REST half is middleware.go leaderGate). In the leader-routing
// layout standbys are Pod-Ready and therefore dialable, so every application RPC
// re-checks leadership and returns the retryable codes.Unavailable / not_leader a
// caller already handles from the store's write fence. The predicate is IsLeader()
// (ESTABLISHED leadership), not Active(); the store's private bootstrap write gate
// can run during promotion, but neither public predicate publishes service yet.
func (s *Server) grpcLeaderGateUnaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if !grpcLeaderGateExempt(info.FullMethod) && !s.st.Leader().IsLeader() {
		return nil, grpcError(store.ErrNotLeader)
	}
	return handler(ctx, req)
}

// grpcLeaderGateStreamInterceptor gates streaming RPCs — the collector's
// IngestService.Push above all. Checking only at stream CREATION would be a hole:
// a collector that opened its stream against the leader keeps pushing observations
// through the same long-lived stream after that pod is demoted, so two pods would
// be accepting application traffic at once (and the store's write fence does not
// cover the in-memory bus path). The stream is therefore wrapped so EVERY received
// message re-checks leadership and the stream fails closed the moment it is lost.
func (s *Server) grpcLeaderGateStreamInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if grpcLeaderGateExempt(info.FullMethod) {
		return handler(srv, ss)
	}
	if !s.st.Leader().IsLeader() {
		return grpcError(store.ErrNotLeader)
	}
	return handler(srv, &leaderGatedStream{ServerStream: ss, s: s})
}

// leaderGatedStream re-checks leadership on every inbound message of a long-lived
// application stream, so demotion ends the stream instead of silently letting a
// standby keep ingesting.
type leaderGatedStream struct {
	grpc.ServerStream
	s *Server
}

func (l *leaderGatedStream) RecvMsg(m any) error {
	if !l.s.st.Leader().IsLeader() {
		return grpcError(store.ErrNotLeader)
	}
	return l.ServerStream.RecvMsg(m)
}

// grpcAuthorize resolves the single canonical tenant from the request's tenant
// field and authorizes perm at COLLECTION level, after the setup gate. Identical
// semantics to REST's authzTenant.
func (s *Server) grpcAuthorize(ctx context.Context, perm auth.Permission, tenantStr string) (auth.Principal, model.TenantID, error) {
	return s.grpcAuthorizeResource(ctx, perm, tenantStr, auth.ResourceFor(perm))
}

// grpcAuthorizeEntity authorizes perm for a SPECIFIC entity id, seeding
// Resource.ID so the scoped-grant engine resolves the entity's scope from the
// store. The gRPC analog of REST's authzTenantEntity.
func (s *Server) grpcAuthorizeEntity(ctx context.Context, perm auth.Permission, tenantStr, id string) (auth.Principal, model.TenantID, error) {
	res := auth.ResourceFor(perm)
	res.ID = id
	return s.grpcAuthorizeResource(ctx, perm, tenantStr, res)
}

// grpcPrepareAuth runs the pre-decision checks shared by every authorized gRPC
// RPC: setup gate, authenticated principal, tenant resolution, standing watch,
// and per-tenant rate limiting.
func (s *Server) grpcPrepareAuth(ctx context.Context, perm auth.Permission, tenantStr string) (auth.Principal, model.TenantID, error) {
	if !s.isSetupComplete(ctx) {
		return auth.Principal{}, "", errSetupRequired
	}
	p, ok := principalFrom(ctx)
	if !ok {
		return auth.Principal{}, "", auth.ErrUnauthenticated
	}
	tenant, err := s.resolveTenantValue(p, tenantStr)
	if err != nil {
		return auth.Principal{}, "", err
	}
	noteStandingTenant(ctx, tenant)
	// rate-limit the gRPC ControlPlane surface with the SAME limiter, identity
	// and class keying as REST, so a tenant cannot escape per-tenant quotas by moving
	// from /v1 to gRPC (CreateAgent et al. reach the same store + audit hash-chain).
	// Runs before authorize, mirroring REST (the limiter precedes the handler's authz).
	// The collector IngestService (ingest:write) ALSO funnels through grpcAuthorize, but
	// is EXCLUDED here: it is a trusted mTLS push channel with its own flow-control
	// backpressure, high-volume by design — metering it against a tenant's API quota
	// would throttle observability, and (being memoized per-stream, ingest.go) would only
	// ever deny a reconnecting collector, never bound throughput. Returns errRateLimited
	// -> codes.ResourceExhausted; the retry hint + advisory limits ride response metadata.
	if s.rl != nil && perm != auth.PermIngestWrite {
		if rd := s.rlAllow(ctx, s.rlIdentityFor(p, tenant), rlClassForPerm(perm)); !rd.OK {
			_ = grpc.SetHeader(ctx, metadata.Pairs(
				"retry-after", strconv.Itoa(rd.RetryAfter),
				"ratelimit-limit", strconv.Itoa(rd.Limit),
				"ratelimit-remaining", strconv.Itoa(rd.Remaining),
				"ratelimit-reset", strconv.Itoa(rd.Reset),
			))
			return auth.Principal{}, "", errRateLimited
		}
	}
	return p, tenant, nil
}

// grpcAdmit is the single admission door for the gRPC transport (pinned by
// TestGRPCAdmissionIsAnAdapterOfAdmit): every ControlPlane RPC's REST twin is an
// ungoverned tenant, entity, or collection route, so it asks admit the same
// question with no route metadata, the generic denial, and no witness.
func (s *Server) grpcAdmit(ctx context.Context, p auth.Principal, perm auth.Permission, tenant model.TenantID, res auth.ResourceAttrs) error {
	// Unary RPCs share the handler's buffer. A long-lived stream has no request
	// buffer: retain this question here, before its caller opens store callbacks.
	ctx, flush := s.beginAuthorizationRecording(ctx)
	defer flush()
	_, err := s.admit(ctx, auth.Request{Principal: p, Permission: perm, Tenant: tenant, Resource: res}, errForbidden, ungovernedRoute)
	return err
}

// grpcAuthorizeResource is the shared core: tenant resolution, the per-tenant rate
// limiter, and admission of perm against res through admit, as REST.
func (s *Server) grpcAuthorizeResource(ctx context.Context, perm auth.Permission, tenantStr string, res auth.ResourceAttrs) (auth.Principal, model.TenantID, error) {
	p, tenant, err := s.grpcPrepareAuth(ctx, perm, tenantStr)
	if err != nil {
		return auth.Principal{}, "", err
	}
	if err := s.grpcAdmit(ctx, p, perm, tenant, res); err != nil {
		return auth.Principal{}, "", err
	}
	return p, tenant, nil
}

func (g *grpcService) GetServerInfo(ctx context.Context, _ *apiv1.Empty) (*apiv1.ServerInfo, error) {
	lic := g.s.licenseStatus()
	return &apiv1.ServerInfo{
		Version:            g.s.version,
		Engine:             string(g.s.st.Engine()),
		SetupRequired:      !g.s.isSetupComplete(ctx),
		LicenseStatus:      lic.Status,
		LicenseLicensee:    lic.Licensee,
		LicensePlan:        lic.Plan,
		LicenseSupportTier: lic.SupportTier,
	}, nil
}

func (g *grpcService) ListAgents(ctx context.Context, req *apiv1.ListAgentsRequest) (*apiv1.ListAgentsResponse, error) {
	p, tenant, err := g.s.grpcAuthorize(ctx, "agent:read", req.GetTenant())
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	q := model.Query{Limit: int(req.GetLimit()), Cursor: req.GetCursor()}
	if workspace, confined := p.ConfinedWorkspaceIn(tenant); confined {
		q.Filters = append(q.Filters, model.Filter{Column: "workspace_id", Op: model.OpEq, Value: workspace.String()})
	}
	out := &apiv1.ListAgentsResponse{}
	// Same boundary as REST handleListAgents: the confined scope, not the OpEq filter.
	err = NewScopedData(g.s.st, tenant).View(withModuleRequestBoundary(ctx, tenant, p), func(sc store.Scope) error {
		agents, page, err := sc.Agents().List(ctx, q)
		if err != nil {
			return err
		}
		for _, a := range agents {
			out.Agents = append(out.Agents, toPBAgent(a))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	return out, nil
}

func (g *grpcService) GetAgent(ctx context.Context, req *apiv1.GetAgentRequest) (*apiv1.Agent, error) {
	_, tenant, err := g.s.grpcAuthorizeEntity(ctx, "agent:read", req.GetTenant(), req.GetId())
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	var out *apiv1.Agent
	err = g.s.st.View(ctx, tenant, func(sc store.Scope) error {
		a, err := sc.Agents().Get(ctx, model.ID(req.GetId()))
		if err != nil {
			return err
		}
		out = toPBAgent(a)
		return nil
	})
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	return out, nil
}

// grpcAuthorizeScopedCollection mirrors REST's authzScopedCollectionPolicy for
// collection-creation RPCs with an optional workspace_id selector: tenant-wide
// callers keep default creation semantics, while workspace-confined principals
// and scoped-grant holders are corroborated against an active workspace before
// admission.
func (s *Server) grpcAuthorizeScopedCollection(ctx context.Context, perm auth.Permission, tenantStr, rawWorkspace string) (auth.Principal, model.TenantID, auth.ResourceAttrs, error) {
	res := auth.ResourceFor(perm)
	p, tenant, err := s.grpcPrepareAuth(ctx, perm, tenantStr)
	if err != nil {
		return auth.Principal{}, "", res, err
	}

	_, confined := p.ConfinedWorkspaceIn(tenant)
	if rawWorkspace == "" {
		if err := s.grpcAdmit(ctx, p, perm, tenant, res); err != nil {
			return auth.Principal{}, "", res, err
		}
		return p, tenant, res, nil
	}
	if !confined {
		err := s.grpcAdmit(ctx, p, perm, tenant, res)
		if err == nil {
			return p, tenant, res, nil
		}
		role, member := p.RoleIn(tenant)
		if !errors.Is(err, errForbidden) || p.Superadmin || (member && auth.RoleGrants(role, perm)) {
			return auth.Principal{}, "", res, err
		}
	}
	workspace, admission := s.corroborateActiveWorkspace(ctx, p, tenant, rawWorkspace)
	switch admission {
	case workspaceAdmissionOK:
	case workspaceAdmissionInvalid:
		return auth.Principal{}, "", res, errBadRequest
	case workspaceAdmissionNotAdmissible:
		return auth.Principal{}, "", res, forbiddenFor(perm, false)
	default:
		auth.DecisionNotMade(ctx)
		return auth.Principal{}, "", res, errEntityAuthorizationUnavailable
	}
	res.WorkspaceID = workspace
	if err := s.grpcAdmit(ctx, p, perm, tenant, res); err != nil {
		return auth.Principal{}, "", res, err
	}
	return p, tenant, res, nil
}

func (g *grpcService) CreateAgent(ctx context.Context, req *apiv1.CreateAgentRequest) (*apiv1.Agent, error) {
	p, tenant, resource, err := g.s.grpcAuthorizeScopedCollection(ctx, "agent:write", req.GetTenant(), req.GetWorkspaceId())
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	if !model.ID(req.GetWorkspaceId()).IsZero() && resource.WorkspaceID.IsZero() && !g.s.mayFillDepartment(ctx, p, tenant, model.ID(req.GetWorkspaceId())) {
		return nil, grpcErrorFor(ctx, errAgentPlacement)
	}
	var out *apiv1.Agent
	err = g.s.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		organization := sc
		var err error
		sc, err = collectionMutationScopeCtx(ctx, sc, tenant, resource.WorkspaceID, req.GetWorkspaceId())
		if err != nil {
			return err
		}
		if err := refuseTakenExternalID(ctx, organization, req.GetExternalId(), ""); err != nil {
			return err
		}
		a := model.Agent{
			Name:        req.GetName(),
			Kind:        req.GetKind(),
			ExternalID:  req.GetExternalId(),
			Status:      model.LifecycleStatus(req.GetStatus()),
			WorkspaceID: model.ID(req.GetWorkspaceId()),
		}
		if a.Status == "" {
			a.Status = model.StatusActive
		}
		created, err := sc.Agents().Create(ctx, a)
		if err != nil {
			return err
		}
		out = toPBAgent(created)
		return appendAudit(ctx, sc, p, "agent.create", "core.agent", created.ID)
	})
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	return out, nil
}

func toPBAgent(a model.Agent) *apiv1.Agent {
	return &apiv1.Agent{
		Id: a.ID.String(), TenantId: a.TenantID.String(), Name: a.Name, Kind: a.Kind,
		ExternalId: a.ExternalID, Status: string(a.Status), Version: a.Version,
		CreatedAt: a.CreatedAt.String(), UpdatedAt: a.UpdatedAt.String(),
	}
}

// grpcError maps an internal error to a gRPC status using the same status table
// as REST (so the two surfaces never diverge), preserving not-found==other-tenant.
// It is the form for an error that is no call's own (a fixed refusal); a handler that
// answers its call with what a read returned asks grpcErrorFor.
func grpcError(err error) error {
	return grpcErrorFor(context.Background(), err)
}

// grpcErrorFor is grpcError for the call served under ctx, as writeError is for a REST
// request: the table is asked with the call's context, so that a read its caller
// canceled is Canceled and a cancellation under a caller who is still there stays the
// Internal it is (statusForRequest).
func grpcErrorFor(ctx context.Context, err error) error {
	httpStatus, code := statusForRequest(ctx, err)
	c := grpcCode(httpStatus, code)
	var msg string
	// this used to read `httpStatus >= 500 && httpStatus != 503`, which is the
	// shape writeError carried until 2026-08-05 and this twin kept. It was wrong in
	// BOTH directions, and the comment claiming "the same status table as REST (so
	// the two surfaces never diverge)" was true of the status and false of the
	// message:
	//
	//   - every honest-seam 501 was reported as "internal error", which is exactly
	//     the muteness the 2026-08-05 fix removed from REST; and
	//   - 503 echoed err.Error() VERBATIM, so a wrapped sentinel leaked its
	//     wrapper's text. The property errors_honestseam_test.go proves for REST —
	//     the message is keyed on the CODE and can never echo a wrapper — simply did
	//     not hold on this surface.
	//
	// Use the same curated table, so a deliberate refusal reads the same on both
	// surfaces and neither can leak. A genuine 500 still says nothing.
	//
	// Below 500 the message is writeError's (clientMessage), for the same reason: the
	// chain's text carries whatever failed under the sentinel.
	switch {
	case httpStatus == http.StatusInternalServerError:
		msg = "internal error"
	case httpStatus > http.StatusInternalServerError:
		if m, ok := honestSeamMessage[code]; ok {
			msg = m
		} else {
			msg = humanisedCode(code)
		}
	default:
		msg = clientMessage(ctx, err, code)
	}
	if errors.Is(err, errSetupRequired) {
		c = codes.FailedPrecondition
	}
	return status.Error(c, code+": "+msg)
}

// grpcCode is the gRPC code of an HTTP status and its error code: the one table REST and
// gRPC share, so a refusal reads the same on both surfaces (grpcErrorFor, and the folder
// RPCs served by their REST twins, grpc_folders.go).
func grpcCode(httpStatus int, code string) codes.Code {
	var c codes.Code
	switch httpStatus {
	case http.StatusUnauthorized:
		c = codes.Unauthenticated
	case http.StatusForbidden:
		c = codes.PermissionDenied
	case http.StatusNotFound:
		c = codes.NotFound
	case http.StatusConflict:
		c = codes.Aborted
	case http.StatusBadRequest:
		c = codes.InvalidArgument
	case http.StatusTooManyRequests:
		c = codes.ResourceExhausted
	case http.StatusRequestTimeout:
		// request_abandoned: the call's own caller canceled it (the table asked the
		// call's context; an error's type alone never reaches this arm). Canceled is the
		// code it has on the caller's side already; Internal counted it as a fault of
		// the server's.
		c = codes.Canceled
	case http.StatusLocked:
		// the tenant's service is withdrawn (store.ErrTenantSuspended), or a
		// governance stop is engaged. A deliberate refusal, not a server fault —
		// without this it fell through to codes.Internal and every suspended-tenant
		// gRPC call reported a commercial decision as a crash.
		c = codes.FailedPrecondition
	case http.StatusServiceUnavailable:
		// HA standby write-gate (store.ErrNotLeader): retryable against the
		// current leader, not an internal fault.
		c = codes.Unavailable
		if code == "commit_outcome_unknown" {
			// Unavailable is the code gRPC clients and mesh retry policies re-send on, and
			// a write whose commit outcome is unknown must not be re-sent automatically.
			// Unknown keeps the REST 503 status and the message, without the retry.
			c = codes.Unknown
		}
	case http.StatusNotImplemented:
		// an honest-seam refusal (a capability not configured on this
		// deployment) is Unimplemented, not Internal. Reporting it as Internal told
		// a gRPC client "this server is broken" about a refusal the engine made on
		// purpose — the same lie the message below used to tell.
		c = codes.Unimplemented
	default:
		c = codes.Internal
	}
	return c
}
