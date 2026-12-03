// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Community refusals. A Community build registers some routes only to refuse them: the
// handler is an edition twin (a file compiled in Community and not in the licensed build)
// that answers 403 edition_required or 501 business_required and does nothing else. The
// Community documents describe what the Community build serves, so such a route belongs in
// them only while its placement is pending (refusals_test.go names each one).

package main

import (
	"go/ast"
	"go/build/constraint"
)

// communityOnly reports whether f is an edition twin: its build constraint selects it in
// the Community build and not in the licensed one.
func communityOnly(f *ast.File) bool {
	for _, group := range f.Comments {
		if group.Pos() > f.Package {
			break
		}
		for _, c := range group.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			platform := func(tag string) bool { return tag == "linux" || tag == "amd64" }
			return expr.Eval(platform) && !expr.Eval(func(tag string) bool { return tag == "enterprise" || platform(tag) })
		}
	}
	return false
}

// refuses reports whether fd, declared in an edition twin, only answers a refusal: its body
// is optional header sets followed by one refusal write (writeJSON with 403 or 501) or by
// one call to another such function of the package. A handler that reads, writes or
// answers anything else serves something, and is never a refusal.
func (p *pkg) refuses(fd *ast.FuncDecl, seen map[*ast.FuncDecl]bool) bool {
	if fd == nil || fd.Body == nil || seen[fd] || !p.twins[p.files[fd]] || len(fd.Body.List) == 0 {
		return false
	}
	seen[fd] = true
	last := len(fd.Body.List) - 1
	for i, stmt := range fd.Body.List {
		es, ok := stmt.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := es.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		if i < last {
			if !headerSet(call) {
				return false
			}
			continue
		}
		return refusalWrite(call) || p.refuses(p.callee(fd, call), seen)
	}
	return false
}

// headerSet matches w.Header().Set(...).
func headerSet(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Set" {
		return false
	}
	inner, ok := sel.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	h, ok := inner.Fun.(*ast.SelectorExpr)
	return ok && h.Sel.Name == "Header"
}

// refusalWrite matches writeJSON(w, http.StatusForbidden|http.StatusNotImplemented, …).
func refusalWrite(call *ast.CallExpr) bool {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		if fn.Name != "writeJSON" {
			return false
		}
	case *ast.SelectorExpr:
		if fn.Sel.Name != "WriteJSON" {
			return false
		}
	default:
		return false
	}
	if len(call.Args) < 2 {
		return false
	}
	status, ok := call.Args[1].(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := status.X.(*ast.Ident)
	return ok && pkg.Name == "http" && (status.Sel.Name == "StatusForbidden" || status.Sel.Name == "StatusNotImplemented")
}

// callee resolves a call of fd to a function or to a method on fd's own receiver.
func (p *pkg) callee(fd *ast.FuncDecl, call *ast.CallExpr) *ast.FuncDecl {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return p.funcs[fn.Name]
	case *ast.SelectorExpr:
		if id, ok := fn.X.(*ast.Ident); ok && id.Name != "" && id.Name == recvName(fd) {
			return p.methods[recvType(fd)+"."+fn.Sel.Name]
		}
	}
	return nil
}
