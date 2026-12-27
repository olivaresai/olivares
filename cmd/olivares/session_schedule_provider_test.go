// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A schedule whose provider_ref names no provider profile its owner may start a session with is
// refused when it is made or changed, and nothing is saved. Before, it was saved with 201 and
// every one of its starts was refused with «provider profile not found». A profile that exists
// and is not the owner's to use answers the same as one that does not exist.
func TestScheduleRefusesAProviderItsOwnerCannotStartWith(t *testing.T) {
	const schedules = "/v1/m/sessions/schedules"
	e := newScheduleOwnerEngine(t, store.Config{Engine: store.EngineSQLite})
	own := e.ownerDo("GET", schedules+"/"+e.schedule, nil, http.StatusOK)
	// Not shared: on a server with several people it is the administrators' until an assignment
	// names it (sharedProfile).
	notGiven := e.profile(t.TempDir(), "the administrators' own")
	for name, ref := range map[string]string{"no profile": "ppf_" + model.NewID().String(), "a profile not given to the owner": notGiven} {
		body := map[string]any{
			"name": name, "driver": "claude", "schedule_kind": "interval", "interval_seconds": 3600,
			"prompt": "say hello", "workspace_ref": own["workspace_ref"], "provider_ref": ref,
		}
		if code, _, raw := e.as(e.ownerTok, "POST", schedules, body); code != http.StatusBadRequest || !strings.Contains(raw, "provider_ref names no provider profile") {
			t.Fatalf("%s: make a schedule = %d %s, want 400 naming provider_ref", name, code, raw)
		}
		if code, _, raw := e.as(e.ownerTok, "PATCH", schedules+"/"+e.schedule, map[string]any{"provider_ref": ref}); code != http.StatusBadRequest || !strings.Contains(raw, "provider_ref names no provider profile") {
			t.Fatalf("%s: change a schedule = %d %s, want 400 naming provider_ref", name, code, raw)
		}
	}
	items, _ := e.ownerDo("GET", schedules, nil, http.StatusOK)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("%d schedules, want the owner's one: a refused one was saved", len(items))
	}
	if kept := e.ownerDo("GET", schedules+"/"+e.schedule, nil, http.StatusOK); kept["provider_ref"] != own["provider_ref"] {
		t.Fatalf("provider_ref = %v, want %v: a refused change was saved", kept["provider_ref"], own["provider_ref"])
	}

	// A profile the owner may use, and none at all (each start chooses the owner's own), are saved.
	given := e.sharedProfile(t.TempDir(), "given to everyone")
	e.ownerDo("PATCH", schedules+"/"+e.schedule, map[string]any{"provider_ref": given}, http.StatusOK)
	e.ownerDo("PATCH", schedules+"/"+e.schedule, map[string]any{"provider_ref": ""}, http.StatusOK)
}
