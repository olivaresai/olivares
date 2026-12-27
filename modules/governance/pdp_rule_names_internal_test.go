// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	cedar "github.com/cedar-policy/cedar-go"
	cedarast "github.com/cedar-policy/cedar-go/x/exp/ast"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// anasID is a person's user id, as olivares members ls shows it.
const anasID = "01980000-0000-7000-8000-000000000001"

// ruleActions are the actions of the engine in these tests, sorted as auth.PolicyActions is.
var ruleActions = []string{
	"agent:read", "agent:write", "claude.tool.use:read", "claude.tool.use:use", "claude.tool.use:write",
	"codex.tool.use:write", "mcp:tools/call", "opencode.tool.use:use", "run:stop", "sessions:run:read", "sessions:run:write",
}

// luisID is the user id of somebody who left.
const luisID = "01980000-0000-7000-8000-000000000002"

// ruleNames are the names of an organization that looked these up: Luis, and the department and
// the agent group of the wrong slugs, are not there. Everything else is.
var ruleNames = cedarNames{actions: ruleActions, found: map[cedar.EntityUID]bool{
	cedar.NewEntityUID(cedarTypeUser, anasID):           true,
	cedar.NewEntityUID(cedarTypeUser, luisID):           false,
	cedar.NewEntityUID(cedarTypeWorkspace, "payments"):  true,
	cedar.NewEntityUID(cedarTypeWorkspace, "payment"):   false,
	cedar.NewEntityUID(cedarTypeAgentGroup, "bots"):     false,
	cedar.NewEntityUID(cedarTypeAgentGroup, "treasury"): true,
}}

func findings(source, inForce string) []string {
	var out []string
	for _, d := range cedarNameDiagnostics(source, inForce, ruleNames) {
		out = append(out, d.Severity+": "+d.Message)
	}
	return out
}

func TestRulesWrittenWithTheNamesOfARequest(t *testing.T) {
	for _, source := range []string{
		``,
		`// nothing but a comment`,
		`permit (principal is Principal, action, resource is Resource in Workspace::"payments");`,
		`permit (principal == Principal::"a-credential", action, resource == Resource::"a-file");`,
		`permit (principal in User::"` + anasID + `", action == Action::"sessions:run:write", resource);`,
		`forbid (principal in Group::"g", action == Action::"run:stop", resource in AgentGroup::"treasury");`,
		`forbid (principal, action in [Action::"mcp:tools/call", Action::"agent:write"], resource) unless { principal in Role::"admin" };`,
		`permit (principal, action, resource) when { principal in [User::"` + anasID + `", Group::"g"] };`,
		`permit (principal, action, resource) when { action == Action::"agent:read" && !(principal in Role::"viewer") };`,
		`permit (principal, action, resource) when { context.permission == "agent:read" || context.permission like "sessions:*" };`,
		`permit (principal, action, resource) when { principal.aal >= 3 && context.time < 1798761600 && 2 < context.aal };`,
		`permit (principal, action, resource) when { ["user", "token"].contains(principal.kind) && context.tenant == "acme" };`,
		`permit (principal, action, resource) when { if principal.is_delegated then principal.act_as == "x" else principal.organization_owner };`,
		`permit (principal, action, resource) when { resource.tool like "mcp__*" && resource.kind != "shell" };`,
		`forbid (principal, action == Action::"claude.tool.use:use", resource) when { ["Bash", "WebFetch"].contains(resource.tool) || resource.mode == "bypassPermissions" };`,
		`forbid (principal, action == Action::"opencode.tool.use:use", resource) when { resource.command_line like "*rm -rf*" };`,
		`forbid (principal, action, resource) when { resource has tool && resource.tool == "Bash" };`,
		`forbid (principal, action, resource) when { resource has tool } unless { resource.tool == "Read" };`,
		`forbid (principal, action, resource) when { !(resource has network) || resource.network == "true" };`,
		`forbid (principal, action, resource) when { resource.kind == "session.launch" && resource.network == "true" };`,
		`forbid (principal, action, resource) when { action == Action::"claude.tool.use:use" } when { resource.tool == "Bash" };`,
	} {
		if got := findings(source, ""); len(got) > 0 {
			t.Errorf("%s\n\tgot %q, want nothing", source, got)
		}
	}
}

// A rule written with a name no request carries is refused, naming the word and what to write.
func TestRulesWrittenWithANameNoRequestCarries(t *testing.T) {
	const (
		theTypes = `; who asks is a Principal, in a User, Role or Group, what they ask is an Action, ` +
			`and what it is about is a Resource, in a Workspace or AgentGroup, whose kind is resource.kind`
		anAction   = `; an action is a permission, such as "sessions:run:write", or what a tool does, such as "claude.tool.use:write"`
		contextHas = `; the context has permission, principal_kind, tenant, aal and time`
		refusesAll = `, and a forbid refuses every request on which it reads a field that is not there`
		compare    = `; write a whole comparison, as in resource.tool == "Bash"`
		anOrder    = `; only aal and time, which counts seconds, have an order`
		several    = `; one of several values is ["Bash", "Edit"].contains(resource.tool)`
	)
	when := func(effect, condition string) string {
		return effect + ` (principal, action, resource) when { ` + condition + ` };`
	}
	for _, c := range []struct{ source, want string }{
		// Who.
		{`permit (principal == User::"` + anasID + `", action, resource);`,
			`principal == User::"` + anasID + `" matches no request; write principal in User::"` + anasID + `"`},
		{when("permit", `principal == Group::"g"`), `principal == Group::"g" matches no request; write principal in Group::"g"`},
		{when("permit", `Role::"admin" == principal`), `principal == Role::"admin" matches no request; write principal in Role::"admin"`},
		{when("forbid", `principal != Role::"admin"`), `principal != Role::"admin" holds for every request; write !(principal in Role::"admin")`},
		{when("permit", `principal == "ana"`), `principal is an entity, not "ana"; write principal in User::"<id>"`},
		{`permit (principal is User, action, resource);`,
			`principal is User matches no request, because every principal is a Principal; write principal in User::"<id>"`},
		{`permit (principal in Role::"superadmin", action, resource);`,
			`no role is named "superadmin"; a rule can name viewer, member, editor, admin and owner`},
		{`permit (principal in User::"ana@acme.example", action, resource);`,
			`User::"ana@acme.example" is nobody, because a rule names a person by their user id; olivares members ls shows it`},
		// What it is about.
		{`permit (principal, action, resource in Group::"g");`, `resource in Group::"g" matches no request; write principal in Group::"g"`},
		{`permit (principal, action, resource is Session);`, `no type is named Session` + theTypes},
		{`permit (principal in Agent::"a", action, resource);`, `no type is named Agent` + theTypes},
		{`permit (principal in Groups::"g", action, resource);`, `no type is named Groups; write Group`},
		{`permit (principal in Acme::Role::"admin", action, resource);`, `no type is named Acme::Role; write Role`},
		// What they ask.
		{`forbid (principal, action == Action::"sessions:run:wriet", resource);`, `no action is named "sessions:run:wriet"; did you mean "sessions:run:write"?`}, //nolint:misspell // the typo under test
		{`forbid (principal, action in [Action::"sessions:run", Action::"run:stop"], resource);`,
			`no action is named "sessions:run"; name each one: "sessions:run:read" and "sessions:run:write"`},
		{`forbid (principal, action == Action::"Bash", resource);`, `no action is named "Bash"` + anAction},
		{when("permit", `context.permission == "deploy"`), `no action is named "deploy"` + anAction},
		{when("permit", `action.name == "deploy"`), `an action has no field "name"; write action == Action::"<name>"`},
		// The fields.
		{when("forbid", `context.target_host like "*.sap-prod.*"`), `no request carries context.target_host` + refusesAll + contextHas},
		{when("permit", `context.target_host like "*.sap-prod.*"`), `no request carries context.target_host` + contextHas},
		{when("forbid", `context has target_host`), `no request carries context.target_host` + contextHas},
		{when("forbid", `context.tool == "Bash"`), `no request carries context.tool` + refusesAll + `; write resource.tool`},
		{when("permit", `resource.netwrk == "true"`), `no request carries resource.netwrk; did you mean resource.network?`},
		{when("permit", `principal.role == "admin"`), `no request carries principal.role; the principal has kind, aal, is_delegated, organization_owner and act_as, ` +
			`and its person, role and groups are principal in User::"<id>", Role::"<role>" and Group::"<name>"`},
		{when("permit", `resource.owner == "ana"`), `no request carries resource.owner; the resource has kind, agent, model, resource_kind, network, tool, ` +
			`mode, engine, event, permission_mode, method, command_line, file_paths, folder_path, session_ref and run_ref, ` +
			`its id is resource == Resource::"<id>", and its department resource in Workspace::"<slug>"`},
		{when("permit", `principal.aal.level == 3`), `principal.aal is a number and has no field "level"`},
		{when("permit", `resource.hasTag("pci")`), `no request carries tags; read a field, such as resource.kind`},
		// Their values.
		{when("permit", `resource.network == true`), `resource.network is "true" or "false", not true`},
		{when("permit", `principal.kind == "agent"`), `principal.kind is "user" or "token", not "agent"`},
		{when("permit", `context.aal == "3"`), `context.aal is a number, not "3"`},
		{when("permit", `resource.kind >= 2`), `resource.kind is text in quotes, not a number` + anOrder},
		{when("permit", `context.time < datetime("2027-01-01")`), `datetime(…) is a value of type datetime, not a number` + anOrder},
		{when("permit", `context.aal like "3*"`), `context.aal is a number, not text in quotes; compare it with ==`},
		{when("permit", `resource.tool in ["Bash", "Edit"]`), `resource.tool is text in quotes, not an entity` + several},
		{when("permit", `resource.tool.contains("Bash")`), `resource.tool is text in quotes, not a set` + several + ` and a part of one is resource.tool like "*Bash*"`},
		{when("permit", `resource.tool.isEmpty()`), `resource.tool is text in quotes, not a set; an empty value is resource.tool == ""`},
		{when("permit", `resource.tool == "Bash" || "Edit"`), `"Edit" is text in quotes, not true or false` + compare},
		{when("permit", `!resource.network`), `resource.network is text in quotes, not true or false` + compare},
		{when("permit", `resource.tool`), `resource.tool is text in quotes, not true or false` + compare},
	} {
		if got := findings(c.source, ""); !slices.Equal(got, []string{"error: " + c.want}) {
			t.Errorf("%s\n\tgot  %q\n\twant %q", c.source, got, c.want)
		}
		// In force already, the rule is only warned about: its administrator came to change another.
		if got := findings(c.source+` forbid (principal in Role::"viewer", action, resource);`, c.source); !slices.Equal(got, []string{"warning: " + c.want}) {
			t.Errorf("already in force: %s\n\tgot  %q\n\twant %q", c.source, got, c.want)
		}
	}
}

// A field only some requests carry is read on all a forbid reaches, and it refuses the others.
func TestForbidsThatReadAFieldOnlySomeRequestsCarry(t *testing.T) {
	const orATool = `, or name the use of a tool, such as action == Action::"claude.tool.use:use"`
	for _, c := range []struct{ source, field, or string }{
		{`forbid (principal, action, resource) when { resource.tool == "Bash" };`, "resource.tool", orATool},
		{`forbid (principal, action == Action::"agent:write", resource) unless { resource.tool == "Read" };`, "resource.tool", ""},
		{`forbid (principal, action, resource) when { principal in Group::"g" && resource.network == "true" };`, "resource.network", ""},
		{`forbid (principal, action, resource) when { principal.aal < 3 } when { resource.tool == "Bash" };`, "resource.tool", orATool},
		{`forbid (principal, action, resource) when { principal.act_as == "x" };`, "principal.act_as", ""},
		// Claude Code's hook does not send the command line, so this rule refuses every tool.
		{`forbid (principal, action == Action::"claude.tool.use:use", resource) when { resource.command_line like "*rm -rf*" };`, "resource.command_line", ""},
		{`forbid (principal, action in [Action::"claude.tool.use:write", Action::"agent:write"], resource) when { resource.mode == "plan" };`, "resource.mode", ""},
	} {
		owner, name, _ := strings.Cut(c.field, ".")
		want := fmt.Sprintf("warning: only some requests carry %s, and this forbid refuses the others it reaches; ask for it first with %s has %s && …%s",
			c.field, owner, name, c.or)
		if got := findings(c.source, ""); !slices.Equal(got, []string{want}) {
			t.Errorf("%s\n\tgot  %q\n\twant %q", c.source, got, want)
		}
	}
}

// A field that is empty on every request compiles, and a rule that asks for a value there never
// finds it.
func TestRulesThatReadAFieldNoRequestFillsIn(t *testing.T) {
	for _, c := range []struct{ source, field string }{
		{`forbid (principal, action, resource) when { resource.sensitivity == "secret" };`, "resource.sensitivity"},
		{`forbid (principal, action, resource) when { ["secret", "restricted"].contains(context.sensitivity) };`, "context.sensitivity"},
		{`permit (principal, action, resource) unless { resource.sensitivity like "sec*" || resource.sensitivity == "x" };`, "resource.sensitivity"},
	} {
		want := []string{"warning: " + c.field + " is empty on every request, so it tells none apart; name the action, the resource or its kind"}
		if got := findings(c.source, ""); !slices.Equal(got, want) {
			t.Errorf("%s\n\tgot  %q\n\twant %q", c.source, got, want)
		}
	}
}

// A permit with nothing to limit it grants everything to everyone, which few mean to publish.
func TestAPermitWithNothingToLimitIt(t *testing.T) {
	const open = `permit (principal, action, resource);`
	want := []string{"warning: this permit gives everyone every permission in the organization, whatever their role; a forbid needs no permit beside it"}
	for _, inForce := range []string{"", open} {
		if got := findings(open, inForce); !slices.Equal(got, want) {
			t.Errorf("with %q in force: got %q, want %q", inForce, got, want)
		}
	}
	for _, limited := range []string{
		`permit (principal in Role::"admin", action, resource);`,
		`permit (principal, action == Action::"agent:read", resource);`,
		`permit (principal, action, resource in Workspace::"payments");`,
		`permit (principal, action, resource) when { principal.aal >= 3 };`,
		`forbid (principal, action, resource);`,
	} {
		if got := findings(limited, ""); len(got) > 0 {
			t.Errorf("%s\n\tgot %q, want nothing", limited, got)
		}
	}
}

// A policy may be written before the department or the agent group it is about, and outlive a
// person it names, so one that is not there is warned about, once for each rule that names it.
func TestRulesAboutWhoOrWhatIsNotThere(t *testing.T) {
	const (
		workspace  = `warning: no workspace has the slug "payment", so nothing is in it until one does; olivares workspaces ls shows them`
		agentGroup = `warning: no agent group has the slug "bots", so nothing is in it until one does`
		person     = `warning: no active member of the organization has the user id ` + luisID + `, so this names nobody; olivares members ls shows them`
	)
	for _, c := range []struct {
		source string
		want   []string
	}{
		{`forbid (principal, action == Action::"agent:read", resource in Workspace::"payment");`, []string{workspace}},
		{`permit (principal, action, resource is Resource in AgentGroup::"bots");`, []string{agentGroup}},
		{`permit (principal, action, resource) when { resource in [Workspace::"payments", Workspace::"payment", AgentGroup::"bots"] };`, []string{workspace, agentGroup}},
		{`permit (principal, action, resource in Workspace::"payment") unless { resource in Workspace::"payment" };`, []string{workspace}},
		{`permit (principal is Principal, action, resource in Workspace::"payment"); permit (principal, action, resource in Workspace::"payment");`, []string{workspace, workspace}},
		{`forbid (principal in User::"` + luisID + `", action, resource);`, []string{person}},
	} {
		if got := findings(c.source, ""); !slices.Equal(got, c.want) {
			t.Errorf("%s\n\tgot  %q\n\twant %q", c.source, got, c.want)
		}
	}
}

// The use of a tool and the start of a session say nothing of what they are in, so a forbid that
// asks for it refuses them all, and not only what it names.
func TestForbidsThatAskForAPlaceWhereNoneIsKnown(t *testing.T) {
	const both, tools, starts = "use of a tool and every start of a session", "use of a tool", "start of a session"
	for _, c := range []struct{ source, every string }{
		{`forbid (principal, action == Action::"claude.tool.use:use", resource) when { resource in [Resource::"terraform", Resource::"kubectl"] };`, tools},
		{`forbid (principal, action == Action::"claude.tool.use:use", resource) when { resource has tool && (resource.tool like "mcp__gis__*" || resource in Resource::"arcgis/publish") };`, tools},
		{`forbid (principal in Group::"contractors", action, resource in Workspace::"payments");`, both},
		{`forbid (principal, action, resource) when { principal in Group::"contractors" && resource in Workspace::"payments" };`, both},
		{`forbid (principal, action == Action::"sessions:run:write", resource is Resource in AgentGroup::"treasury") unless { principal in Role::"admin" };`, starts},
		{`forbid (principal in Role::"viewer", action, resource) unless { resource in Workspace::"payments" };`, both},
		// The same questions where they have an answer.
		{`forbid (principal, action == Action::"claude.tool.use:use", resource) when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };`, ""},
		{`forbid (principal, action == Action::"claude.tool.use:use", resource) unless { resource in [Resource::"ls", Resource::"cat"] };`, ""},
		{`forbid (principal, action == Action::"claude.tool.use:use", resource == Resource::"terraform");`, ""},
		{`forbid (principal in Group::"contractors", action in [Action::"agent:read", Action::"agent:write"], resource in Workspace::"payments");`, ""},
		{`forbid (principal in Group::"contractors", action, resource in Workspace::"payments") when { context.permission == "agent:read" };`, ""},
		{`forbid (principal in Group::"contractors", action, resource);`, ""},
		{`permit (principal in Group::"finance", action, resource in Workspace::"payments");`, ""},
	} {
		var want []string
		if c.every != "" {
			want = []string{"warning: this forbid refuses every " + c.every + ` it reaches, because what the resource is in is not known there; ` +
				`name a tool as in [Resource::"<id>"].contains(resource), or name the actions the rule is about`}
		}
		if got := findings(c.source, ""); !slices.Equal(got, want) {
			t.Errorf("%s\n\tgot  %q\n\twant %q", c.source, got, want)
		}
	}
}

// Only the rule itself excuses it: written again it is the same rule, changed it is a new one.
func TestARuleInForceIsKeptAsItIs(t *testing.T) {
	const stored = "forbid (principal, action, resource)\nwhen { context.target_host == \"erp\" };"
	const again = "// The ERP.\nforbid(principal,action,resource) when{context.target_host==\"erp\"};\n\n"
	if got := cedarNameDiagnostics(again+strings.Replace(stored, "erp", "crm", 1), stored, ruleNames); len(got) != 2 ||
		got[0].Severity != "warning" || got[0].Line != 2 || got[1].Severity != "error" || got[1].Line != 4 {
		t.Errorf("got %+v, want a warning on line 2 and an error on line 4", got)
	}
}

// A publish replaces the policy in force, so a good one never depends on reading that one.
func TestAGoodRuleIsCheckedWithoutThePolicyInForce(t *testing.T) {
	got, err := checkCedarNames(t.Context(), api.ModuleContext{}, nil, newCedarNames(), `forbid (principal in Role::"viewer", action, resource);`)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v; want nothing to say", got, err)
	}
}

// The table of fields is what a request carries: a name it lacks would have a good rule refused.
func TestTheFieldsOfARuleAreThoseOfARequest(t *testing.T) {
	const tenant = model.TenantID("acme")
	extra := map[string]string{}
	for _, name := range resourceFieldsOfTheTree(t) {
		extra[name] = ""
	}
	if _, ok := extra["tool"]; !ok {
		t.Fatalf("found %v: the search for what callers add to a resource finds nothing", slices.Sorted(maps.Keys(extra)))
	}
	req := auth.Request{
		Principal: auth.ScopedPrincipal(model.NewID(), "Ana", tenant, auth.RoleOwner).WithActAs(model.NewID()),
		Tenant:    tenant, Resource: auth.ResourceAttrs{Extra: extra},
	}
	em := cedar.EntityMap{}
	for owner, record := range map[string]cedar.Record{
		cedarVariablePrincipal: em[buildPrincipalEntity(req, em)].Attributes,
		cedarVariableResource:  cedar.NewRecord(baseResourceAttrs(req)),
		cedarVariableContext:   scopedContext(req, time.Now()),
	} {
		known := map[string]string{}
		for _, field := range cedarFields[owner] {
			known[field.name] = field.holds
		}
		for name, value := range record.All() {
			if _, holds := cedarHolds(cedarast.NodeValue{Value: value}); known[string(name)] != holds {
				t.Errorf("a request carries %s.%s, which is %s; the table says %q", owner, name, holds, known[string(name)])
			}
		}
	}
}

// resourceFieldsOfTheTree are the names every caller gives a resource beyond its kind and
// sensitivity: what the source writes as Extra, and what the scope tree adds (readScope).
func resourceFieldsOfTheTree(t *testing.T) []string {
	t.Helper()
	var names []string
	add := func(node ast.Expr) {
		if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			name, _ := strconv.Unquote(literal.Value)
			names = append(names, name)
		}
	}
	isExtra := func(node ast.Expr) bool {
		switch e := node.(type) {
		case *ast.Ident:
			return e.Name == "extra" || e.Name == "Extra"
		case *ast.SelectorExpr:
			return e.Sel.Name == "Extra"
		}
		return false
	}
	keys := func(node ast.Expr) {
		if literal, ok := node.(*ast.CompositeLit); ok {
			for _, element := range literal.Elts {
				if pair, ok := element.(*ast.KeyValueExpr); ok {
					add(pair.Key)
				}
			}
		}
	}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "core", "modules", "enterprise"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return err
			}
			source, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(source, []byte("ResourceAttrs")) {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				switch e := node.(type) {
				case *ast.KeyValueExpr:
					if isExtra(e.Key) {
						keys(e.Value)
					}
				case *ast.AssignStmt:
					for i, left := range e.Lhs {
						if index, ok := left.(*ast.IndexExpr); ok && isExtra(index.X) {
							add(index.Index)
						} else if isExtra(left) && len(e.Rhs) == len(e.Lhs) {
							keys(e.Rhs[i])
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return names
}
