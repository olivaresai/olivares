// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/accountname"
)

var ErrAccountsRootUnavailable = &runErr{http.StatusServiceUnavailable, "this node has no usable accounts root; provider account homes cannot be created here"}
var errAccountHomeOccupied = &runErr{http.StatusConflict, "account home custody is unresolved; retain the same retry key for operator reconciliation; no existing directory was removed"}
var errAccountHomeRetry = &runErr{http.StatusServiceUnavailable, "account creation outcome is unresolved; retry with the same idempotency key; existing data was retained"}
var errManagedHomeRegistration = &runErr{http.StatusConflict, "managed account homes can only be registered by the account lifecycle"}
var errAccountIntentChanged = &runErr{http.StatusConflict, "idempotency key already names another account creation intention"}

// UseAccountsRoot late-binds the directory this node creates provider account
// homes under, resolved by the composition root from its data directory or from
// the root a deployment configured (accounthome.Root). Empty, or unusable,
// keeps the home-creation verb deny-closed: this node builds no home and says
// so, rather than falling back to a directory nobody chose.
func (m *Module) UseAccountsRoot(root string) {
	root = strings.TrimSpace(root)
	if root == "" {
		m.accountsRoot = ""
		return
	}
	resolved, err := accounthome.Root("", root)
	if err != nil {
		if m.log != nil {
			m.log.Warn("sessions: the accounts root is not usable; creating provider account homes stays deny-closed",
				slog.String("error", err.Error()))
		}
		m.accountsRoot = ""
		return
	}
	m.accountsRoot = resolved
	// Its persons folder exists before any child starts, and every confined child has it covered.
	m.usesAccountsRoot()
}

// AccountsRoot reports the bound accounts root ("" = none, and no home can be
// created on this node).
func (m *Module) AccountsRoot() string { return m.accountsRoot }

// accountCodeWriterConfined is the stable code of a create refused because the caller
// is confined to one workspace: an account the organization keeps, or one for another
// person, belongs to the tenant, not to a workspace. Their own account is not refused.
const accountCodeWriterConfined = "workspace_confined_account_writer"

// CreateProviderAccountInput names an intention. A retry key is not authority.
// Empty keeps the legacy one-request behavior; retrying clients must retain a key.
// Owner, when set, makes the account that person's own login (CreateOwnProviderAccount).
type CreateProviderAccountInput struct {
	// SharedProvider marks a shared key/route/local-model account; never set on AuthSourceAccountHome.
	SharedProvider bool
	// AnotherOwn is server authority from the own-account route's new_profile: the owner may
	// already have an account of this tool, and this one is another.
	AnotherOwn                                   bool
	Driver, Name, EnvironmentRef, IdempotencyKey string
	Owner                                        model.ID
	ProviderRecordRef                            string
	ownAccountInternal                           bool
}

// CreateProviderAccount commits a reservation BEFORE touching the filesystem.
// The second transaction repeats admission and serializes cooperating writers
// through publication and profile registration. A failed commit is not evidence
// of rollback: neither this path nor a later retry deletes any home.
func (m *Module) CreateProviderAccount(ctx context.Context, actor auth.Principal, tenant model.TenantID, in CreateProviderAccountInput) (ProviderAccount, error) {
	if _, confined := actor.ConfinedWorkspaceIn(tenant); confined {
		if !in.ownAccountInternal || in.Owner.IsZero() || in.Owner != actor.UserID {
			return ProviderAccount{}, &codedRunErr{forbiddenErr("workspace confined account writer"), accountCodeWriterConfined}
		}
		// A person placed in a department makes their own account as anyone does. The
		// reservation reads the journal and the names of the whole organization, which their
		// Scope holds none of, so it runs with the engine's authority: everything it writes
		// names this one person as the owner.
		ctx = launchConfig(ctx)
	}
	if m.Data == nil {
		return ProviderAccount{}, errNoData
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderAccount{}, err
	}
	if want := strings.TrimSpace(in.EnvironmentRef); want != "" && want != env {
		return ProviderAccount{}, &runErr{http.StatusUnprocessableEntity, "create an account on its own execution environment"}
	}
	driver, err := normalizeDriverKey(in.Driver)
	if err != nil {
		return ProviderAccount{}, err
	}
	name := in.Name
	if name != "" {
		if err := accountname.Validate(name); err != nil {
			return ProviderAccount{}, accountNameRefusal(err)
		}
	}
	key := in.IdempotencyKey
	if key == "" {
		key = string(model.NewID())
	}
	if !validAccountRetryKey(key) {
		return ProviderAccount{}, &runErr{http.StatusUnprocessableEntity, "idempotency_key must be 1 to 128 ASCII letters, digits, hyphens or underscores"}
	}
	if strings.HasPrefix(key, ownAccountKeyPrefix) != in.ownAccountInternal {
		// The own-account keys are the server's: no other create replays or reserves one.
		return ProviderAccount{}, &runErr{http.StatusUnprocessableEntity, "idempotency_key must not start with " + ownAccountKeyPrefix}
	}
	recordRef := strings.TrimSpace(in.ProviderRecordRef)
	if recordRef != "" && !in.Owner.IsZero() {
		return ProviderAccount{}, badRequest("a person's own sign-in account cannot bind a shared provider record")
	}
	if m.accountsRoot == "" {
		return ProviderAccount{}, ErrAccountsRootUnavailable
	}
	// Preparing an account for another person requires that person to be an active member
	// of this organization; non-members answer 404 before reserving an operation or home,
	// while retired/erased/retiring accounts are refused 409 by the directory fence below.
	if !in.Owner.IsZero() && !in.ownAccountInternal {
		if sr := m.standingFor(ctx); sr != nil {
			standing, err := sr.Standing(ctx, tenant, []model.ID{in.Owner})
			if err != nil {
				return ProviderAccount{}, errAccountHomeRetry
			}
			if s := standing[in.Owner]; !s.Member && s.Refusal() == nil && s.Retirement != model.RetirementRetired {
				return ProviderAccount{}, &runErr{http.StatusNotFound, "owner not found in this organization"}
			}
		}
	}
	// This transaction precedes root resolution, directory creation, mode changes, staging
	// and any other filesystem effect.
	reserve := func(sc store.Scope) error {
		profiles, ops, err := accountHomeAdmission(ctx, sc, tenant)
		if err != nil {
			return err
		}
		previous, found, err := accountOperationByKey(ctx, ops, env, key)
		if err != nil {
			return err
		}
		if found {
			return accountOperationIntent(previous, driver, name)
		}
		if recordRef != "" {
			keyOwner, err := validateRecordBinding(ctx, sc, driver, recordRef)
			if err != nil {
				return err
			}
			if keyOwner != "" {
				return errOwnedRecordBinding
			}
		}
		if !in.Owner.IsZero() && !in.AnotherOwn {
			exists, _, err := ownAccountsWithin(ctx, profiles, env, driver, in.Owner.String())
			if err != nil {
				return err
			}
			if exists {
				return conflictErr("you already have an account of this tool; retry the own-account request")
			}
		}
		root, err := plannedAccountRoot(m.accountsRoot)
		if err != nil {
			return ErrAccountsRootUnavailable
		}
		taken, err := accountReservedNames(ctx, sc, profiles, env)
		if err != nil {
			return err
		}
		allocated := name
		if allocated == "" {
			allocated, err = accountname.NextName(accountNameStem(driver), taken)
			if err != nil {
				return accountNameRefusal(err)
			}
		} else if taken[allocated] {
			return accountNameTaken(allocated)
		}
		ref := newProfileRef()
		if _, err := (accounthome.Custody{Tenant: tenant.String(), Environment: env, AccountRef: ref}).Relative(); err != nil {
			return accountHomeComponentRefusal(err)
		}
		_, err = ops.Create(ctx, model.Record{colHOKey: key, colHOEnv: env, colHODriver: driver, colHORequested: name, colHOName: allocated, colHORef: ref, colHORoot: root, colHOToken: string(model.NewID()), colHOState: "reserved"})
		return err
	}
	mutate := func(fn func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, fn) }
	if in.Owner.IsZero() {
		err = mutate(reserve)
	} else {
		err = auth.FencedWrite(ctx, m.standingFor(ctx), tenant, []model.ID{in.Owner}, auth.FenceDirectory, mutate,
			func(sc store.Scope, _ bool) error { return reserve(sc) })
		if _, refused := auth.FenceRefusalCode(err); refused {
			return ProviderAccount{}, &runErr{http.StatusConflict, err.Error()}
		}
	}
	if err != nil {
		var refusal *runErr
		if errors.As(err, &refusal) || errors.Is(err, store.ErrWorkspaceConfinement) {
			return ProviderAccount{}, err
		}
		return ProviderAccount{}, errAccountHomeRetry
	}
	if err := m.accountHomePoint("reserved"); err != nil {
		return ProviderAccount{}, errAccountHomeRetry
	}
	var out ProviderAccount
	register := func(sc store.Scope) error {
		profiles, ops, err := accountHomeAdmission(ctx, sc, tenant)
		if err != nil {
			return err
		}
		op, found, err := accountOperationByKey(ctx, ops, env, key)
		if err != nil {
			return err
		}
		if !found {
			return errAccountHomeRetry
		}
		if err := accountOperationIntent(op, driver, name); err != nil {
			return err
		}
		if op.String(colHOState) == "complete" {
			rec, err := findProfileRec(ctx, sc, op.String(colHORef))
			if err != nil {
				return err
			}
			if rec.String(colPPOwnerRef) != in.Owner.String() && !(in.Owner.IsZero() && rec.String(colPPOwnerRef) == "") { //nolint:staticcheck // QF1001: the positive pair names the one match without an owner, none asked and none stored
				return errAccountIntentChanged
			}
			if rec.String(colPPProviderRecordRef) != recordRef {
				return errAccountIntentChanged
			}
			out = accountFromRecord(rec)
			return nil
		}
		if op.String(colHOState) != "reserved" {
			return errAccountHomeRetry
		}
		if recordRef != "" {
			keyOwner, err := validateRecordBinding(ctx, sc, driver, recordRef)
			if err != nil {
				return err
			}
			if keyOwner != "" {
				return errOwnedRecordBinding
			}
		}
		homes, err := m.materializeAccountHome(tenant, op)
		if err != nil {
			return err
		}
		authSource := AuthSourceAccountHome
		sharedProvider := false
		if recordRef != "" {
			authSource = AuthSourceManagedInjection
			sharedProvider = in.SharedProvider && in.Owner.IsZero()
		}
		rec := model.Record{
			colPPRef: op.String(colHORef), colPPDriver: driver, colPPEnvRef: env,
			colPPConfigHome: homes[0], colPPUserHome: homes[1], colPPDisplayName: "",
			colPPState: ProfileActive, colPPHomeSlot: activeHomeSlot(env, driver, homes[0]),
			colPPAccountName: op.String(colHOName), colPPHomeMode: AccountHomeManaged,
			colPPHomeGeneration: int64(0), colPPIsolationLevel: AccountIsolationShared,
			colPPAuthSource: authSource, colPPSharedProvider: sharedProvider,
		}
		setIf(rec, colPPProviderRecordRef, recordRef)
		if !in.Owner.IsZero() {
			// A person's own login is theirs alone: its home is used by no other session.
			rec[colPPOwnerRef], rec[colPPIsolationLevel] = in.Owner.String(), AccountIsolationDedicated
		}
		created, err := profiles.Create(ctx, rec)
		if err != nil {
			return err
		}
		out = accountFromRecord(created)
		op[colHOState] = "complete"
		if _, err := ops.Update(ctx, op); err != nil {
			return err
		}
		return appendAccountAudit(ctx, sc, actor, "create", out)
	}
	if in.Owner.IsZero() {
		err = mutate(register)
	} else {
		// owner_ref lets the person act: the write pins their standing, as every fenced writer does.
		err = auth.FencedWrite(ctx, m.standingFor(ctx), tenant, []model.ID{in.Owner}, auth.FenceDirectory, mutate,
			func(sc store.Scope, _ bool) error { return register(sc) })
		if _, refused := auth.FenceRefusalCode(err); refused {
			return ProviderAccount{}, &runErr{http.StatusConflict, err.Error()}
		}
	}
	if err != nil {
		// Do not translate an arbitrary conflict into "name taken" and never roll
		// back the filesystem. The operation reservation remains the recovery owner.
		var refusal *runErr
		if errors.As(err, &refusal) || errors.Is(err, store.ErrWorkspaceConfinement) {
			return ProviderAccount{}, err
		}
		return ProviderAccount{}, errAccountHomeRetry
	}
	if err := m.accountHomePoint("committed"); err != nil {
		return ProviderAccount{}, errAccountHomeRetry
	}
	return out, nil
}

// CreateOwnProviderAccount makes actor's own account of a tool on this node, or returns the
// live one actor already has (created is false). The retry key is derived from the tenant,
// environment, tool and person, so two asks at once converge on one reservation and one
// account; it is a digest, so the journal stores no person's id.
func (m *Module) CreateOwnProviderAccount(ctx context.Context, actor auth.Principal, tenant model.TenantID, driverIn string) (ProviderAccount, bool, error) {
	owner := actor.UserID
	if owner.IsZero() {
		return ProviderAccount{}, false, forbiddenErr("only a person signed in with their own account has an own provider account")
	}
	driver, err := normalizeDriverKey(driverIn)
	if err != nil {
		return ProviderAccount{}, false, err
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderAccount{}, false, err
	}
	accounts, _, err := m.ListProviderAccounts(ctx, tenant, ProviderAccountFilter{EnvironmentRef: env, Driver: driver},
		model.Query{Filters: []model.Filter{eq(colPPOwnerRef, owner.String())}, Limit: accountNamePageSize})
	if err != nil {
		return ProviderAccount{}, false, err
	}
	for _, a := range accounts {
		if liveOwnAccount(a.State, a.AuthSource) {
			return a, false, nil
		}
	}
	// Every account listed is retired or runs on a key: the next one is a new account, with a
	// new reference and home. Its retry key counts them, so a replay of the first creation
	// never answers one of them, and two asks at once still meet on one key.
	account, err := m.CreateProviderAccount(ctx, actor, tenant, CreateProviderAccountInput{
		Driver: driver, EnvironmentRef: env, IdempotencyKey: ownAccountKey(tenant, env, driver, owner, len(accounts)), Owner: owner, ownAccountInternal: true,
	})
	if err != nil {
		return ProviderAccount{}, false, err
	}
	if account.State == ProfileRetired {
		// The account this key made was retired since this ask listed them: ask again.
		return ProviderAccount{}, false, &runErr{http.StatusConflict, "your own account of this tool was retired while it was being made; try again"}
	}
	return account, true, nil
}

// CreateAnotherOwnProviderAccount adds another profile of driver owned by the caller, with a
// home of its own, under name or the next free one (a person keeps several profiles of one
// tool, in every edition). key is the caller's retry key: the same key
// answers the same profile, and it is the caller's alone, since the stored key is derived
// from it and the owner.
func (m *Module) CreateAnotherOwnProviderAccount(ctx context.Context, actor auth.Principal, tenant model.TenantID, driverIn, name, key string) (ProviderAccount, error) {
	owner := actor.UserID
	if owner.IsZero() {
		return ProviderAccount{}, forbiddenErr("only a person signed in with their own account has an own provider account")
	}
	if !validAccountRetryKey(key) {
		return ProviderAccount{}, &runErr{http.StatusUnprocessableEntity, "idempotency_key must be 1 to 128 ASCII letters, digits, hyphens or underscores"}
	}
	driver, err := normalizeDriverKey(driverIn)
	if err != nil {
		return ProviderAccount{}, err
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderAccount{}, err
	}
	return m.CreateProviderAccount(ctx, actor, tenant, CreateProviderAccountInput{
		Driver: driver, Name: name, EnvironmentRef: env, Owner: owner, AnotherOwn: true, ownAccountInternal: true,
		IdempotencyKey: anotherOwnAccountKey(tenant, env, driver, owner, key),
	})
}

// anotherOwnAccountKey is the stored retry key of a person's further profile: the own-account
// prefix, so no other create replays or reserves it, over the caller's key and owner.
func anotherOwnAccountKey(tenant model.TenantID, env, driver string, owner model.ID, key string) string {
	sum := sha256.Sum256([]byte(tenant.String() + "\x00" + env + "\x00" + driver + "\x00" + owner.String() + "\x00profile\x00" + key))
	return ownAccountKeyPrefix + hex.EncodeToString(sum[:20])
}

// ownAccountKeyPrefix starts the retry key of a person's own account and no other.
const ownAccountKeyPrefix = "own-"

func validAccountRetryKey(key string) bool {
	if len(key) == 0 || len(key) > 128 {
		return false
	}
	for _, c := range key {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// accountHomePoint is a narrow interruption seam. Production leaves it nil;
// tests stop at the same committed/physical boundaries used by recovery.
func (m *Module) accountHomePoint(phase string) error {
	if m.accountHomeCheckpoint != nil {
		return m.accountHomeCheckpoint(phase)
	}
	return nil
}

// accountHomeComponentRefusal answers a custody tuple this node cannot turn into
// a directory. It is the caller's identities that are unusable, not the request
// body, so the refusal says which and carries no path.
func accountHomeComponentRefusal(err error) error {
	return &runErr{http.StatusUnprocessableEntity,
		"this account's home cannot be placed on this node: " + err.Error()}
}

// accountHomeRelative is the home an account read may carry: the directory under
// the accounts root for a home the product made, and nothing at all for an
// adopted home, which is the operator's own directory somewhere else. A tuple
// that cannot be expressed as a path is reported as no home rather than as a
// guess, because a reader is never handed a path the product cannot stand behind.
func accountHomeRelative(a ProviderAccount) string {
	rel, err := accounthome.RelativeFor(a.HomeMode, accounthome.Custody{
		Tenant: a.Tenant, Environment: a.EnvironmentRef, AccountRef: a.Ref,
	})
	if err != nil {
		return ""
	}
	return rel
}

// ownAccountKey is the retry key of a person's own account of a tool beside others: how many
// accounts of it they have that are retired or run on a key. The first key (others 0) is the
// one it always was.
func ownAccountKey(tenant model.TenantID, env, driver string, owner model.ID, others int) string {
	seed := tenant.String() + "\x00" + env + "\x00" + driver + "\x00" + owner.String()
	if others > 0 {
		seed += "\x00" + strconv.Itoa(others)
	}
	sum := sha256.Sum256([]byte(seed))
	return ownAccountKeyPrefix + hex.EncodeToString(sum[:20])
}
