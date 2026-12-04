// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Edition placement. The committed documents are what the Community build prints: every
// operation the binary registers except the ones placed above Community and the ones
// communityUndescribed names (api.CommunityPublishes). This file reads the same two sources that function reads, the
// route gate's tables in core/api/edition_routes.go and core/modulespec/modules.json, so the
// gate knows which registered operations the documents leave out on purpose and which one
// is missing because the document is stale.

package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

const (
	editionRoutesRel = "core/api/edition_routes.go"
	moduleSpecsRel   = "core/modulespec/modules.json"
)

// routeRow is one row of a route gate table: a prefix (or, exact, one route), its verbs,
// and whether the edition it names is above Community.
type routeRow struct {
	prefix  string
	methods []string
	paid    bool
}

func (r routeRow) covers(method, pattern string) bool {
	if pattern != r.prefix && !strings.HasPrefix(pattern, r.prefix+"/") {
		return false
	}
	for _, m := range r.methods {
		if m == method {
			return true
		}
	}
	return false
}

// placement answers which operations the Community documents describe.
type placement struct {
	undescribed  []routeRow // communityUndescribed: served in Community only by a 501 stub
	open, placed []routeRow
	exact        *routeRow
	modules      map[string]string // namespace -> edition
}

// community mirrors api.CommunityPublishes over the key "METHOD /path".
func (p *placement) community(key string) bool {
	method, pattern, _ := strings.Cut(key, " ")
	for _, r := range p.undescribed {
		if r.covers(method, pattern) {
			return false
		}
	}
	for _, r := range p.open {
		if r.covers(method, pattern) {
			return true
		}
	}
	if p.exact != nil && p.exact.methods[0] == method && p.exact.prefix == pattern {
		return !p.exact.paid
	}
	for _, r := range p.placed {
		if r.covers(method, pattern) {
			return !r.paid
		}
	}
	if rest, ok := strings.CutPrefix(pattern, betaPathPrefix); ok {
		namespace, _, _ := strings.Cut(rest, "/")
		if edition, ok := p.modules[namespace]; ok && edition != "community" {
			return false
		}
	}
	return true
}

// storedRead reports whether key reads or removes what a person stored under a route family
// placed with reads below: a GET, HEAD or DELETE under a placedRoutes row above Community that
// places none of those verbs. Such an operation stays in every edition (EDITIONS 3.15).
func (p *placement) storedRead(key string) bool {
	method, pattern, _ := strings.Cut(key, " ")
	if method != "GET" && method != "HEAD" && method != "DELETE" {
		return false
	}
	for _, r := range p.placed {
		if !r.paid || (pattern != r.prefix && !strings.HasPrefix(pattern, r.prefix+"/")) {
			continue
		}
		for _, m := range r.methods {
			if m == "GET" || m == "HEAD" || m == "DELETE" {
				return false
			}
		}
		return true
	}
	return false
}

// readPlacement reads the placement of root. A tree without the route gate's table (the
// throwaway trees of the self-test and the unit tests) places nothing: every operation is
// Community. A table that exists and cannot be read is CANNOT LOOK.
func readPlacement(root string) (*placement, error) {
	p := &placement{modules: map[string]string{}}
	src, err := os.ReadFile(filepath.Join(root, editionRoutesRel))
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return nil, blind("%s: %v", editionRoutesRel, err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), editionRoutesRel, src, 0)
	if err != nil {
		return nil, blind("%s does not parse: %v", editionRoutesRel, err)
	}
	values := map[string]ast.Expr{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if i < len(vs.Values) {
					values[name.Name] = vs.Values[i]
				}
			}
		}
	}
	rows := func(name string, edition bool) ([]routeRow, error) {
		lit, ok := values[name].(*ast.CompositeLit)
		if !ok {
			return nil, blind("%s declares no %s table this gate can read", editionRoutesRel, name)
		}
		var out []routeRow
		for _, elt := range lit.Elts {
			row, err := readRow(name, elt, edition)
			if err != nil {
				return nil, err
			}
			out = append(out, row)
		}
		return out, nil
	}
	if p.open, err = rows("openRoutes", false); err != nil {
		return nil, err
	}
	if p.undescribed, err = rows("communityUndescribed", false); err != nil {
		return nil, err
	}
	if p.placed, err = rows("placedRoutes", true); err != nil {
		return nil, err
	}
	exact, ok := values["sharedProviderCreate"].(*ast.CompositeLit)
	if !ok || len(exact.Elts) < 3 {
		return nil, blind("%s declares no sharedProviderCreate route this gate can read", editionRoutesRel)
	}
	method, ok1 := selectorName(exact.Elts[0], "http", "Method")
	pattern, ok2 := stringLit(exact.Elts[1])
	edition, ok3 := selectorName(exact.Elts[2], "license", "Edition")
	if !ok1 || !ok2 || !ok3 {
		return nil, blind("%s: sharedProviderCreate is not (http.Method…, \"route\", license.Edition…, …)", editionRoutesRel)
	}
	p.exact = &routeRow{prefix: pattern, methods: []string{strings.ToUpper(method)}, paid: edition != "Community"}

	raw, err := os.ReadFile(filepath.Join(root, moduleSpecsRel))
	if err != nil {
		return nil, blind("%s: %v", moduleSpecsRel, err)
	}
	var specs []struct {
		Namespace string `json:"namespace"`
		Edition   string `json:"edition"`
	}
	if err := json.Unmarshal(raw, &specs); err != nil || len(specs) == 0 {
		return nil, blind("%s is not a non-empty module list: %v", moduleSpecsRel, err)
	}
	for _, s := range specs {
		if s.Namespace == "" || s.Edition == "" {
			return nil, blind("%s has a row without a namespace or an edition", moduleSpecsRel)
		}
		p.modules[s.Namespace] = s.Edition
	}
	return p, nil
}

// readRow reads {"prefix", "VERBS"} or, with edition, {"prefix", "VERBS", license.EditionX, …}.
func readRow(table string, elt ast.Expr, edition bool) (routeRow, error) {
	lit, ok := elt.(*ast.CompositeLit)
	want := 2
	if edition {
		want = 3
	}
	if !ok || len(lit.Elts) < want {
		return routeRow{}, blind("%s: a %s row is not a literal of at least %d fields", editionRoutesRel, table, want)
	}
	prefix, ok1 := stringLit(lit.Elts[0])
	methods, ok2 := stringLit(lit.Elts[1])
	if !ok1 || !ok2 {
		return routeRow{}, blind("%s: a %s row does not start with two string literals", editionRoutesRel, table)
	}
	row := routeRow{prefix: strings.TrimSuffix(prefix, "/"), methods: strings.Fields(methods)}
	if edition {
		name, ok := selectorName(lit.Elts[2], "license", "Edition")
		if !ok {
			return routeRow{}, blind("%s: the %s row %q names no license.Edition", editionRoutesRel, table, prefix)
		}
		row.paid = name != "Community"
	}
	return row, nil
}

// selectorName returns X of pkg.<prefix>X.
func selectorName(e ast.Expr, pkg, prefix string) (string, bool) {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != pkg || !strings.HasPrefix(sel.Sel.Name, prefix) {
		return "", false
	}
	return strings.TrimPrefix(sel.Sel.Name, prefix), true
}
