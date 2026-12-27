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

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// noAdminRole is a database that refuses to list every tenant (PostgreSQL without the tenant
// inventory or the administration role, a documented setup) but still lists the visible ones.
type noAdminRole struct{ store.Store }

func (s noAdminRole) System(ctx context.Context, fn func(store.SystemScope) error) error {
	return s.Store.System(ctx, func(sys store.SystemScope) error { return fn(refusingListOrgs{sys}) })
}

type refusingListOrgs struct{ store.SystemScope }

func (refusingListOrgs) ListOrgs(context.Context) ([]model.Org, error) {
	return nil, store.ErrEnumerationNotAuthoritative
}

// A Community boot warns about a stored enabled purge schedule it does not apply on the documented
// PostgreSQL setup too, not only where every tenant can be listed.
func TestCommunityWarnsAboutStoredPurgeSchedulesWithoutTheAdminRole(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.st.Mutate(ctx, model.TenantID(h.tenantA), func(sc store.Scope) error {
		repo, err := sc.Ext("compliance.retention_policy")
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{"data_class": "agent.memory", "retention_days": int64(30), "disposition": "purge", "enabled": true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	log, buf := captureLog()
	warnStoredPurgeSchedules(ctx, noAdminRole{h.st}, h.set.complianceRecords, log)
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "schedules=1") {
		t.Fatalf("boot log = %q; want one warning naming the stored schedule", buf.String())
	}
}

// A stored legal hold on one registered folder keeps that folder's files and no other
// folder's, in every edition, through the wiring the server runs with (sessionsHoldGate).
func TestAStoredHoldKeepsTheFilesOfItsFolder(t *testing.T) {
	h := newHarness(t)
	folder := func() (ref, file string) {
		root := t.TempDir()
		file = filepath.Join(root, "a.md")
		if err := os.WriteFile(file, []byte("page"), 0o644); err != nil {
			t.Fatal(err)
		}
		var ws struct {
			Ref string `json:"workspace_ref"`
		}
		if code := h.reqInto("POST", "/v1/m/sessions/workspaces", h.adminToken, h.tenantA,
			map[string]any{"root_path": root}, &ws); code != http.StatusCreated || ws.Ref == "" {
			t.Fatalf("register the folder = %d (ref=%q)", code, ws.Ref)
		}
		return ws.Ref, file
	}
	heldRef, held := folder()
	otherRef, other := folder()
	if err := holdtest.Place(t.Context(), h.st, model.TenantID(h.tenantA), holdtest.Subject("workspace", heldRef)); err != nil {
		t.Fatal(err)
	}
	remove := func(ref string) (int, []byte) {
		return h.req("DELETE", "/v1/m/sessions/workspaces/"+ref+"/files?path=a.md", h.adminToken, h.tenantA, nil)
	}
	if code, raw := remove(heldRef); code != http.StatusLocked {
		t.Errorf("delete in the held folder = %d, want 423: %s", code, raw)
	}
	if _, err := os.Stat(held); err != nil {
		t.Errorf("the held file: %v", err)
	}
	if code, raw := remove(otherRef); code != http.StatusOK {
		t.Errorf("delete in the other folder = %d, want 200: %s", code, raw)
	}
	if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the other folder's file: %v, want it gone", err)
	}
}
