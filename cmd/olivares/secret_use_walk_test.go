// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One list includes explicit non-secret exclusions. Do not exempt a receiver by
// its variable name: a new call must be reviewed even if it reuses that name.
// The sessions module opens a stored value through its vault port (ProviderVault.Open),
// whose implementation reads the use from the context: each such call is listed too, and
// one for a person or a session must pass auth.WithSecretUse.
var secretUseRoutes = map[string]struct {
	kind, reason string
	calls        int
}{
	"cmd/olivares/cmd_tracing.go:doctorTracingOverridesCheck":                   {"other", "Not a stored-secret opening: _, overrides := obstrace.DefaultSettings().Resolve(version)", 1},
	"cmd/olivares/connectionsecrets.go:connectionSecretReader":                  {"connection", "", 1},
	"cmd/olivares/deployexec_state.go:credentialSource":                         {"engine", "Deployment or scheduled backup runs without a person or session.", 1},
	"cmd/olivares/server_acme.go:readProviderFields":                            {"engine", "The server's own ACME certificate is obtained and renewed without a person or session.", 1},
	"cmd/olivares/dsnref.go:resolveDSNRef":                                      {"other", "Not a stored-secret opening: b, err := secret.FileHandler{}.Resolve(ctx, ref.Locator)", 2},
	"cmd/olivares/gitpublishcustody.go:MintSessionGitRead":                      {"other", "Not a stored-secret opening: RepoURL: repoURL, Token: tok.Value().Reveal(), ExpiresAt: tok.ExpiresAt,", 1},
	"cmd/olivares/gitpublishcustody.go:OpenHost":                                {"publish", "", 1},
	"cmd/olivares/internal/githostdiff/githostdiff.go:open":                     {"other", "Not a stored-secret opening: cfg, err := r.resolver.Resolve(ctx, conn.Descriptor(), sdk.Config{Settings: entry.Config})", 1},
	"cmd/olivares/internal/toolinstall/engine.go:Install":                       {"other", "Not a stored-secret opening: plan, material, err := p.Resolve(ctx, req)", 1},
	"cmd/olivares/internal/toolinstall/engine.go:Plan":                          {"other", "Not a stored-secret opening: plan, _, err := p.Resolve(ctx, req)", 1},
	"cmd/olivares/mcpmanagement.go:Credential":                                  {"mcp", "", 1},
	"cmd/olivares/mcpmanagement.go:newManagedMCPClient":                         {"other", "Not a stored-secret opening: ips, err := egress.Resolve(ctx, egress.NetResolver{}, destination)", 1},
	"cmd/olivares/mcpmanagement_local.go:localEnvironment":                      {"mcp", "", 1},
	"cmd/olivares/modelsguardedtext.go:resolveCredential":                       {"other", "Not a stored-secret opening: resolved, err := x.secrets.Resolve(ctx, sdk.Descriptor{", 1},
	"cmd/olivares/notifydestinations.go:checkPublicAddress":                     {"other", "Not a stored-secret opening: ips, err := egress.Resolve(ctx, egress.NetResolver{}, dest)", 1},
	"cmd/olivares/providerwire.go:Open":                                         {"session", "", 1},
	"cmd/olivares/providerwire.go:RefuseUse":                                    {"refusal", "", 1},
	"cmd/olivares/secretwire.go:Resolve":                                        {"connector", "", 1},
	"cmd/olivares/secretwire.go:resolveConfig":                                  {"other", "Not a stored-secret opening: return r.Resolve(ctx, desc, cfg)", 1},
	"cmd/olivares/sessionmcp_schedules.go:callScheduleTool":                     {"other", "Not a stored-secret opening: if _, scope, rerr := resolver.Resolve(r.Context(), bearer); rerr == nil {", 1},
	"cmd/olivares/tracing_settings.go:SaveTracingSettings":                      {"other", "Not a stored-secret opening: cfg, _ := choice.Resolve(s.version)", 1},
	"cmd/olivares/tracing_settings.go:applyStored":                              {"other", "Not a stored-secret opening: cfg, _ := doc.Tracing.Resolve(s.version)", 1},
	"cmd/olivares/tracing_settings.go:status":                                   {"other", "Not a stored-secret opening: _, overrides := choice.Resolve(s.version)", 1},
	"cmd/olivares/workspaceknowledge.go:Open":                                   {"connector", "", 1},
	"cmd/olivares/workspaceknowledge.go:personCredential":                       {"person", "", 1},
	"core/api/dr_protection.go:replicateScheduledBackup":                        {"engine", "Deployment or scheduled backup runs without a person or session.", 1},
	"core/api/handlers_federation.go:federation":                                {"other", "Not a stored-secret opening: fed, err := s.fedSvc.Resolve(r.Context(), tenant)", 1},
	"core/api/handlers_secrets.go:handleRevealSecret":                           {"person", "", 1},
	"core/api/handlers_secrets.go:handleVaultTOTP":                              {"person", "", 1},
	"core/api/log_redact.go:scrubLogValue":                                      {"other", "Not a stored-secret opening: v = v.Resolve() // a LogValuer decides what it wants logged; ask it first.", 1},
	"core/internal/store/dialect/dialect.go:NewForAppRoleWithPoolMode":          {"other", "Not a stored-secret opening: poolMode.Resolve() normalizes the PostgreSQL pool mode enum", 1},
	"core/internal/store/sqlstore/guardeventfence.go:runGuardEventFenceCheck":   {"other", "Not a stored-secret opening: resolved := policy.Resolve()", 1},
	"core/secret/resolver.go:resolveRef":                                        {"other", "Not a stored-secret opening: val, err := h.Resolve(ctx, ref.Locator)", 1},
	"core/store/config.go:Valid":                                                {"other", "Not a stored-secret opening: if p.Resolve() == known {", 1},
	"core/store/pg_pool_mode.go:IsTransaction":                                  {"other", "Not a stored-secret opening: return m.Resolve() == PGPoolModeTransaction", 1},
	"core/store/pg_pool_mode.go:Valid":                                          {"other", "Not a stored-secret opening: resolved := m.Resolve()", 1},
	"core/webpush/webpush.go:Send":                                              {"other", "Not a stored-secret opening: ips, err := egress.Resolve(ctx, s.resolver, dest)", 1},
	"modules/compliance/oscalprofile.go:handleRegisterOSCALProfile":             {"other", "Not a stored-secret opening: resolved, err := m.profileResolver.Resolve(r.Context(), ProfileInput{Document: doc, Framework: fwHint}, frameworkCatalogAdapter{})", 1},
	"modules/eventing/egresspolicy.go:decide":                                   {"other", "Not a stored-secret opening: ips, rerr := egress.Resolve(ctx, d.resolver, dest)", 1},
	"modules/knowledge/memory.go:memoryReadGrants":                              {"other", "Not a stored-secret opening: grants, err := m.guard.Resolve(ctx, mc.Tenant, mc.Principal, agentRef, \"\")", 1},
	"modules/knowledge/query.go:Query":                                          {"other", "Not a stored-secret opening: grants, gerr := m.guard.Resolve(ctx, mc.Tenant, mc.Principal, agentRef, kbName)", 1},
	"modules/knowledge/query.go:discoverGate":                                   {"other", "Not a stored-secret opening: grants, err := m.guard.Resolve(ctx, mc.Tenant, mc.Principal, agentRef, kbName)", 1},
	"modules/models/modelaccessgate.go:modelAccessContext":                      {"other", "Not a stored-secret opening: actor, err := m.actorScope.Resolve(ctx, tenant, principal, sessionRef)", 1},
	"modules/sessions/hookpep/claudehookpep.go:Decide":                          {"other", "Not a stored-secret opening: if _, _, err := credentials.Resolve(ctx, bearer); err != nil {", 2},
	"modules/sessions/hookpep/claudehooksecrets.go:exactHookMask":               {"other", "Not a stored-secret opening: _, current, err := credentials.Resolve(proof.retentionContext(ctx), proof.bearer)", 1},
	"modules/sessions/hookpep/claudehooksecrets.go:withHookProof":               {"other", "Not a stored-secret opening: p, scope, err = credentials.Resolve(r.Context(), bearer)", 1},
	"modules/sessions/provider_record.go:probeProviderRecordWithReach":          {"engine", "A provider key: the engine's own use, without a person or session.", 1},
	"modules/sessions/provider_service.go:OpenProviderKey":                      {"person", "", 1},
	"modules/sessions/run_git.go:resolve":                                       {"other", "LocalRepository.Resolve selects or writes a conflict blob and updates the local index and worktree through offline Git.", 1},
	"modules/sessions/runtime_provider_auth.go:mintFromProviderRecordWithReach": {"engine", "A provider key: the engine's own use, without a person or session.", 1},
	"modules/sessions/runtime_repository.go:repositoryPeer":                     {"other", "Not a stored-secret opening: ips, err := egress.Resolve(lookup, repositoryResolver, egress.Destination{Host: host, IP: ip})", 1},
	"modules/sessions/session_secret_door.go:openGrantedSecret":                 {"session", "", 1},
	"modules/sessions/session_secret_door.go:use":                               {"session", "", 1},
	"modules/sessions/session_secret_values.go:refuseSecretEnv":                 {"refusal", "", 1},
	"modules/sessions/session_secret_values.go:resolveSecretEnv":                {"session", "", 1},
	"modules/sessions/tool_files_left.go:reopenAttached":                        {"session", "", 1},
	"modules/sessions/workspace_remote.go:OpenFolderRemoteCredential":           {"publish", "", 1},
	"modules/skills/git.go:client":                                              {"other", "Not a stored-secret opening: ips, err := egress.Resolve(call, g.Resolver, dest)", 1},
}

func TestEveryRouteThatUsesASecretWritesAnEntry(t *testing.T) {
	root := filepath.Clean("../..")
	seen := map[string]int{}
	for _, area := range []string{"cmd", "core", "modules"} {
		err := filepath.WalkDir(filepath.Join(root, area), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, e := filepath.Rel(root, path)
			if e != nil {
				return e
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel == "core/auth" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, e := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if e != nil {
				return e
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					method := sel.Sel.Name
					if method == "Open" && !isProviderVault(sel.X) {
						return true
					}
					if method != "Resolve" && method != "ResolveFor" && method != "ResolveACMEDNSCredential" && method != "Reveal" && method != "VaultTOTP" && method != "UseOwnVaultItem" && method != "RefuseUse" && method != "Open" {
						return true
					}
					key := rel + ":" + fn.Name.Name
					row, ok := secretUseRoutes[key]
					if !ok {
						t.Errorf("unlisted secret-use candidate %s (%s)", key, method)
						return true
					}
					seen[key]++
					if row.kind == "other" {
						if row.reason == "" {
							t.Errorf("%s needs a non-secret exclusion reason", key)
						}
						return true
					}
					if method == "Resolve" && (row.kind != "engine" || row.reason == "") {
						t.Errorf("%s still calls plain Resolve for kind %s; pass its use context to ResolveFor", key, row.kind)
					}
					if method == "Open" {
						if row.kind == "engine" && row.reason == "" {
							t.Errorf("%s opens a vault value as the engine's own use; say why it has no person or session", key)
						}
						if row.kind != "engine" && (len(call.Args) == 0 || !isWithSecretUse(call.Args[0])) {
							t.Errorf("%s opens a vault value for kind %s without auth.WithSecretUse in its context", key, row.kind)
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The Community export withholds the files placed above Community (ci/edition-paths.tsv, which it also withholds),
	// deployexec_state.go among them (deploy is Business): a row whose file this exported tree does not carry has no
	// call to count. Every development and licensed tree carries the manifest and counts every row.
	exported := exportedTree()
	for key := range secretUseRoutes {
		if file, _, _ := strings.Cut(key, ":"); exported && seen[key] == 0 {
			if _, err := os.Stat(filepath.Join(root, file)); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		if seen[key] != secretUseRoutes[key].calls {
			t.Errorf("route %s has %d calls, list covers %d; review every added or removed call", key, seen[key], secretUseRoutes[key].calls)
		}
	}
}

// isProviderVault reports whether x is the sessions module's vault port, the field
// ProviderVault, whose Open opens a stored value and reads the use from its context.
func isProviderVault(x ast.Expr) bool {
	s, ok := x.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "ProviderVault"
}

// isWithSecretUse reports whether e is a call of auth.WithSecretUse.
func isWithSecretUse(e ast.Expr) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	s, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := s.X.(*ast.Ident)
	return ok && pkg.Name == "auth" && s.Sel.Name == "WithSecretUse"
}
