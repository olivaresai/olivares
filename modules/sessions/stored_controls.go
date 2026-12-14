// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Stored controls below the build that enforces them.
//
// A control an administrator stored under an edition (Olivares AI Business) lives in the
// open-core store and survives a package swap or a restore onto another build. A build that
// cannot enforce it does not skip it: it refuses what the control governs, to everyone but the
// administrators, and each refusal says what is stored, why this build cannot honor it, and the
// two ways out: install the edition, or lift the control. The lift is an administrator's act,
// with an explicit confirmation, recorded in the audit log; GET says beforehand what is stored
// and what the lift ends.
//
// The composition root registers each control (UseStoredControl): how to read what is stored
// and whether this build enforces it, and, where the control has one, its own lift (the login
// posture is cleared). Any other lift is recorded beside what is stored, with a fingerprint of
// it: it holds while what is stored stays the same, so a control the edition stores again, or
// changes, is in force again. Only the edition writes what these controls store.
const (
	storedControlLiftKind  = model.Kind("sessions.stored_control_lift")
	storedControlLiftTable = "sessions_stored_control_lift"

	colSCLControl     = "control"
	colSCLFingerprint = "fingerprint"
	colSCLLiftedAt    = "lifted_at"
)

// StoredControl is one control the composition root registers.
type StoredControl struct {
	// Edition holds the enforcer: business.
	Edition string
	// Deployment: the control is the deployment's, not an organization's. Only a superadmin
	// reads and lifts it, and its lift is recorded under the system tenant.
	Deployment bool
	// Read reads what tenant stored (a deployment control ignores tenant) and whether this
	// build enforces it. An error keeps the control in force.
	Read func(ctx context.Context, tenant model.TenantID) (StoredControlState, error)
	// Lift, when set, is the control's own lift: it removes what is stored, under admin, and
	// answers false when nothing was stored. Otherwise the lift is recorded beside it.
	Lift func(ctx context.Context, admin auth.Principal) (bool, error)
}

// StoredControlState is what a control stored and whether this build enforces it.
type StoredControlState struct {
	// Enforced: this build enforces the control; it is the edition's rule and nothing here applies.
	Enforced bool
	// Stored lists what is stored; empty when nothing is.
	Stored []StoredItem
}

// StoredItem is one thing a control stored: a posture, a target, a pinned tool, an assignment.
type StoredItem struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
}

// fingerprint names what is stored, so a lift holds for exactly that.
func (s StoredControlState) fingerprint() string {
	items := slices.Clone(s.Stored)
	slices.SortFunc(items, func(a, b StoredItem) int {
		return strings.Compare(a.Kind+"\x00"+a.Ref+"\x00"+a.Name, b.Kind+"\x00"+b.Ref+"\x00"+b.Name)
	})
	h := sha256.New()
	for _, it := range items {
		h.Write([]byte(it.Kind + "\x00" + it.Ref + "\x00" + it.Name + "\x01"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// storedControls is the registry the composition root fills before the routes serve.
type storedControls struct {
	mu   sync.RWMutex
	byID map[string]StoredControl
}

// UseStoredControl registers control key (one of auth.StoredControlKeys).
func (m *Module) UseStoredControl(key string, control StoredControl) {
	if !slices.Contains(auth.StoredControlKeys, key) || control.Read == nil {
		panic("sessions: UseStoredControl: unknown control or no reader: " + key)
	}
	m.controls.mu.Lock()
	defer m.controls.mu.Unlock()
	if m.controls.byID == nil {
		m.controls.byID = map[string]StoredControl{}
	}
	m.controls.byID[key] = control
}

func (m *Module) storedControl(key string) (StoredControl, bool) {
	m.controls.mu.RLock()
	defer m.controls.mu.RUnlock()
	c, ok := m.controls.byID[key]
	return c, ok
}

// registerStoredControlLift declares the lift record: at most one row per tenant and control.
func registerStoredControlLift(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  storedControlLiftKind,
		Table: storedControlLiftTable,
		Fields: []model.FieldSpec{
			{Name: colSCLControl, Kind: model.KindText, Principal: model.None("the name of a stored control, one of auth.StoredControlKeys: core/auth/stored_restriction.go:37, stored_controls.go:99")},
			// What was stored when it was lifted (StoredControlState.fingerprint): a SHA-256.
			{Name: colSCLFingerprint, Kind: model.KindText, Principal: model.None("a SHA-256 of what a control stored, compared and never resolved: stored_controls.go:79, stored_controls.go:180")},
			{Name: colSCLLiftedAt, Kind: model.KindTimestamp},
		},
		Indexes: []model.IndexSpec{{
			Name:    "sessions_stored_control_lift_uniq",
			Columns: []string{model.ColTenantID, colSCLControl},
			Unique:  true,
		}},
	})
}

// StoredControlLiftProjection is the lift record's table, for a reader that does not start the
// server (olivares doctor).
func StoredControlLiftProjection() model.EntityDescriptor {
	return model.EntityDescriptor{Kind: storedControlLiftKind, Table: storedControlLiftTable, Fields: []model.FieldSpec{
		{Name: colSCLControl, Kind: model.KindText}, {Name: colSCLFingerprint, Kind: model.KindText},
		{Name: colSCLLiftedAt, Kind: model.KindTimestamp},
	}}
}

// controlTenant is where a control's lift is recorded.
func controlTenant(c StoredControl, tenant model.TenantID) model.TenantID {
	if c.Deployment {
		return model.SystemTenantID
	}
	return tenant
}

// storedControlLiftRow reads tenant's lift record of control.
func storedControlLiftRow(ctx context.Context, sc store.Scope, control string) (model.Record, bool, error) {
	repo, err := sc.Ext(storedControlLiftKind)
	if err != nil {
		return nil, false, err
	}
	rows, _, err := repo.List(ctx, model.Query{
		Filters: []model.Filter{{Column: colSCLControl, Op: model.OpEq, Value: control}},
		Limit:   1,
	})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return rows[0], true, nil
}

// StoredControlLiftedIn reports, inside sc (the organization's transaction), whether an
// administrator lifted exactly what control key stores now (state). A decision that runs inside
// a transaction reads it here: a second transaction would deadlock the single-connection store.
func StoredControlLiftedIn(ctx context.Context, sc store.Scope, key string, state StoredControlState) (bool, error) {
	row, found, err := storedControlLiftRow(ctx, sc, key)
	if errors.Is(err, store.ErrUnknownEntity) {
		return false, nil
	}
	if err != nil || !found {
		return false, err
	}
	return row.String(colSCLFingerprint) == state.fingerprint(), nil
}

// storedControlLifted reports whether an administrator lifted exactly what is stored now.
func (m *Module) storedControlLifted(ctx context.Context, tenant model.TenantID, key string, state StoredControlState) (bool, error) {
	if m.Data == nil || tenant.IsZero() {
		return false, nil
	}
	ctx = api.EngineAuthority(api.DetachRequestContext(ctx))
	lifted := false
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		row, found, err := storedControlLiftRow(ctx, sc, key)
		if err != nil || !found {
			return err
		}
		lifted = row.String(colSCLFingerprint) == state.fingerprint()
		return nil
	})
	return lifted, err
}

// StoredControlInForce reports whether tenant's control key refuses now: something is stored,
// this build does not enforce it, and no administrator lifted what is stored. It answers the
// state it read, so a refusal can name what is stored. A control that cannot be read is in
// force: an unreadable restriction never opens. An unregistered control is not in force.
func (m *Module) StoredControlInForce(ctx context.Context, tenant model.TenantID, key string) (bool, StoredControlState, error) {
	c, ok := m.storedControl(key)
	if !ok {
		return false, StoredControlState{}, nil
	}
	state, err := c.Read(ctx, tenant)
	if err != nil {
		return true, state, err
	}
	if state.Enforced || len(state.Stored) == 0 {
		return false, state, nil
	}
	if c.Lift != nil {
		return true, state, nil
	}
	lifted, err := m.storedControlLifted(ctx, controlTenant(c, tenant), key, state)
	if err != nil {
		return true, state, err
	}
	return !lifted, state, nil
}

// errControlInEdition refuses a lift while this build enforces the control.
var errControlInEdition error = controlInEditionError{}

type controlInEditionError struct{}

func (controlInEditionError) Error() string { return "sessions: the stored control is enforced here" }

// EditionInForce marks the refusal for the route (editionInForceError).
func (controlInEditionError) EditionInForce() bool { return true }

// LiftStoredControl lifts tenant's control key under admin, with meta (what it ends): the
// control's own lift, or a record of what is stored now. It answers errControlInEdition while
// this build enforces the control, and false when nothing is stored or it is lifted already.
func (m *Module) LiftStoredControl(ctx context.Context, tenant model.TenantID, key string, admin auth.Principal, meta map[string]any) (bool, error) {
	c, ok := m.storedControl(key)
	if !ok {
		return false, nil
	}
	state, err := c.Read(ctx, tenant)
	if err != nil {
		return false, err
	}
	if state.Enforced {
		return false, errControlInEdition
	}
	if len(state.Stored) == 0 {
		return false, nil
	}
	if c.Lift != nil {
		return c.Lift(ctx, admin)
	}
	if m.Data == nil {
		return false, errors.New("sessions: the store is unavailable")
	}
	// The lift is evidence: it names the administrator who asked, or it is not made.
	actor, err := admin.AttributableActor()
	if err != nil {
		return false, err
	}
	at := controlTenant(c, tenant)
	fp := state.fingerprint()
	ctx = api.EngineAuthority(api.DetachRequestContext(ctx))
	lifted := false
	err = m.Data.Mutate(ctx, at, func(sc store.Scope) error {
		repo, err := sc.Ext(storedControlLiftKind)
		if err != nil {
			return err
		}
		row, found, err := storedControlLiftRow(ctx, sc, key)
		if err != nil {
			return err
		}
		if found && row.String(colSCLFingerprint) == fp {
			return nil
		}
		now := model.NewTimestamp(m.clock.Now().Time()).String()
		var rec model.Record
		if found {
			next := maps.Clone(row)
			next[colSCLFingerprint], next[colSCLLiftedAt] = fp, now
			rec, err = repo.Update(ctx, next)
		} else {
			rec, err = repo.Create(ctx, model.Record{colSCLControl: key, colSCLFingerprint: fp, colSCLLiftedAt: now})
		}
		if err != nil {
			return err
		}
		auditMeta := maps.Clone(meta)
		if auditMeta == nil {
			auditMeta = map[string]any{}
		}
		auditMeta["restriction"] = key
		if c.Deployment {
			auditMeta["tenant"] = tenant.String()
		}
		if _, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: actor, ActorKind: admin.ActorKind(), Action: "sessions.restrictions.lifted",
			TargetKind: storedControlLiftKind, TargetID: model.ID(rec.String(model.ColID)), Meta: auditMeta,
		}); err != nil {
			return err
		}
		lifted = true
		return nil
	})
	return lifted, err
}

// storedControlAdmin refuses everyone but the administrators who lift control c: a superadmin
// for a deployment control, an administrator or owner of the organization otherwise.
func storedControlAdmin(mc api.ModuleContext, c StoredControl) error {
	if !c.Deployment {
		return restrictionAdmin(mc)
	}
	if mc.Principal.Superadmin && mc.Principal.SessionScope().IsZero() {
		return nil
	}
	return forbiddenErr("only a superadmin lifts a restriction the deployment stored")
}

// storedControlView is GET /restrictions/{control}.
func (m *Module) storedControlView(ctx context.Context, mc api.ModuleContext, key string) (restrictionView, error) {
	c, _ := m.storedControl(key)
	view := restrictionView{Restriction: key, Edition: c.Edition, Scope: "organization", Opens: []restrictionItem{}, Stored: []StoredItem{}}
	if c.Deployment {
		view.Scope = "deployment"
	}
	if c.Read == nil {
		return view, nil
	}
	state, err := c.Read(ctx, mc.Tenant)
	if err != nil {
		auth.DecisionNotMade(ctx)
		return view, errors.Join(&runErr{http.StatusServiceUnavailable, "the stored " + key + " cannot be read"}, err)
	}
	view.EditionInForce = state.Enforced
	if state.Enforced {
		return view, nil
	}
	view.Stored = append(view.Stored, state.Stored...)
	if len(state.Stored) == 0 {
		return view, nil
	}
	inForce, _, err := m.StoredControlInForce(ctx, mc.Tenant, key)
	if err != nil {
		auth.DecisionNotMade(ctx)
		return view, errors.Join(&runErr{http.StatusServiceUnavailable, "the lift of the stored " + key + " cannot be read"}, err)
	}
	view.InForce, view.Lifted = inForce, !inForce
	if inForce {
		view.Refusal = auth.StoredRestrictionRefusal(key)
	}
	return view, nil
}
