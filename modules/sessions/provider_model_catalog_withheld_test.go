// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// readerModelAccess answers the model question: withheld names the models the reader may
// not run; failing makes every question fail. asked keeps the readers it was asked about.
type readerModelAccess struct {
	mu       sync.Mutex
	withheld map[string]bool
	failing  bool
	asked    []string
}

func (a *readerModelAccess) MayRunModel(_ context.Context, _ model.TenantID, p auth.Principal, modelRef string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, p.Actor())
	if a.failing {
		return false, errors.New("grants unreadable")
	}
	return !a.withheld[modelRef], nil
}

// A model the organization's model access leaves out for the reader is marked
// withheld in that reader's catalog, so a member's picker never offers it, though a member
// cannot read the grants. The mark is asked per reader and never reaches the shared cache.
func TestProfileModelCatalogMarksTheModelsTheReaderMayNotRun(t *testing.T) {
	peer := &catalogToolPeer{t: t, signed: true, claudeModels: []map[string]any{
		{"value": "model-a", "displayName": "Model A"},
		{"value": "model-b", "displayName": "Model B"},
	}}
	m := New(WithRunner(peer))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "withheld")
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", UserHome: t.TempDir(), ConfigHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	path := "/v1/m/sessions/provider-profiles/" + profile.Ref + "/models"

	marks := func(token string) map[string]any {
		t.Helper()
		r := h.do("GET", path, token, tenantHdr(tenant))
		if r.code != http.StatusOK {
			t.Fatalf("catalog = %d %s", r.code, r.raw)
		}
		out := map[string]any{}
		rows, _ := r.body["models"].([]any)
		for _, row := range rows {
			md := row.(map[string]any)
			out[md["id"].(string)] = md["withheld"]
		}
		if len(out) != 2 {
			t.Fatalf("models: %s", r.raw)
		}
		return out
	}

	// No model access wired: nothing is marked.
	if got := marks(admin); got["model-a"] != nil || got["model-b"] != nil {
		t.Fatalf("no access, marks = %v", got)
	}

	// The reader may not run model-b: it is marked, and the question named the reader.
	access := &readerModelAccess{withheld: map[string]bool{"model-b": true}}
	m.rt.ModelAccess = access
	if got := marks(admin); got["model-a"] != nil || got["model-b"] != true {
		t.Fatalf("marks = %v, want only model-b withheld", got)
	}
	access.mu.Lock()
	asked := append([]string(nil), access.asked...)
	access.mu.Unlock()
	if len(asked) != 2 || asked[0] == "" || asked[0] != asked[1] {
		t.Fatalf("asked about readers %q, want the reader for each model", asked)
	}

	// The mark is the reader's, never the shared cache's: once the model is offered again,
	// the same cached catalog reads unmarked.
	access.mu.Lock()
	access.withheld = map[string]bool{}
	access.mu.Unlock()
	if got := marks(admin); got["model-a"] != nil || got["model-b"] != nil {
		t.Fatalf("after the grant left, marks = %v", got)
	}

	// An unanswerable question marks nothing: the list is the tool's, the launch refuses.
	access.mu.Lock()
	access.failing = true
	access.mu.Unlock()
	if got := marks(admin); got["model-a"] != nil || got["model-b"] != nil {
		t.Fatalf("failing access, marks = %v", got)
	}
}
