// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The names of the variables a session was forwarded are on its row (env_allow_names), and no
// read of a run answers them: not the run, not the list, to its launcher or to an administrator.
func TestNoReadOfARunAnswersTheNamesOfTheVariablesItWasForwarded(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		m := New()
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "env-allow-names")
		editor := h.userToken(admin, tenant, "e@names.io", auth.RoleEditor)
		seedRunRows(t, h.st, tenant, stateCleaned, "run-fwd", "run-fwd-admin")
		launchedBy(t, h, tenant, editor, "run-fwd")
		launchedBy(t, h, tenant, admin, "run-fwd-admin")
		const name = "DEPLOY_TOKEN_OF_THE_TEAM"
		if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			for _, ref := range []string{"run-fwd", "run-fwd-admin"} {
				rec, err := findRunRec(context.Background(), repo, ref)
				if err != nil {
					return err
				}
				rec[colRunEnvAllow] = `["` + name + `"]`
				if _, err = repo.Update(context.Background(), rec); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			who, token, ref string
		}{
			{"its launcher", editor, "run-fwd"},
			{"an administrator", admin, "run-fwd-admin"},
		} {
			for _, path := range []string{"/v1/m/sessions/runs/" + tc.ref, "/v1/m/sessions/runs"} {
				r := h.do("GET", path, tc.token, tenantHdr(tenant))
				if r.code != http.StatusOK {
					t.Fatalf("%s reads %s = %d %s", tc.who, path, r.code, r.raw)
				}
				if strings.Contains(r.raw, name) || strings.Contains(r.raw, "env_allow") {
					t.Fatalf("%s reads %s and gets the forwarded names: %s", tc.who, path, r.raw)
				}
			}
		}
	})
}

// Giving up the mask of a session that cannot complete: what can be masked is masked once more,
// what cannot stays listed for good, and the account goes with the values it kept sealed, so no
// start tries again. A dry run changes nothing; another organization and a name that is no
// session's are refused.
func TestGivingUpTheMaskOfASessionListsTheRestForGoodAndRemovesItsAccount(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		withForwardedValue(t)
		f, _ := newKeptFixture(t)
		actor := "user:" + model.NewID().String()
		run, handed := f.start(t, f.profile.Ref, actor, forwardVariable)
		_, config := homeOf(t, handed)
		store := filepath.Join(config, "projects", "-work", "store.db")
		release := heldStoreWith(t, store, forwardedCanary)
		// What the mask can never finish: a file it cannot rewrite.
		unwritable := filepath.Join(config, "projects", "-work", "blob.bin")
		if err := os.WriteFile(unwritable, append([]byte{0, 1, 2}, forwardedCanary...), 0o600); err != nil {
			t.Fatal(err)
		}
		f.end(t, run, actor)
		release()
		if _, _, ok := f.account(t, run); !ok {
			t.Fatal("the account of a session whose mask did not complete went")
		}

		ctx := context.Background()
		if _, err := f.m.GiveUpRunMask(ctx, model.NewTenantID(), run, false); !errors.Is(err, errNoMaskToGiveUp) {
			t.Fatalf("another organization gives up the mask = %v, want %v", err, errNoMaskToGiveUp)
		}
		if _, err := f.m.GiveUpRunMask(ctx, f.tenant, "../"+run, false); err == nil {
			t.Fatal("a name that is no session's was accepted")
		}
		dry, err := f.m.GiveUpRunMask(ctx, f.tenant, run, true)
		if err != nil || dry.Removed || !slices.Contains(dry.Listed, store) || len(dry.Paths) == 0 {
			t.Fatalf("dry run = %+v, %v; want the paths and what is listed, nothing removed", dry, err)
		}
		if _, _, ok := f.account(t, run); !ok {
			t.Fatal("a dry run removed the account")
		}
		if !heldValue(t, store, forwardedCanary) {
			t.Fatal("a dry run masked the store")
		}

		got, err := f.m.GiveUpRunMask(ctx, f.tenant, run, false)
		if err != nil || !got.Removed || got.Complete || !slices.Contains(got.Listed, unwritable) || slices.Contains(got.Listed, store) {
			t.Fatalf("give up = %+v, %v; want the store masked, the file it cannot rewrite listed, the account removed", got, err)
		}
		if heldValue(t, store, forwardedCanary) {
			t.Fatal("the store the session's end could not mask was not masked when the mask was given up")
		}
		if _, raw, ok := f.account(t, run); ok {
			t.Fatalf("the account stayed after the mask was given up: %s", raw)
		}
		// For good: the next start does not try again, and the file stays listed while it is there.
		f.crashAndStartAgain(t)
		listed, err := UnprovenToolFiles(f.m.engineDataDir())
		if err != nil || !slices.ContainsFunc(listed, func(u UnprovenToolFile) bool { return u.Path == unwritable && u.Run == run }) {
			t.Fatalf("listed after the next start = %+v, %v; want the file it cannot rewrite, for good", listed, err)
		}
		if again, err := f.m.GiveUpRunMask(ctx, f.tenant, run, false); err != nil || !slices.Contains(again.Listed, unwritable) {
			t.Fatalf("giving up again with the file still listed = %+v, %v; want what is listed said again", again, err)
		}
		// No later session's mask takes it off the list, or lists it as its own: a later session
		// of the home writes the file again and ends.
		later, _ := f.start(t, f.profile.Ref, actor, forwardVariable)
		if err := os.WriteFile(unwritable, append([]byte{0, 1, 2}, forwardedCanary...), 0o600); err != nil {
			t.Fatal(err)
		}
		f.end(t, later, actor)
		listed, err = UnprovenToolFiles(f.m.engineDataDir())
		if err != nil || !slices.ContainsFunc(listed, func(u UnprovenToolFile) bool { return u.Path == unwritable && u.Run == run && u.GivenUp }) {
			t.Fatalf("listed after a later session of the home = %+v, %v; want the file still listed for good under the session given up", listed, err)
		}
		if err := os.Remove(unwritable); err != nil {
			t.Fatal(err)
		}
		if _, err := f.m.GiveUpRunMask(ctx, f.tenant, run, false); !errors.Is(err, errNoMaskToGiveUp) {
			t.Fatalf("giving up a mask with nothing left = %v, want %v", err, errNoMaskToGiveUp)
		}
	})
}

// A session that still runs keeps its mask: it is done when the session ends.
func TestTheMaskOfASessionThatStillRunsCannotBeGivenUp(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		withForwardedValue(t)
		f, _ := newKeptFixture(t)
		actor := "user:" + model.NewID().String()
		run, _ := f.start(t, f.profile.Ref, actor, forwardVariable)
		_, err := f.m.GiveUpRunMask(context.Background(), f.tenant, run, false)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusConflict {
			t.Fatalf("give up while the session runs = %v, want 409", err)
		}
		f.end(t, run, actor)
	})
}

// A store a session held when variables forwarded by hand were masked is masked again, with the
// very values, when that session ends, and its entry leaves the list; the values are kept sealed
// meanwhile, where no backup carries them, and go with it.
func TestAStoreHeldWhenForwardedVariablesWereMaskedByHandIsMaskedAgainWhenItsHolderEnds(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		withForwardedValue(t)
		f, logged := newKeptFixture(t)
		prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
		actor := "user:" + model.NewID().String()
		holder, handed := f.start(t, prof.Ref, actor, nil)
		_, config := homeOf(t, handed)
		store := filepath.Join(config, "projects", "-work", "store.db")
		release := heldStoreWith(t, store, forwardedCanary)

		ctx := context.Background()
		report, err := f.m.MaskForwardedVariables(ctx, f.tenant, []string{"SESSION_VALUE_TEST_REGION"}, false)
		if err != nil || !slices.Contains(report.Unproven, store) {
			t.Fatalf("mask by hand with the store held = %+v, %v; want the store unproven", report, err)
		}
		listed, _ := UnprovenToolFiles(f.m.engineDataDir())
		if !slices.ContainsFunc(listed, func(u UnprovenToolFile) bool { return u.Path == store && u.Run == forwardedValuesByHandRun }) {
			t.Fatalf("listed = %+v; want the held store under %s", listed, forwardedValuesByHandRun)
		}
		kept, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
		if err != nil || !slices.ContainsFunc(kept, func(v []byte) bool { return string(v) == forwardedCanary }) {
			t.Fatalf("the values a backup masks with = %d, %v; want the value of the pending mask", len(kept), err)
		}
		// The variable changes in the server's environment meanwhile: the store is masked of the
		// value it was masked by hand of.
		t.Setenv("SESSION_VALUE_TEST_REGION", rotatedForwarded)
		release()
		f.end(t, holder, actor)
		if heldValue(t, store, forwardedCanary) {
			t.Fatal("the held store was not masked again when its holder ended")
		}
		listed, _ = UnprovenToolFiles(f.m.engineDataDir())
		if slices.ContainsFunc(listed, func(u UnprovenToolFile) bool { return u.Path == store }) {
			t.Fatalf("the store's entry stayed listed after its mask completed: %+v", listed)
		}
		kept, err = KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
		if err != nil || len(kept) != 0 {
			t.Fatalf("values kept after the pending mask completed = %d, %v; want none", len(kept), err)
		}
		refuseInClear(t, "the engine's log", []byte(logged.String()), forwardedCanary)
	})
}

// Deleting session A while session B still runs in a shared sign-in home must not wipe A's sealed
// tool-files.json or mark the shared store GivenUp: true. A's sealed account stays intact for
// backups (KeptRunValues), crash recovery, and B's end (which masks the shared store and clears
// A's listing cleanly). Giving up A's mask while B holds the shared home is refused with 409.
func TestRV4DeleteSessionWhileHolderRunsWipesSealedAccount(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		for _, crash := range []bool{false, true} {
			name := "holder ends cleanly after delete"
			if crash {
				name = "engine crashes after delete before holder ends"
			}
			t.Run(name, func(t *testing.T) {
				withForwardedValue(t)
				f, _ := newKeptFixture(t)
				prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
				actor := "user:" + model.NewID().String()
				first, handedA := f.start(t, prof.Ref, actor, forwardVariable)
				second, _ := f.start(t, prof.Ref, actor, forwardVariable)
				_, config := homeOf(t, handedA)
				storePath := filepath.Join(config, "projects", "-work", "opencode.db")
				release := heldStoreWith(t, storePath, forwardedCanary)

				// Session A ends while B still runs in the shared home: A hands its mask to B and
				// keeps its sealed account.
				f.end(t, first, actor)
				ctx := context.Background()
				if _, _, ok := f.account(t, first); !ok {
					t.Fatal("A's sealed account missing before delete")
				}
				keptBefore, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
				if err != nil || len(keptBefore) != 2 {
					t.Fatalf("keptBefore = %d (%v), want 2", len(keptBefore), err)
				}

				// Clean and delete A while B still holds the shared home.
				if _, err := f.m.cleanupRun(ctx, f.tenant, first, actor, string(model.ActorUser)); err != nil {
					t.Fatalf("cleanup A: %v", err)
				}
				if _, err := f.m.deleteRunLeaving(ctx, f.tenant, first, actor, string(model.ActorUser)); err != nil {
					t.Fatalf("delete A: %v", err)
				}

				if _, _, ok := f.account(t, first); !ok {
					t.Fatal("deleting A while B holds the shared home wiped A's sealed account")
				}
				keptAfterDelete, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
				if err != nil || len(keptAfterDelete) != 2 {
					t.Fatalf("keptAfterDelete = %d (%v), want 2 (A's sealed value lost on delete)", len(keptAfterDelete), err)
				}
				listedAfterDelete, err := UnprovenToolFiles(f.m.engineDataDir())
				if err != nil || len(listedAfterDelete) == 0 {
					t.Fatalf("listedAfterDelete = %+v (%v), want A's shared files still listed", listedAfterDelete, err)
				}
				for _, u := range listedAfterDelete {
					if u.GivenUp {
						t.Fatalf("deleting A poisoned unproven entry as GivenUp: %+v", u)
					}
				}
				// Even an explicit admin give-up is refused while B holds the shared home.
				if _, gerr := f.m.GiveUpRunMask(ctx, f.tenant, first, false); gerr == nil {
					t.Fatal("GiveUpRunMask succeeded while holder B still runs in the shared home, want 409")
				} else {
					var re *runErr
					if !errors.As(gerr, &re) || re.status != http.StatusConflict {
						t.Fatalf("GiveUpRunMask while holder B runs = %v, want 409", gerr)
					}
				}

				release()
				if crash {
					t.Setenv("SESSION_VALUE_TEST_REGION", rotatedForwarded)
					f.crashAndStartAgain(t)
				} else {
					f.end(t, second, actor)
				}
				if heldValue(t, storePath, forwardedCanary) {
					t.Fatal("forwarded value still in shared store after holder ended / crash recovery")
				}
				listedAfterBEnd, err := UnprovenToolFiles(f.m.engineDataDir())
				if err != nil || len(listedAfterBEnd) != 0 {
					t.Fatalf("listedAfterBEnd = %+v (%v), want 0 (entry stayed stuck/poisoned)", listedAfterBEnd, err)
				}
				if _, raw, ok := f.account(t, first); ok {
					t.Fatalf("A's account outlived completed mask: %s", raw)
				}
				keptAfterBEnd, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
				if err != nil || len(keptAfterBEnd) != 0 {
					t.Fatalf("keptAfterBEnd = %d (%v), want 0", len(keptAfterBEnd), err)
				}
			})
		}
	})
}

// When retireSessionHome fails and leaves the session's own home on disk (home_left != nil),
// deleteRunLeaving keeps the sealed tool-files.json intact so KeptRunValues still masks backups
// and does not mark unproven entries GivenUp. Only an explicit admin GiveUpRunMask gives it up.
// Conversely, when retireSessionHome succeeds (home_left == nil) and no unmasked files remain on
// disk, the sealed account is removed.
func TestRV4DeleteSessionHomeLeftWipesKeptValues(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		t.Run("home left on disk keeps sealed account", func(t *testing.T) {
			withForwardedValue(t)
			f, _ := newKeptFixture(t)
			actor := "user:" + model.NewID().String()
			run, handed := f.start(t, f.profile.Ref, actor, forwardVariable)
			_, config := homeOf(t, handed)
			unwritable := filepath.Join(config, "projects", "-work", "blob.bin")
			if err := os.MkdirAll(filepath.Dir(unwritable), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(unwritable, append([]byte{0, 1, 2}, forwardedCanary...), 0o600); err != nil {
				t.Fatal(err)
			}
			f.end(t, run, actor)
			ctx := context.Background()
			keptBefore, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
			if err != nil || len(keptBefore) != 1 {
				t.Fatalf("keptBefore = %d (%v), want 1", len(keptBefore), err)
			}
			if _, err := f.m.cleanupRun(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
				t.Fatalf("cleanup: %v", err)
			}
			saved := startPersonHomeRetire
			t.Cleanup(func() { startPersonHomeRetire = saved })
			startPersonHomeRetire = func(*exec.Cmd) error { return errors.New("retirement blocked here") }

			left, err := f.m.deleteRunLeaving(ctx, f.tenant, run, actor, string(model.ActorUser))
			if err != nil || left == nil {
				t.Fatalf("deleteRunLeaving = %+v, %v; want deleted with home_left != nil", left, err)
			}
			if _, err := os.Stat(unwritable); err != nil {
				t.Fatalf("unwritable binary expected still on disk: %v", err)
			}
			if _, _, ok := f.account(t, run); !ok {
				t.Fatal("deleting a session whose home was left on disk wiped its sealed account")
			}
			keptAfter, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
			if err != nil || len(keptAfter) != 1 || string(keptAfter[0]) != forwardedCanary {
				t.Fatalf("keptAfter = %d (%v), want 1 kept value for backups while home remains on disk", len(keptAfter), err)
			}
			listed, err := UnprovenToolFiles(f.m.engineDataDir())
			if err != nil || !slices.ContainsFunc(listed, func(u UnprovenToolFile) bool { return u.Path == unwritable && u.Run == run && !u.GivenUp }) {
				t.Fatalf("listed = %+v (%v), want %s listed with GivenUp=false", listed, err, unwritable)
			}

			// Explicit admin give-up works even after the run row is deleted, removing the account
			// and marking the remaining unwritable file GivenUp=true.
			report, err := f.m.GiveUpRunMask(ctx, f.tenant, run, false)
			if err != nil || !report.Removed || report.Complete || !slices.Contains(report.Listed, unwritable) {
				t.Fatalf("admin GiveUpRunMask after delete = %+v, %v", report, err)
			}
			if _, _, ok := f.account(t, run); ok {
				t.Fatal("account stayed after explicit admin GiveUpRunMask")
			}
			listed, err = UnprovenToolFiles(f.m.engineDataDir())
			if err != nil || !slices.ContainsFunc(listed, func(u UnprovenToolFile) bool { return u.Path == unwritable && u.Run == run && u.GivenUp }) {
				t.Fatalf("listed after explicit give-up = %+v (%v), want GivenUp=true", listed, err)
			}
		})

		t.Run("home retired cleanly removes sealed account", func(t *testing.T) {
			withForwardedValue(t)
			f, _ := newKeptFixture(t)
			actor := "user:" + model.NewID().String()
			run, handed := f.start(t, f.profile.Ref, actor, forwardVariable)
			_, config := homeOf(t, handed)
			unwritable := filepath.Join(config, "projects", "-work", "blob.bin")
			if err := os.MkdirAll(filepath.Dir(unwritable), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(unwritable, append([]byte{0, 1, 2}, forwardedCanary...), 0o600); err != nil {
				t.Fatal(err)
			}
			f.end(t, run, actor)
			ctx := context.Background()
			if _, err := f.m.cleanupRun(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
				t.Fatalf("cleanup: %v", err)
			}
			left, err := f.m.deleteRunLeaving(ctx, f.tenant, run, actor, string(model.ActorUser))
			if err != nil || left != nil {
				t.Fatalf("deleteRunLeaving = %+v, %v; want deleted with home_left == nil", left, err)
			}
			if _, err := os.Stat(unwritable); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unwritable file still exists after retirement: %v", err)
			}
			if _, raw, ok := f.account(t, run); ok {
				t.Fatalf("sealed account stayed after session home retired cleanly: %s", raw)
			}
			keptAfter, err := KeptRunValues(ctx, f.m.engineDataDir(), f.m.rt.MaskSealer)
			if err != nil || len(keptAfter) != 0 {
				t.Fatalf("keptAfter = %d (%v), want 0", len(keptAfter), err)
			}
			if listed, err := UnprovenToolFiles(f.m.engineDataDir()); err != nil || len(listed) != 0 {
				t.Fatalf("listed = %+v (%v), want empty", listed, err)
			}
		})
	})
}

// POST /v1/m/sessions/tool-file-masks/give-up records a hash-chained audit event (visible via
// CanonicalWalker) when not dry_run, and never logs secret values or sealed blobs. Dry runs and
// forbidden non-admin calls record no give-up audit event.
func TestGiveUpRunMaskRecordsAuditEvent(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		data, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sealer := newKeptSealer(t)
		m := New(WithCredentialDataDir(data), withKeptSealer(sealer))
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "giveup-audit")
		editor := h.userToken(admin, tenant, "e@giveup.io", auth.RoleEditor)

		runRef := model.NewID().String()
		home := filepath.Join(data, "profile-homes", "p1")
		config := filepath.Join(home, ".claude")
		unwritable := filepath.Join(config, "projects", "-work", "blob.bin")
		if err := os.MkdirAll(filepath.Dir(unwritable), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(unwritable, append([]byte{0, 1, 2}, forwardedCanary...), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeftRun(t, m, tenant, runRef, config, home)
		ctx := context.Background()
		sealed, err := sealKeptValues(ctx, sealer, tenant.String(), runRef, []string{forwardedCanary})
		if err != nil {
			t.Fatal(err)
		}
		acct := toolFilesManifest{
			Tenant: tenant.String(),
			Run:    runRef,
			Roots:  []string{config},
			Since:  time.Now().Add(-time.Minute).UTC(),
			Sealed: sealed,
		}
		rawAcct, err := json.Marshal(acct)
		if err != nil {
			t.Fatal(err)
		}
		runDir := filepath.Join(data, "run", runRef)
		if err := os.MkdirAll(runDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runDir, toolFilesManifestName), rawAcct, 0o600); err != nil {
			t.Fatal(err)
		}

		// Non-admin is refused with 403 and records no give-up audit event.
		r := h.doJSON("POST", "/v1/m/sessions/tool-file-masks/give-up", editor, map[string]any{"run": runRef}, tenantHdr(tenant))
		if r.code != http.StatusForbidden {
			t.Fatalf("non-admin give-up = %d %s, want 403", r.code, r.raw)
		}
		// Admin dry-run succeeds without recording a give-up audit event.
		r = h.doJSON("POST", "/v1/m/sessions/tool-file-masks/give-up", admin, map[string]any{"run": runRef, "dry_run": true}, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("admin dry-run give-up = %d %s, want 200", r.code, r.raw)
		}
		if got := runAuditEvents(t, h.st, tenant, "sessions.tool_file_mask.given_up"); len(got) != 0 {
			t.Fatalf("dry-run/forbidden recorded %d audit events, want 0", len(got))
		}

		// Admin real give-up succeeds and appends a hash-chained audit event.
		r = h.doJSON("POST", "/v1/m/sessions/tool-file-masks/give-up", admin, map[string]any{"run": runRef, "dry_run": false}, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("admin give-up = %d %s, want 200", r.code, r.raw)
		}
		var found []model.AuditEvent
		var foundMeta []string
		if err := h.st.View(ctx, tenant, func(sc store.Scope) error {
			walker, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				t.Fatal("store audit does not implement CanonicalWalker")
			}
			return walker.WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, raw []byte) error {
				line := e.Action + " " + meta + " " + string(raw)
				if strings.Contains(line, forwardedCanary) || strings.Contains(line, sealed) {
					t.Fatalf("audit event %s leaked secret or sealed blob", e.Action)
				}
				if e.Action == "sessions.tool_file_mask.given_up" {
					found = append(found, e)
					foundMeta = append(foundMeta, meta)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 {
			t.Fatalf("found %d sessions.tool_file_mask.given_up audit events, want 1", len(found))
		}
		ev, meta := found[0], foundMeta[0]
		if ev.Seq == 0 || ev.Actor == "" || ev.TargetKind != runKind {
			t.Fatalf("unexpected audit event fields: %+v", ev)
		}
		for _, want := range []string{`"run_ref":"` + runRef + `"`, `"listed_count":1`, `"complete":false`, `"removed":true`} {
			if !strings.Contains(meta, want) {
				t.Fatalf("audit meta %s missing %s", meta, want)
			}
		}
	})
}
