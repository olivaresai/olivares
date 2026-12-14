// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A session can always be deleted. When its own home cannot be removed, or lies under no folder
// the server can prove holds it (the profile's home was changed since the session started), the
// deletion leaves the home as it is, removes the session, answers what it left and why, and the
// record of the removal names the home for the administrator: it never answers 500 for ever.
func TestASessionIsDeletedEvenWhenItsOwnHomeIsLeft(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			leave func(t *testing.T, f *sessionValueFixture)
			want  string
		}{
			{"its home cannot be removed", func(t *testing.T, f *sessionValueFixture) {
				saved := startPersonHomeRetire
				t.Cleanup(func() { startPersonHomeRetire = saved })
				startPersonHomeRetire = func(*exec.Cmd) error { return errors.New("the retirement cannot start here") }
			}, "it could not be removed"},
			{"its home is under no provable root", func(t *testing.T, f *sessionValueFixture) {
				moved, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				f.m.accountsRoot = moved
			}, "it is under no folder this server can prove holds it"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				f := newSessionValueFixture(t)
				actor := "user:" + model.NewID().String()
				run, handed := f.start(t, f.profile.Ref, actor, attachSecret)
				home, config := homeOf(t, handed)
				writeToolRecord(t, filepath.Join(config, "history.jsonl"), "kept by the tool")
				f.end(t, run, actor)
				if _, err := f.m.cleanupRun(ctx, f.tenant, run, actor, string(model.ActorUser)); err != nil {
					t.Fatalf("release: %v", err)
				}
				tc.leave(t, f)
				left, err := f.m.deleteRunLeaving(ctx, f.tenant, run, actor, string(model.ActorUser))
				if err != nil {
					t.Fatalf("delete of a session whose own home is left = %v, want it removed", err)
				}
				if left == nil || left.Path != home || !strings.Contains(left.Reason, tc.want) {
					t.Fatalf("what the deletion says it left = %+v, want %s with %q", left, home, tc.want)
				}
				if _, err := f.m.loadRun(ctx, f.tenant, run); err == nil {
					t.Fatal("the session is still there after it was removed")
				}
				if _, err := os.Stat(home); err != nil {
					t.Fatalf("the home the deletion says it left: %v", err)
				}
				events := runAuditEvents(t, f.st, f.tenant, "sessions.run.deleted")
				if len(events) != 1 || !strings.Contains(events[0].meta, `"home_left":`+strconv.Quote(home)) || !strings.Contains(events[0].meta, `"home_left_reason":`) {
					t.Fatalf("the removal's record = %+v, want it to name the home left", events)
				}
			})
		}
	})
}

// DELETE /v1/m/sessions/runs/{ref} omits raw host home_left.path for non-admin session owners
// (keeping home_left.reason and full home_left in the audit ledger), while returning full
// home_left.path to tenant administrators.
func TestDeleteRunOmitsHomeLeftPathForNonAdmin(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		accountsRoot, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		m := New()
		m.accountsRoot = accountsRoot
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "home-left-redact")
		editor := h.userToken(admin, tenant, "owner@homeleft.io", auth.RoleEditor)
		seedRunRows(t, h.st, tenant, stateCleaned, "run-owner-left", "run-admin-left")
		launchedBy(t, h, tenant, editor, "run-owner-left")
		launchedBy(t, h, tenant, admin, "run-admin-left")

		// Give each run a stored snapshot pointing to its own session home under an unprovable
		// root so retireSessionHome leaves it on disk with home_left != nil.
		ctx := context.Background()
		unprovableRoot, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		homes := map[string]string{}
		if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			for _, ref := range []string{"run-owner-left", "run-admin-left"} {
				rec, err := findRunRec(ctx, repo, ref)
				if err != nil {
					return err
				}
				rel, err := sessionHomeRelative(tenant, runHomeOwner(rec), ref, "prof-1")
				if err != nil {
					return err
				}
				home := filepath.Join(unprovableRoot, filepath.FromSlash(rel))
				if err := os.MkdirAll(home, 0o700); err != nil {
					return err
				}
				homes[ref] = home
				setProfileSnapshot(rec, &ProviderHomeSnapshot{
					ProfileID:  "prof-1",
					Driver:     providerDriverClaude,
					UserHome:   home,
					ConfigHome: filepath.Join(home, ".claude"),
				})
				if _, err := repo.Update(ctx, rec); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		// Non-admin owner deletes their own session: home_left.reason is returned, home_left.path is omitted.
		r := h.do("DELETE", "/v1/m/sessions/runs/run-owner-left", editor, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("non-admin delete = %d %s, want 200", r.code, r.raw)
		}
		if strings.Contains(r.raw, homes["run-owner-left"]) {
			t.Fatalf("non-admin delete response leaked host path %q: %s", homes["run-owner-left"], r.raw)
		}
		hl, ok := r.body["home_left"].(map[string]any)
		if !ok || hl["reason"] == "" {
			t.Fatalf("non-admin delete missing home_left.reason: %s", r.raw)
		}
		if _, hasPath := hl["path"]; hasPath {
			t.Fatalf("non-admin delete included home_left.path: %s", r.raw)
		}

		// Tenant admin deletes their session: full home_left.path is returned.
		r = h.do("DELETE", "/v1/m/sessions/runs/run-admin-left", admin, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("admin delete = %d %s, want 200", r.code, r.raw)
		}
		hl, ok = r.body["home_left"].(map[string]any)
		if !ok || hl["path"] != homes["run-admin-left"] || hl["reason"] == "" {
			t.Fatalf("admin delete home_left = %+v, want path %q and reason", hl, homes["run-admin-left"])
		}

		// Both deletions recorded the full home_left path in the audit ledger.
		events := runAuditEvents(t, h.st, tenant, "sessions.run.deleted")
		if len(events) != 2 {
			t.Fatalf("audit events = %d, want 2", len(events))
		}
		for _, ref := range []string{"run-owner-left", "run-admin-left"} {
			found := false
			for _, ev := range events {
				if strings.Contains(ev.meta, `"run_ref":`+strconv.Quote(ref)) &&
					strings.Contains(ev.meta, `"home_left":`+strconv.Quote(homes[ref])) {
					found = true
				}
			}
			if !found {
				t.Fatalf("audit events missing full home_left path for %s: %+v", ref, events)
			}
		}
	})
}
