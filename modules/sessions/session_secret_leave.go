// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"sort"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A PERSON WHO LEAVES WHAT A GRANT CAME THROUGH.
//
// A grant on a secret that agents use may be made to a group or a department, and a grant may
// reach its end date. Removing the grant stops the sessions started under it at once
// (StopForRevokedSecret); a person who leaves the group, by an administrator's act or by the
// directory, or a grant that lapses, changes no grant, so nothing would ask. The owner pass of
// the lifecycle sweep asks instead: each pass, a live run that holds a binding for a grant asks
// whether its launcher is still granted that secret, and one that is not is stopped through the
// same stop, with the same sentence. Every path that takes a person out of a group is covered
// the same way, because the question is asked of who the person is now, not of the act.

// lostSecret is the first secret the run holds through a grant that no longer covers its
// launcher, or "". A question that fails answers "" with its error: the pass asks again next
// time, and the use of the secret itself is still asked at each use.
func (h secretHold) lostSecret(ctx context.Context) (string, error) {
	if len(h.secrets) == 0 {
		return "", nil
	}
	if h.granted == nil {
		return h.secrets[0], nil
	}
	granted, err := h.granted(ctx)
	if err != nil {
		return "", err
	}
	still := make(map[string]bool, len(granted))
	for _, g := range granted {
		still[g.Secret] = true
	}
	for _, name := range h.secrets {
		if !still[name] {
			return name, nil
		}
	}
	return "", nil
}

// stopForLostSecret stops lr when it holds a binding for a secret its launcher is no longer
// granted, with the sentence that says which (revokedSecretStop), and reports whether it did.
func (m *Module) stopForLostSecret(ctx context.Context, lr *liveRun) bool {
	secret, err := lr.secretHold.lostSecret(ctx)
	if err != nil {
		m.warnf("sessions: the secrets a session holds through a grant could not be asked", "run_ref", lr.runRef, "cause", errorCause(err, "read_failed"))
		return false
	}
	if secret == "" {
		return false
	}
	m.stopForSecret(lr, secret)
	return true
}

// stopForSecret stops lr because its launcher is no longer granted secret. The sentence is
// recorded as the stop's reason first, as stopPipelineRun does, so the stopped session says
// why, not "stopped on request"; a stop already under way keeps its own reason.
func (m *Module) stopForSecret(lr *liveRun, secret string) {
	m.stopForReason(lr, revokedSecretStop(secret), RevokedSecretGrant)
}

// stopForReason starts the stop of lr with detail as its recorded reason and returns: the
// process ends off this path. revoked says what takes the session from its launcher, "" when
// nothing does (session_revoked.go).
func (m *Module) stopForReason(lr *liveRun, detail string, revoked SessionRevocationCause) {
	lr.mu.Lock()
	if !lr.stopRequested && !lr.finalized {
		lr.stopReason, lr.revoked = detail, revoked
	}
	lr.mu.Unlock()
	go m.stopOwnedRun(lr, detail, revoked)
}

// SecretsOfLauncher returns, sorted and by name only, every secret the sessions user started
// in tenant were given: an administrator's attach, whose value entered the session, and a
// binding kept for a grant. It is what an organization replaces once that person leaves, so the
// composition root asks it before a removal ends their reach (core/auth ToReplace). The run
// rows are kept after a removal, so it answers the same afterwards. It opens no value.
func (m *Module) SecretsOfLauncher(ctx context.Context, tenant model.TenantID, user model.ID) ([]string, error) {
	seen := map[string]bool{}
	err := m.runtimeData(ctx).View(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		return eachRow(ctx, runs, []model.Filter{eq(colRunLauncherUserID, user.String())}, func(row model.Record) error {
			refs, err := decodeSecretEnv(row.String(colRunSecretEnv))
			if err != nil {
				return err
			}
			for _, ref := range refs {
				seen[ref.Secret] = true
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}
