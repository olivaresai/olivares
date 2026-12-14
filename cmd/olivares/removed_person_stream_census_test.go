// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
	sdkplugin "github.com/olivaresai/olivares/sdk/plugin"
	olv1 "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

// censusWorld is the production engine of this edition with two organizations, A and B.
type censusWorld struct {
	t       *testing.T
	ctx     context.Context
	eng     *engine
	owner   auth.Principal
	a, b    model.TenantID
	handler http.Handler
	router  chi.Routes
}

func newCensusWorld(t *testing.T, name string) *censusWorld {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	// The walk asks hundreds of routes per person in seconds; the per-person rate limit would
	// answer the later ones 429 for whoever asks, and the census would compare that instead of
	// who may ask. It measures authentication and authorization, so the limiter is off here.
	limits := filepath.Join(dir, "ratelimit.json")
	if err := os.WriteFile(limits, []byte(`{"mode":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_RATELIMIT_CONFIG", limits)
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, name+".db"), DataDir: dir,
		Version: name + "-test", Logger: log, NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "census-owner@example.invalid", "census-owner-fixture-123"); err != nil {
		t.Fatal(err)
	}
	ownerTok, _, err := eng.authr.Login(ctx, "census-owner@example.invalid", "census-owner-fixture-123", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := eng.authr.Authenticate(ctx, ownerTok)
	if err != nil {
		t.Fatal(err)
	}
	w := &censusWorld{t: t, ctx: ctx, eng: eng, owner: owner,
		a: createOrganizationFixture(t, eng.store, "Census A", "census-a").TenantID,
		b: createOrganizationFixture(t, eng.store, "Census B", "census-b").TenantID,
	}
	w.handler = thisEdition.routes(eng.api.Handler(), eng, log)
	router, ok := w.handler.(chi.Routes)
	if !ok {
		t.Fatal("the production HTTP wrapper does not expose its registered routes")
	}
	w.router = router
	return w
}

// censusPerson is an account of the deployment that is a member of the organizations given,
// signed in by password and by a paired CLI.
type censusPerson struct {
	id           model.ID
	email, pass  string
	session, cli string
}

func (w *censusWorld) person(email, role string, in ...model.TenantID) *censusPerson {
	w.t.Helper()
	p := &censusPerson{email: email, pass: "census-person-fixture-1"}
	u, err := w.eng.authr.CreateUser(w.ctx, w.owner, auth.NewUser{Email: email, DisplayName: email, Password: p.pass})
	if err != nil {
		w.t.Fatalf("create %s: %v", email, err)
	}
	p.id = u.ID
	if err := w.eng.store.AuthMutate(w.ctx, func(as store.AuthScope) error {
		for _, tenant := range in {
			if _, err := as.Memberships().Create(w.ctx, model.Membership{UserID: u.ID, TargetTenantID: tenant, Role: role}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		w.t.Fatalf("make %s a member: %v", email, err)
	}
	// An account an administrator gave a password must choose its own before anything
	// else answers it (403 password_change_required); the person does, as on first sign-in.
	first, _, err := w.eng.authr.Login(w.ctx, p.email, p.pass, "fixture")
	if err != nil {
		w.t.Fatalf("%s signs in first: %v", email, err)
	}
	self, err := w.eng.authr.Authenticate(w.ctx, first)
	if err != nil {
		w.t.Fatal(err)
	}
	own := "census-person-own-password-1"
	if err := w.eng.authr.ChangeOwnPassword(w.ctx, self, p.pass, own, "192.0.2.10", nil); err != nil {
		w.t.Fatalf("%s chooses their own password: %v", email, err)
	}
	p.pass = own
	w.signIn(p)
	return p
}

// signIn gives p a fresh session and paired CLI session.
func (w *censusWorld) signIn(p *censusPerson) {
	w.t.Helper()
	session, _, err := w.eng.authr.Login(w.ctx, p.email, p.pass, "fixture")
	if err != nil {
		w.t.Fatalf("%s signs in: %v", p.email, err)
	}
	signedIn, err := w.eng.authr.Authenticate(w.ctx, session)
	if err != nil {
		w.t.Fatal(err)
	}
	pairing, _, err := w.eng.authr.CreateSessionPairing(w.ctx, signedIn, "census cli")
	if err != nil {
		w.t.Fatalf("pair a CLI: %v", err)
	}
	cli, _, err := w.eng.authr.AcceptSessionPairing(w.ctx, pairing, "fixture")
	if err != nil {
		w.t.Fatalf("accept the CLI pairing: %v", err)
	}
	p.session, p.cli = session, cli
}

func (w *censusWorld) serve(method, path, bearer string, tenant model.TenantID) int {
	reqCtx, done := context.WithTimeout(w.ctx, 5*time.Second)
	defer done()
	req := httptest.NewRequestWithContext(reqCtx, method, path, strings.NewReader("{}"))
	req.RemoteAddr = "192.0.2.10:5555"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	return rec.Code
}

// signedIn reports whether p's credentials both still answer whoami.
func (w *censusWorld) signedIn(p *censusPerson) bool {
	return w.serve(http.MethodGet, "/v1/auth/whoami", p.session, w.b) == http.StatusOK &&
		w.serve(http.MethodGet, "/v1/auth/whoami", p.cli, w.b) == http.StatusOK
}

func censusPath(route string) string {
	route = strings.ReplaceAll(strings.TrimSuffix(route, "/*"), "/*/", "/")
	path := routeParam.ReplaceAllString(route, model.NewID().String())
	if route == "/session/preview" {
		path += "/" + model.NewID().String() + "/index.html"
	}
	return path
}

// TestATwoOrganizationLeaverIsAStrangerOnEveryWayIn is the census of every way in for a
// person removed from one organization who still belongs to another: their credential still
// signs them in there, so it is no forged credential, and the yardstick is a person who never
// belonged to the organization that removed them. On every route and method of the production
// router, and on every method of the gRPC ControlPlane, asked in that organization, the
// removed person's session and paired CLI session are answered as that stranger's are. A
// route or method added later is walked without anyone listing it.
func TestATwoOrganizationLeaverIsAStrangerOnEveryWayIn(t *testing.T) {
	w := newCensusWorld(t, "two-org-census")
	leaver := w.person("leaver@two-org.example", auth.RoleEditor, w.a, w.b)
	stranger := w.person("stranger@two-org.example", auth.RoleEditor, w.b)
	// Before the removal the leaver works in A, and so does the stranger in B: a refusal both
	// share for another reason (an unchosen password, say) would make the walk compare nothing.
	for _, ask := range []struct {
		who    *censusPerson
		tenant model.TenantID
	}{{leaver, w.a}, {leaver, w.b}, {stranger, w.b}} {
		if code := w.serve(http.MethodGet, "/v1/m/sessions/live", ask.who.session, ask.tenant); code != http.StatusOK {
			t.Fatalf("before the removal, %s reads the live sessions in %s = %d, want 200", ask.who.email, ask.tenant, code)
		}
	}
	if err := w.eng.authr.RemoveMember(w.ctx, w.owner, w.a, leaver.id); err != nil {
		t.Fatalf("remove the leaver from A: %v", err)
	}
	if !w.signedIn(leaver) {
		t.Fatal("removed from A, the leaver's credentials no longer sign in to B: the census would compare nothing")
	}

	checked := 0
	err := chi.Walk(w.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path := censusPath(route)
		// A route that ends or rotates a credential (sign-out, refresh) is asked with fresh ones.
		for _, p := range []*censusPerson{leaver, stranger} {
			if !w.signedIn(p) {
				w.signIn(p)
			}
		}
		for _, kind := range []string{"session", "paired CLI session"} {
			mine, theirs := leaver.session, stranger.session
			if kind != "session" {
				mine, theirs = leaver.cli, stranger.cli
			}
			if got, want := w.serve(method, path, mine, w.a), w.serve(method, path, theirs, w.a); got != want {
				t.Errorf("%s %s in A with the leaver's %s = %d, with a stranger's = %d", method, route, kind, got, want)
			}
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if checked < 600 {
		t.Fatalf("the walk checked only %d routes; this test would pass vacuously", checked)
	}

	methods := walkGRPC(t, w, func(call func(token string, tenant model.TenantID) error, name string) {
		for _, p := range []*censusPerson{leaver, stranger} {
			if !w.signedIn(p) {
				w.signIn(p)
			}
		}
		if got, want := status.Code(call(leaver.session, w.a)), status.Code(call(stranger.session, w.a)); got != want {
			t.Errorf("gRPC %s in A with the leaver's session = %v, with a stranger's = %v", name, got, want)
		}
	})
	t.Logf("checked %d routes and %d gRPC methods with a person removed from A who stays in B", checked, methods)
}

// TestARemovedPersonsOldCredentialsOpenNoGRPCMethod is the gRPC half of the census of every
// way in: every method of the ControlPlane, asked with the old session or bound API token of
// a person removed from their only organization, answers as with a forged credential.
func TestARemovedPersonsOldCredentialsOpenNoGRPCMethod(t *testing.T) {
	w := newCensusWorld(t, "grpc-census")
	leaver := w.person("sole@grpc-census.example", auth.RoleEditor, w.a)
	signedIn, err := w.eng.authr.Authenticate(w.ctx, leaver.session)
	if err != nil {
		t.Fatal(err)
	}
	bound, _, err := w.eng.authr.IssueToken(w.ctx, signedIn, auth.TokenSpec{Name: "grpc census", BoundTenant: w.a, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.eng.authr.RemoveMember(w.ctx, w.owner, w.a, leaver.id); err != nil {
		t.Fatalf("remove the person: %v", err)
	}
	forge := func(prefix string) string {
		c, err := auth.NewCredential(prefix)
		if err != nil {
			t.Fatal(err)
		}
		return c.Token
	}
	credentials := map[string][2]string{
		"session":         {leaver.session, forge(auth.PrefixSession)},
		"paired CLI":      {leaver.cli, forge(auth.PrefixSession)},
		"bound API token": {bound, forge(auth.PrefixToken)},
	}
	methods := walkGRPC(t, w, func(call func(token string, tenant model.TenantID) error, name string) {
		for kind, pair := range credentials {
			if got, want := status.Code(call(pair[0], w.a)), status.Code(call(pair[1], w.a)); got != want {
				t.Errorf("gRPC %s with the removed person's %s = %v, with a forged one = %v", name, kind, got, want)
			}
		}
	})
	t.Logf("checked %d gRPC methods with %d credentials of a removed person", methods, len(credentials))
}

func censusIngestObservation(t *testing.T) *olv1.Observation {
	t.Helper()
	obsPB, err := sdkplugin.ObservationToPB(sdkmodel.EdgeObservation{
		OriginRef: "census", ResourceKind: "census.resource", ResourceRef: "census.target",
		Mode: sdkmodel.ModeRead, Source: sdkmodel.SignalOTEL, ObservedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("encode census observation: %v", err)
	}
	return obsPB
}

// walkGRPC serves the engine's gRPC server, inspects every service and method registered on
// the live server (GetServiceInfo), and calls ask once per walked method. Any registered
// service or method outside the operational health probe that the walk does not exercise
// fails the census.
func walkGRPC(t *testing.T, w *censusWorld, ask func(call func(token string, tenant model.TenantID) error, name string)) int {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := w.eng.api.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	cpService := apiv1.File_apiv1_api_proto.Services().ByName("ControlPlane")
	if cpService == nil {
		t.Fatal("the ControlPlane service is not in its file descriptor")
	}
	ingestClient := olv1.NewIngestServiceClient(conn)
	obsPB := censusIngestObservation(t)

	serviceInfo := gs.GetServiceInfo()
	serviceNames := make([]string, 0, len(serviceInfo))
	for name := range serviceInfo {
		serviceNames = append(serviceNames, name)
	}
	slices.Sort(serviceNames)

	n := 0
	for _, serviceName := range serviceNames {
		if serviceName == "grpc.health.v1.Health" {
			continue
		}
		info := serviceInfo[serviceName]
		methods := slices.Clone(info.Methods)
		slices.SortFunc(methods, func(a, b grpc.MethodInfo) int {
			return strings.Compare(a.Name, b.Name)
		})
		switch serviceName {
		case string(cpService.FullName()):
			for _, mi := range methods {
				full := "/" + serviceName + "/" + mi.Name
				if mi.IsClientStream || mi.IsServerStream {
					t.Errorf("gRPC %s streams: the unary walk does not cover it; walk it in the stream census", full)
					continue
				}
				md := cpService.Methods().ByName(protoreflect.Name(mi.Name))
				if md == nil {
					t.Errorf("gRPC %s is registered on ControlPlane without a file descriptor entry", full)
					continue
				}
				call := func(token string, tenant model.TenantID) error {
					in := dynamicpb.NewMessage(md.Input())
					if f := md.Input().Fields().ByName("tenant"); f != nil && f.Kind() == protoreflect.StringKind {
						in.Set(f, protoreflect.ValueOfString(tenant.String()))
					}
					out := dynamicpb.NewMessage(md.Output())
					ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
					defer cancel()
					ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
					return conn.Invoke(ctx, full, in, out)
				}
				ask(call, full)
				n++
			}
		case olv1.IngestService_ServiceDesc.ServiceName:
			for _, mi := range methods {
				full := "/" + serviceName + "/" + mi.Name
				if mi.Name != "Push" || !mi.IsClientStream || mi.IsServerStream {
					t.Errorf("gRPC %s (clientStream=%v serverStream=%v) is registered on IngestService but not walked by the census", full, mi.IsClientStream, mi.IsServerStream)
					continue
				}
				call := func(token string, tenant model.TenantID) error {
					ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
					defer cancel()
					ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
					stream, serr := ingestClient.Push(ctx)
					if serr != nil {
						return serr
					}
					_ = stream.Send(&olv1.IngestEnvelope{
						Tenant:      tenant.String(),
						Source:      "census",
						Observation: obsPB,
					})
					_, rerr := stream.CloseAndRecv()
					return rerr
				}
				ask(call, full)
				n++
			}
		default:
			for _, mi := range methods {
				t.Errorf("gRPC /%s/%s (clientStream=%v serverStream=%v) is registered on the server but not walked by the census", serviceName, mi.Name, mi.IsClientStream, mi.IsServerStream)
			}
			if len(methods) == 0 {
				t.Errorf("gRPC service %s is registered on the server without methods and not walked by the census", serviceName)
			}
		}
	}
	if n < cpService.Methods().Len()+1 {
		t.Fatalf("the gRPC walk asked %d methods, want at least %d (ControlPlane + IngestService.Push)", n, cpService.Methods().Len()+1)
	}
	return n
}

// TestEveryOpenStreamEndsWhenItsPersonIsRemoved is the census of open connections: every GET
// route of the production router that the walk can open as a stream (a text/event-stream
// answer that stays open), opened by a person who belongs to two organizations, ends once they
// are removed from the organization it is in, while the same streams of a colleague who was
// not removed stay open. A stream added later that skips the engine's recheck fails it.
func TestEveryOpenStreamEndsWhenItsPersonIsRemoved(t *testing.T) {
	w := newCensusWorld(t, "stream-census")
	// leaver belongs to A and B, sole to A only; both are removed from A. keeper stays.
	leaver := w.person("leaver@stream-census.example", auth.RoleAdmin, w.a, w.b)
	sole := w.person("sole@stream-census.example", auth.RoleAdmin, w.a)
	keeper := w.person("keeper@stream-census.example", auth.RoleAdmin, w.a, w.b)
	// The engine sees a remote client, as serve's requests are.
	ts := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.0.2.10:5555"
		w.handler.ServeHTTP(rw, r)
	}))
	t.Cleanup(ts.Close)
	// A route that answers no header within 3 s is no stream; one that does stays open as
	// long as its request's own context.
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 3 * time.Second}}
	t.Cleanup(client.CloseIdleConnections)

	type open struct {
		route   string
		done    chan struct{}
		grpcErr *error
	}
	var mu sync.Mutex
	opened := map[string][]open{}
	// What every route that names a stream answered, to say why the walk opened nothing.
	answered := map[string]string{}
	note := func(route, what string) {
		if strings.Contains(route, "stream") || strings.HasSuffix(route, "/events") || strings.HasSuffix(route, "/attach") {
			mu.Lock()
			answered[route] = what
			mu.Unlock()
		}
	}
	tryOpen := func(route, path string, p *censusPerson) {
		ctx, cancel := context.WithTimeout(w.ctx, 2*time.Minute)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+path, nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+p.session)
		req.Header.Set("X-Olivares-Tenant", w.a.String())
		res, err := client.Do(req)
		if err != nil {
			note(route, err.Error())
			cancel()
			return
		}
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			body, _ := io.ReadAll(io.LimitReader(res.Body, 300))
			note(route, fmt.Sprintf("%d %s", res.StatusCode, strings.TrimSpace(string(body))))
			_ = res.Body.Close()
			cancel()
			return
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer cancel()
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}()
		// A replay that ends by itself is no open stream.
		select {
		case <-done:
			return
		case <-time.After(300 * time.Millisecond):
		}
		mu.Lock()
		opened[p.email] = append(opened[p.email], open{route: route, done: done})
		mu.Unlock()
		t.Cleanup(cancel)
	}
	err := chi.Walk(w.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != http.MethodGet {
			return nil
		}
		path := censusPath(route)
		tryOpen(route, path, leaver)
		tryOpen(route, path, sole)
		tryOpen(route, path, keeper)
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	// Walk every registered gRPC streaming method on the live gRPC server.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := w.eng.api.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ingestClient := olv1.NewIngestServiceClient(conn)
	obsPB := censusIngestObservation(t)

	openIngestStream := func(route string, p *censusPerson) {
		ctx, cancel := context.WithTimeout(w.ctx, 2*time.Minute)
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+p.session)
		stream, serr := ingestClient.Push(ctx)
		if serr != nil {
			cancel()
			t.Fatalf("open %s for %s: %v", route, p.email, serr)
		}
		env := &olv1.IngestEnvelope{Tenant: w.a.String(), Source: "census", Observation: obsPB}
		if serr := stream.Send(env); serr != nil {
			cancel()
			t.Fatalf("send initial envelope on %s for %s: %v", route, p.email, serr)
		}
		done := make(chan struct{})
		var endErr error
		go func() {
			defer close(done)
			defer cancel()
			endErr = stream.RecvMsg(new(olv1.IngestSummary))
		}()
		go func() {
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if err := stream.Send(env); err != nil {
						return
					}
				}
			}
		}()
		select {
		case <-done:
			t.Fatalf("%s for %s ended before removal: %v", route, p.email, endErr)
		case <-time.After(300 * time.Millisecond):
		}
		mu.Lock()
		opened[p.email] = append(opened[p.email], open{route: route, done: done, grpcErr: &endErr})
		mu.Unlock()
		t.Cleanup(cancel)
	}

	serviceInfo := gs.GetServiceInfo()
	serviceNames := make([]string, 0, len(serviceInfo))
	for name := range serviceInfo {
		serviceNames = append(serviceNames, name)
	}
	slices.Sort(serviceNames)
	for _, serviceName := range serviceNames {
		if serviceName == "grpc.health.v1.Health" {
			continue
		}
		methods := slices.Clone(serviceInfo[serviceName].Methods)
		slices.SortFunc(methods, func(a, b grpc.MethodInfo) int {
			return strings.Compare(a.Name, b.Name)
		})
		for _, mi := range methods {
			if !mi.IsClientStream && !mi.IsServerStream {
				continue
			}
			full := "/" + serviceName + "/" + mi.Name
			if full == olv1.IngestService_Push_FullMethodName {
				openIngestStream(full, leaver)
				openIngestStream(full, sole)
				openIngestStream(full, keeper)
				continue
			}
			t.Errorf("gRPC stream %s (clientStream=%v serverStream=%v) is registered on the server but not walked by the open-stream census", full, mi.IsClientStream, mi.IsServerStream)
		}
	}

	for _, p := range []*censusPerson{leaver, sole, keeper} {
		streams := map[string]bool{}
		for _, o := range opened[p.email] {
			streams[o.route] = true
		}
		if !streams["/v1/m/sessions/stream"] {
			t.Fatalf("the walk opened %v for %s; the live sessions stream is not among them, so it opened nothing it should; stream routes answered %v", streams, p.email, answered)
		}
		if !streams[olv1.IngestService_Push_FullMethodName] {
			t.Fatalf("the walk opened %v for %s; %s is not among them", streams, p.email, olv1.IngestService_Push_FullMethodName)
		}
		t.Logf("open streams found for %s: %v", p.email, streams)
	}

	for _, p := range []*censusPerson{leaver, sole} {
		if err := w.eng.authr.RemoveMember(w.ctx, w.owner, w.a, p.id); err != nil {
			t.Fatalf("remove %s from A: %v", p.email, err)
		}
	}
	// The engine asks every 5 s; two of its questions and a margin.
	end := time.Now().Add(15 * time.Second)
	for _, p := range []*censusPerson{leaver, sole} {
		for _, o := range opened[p.email] {
			closed := false
			select {
			case <-o.done:
				closed = true
			default:
			}
			if !closed {
				select {
				case <-o.done:
					closed = true
				case <-time.After(time.Until(end)):
					t.Errorf("the removed person %s kept their %s stream open 15 s after the removal", p.email, o.route)
				}
			}
			if closed && o.grpcErr != nil {
				if got := status.Code(*o.grpcErr); got != codes.Unauthenticated {
					t.Errorf("the removed person %s's gRPC stream %s ended with %v, want Unauthenticated", p.email, o.route, *o.grpcErr)
				}
			}
		}
	}
	for _, o := range opened[keeper.email] {
		select {
		case <-o.done:
			t.Errorf("a colleague who was not removed lost their %s stream", o.route)
		default:
		}
	}
}
