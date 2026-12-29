// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	claudecompliance "github.com/olivaresai/olivares/connectors/claude-compliance"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// erasurewiring.go adapts the two RTBF seams only the composition root can
// provide: the ACCOUNT leg (engine users — user rows live in the system tenant
// behind store.AuthScope, unreachable from any module) and the
// PROVIDER leg (the Anthropic Compliance DELETE passthrough, whose
// dual-control gate needs the approval bridge and whose delete credential is
// operator-provisioned). Both stay honest when unconfigured: compliance keeps its
// not-attempted / not-wired defaults and every erasure receipt records the gap.
// The account leg and the erasure tombstones are every edition's: a restore applies
// every tombstoned erasure again through them (modules/schema/compliance), whichever
// build serves it. The provider leg runs only with the compliance module, which the
// licensed build carries (erasurewiring_enterprise.go); its configuration is read
// here in every edition, so a malformed file refuses the boot as before.

// ---- the account leg --------------------------------------------------------------

// accountEraserAdapter removes a tenant's hold on engine user accounts in the auth
// partition, and anonymizes the ones no other organization holds. It is constructed in
// buildModules (before the store exists) and late-bound to the store by boot() — the
// knowledgeGuard pattern.
type accountEraserAdapter struct {
	mu    sync.RWMutex
	st    store.Store
	authr *auth.Authenticator
	log   *slog.Logger
}

// use binds the adapter to the opened store and to the engine's authenticator,
// whose offboard wakes the engine's retirement pump.
func (a *accountEraserAdapter) use(st store.Store, authr *auth.Authenticator) {
	a.mu.Lock()
	a.st, a.authr = st, authr
	a.mu.Unlock()
}

var (
	_ complianceschema.AccountEraser      = (*accountEraserAdapter)(nil)
	_ complianceschema.AccountHoldChecker = (*accountEraserAdapter)(nil)
)

// handles are the store and the authenticator boot bound.
func (a *accountEraserAdapter) handles() (store.Store, *auth.Authenticator, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.st == nil || a.authr == nil {
		return nil, nil, errors.New("account eraser has no store handle yet (boot incomplete)")
	}
	return a.st, a.authr, nil
}

// AccountHeld answers an ErrErasureHeld when a legal hold of tenant names an account that
// matches one of refs, by any of the account's names (complianceschema.AccountHoldChecker).
func (a *accountEraserAdapter) AccountHeld(ctx context.Context, tenant model.TenantID, refs []string) error {
	st, _, err := a.handles()
	if err != nil {
		return err
	}
	for _, ref := range refs {
		user, found, err := accountByRef(ctx, st, ref)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			return complianceschema.AccountHeld(ctx, sc, accountNames(tenant, user))
		}); err != nil {
			return err
		}
	}
	return nil
}

// accountNames is every name tenant may know the account by, as its retirement asks for them.
func accountNames(tenant model.TenantID, user model.User) auth.RetirementRequest {
	return auth.RetirementRequest{Tenant: tenant, User: user.ID, Email: user.Email, ExternalID: user.ExternalID}
}

// accountByRef is the account one identifier of a data subject names (findUserByRef).
func accountByRef(ctx context.Context, st store.Store, ref string) (user model.User, found bool, err error) {
	err = st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		user, found, err = findUserByRef(ctx, as, ref)
		return err
	})
	return user, found, err
}

// EraseAccount acts on every account matching one of the subject's identifiers
// (an email — matched normalized — or a user id). The rules, in order:
//
//   - a superadmin account is REFUSED (operational safety: an RTBF case against the
//     operator's own root account is a manual, deliberate ceremony);
//   - a legal hold that names the account by any of its names, not only by the
//     identifier the request gave, stops the erasure (complianceschema.ErrErasureHeld)
//     before anything of the account is touched;
//   - every other account is removed from the tenant (the scoped offboard: its
//     membership, group rows, tenant tokens and tenant sessions here, with the
//     exclusion), and an account no other organization holds is anonymized in place:
//     its email, name, directory attributes and ways in go, its id stays for the
//     ledger (auth.EraseFromTenant). An account another organization holds keeps its
//     global record until an erasure runs when no one else holds it, and the receipt
//     says so.
//
// Each account runs in its own auth-partition transaction with a system-tenant
// self-audit (ids only — the erased email never appears). When a later
// identifier fails, the outcome returned with the error still reports what the
// earlier ones committed; a re-execution repeats none of them, because an
// anonymized account no longer has the email, and an offboard of an account
// already removed writes nothing, except that it takes over the record of a
// removal that was not an erasure (core/auth tenant_authority.go scopedOffboard).
func (a *accountEraserAdapter) EraseAccount(ctx context.Context, tenant model.TenantID, refs []string, requestedBy, requestedByKind string) (complianceschema.AccountEraseOutcome, error) {
	st, authr, err := a.handles()
	if err != nil {
		return complianceschema.AccountEraseOutcome{}, err
	}
	if requestedByKind == "" {
		requestedByKind = model.ActorSystem
	}
	out := complianceschema.AccountEraseOutcome{Attempted: true}
	var notes []string
	finish := func() complianceschema.AccountEraseOutcome {
		if len(notes) == 0 {
			notes = append(notes, "no matching engine account")
		}
		out.Detail = strings.Join(notes, "; ")
		return out
	}
	seen := map[model.ID]bool{} // the email and the id of one account are one account
	for _, ref := range refs {
		user, found, err := accountByRef(ctx, st, ref)
		if err != nil {
			return finish(), err
		}
		if !found {
			// The account may have been anonymized by another organization that held it:
			// this one's invitations to the address are still its own to erase.
			if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
				return authr.EraseInvitations(ctx, as, ref, tenant)
			}); err != nil {
				return finish(), err
			}
			continue
		}
		if seen[user.ID] {
			continue
		}
		seen[user.ID] = true
		switch {
		case user.IsSuperadmin:
			notes = append(notes, "a matching superadmin account was refused (manual ceremony required)")
			continue
		case auth.AccountErased(user):
			notes = append(notes, "a matching account was already anonymized")
			continue
		}
		// What only the account's own names find is asked before they go.
		names := accountNames(tenant, user)
		var policies, identities int
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			if err := complianceschema.AccountHeld(ctx, sc, names); err != nil {
				return err
			}
			var err error
			policies, identities, err = governance.AccountNamed(ctx, sc, names)
			return err
		}); err != nil {
			return finish(), err
		}
		var erased auth.AccountErasure
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			var err error
			if erased, err = authr.EraseFromTenant(ctx, as, user, tenant); err != nil {
				return err
			}
			action, meta := "auth.user.erase.tenant_hold", map[string]any{"tenant": tenant.String(), "reason": "rtbf"}
			if erased.Anonymized {
				action = "auth.user.erase"
				maps.Copy(meta, erased.Retired)
			}
			_, err = as.Audit().Append(ctx, model.AuditDraft{
				Actor: requestedBy, ActorKind: requestedByKind, Action: action,
				TargetKind: "core.user", TargetID: user.ID, Meta: meta,
			})
			return err
		}); err != nil {
			return finish(), err
		}
		if erased.Anonymized {
			out.Erased++
		}
		notes = append(notes, accountErasureNote(erased, policies, identities))
	}
	return finish(), nil
}

// The two things a tenant's erasure can do to a matching account, as its receipt says them.
const (
	accountAnonymizedNote = "a matching account was anonymized in place: its e-mail, its name and every way to sign in are gone, " +
		"and its id stays for the audit ledger"
	accountContainmentNote = "a matching account was removed from this organization; this organization does not hold it alone, " +
		"so its e-mail and name stay until an erasure runs when no one else holds it"
)

// accountErasureNote is the receipt's sentence for one account: what was done to it, and what
// the erasure leaves for a person to do. Counts and reasons, never an identifier.
func accountErasureNote(erased auth.AccountErasure, policies, identities int) string {
	note := accountContainmentNote
	if erased.Anonymized {
		note = accountAnonymizedNote
		if erased.Directory {
			note += "; while the organization's directory still lists this person, their next sign-in makes a new account, so remove them there"
		}
		if erased.SystemTokens > 0 {
			note += fmt.Sprintf("; it still owns %d live token(s) with the system role, which only the deployment's administrator revokes", erased.SystemTokens)
		}
	}
	if policies+identities > 0 {
		note += fmt.Sprintf("; %d policy revision(s) in force and %d agent identity record(s) of this organization still name the person: edit them",
			policies, identities)
	}
	return note
}

// eqFilter is a tiny model.Filter helper for the auth queries below.
func eqFilter(col string, val any) model.Filter {
	return model.Filter{Column: col, Op: model.OpEq, Value: val}
}

// findUserByRef resolves an identifier to a user: by normalized email, by id, and
// by the ledger actor-ref form "user:<id>" (the alias shape the runbook documents).
func findUserByRef(ctx context.Context, as store.AuthScope, ref string) (model.User, bool, error) {
	email := strings.ToLower(strings.TrimSpace(ref))
	users, _, err := as.Users().List(ctx, model.Query{
		Filters: []model.Filter{eqFilter("email", email)}, Limit: 1,
	})
	if err != nil {
		return model.User{}, false, err
	}
	if len(users) > 0 {
		return users[0], true, nil
	}
	id := strings.TrimSpace(ref)
	if rest, ok := strings.CutPrefix(id, "user:"); ok {
		id = rest
	}
	user, err := as.Users().Get(ctx, model.ID(id))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return model.User{}, false, nil
		}
		return model.User{}, false, err
	}
	return user, true, nil
}

// ---- the provider leg's configuration ---------------------------------------------

// claudeEraserConfig is the operator provisioning of the RTBF actuator
// (OLIVARES_CLAUDE_ERASER_CONFIG, an operator-secret JSON file — the
// loadNHIActuatorsConfig pattern). delete_key is the delete:compliance_user_data
// Compliance Access Key; read_key the read:compliance_user_data key the
// enumeration uses; allowlist the deny-by-default (target, subjects) grants the
// connector PEP enforces (subjects "*" grants any subject of that target).
type claudeEraserConfig struct {
	BaseURL   string                            `json:"base_url"`
	Version   string                            `json:"version"`
	DeleteKey string                            `json:"delete_key"`
	ReadKey   string                            `json:"read_key"`
	Allowlist []claudecompliance.EraseAllowRule `json:"allowlist"`
}

func loadClaudeEraserConfig(_ *slog.Logger) (claudeEraserConfig, error) {
	path := osGetenv("OLIVARES_CLAUDE_ERASER_CONFIG")
	if path == "" {
		return claudeEraserConfig{}, nil
	}
	var cfg claudeEraserConfig
	if err := loadOperatorJSONConfig("OLIVARES_CLAUDE_ERASER_CONFIG", path, &cfg); err != nil {
		return claudeEraserConfig{}, err
	}
	return cfg, nil
}

// ---- the erasure tombstones -------------------------------------------------------

// The tombstone log and its key live in the data dir and never in a DR bundle
// (custodyKeyFiles names neither), so no restore overwrites them.
const (
	erasureTombstoneFile    = "erasure-tombstones.jsonl"
	erasureTombstoneKeyFile = "erasure-tombstone.key"
)

// erasureTombstoneLog is complianceschema.TombstoneLog over an append-only JSON-lines
// file in the data dir.
type erasureTombstoneLog struct {
	dir string
	mu  sync.Mutex
}

var _ complianceschema.TombstoneLog = (*erasureTombstoneLog)(nil)

// Key mints the key only for a data dir that holds no tombstone yet: tombstones
// copied to another host without their key cannot be opened by a new one. A key file a
// power cut left without a whole key is replaced the same way, only while no tombstone
// was written under it (sealerkeys.go): a file that holds anything is kept aside. An interrupted
// rotation is settled first (cmd_keys_rotate_erasure.go), so the key is the one that opens the log.
func (l *erasureTombstoneLog) Key() ([]byte, error) {
	if _, err := l.settle(); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(l.dir, erasureTombstoneKeyFile)
	logPath := filepath.Join(l.dir, erasureTombstoneFile)
	state := sealerKeyFileState(keyPath)
	if state == keyFileWhole || state == keyFileUnusable {
		return loadOrCreateAEADKey(keyPath)
	}
	fi, err := os.Stat(logPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && fi.Size() > 0 {
		if state == keyFileMissing {
			return nil, fmt.Errorf("%s holds erasure tombstones but %s is missing: copy it from the data dir that wrote them", logPath, keyPath)
		}
		return nil, fmt.Errorf("%s holds erasure tombstones but %s holds no whole key: copy it from the data dir that wrote them, or from a copy of this one", logPath, keyPath)
	}
	if _, err := setAsideKeyFile(keyPath); err != nil {
		return nil, err
	}
	return loadOrCreateAEADKey(keyPath)
}

// Append writes one line and syncs it before it returns.
func (l *erasureTombstoneLog) Append(t complianceschema.ErasureTombstone) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(l.dir, erasureTombstoneFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// All reads every tombstone; a line it cannot parse is an error, never skipped.
func (l *erasureTombstoneLog) All() ([]complianceschema.ErasureTombstone, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(l.dir, erasureTombstoneFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []complianceschema.ErasureTombstone
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var t complianceschema.ErasureTombstone
		if err := json.Unmarshal(line, &t); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", erasureTombstoneFile, i+1, err)
		}
		out = append(out, t)
	}
	return out, nil
}
