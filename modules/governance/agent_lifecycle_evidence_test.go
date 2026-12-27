// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type evidenceInjectedStore struct {
	store.Store
	conflictRef    string
	lookupErrorRef string
	lookupErr      error
}

func (s evidenceInjectedStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return s.Store.Mutate(ctx, tenant, func(sc store.Scope) error {
		return fn(evidenceInjectedScope{
			Scope: sc, conflictRef: s.conflictRef,
			lookupErrorRef: s.lookupErrorRef, lookupErr: s.lookupErr,
		})
	})
}

type evidenceInjectedScope struct {
	store.Scope
	conflictRef    string
	lookupErrorRef string
	lookupErr      error
}

func (s evidenceInjectedScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	repo, err := s.Scope.Ext(kind)
	if err != nil {
		return nil, err
	}
	if kind == nhiLifecycleKind && s.conflictRef != "" {
		return evidenceConflictRepo{GenericRepo: repo, conflictRef: s.conflictRef}, nil
	}
	return repo, nil
}

func (s evidenceInjectedScope) Identities() store.MutableRepository[model.Identity] {
	repo := s.Scope.Identities()
	if s.lookupErrorRef == "" || s.lookupErr == nil {
		return repo
	}
	return evidenceIdentityRepo{MutableRepository: repo, lookupErrorRef: s.lookupErrorRef, err: s.lookupErr}
}

type evidenceConflictRepo struct {
	store.GenericRepo
	conflictRef string
}

func (r evidenceConflictRepo) Update(ctx context.Context, rec model.Record) (model.Record, error) {
	if rec.String(colNHIIdentityRef) == r.conflictRef {
		return nil, store.ErrConflict
	}
	return r.GenericRepo.Update(ctx, rec)
}

type evidenceIdentityRepo struct {
	store.MutableRepository[model.Identity]
	lookupErrorRef string
	err            error
}

func (r evidenceIdentityRepo) List(ctx context.Context, q model.Query) ([]model.Identity, model.Page, error) {
	for _, filter := range q.Filters {
		if filter.Column == "external_id" && filter.Op == model.OpEq && filter.Value == r.lookupErrorRef {
			return nil, model.Page{}, r.err
		}
	}
	return r.MutableRepository.List(ctx, q)
}

type nhiEvidenceFixture struct {
	m        *Module
	base     store.Store
	injected evidenceInjectedStore
	tenant   model.TenantID
	host     *capturingHost
}

func newNHIEvidenceFixture(t *testing.T, conflictRef, lookupErrorRef string, lookupErr error) *nhiEvidenceFixture {
	t.Helper()
	ctx := context.Background()
	m := New(WithClock(&intClock{t: intBase}))
	m.reactionWaits = []time.Duration{0, 0, 0} // the same number of attempts, without the pauses
	base, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}, m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = base.Close() })
	if err := base.System(ctx, func(sys store.SystemScope) error {
		_, err := sys.EnsureSystemTenant(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var tenant model.TenantID
	if err := base.System(ctx, func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(ctx, model.Org{Name: "Evidence Test", Slug: "evidence-test", Status: model.StatusActive})
		tenant = model.TenantID(org.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	injected := evidenceInjectedStore{
		Store: base, conflictRef: conflictRef,
		lookupErrorRef: lookupErrorRef, lookupErr: lookupErr,
	}
	m.UseData(api.NewModuleData(injected))
	host := &capturingHost{}
	if err := m.Init(ctx, host); err != nil {
		t.Fatal(err)
	}
	return &nhiEvidenceFixture{m: m, base: base, injected: injected, tenant: tenant, host: host}
}

func (f *nhiEvidenceFixture) seedIdentity(t *testing.T, ref, principalType string, disabled bool) {
	t.Helper()
	err := f.base.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		_, err := sc.Identities().Create(context.Background(), model.Identity{
			Name: ref, Kind: "test", ExternalID: ref, Provider: "test",
			Metadata: map[string]any{"principal_type": principalType, "disabled": disabled},
		})
		return err
	})
	if err != nil {
		t.Fatalf("seed identity %q: %v", ref, err)
	}
}

func (f *nhiEvidenceFixture) seedLifecycle(t *testing.T, rec model.Record) {
	t.Helper()
	err := f.base.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(nhiLifecycleKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(context.Background(), rec)
		return err
	})
	if err != nil {
		t.Fatalf("seed lifecycle row: %v", err)
	}
}

// revoke delivers one revocation to the handler as the bus does.
func (f *nhiEvidenceFixture) revoke(kind, subject string) error {
	return f.m.onLifecycleSignal(context.Background(), event.FromObservation(f.tenant.String(), "ssf", sdkmodel.FindingReport{
		Kind: kind, SubjectKind: "identity", SubjectRef: subject,
	}))
}

func evidenceHostHasFinding(host *capturingHost, kind string) bool {
	host.mu.Lock()
	defer host.mu.Unlock()
	for _, evt := range host.events {
		if finding, ok := event.FindingOf(evt); ok && finding.Kind == kind {
			return true
		}
	}
	return false
}

func evidenceTrailHasEvent(t *testing.T, st store.Store, tenant model.TenantID, ref, eventKind string) bool {
	t.Helper()
	found := false
	err := st.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(nhiEventKind)
		if err != nil {
			return err
		}
		records, err := listAll(context.Background(), repo, eq(colNHIEvtIdentity, ref), eq(colNHIEvtKind, eventKind))
		if err != nil {
			return err
		}
		found = len(records) > 0
		return nil
	})
	if err != nil {
		t.Fatalf("read lifecycle trail: %v", err)
	}
	return found
}

func TestNHILifecycleSignalConflictDoesNotEmitFalseEvidence(t *testing.T) {
	t.Run("external revoke block", func(t *testing.T) {
		const ref = "nhi:revoked"
		f := newNHIEvidenceFixture(t, ref, "", nil)
		f.seedLifecycle(t, newLifecycleRecord(ref, "vault", ""))

		if err := f.revoke("caep_credential_revoked", ref); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("a revocation that was not stored must be reported, got %v", err)
		}

		if got := readEnforce(t, f.base, f.tenant, ref); got == enforceBlocked {
			t.Fatalf("conflicted block must not persist, got enforcement %q", got)
		}
		if evidenceHostHasFinding(f.host, "nhi_external_revoke_blocked") {
			t.Fatal("conflicted block emitted nhi_external_revoke_blocked")
		}
		if evidenceTrailHasEvent(t, f.base, f.tenant, ref, "external_revoke") {
			t.Fatal("conflicted block recorded external_revoke lifecycle evidence")
		}
	})

	t.Run("sponsor revoke orphan", func(t *testing.T) {
		const (
			ref     = "nhi:sponsored"
			sponsor = "human:sponsor"
		)
		f := newNHIEvidenceFixture(t, ref, "", nil)
		rec := newLifecycleRecord(ref, "vault", "")
		rec[colNHISponsorRef] = sponsor
		f.seedLifecycle(t, rec)

		if err := f.revoke("caep_session_revoked", sponsor); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("a revocation that was not stored must be reported, got %v", err)
		}

		if readOrphan(t, f.base, f.tenant, ref) {
			t.Fatal("conflicted orphan transition persisted")
		}
		if evidenceHostHasFinding(f.host, "nhi_orphaned") {
			t.Fatal("conflicted orphan transition emitted nhi_orphaned")
		}
		if evidenceTrailHasEvent(t, f.base, f.tenant, ref, "orphaned") {
			t.Fatal("conflicted orphan transition recorded lifecycle evidence")
		}
	})
}

// lifecycleRow reads the stored lifecycle row of an identity.
func (f *nhiEvidenceFixture) lifecycleRow(t *testing.T, ref string) model.Record {
	t.Helper()
	var row model.Record
	if err := f.base.View(context.Background(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(nhiLifecycleKind)
		if err != nil {
			return err
		}
		rec, found, err := findOne(context.Background(), repo, eq(colNHIIdentityRef, ref))
		if found {
			row = maps.Clone(rec)
		}
		return err
	}); err != nil || row == nil {
		t.Fatalf("lifecycle row of %q: %v, err %v", ref, row, err)
	}
	return row
}

// revokeOutside sends the module what the ssf connector reports when somebody revokes an identity
// outside Olivares AI, and requires that it is stored.
func (f *nhiEvidenceFixture) revokeOutside(t *testing.T, ref string) {
	t.Helper()
	if err := f.revoke("caep_credential_revoked", ref); err != nil {
		t.Fatalf("the revocation of %q is not stored: %v", ref, err)
	}
}

// An outside revocation quarantines the identity whatever blocks it already: a block for a stale
// credential ends with the next rotation, and an offboarding with a restore, but only a person
// ends this one.
func TestAnOutsideRevocationQuarantinesTheIdentity(t *testing.T) {
	const (
		ref     = "nhi:revoked"
		revoked = "external credential revocation (CAEP)"
		byRule  = "guardian rule 'contain' quarantine (data_exfil_attempt)"
		stale   = "stale credential (critical — immediate block)"
		soft    = "offboarded (soft-delete)"
		final   = "offboarded (finalized)"
	)
	for _, tc := range []struct {
		name       string
		row        model.Record
		quarantine string
		reason     string
		reported   int
	}{
		{"in use", model.Record{}, revoked, revoked, 1},
		{"blocked for a stale credential", model.Record{colNHIEnforce: enforceBlocked, colNHIEnforceWhy: stale}, revoked, revoked, 1},
		{"offboarded", model.Record{colNHIOffboard: offboardSoft, colNHIEnforce: enforceBlocked, colNHIEnforceWhy: soft}, revoked, soft, 1},
		{"quarantined by a rule", model.Record{"quarantine": byRule, colNHIEnforce: enforceBlocked, colNHIEnforceWhy: byRule}, byRule + "; " + revoked, byRule + "; " + revoked, 1},
		{"finalized", model.Record{colNHIOffboard: offboardFinal, colNHIEnforce: enforceBlocked, colNHIEnforceWhy: final}, "", final, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			row := newLifecycleRecord(ref, "vault", "")
			maps.Copy(row, tc.row)
			f.seedLifecycle(t, row)

			f.revokeOutside(t, ref)
			f.revokeOutside(t, ref) // the same revocation, sent again, changes nothing

			got := f.lifecycleRow(t, ref)
			if got.String("quarantine") != tc.quarantine || got.String(colNHIEnforce) != enforceBlocked || got.String(colNHIEnforceWhy) != tc.reason {
				t.Fatalf("quarantine %q, enforcement %q for %q; want quarantine %q, blocked for %q",
					got.String("quarantine"), got.String(colNHIEnforce), got.String(colNHIEnforceWhy), tc.quarantine, tc.reason)
			}
			if n := evidenceFindings(f.host, "nhi_external_revoke_blocked", ref); n != tc.reported {
				t.Fatalf("%d findings of the revocation, want %d", n, tc.reported)
			}
			if recorded := evidenceTrailHasEvent(t, f.base, f.tenant, ref, "external_revoke"); recorded != (tc.reported > 0) {
				t.Fatalf("the trail has the revocation: %v, want %v", recorded, tc.reported > 0)
			}
		})
	}
}

// An identity that the roster brought has no lifecycle row until something registers it. An outside
// revocation does: it is not sent again, and without the row it would be lost.
func TestAnOutsideRevocationReachesAnIdentityOnlyTheRosterKnows(t *testing.T) {
	const ref = "subject:revoked"
	for _, tc := range []struct {
		name          string
		principalType string // "" is a subject that the roster does not know
		quarantined   bool
	}{
		{"a non-human identity", string(identitysource.PrincipalNHI), true},
		{"a person", string(identitysource.PrincipalHuman), false},
		{"nobody", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			if tc.principalType != "" {
				f.seedIdentity(t, ref, tc.principalType, false)
			}

			f.revokeOutside(t, ref)
			f.revokeOutside(t, ref) // the same revocation, sent again, changes nothing

			want, reported := "", 0 // no row
			if tc.quarantined {
				want, reported = enforceBlocked, 1
			}
			if got := readEnforce(t, f.base, f.tenant, ref); got != want {
				t.Fatalf("enforcement %q, want %q", got, want)
			}
			if n := evidenceFindings(f.host, "nhi_external_revoke_blocked", ref); n != reported {
				t.Fatalf("%d findings of the revocation, want %d", n, reported)
			}
			if !tc.quarantined {
				return
			}
			row := f.lifecycleRow(t, ref)
			if row.String(colNHIQuarantine) != quarantineRevokedOutside || row.String(colNHISource) != "test" {
				t.Fatalf("quarantined for %q, from the source %q; want %q and the source of the roster",
					row.String(colNHIQuarantine), row.String(colNHISource), quarantineRevokedOutside)
			}
			if !evidenceTrailHasEvent(t, f.base, f.tenant, ref, "external_revoke") {
				t.Fatal("the trail has no revocation")
			}
		})
	}
}

// Nobody sends an outside revocation twice, so one that loses its write to another one is written
// again.
func TestAnOutsideRevocationSurvivesAnotherWrite(t *testing.T) {
	const (
		ref     = "nhi:revoked"
		sponsor = "human:sponsor"
	)
	f := newNHIEvidenceFixture(t, "", "", nil)
	row := newLifecycleRecord(ref, "vault", "")
	row[colNHISponsorRef] = sponsor
	f.seedLifecycle(t, row)
	loses := &guardianRepoFault{err: store.ErrConflict}
	f.m.UseData(cedarEpochModuleData{st: f.base, mutateWrap: func(sc store.Scope) store.Scope {
		return &guardianTransitionScope{Scope: sc, repo: loses, faultKind: nhiLifecycleKind}
	}})

	loses.remaining = 1
	f.revokeOutside(t, ref)
	if got := readEnforce(t, f.base, f.tenant, ref); got != enforceBlocked {
		t.Fatalf("enforcement of the revoked identity %q, want it blocked", got)
	}
	if n := evidenceFindings(f.host, "nhi_external_revoke_blocked", ref); n != 1 {
		t.Fatalf("%d findings of the revocation, want 1", n)
	}

	loses.remaining = 1
	f.revokeOutside(t, sponsor)
	if !readOrphan(t, f.base, f.tenant, ref) {
		t.Fatal("the identity of a revoked sponsor is not orphaned")
	}
	if n := evidenceFindings(f.host, "nhi_orphaned", ref); n != 1 {
		t.Fatalf("%d findings of the orphaned identity, want 1", n)
	}
}

// The row that a revocation creates for an identity only the roster knows may lose the race with
// another writer. PostgreSQL then refuses the rest of the transaction, the next read included, so
// the answer is not always a conflict. The next attempt reads the row of that writer.
func TestAnOutsideRevocationSurvivesTheLossOfTheRowItCreates(t *testing.T) {
	const ref = "subject:revoked"
	for name, lost := range map[string]error{
		"a conflict":            store.ErrConflict,
		"a row that is gone":    store.ErrNotFound,
		"a refused transaction": errors.New("current transaction is aborted, commands ignored until end of transaction block (SQLSTATE 25P02)"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			f.seedIdentity(t, ref, string(identitysource.PrincipalNHI), false)
			st := f.useFailingWrites(&failingWrites{create: func(attempt int, kind model.Kind) error {
				if attempt == 1 && kind == nhiLifecycleKind {
					return lost
				}
				return nil
			}})

			f.revokeOutside(t, ref)
			if row := f.lifecycleRow(t, ref); row.String(colNHIQuarantine) != quarantineRevokedOutside || row.String(colNHIEnforce) != enforceBlocked {
				t.Fatalf("quarantine %q, enforcement %q; want the revocation and a block", row.String(colNHIQuarantine), row.String(colNHIEnforce))
			}
			if n := evidenceFindings(f.host, "nhi_external_revoke_blocked", ref); n != 1 {
				t.Fatalf("%d findings of the revocation, want 1", n)
			}
			if st.attempts != 2 {
				t.Fatalf("%d attempts, want 2", st.attempts)
			}
		})
	}
}

// A row that the revocation cannot create does not keep the identities that its subject sponsors.
func TestAnOutsideRevocationWithNoRowOrphansWhatItsSubjectSponsors(t *testing.T) {
	const ref = "subject:revoked"
	f := newNHIEvidenceFixture(t, "", "", nil)
	f.seedIdentity(t, ref, string(identitysource.PrincipalNHI), false)
	f.seedSponsored(t, ref, "nhi:one")
	f.useFailingWrites(&failingWrites{create: func(_ int, kind model.Kind) error {
		if kind == nhiLifecycleKind {
			return store.ErrConflict
		}
		return nil
	}})

	if err := f.revoke("caep_credential_revoked", ref); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("the quarantine that was not stored must be reported, got %v", err)
	}
	if !readOrphan(t, f.base, f.tenant, "nhi:one") {
		t.Fatal("the identity that it sponsors is not orphaned")
	}
	if n := evidenceFindings(f.host, "nhi_orphaned", "nhi:one"); n != 1 {
		t.Fatalf("one change must give one finding, got %d", n)
	}
}

// The trail keeps the first bytes of what an event says and cuts between two characters: a
// PostgreSQL store refuses half of one, and the act with it.
func TestTheTrailCutsWhatAnEventSaysBetweenCharacters(t *testing.T) {
	const ref = "nhi:words"
	f := newNHIEvidenceFixture(t, "", "", nil)
	var kept string
	if err := f.base.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
		if err := f.m.recordLifecycleEvent(context.Background(), sc, ref, "rotated", "user", "", "x"+strings.Repeat("я", maxMatchLen*4)); err != nil {
			return err
		}
		repo, err := sc.Ext(nhiEventKind)
		if err != nil {
			return err
		}
		rec, _, err := findOne(context.Background(), repo, eq(colNHIEvtIdentity, ref))
		kept = rec.String(colNHIEvtDetail)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := "x" + strings.Repeat("я", (maxMatchLen*4-1)/2); kept != want {
		t.Fatalf("the trail keeps %d bytes that end in %q, want %d whole ones", len(kept), kept[max(0, len(kept)-4):], len(want))
	}
}

// failingWrites is a store whose writes fail as the test says. before answers for the whole
// attempt, create and update for one module row; attempts count from 1.
type failingWrites struct {
	store.Store
	attempts int
	before   func(attempt int) error
	create   func(attempt int, kind model.Kind) error
	update   func(attempt int, kind model.Kind, rec model.Record) error
}

func (s *failingWrites) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	s.attempts++
	if s.before != nil {
		if err := s.before(s.attempts); err != nil {
			return err
		}
	}
	return s.Store.Mutate(ctx, tenant, func(sc store.Scope) error {
		return fn(failingWritesScope{Scope: sc, s: s})
	})
}

type failingWritesScope struct {
	store.Scope
	s *failingWrites
}

func (s failingWritesScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	repo, err := s.Scope.Ext(kind)
	if err != nil {
		return nil, err
	}
	return failingWritesRepo{GenericRepo: repo, s: s.s, kind: kind}, nil
}

// LockTransaction keeps the lock the kill-switch takes.
func (s failingWritesScope) LockTransaction(ctx context.Context, key string) error {
	return s.Scope.(store.TransactionLocker).LockTransaction(ctx, key)
}

type failingWritesRepo struct {
	store.GenericRepo
	s    *failingWrites
	kind model.Kind
}

func (r failingWritesRepo) Create(ctx context.Context, rec model.Record) (model.Record, error) {
	if r.s.create != nil {
		if err := r.s.create(r.s.attempts, r.kind); err != nil {
			return nil, err
		}
	}
	return r.GenericRepo.Create(ctx, rec)
}

func (r failingWritesRepo) Update(ctx context.Context, rec model.Record) (model.Record, error) {
	if r.s.update != nil {
		if err := r.s.update(r.s.attempts, r.kind, rec); err != nil {
			return nil, err
		}
	}
	return r.GenericRepo.Update(ctx, rec)
}

// useFailingWrites puts s between the module and the fixture's store.
func (f *nhiEvidenceFixture) useFailingWrites(s *failingWrites) *failingWrites {
	s.Store = f.base
	f.m.UseData(api.NewModuleData(s))
	return s
}

func (f *nhiEvidenceFixture) seedSponsored(t *testing.T, sponsor string, refs ...string) {
	t.Helper()
	for _, ref := range refs {
		rec := newLifecycleRecord(ref, "vault", "")
		rec[colNHISponsorRef] = sponsor
		f.seedLifecycle(t, rec)
	}
}

func evidenceFindings(host *capturingHost, kind, ref string) int {
	host.mu.Lock()
	defer host.mu.Unlock()
	n := 0
	for _, evt := range host.events {
		if finding, ok := event.FindingOf(evt); ok && finding.Kind == kind && finding.SubjectRef == ref {
			n++
		}
	}
	return n
}

// The transmitter has its 202 before this handler runs and does not send the event again, so
// a write that fails once must not lose the revocation.
func TestNHIRevocationSurvivesAFailedWrite(t *testing.T) {
	const (
		ref     = "nhi:revoked"
		sponsor = "human:sponsor"
	)
	onceBefore := func(err error) *failingWrites {
		return &failingWrites{before: func(attempt int) error {
			if attempt == 1 {
				return err
			}
			return nil
		}}
	}
	cases := map[string]func() *failingWrites{
		"another writer changed the row": func() *failingWrites {
			return &failingWrites{update: func(attempt int, kind model.Kind, _ model.Record) error {
				if attempt == 1 && kind == nhiLifecycleKind {
					return store.ErrConflict
				}
				return nil
			}}
		},
		"another writer removed the row and put it back": func() *failingWrites {
			return &failingWrites{update: func(attempt int, kind model.Kind, _ model.Record) error {
				if attempt == 1 && kind == nhiLifecycleKind {
					return store.ErrNotFound
				}
				return nil
			}}
		},
		"the database was unreachable": func() *failingWrites {
			return onceBefore(fmt.Errorf("begin: %w", store.ErrStoreUnavailable))
		},
		"the database was busy": func() *failingWrites { return onceBefore(errors.New("database is locked (5) (SQLITE_BUSY)")) },
	}
	for name, failing := range cases {
		t.Run(name+"/the identity itself", func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			f.seedLifecycle(t, newLifecycleRecord(ref, "vault", ""))
			st := f.useFailingWrites(failing())

			if err := f.revoke("caep_credential_revoked", ref); err != nil {
				t.Fatalf("the second attempt works, got %v", err)
			}
			if got := readEnforce(t, f.base, f.tenant, ref); got != enforceBlocked {
				t.Fatalf("revoked identity not blocked, enforcement %q", got)
			}
			if n := evidenceFindings(f.host, "nhi_external_revoke_blocked", ref); n != 1 {
				t.Fatalf("one block must give one finding, got %d", n)
			}
			if !evidenceTrailHasEvent(t, f.base, f.tenant, ref, "external_revoke") {
				t.Fatal("the block is not in the lifecycle trail")
			}
			if st.attempts != 2 {
				t.Fatalf("want 2 attempts, got %d", st.attempts)
			}
		})
		t.Run(name+"/its sponsor", func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			f.seedSponsored(t, sponsor, "nhi:one", "nhi:two")
			f.useFailingWrites(failing())

			if err := f.revoke("caep_session_revoked", sponsor); err != nil {
				t.Fatalf("the second attempt works, got %v", err)
			}
			for _, sponsored := range []string{"nhi:one", "nhi:two"} {
				if !readOrphan(t, f.base, f.tenant, sponsored) {
					t.Fatalf("%s not orphaned", sponsored)
				}
				if n := evidenceFindings(f.host, "nhi_orphaned", sponsored); n != 1 {
					t.Fatalf("%s: one change must give one finding, got %d", sponsored, n)
				}
			}
		})
	}
}

// One row that never stops conflicting, or that another writer removed, must not keep the
// sponsor's other identities.
func TestNHISponsorRevocationAppliesTheRowsItCan(t *testing.T) {
	const sponsor = "human:sponsor"
	for name, refused := range map[string]error{"changed": store.ErrConflict, "removed": store.ErrNotFound} {
		t.Run(name, func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			f.seedSponsored(t, sponsor, "nhi:contended", "nhi:free")
			f.useFailingWrites(&failingWrites{update: func(_ int, kind model.Kind, rec model.Record) error {
				if kind == nhiLifecycleKind && rec.String(colNHIIdentityRef) == "nhi:contended" {
					return refused
				}
				return nil
			}})

			if err := f.revoke("caep_session_revoked", sponsor); !errors.Is(err, store.ErrConflict) {
				t.Fatalf("the row that was not stored must be reported, got %v", err)
			}
			if !readOrphan(t, f.base, f.tenant, "nhi:free") {
				t.Fatal("one row kept another identity from being orphaned")
			}
			if n := evidenceFindings(f.host, "nhi_orphaned", "nhi:free"); n != 1 {
				t.Fatalf("one change must give one finding, got %d", n)
			}
			if readOrphan(t, f.base, f.tenant, "nhi:contended") || evidenceFindings(f.host, "nhi_orphaned", "nhi:contended") != 0 {
				t.Fatal("the row that was not stored is reported as orphaned")
			}
		})
	}
}

// The store may run one unit of work twice (it does while a disposition holds the tenant).
func TestNHIRevocationRunTwiceByTheStoreIsReportedOnce(t *testing.T) {
	const ref = "nhi:revoked"
	f := newNHIEvidenceFixture(t, "", "", nil)
	f.seedLifecycle(t, newLifecycleRecord(ref, "vault", ""))
	f.m.UseData(api.NewModuleData(rerunStore{f.base}))

	if err := f.revoke("caep_credential_revoked", ref); err != nil {
		t.Fatal(err)
	}
	if n := evidenceFindings(f.host, "nhi_external_revoke_blocked", ref); n != 1 {
		t.Fatalf("one block must give one finding, got %d", n)
	}
}

// rerunStore rolls the first run of every unit of work back and runs it again.
type rerunStore struct{ store.Store }

func (s rerunStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	rollback := errors.New("roll back and run again")
	err := s.Store.Mutate(ctx, tenant, func(sc store.Scope) error {
		if err := fn(sc); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		return err
	}
	return s.Store.Mutate(ctx, tenant, fn)
}

// A write that keeps failing ends in an error the bus logs and counts, never in silence.
func TestNHIRevocationThatCannotBeStoredReachesTheBus(t *testing.T) {
	const ref = "nhi:revoked"
	m := New(WithClock(&intClock{t: intBase}))
	if got := len(m.reactionWaits); got != 3 {
		t.Fatalf("a new module makes %d attempts, want 4", got+1)
	}
	f := newNHIEvidenceFixture(t, "", "", nil)
	f.seedLifecycle(t, newLifecycleRecord(ref, "vault", ""))
	host := &subscribedHost{}
	if err := f.m.Init(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	down := fmt.Errorf("begin: %w", store.ErrStoreUnavailable)
	st := f.useFailingWrites(&failingWrites{before: func(int) error { return down }})

	err := host.handler(context.Background(), event.FromObservation(f.tenant.String(), "ssf", sdkmodel.FindingReport{
		Kind: "caep_credential_revoked", SubjectKind: "identity", SubjectRef: ref,
	}))
	if !errors.Is(err, store.ErrStoreUnavailable) {
		t.Fatalf("the subscriber must return the store's error, got %v", err)
	}
	if st.attempts != 4 {
		t.Fatalf("want 4 attempts, got %d", st.attempts)
	}
	if err := f.m.Stop(context.Background()); err != nil { // every publish has ended
		t.Fatal(err)
	}
	if evidenceHostHasFinding(&host.capturingHost, "nhi_external_revoke_blocked") {
		t.Fatal("a block that was not stored is reported")
	}
}

type subscribedHost struct {
	capturingHost
	handler event.Handler
}

func (h *subscribedHost) Subscribe(_ []event.Type, handler event.Handler) (func(), error) {
	h.handler = handler
	return func() {}, nil
}

// Another attempt does not change these answers, and a pause here holds the reactions to
// every other tenant's findings.
func TestNHIRevocationIsNotTriedAgainWhereTheStoreRefuses(t *testing.T) {
	for _, refusal := range []error{
		store.ErrNotLeader, store.ErrTenantSuspended, store.ErrTenantNotInService,
		store.ErrResidencyViolation, store.ErrNotFound,
	} {
		t.Run(refusal.Error(), func(t *testing.T) {
			f := newNHIEvidenceFixture(t, "", "", nil)
			f.m.reactionWaits = []time.Duration{time.Hour}
			st := f.useFailingWrites(&failingWrites{before: func(int) error { return refusal }})
			if err := f.revoke("caep_credential_revoked", "nhi:revoked"); !errors.Is(err, refusal) {
				t.Fatalf("got %v", err)
			}
			if st.attempts != 1 {
				t.Fatalf("want 1 attempt, got %d", st.attempts)
			}
		})
	}
}

func TestNHIRevocationStopsWaitingWhenTheBusCloses(t *testing.T) {
	f := newNHIEvidenceFixture(t, "", "", nil)
	f.m.reactionWaits = []time.Duration{time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	st := f.useFailingWrites(&failingWrites{before: func(int) error {
		cancel()
		return store.ErrStoreUnavailable
	}})
	err := f.m.onLifecycleSignal(ctx, event.FromObservation(f.tenant.String(), "ssf", sdkmodel.FindingReport{
		Kind: "caep_credential_revoked", SubjectKind: "identity", SubjectRef: "nhi:revoked",
	}))
	if !errors.Is(err, store.ErrStoreUnavailable) || st.attempts != 1 {
		t.Fatalf("got %v after %d attempts", err, st.attempts)
	}
}
