// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// recordTap is the engine's authorization recorder, in front of the one governance keeps
// the history with: it holds a copy of every record the engine hands over to be kept.
type recordTap struct {
	mu      sync.Mutex
	next    api.AuthorizationDecisionRecorder
	records []auth.AuthorizationRecord
}

func (r *recordTap) RecordAuthorization(ctx context.Context, record auth.AuthorizationRecord) error {
	r.mu.Lock()
	r.records = append(r.records, record)
	r.mu.Unlock()
	if r.next == nil {
		return nil
	}
	return r.next.RecordAuthorization(ctx, record)
}

// tapRecords makes tap the server's authorization recorder, in front of governance's.
func tapRecords(tap *recordTap) func(*api.Options) {
	return func(o *api.Options) {
		for _, m := range o.Modules {
			if rec, ok := m.(api.AuthorizationDecisionRecorder); ok {
				tap.next = rec
			}
		}
		o.AuthorizationRecorder = tap
	}
}

// during is what the requests call makes are recorded with, once what they leave to keep
// after their answer is kept too.
func (r *recordTap) during(t *testing.T, srv *api.Server, call func()) []auth.AuthorizationRecord {
	t.Helper()
	srv.WaitRecordedAfterAnswer(t.Context())
	r.mu.Lock()
	r.records = nil
	r.mu.Unlock()
	call()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	srv.WaitRecordedAfterAnswer(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.records)
}

// An attempt on a folder the caller may not see is answered exactly as one on a reference
// never issued, and stays in the authorization history as the refusal it is: a refusal that
// names the person and the folder, of the folder's read and, on a write, of the write, as it
// was recorded before such a folder was answered as unknown. An attempt on a reference never
// issued leaves what it always left: a read, nothing; nothing that names a folder. On SQLite
// and on PostgreSQL.
func TestAnAttemptOnAFolderTheCallerMayNotSeeStaysInTheHistory(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		attemptsStayInTheHistory(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	})
	if !enginetest.PostgresAvailable(t) {
		t.Logf("%s unset: the PostgreSQL leg is not exercised", enginetest.EnvSuperuserDSN)
		return
	}
	t.Run("postgres", func(t *testing.T) {
		pg := enginetest.IsolatedPostgres(t)
		attemptsStayInTheHistory(t, store.Config{Engine: store.EnginePostgres, DSN: pg.App, Debug: true})
	})
}

func attemptsStayInTheHistory(t *testing.T, cfg store.Config) {
	tap := &recordTap{}
	d := newDepartmentFolders(t, cfg, tapRecords(tap))
	const missing = "ws_never_issued_parity"
	folders := map[string]string{} // folder id -> its reference
	for _, ref := range []string{d.homes["noah"], d.homes["ava"], d.noahOwned, d.engShared, d.legalShared} {
		rec, err := d.m.loadWorkspaceRec(t.Context(), d.tenant, ref)
		if err != nil {
			t.Fatal(err)
		}
		folders[rec.String(model.ColID)] = ref
	}
	idOf := func(ref string) string {
		for id, r := range folders {
			if r == ref {
				return id
			}
		}
		t.Fatalf("no folder %s", ref)
		return ""
	}
	refusedOn := func(records []auth.AuthorizationRecord, who, id string, perm auth.Permission) bool {
		for _, r := range records {
			if r.Outcome == auth.EvidenceDeny && r.Snapshot.UserID == d.ids[who] && r.Snapshot.Resource.ID == id && r.Snapshot.Permission == perm {
				return true
			}
		}
		return false
	}
	read := folderRefRoute{http.MethodGet, "", nil}
	list := folderRefRoute{http.MethodGet, "/files", nil}
	write := folderRefRoute{http.MethodPut, "/files/raw?path=a.txt", nil}
	for _, c := range []struct {
		who, ref string
		rc       folderRefRoute
		also     auth.Permission // the route's own permission, refused on the folder too
	}{
		{"ava", d.engShared, read, ""},
		{"ava", d.engShared, list, ""},
		{"ava", d.engShared, write, permWsWrite},
		{"ava", d.homes["noah"], read, ""},
		{"ava", d.noahOwned, write, permWsWrite},
		{"leo", d.engShared, read, ""},
		{"vic", d.engShared, list, ""},
		{"noah", d.legalShared, read, ""},
	} {
		what := c.who + " " + c.rc.String() + " on " + c.ref
		var got, absent resp
		hidden := tap.during(t, d.srv, func() { got = d.call(c.who, c.ref, c.rc) })
		unknown := tap.during(t, d.srv, func() { absent = d.call(c.who, missing, c.rc) })
		sameAnswer(t, what, got, absent)
		if !refusedOn(hidden, c.who, idOf(c.ref), permWsRead) {
			t.Errorf("%s: the history holds no refusal of %s reading the folder (%d records: %+v)", what, c.who, len(hidden), outcomes(hidden))
		}
		if c.also != "" && !refusedOn(hidden, c.who, idOf(c.ref), c.also) {
			t.Errorf("%s: the history holds no refusal of %s's %s on the folder (%+v)", what, c.who, c.also, outcomes(hidden))
		}
		for _, r := range unknown {
			if _, named := folders[r.Snapshot.Resource.ID]; named {
				t.Errorf("%s on a reference never issued: the history names folder %s (%+v)", c.who+" "+c.rc.String(), folders[r.Snapshot.Resource.ID], outcomes(unknown))
			}
		}
		if c.rc.method == http.MethodGet && len(unknown) != 0 {
			t.Errorf("%s on a reference never issued: %d records (%+v), want none, as a read of an unknown reference always left", c.who+" "+c.rc.String(), len(unknown), outcomes(unknown))
		}
	}
	// A launch in a folder the caller may not see, named in the body, is refused as one never
	// registered, and recorded as the refusal of the folder's read.
	var got, absent resp
	hidden := tap.during(t, d.srv, func() { got = d.start("ava", d.engShared) })
	unknown := tap.during(t, d.srv, func() { absent = d.start("ava", missing) })
	sameAnswer(t, "POST /runs by ava in "+d.engShared, got, absent)
	if !refusedOn(hidden, "ava", idOf(d.engShared), permWsRead) {
		t.Errorf("POST /runs by ava in Engineering's shared folder = %d %s: the history holds no refusal of her reading it (%+v)", got.code, got.raw, outcomes(hidden))
	}
	for _, r := range unknown {
		if _, named := folders[r.Snapshot.Resource.ID]; named {
			t.Errorf("POST /runs by ava in a folder never registered: the history names folder %s", folders[r.Snapshot.Resource.ID])
		}
	}
	// A folder the caller sees leaves no refusal of its read.
	seen := tap.during(t, d.srv, func() { d.call("ava", d.legalShared, read) })
	if refusedOn(seen, "ava", idOf(d.legalShared), permWsRead) {
		t.Errorf("ava reads her department's shared folder: the history holds a refusal of it (%+v)", outcomes(seen))
	}
}

// outcomes is records as a failure shows them.
func outcomes(records []auth.AuthorizationRecord) []string {
	out := make([]string, 0, len(records))
	for _, r := range records {
		outcome := map[auth.EvidenceOutcome]string{auth.EvidenceDeny: "deny", auth.EvidenceAllow: "allow"}[r.Outcome]
		if outcome == "" {
			outcome = "unknown"
		}
		out = append(out, outcome+" "+string(r.Snapshot.Permission)+" "+r.Snapshot.Resource.ID+" "+r.Snapshot.UserID.String())
	}
	return out
}
