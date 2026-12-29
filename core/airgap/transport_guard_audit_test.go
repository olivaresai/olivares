// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// extraTransportGuardAllowlist allows commercial overlay tests (built with
// private modules/tools outside the core binary) to register standalone
// &http.Transport{} sites without listing private paths in this file.
var extraTransportGuardAllowlist = map[string]string{}

// TestAllCustomHTTPTransportsUseAirgapGuard walks every non-test Go file in the
// repository and fails if any &http.Transport{...} constructor bypasses the
// OLIVARES_AIRGAP=1 zero-egress fence (airgap.GuardTransport / airgap.GuardDialer /
// netbind.WrapOutboundTransport) without an explicit allowlisted local-only reason.
//
// A clone of a guarded transport has the fence in its DialContext. A function that assigns
// another dialer, or a proxy, takes the fence off, and it is held to the same rule.
func TestAllCustomHTTPTransportsUseAirgapGuard(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	// Allowlisted non-guarded &http.Transport{} sites: ONLY local-only (Unix socket,
	// hardcoded loopback, or local sandbox tunnel) transports, the airgap guard itself,
	// or standalone example harnesses outside the olivares binary.
	// Map key: "<posix-rel-path>:<enclosing-func-name>" -> reason.
	allowlist := map[string]string{
		"core/airgap/dialguard.go:WrapTransport":                                                          "airgap dial guard implementation",
		"core/airgap/dialguard.go:GuardTransport":                                                         "airgap transport guard implementation",
		"sdk/netbind/egress_guard.go:WrapOutboundTransport":                                               "outbound transport guard of the SDK",
		"core/runtime/executor/httpclient.go:unixHTTPClient":                                              "local Unix domain socket only (Docker daemon)",
		"core/runtime/sandboxrt/confined.go:deliverProbe":                                                 "only the connection it is given, to its job's egress proxy",
		"connectors/runtime/docker.go:dockerClient":                                                       "local Unix domain socket only (Docker daemon)",
		"modules/sessions/egress/namespace_linux.go:endpointRelay":                                        "local Unix domain socket relay to session proxy",
		"modules/sessions/preview.go:newPreviewProxy":                                                     "local sandbox preview tunnel dialer",
		"cmd/olivares/internal/agenttoolsapi/signin_callback_owner_linux.go:deliverOwnedLoopbackCallback": "hardcoded 127.0.0.1/::1 loopback callback only",
		"cmd/olivares/internal/agenttoolsapi/signin_callback_owner_other.go:deliverOwnedLoopbackCallback": "hardcoded 127.0.0.1/::1 loopback callback only",
		"examples/redteam-harness/main.go:execute":                                                        "standalone example harness outside olivares binary",
	}

	allowed := func(key string) bool {
		_, here := allowlist[key]
		_, overlay := extraTransportGuardAllowlist[key]
		return here || overlay
	}

	skipDirs := map[string]bool{
		".git": true, "ee": true, "web": true, "docs-site": true, "node_modules": true, "vendor": true,
	}

	fset := token.NewFileSet()
	var violations []string
	var audited, replaced int

	err = filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		relFS, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relFS)

		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}

		var stack []ast.Node
		ast.Inspect(file, func(n ast.Node) bool {
			if n == nil {
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				return false
			}
			stack = append(stack, n)

			unary, ok := n.(*ast.UnaryExpr)
			if !ok || unary.Op != token.AND {
				return true
			}
			comp, ok := unary.X.(*ast.CompositeLit)
			if !ok || !isHTTPTransportType(comp.Type) {
				return true
			}
			audited++

			if isGuardedTransportSite(stack, comp) {
				return true
			}

			fnName := enclosingFuncName(stack)
			if allowed(rel + ":" + fnName) {
				return true
			}
			pos := fset.Position(unary.Pos())
			violations = append(violations, rel+":"+itoaPos(pos.Line)+" ("+fnName+") missing airgap.GuardTransport / airgap.GuardDialer / netbind.WrapOutboundTransport")
			return true
		})
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			at, lost := unfencedAssignment(fn)
			if at == token.NoPos {
				continue
			}
			replaced++
			if lost && !allowed(rel+":"+fn.Name.Name) {
				violations = append(violations, rel+":"+itoaPos(fset.Position(at).Line)+" ("+fn.Name.Name+") replaces the dialer or the proxy of a transport and does not guard it afterwards")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
	if audited == 0 || replaced == 0 {
		t.Fatalf("audited %d &http.Transport{} site(s) and %d function(s) that replace a dialer: expected at least one of each", audited, replaced)
	}
	if len(violations) > 0 {
		t.Fatalf("unguarded custom http.Transport site(s) found:\n  %s", strings.Join(violations, "\n  "))
	}
}

// unfencedAssignment returns where fn last gives a transport another dialer or proxy, and whether
// that leaves it without the fence. A transport guard called after the assignment puts the fence
// back; a new dialer is also right when the function builds it on a guarded one.
func unfencedAssignment(fn *ast.FuncDecl) (at token.Pos, lost bool) {
	var dialer, proxy, guard token.Pos
	var onGuardedDialer bool
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, target := range n.Lhs {
				field, ok := target.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				switch field.Sel.Name {
				case "DialContext", "Dial", "DialTLSContext", "DialTLS":
					dialer = max(dialer, n.Pos())
				case "Proxy":
					if value, ok := n.Rhs[min(i, len(n.Rhs)-1)].(*ast.Ident); !ok || value.Name != "nil" {
						proxy = max(proxy, n.Pos())
					}
				}
			}
		case *ast.CallExpr:
			if isGuardCall(n) {
				guard = max(guard, n.Pos())
			}
			onGuardedDialer = onGuardedDialer || isDialerGuardCall(n)
		}
		return true
	})
	return max(dialer, proxy), proxy > guard || dialer > guard && !onGuardedDialer
}

func isHTTPTransportType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "http" && sel.Sel.Name == "Transport"
}

func isGuardedTransportSite(stack []ast.Node, comp *ast.CompositeLit) bool {
	// Case 1: directly passed to airgap.GuardTransport / airgap.WrapTransport / netbind.WrapOutboundTransport.
	for i := len(stack) - 2; i >= 0; i-- {
		call, ok := stack[i].(*ast.CallExpr)
		if !ok {
			continue
		}
		if isGuardCall(call) {
			return true
		}
	}
	// Case 2: enclosing function uses airgap.GuardDialer / netbind.GuardOutboundDialer and sets Proxy: nil.
	hasNilProxy := false
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Proxy" {
			continue
		}
		if val, ok := kv.Value.(*ast.Ident); ok && val.Name == "nil" {
			hasNilProxy = true
		}
	}
	if hasNilProxy {
		for i := len(stack) - 1; i >= 0; i-- {
			if fn, ok := stack[i].(*ast.FuncDecl); ok {
				found := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isDialerGuardCall(call) {
						found = true
						return false
					}
					return !found
				})
				return found
			}
		}
	}
	return false
}

func isGuardCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	switch pkg.Name + "." + sel.Sel.Name {
	case "airgap.GuardTransport", "airgap.WrapTransport", "netbind.WrapOutboundTransport":
		return true
	}
	return false
}

func isDialerGuardCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	switch pkg.Name + "." + sel.Sel.Name {
	case "airgap.GuardDialer", "netbind.GuardOutboundDialer":
		return true
	}
	return false
}

func enclosingFuncName(stack []ast.Node) string {
	for i := len(stack) - 1; i >= 0; i-- {
		if fn, ok := stack[i].(*ast.FuncDecl); ok && fn.Name != nil {
			return fn.Name.Name
		}
	}
	return "<file>"
}

func itoaPos(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
