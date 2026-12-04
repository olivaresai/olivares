// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestListRuns_ArchivedIsAStoreFilter drives GET /runs?archived= over more rows than
// one page. Settings › Archive lists every archived session: the archived runs are
// the OLDEST, so a filter applied after the recency page would lose them. The answer
// is the narrowed query alone (no pinned run rides along), stays inside the tenant,
// and a value that is neither true nor false is refused.
func TestListRuns_ArchivedIsAStoreFilter(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	other := h.createOrg(admin, "other")

	const newer = 150 // more than the default page of 100, all newer than the archived runs
	archivedAt := model.NewTimestamp(m.now().Add(-time.Hour)).String()
	seed := func(sc store.Scope, ref string, archived bool) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec := model.Record{
			colRunRef: ref, colTransport: "stream-json", colPermissionMode: "default",
			colIsolation: "native", colState: stateStopped, colLastEventSeq: int64(0),
		}
		if archived {
			rec[colRunArchivedAt] = archivedAt
		}
		_, err = repo.Create(context.Background(), rec)
		return err
	}
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		for _, ref := range []string{"run-archived-1", "run-archived-2"} {
			if err := seed(sc, ref, true); err != nil {
				return err
			}
		}
		if err := seed(sc, "run-pinned", false); err != nil {
			return err
		}
		for i := 0; i < newer; i++ {
			if err := seed(sc, fmt.Sprintf("run-new-%03d", i), false); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Data.Mutate(context.Background(), other, func(sc store.Scope) error {
		return seed(sc, "run-other-archived", true)
	}); err != nil {
		t.Fatal(err)
	}
	// An old pinned run outside the page: the plain list carries it, an archived list must not.
	if r := h.do("POST", "/v1/m/sessions/runs/run-pinned/pin", admin, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("pin = %d %s", r.code, r.raw)
	}

	list := func(query string, in model.TenantID) (int, []string) {
		t.Helper()
		r := h.do("GET", "/v1/m/sessions/runs?"+query, admin, tenantHdr(in))
		var got []string
		items, _ := r.body["items"].([]any)
		for _, it := range items {
			row, _ := it.(map[string]any)
			ref, _ := row["run_ref"].(string)
			got = append(got, ref)
		}
		sort.Strings(got)
		return r.code, got
	}

	if code, got := list("archived=true", tenant); code != http.StatusOK || strings.Join(got, ",") != "run-archived-1,run-archived-2" {
		t.Errorf("archived=true = %d %v, want the two archived runs although %d newer rows exist", code, got, newer)
	}
	if code, got := list("archived=true&pagination=cursor", tenant); code != http.StatusOK || strings.Join(got, ",") != "run-archived-1,run-archived-2" {
		t.Errorf("archived=true in cursor mode = %d %v, want the two archived runs", code, got)
	}
	if code, got := list("archived=false&limit=1000", tenant); code != http.StatusOK || len(got) != newer+1 {
		t.Errorf("archived=false = %d, %d rows, want %d unarchived runs", code, len(got), newer+1)
	} else {
		for _, ref := range got {
			if strings.HasPrefix(ref, "run-archived") {
				t.Errorf("archived=false lists %s", ref)
			}
		}
	}
	// Each tenant answers for its own archive.
	if code, got := list("archived=true", other); code != http.StatusOK || strings.Join(got, ",") != "run-other-archived" {
		t.Errorf("archived=true in the other tenant = %d %v, want [run-other-archived]", code, got)
	}
	// The plain list is unchanged: archived rows stay in it, and the pinned run is added.
	if code, got := list("limit=1000", tenant); code != http.StatusOK || len(got) != newer+3 {
		t.Errorf("plain list = %d, %d rows, want every run (%d)", code, len(got), newer+3)
	}
	for _, bad := range []string{"yes", "1", "TRUE"} {
		if code, _ := list("archived="+bad, tenant); code != http.StatusBadRequest {
			t.Errorf("archived=%s = %d, want 400", bad, code)
		}
	}
}
