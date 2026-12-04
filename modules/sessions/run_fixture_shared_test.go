// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Fixtures the tests of every build share, moved unchanged out of the test files of capabilities
// a build without them does not carry (templateapply_test.go, runtime_work_test.go,
// runtime_usage_read_test.go, runtime_work_credential_test.go). The template seeders write the
// template table every build registers; whether a launch may use a template is the build's answer.

func statusOf(err error) int {
	var re *runErr
	if errors.As(err, &re) {
		return re.status
	}
	return 0
}

// fakeTimer is the controllable one-shot behind the duration ceiling. The timer is a
// seam of its own because a fake CLOCK with a real time.AfterFunc measures the host:
// the test would advance an hour and then wait an hour.
type fakeTimer struct {
	mu      sync.Mutex
	fire    func()
	stopped bool
	d       time.Duration
}

func (f *fakeTimer) Stop() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = true
	return true
}

func (f *fakeTimer) trigger() {
	f.mu.Lock()
	fn, stopped := f.fire, f.stopped
	f.mu.Unlock()
	if fn != nil && !stopped {
		fn()
	}
}

func mutateRunForWorkTest(
	m *Module,
	tenant model.TenantID,
	runRef string,
	mutate func(model.Record),
) error {
	ctx := context.Background()
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		mutate(rec)
		_, err = repo.Update(ctx, rec)
		return err
	})
}

// finalizeWaitBudget is how long the helpers below wait for a run to finalize.
//
// ⛔ IT IS A SAFETY NET, NOT A BUDGET, and the difference was measured. Between the process
// dying and `finalizedCh` being closed there are THREE trips to the store —`revokeLiveRuntimeCredentials`,
// `OwnerDied` and `transition` (runtime_bridge.go:253, :273, :279)—, so this deadline does not wait
// for a cheap signal: it waits for database work.
//
// Measured on 2026-08-24 on `TestLaunchForWorkReplaySurvivesStoreReopen`, which exercises this
// path, with the tree verified identical to `origin/main`:
//
//	without -race   20 runs   0.72-1.00 s   mean 0.83 s
//	with -race      10 runs   9.54-11.36 s   mean 10.40 s      ->  factor 12.5x
//
// The factor is ABOVE the top of the repository's per-package calibration
// (1.52-11.27x), so extrapolating from it fell short. With a fixed 3 s, a finalization that
// costs ~240 ms without `-race` reaches the deadline with `-race`: the margin was not comfortable, it was the edge.
// Hence the isolated occurrence of "did not finalize" under `-race` and none without it.
//
// It is declared as a variable so that a test can SHRINK it and demonstrate that the deadline is what
// cuts —see TestTheFinalizeWaitIsABackstopAndNotABudget—. Nobody should raise it to "fix" a
// red: raising it turns a noisy red into a long wait that ends up in the same place.
var finalizeWaitBudget = 3 * time.Second

// waitWorkRuntimeFinalized reports WHETHER the run finalized within the deadline, without killing the caller.
// It is separate from finishWorkRuntimeRun because a `t.Fatalf` cannot be observed: to prove
// that the deadline is what cuts, a path that RETURNS the verdict is needed.
func waitWorkRuntimeFinalized(lr *liveRun, budget time.Duration) bool {
	select {
	case <-lr.finalizedCh:
		return true
	case <-time.After(budget):
		return false
	}
}

// seedUsageRuns stores one run per record, filling the columns every run row needs.
func seedUsageRuns(t *testing.T, h *harness, tenant model.TenantID, recs []model.Record) {
	t.Helper()
	if err := h.m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for i, rec := range recs {
			row := model.Record{
				colRunRef: fmt.Sprintf("run-usage-%04d", i), colTransport: "stream-json", colPermissionMode: "default",
				colIsolation: "native", colState: stateStopped, colLastEventSeq: int64(0),
			}
			for k, v := range rec {
				row[k] = v
			}
			if _, err := repo.Create(context.Background(), row); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// usageOfOthersLicensed is the seam under a license that covers usage of others (Engineer or Business).
func usageOfOthersLicensed() error { return nil }

// costOfOthersLicensed is the seam under a license that covers the cost of other people's
// usage (Business, EDITIONS.md O2).
func costOfOthersLicensed() error { return nil }

type workSessionCredentialSpy struct {
	mu sync.Mutex

	mintCredential WorkSessionCredential
	mintErr        error
	renewedUntil   time.Time
	renewErr       error
	revokeErrs     []error

	mintRequests   []WorkSessionCredentialRequest
	renewIDs       []model.ID
	renewRequests  []WorkSessionCredentialRequest
	revokeIDs      []model.ID
	revokeRequests []WorkSessionCredentialRequest
}

func (s *workSessionCredentialSpy) Mint(
	_ context.Context,
	req WorkSessionCredentialRequest,
) (WorkSessionCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mintRequests = append(s.mintRequests, req)
	if s.mintErr != nil {
		return WorkSessionCredential{}, s.mintErr
	}
	cred := s.mintCredential
	if cred.Tenant.IsZero() {
		cred.Tenant = req.Tenant
	}
	if cred.SessionRef == "" {
		cred.SessionRef = req.SessionRef
	}
	if cred.RunRef == "" {
		cred.RunRef = req.RunRef
	}
	if cred.AgentRef == "" {
		cred.AgentRef = req.AgentRef
	}
	if cred.ClaimFence == 0 {
		cred.ClaimFence = req.ClaimFence
	}
	return cred, nil
}

func (s *workSessionCredentialSpy) Renew(
	_ context.Context,
	id model.ID,
	req WorkSessionCredentialRequest,
) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renewIDs = append(s.renewIDs, id)
	s.renewRequests = append(s.renewRequests, req)
	return s.renewedUntil, s.renewErr
}

func (s *workSessionCredentialSpy) Revoke(
	_ context.Context,
	id model.ID,
	req WorkSessionCredentialRequest,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeIDs = append(s.revokeIDs, id)
	s.revokeRequests = append(s.revokeRequests, req)
	if len(s.revokeErrs) == 0 {
		return nil
	}
	err := s.revokeErrs[0]
	s.revokeErrs = s.revokeErrs[1:]
	return err
}

func (s *workSessionCredentialSpy) snapshot() workSessionCredentialSpy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return workSessionCredentialSpy{
		mintRequests:   append([]WorkSessionCredentialRequest(nil), s.mintRequests...),
		renewIDs:       append([]model.ID(nil), s.renewIDs...),
		renewRequests:  append([]WorkSessionCredentialRequest(nil), s.renewRequests...),
		revokeIDs:      append([]model.ID(nil), s.revokeIDs...),
		revokeRequests: append([]WorkSessionCredentialRequest(nil), s.revokeRequests...),
	}
}

// seedTemplate writes one template row directly and returns its id.
func seedTemplate(t *testing.T, m *Module, tenant model.TenantID, name string, body tplBody) string {
	t.Helper()
	ctx := context.Background()
	var id string
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{
			colTplName:        name,
			colTplDescription: "seeded by test",
			colTplAuthor:      "test",
			colTplBuiltin:     false,
			colTplBody:        string(raw),
		})
		if err != nil {
			return err
		}
		id = rec.String(model.ColID)
		return nil
	})
	if err != nil {
		t.Fatalf("seedTemplate(%q): %v", name, err)
	}
	return id
}

// archiveTemplate soft-deletes a template so a launch naming it must refuse.
func archiveTemplate(t *testing.T, m *Module, tenant model.TenantID, id string) { //nolint:unused // used by modules/sessions/templateapply_test.go (//go:build enterprise)
	t.Helper()
	ctx := context.Background()
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(id))
		if err != nil {
			return err
		}
		rec[colTplArchivedAt] = m.clock.Now().String()
		_, err = repo.Update(ctx, rec)
		return err
	})
	if err != nil {
		t.Fatalf("archiveTemplate: %v", err)
	}
}

// retermTemplate rewrites a stored template's body (used to prove a resume re-resolves
// the CURRENT terms rather than the ones the run was born with).
func retermTemplate(t *testing.T, m *Module, tenant model.TenantID, id string, body tplBody) { //nolint:unused // used by modules/sessions/templateapply_test.go (//go:build enterprise)
	t.Helper()
	ctx := context.Background()
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(id))
		if err != nil {
			return err
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rec[colTplBody] = string(raw)
		_, err = repo.Update(ctx, rec)
		return err
	})
	if err != nil {
		t.Fatalf("retermTemplate: %v", err)
	}
}
