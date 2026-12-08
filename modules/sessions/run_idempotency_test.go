// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func postCreateRunWithHeaders(
	t *testing.T,
	m *Module,
	mc api.ModuleContext,
	body map[string]any,
	headers map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal create run request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	m.handleCreateRun(rec, req, mc)
	return rec
}

func decodeRunDTO(t *testing.T, rec *httptest.ResponseRecorder) runDTO {
	t.Helper()
	var dto runDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("unmarshal runDTO (%d %s): %v", rec.Code, rec.Body.String(), err)
	}
	return dto
}

func decodeErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal error body (%d %s): %v", rec.Code, rec.Body.String(), err)
	}
	return env.Error.Code
}

type blockingRunner struct {
	fakeRunner
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.once.Do(func() {
		close(r.entered)
		<-r.release
	})
	return r.fakeRunner.Launch(ctx, spec)
}

func newIdempotencyHarness(t *testing.T, r Runner) (*Module, model.TenantID, string, *testClock) {
	t.Helper()
	m, _, tenant, clk := newRuntimeHarness(t, WithRunner(r), WithCredentialSource(staticCred()))
	m.rt.ProfileAccess = unrestrictedProfileAccess{}
	profileRef := ensureRuntimeTestProfileRef(t, m, tenant)
	return m, tenant, profileRef, clk
}

func TestCreateRunIdempotency(t *testing.T) {
	fr := &fakeRunner{initSID: "sess-idem"}
	m, tenant, profileRef, clk := newIdempotencyHarness(t, fr)
	launchCount := func() int {
		fr.mu.Lock()
		defer fr.mu.Unlock()
		return len(fr.procs)
	}

	t.Run("same key replays original run without spawning a duplicate", func(t *testing.T) {
		before := launchCount()
		mc := callerContext(tenant)
		body := map[string]any{
			"name":                 "launch-once",
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}
		key := "019a1111-1111-7000-8000-000000000001"

		first := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: key})
		if first.Code != http.StatusCreated {
			t.Fatalf("first status = %d %s, want 201", first.Code, first.Body.String())
		}
		if got := first.Header().Get(runIdempotencyReplayedHeader); got != "" {
			t.Fatalf("first %s = %q, want empty", runIdempotencyReplayedHeader, got)
		}
		firstDTO := decodeRunDTO(t, first)

		// Even though the run now holds the requested name, retrying with the same
		// Idempotency-Key and body must replay the original 201 Created response.
		second := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: key})
		if second.Code != http.StatusCreated {
			t.Fatalf("replay status = %d %s, want 201", second.Code, second.Body.String())
		}
		if got := second.Header().Get(runIdempotencyReplayedHeader); got != "true" {
			t.Fatalf("replay %s = %q, want true", runIdempotencyReplayedHeader, got)
		}
		secondDTO := decodeRunDTO(t, second)
		if secondDTO.RunRef != firstDTO.RunRef {
			t.Fatalf("replay run_ref = %q, want %q", secondDTO.RunRef, firstDTO.RunRef)
		}

		if launches := launchCount() - before; launches != 1 {
			t.Fatalf("runner launched %d processes, want 1", launches)
		}
	})

	t.Run("same key with different payload returns 409 idempotency_key_reused", func(t *testing.T) {
		mc := callerContext(tenant)
		key := "019a1111-1111-7000-8000-000000000002"

		first := postCreateRunWithHeaders(t, m, mc, map[string]any{
			"name":                 "first-name",
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}, map[string]string{runIdempotencyHeader: key})
		if first.Code != http.StatusCreated {
			t.Fatalf("first status = %d %s, want 201", first.Code, first.Body.String())
		}

		conflict := postCreateRunWithHeaders(t, m, mc, map[string]any{
			"name":                 "different-name",
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}, map[string]string{runIdempotencyHeader: key})
		if conflict.Code != http.StatusConflict {
			t.Fatalf("conflict status = %d %s, want 409", conflict.Code, conflict.Body.String())
		}
		if code := decodeErrorCode(t, conflict); code != "idempotency_key_reused" {
			t.Fatalf("conflict code = %q, want idempotency_key_reused", code)
		}
	})

	t.Run("scopes key to tenant, actor, and agent identity", func(t *testing.T) {
		key := "019a1111-1111-7000-8000-000000000003"
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}

		userA := callerContext(tenant)
		userB := callerContext(tenant)
		resA := postCreateRunWithHeaders(t, m, userA, body, map[string]string{runIdempotencyHeader: key})
		resB := postCreateRunWithHeaders(t, m, userB, body, map[string]string{runIdempotencyHeader: key})
		if resA.Code != http.StatusCreated || resB.Code != http.StatusCreated {
			t.Fatalf("statuses = (%d, %d), want (201, 201)", resA.Code, resB.Code)
		}
		dtoA := decodeRunDTO(t, resA)
		dtoB := decodeRunDTO(t, resB)
		if dtoA.RunRef == dtoB.RunRef {
			t.Fatalf("different actors received same run_ref %q", dtoA.RunRef)
		}
		if resB.Header().Get(runIdempotencyReplayedHeader) != "" {
			t.Fatalf("second actor response unexpectedly marked replayed")
		}
	})

	t.Run("rejects invalid Idempotency-Key header without creating a run", func(t *testing.T) {
		before := launchCount()
		mc := callerContext(tenant)
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}

		for name, headerVal := range map[string]string{
			"blank":     "   ",
			"too_long":  strings.Repeat("a", runIdempotencyKeyMaxLen+1),
			"has_space": "key with spaces",
		} {
			t.Run(name, func(t *testing.T) {
				rec := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: headerVal})
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d %s, want 400", rec.Code, rec.Body.String())
				}
			})
		}
		if launches := launchCount() - before; launches != 0 {
			t.Fatalf("invalid header still launched %d processes, want 0", launches)
		}
	})

	t.Run("failed launch releases key so subsequent attempt succeeds", func(t *testing.T) {
		fr.failNextLaunch(errors.New("transient spawn failure"))
		mc := callerContext(tenant)
		key := "019a1111-1111-7000-8000-000000000004"
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}

		failed := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: key})
		if failed.Code < 400 {
			t.Fatalf("expected failure on first launch, got %d %s", failed.Code, failed.Body.String())
		}

		fr.failNextLaunch(nil)
		ok := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: key})
		if ok.Code != http.StatusCreated {
			t.Fatalf("retry after failed launch = %d %s, want 201", ok.Code, ok.Body.String())
		}
		if ok.Header().Get(runIdempotencyReplayedHeader) != "" {
			t.Fatalf("fresh launch after prior failure must not be marked replayed")
		}
	})

	t.Run("entry expires after bounded TTL", func(t *testing.T) {
		mc := callerContext(tenant)
		key := "019a1111-1111-7000-8000-000000000005"
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}

		first := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: key})
		if first.Code != http.StatusCreated {
			t.Fatalf("first = %d %s, want 201", first.Code, first.Body.String())
		}
		firstDTO := decodeRunDTO(t, first)

		clk.advance(runIdempotencyTTL + time.Second)

		afterTTL := postCreateRunWithHeaders(t, m, mc, body, map[string]string{runIdempotencyHeader: key})
		if afterTTL.Code != http.StatusCreated {
			t.Fatalf("after TTL = %d %s, want 201", afterTTL.Code, afterTTL.Body.String())
		}
		if afterTTL.Header().Get(runIdempotencyReplayedHeader) != "" {
			t.Fatalf("launch after TTL must not be marked replayed")
		}
		afterDTO := decodeRunDTO(t, afterTTL)
		if afterDTO.RunRef == firstDTO.RunRef {
			t.Fatalf("launch after TTL unexpectedly reused %q", firstDTO.RunRef)
		}
	})

	t.Run("concurrent retry waits for in-flight launch and replays one run", func(t *testing.T) {
		br := &blockingRunner{
			fakeRunner: fakeRunner{initSID: "sess-idem-inflight"},
			entered:    make(chan struct{}),
			release:    make(chan struct{}),
		}
		bm, bTenant, bProfileRef, _ := newIdempotencyHarness(t, br)
		mc := callerContext(bTenant)
		key := "019a1111-1111-7000-8000-000000000006"
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": bProfileRef,
		}

		var rec1, rec2 *httptest.ResponseRecorder
		done1 := make(chan struct{})
		done2 := make(chan struct{})
		go func() {
			defer close(done1)
			rec1 = postCreateRunWithHeaders(t, bm, mc, body, map[string]string{runIdempotencyHeader: key})
		}()
		select {
		case <-br.entered:
		case <-done1:
			t.Fatalf("first launch returned before runner Launch: %d %s", rec1.Code, rec1.Body.String())
		}
		go func() {
			defer close(done2)
			rec2 = postCreateRunWithHeaders(t, bm, mc, body, map[string]string{runIdempotencyHeader: key})
		}()
		// Give the second request time to enter the ledger wait before releasing the first.
		time.Sleep(25 * time.Millisecond)
		close(br.release)
		<-done1
		<-done2

		if rec1.Code != http.StatusCreated || rec2.Code != http.StatusCreated {
			t.Fatalf("statuses = (%d, %d), want (201, 201)", rec1.Code, rec2.Code)
		}
		dto1 := decodeRunDTO(t, rec1)
		dto2 := decodeRunDTO(t, rec2)
		if dto1.RunRef != dto2.RunRef {
			t.Fatalf("concurrent requests produced distinct runs %q and %q", dto1.RunRef, dto2.RunRef)
		}
		if rec2.Header().Get(runIdempotencyReplayedHeader) != "true" {
			t.Fatalf("waiting duplicate %s = %q, want true", runIdempotencyReplayedHeader, rec2.Header().Get(runIdempotencyReplayedHeader))
		}
		br.mu.Lock()
		launches := len(br.procs)
		br.mu.Unlock()
		if launches != 1 {
			t.Fatalf("concurrent duplicate spawned %d processes, want 1", launches)
		}
	})

	t.Run("omitting Idempotency-Key preserves distinct run creation", func(t *testing.T) {
		mc := callerContext(tenant)
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}

		r1 := postCreateRunWithHeaders(t, m, mc, body, nil)
		r2 := postCreateRunWithHeaders(t, m, mc, body, nil)
		if r1.Code != http.StatusCreated || r2.Code != http.StatusCreated {
			t.Fatalf("statuses = (%d, %d), want (201, 201)", r1.Code, r2.Code)
		}
		if decodeRunDTO(t, r1).RunRef == decodeRunDTO(t, r2).RunRef {
			t.Fatalf("requests without Idempotency-Key unexpectedly collapsed into one run")
		}
	})

	t.Run("absent Idempotency-Key does not interact with scoped agent identity", func(t *testing.T) {
		key := "019a1111-1111-7000-8000-000000000007"
		body := map[string]any{
			"transport":            "stream-json",
			"isolation":            "native",
			"provider_profile_ref": profileRef,
		}
		uid := model.NewID()
		human := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{UserID: uid}}
		asAgent := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{UserID: uid, AgentIdentity: "agent-a"}}

		r1 := postCreateRunWithHeaders(t, m, human, body, map[string]string{runIdempotencyHeader: key})
		r2 := postCreateRunWithHeaders(t, m, asAgent, body, map[string]string{runIdempotencyHeader: key})
		if r1.Code != http.StatusCreated || r2.Code != http.StatusCreated {
			t.Fatalf("statuses = (%d, %d), want (201, 201)", r1.Code, r2.Code)
		}
		if decodeRunDTO(t, r1).RunRef == decodeRunDTO(t, r2).RunRef {
			t.Fatalf("human and delegated-agent launches collided on the same key")
		}
	})
}
