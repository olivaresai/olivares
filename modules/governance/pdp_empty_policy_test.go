// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// emptyDigest is the SHA-256 of no bytes.
const emptyDigest = "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func (f *managedEpochFixture) readPolicy(t *testing.T, handle api.ModuleHandler, path, revision string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	handle(rec, managedEpochRequest(t, http.MethodGet, path, nil, "revision", revision), f.moduleContext(api.NewScopedData(f.st, f.tenant)))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s (%v)", path, rec.Code, rec.Body.String(), err)
	}
	return body
}

// An empty policy is a revision in force like any other: its content is there, and empty. A client
// takes a missing content for one that it may not see, which stays so for the other surfaces.
func TestAnEmptyPolicyInForceHasItsContent(t *testing.T) {
	f := newManagedEpochFixture(t)
	for _, engine := range []string{surfaceCedar, surfaceOPA} {
		path := "/pdp/active?engine=" + engine
		if authored := f.readPolicy(t, f.m.handlePdpActive, path, "")["authored"].(map[string]any); len(authored) != 1 || authored["present"] != false {
			t.Errorf("%s: with no policy the surface is %v, want only present: false", engine, authored)
		}
		f.seedSelectedCedarSurface(t, engine, "")
		authored := f.readPolicy(t, f.m.handlePdpActive, path, "")["authored"].(map[string]any)
		if content, sent := authored["content"]; !sent || content != "" || authored["present"] != true || authored["sha256"] != emptyDigest {
			t.Errorf("%s: the empty policy in force is %v, want its empty content and digest", engine, authored)
		}
		if revision := f.readPolicy(t, f.m.handlePdpGetVersion, "/pdp/versions/1?engine="+engine, "1"); revision["content"] != "" || revision["active"] != true {
			t.Errorf("%s: the empty revision is %v, want its empty content", engine, revision)
		}
		for _, item := range f.readPolicy(t, f.m.handlePdpVersions, "/pdp/versions", "")["items"].([]any) {
			if _, sent := item.(map[string]any)["content"]; sent {
				t.Errorf("the list of revisions sends a content: %v", item)
			}
		}
	}

	f.seedSelectedCedarSurface(t, surfaceCedarManaged, "")
	managed := f.readPolicy(t, f.m.handlePdpActive, "/pdp/active?engine=cedar", "")["managed"].(map[string]any)
	if _, sent := managed["content"]; sent || managed["present"] != true || managed["sha256"] != emptyDigest {
		t.Errorf("the managed surface is %v, want its digest and no content", managed)
	}
}
