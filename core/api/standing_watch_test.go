// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const standwatchRead auth.Permission = "standwatch:stream:read"

// standwatchModule mounts one route that holds its connection open, as every stream of the
// product does: it says it is connected, then waits on its request's context and records why
// that context ended.
type standwatchModule struct {
	mu    sync.Mutex
	ended []error
}

func (*standwatchModule) APINamespace() string           { return "standwatch" }
func (*standwatchModule) Permissions() []auth.Permission { return []auth.Permission{standwatchRead} }

func (m *standwatchModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/stream", standwatchRead, func(w http.ResponseWriter, r *http.Request, _ api.ModuleContext) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": connected\n\n")
		http.NewResponseController(w).Flush()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				m.mu.Lock()
				m.ended = append(m.ended, context.Cause(r.Context()))
				m.mu.Unlock()
				return
			case <-tick.C:
				if _, err := io.WriteString(w, "event: tick\ndata: {}\n\n"); err != nil {
					return
				}
				http.NewResponseController(w).Flush()
			}
		}
	})
}

func (m *standwatchModule) causes() []error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]error(nil), m.ended...)
}

// openStandwatch opens the stream as token in tenant and returns a channel that closes when
// the stream ends, after a tick frame was read.
func openStandwatch(t *testing.T, ts *httptest.Server, token string, tenant model.TenantID) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/standwatch/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("open the stream = %d %s", res.StatusCode, body)
	}
	r := bufio.NewReader(res.Body)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("the stream ended before its first frame: %v", err)
		}
		if line == "event: tick\n" {
			break
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, r)
	}()
	return done
}

func standwatchHarness(t *testing.T, engine store.Engine, mod *standwatchModule) (*harness, *httptest.Server) {
	t.Helper()
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{open: consentStoreOpener(engine)}, func(o *api.Options) {
		o.Modules = append(o.Modules, mod)
	})
	ts := httptest.NewServer(h.srv.Handler())
	t.Cleanup(ts.Close)
	return h, ts
}

func endsWithin(done <-chan struct{}, bound time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(bound):
		return false
	}
}

// A person removed from an organization stops receiving on every connection they opened in
// it before the removal, whether or not they still belong to another organization, and the
// connection ends because their access was lost. A person who was not removed keeps theirs,
// and so does a person removed from another organization than the one the stream is in.
func TestARemovedPersonsOpenStreamEnds(t *testing.T) {
	t.Cleanup(api.SetStandingTimingForTest(50*time.Millisecond, time.Hour))
	for _, engine := range consentEngines {
		t.Run(string(engine), func(t *testing.T) {
			mod := &standwatchModule{}
			h, ts := standwatchHarness(t, engine, mod)
			admin := h.adminLogin()
			tA := h.createOrg(admin, "stand-a")
			tB := h.createOrg(admin, "stand-b")
			remove := func(t *testing.T, v model.ID, tenant model.TenantID) {
				t.Helper()
				if r := h.do("DELETE", "/v1/members/"+v.String(), admin, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
					t.Fatalf("DELETE member = %d %s, want 204", r.code, r.raw)
				}
			}
			lost := func(t *testing.T, done <-chan struct{}, before int) {
				t.Helper()
				if !endsWithin(done, 5*time.Second) {
					t.Fatal("the removed person's open stream still delivered 5s after the removal")
				}
				causes := mod.causes()
				if len(causes) <= before || !errors.Is(causes[len(causes)-1], api.ErrStandingLostForTest) {
					t.Fatalf("the stream ended with %v, want the person's access lost", causes)
				}
			}

			t.Run("sole", func(t *testing.T) {
				v, sess := h.sharedAccount(admin, "sole@stand.example", tA)
				done := openStandwatch(t, ts, sess, tA)
				before := len(mod.causes())
				remove(t, v, tA)
				lost(t, done, before)
			})
			t.Run("also-in-another", func(t *testing.T) {
				v, sess := h.sharedAccount(admin, "shared@stand.example", tA, tB)
				inA := openStandwatch(t, ts, sess, tA)
				inB := openStandwatch(t, ts, sess, tB)
				before := len(mod.causes())
				remove(t, v, tA)
				lost(t, inA, before)
				if endsWithin(inB, 20*50*time.Millisecond) {
					t.Fatalf("removed from one organization, the person lost their stream in the other: %v", mod.causes())
				}
			})
			t.Run("not-removed", func(t *testing.T) {
				_, keeper := h.sharedAccount(admin, "keeper@stand.example", tA, tB)
				w, leaver := h.sharedAccount(admin, "leaver@stand.example", tA)
				kept := openStandwatch(t, ts, keeper, tA)
				left := openStandwatch(t, ts, leaver, tA)
				before := len(mod.causes())
				remove(t, w, tA)
				lost(t, left, before)
				if endsWithin(kept, 20*50*time.Millisecond) {
					t.Fatalf("a person who was not removed lost their stream: %v", mod.causes())
				}
			})
			t.Run("step-up", func(t *testing.T) {
				v, sess := h.sharedAccount(admin, "stepup@stand.example", tA, tB)
				inA := openStandwatch(t, ts, sess, tA)
				inB := openStandwatch(t, ts, sess, tB)
				// Stepping up bumps the session's version in place while the token stays valid:
				// open streams must survive the rechecks that follow.
				h.elevate(sess)
				if r := h.do("GET", "/v1/auth/whoami", sess, nil, tenantHdr(tA)); r.code != http.StatusOK {
					t.Fatalf("whoami after step-up = %d %s, want 200", r.code, r.raw)
				}
				if endsWithin(inA, 20*50*time.Millisecond) {
					t.Fatalf("stepping up a valid person's session ended their open stream in A: %v", mod.causes())
				}
				if endsWithin(inB, 5*50*time.Millisecond) {
					t.Fatalf("stepping up a valid person's session ended their open stream in B: %v", mod.causes())
				}
				// Removing the stepped-up person from A still ends their open stream in A promptly,
				// while their stream in B stays open.
				before := len(mod.causes())
				remove(t, v, tA)
				lost(t, inA, before)
				if endsWithin(inB, 20*50*time.Millisecond) {
					t.Fatalf("removed from A after step-up, the person lost their stream in B: %v", mod.causes())
				}
			})
		})
	}
}

// A store that cannot answer proves nothing: the stream stays open while its person's
// standing cannot be read, and ends only once it stayed unproven for the grace. Standing
// read again before the grace keeps the stream.
func TestAStandingThatCannotBeReadEndsOnlyAfterTheGrace(t *testing.T) {
	t.Cleanup(api.SetStandingTimingForTest(50*time.Millisecond, 1500*time.Millisecond))
	mod := &standwatchModule{}
	h, ts := standwatchHarness(t, store.EngineSQLite, mod)
	admin := h.adminLogin()
	tA := h.createOrg(admin, "outage-a")
	_, sess := h.sharedAccount(admin, "outage@stand.example", tA)

	var mu sync.Mutex
	down := false
	setDown := func(v bool) {
		mu.Lock()
		down = v
		mu.Unlock()
	}
	isDown := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return down
	}
	outage := fmt.Errorf("%w: the database does not answer", store.ErrStoreUnavailable)
	h.srv.SetStandingStoreForTest(
		func(ctx context.Context, ref auth.PrincipalRef, tenant model.TenantID) (auth.Principal, error) {
			if isDown() {
				return auth.Principal{}, fmt.Errorf("%w: %w", auth.ErrPrincipalEvidenceUnavailable, outage)
			}
			return h.authr.ResolvePrincipalScope(ctx, ref, tenant)
		},
		func(ctx context.Context, token string) (auth.Principal, error) {
			if isDown() {
				return auth.Principal{}, outage
			}
			return h.authr.Authenticate(ctx, token)
		},
	)

	// An outage shorter than the grace: the stream stays.
	done := openStandwatch(t, ts, sess, tA)
	setDown(true)
	time.Sleep(900 * time.Millisecond)
	setDown(false)
	if endsWithin(done, 1200*time.Millisecond) {
		t.Fatalf("a store outage shorter than the grace ended the stream: %v", mod.causes())
	}

	// An outage that lasts: the stream ends, as unproven, never as a loss.
	setDown(true)
	if !endsWithin(done, 5*time.Second) {
		t.Fatal("standing unproven past the grace did not end the stream")
	}
	causes := mod.causes()
	if len(causes) == 0 || !errors.Is(causes[len(causes)-1], api.ErrStandingUnverifiedForTest) {
		t.Fatalf("the stream ended with %v, want standing unverified", causes)
	}
}

// A non-loss ResolvePrincipalScope error is not swallowed when Authenticate succeeds:
// standing stays unproven until ResolvePrincipalScope answers again, and ends with
// ErrStandingUnverified once the grace elapses.
func TestAStandingResolveErrorIsNotSwallowedWhenAuthenticateSucceeds(t *testing.T) {
	t.Cleanup(api.SetStandingTimingForTest(50*time.Millisecond, 1200*time.Millisecond))
	mod := &standwatchModule{}
	h, ts := standwatchHarness(t, store.EngineSQLite, mod)
	admin := h.adminLogin()
	tA := h.createOrg(admin, "resolve-outage-a")
	_, sess := h.sharedAccount(admin, "resolve-outage@stand.example", tA)

	var mu sync.Mutex
	down := false
	setDown := func(v bool) {
		mu.Lock()
		down = v
		mu.Unlock()
	}
	isDown := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return down
	}
	outage := fmt.Errorf("%w: directory epoch read failed", store.ErrStoreUnavailable)
	h.srv.SetStandingStoreForTest(
		func(ctx context.Context, ref auth.PrincipalRef, tenant model.TenantID) (auth.Principal, error) {
			if isDown() {
				return auth.Principal{}, fmt.Errorf("%w: %w", auth.ErrPrincipalEvidenceUnavailable, outage)
			}
			return h.authr.ResolvePrincipalScope(ctx, ref, tenant)
		},
		func(ctx context.Context, token string) (auth.Principal, error) {
			return h.authr.Authenticate(ctx, token)
		},
	)

	done := openStandwatch(t, ts, sess, tA)
	setDown(true)
	time.Sleep(600 * time.Millisecond)
	setDown(false)
	if endsWithin(done, 800*time.Millisecond) {
		t.Fatalf("a transient resolve outage shorter than the grace ended the stream: %v", mod.causes())
	}

	setDown(true)
	if !endsWithin(done, 5*time.Second) {
		t.Fatal("a sustained resolve error was swallowed when Authenticate succeeded")
	}
	causes := mod.causes()
	if len(causes) == 0 || !errors.Is(causes[len(causes)-1], api.ErrStandingUnverifiedForTest) {
		t.Fatalf("the stream ended with %v, want standing unverified", causes)
	}
}

// fakeIngestStream is a client stream whose client keeps sending, as a collector does.
type fakeIngestStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *fakeIngestStream) Context() context.Context { return s.ctx }
func (s *fakeIngestStream) RecvMsg(any) error {
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-time.After(10 * time.Millisecond):
		return nil
	}
}
func (s *fakeIngestStream) SendMsg(any) error            { return nil }
func (s *fakeIngestStream) SetHeader(metadata.MD) error  { return nil }
func (s *fakeIngestStream) SendHeader(metadata.MD) error { return nil }
func (s *fakeIngestStream) SetTrailer(metadata.MD)       {}

// A gRPC stream is watched as a REST one is: a person removed from the organization its
// messages name has their next message refused, and the call ends Unauthenticated, even
// when they still belong to another organization. A person who was not removed keeps it.
func TestARemovedPersonsGRPCStreamEnds(t *testing.T) {
	t.Cleanup(api.SetStandingTimingForTest(50*time.Millisecond, time.Hour))
	for _, engine := range consentEngines {
		t.Run(string(engine), func(t *testing.T) {
			h, _ := standwatchHarness(t, engine, &standwatchModule{})
			admin := h.adminLogin()
			tA := h.createOrg(admin, "grpc-a")
			tB := h.createOrg(admin, "grpc-b")
			intercept := h.srv.GRPCStreamAuthInterceptorForTest()
			push := func(token string, tenant model.TenantID) <-chan error {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				t.Cleanup(cancel)
				ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+token))
				out := make(chan error, 1)
				go func() {
					out <- intercept(nil, &fakeIngestStream{ctx: ctx}, &grpc.StreamServerInfo{FullMethod: "/olivares.v1.IngestService/Push"},
						func(_ any, ss grpc.ServerStream) error {
							api.NoteStandingTenantForTest(ss.Context(), tenant)
							for {
								if err := ss.RecvMsg(nil); err != nil {
									return err
								}
							}
						})
				}()
				return out
			}
			for _, tc := range []struct {
				name    string
				tenants []model.TenantID
			}{{"sole", []model.TenantID{tA}}, {"also-in-another", []model.TenantID{tA, tB}}} {
				t.Run(tc.name, func(t *testing.T) {
					v, sess := h.sharedAccount(admin, tc.name+"@grpc.example", tc.tenants...)
					_, keeper := h.sharedAccount(admin, tc.name+"-keeper@grpc.example", tc.tenants...)
					removed, kept := push(sess, tA), push(keeper, tA)
					time.Sleep(200 * time.Millisecond)
					if r := h.do("DELETE", "/v1/members/"+v.String(), admin, nil, tenantHdr(tA)); r.code != http.StatusNoContent {
						t.Fatalf("DELETE member = %d %s, want 204", r.code, r.raw)
					}
					select {
					case err := <-removed:
						if status.Code(err) != codes.Unauthenticated {
							t.Fatalf("the removed person's stream ended with %v, want Unauthenticated", err)
						}
					case <-time.After(5 * time.Second):
						t.Fatal("the removed person's gRPC stream was still accepted 5s after the removal")
					}
					select {
					case err := <-kept:
						t.Fatalf("a person who was not removed lost their gRPC stream: %v", err)
					case <-time.After(20 * 50 * time.Millisecond):
					}
				})
			}
		})
	}
}
