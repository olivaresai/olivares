// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// watchedSealer is the test sealer that also counts what it opens, so a test can say that
// a refused request opened no value, not only that its answer carried none.
type watchedSealer struct {
	fakeSealer
	mu     sync.Mutex
	opened int
}

func (s *watchedSealer) Open(ctx context.Context, scope model.TenantID, sealed string) ([]byte, error) {
	s.mu.Lock()
	s.opened++
	s.mu.Unlock()
	return s.fakeSealer.Open(ctx, scope, sealed)
}

func (s *watchedSealer) opens() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opened
}

// valueDoors returns, as "METHOD /path", every route this package registers whose handler
// opens a stored secret's value for a person. It reads the package's source: a handler
// opens a value when it calls SecretStore.Reveal (four arguments; the secret type's own
// Reveal takes none), VaultTOTP or UseOwnVaultItem, itself or through a function of this
// package, and a route is a coreRoute registration, under the Route prefixes around it.
// A new route that hands out a value is therefore in the walk without being added by hand.
func valueDoors(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]map[string]bool{} // function -> the names it calls
	opens := map[string]bool{}            // functions that open a value
	var parsed []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if calls[fn.Name.Name] == nil {
				calls[fn.Name.Name] = map[string]bool{}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					calls[fn.Name.Name][fun.Name] = true
				case *ast.SelectorExpr:
					calls[fn.Name.Name][fun.Sel.Name] = true
					if name := fun.Sel.Name; name == "Reveal" && len(call.Args) == 4 || name == "VaultTOTP" || name == "UseOwnVaultItem" {
						opens[fn.Name.Name] = true
					}
				}
				return true
			})
		}
	}
	for grew := true; grew; {
		grew = false
		for fn, callees := range calls {
			if opens[fn] {
				continue
			}
			for callee := range callees {
				if opens[callee] {
					opens[fn], grew = true, true
					break
				}
			}
		}
	}
	text := func(e ast.Expr) string {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return ""
		}
		s, _ := strconv.Unquote(lit.Value)
		return s
	}
	var doors []string
	var walk func(n ast.Node, prefix string)
	walk = func(n ast.Node, prefix string) {
		ast.Inspect(n, func(c ast.Node) bool {
			call, ok := c.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Route" && len(call.Args) == 2 {
				if body, ok := call.Args[1].(*ast.FuncLit); ok {
					under := prefix
					if router, ok := sel.X.(*ast.Ident); ok && router.Name == "v1" {
						under = "/v1"
					}
					walk(body.Body, under+text(call.Args[0]))
					return false
				}
			}
			if fun, ok := call.Fun.(*ast.Ident); ok && fun.Name == "coreRoute" && len(call.Args) == 5 {
				under := prefix
				if router, ok := call.Args[0].(*ast.Ident); ok && router.Name == "v1" {
					under = "/v1"
				}
				handles := false
				ast.Inspect(call.Args[4], func(h ast.Node) bool {
					switch name := h.(type) {
					case *ast.Ident:
						handles = handles || opens[name.Name]
					case *ast.SelectorExpr:
						handles = handles || opens[name.Sel.Name]
					}
					return true
				})
				if handles {
					path := strings.TrimSuffix(under+text(call.Args[2]), "/")
					doors = append(doors, text(call.Args[1])+" "+path)
				}
			}
			return true
		})
	}
	for _, file := range parsed {
		walk(file, "")
	}
	slices.Sort(doors)
	return slices.Compact(doors)
}

// A secret that agents use is one nobody reads. Every door that hands
// a stored value to a person (every registered route whose handler opens one: today the
// reveal and the authenticator-code routes; in the organization's store and in the
// deployment's) refuses each kind of name the engine keeps
// for agents: a session secret, an MCP credential, a managed credential, a connection's
// credential, a Git host's token and a provider record's key. It refuses the administrator
// who entered it, another administrator and the superadmin alike, with the step-up passed,
// so the refusal is the kind's and not the step-up's. No answer carries the value and no
// value is opened. The gRPC API has no method that reads a secret at all.
func TestNoRevealDoorOpensASecretThatAgentsUse(t *testing.T) {
	sealer := &watchedSealer{}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.SecretStore = auth.NewSecretStore(o.Store, sealer)
	})
	root := h.adminLogin()
	tenant := h.createOrg(root, "doors-co")
	alice := h.mkMember(root, "alice@doors.io", "fixturepass1", auth.RoleAdmin, tenant)
	bob := h.mkMember(root, "bob@doors.io", "fixturepass1", auth.RoleAdmin, tenant)
	f := vaultFixture{h: h, root: root, tenant: tenant, alice: alice, bob: bob, aliceID: h.principalOf(alice).UserID}
	people := map[string]string{"the administrator who entered it": alice, "another administrator": bob, "the superadmin": root}
	for _, token := range people {
		h.elevate(token)
	}

	// The engine writes connection/, git-host/ and provider names itself, so each name is
	// entered through the store, by alice, in both scopes.
	const canary = "agent-secret-fixture-value-0123456789"
	names := []string{
		"env/facturas", "mcp/github", "credential/prod-db", "connection/accounting-db",
		"git-host/github.com", "sessions/provider/" + model.NewID().String(),
	}
	svc := auth.NewSecretStore(h.st, sealer)
	for _, scope := range []model.TenantID{tenant, auth.GlobalSecretScope} {
		for _, name := range names {
			if _, err := svc.Put(context.Background(), h.principalOf(alice), scope, name, canary, ""); err != nil {
				t.Fatalf("enter %s: %v", name, err)
			}
		}
	}

	// The doors are not a list kept by hand: they are every registered route whose handler
	// opens a stored value for a person, read from this package's source. Each is asked in
	// the organization's store and in the deployment's.
	doors := valueDoors(t)
	if !slices.Contains(doors, "POST /v1/console/secrets/reveal") || !slices.Contains(doors, "POST /v1/console/secrets/totp") {
		t.Fatalf("the routes that open a stored value for a person are %v, want the reveal and the authenticator-code routes among them", doors)
	}
	for who, token := range people {
		for _, door := range doors {
			method, path, _ := strings.Cut(door, " ")
			for _, scoped := range []string{path + "?scope=tenant", path} {
				for _, name := range names {
					got := h.do(method, scoped, token, map[string]any{"name": name}, tenantHdr(tenant))
					if got.code != http.StatusForbidden || errCode(got.body) != "forbidden" {
						t.Errorf("%s asks %s %s for %s = %d %s, want 403 forbidden", who, method, scoped, name, got.code, got.raw)
					}
					if strings.Contains(got.raw, canary) {
						t.Errorf("%s: the answer of %s %s for %s carries the value", who, method, scoped, name)
					}
				}
			}
		}
	}
	if n := sealer.opens(); n != 0 {
		t.Errorf("the refused requests opened %d values, want none", n)
	}

	// The same doors do open what people read, so the refusals above are the kind's and not
	// a door that is shut for everything.
	own := f.item(f.aliceID, "bank")
	if got := f.put(alice, own, vaultValue); got.code != http.StatusOK {
		t.Fatalf("alice enters her own vault item = %d %s", got.code, got.raw)
	}
	if got := f.reveal(alice, own); got.code != http.StatusOK || got.body["value"] != vaultValue {
		t.Fatalf("alice reads her own vault item = %d %s", got.code, got.raw)
	}
	if n := sealer.opens(); n != 1 {
		t.Errorf("reading one vault item opened %d values, want 1", n)
	}

	// REST and gRPC: the gRPC API serves no method that reads, lists or writes a secret.
	for service, info := range h.srv.NewGRPCServer().GetServiceInfo() {
		for _, method := range info.Methods {
			name := strings.ToLower(method.Name)
			for _, word := range []string{"secret", "reveal", "vault", "totp"} {
				if strings.Contains(name, word) {
					t.Errorf("gRPC %s/%s names a secret: give it the refusals of the REST doors and add it to this walk", service, method.Name)
				}
			}
		}
	}
}
