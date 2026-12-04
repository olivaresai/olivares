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
	"os"
	"path/filepath"
	"strings"
	"sync"

	claudecompliance "github.com/olivaresai/olivares/connectors/claude-compliance"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// erasurewiring.go adapts the two RTBF seams only the composition root can
// provide: the ACCOUNT leg (the tenant's own hold on engine users — user rows live
// in the system tenant behind store.AuthScope, unreachable from any module) and the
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
// partition. It is constructed in buildModules (before the store exists) and
// late-bound to the store by boot() — the knowledgeGuard pattern.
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

var _ complianceschema.AccountEraser = (*accountEraserAdapter)(nil)

// EraseAccount acts on every account matching one of the subject's identifiers
// (an email — matched normalized — or a user id). The rules, in order:
//
//   - a superadmin account is REFUSED (operational safety: an RTBF case against the
//     operator's own root account is a manual, deliberate ceremony);
//   - every other account keeps its global record, whatever its custody: the
//     tenant's erasure removes only what the tenant holds (the scoped offboard:
//     its membership, group rows, tenant tokens and tenant sessions here, with
//     the exclusion), and the receipt says the global record waits for the
//     deployment's erasure ceremony. One tenant cannot prove on its own that no
//     other tenant still relies on an account, so no tenant erasure anonymizes
//     one.
//
// Each account runs in its own auth-partition transaction with a system-tenant
// self-audit (ids only — the erased email never appears). When a later
// identifier fails, the outcome returned with the error still reports what the
// earlier ones committed; a re-execution repeats none of them, because an
// offboard of an account already removed writes nothing, except that it takes
// over a record a directory's withdrawal wrote, so the directory listing the
// person again does not re-admit them (core/auth external_readmit.go).
func (a *accountEraserAdapter) EraseAccount(ctx context.Context, tenant model.TenantID, refs []string, requestedBy, requestedByKind string) (complianceschema.AccountEraseOutcome, error) {
	a.mu.RLock()
	st, authr := a.st, a.authr
	a.mu.RUnlock()
	if st == nil || authr == nil {
		return complianceschema.AccountEraseOutcome{}, errors.New("account eraser has no store handle yet (boot incomplete)")
	}
	if requestedByKind == "" {
		requestedByKind = model.ActorSystem
	}
	offboarder, err := auth.NewSystemOperator("erasure", "a tenant's erasure request")
	if err != nil {
		return complianceschema.AccountEraseOutcome{}, err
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
	for _, ref := range refs {
		var note string
		err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			note = ""
			user, found, err := findUserByRef(ctx, as, ref)
			if err != nil || !found {
				return err
			}
			if user.IsSuperadmin {
				note = "a matching superadmin account was refused (manual ceremony required)"
				return nil
			}
			if _, err := authr.OffboardFromTenant(ctx, as, offboarder, user.ID, tenant, "erasure"); err != nil {
				return err
			}
			if _, err := as.Audit().Append(ctx, model.AuditDraft{
				Actor: requestedBy, ActorKind: requestedByKind, Action: "auth.user.erase.tenant_hold",
				TargetKind: "core.user", TargetID: user.ID,
				Meta: map[string]any{"tenant": tenant.String(), "reason": "rtbf"},
			}); err != nil {
				return err
			}
			note = accountContainmentNote
			return nil
		})
		if err != nil {
			return finish(), err
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	return finish(), nil
}

// accountContainmentNote is what a tenant's erasure receipt says about a
// matching account: the tenant's own hold on it is gone, and its global record
// is left for the deployment's erasure ceremony.
const accountContainmentNote = "a matching account's membership in this tenant was removed; " +
	"its global record waits for the deployment's erasure ceremony"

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
// copied to another host without their key cannot be opened by a new one.
func (l *erasureTombstoneLog) Key() ([]byte, error) {
	keyPath := filepath.Join(l.dir, erasureTombstoneKeyFile)
	if _, err := os.Stat(keyPath); errors.Is(err, fs.ErrNotExist) {
		fi, err := os.Stat(filepath.Join(l.dir, erasureTombstoneFile))
		if err == nil && fi.Size() > 0 {
			return nil, fmt.Errorf("%s holds erasure tombstones but %s is missing: copy it from the data dir that wrote them",
				filepath.Join(l.dir, erasureTombstoneFile), keyPath)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	} else if err != nil {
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
