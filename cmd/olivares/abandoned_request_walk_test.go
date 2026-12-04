// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
)

// named503s names the 503s the walk meets and does not judge: a probe's own answer, and
// the answer three modules' own mappers give an error of their own reads. Each is to be
// taught 408 where it is mapped, as the shared module mapper was; until then they are
// named here, by answer and place, so that any other answer, and any of these anywhere
// else, still fails. What is not established: whether, on some route, one of them is
// also the closed answer of a decision read (gitpublish answers authority_unavailable for
// its own authority port too).
var named503s = []struct{ under, answer, why string }{
	{"/readyz", `"store":"down"`, "a probe its prober gave up on is the readiness signal itself"},
	{"/pod-readyz", `"store":"down"`, "a probe its prober gave up on is the readiness signal itself"},
	{"/v1/m/gitpublish/", `"authority_unavailable"`, "gitpublish answers every store error of its own reads this way (errors.go storeError)"},
	{"/v1/m/skills/", `"skills_unavailable"`, "skills answers every error it does not know this way (catalog.go operationError)"},
	{"/v1/m/sessions/", `"observation_unavailable"`, "the work plane answers a store error of its own reads as unknown, not as a refusal"},
}

// , the rule on every route. An administrator who holds every right reads each GET
// route of the whole engine, once to the end and once for each read of the request's
// context after which the caller can leave. No route may answer the abandoned request 401,
// 403 or 503 when the whole request was not answered so: that answer says "signed out",
// "not allowed" or "unavailable" about a decision the caller did not wait for. A route
// added later is walked without being named here, so a new path that maps a canceled
// context to one of the three fails this test.
//
// What it does not reach, stated: the other methods (a write is not repeated a hundred
// times against one engine), and a route whose whole request is itself answered 401, 403
// or 503 here (counted in the log line below).
func TestNoRouteAnswersAnAbandonedRequestAsSignedOutRefusedOrUnavailable(t *testing.T) {
	h := newHarness(t)
	routes, ok := h.h.(chi.Routes)
	if !ok {
		t.Fatal("the engine's handler does not expose its registered routes")
	}
	var patterns []string
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet {
			patterns = append(patterns, route)
		}
		return nil
	}); err != nil {
		t.Fatalf("walking the router: %v", err)
	}
	sort.Strings(patterns)
	if len(patterns) < 100 {
		t.Fatalf("the router walk found %d GET routes; this test would pass on almost nothing", len(patterns))
	}

	// serve answers one request; a caller still waiting after patience leaves then, which
	// is how an event stream ends.
	serve := func(ctx *authtest.Leaving, path string, patience time.Duration) (code int, body string) {
		defer ctx.Close()
		stop := time.AfterFunc(patience, ctx.Close)
		defer stop.Stop()
		req := httptest.NewRequest(http.MethodGet, path, bytes.NewReader(nil)).WithContext(ctx)
		req.RemoteAddr = "10.0.0.1:4321"
		req.Header.Set("Authorization", "Bearer "+h.adminToken)
		req.Header.Set("X-Olivares-Tenant", h.tenantA)
		rec := httptest.NewRecorder()
		defer func() {
			if p := recover(); p != nil && p != http.ErrAbortHandler {
				panic(p)
			}
			code, body = rec.Code, strings.TrimSpace(rec.Body.String())
		}()
		h.h.ServeHTTP(rec, req)
		return
	}

	const everyPoint = 400 // a longer request is walked at every point up to here, then in strides
	var failures []string
	abandoned, internal, closedWhole, strided, named := 0, 0, 0, 0, 0
	for _, pattern := range patterns {
		path := strings.ReplaceAll(routeParam.ReplaceAllString(pattern, model.NewID().String()), "*", "x")
		stays := authtest.Staying(context.Background())
		began := time.Now()
		whole, _ := serve(stays, path, 2*time.Second)
		patience := 5 * time.Second
		if time.Since(began) >= 2*time.Second {
			patience = 50 * time.Millisecond // a stream: its decision is long made by then
		}
		if whole == http.StatusUnauthorized || whole == http.StatusForbidden || whole == http.StatusServiceUnavailable {
			closedWhole++
		}
		total := stays.Reads()
		stride := int64(1)
		if total > everyPoint {
			stride = (total-everyPoint)/everyPoint + 1
			strided++
		}
		seen := map[int]bool{}
		for limit := int64(0); limit < total; {
			code, body := serve(authtest.NewLeaving(context.Background(), limit), path, patience)
			switch code {
			case http.StatusRequestTimeout:
				abandoned++
			case http.StatusInternalServerError:
				if whole != code {
					internal++ // measured, not judged here: a handler's own read, not a decision
				}
			case http.StatusUnauthorized, http.StatusForbidden, http.StatusServiceUnavailable:
				if code == http.StatusServiceUnavailable && slices.ContainsFunc(named503s, func(n struct{ under, answer, why string }) bool {
					return strings.HasPrefix(pattern, n.under) && strings.Contains(body, n.answer)
				}) {
					named++
					break
				}
				if code != whole && !seen[code] {
					seen[code] = true
					failures = append(failures, fmt.Sprintf("GET %s: caller left after %d of %d reads: %d %s (whole request: %d)",
						pattern, limit, total, code, body, whole))
				}
			}
			if limit < everyPoint {
				limit++
			} else {
				limit += stride
			}
		}
	}
	t.Logf("%d GET routes walked; %d abandoned requests answered 408, %d answered 500 and %d a 503 named in named503s; %d routes answer 401, 403 or 503 to the whole request; %d walked in strides past %d reads",
		len(patterns), abandoned, internal, named, closedWhole, strided, everyPoint)
	if abandoned == 0 {
		t.Error("no abandoned request was answered 408 request_abandoned on any route")
	}
	if len(failures) > 0 {
		t.Errorf("%d answers say signed out, refused or unavailable about a request its caller abandoned:\n%s",
			len(failures), strings.Join(failures, "\n"))
	}
}
