// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// A subscription seat is one person's.
//
// A profile on a tool's own login (AuthSourceAccountHome: Claude Pro or Max, ChatGPT, an OpenCode
// or Cursor plan) is a subscription, and the vendors tie a subscription to one person and close
// accounts that share one. The tool also keeps that person's transcripts beside the login, so a
// second person's session on it would read the first one's. Such a profile reaches one person:
// its owner when a person owns it, else the one person it is assigned to (the assignment port, a
// binding to that person), else, on a server of one person, that person. An administrator or
// helpdesk prepares it and does not run sessions on it unless it is theirs. A key-backed profile
// is shareable: each person's session on it runs in their own home (shared_profile_home.go).

// seatRefusal is a refusal of someone else's subscription seat. It is ErrProfileNotAssigned
// for every caller that asks errors.Is (a listing hides the seat, a reach leaves it out), and
// says why in its own words.
type seatRefusal struct{ *runErr }

func (e seatRefusal) Is(target error) bool { return target == ErrProfileNotAssigned }
func (e seatRefusal) Unwrap() error        { return e.runErr }

// errSeatNotYours refuses a launch on a subscription seat that is not the caller's.
var errSeatNotYours error = seatRefusal{forbiddenErr("This AI tool account is a subscription seat: it signs in with one person's own login, " +
	"and the vendors forbid sharing a subscription between people, so it runs only for the one person it is assigned to. " +
	"Ask an administrator to prepare a seat for you.")}

// ProfileSeatWithin reports, in the caller's transaction sc, whether the profile ref is a
// subscription seat and whose it is ("" for one nobody owns). An unknown reference is no seat.
// The source-scoping module asks it at every write of a profile assignment.
func ProfileSeatWithin(ctx context.Context, sc store.Scope, ref string) (seat bool, owner string, err error) {
	rec, err := findProfileRec(ctx, sc, ref)
	if errors.Is(err, ErrProfileNotFound) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return seatRecord(rec), rec.String(colPPOwnerRef), nil
}

// seatRecord reports whether a profile row is a subscription seat: every profile on a tool's own
// sign-in (AuthSourceAccountHome), because a vendor's own sign-in is never shared (EDITIONS P5).
func seatRecord(rec model.Record) bool {
	return rec.String(colPPAuthSource) == AuthSourceAccountHome
}

// SeatProfileAccess refines ProfileAccess when the assignment resolver distinguishes a direct
// one-person allow binding (AssignedSeat, for subscription seats) from a department or group allow
// binding (Assigned, for key-backed profiles in Business). Fakes in unit tests that only implement
// ProfileAccess fall back to Assigned.
type SeatProfileAccess interface {
	AssignedSeat(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error)
}

func (m *Module) seatAssigned(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error) {
	if sp, ok := m.rt.ProfileAccess.(SeatProfileAccess); ok {
		return sp.AssignedSeat(ctx, tenant, principal, profileRef)
	}
	return m.rt.ProfileAccess.Assigned(ctx, tenant, principal, profileRef)
}

func (m *Module) assignedSeat(ctx context.Context, mc api.ModuleContext, prof ProviderProfile) error {
	if m.rt.ProfileAccess != nil {
		assigned, err := m.seatAssigned(ctx, mc.Tenant, mc.Principal, prof.Ref)
		if err != nil {
			// The 503 it is, as seatAccess answers the same read: never «not assigned».
			m.assignmentUnread(ctx, err)
			return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
		}
		if assigned {
			return nil
		}
	}
	return ErrProfileNotAssigned
}

// seatAccess is ownerAccess for running a session on a profile (a launch, a resume, the engine's
// choice of a profile to run on): a subscription seat nobody owns runs for the one person it is
// assigned to, an administrator included, or on a server of one person for that person.
func (m *Module) seatAccess(ctx context.Context, mc api.ModuleContext) func(ProviderProfile) error {
	owner := m.ownerAccess(ctx, mc, false)
	var countOnce sync.Once
	var single bool
	return func(prof ProviderProfile) error {
		if prof.AuthSource != AuthSourceAccountHome || prof.OwnerRef != "" {
			return owner(prof)
		}
		countOnce.Do(func() {
			if m.ActiveUserCount != nil {
				n, capped, err := m.ActiveUserCount(ctx, 1)
				single = err == nil && !capped && n <= 1
			}
		})
		if single {
			return owner(prof)
		}
		// The seat is asked first, so its refusal says why: an administrator and a person of a
		// group it was given are refused the same way.
		if m.rt.ProfileAccess == nil {
			return errSeatNotYours
		}
		assigned, err := m.seatAssigned(ctx, mc.Tenant, mc.Principal, prof.Ref)
		if err != nil {
			m.assignmentUnread(ctx, err)
			return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
		}
		if !assigned {
			return errSeatNotYours
		}
		return owner(prof)
	}
}

// SeatSubject is one subject an assignment of a subscription seat named before the upgrade
// kept the seat to one person: a person (ScopeTree "user", ScopeRef their account id), a group
// ("user_group"), a department ("workspace"), a role, an agent, a session or "server".
type SeatSubject struct {
	ScopeTree string `json:"scope_tree"`
	ScopeRef  string `json:"scope_ref"`
}

// SeatAssignmentRetirer is the upgrade of a subscription seat assigned to several people
// (Dependencies.SeatAssignments; sourceseat.RetireSeatSharing): in sc it keeps the
// assignments that give profileRef to keep (its owner) or, with none, a lone assignment to one
// person, retires every other one with an audit record and returns the subjects they named.
//
// With apply false it only answers what it would retire, so the caller can pin the people the
// write names (auth.FencedWrite) before it writes.
type SeatAssignmentRetirer func(ctx context.Context, sc store.Scope, profileRef, keep string, apply bool) ([]SeatSubject, error)

// auditSeatAssignmentsRetired is the audit action of one seat's upgrade.
const auditSeatAssignmentsRetired = "sessions.provider_profile.seat_assignments_retired"

// retireSharedSeats runs at start, before any run is resumed: every subscription seat of this
// node that was shared or assigned to more than one person moves to its owner's private home
// (when owner_ref is set), with the runs its owner ran in the home it leaves (carryOwnerRuns),
// or to "needs seats" with no shared assignments and a recorded audit notice. A seat already
// dedicated to one person is left untouched so a second start is a no-op.
func (m *Module) retireSharedSeats(ctx context.Context) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil {
		return
	}
	env, err := m.localEnvironment()
	if err != nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: the shared assignments of subscription seats could not be retired: the tenants cannot be listed; the next start tries again", "err", redactErr(err))
		return
	}
	for _, tenant := range tenants {
		q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env), eq(colPPAuthSource, AuthSourceAccountHome)}, Limit: accountNamePageSize}
		for {
			profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
			if err != nil {
				m.warnf("sessions: the subscription seats of a tenant could not be read; the next start tries again", "tenant", tenant.String(), "err", redactErr(err))
				break
			}
			for _, prof := range profiles {
				if err := m.retireSeatSharing(ctx, tenant, prof.Ref); err != nil {
					m.warnf("sessions: the shared assignments of a subscription seat could not be retired; the next start tries again", "profile", prof.Ref, "err", redactErr(err))
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
	}
}

func (m *Module) inDedicatedAccountCustody(tenant model.TenantID, rec model.Record) bool {
	if m.accountsRoot == "" {
		return true
	}
	rel, err := (accounthome.Custody{
		Tenant: tenant.String(), Environment: rec.String(colPPEnvRef), AccountRef: rec.String(colPPRef),
	}).Relative()
	if err != nil {
		return true
	}
	canonical, err := plannedAccountRoot(m.accountsRoot)
	if err != nil {
		return true
	}
	base := filepath.Join(canonical, filepath.FromSlash(rel))
	return within(base, rec.String(colPPUserHome)) && within(base, rec.String(colPPConfigHome))
}

func (m *Module) prepareOwnedPrivateHome(tenant model.TenantID, env, ref, driver, oldConfig, oldUser string) (configHome, userHome string, err error) {
	rel, err := (accounthome.Custody{Tenant: tenant.String(), Environment: env, AccountRef: ref}).Relative()
	if err != nil {
		return "", "", err
	}
	cfgSub := "config"
	if std, ok := standardConfigDir(driver); ok && std != "" {
		cfgSub = filepath.ToSlash(filepath.Join("home", std))
	}
	homeDir, err := m.makePrivateAccountDir(filepath.ToSlash(filepath.Join(rel, "home")))
	if err != nil {
		return "", "", err
	}
	cfgDir, err := m.makePrivateAccountDir(filepath.ToSlash(filepath.Join(rel, cfgSub)))
	if err != nil {
		return "", "", err
	}
	if oldUser != "" {
		_ = copyPrivateTree(oldUser, homeDir, oldConfig)
	}
	if oldConfig != "" {
		if err := copyPrivateTree(oldConfig, cfgDir, ""); err != nil {
			return "", "", err
		}
	}
	return cfgDir, homeDir, nil
}

// copyPrivateTree copies regular files and directories from src into dst without following
// symlinks, setting directories to 0700 and files to 0600. skipAbs, when non-empty, is skipped
// when encountered under src so a nested config dir is copied once into its target directory.
func copyPrivateTree(src, dst, skipAbs string) error {
	root, err := os.OpenRoot(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	skipClean := ""
	if skipAbs != "" {
		skipClean = filepath.Clean(skipAbs)
	}
	srcClean := filepath.Clean(src)
	return fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || rel == "." {
			return walkErr
		}
		if skipClean != "" && filepath.Join(srcClean, filepath.FromSlash(rel)) == skipClean {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return nil
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case d.Type().IsRegular():
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			raw, err := fs.ReadFile(root.FS(), rel)
			if err != nil {
				return err
			}
			return os.WriteFile(target, raw, 0o600)
		default:
			return nil
		}
	})
}

func runLaunchersWithin(ctx context.Context, sc store.Scope, profileRef string) ([]SeatSubject, error) {
	runs, err := sc.Ext(runKind)
	if errors.Is(err, store.ErrUnknownEntity) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []SeatSubject
	seen := map[string]bool{}
	q := model.Query{Filters: []model.Filter{eq(colRunProfileID, profileRef)}, Limit: accountNamePageSize}
	for {
		rows, page, err := runs.List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			uid := strings.TrimSpace(row.String(colRunLauncherUserID))
			if uid != "" && !seen[uid] {
				seen[uid] = true
				out = append(out, SeatSubject{ScopeTree: seatTreePerson, ScopeRef: uid})
			}
		}
		if !page.HasMore || page.Cursor == "" {
			break
		}
		q.Cursor = page.Cursor
	}
	return out, nil
}

// retireSeatSharing is retireSharedSeats for one profile.
func (m *Module) retireSeatSharing(ctx context.Context, tenant model.TenantID, ref string) error {
	var (
		people                       []model.ID
		pending, needsPrivate        bool
		env, driver, oldCfg, oldHome string
	)
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		rec, err := findProfileRec(ctx, sc, ref)
		if err != nil || !seatRecord(rec) {
			return err
		}
		owner := rec.String(colPPOwnerRef)
		wasShared := rec.Bool(colPPSharedProvider)
		env, driver = rec.String(colPPEnvRef), rec.String(colPPDriver)
		oldCfg, oldHome = rec.String(colPPConfigHome), rec.String(colPPUserHome)
		needsPrivate = owner != "" && m.accountsRoot != "" && !m.inDedicatedAccountCustody(tenant, rec)

		var retired []SeatSubject
		if m.rt.SeatAssignments != nil {
			keep := owner
			if wasShared && owner == "" {
				keep = "\x00"
			}
			retired, err = m.rt.SeatAssignments(ctx, sc, ref, keep, false)
			if err != nil {
				return err
			}
		}
		if wasShared && owner == "" {
			launchers, lerr := runLaunchersWithin(ctx, sc, ref)
			if lerr != nil {
				return lerr
			}
			retired = mergeSeatSubjects(retired, launchers)
			if len(retired) == 0 {
				retired = append(retired, SeatSubject{ScopeTree: "server", ScopeRef: "everyone"})
			}
		}
		if !wasShared && !needsPrivate && len(retired) == 0 {
			return nil
		}
		if !wasShared && !needsPrivate && m.rt.SeatAssignments == nil {
			return nil
		}
		pending = true
		people = seatPeople(append(append(seatNeededBy(rec), retired...), SeatSubject{ScopeTree: seatTreePerson, ScopeRef: owner}))
		return nil
	}); err != nil || !pending {
		return err
	}

	var newCfg, newHome string
	if needsPrivate {
		var err error
		newCfg, newHome, err = m.prepareOwnedPrivateHome(tenant, env, ref, driver, oldCfg, oldHome)
		if err != nil {
			return err
		}
	}

	mutate := func(fn func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, fn) }
	return auth.FencedWrite(ctx, m.standingFor(ctx), tenant, people, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		rec, err := findProfileRec(ctx, sc, ref)
		if err != nil {
			return err
		}
		if !seatRecord(rec) {
			return nil
		}
		owner := rec.String(colPPOwnerRef)
		wasShared := rec.Bool(colPPSharedProvider)
		var retired []SeatSubject
		if m.rt.SeatAssignments != nil {
			keep := owner
			if wasShared && owner == "" {
				keep = "\x00"
			}
			retired, err = m.rt.SeatAssignments(ctx, sc, ref, keep, true)
			if err != nil {
				return err
			}
		}
		if wasShared && owner == "" {
			launchers, lerr := runLaunchersWithin(ctx, sc, ref)
			if lerr != nil {
				return lerr
			}
			retired = mergeSeatSubjects(retired, launchers)
			if len(retired) == 0 {
				retired = append(retired, SeatSubject{ScopeTree: "server", ScopeRef: "everyone"})
			}
		}
		movedHome := owner != "" && newCfg != "" && !m.inDedicatedAccountCustody(tenant, rec)
		if !wasShared && !movedHome && len(retired) == 0 {
			return nil
		}
		// The homes the owner's runs were proven against until now: what was copied into the
		// private home, unless the row changed since it was read.
		before := seatHomes{driver: rec.String(colPPDriver), env: rec.String(colPPEnvRef),
			configHome: rec.String(colPPConfigHome), userHome: rec.String(colPPUserHome)}
		carry := movedHome && before.configHome == oldCfg && before.userHome == oldHome
		rec[colPPSharedProvider] = false
		if owner != "" {
			rec[colPPIsolationLevel] = AccountIsolationDedicated
			if movedHome {
				rec[colPPConfigHome] = newCfg
				rec[colPPUserHome] = newHome
				rec[colPPHomeMode] = AccountHomeManaged
				rec[colPPHomeSlot] = activeHomeSlot(rec.String(colPPEnvRef), rec.String(colPPDriver), newCfg)
			}
		}
		if len(retired) > 0 {
			needed := mergeSeatSubjects(seatNeededBy(rec), retired)
			peopleNeeded, others := splitSeatSubjects(needed)
			setOrNull(rec, colPPSeatNeededPeople, encodeJSONList(peopleNeeded))
			setOrNull(rec, colPPSeatNeededOthers, encodeJSONList(others))
		}
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		if _, err := repo.Update(ctx, rec); err != nil {
			return err
		}
		meta := map[string]any{"profile_ref": ref, "kept_for": owner, "retired": retired}
		if carry {
			carried, err := carryOwnerRuns(ctx, sc, ref, owner, before, newCfg, newHome)
			if err != nil {
				return err
			}
			if carried > 0 {
				meta["runs_carried"] = carried
			}
		}
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: auditSeatAssignmentsRetired, TargetKind: providerProfileKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: meta,
		})
		if err == nil && event.Seq == 0 {
			return errors.New("the retirement of a subscription seat's shared assignments was not recorded")
		}
		return err
	})
}

// seatHomes is what a run on a seat was proven against before its home moved: the profile's
// tool, execution environment and homes.
type seatHomes struct{ driver, env, configHome, userHome string }

// carryOwnerRuns moves the owner's runs on the seat ref along with its home: a run the owner
// launched whose stored snapshot names exactly the homes before (the ones provenRunHomes proved
// it against, whose content prepareOwnedPrivateHome copied) now names the private home, so the
// owner resumes, moves and hands off the sessions they ran before the move. A run of anyone
// else, or one whose stored homes are not those, is left as it is: the private home is the
// owner's only, and such a run's resume stays refused as an unproven home. It returns how many
// runs it moved.
func carryOwnerRuns(ctx context.Context, sc store.Scope, ref, owner string, before seatHomes, configHome, userHome string) (int, error) {
	runs, err := sc.Ext(runKind)
	if errors.Is(err, store.ErrUnknownEntity) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var carry []model.Record
	q := model.Query{Filters: []model.Filter{eq(colRunProfileID, ref)}, Limit: accountNamePageSize}
	for {
		rows, page, err := runs.List(ctx, q)
		if err != nil {
			return 0, err
		}
		for _, row := range rows {
			stored := storedProfileSnapshot(row)
			if runHomeOwner(row).user != owner || stored.Driver != before.driver || stored.EnvironmentRef != before.env ||
				stored.ConfigHome != before.configHome || stored.UserHome != before.userHome {
				continue
			}
			carry = append(carry, row)
		}
		if !page.HasMore || page.Cursor == "" {
			break
		}
		q.Cursor = page.Cursor
	}
	for _, row := range carry {
		row[colRunProfileConfigHome], row[colRunProfileUserHome] = configHome, userHome
		if _, err := runs.Update(ctx, row); err != nil {
			return 0, err
		}
	}
	return len(carry), nil
}

// seatPeople are the accounts subjects name: each person's id, once.
func seatPeople(subjects []SeatSubject) []model.ID {
	var out []model.ID
	for _, s := range subjects {
		if s.ScopeTree != seatTreePerson {
			continue
		}
		if id, err := model.ParseID(s.ScopeRef); err == nil && !id.IsZero() && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// seatNeededBy is what a profile row keeps of the subjects its seat was taken from.
func seatNeededBy(rec model.Record) []SeatSubject {
	var people []string
	var others []SeatSubject
	_ = json.Unmarshal([]byte(rec.String(colPPSeatNeededPeople)), &people)
	_ = json.Unmarshal([]byte(rec.String(colPPSeatNeededOthers)), &others)
	out := make([]SeatSubject, 0, len(people)+len(others))
	for _, p := range people {
		out = append(out, SeatSubject{ScopeTree: seatTreePerson, ScopeRef: p})
	}
	return append(out, others...)
}

// seatTreePerson is the scope tree of an assignment to one person.
const seatTreePerson = "user"

func mergeSeatSubjects(have, add []SeatSubject) []SeatSubject {
	out := append([]SeatSubject{}, have...)
	for _, s := range add {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func splitSeatSubjects(all []SeatSubject) (people []string, others []SeatSubject) {
	for _, s := range all {
		if s.ScopeTree == seatTreePerson {
			people = append(people, s.ScopeRef)
		} else {
			others = append(others, s)
		}
	}
	return people, others
}

// encodeJSONList is v as JSON, or "" for an empty list (stored as NULL).
func encodeJSONList[T any](v []T) string {
	if len(v) == 0 {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
