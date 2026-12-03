// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestARunThatEndedAfterALostHandleDoesNotHoldTheRemoval: a run whose handle an
// engine lost (handle_lost_unconfirmed), and that was then resumed and ended with an
// observed exit, reads as ended: what holds a removal is what is true of the run now, not
// any event it ever had. The person's own account home goes with the removal, and nothing
// holds it.
func TestARunThatEndedAfterALostHandleDoesNotHoldTheRemoval(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			m, st, tenant, req, ref, home := unobservedExitRemoval(t, be, "lost-handle-resumed")
			defer st.Close()
			seedProfileRunRows(t, st, tenant, ref, "run-resumed")
			accountRetirementSet(t, st, tenant, runKind, colRunRef, "run-resumed", colRunLauncherUserID, req.User.String())
			seedRunLedger(t, st, tenant, "run-resumed", "",
				ledgerEntry{event: "stopped", observation: obsHandleLostUnconfirmed, launch: model.NewID()},
				ledgerEntry{event: "resumed"},
				ledgerEntry{event: "stopped", observation: obsProcessExitObserved, launch: model.NewID()})

			got, err := m.RetirementStep().RetireUser(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Blocking) != 0 {
				t.Errorf("a run that ended with an observed exit holds the removal: %v", got.Blocking)
			}
			if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the person's login home is still on disk: %v", err)
			}
			if row := acctRow(t, m, tenant, ref); row.String(colPPState) != ProfileRetired {
				t.Errorf("the person's own account = %q, want retired", row.String(colPPState))
			}
		})
	}
}

// unobservedExitRemoval is a removal of a person who owns one managed account.
func unobservedExitRemoval(t *testing.T, be profileBackend, slug string) (*Module, store.Store, model.TenantID, auth.RetirementRequest, string, string) {
	t.Helper()
	m, st := openProfileModule(t, be, nil)
	m.AccountSignIn = &recordingSignIn{}
	tenant := ensureTenant(t, st, slug)
	root := acctHomeRoot(t, m)
	r := newAcctAPI(m, st, tenant).create("claude", "")
	if r.code != 201 {
		t.Fatalf("create = %d %s", r.code, r.raw)
	}
	ref := r.body["account_ref"].(string)
	req, _ := accountRetirementRequest(t, st, tenant)
	accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", ref, "owner_ref", req.User.String())
	return m, st, tenant, req, ref, acctCustodyDir(root, tenant, ref)
}

// ledgerEntry is one seeded event of a run's ledger; observation and launch are set only on
// a terminal one.
type ledgerEntry struct {
	event       string
	observation string
	launch      model.ID
}

// seedRunLedger ends a stored run (stopped), records identity as the process it launched
// last (empty for none), and appends entries to its ledger in order.
func seedRunLedger(t *testing.T, st store.Store, tenant model.TenantID, runRef, identity string, entries ...ledgerEntry) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rows, _, err := runs.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 2})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return errors.New("no single run " + runRef)
		}
		rows[0][colState] = stateStopped
		rows[0][colLastEventSeq] = int64(len(entries))
		if identity != "" {
			rows[0][colRunProcessIdentity] = identity
		}
		if _, err := runs.Update(ctx, rows[0]); err != nil {
			return err
		}
		events, err := sc.Ext(runEventKind)
		if err != nil {
			return err
		}
		const at = "2026-11-13T00:00:00Z"
		for i, e := range entries {
			seq := int64(i + 1)
			sum := runEventPayloadHash(runRef, seq, e.event, "", "", "", at)
			row := model.Record{
				colEvRunRef: runRef, colEvSeq: seq, colEvAt: at, colEvEvent: e.event,
				colEvPayloadHash: hex.EncodeToString(sum[:]), colEvAuditSeq: int64(0),
			}
			if e.observation != "" {
				row[colEvTerminalObservation] = e.observation
			}
			if !e.launch.IsZero() {
				row[colEvRetiredLaunchID] = e.launch.String()
			}
			if _, err := events.Create(ctx, row); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
