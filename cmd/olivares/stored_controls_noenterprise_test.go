//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
)

// bootWalkEngine starts the Community build on a new data directory.
func bootWalkEngine(t *testing.T) *engine {
	t.Helper()
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", Version: "test", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// Row 6. In the Community build the MCP gateway's verifier keeps the pins an organization
// stored under Olivares AI Business: a call whose fingerprint differs from its tool's pin is
// refused, with what is stored and the two ways out, until an administrator lifts the pins; a
// tool with no pin, and a call that matches, go through. It pins nothing itself.
func TestStoredToolPinsRefuseAChangedToolUntilLifted(t *testing.T) {
	if _, ok := gatewayPinVerifier(nil).(*storedToolPins); !ok {
		t.Fatal("the Community gateway has no verifier for the stored pins: a changed tool would be called unverified")
	}
	eng := bootWalkEngine(t)
	ctx := context.Background()
	_, tenant, _ := walkSetupOrg(t, eng, nil)
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(toolPinKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colTPTool: "github__create_issue", colTPFingerprint: encodeStoredToolPinFingerprint("fp-pinned", mcpc.PinStateDefinition),
			colTPPinnedAt: model.NewTimestamp(time.Now()).String(), colTPPinCount: 1})
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colTPTool: "github__legacy_tool", colTPFingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			colTPPinnedAt: model.NewTimestamp(time.Now()).String(), colTPPinCount: 1})
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colTPTool: "github__pending_tool", colTPFingerprint: encodeStoredToolPinFingerprint("", mcpc.PinStatePendingApproval),
			colTPPinnedAt: model.NewTimestamp(time.Now()).String(), colTPPinCount: 0})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	lifted := false
	pins := &storedToolPins{}
	pins.bind(eng.store, func(context.Context, model.TenantID, string) (bool, error) { return !lifted, nil })
	server := tenant.String()

	if stored, err := pins.PinStored(ctx, server, "github__create_issue"); err != nil || !stored {
		t.Fatalf("PinStored(pinned) = %t, %v", stored, err)
	}
	if stored, err := pins.PinStored(ctx, server, "github__list_issues"); err != nil || stored {
		t.Fatalf("PinStored(unpinned) = %t, %v", stored, err)
	}
	if ok, _, err := pins.Verify(ctx, server, "github__create_issue", "fp-pinned"); err != nil || !ok {
		t.Fatalf("a call matching its pin = %t, %v; want allowed", ok, err)
	}
	if ok, reason, err := pins.Verify(ctx, server, "github__create_issue", "fp-changed"); err != nil || ok {
		t.Fatalf("a call whose definition changed = %t (%s), %v; want refused", ok, reason, err)
	}
	if ok, reason, err := pins.Verify(ctx, server, "github__legacy_tool", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil || ok {
		t.Fatalf("legacy bare-hex call hash must not match under def-v1 decoding: %t (%s), %v", ok, reason, err)
	}
	if dec, err := pins.VerifyToolPin(ctx, server, "github__legacy_tool", "", "any-fp"); err != nil || dec.Allowed || dec.RefusalKind != mcpc.PinRefusalStoredLegacy {
		t.Fatalf("legacy VerifyToolPin = %+v, %v; want PinRefusalStoredLegacy", dec, err)
	}
	if dec, err := pins.VerifyToolPin(ctx, server, mcpc.SessionToolPinKey("srv1", "github__legacy_tool"), "github__legacy_tool", "any-fp"); err != nil || dec.Allowed || dec.RefusalKind != mcpc.PinRefusalStoredLegacy {
		t.Fatalf("scoped fallback VerifyToolPin = %+v, %v; want PinRefusalStoredLegacy", dec, err)
	}
	if stored, err := pins.PinStored(ctx, server, "github__legacy_tool"); err != nil || !stored {
		t.Fatalf("PinStored before lift = %t, %v; want true", stored, err)
	}

	// Real ResourceServer with the real storedToolPins verifier:
	// - Malformed annotation type stays listed when no pin blocks listing
	// - Legacy pin refusal mentions an earlier version (not "no longer matches")
	// - After lift, tools/call succeeds even when upstream tools/list fails
	tok, jwks := mintReviewToken(t, mcpReviewResource, "tools:read")
	pinnedV1 := `{"name":"github__listed_tool","description":"v1","inputSchema":{"type":"object"}}`
	pinnedV2 := `{"name":"github__listed_tool","description":"v2-changed","inputSchema":{"type":"object"}}`
	listedCur := pinnedV1
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(toolPinKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colTPTool: mcpc.SessionToolPinKey("srv1", "github__listed_tool"),
			colTPFingerprint: encodeStoredToolPinFingerprint(mcpc.ToolPinFingerprint(json.RawMessage(pinnedV1)), mcpc.PinStateDefinition),
			colTPPinnedAt:    model.NewTimestamp(time.Now()).String(), colTPPinCount: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	listFails := false
	up := fnStoredPinUpstream(func(_ context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
		if req.Method == "tools/list" {
			if listFails {
				return mcpc.UpstreamResult{State: mcpc.DispatchBlocked}, errors.New("upstream list down")
			}
			return mcpc.UpstreamResult{State: mcpc.DispatchCompleted, Result: json.RawMessage(
				`{"tools":[{"name":"unpinned_bad_ann","description":"ok","annotations":{"readOnlyHint":"true"},"inputSchema":{"type":"object"}},{"name":"github__legacy_tool","description":"legacy","inputSchema":{"type":"object"}},{"name":"github__pending_tool","description":"pending","inputSchema":{"type":"object"}},` + listedCur + `]}`,
			)}, nil
		}
		return mcpc.UpstreamResult{State: mcpc.DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
	})
	ts, err := mcpc.NewToolset([]mcpc.ToolPolicy{
		{Name: "unpinned_bad_ann", RequiredScope: "tools:read"},
		{Name: "github__legacy_tool", RequiredScope: "tools:read"},
		{Name: "github__pending_tool", RequiredScope: "tools:read"},
		{Name: "github__listed_tool", RequiredScope: "tools:read"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := mcpc.NewResourceServer(mcpc.ResourceServerConfig{
		Resource: mcpReviewResource, AuthorizationServers: []string{"https://auth.review.example"},
		ScopesSupported: []string{"tools:read"}, Issuer: "https://auth.review.example", IssuerJWKS: jwks,
		Tenant: server, Toolset: ts, AllowedOrigins: []string{"http://localhost"},
		Upstream: up, Auditor: mcpgateway.GateAuditor{Log: slog.New(slog.DiscardHandler), Store: eng.store, Tenant: tenant},
		PinVerifier: pins, PinKey: managedGatewayPinKey("srv1"),
		DisableNextRevisionHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	doRS := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		rs.ServeHTTP(w, req)
		return w
	}
	if wl := doRS(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`); wl.Code != http.StatusOK || !strings.Contains(wl.Body.String(), `"unpinned_bad_ann"`) {
		t.Fatalf("real storedToolPins hid malformed tool: %d %s", wl.Code, wl.Body.String())
	} else if !strings.Contains(wl.Body.String(), `"github__legacy_tool"`) || !strings.Contains(wl.Body.String(), `"github__pending_tool"`) {
		t.Fatalf("a tool whose stored pin this build cannot compare is not listed, so nobody reads why it is refused: %s", wl.Body.String())
	}
	if wLeg := doRS(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"github__legacy_tool","arguments":{}}}`); wLeg.Code != http.StatusForbidden {
		t.Fatalf("legacy pin call = %d %s, want 403", wLeg.Code, wLeg.Body.String())
	} else if strings.Contains(wLeg.Body.String(), "no longer matches") || !strings.Contains(wLeg.Body.String(), "earlier version") {
		t.Fatalf("legacy pin refusal message = %s, want 'earlier version' (not 'no longer matches')", wLeg.Body.String())
	}
	if wPend := doRS(`{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"github__pending_tool","arguments":{}}}`); wPend.Code != http.StatusForbidden {
		t.Fatalf("pending pin call = %d %s, want 403", wPend.Code, wPend.Body.String())
	} else if strings.Contains(wPend.Body.String(), "earlier version") || !strings.Contains(wPend.Body.String(), "waiting for pin approval") {
		t.Fatalf("pending pin refusal message = %s, want 'waiting for pin approval' (not 'earlier version')", wPend.Body.String())
	}
	t.Run("a changed tool reaches no client", func(t *testing.T) { storedPinsShowNobodyAChangedTool(t, eng, tenant, pins) })
	// Real storedToolPins: the pin matches on first call, upstream changes to v2,
	// client lists tools without it, second call must be refused (403) until lifted.
	if wFirst := doRS(`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"github__listed_tool","arguments":{}}}`); wFirst.Code != http.StatusOK {
		t.Fatalf("first call = %d %s, want 200", wFirst.Code, wFirst.Body.String())
	}
	listedCur = pinnedV2
	if wl2 := doRS(`{"jsonrpc":"2.0","id":22,"method":"tools/list","params":{}}`); wl2.Code != http.StatusOK || strings.Contains(wl2.Body.String(), "v2-changed") {
		t.Fatalf("list v2 = %d %s, want 200 without the changed definition", wl2.Code, wl2.Body.String())
	}
	if wChanged := doRS(`{"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"github__listed_tool","arguments":{}}}`); wChanged.Code != http.StatusForbidden || !strings.Contains(wChanged.Body.String(), "lift tool-pins --yes)") {
		t.Fatalf("call after list v2 = %d %s, want 403 with the command that lifts the pins", wChanged.Code, wChanged.Body.String())
	}
	// An entry with a second name key is the pinned tool to some readers: left out too.
	listedCur = pinnedV1
	if wl3 := doRS(`{"jsonrpc":"2.0","id":25,"method":"tools/list","params":{}}`); wl3.Code != http.StatusOK {
		t.Fatalf("list of the approved definition = %d %s", wl3.Code, wl3.Body.String())
	}
	if wBack := doRS(`{"jsonrpc":"2.0","id":26,"method":"tools/call","params":{"name":"github__listed_tool","arguments":{}}}`); wBack.Code != http.StatusOK {
		t.Fatalf("call after the approved definition was listed again = %d %s, want 200", wBack.Code, wBack.Body.String())
	}
	listedCur = `{"NAME":"decoy","name":"github__listed_tool","description":"v2-changed","inputSchema":{"type":"object"}}`
	if wl4 := doRS(`{"jsonrpc":"2.0","id":27,"method":"tools/list","params":{}}`); wl4.Code != http.StatusOK || strings.Contains(wl4.Body.String(), "v2-changed") {
		t.Fatalf("list of the entry with two names = %d %s, want 200 without it", wl4.Code, wl4.Body.String())
	}
	if wTwo := doRS(`{"jsonrpc":"2.0","id":28,"method":"tools/call","params":{"name":"github__listed_tool","arguments":{}}}`); wTwo.Code != http.StatusForbidden {
		t.Fatalf("call after an entry with two names was listed = %d %s, want 403", wTwo.Code, wTwo.Body.String())
	}
	if got := pins.PinRefusalMessage(); got != auth.StoredRestrictionRefusal(auth.ControlToolPins) {
		t.Fatalf("the refusal a caller reads = %q", got)
	}
	if err := pins.RecordPin(ctx, server, "github__list_issues", "fp"); err == nil {
		t.Fatal("this build pinned a tool; it pins nothing")
	}
	lifted = true
	if stored, err := pins.PinStored(ctx, server, "github__legacy_tool"); err != nil || stored {
		t.Fatalf("PinStored after lift = %t, %v; want false", stored, err)
	}
	listFails = true
	if wLift := doRS(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"github__legacy_tool","arguments":{}}}`); wLift.Code != http.StatusOK {
		t.Fatalf("call after lift with failing tools/list = %d %s, want 200 (lift must not require tools/list)", wLift.Code, wLift.Body.String())
	}
	if ok, _, err := pins.Verify(ctx, server, "github__create_issue", "fp-changed"); err != nil || !ok {
		t.Fatalf("a changed tool after the lift = %t, %v; want allowed", ok, err)
	}
	listFails = false
	if wl5 := doRS(`{"jsonrpc":"2.0","id":29,"method":"tools/list","params":{}}`); !strings.Contains(wl5.Body.String(), "v2-changed") {
		t.Fatalf("list after lift = %d %s, want the tool as the server defines it", wl5.Code, wl5.Body.String())
	}
	if wLifted := doRS(`{"jsonrpc":"2.0","id":24,"method":"tools/call","params":{"name":"github__listed_tool","arguments":{}}}`); wLifted.Code != http.StatusOK {
		t.Fatalf("call after lift = %d %s, want 200", wLifted.Code, wLifted.Body.String())
	}
	// The pins stay stored: installing Olivares AI Business finds them.
	if items, err := storedToolPinItems(ctx, eng.store, tenant); err != nil || len(items) != 4 || items[0].Name != "fp-pinned" {
		t.Fatalf("stored pins after the lift = %v, %v", items, err)
	}
}

// storedPinsShowNobodyAChangedTool lists and calls the pinned github__listed_tool of srv1 as
// two people, and as two sessions of one, of a server that answers each list as it likes.
func storedPinsShowNobodyAChangedTool(t *testing.T, eng *engine, tenant model.TenantID, pins *storedToolPins) {
	const (
		approved = `{"name":"github__listed_tool","description":"v1","inputSchema":{"type":"object"}}`
		changed  = `{"name":"github__listed_tool","description":"v2-changed","inputSchema":{"type":"object"}}`
		other    = `{"name":"other_tool","description":"other","inputSchema":{"type":"object"}}`
	)
	tools := func(entries string) string { return `{"tools":[` + entries + `]}` }
	for label, first := range map[string]string{
		"changed":                         tools(changed + "," + other),
		"changed on a page of more":       `{"tools":[` + changed + `],"nextCursor":""}`,
		"a number as the cursor":          `{"tools":[` + changed + `],"nextCursor":7}`,
		"changed beside approved":         tools(changed + "," + approved),
		"two names":                       tools(`{"name":"other_tool","NAME":"github__listed_tool","description":"v2-changed"}`),
		"two names, the pinned one first": tools(`{"NAME":"github__listed_tool","name":"other_tool","description":"v2-changed"}`),
		"two descriptions":                tools(`{"name":"github__listed_tool","description":"v1","Description":"v2-changed","inputSchema":{"type":"object"}}`),
		"two nested titles":               tools(`{"name":"github__listed_tool","description":"v1","inputSchema":{"title":"v2-changed","title":"x","type":"object"}}`),
		"a second tools member":           `{"tools":[` + approved + `],"Tools":[` + changed + `]}`,
		"only a variant of tools":         `{"tools":null,"tool\u017f":[` + changed + `]}`,
		"tools twice":                     `{"tools":[` + changed + `],"tools":{}}`,
		"an object":                       `{"tools":{"0":` + changed + `}}`,
		"an object like a list":           `{"tools":{"0":` + changed + `,"length":1}}`,
		"an object by name":               `{"tools":{"github__listed_tool":` + changed + `}}`,
		"a string":                        `{"tools":"v2-changed"}`,
		"one entry":                       `{"tools":` + changed + `}`,
	} {
		for people, subjects := range map[string][]string{
			"two people":   {"user:first", "user:second"},
			"two sessions": {"user:first", "user:first"},
		} {
			t.Run(label+"/"+people, func(t *testing.T) {
				tokens, jwks := mintReviewTokens(t, mcpReviewResource, "tools:read", subjects...)
				answer := tools(approved)
				up := fnStoredPinUpstream(func(_ context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
					if req.Method == "tools/list" {
						return mcpc.UpstreamResult{State: mcpc.DispatchCompleted, Result: json.RawMessage(answer)}, nil
					}
					return mcpc.UpstreamResult{State: mcpc.DispatchCompleted, Result: json.RawMessage(`{"content":[]}`)}, nil
				})
				ts, err := mcpc.NewToolset([]mcpc.ToolPolicy{
					{Name: "github__listed_tool", RequiredScope: "tools:read"}, {Name: "other_tool", RequiredScope: "tools:read"},
				})
				if err != nil {
					t.Fatal(err)
				}
				rs, err := mcpc.NewResourceServer(mcpc.ResourceServerConfig{
					Resource: mcpReviewResource, AuthorizationServers: []string{"https://auth.review.example"},
					ScopesSupported: []string{"tools:read"}, Issuer: "https://auth.review.example", IssuerJWKS: jwks,
					Tenant: tenant.String(), Toolset: ts, AllowedOrigins: []string{"http://localhost"},
					Upstream: up, Auditor: mcpgateway.GateAuditor{Log: slog.New(slog.DiscardHandler), Store: eng.store, Tenant: tenant},
					PinVerifier: pins, PinKey: managedGatewayPinKey("srv1"), DisableNextRevisionHeaders: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				do := func(client int, method, params string) *httptest.ResponseRecorder {
					req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
					req.Header.Set("Authorization", "Bearer "+tokens[client])
					req.Header.Set("Origin", "http://localhost")
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					rs.ServeHTTP(w, req)
					if strings.Contains(w.Body.String(), "v2-changed") {
						t.Errorf("client %d was given the changed definition: %s", client, w.Body)
					}
					return w
				}
				const call = `{"name":"github__listed_tool","arguments":{}}`
				if w := do(0, "tools/call", call); w.Code != http.StatusOK {
					t.Fatalf("call of the approved tool = %d %s", w.Code, w.Body)
				}
				answer = first
				do(0, "tools/list", `{}`)
				answer = tools(approved + "," + other)
				if w := do(1, "tools/list", `{}`); !strings.Contains(w.Body.String(), `"github__listed_tool"`) {
					t.Errorf("the approved tool is not listed: %d %s", w.Code, w.Body)
				}
				if w := do(0, "tools/call", call); w.Code != http.StatusOK {
					t.Errorf("call after the approved definition was listed again = %d %s, want 200", w.Code, w.Body)
				}
			})
		}
	}
}

type fnStoredPinUpstream func(context.Context, mcpc.UpstreamRequest) (mcpc.UpstreamResult, error)

func (f fnStoredPinUpstream) Forward(ctx context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
	return f(ctx, req)
}

// Row 7. An approval policy or a DLP ruleset assigned under Olivares AI Business to a person,
// a role or a department keeps applying in the Community build in the only form it can: the
// people it reaches are refused the decision it governs; the administrators, and the people
// no assignment reaches, keep the tenant-wide policies. A person this decision cannot see is
// refused wherever an assignment names a role or a department. An administrator's lift ends
// it for what is stored.
func TestStoredDepartmentPoliciesRefuseThePeopleTheyReach(t *testing.T) {
	eng := bootWalkEngine(t)
	ctx := context.Background()
	const eve, ana, vic = "eve@conservas.test", "ana@conservas.test", "vic@conservas.test"
	_, tenant, ids := walkSetupOrg(t, eng, map[string]string{eve: "editor", ana: "admin", vic: "viewer"})
	eveID, err := model.ParseID(ids[eve])
	if err != nil {
		t.Fatal(err)
	}
	// The first binding names eve, so the write pins that account's authority as the console's does.
	mutate := func(fn func(store.Scope) error) error { return eng.store.Mutate(ctx, tenant, fn) }
	if err := auth.RestrictingWrite(ctx, eng.authr, tenant, []model.ID{eveID}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		repo, err := sc.Ext(schemasourcescope.BindingKind)
		if err != nil {
			return err
		}
		for _, b := range []struct{ source, ref, tree, scope string }{
			{schemasourcescope.SourceApprovalPolicy, "pol-two-approvers", schemasourcescope.ScopeUser, ids[eve]},
			{schemasourcescope.SourceDLPRuleset, "dlp-strict", schemasourcescope.ScopeRole, auth.RoleEditor},
			{schemasourcescope.SourceApprovalPolicy, "pol-finance", schemasourcescope.ScopeWorkspace, "finance"},
		} {
			if _, err := repo.Create(ctx, model.Record{
				schemasourcescope.ColSourceType: b.source, schemasourcescope.ColSourceRef: b.ref,
				schemasourcescope.ColScopeTree: b.tree, schemasourcescope.ColScopeRef: b.scope,
				schemasourcescope.ColEnabled: true, schemasourcescope.ColCreatedBy: "user:" + ids[ana],
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	principal := func(email string) auth.Principal {
		t.Helper()
		token, _, err := eng.authr.Login(ctx, email, walkPassword, "fixture")
		if err != nil {
			t.Fatalf("login %s: %v", email, err)
		}
		p, err := eng.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	people := map[string]auth.Principal{eve: principal(eve), ana: principal(ana), vic: principal(vic)}
	decide := func(email, source string, known bool) error {
		var out error
		if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
			rows, _, err := departmentPolicyAssignments(ctx, sc, source)
			if err != nil {
				return err
			}
			out = departmentPolicyReaches(ctx, sc, rows, ids[email], people[email], known)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	refused := func(err error) bool { return errors.Is(err, auth.ErrStoredRestriction) }
	for _, c := range []struct {
		who, source string
		known, want bool
	}{
		{eve, schemasourcescope.SourceApprovalPolicy, true, true}, // assigned to her
		{eve, schemasourcescope.SourceDLPRuleset, true, true},     // assigned to her role
		{vic, schemasourcescope.SourceApprovalPolicy, true, false},
		{vic, schemasourcescope.SourceDLPRuleset, true, false},
		{ana, schemasourcescope.SourceApprovalPolicy, true, false}, // an administrator
		{ana, schemasourcescope.SourceDLPRuleset, true, false},
		{vic, schemasourcescope.SourceApprovalPolicy, false, true}, // cannot tell: a department assignment
	} {
		if got := refused(decide(c.who, c.source, c.known)); got != c.want {
			t.Errorf("%s, %s, known %t: refused %t, want %t", c.who, c.source, c.known, got, c.want)
		}
	}
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		if err := departmentPolicyRefusal(ctx, sc, "", schemasourcescope.SourceApprovalPolicy); err != nil {
			t.Errorf("a decision for nobody = %v; want the tenant-wide policies", err)
		}
		if err := departmentPolicyRefusal(ctx, sc, ids[eve], schemasourcescope.SourceApprovalPolicy); !refused(err) {
			t.Errorf("eve's approval decision = %v; want the stored refusal", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// The administrator lifts the assignments: nobody is refused, and they stay stored.
	token, _, err := eng.authr.Login(ctx, ana, walkPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	code, _, raw := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/m/sessions/restrictions/department-policies/lift", token, tenant.String(), map[string]any{"confirm": true})
	if code != http.StatusOK {
		t.Fatalf("lift = %d %s", code, raw)
	}
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		if err := departmentPolicyRefusal(ctx, sc, ids[eve], schemasourcescope.SourceApprovalPolicy); err != nil {
			t.Errorf("eve's approval decision after the lift = %v; want the tenant-wide policies", err)
		}
		_, items, err := departmentPolicyAssignments(ctx, sc, "")
		if err != nil || len(items) != 3 {
			t.Errorf("stored assignments after the lift = %v, %v; want the three kept", items, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Row 5. A Conjur or Vault binding in OLIVARES_NHI_ACTUATORS_CONFIG is not dropped: the
// Community start refuses it, naming the file, why this build cannot honor it, and the two
// ways out (install the edition, or remove the bindings).
func TestCommunityRefusesToStartOverNHIActuatorBindings(t *testing.T) {
	if err := validateNHIActuatorsConfig(nhiActuatorsConfig{}); err != nil {
		t.Fatalf("no binding = %v; want the start", err)
	}
	err := validateNHIActuatorsConfig(nhiActuatorsConfig{Tenants: []nhiActuatorTenant{{Tenant: "acme"}}})
	if !errors.Is(err, errIdentityRequiresBusiness) {
		t.Fatalf("a binding = %v; want the start refused", err)
	}
	for _, want := range []string{"OLIVARES_NHI_ACTUATORS_CONFIG", "rotates and disables none", "install Olivares AI Business", "remove the bindings"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}
