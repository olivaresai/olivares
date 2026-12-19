// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestDeriveFromDocValidAndRefusalsP56(t *testing.T) {
	got, err := deriveFromDoc("handleListItems", "handleListItems lists all configured items for the active workspace.")
	if err != nil {
		t.Fatalf("deriveFromDoc valid: %v", err)
	}
	if got != "Lists all configured items for the active workspace." {
		t.Errorf("got = %q", got)
	}

	// Short first sentence should include second sentence to clear sentenceFloor.
	twoSent, err := deriveFromDoc("handleGetItem", "handleGetItem returns one item. Includes metadata and status fields for operators.")
	if err != nil {
		t.Fatalf("deriveFromDoc two sentences: %v", err)
	}
	if !strings.Contains(twoSent, "Includes metadata") {
		t.Errorf("expected second sentence included, got %q", twoSent)
	}

	badCases := []struct {
		name, handler, doc string
	}{
		{"empty handler", "", "returns items."},
		{"empty doc", "handleList", "   "},
		{"wrong prefix", "handleList", "otherFunc lists all items."},
		{"copula", "handleList", "handleList is the endpoint for listing items."},
		{"non-verb", "handleList", "handleList return all items in the workspace."},
	}
	for _, tc := range badCases {
		if _, err := deriveFromDoc(tc.handler, tc.doc); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

func TestValidateDescriptionRulesP56(t *testing.T) {
	if err := validateDescription("Lists the configured connectors for the workspace."); err != nil {
		t.Fatalf("valid description failed: %v", err)
	}

	bad := []struct {
		name, text string
	}{
		{"empty", ""},
		{"leading space", " Lists the configured connectors."},
		{"double space", "Lists  the configured connectors."},
		{"too short", "Lists items."},
		{"too few words", "ConfigurationList."},
		{"no full stop", "Lists the configured connectors for the workspace"},
		{"lowercase start", "lists the configured connectors for the workspace."},
		{"control char", "Lists the configured\tconnectors for the workspace."},
		{"forbidden jsdoc", "Lists items *" + "/ breaking comment syntax."},
		{"forbidden claim", "Provides an im" + "possible guarantee on every request."},
		{"internal session", "Implements the " + "S" + "1234 workflow for operators."},
		{"hedged count", "Returns approximately 12 items for the workspace."},
		{"reflector echo", "governance module route for listing workspace items."},
		{"too long", "Lists " + strings.Repeat("a", maxDescription) + "."},
	}
	for _, tc := range bad {
		if err := validateDescription(tc.text); err == nil {
			t.Errorf("%s: expected validation error for %q", tc.name, tc.text)
		}
	}
}

func TestTakeSentencesUpperFirstAndClipP56(t *testing.T) {
	// Abbreviation "e.g." followed by lowercase must not end sentence early.
	s := "Lists items, e.g. connectors and routes. Second sentence follows here."
	got := takeSentences(s, 20)
	if got != "Lists items, e.g. connectors and routes." {
		t.Errorf("takeSentences = %q", got)
	}
	if end := nextSentenceEnd("no period here", 0); end != 0 {
		t.Errorf("nextSentenceEnd without period = %d, want 0", end)
	}
	if got := upperFirst("returns one."); got != "Returns one." {
		t.Errorf("upperFirst = %q", got)
	}
	if got := upperFirst(""); got != "" {
		t.Errorf("upperFirst(\"\") = %q", got)
	}
	short := "short text"
	if clip(short) != short {
		t.Errorf("clip(short) = %q", clip(short))
	}
	long := strings.Repeat("x", 85)
	clipped := clip(long)
	if !strings.HasSuffix(clipped, "…") || len(clipped) >= len(long) {
		t.Errorf("unexpected clip(long): %q", clipped)
	}
}

func TestPlacementCommunityAndStoredReadP56(t *testing.T) {
	p := &placement{
		undescribed: []routeRow{{prefix: "/v1/stub", methods: []string{"POST"}}},
		open:        []routeRow{{prefix: "/v1/paid/health", methods: []string{"GET"}}},
		exact:       &routeRow{prefix: "/v1/providers", methods: []string{"POST"}, paid: true},
		placed: []routeRow{
			{prefix: "/v1/paid", methods: []string{"POST", "PUT"}, paid: true},
			{prefix: "/v1/paid-all", methods: []string{"GET", "POST"}, paid: true},
		},
		modules: map[string]string{
			"entmod": "enterprise",
			"commod": "community",
		},
	}

	if p.community("POST /v1/stub") {
		t.Error("undescribed route should not be in community")
	}
	if !p.community("GET /v1/paid/health") {
		t.Error("open route should be in community")
	}
	if p.community("POST /v1/providers") {
		t.Error("paid exact route should not be in community")
	}
	if p.community("POST /v1/paid/items") {
		t.Error("paid prefix route should not be in community")
	}
	if p.community("GET " + betaPathPrefix + "entmod/list") {
		t.Error("enterprise module beta route should not be in community")
	}
	if !p.community("GET " + betaPathPrefix + "commod/list") {
		t.Error("community module beta route should be in community")
	}

	if !p.storedRead("GET /v1/paid/items") || !p.storedRead("DELETE /v1/paid/items/1") {
		t.Error("GET/DELETE on write-only placed family should be storedRead")
	}
	if p.storedRead("POST /v1/paid/items") {
		t.Error("POST should not be storedRead")
	}
	if p.storedRead("GET /v1/paid-all/items") {
		t.Error("GET on family that also places GET should not be storedRead")
	}

	empty, err := readPlacement(t.TempDir())
	if err != nil || empty == nil || !empty.community("GET /v1/anything") {
		t.Fatalf("readPlacement on absent table = (%v, %v)", empty, err)
	}
}

func TestCommunityOnlyAndRefusalHelpersP56(t *testing.T) {
	parse := func(src string) *ast.File {
		f, err := parser.ParseFile(token.NewFileSet(), "f.go", src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	if !communityOnly(parse("//go:build !enterprise\n\npackage p\n")) {
		t.Error("expected //go:build !enterprise to be communityOnly")
	}
	if communityOnly(parse("//go:build enterprise\n\npackage p\n")) {
		t.Error("expected //go:build enterprise not to be communityOnly")
	}
	if communityOnly(parse("package p\n")) {
		t.Error("expected untagged file not to be communityOnly")
	}

	bodyFile := parse(`package p
func h() {
	w.Header().Set("X-Test", "1")
	writeJSON(w, http.StatusForbidden, nil)
	api.WriteJSON(w, http.StatusNotImplemented, nil)
	writeJSON(w, http.StatusOK, nil)
}`)
	stmts := bodyFile.Decls[0].(*ast.FuncDecl).Body.List
	callAt := func(i int) *ast.CallExpr { return stmts[i].(*ast.ExprStmt).X.(*ast.CallExpr) }

	if !headerSet(callAt(0)) {
		t.Error("expected w.Header().Set(...) to match headerSet")
	}
	if headerSet(callAt(1)) {
		t.Error("expected writeJSON not to match headerSet")
	}
	if !refusalWrite(callAt(1)) || !refusalWrite(callAt(2)) {
		t.Error("expected 403 and 501 writeJSON calls to match refusalWrite")
	}
	if refusalWrite(callAt(3)) {
		t.Error("expected 200 writeJSON call not to match refusalWrite")
	}
}
