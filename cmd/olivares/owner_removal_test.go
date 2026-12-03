// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// TestRemovingAPersonRetiresTheirHome (, journey row J2.4c): an administrator removes
// Ivan from the organization (DELETE /v1/members/{id}, the removal every leaver path shares).
// Once the retirement pass has run, his own vendor account no longer answers active and its
// login home is gone from the node, and his own account is not what holds the retirement.
// Ana, who stays, keeps her own account and its home.
func TestRemovingAPersonRetiresTheirHome(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		ctx := context.Background()
		ownAccount := func(email string) (model.ID, string, string) {
			t.Helper()
			id := e.onboard(e.tT, email, auth.RoleEditor)
			r := e.do("POST", "/v1/m/sessions/provider-accounts/mine", e.login(email, consentMemberPassword), e.tT, map[string]any{"driver": "claude"})
			if r.code != http.StatusCreated {
				t.Fatalf("%s makes their own account = %d %s, want 201", email, r.code, r.raw)
			}
			ref, _ := r.body["account_ref"].(string)
			rel, _ := r.body["home_relative"].(string)
			if ref == "" || rel == "" {
				t.Fatalf("%s's own account names no reference or home: %s", email, r.raw)
			}
			home := filepath.Join(e.eng.sessionsMod.AccountsRoot(), filepath.FromSlash(rel))
			if info, err := os.Stat(home); err != nil || !info.IsDir() {
				t.Fatalf("%s's own login home %s is not on disk: %v", email, home, err)
			}
			return id, ref, home
		}
		ivan, ivanRef, ivanHome := ownAccount("ivan@removal.test")
		_, anaRef, anaHome := ownAccount("ana@removal.test")

		if r := e.do("DELETE", "/v1/members/"+ivan.String(), e.admin, e.tT, nil); r.code != http.StatusNoContent {
			t.Fatalf("the administrator removes Ivan = %d %s, want 204", r.code, r.raw)
		}
		e.runPump()

		prof, err := e.eng.sessionsMod.GetProfile(ctx, e.tT, ivanRef)
		if err != nil {
			t.Fatalf("read Ivan's own account: %v", err)
		}
		if prof.State == sessions.ProfileActive {
			t.Errorf("Ivan's own vendor account still answers %q after his removal", prof.State)
		}
		if _, err := os.Stat(ivanHome); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Ivan's login home %s is still on disk after his removal (stat: %v)", ivanHome, err)
		}
		if rec, found := e.record(ivan, e.tT); found && strings.Contains(rec.BlockingRefs, "sessions.provider_profile") {
			t.Errorf("Ivan's own account still holds his retirement: %s", rec.BlockingRefs)
		}

		if prof, err := e.eng.sessionsMod.GetProfile(ctx, e.tT, anaRef); err != nil || prof.State != sessions.ProfileActive {
			t.Errorf("Ana's own account after Ivan's removal = %q, %v; want active", prof.State, err)
		}
		if _, err := os.Stat(anaHome); err != nil {
			t.Errorf("Ana's login home went with Ivan's removal: %v", err)
		}
	})
}

// TestRemovingAPersonRevokesTheirAccessWhileTheErasureCensusIsIncomplete: revoking a removed
// person's access never waits for the data-erasure census. A composition whose census misses
// a module's retirement step still retires Ivan's own vendor account and removes his login
// home in the first pass; the retirement stays open with the census defect recorded, so it
// is retried and the administrator sees what is missing, and it completes once every step is
// there.
func TestRemovingAPersonRevokesTheirAccessWhileTheErasureCensusIsIncomplete(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		ctx := context.Background()
		ivan := e.onboard(e.tT, "ivan@census.test", auth.RoleEditor)
		r := e.do("POST", "/v1/m/sessions/provider-accounts/mine", e.login("ivan@census.test", consentMemberPassword), e.tT, map[string]any{"driver": "claude"})
		if r.code != http.StatusCreated {
			t.Fatalf("Ivan makes his own account = %d %s, want 201", r.code, r.raw)
		}
		ref, _ := r.body["account_ref"].(string)
		rel, _ := r.body["home_relative"].(string)
		if ref == "" || rel == "" {
			t.Fatalf("Ivan's own account names no reference or home: %s", r.raw)
		}
		home := filepath.Join(e.eng.sessionsMod.AccountsRoot(), filepath.FromSlash(rel))
		if r := e.do("DELETE", "/v1/members/"+ivan.String(), e.admin, e.tT, nil); r.code != http.StatusNoContent {
			t.Fatalf("the administrator removes Ivan = %d %s, want 204", r.code, r.raw)
		}

		// The census is incomplete: the eventing module's retirement step is missing.
		p := e.pump()
		complete := p.modules
		var partial []declaredModule
		for _, d := range complete {
			if d.name != "eventing" {
				partial = append(partial, d)
			}
		}
		p.modules = partial
		advancePumpClock(p)
		if _, err := p.runOnce(ctx); err != nil {
			t.Fatalf("retirement pass with an incomplete census: %v", err)
		}
		prof, err := e.eng.sessionsMod.GetProfile(ctx, e.tT, ref)
		if err != nil {
			t.Fatalf("read Ivan's own account: %v", err)
		}
		if prof.State == sessions.ProfileActive {
			t.Errorf("Ivan's own vendor account still answers %q while the census is incomplete", prof.State)
		}
		if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Ivan's login home %s is still on disk while the census is incomplete (stat: %v)", home, err)
		}
		rec, found := e.record(ivan, e.tT)
		if !found || rec.RetirementState != model.RetirementRetiring || !strings.Contains(rec.ModuleResults, "census_incomplete:eventing") {
			t.Fatalf("the incomplete census is not what keeps the retirement open: %+v", rec)
		}

		// With every step there the retirement completes.
		p.modules = complete
		e.runPump()
		if rec, found := e.record(ivan, e.tT); found && rec.RetirementState == model.RetirementRetiring {
			t.Errorf("Ivan's retirement is still open once the census is complete: %s", rec.ModuleResults)
		}
	})
}
