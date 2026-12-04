//go:build unix

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// codexHTTPHarness builds the Codex runtime behind the real HTTP surface. It is
// the shape runtime_work_text_api_test.go established, lifted so the three
// interrupt cases share one launch path instead of three copies of it.
func codexHTTPHarness(
	t *testing.T,
	org string,
	opts ...Option,
) (*Module, *harness, string, model.TenantID, ProviderProfile) {
	t.Helper()
	m := New(append([]Option{
		WithSessionWorkspaceRoot(t.TempDir()),
		confinedAsBoot(t),
		WithRunner(NewProcRunner()),
		WithProviderDriver(NewCodexDriver()),
		WithDriverProgram(providerDriverCodex, os.Args[0]),
		WithProductVersion("test"),
		WithStopWaitDelay(2 * time.Second),
		WithDriverTimeouts(20*time.Second, 2*time.Second),
		WithWorkIdentityResolver(allowWorkIdentity{}),
		WithWorkContentGuard(allowWorkContent{}),
	}, opts...)...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, org)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: providerDriverCodex, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		DisplayName: org, AuthSource: AuthSourceAccountHome,
	})
	return m, h, admin, tenant, prof
}

// codexHTTPRun creates one profiled Codex run over HTTP and reaps its child at
// cleanup WITHOUT the operator stop, so a test that moves authority still tidies.
func codexHTTPRun(
	t *testing.T,
	m *Module,
	h *harness,
	admin string,
	tenant model.TenantID,
	prof ProviderProfile,
) (string, *liveRun) {
	t.Helper()
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"provider_profile_ref": prof.Ref,
	}, tenantHdr(tenant))
	runRef, _ := created.body["run_ref"].(string)
	if created.code != http.StatusCreated || runRef == "" {
		t.Fatalf("create profiled run = %d %s", created.code, created.raw)
	}
	live, ok := m.rt.getLive(tenant, runRef)
	if !ok || live.claim.SID == "" {
		t.Fatalf("run %s has no admission claim", runRef)
	}
	t.Cleanup(func() {
		_ = live.proc.Stop(context.Background())
		select {
		case <-live.finalizedCh:
		case <-time.After(5 * time.Second):
		}
	})
	return runRef, live
}

// runControlOperation is the published operation for one control route.
func runControlOperation(t *testing.T, doc map[string]any, pattern string) map[string]any {
	t.Helper()
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatal("the module document has no paths")
	}
	item, ok := paths["/v1/m/sessions"+pattern].(map[string]any)
	if !ok {
		t.Fatalf("the module document publishes no %s", pattern)
	}
	op, ok := item["post"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no POST operation", pattern)
	}
	return op
}

// assertPublished proves the observed response is DECLARED and that its body
// satisfies the declared schema. The validation is deliberately bounded — object
// shape, required keys, closed-object membership, declared scalar types and
// enumerations — because the point is to catch a contract that describes a
// different response, not to reimplement JSON Schema.
func assertPublished(t *testing.T, what string, op map[string]any, got resp) {
	t.Helper()
	status := strconv.Itoa(got.code)
	responses, ok := op["responses"].(map[string]any)
	if !ok {
		t.Fatalf("%s: the operation publishes no responses at all", what)
	}
	declared, ok := responses[status].(map[string]any)
	if !ok {
		t.Fatalf("%s: the handler answered %s, which the operation does not publish (published: %v)",
			what, status, publishedStatuses(responses))
	}
	content, ok := declared["content"].(map[string]any)
	if !ok {
		t.Fatalf("%s: the published %s response has no content", what, status)
	}
	media, ok := content["application/json"].(map[string]any)
	if !ok {
		t.Fatalf("%s: the published %s response is not application/json", what, status)
	}
	schema, ok := media["schema"].(map[string]any)
	if !ok {
		t.Fatalf("%s: the published %s response has no schema", what, status)
	}
	if got.body == nil {
		t.Fatalf("%s: the handler answered %s with a body this test could not parse: %s",
			what, status, got.raw)
	}
	assertSatisfies(t, what+" "+status, schema, got.body)
}

func assertSatisfies(t *testing.T, what string, schema map[string]any, body map[string]any) {
	t.Helper()
	if schema["type"] != "object" {
		t.Fatalf("%s: the published schema is %v, not an object", what, schema["type"])
	}
	properties, _ := schema["properties"].(map[string]any)
	for _, key := range sortedSchemaList(schema["required"]) {
		if _, present := body[key]; !present {
			t.Errorf("%s: the published schema requires %q, and the real body has no such key: %v",
				what, key, sortedKeys(body))
		}
	}
	if schema["additionalProperties"] == false {
		for _, key := range sortedKeys(body) {
			if _, declared := properties[key]; !declared {
				t.Errorf("%s: the real body carries %q, which the CLOSED published schema does not declare",
					what, key)
			}
		}
	}
	for key, value := range body {
		declared, ok := properties[key].(map[string]any)
		if !ok {
			continue
		}
		switch declared["type"] {
		case "string":
			s, isString := value.(string)
			if !isString {
				t.Errorf("%s: %q is published as a string and the real body has %T", what, key, value)
				continue
			}
			if enum := sortedSchemaList(declared["enum"]); len(enum) > 0 && !listHas(enum, s) {
				t.Errorf("%s: %q is published as one of %v and the real body has %q", what, key, enum, s)
			}
		case "boolean":
			if _, isBool := value.(bool); !isBool {
				t.Errorf("%s: %q is published as a boolean and the real body has %T", what, key, value)
			}
		case "object":
			nested, isObject := value.(map[string]any)
			if !isObject {
				t.Errorf("%s: %q is published as an object and the real body has %T", what, key, value)
				continue
			}
			assertSatisfies(t, what+"."+key, declared, nested)
		}
	}
}

func publishedStatuses(responses map[string]any) []string {
	out := make([]string, 0, len(responses))
	for status := range responses {
		out = append(out, status)
	}
	sort.Strings(out)
	return out
}

func listHas(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func sortedKeys(body map[string]any) []string {
	out := make([]string, 0, len(body))
	for key := range body {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func sortedSchemaList(value any) []string {
	values, _ := value.([]any)
	out := make([]string, 0, len(values))
	for _, v := range values {
		s, _ := v.(string)
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// plainRun launches an UNBOUND run through the ordinary runtime path. Its session
// identity is minted without a workspace, which the identity owner reads as the
// tenant default.
func (f *managedStopFixture) plainRun(t *testing.T, agentRef string) (runDTO, *liveRun) {
	t.Helper()
	dto, err := createProfiledTestRun(t, f.m, context.Background(), f.tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: agentRef, ActorKind: model.ActorAgent, AgentRef: agentRef,
	})
	if err != nil {
		t.Fatalf("launch %s: %v", agentRef, err)
	}
	lr, ok := f.m.rt.getLive(f.tenant, dto.RunRef)
	if !ok {
		t.Fatalf("launch %s produced no live handle", agentRef)
	}
	return dto, lr
}

// mergeIdentity marks one canonical session identity as merged into another, raw,
// which is the state a legacy row can carry.
func (f *managedStopFixture) mergeIdentity(t *testing.T, sid, into string) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		rec, found, err := findIdentity(ctx, sc, sid)
		if err != nil {
			return err
		}
		if !found {
			return store.ErrNotFound
		}
		repo, err := sc.Ext(identityKind)
		if err != nil {
			return err
		}
		rec[colMergedInto] = into
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("merge identity %s: %v", sid, err)
	}
}
