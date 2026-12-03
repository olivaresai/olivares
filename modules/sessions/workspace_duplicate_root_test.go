// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// Registering a folder whose canonical host path is already registered in the same
// organization must be refused with 409 Conflict naming the existing workspace, so a
// folder appears once in `olivares agent workspace ls` and the Console. Nested folders
// inside one organization remain allowed, and removing a registration lets the same
// folder be registered again.
func TestWorkspaceRegisterRefusesDuplicateRoot(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dup-root")

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "platform-api")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}

	first := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": root,
		"name":      "platform-api",
	}, tenantHdr(tenant))
	if first.code != http.StatusCreated {
		t.Fatalf("initial register = %d %s, want 201", first.code, first.raw)
	}
	firstRef, _ := first.body["workspace_ref"].(string)
	if firstRef == "" {
		t.Fatalf("initial register returned no workspace_ref: %s", first.raw)
	}

	alias := filepath.Join(base, "platform-api-link")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	cases := []struct {
		label string
		path  string
		name  string
	}{
		{"identical path and name", root, "platform-api"},
		{"identical path and different name", root, "platform-api-copy"},
		{"trailing slash", root + string(filepath.Separator), "platform-api"},
		{"symlink to same directory", alias, "platform-api-alias"},
	}
	for _, tc := range cases {
		dup := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
			"root_path": tc.path,
			"name":      tc.name,
		}, tenantHdr(tenant))
		if dup.code != http.StatusConflict {
			t.Fatalf("%s: got status %d (%s), want 409 Conflict", tc.label, dup.code, dup.raw)
		}
		if !strings.Contains(dup.raw, "platform-api") || !strings.Contains(dup.raw, firstRef) {
			t.Fatalf("%s: refusal %q must name the existing workspace name and reference %s", tc.label, dup.raw, firstRef)
		}
	}

	listed := h.do(http.MethodGet, "/v1/m/sessions/workspaces", admin, tenantHdr(tenant))
	if listed.code != http.StatusOK {
		t.Fatalf("list workspaces = %d %s", listed.code, listed.raw)
	}
	items, _ := listed.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("list workspaces count = %d, want 1 (%s)", len(items), listed.raw)
	}

	// Nested folders inside one organization stay allowed.
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	nested := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": sub,
		"name":      "platform-api-sub",
	}, tenantHdr(tenant))
	if nested.code != http.StatusCreated {
		t.Fatalf("nested register = %d %s, want 201", nested.code, nested.raw)
	}

	// Removing the registration allows registering the same root again.
	del := h.do(http.MethodDelete, "/v1/m/sessions/workspaces/"+firstRef, admin, tenantHdr(tenant))
	if del.code != http.StatusOK && del.code != http.StatusNoContent {
		t.Fatalf("delete workspace = %d %s", del.code, del.raw)
	}
	again := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": root,
		"name":      "platform-api",
	}, tenantHdr(tenant))
	if again.code != http.StatusCreated {
		t.Fatalf("re-register after delete = %d %s, want 201", again.code, again.raw)
	}
}

// Concurrent registrations of the same folder in one organization must leave at most one
// registered workspace.
func TestWorkspaceRegisterConcurrentDuplicateRootCreatesOne(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dup-concurrent")

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "shared-app")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}

	const n = 6
	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
				"root_path": root,
				"name":      "shared-app",
			}, tenantHdr(tenant))
			codes[idx] = r.code
		}(i)
	}
	close(start)
	wg.Wait()

	created, conflicted := 0, 0
	for _, code := range codes {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			conflicted++
		default:
			t.Fatalf("unexpected concurrent register status %d (all: %v)", code, codes)
		}
	}
	if created != 1 || conflicted != n-1 {
		t.Fatalf("concurrent registers: created=%d conflicted=%d, want 1 and %d (codes=%v)", created, conflicted, n-1, codes)
	}

	listed := h.do(http.MethodGet, "/v1/m/sessions/workspaces", admin, tenantHdr(tenant))
	if listed.code != http.StatusOK {
		t.Fatalf("list workspaces = %d %s", listed.code, listed.raw)
	}
	items, _ := listed.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("list workspaces count = %d, want 1 (%s)", len(items), listed.raw)
	}
}

// A disabled registration does not hold its folder, as folder discovery, snapshots and the
// registry already read it: the folder may be registered again, once, and the new active
// registration holds it.
func TestWorkspaceRegisterADisabledRegistrationDoesNotHoldItsFolder(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dup-root-disabled")
	root := t.TempDir()
	register := func(name string) resp {
		return h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root, "name": name}, tenantHdr(tenant))
	}
	first := register("platform-api")
	if first.code != http.StatusCreated {
		t.Fatalf("initial register = %d %s, want 201", first.code, first.raw)
	}
	firstRef, _ := first.body["workspace_ref"].(string)
	if err := h.st.Mutate(t.Context(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := findWorkspaceRec(t.Context(), repo, firstRef)
		if err != nil {
			return err
		}
		rec[colWsState] = wsDisabled
		_, err = repo.Update(t.Context(), rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	again := register("platform-api")
	if again.code != http.StatusCreated {
		t.Fatalf("register over a disabled registration = %d %s, want 201", again.code, again.raw)
	}
	againRef, _ := again.body["workspace_ref"].(string)
	third := register("platform-api")
	if third.code != http.StatusConflict || !strings.Contains(third.raw, againRef) || strings.Contains(third.raw, firstRef) {
		t.Fatalf("third register = %d %s, want 409 naming the active registration %s, not the disabled %s", third.code, third.raw, againRef, firstRef)
	}
}
