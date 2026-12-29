// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package keyguard

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// unguarded are the clients that send no credential, and why.
var unguarded = map[string]string{
	"runtime/docker.go":       "asks the container daemon through its local socket, with no credential",
	"tak/posture.go":          "signs in with a client certificate and sends no credential of its own",
	"claude-api/sigv4doer.go": "the request is checked before it is signed (sigV4Doer.Do)",
}

// Every HTTP client a connector builds refuses to send a private key. A new one that does not
// go through Transport, or through a shared client that does, fails here.
func TestEveryHTTPClientIsGuarded(t *testing.T) {
	root := filepath.Join("..", "..")
	found := map[string]bool{}
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if strings.HasPrefix(name, "internal/keyguard/") || strings.HasSuffix(filepath.Dir(name), "test") {
			return nil
		}
		files++
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		report := func(node ast.Node, what string) {
			if _, ok := unguarded[name]; ok {
				found[name] = true
				return
			}
			t.Errorf("%s: %s: use keyguard.Transport, or a shared client (httpx, content, delivery, modelprovider)", fset.Position(node.Pos()), what)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CompositeLit:
				if isHTTP(n.Type, "Client") && !guarded(fset, n) {
					report(n, "an http.Client that can send a private key")
				}
			case *ast.SelectorExpr:
				for _, shortcut := range []string{"DefaultClient", "Get", "Head", "Post", "PostForm"} {
					if isHTTP(n, shortcut) {
						report(n, "http."+shortcut+" can send a private key")
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Fatalf("only %d files read: the census does not see the connectors", files)
	}
	for name := range unguarded {
		if !found[name] {
			t.Errorf("%s builds no unguarded client any more: take it off the list", name)
		}
	}
}

// core/egress.GuardedClient is the engine's client for an address somebody typed: a webhook, a
// notification destination, a chat bridge. core may not import this package, so each caller
// puts the guard around it.
func TestEveryEngineClientForATypedAddressIsGuarded(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	files, calls := 0, 0
	for _, dir := range []string{"cmd/olivares", "modules"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files++
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			allowed := map[ast.Expr]bool{}
			ast.Inspect(file, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.SelectorExpr:
					// Only its dialer is taken, for a connection that is not HTTP.
					if n.Sel.Name == "Transport" {
						allowed[n.X] = true
					}
				case *ast.CallExpr:
					if isSelector(n.Fun, "delivery", "GuardClient") && len(n.Args) == 1 {
						allowed[n.Args[0]] = true
					}
					if isSelector(n.Fun, "egress", "GuardedClient") {
						calls++
						if !allowed[n] {
							t.Errorf("%s: egress.GuardedClient can send a private key: put delivery.GuardClient around it", fset.Position(n.Pos()))
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 || calls == 0 {
		t.Fatalf("%d files and %d calls read: the census does not see the engine", files, calls)
	}
}

func isHTTP(expr ast.Expr, name string) bool { return isSelector(expr, "http", name) }

func isSelector(expr ast.Expr, pkg, name string) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	ident, ok := selector.X.(*ast.Ident)
	return ok && ident.Name == pkg
}

func guarded(fset *token.FileSet, client *ast.CompositeLit) bool {
	for _, element := range client.Elts {
		field, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := field.Key.(*ast.Ident); !ok || key.Name != "Transport" {
			continue
		}
		var value strings.Builder
		if printer.Fprint(&value, fset, field.Value) != nil {
			return false
		}
		for _, guard := range []string{"keyguard.Transport(", "boundedhttp.StallTransport(", "liveTransport(", "refuseRedirects{"} {
			if strings.HasPrefix(value.String(), guard) {
				return true
			}
		}
	}
	return false
}
