// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	cedar "github.com/cedar-policy/cedar-go"
	cedarast "github.com/cedar-policy/cedar-go/x/exp/ast"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// This file checks the names a Cedar rule is written with against the ones a request of this
// engine carries, because Cedar compiles any name. A rule that asks for a type, an action or a
// value no request has applies to nothing. A forbid that reads a field that is not there, or
// uses one as what it is not, is worse: the engine takes a restriction it cannot evaluate to
// hold (hasErroredForbid), so the rule refuses every request it reaches, the owner's included.

// cedarSide is one of the three things a rule is about: the type a request has there, the
// types that one can be in, and how a rule asks for it.
type cedarSide struct {
	name, own string
	above     []string
	form      string
}

var cedarSides = []cedarSide{
	{cedarVariablePrincipal, cedarTypePrincipal, []string{cedarTypeUser, cedarTypeRole, cedarTypeGroup}, `principal in User::"<id>"`},
	{cedarVariableAction, cedarTypeAction, nil, `action == Action::"<name>"`},
	{cedarVariableResource, cedarTypeResource, []string{cedarTypeWorkspace, cedarTypeAgentGroup}, `resource == Resource::"<id>"`},
}

const (
	cedarVariableAction  = "action"
	cedarVariableContext = "context"
)

// What a field or a value holds, as a message says it.
const (
	cedarText    = "text in quotes"
	cedarNumber  = "a number"
	cedarBoolean = "true or false"
	cedarEntity  = "an entity"
	cedarSet     = "a set"
)

// cedarField is one field of a request. optional marks one that only some requests carry, empty
// one that says nothing on any of them, and values is the closed set of a field that has one.
type cedarField struct {
	name, holds     string
	optional, empty bool
	values          []string
}

var principalKinds = []string{string(auth.KindUser), string(auth.KindToken)}

// cedarFields are the fields a rule can read, by the variable it reads them from. They are what
// buildPrincipalEntity, scopedContext, baseResourceAttrs and readScope write, and what a caller
// adds as auth.ResourceAttrs.Extra.
var cedarFields = map[string][]cedarField{
	cedarVariablePrincipal: {
		{name: "kind", holds: cedarText, values: principalKinds},
		{name: "aal", holds: cedarNumber},
		{name: "is_delegated", holds: cedarBoolean},
		{name: "organization_owner", holds: cedarBoolean},
		{name: "act_as", holds: cedarText, optional: true},
	},
	cedarVariableResource: {
		{name: "kind", holds: cedarText},
		// The label a stored resource has. Nothing in Olivares AI gives one yet.
		{name: "sensitivity", holds: cedarText, empty: true},
		// A session, and a node of the resource tree.
		{name: "agent", holds: cedarText, optional: true},
		{name: "model", holds: cedarText, optional: true},
		{name: "resource_kind", holds: cedarText, optional: true},
		// The launch of a session: whether it may reach the network.
		{name: "network", holds: cedarText, optional: true, values: []string{"true", "false"}},
		// What a session's tool does (toolUseFields).
		{name: "tool", holds: cedarText, optional: true},
		{name: "mode", holds: cedarText, optional: true},
		{name: "engine", holds: cedarText, optional: true},
		{name: "event", holds: cedarText, optional: true},
		{name: "permission_mode", holds: cedarText, optional: true},
		{name: "method", holds: cedarText, optional: true},
		{name: "command_line", holds: cedarText, optional: true},
		{name: "file_paths", holds: cedarText, optional: true},
		{name: "folder_path", holds: cedarText, optional: true},
		{name: "session_ref", holds: cedarText, optional: true},
		{name: "run_ref", holds: cedarText, optional: true},
	},
	cedarVariableContext: {
		{name: "permission", holds: cedarText},
		{name: "principal_kind", holds: cedarText, values: principalKinds},
		{name: "sensitivity", holds: cedarText, empty: true},
		{name: "tenant", holds: cedarText},
		{name: "aal", holds: cedarNumber},
		{name: "time", holds: cedarNumber},
	},
}

// toolUseFields are the optional fields every use of a tool carries, by the tool's driver: the
// ones its hook sends and, where the driver also asks for approval, its approval sends too.
// The driver that is not here has approvals only (approvalFields).
var toolUseFields = map[string][]string{
	"claude": {"tool", "mode"},
	"codex":  {"tool", "mode", "engine"},
	"grok":   {"tool", "engine"},
}

var approvalFields = []string{
	"tool", "mode", "engine", "method", "command_line", "file_paths", "folder_path", "session_ref", "run_ref",
}

// cedarNames are what a rule can name beyond its types and fields: the actions of the engine,
// sorted, and which of the people, workspaces and agent groups a policy names are there. One
// that was not looked up counts as there.
type cedarNames struct {
	actions []string
	found   map[cedar.EntityUID]bool
}

func newCedarNames() cedarNames {
	return cedarNames{actions: auth.PolicyActions(), found: map[cedar.EntityUID]bool{}}
}

func (n cedarNames) has(entity cedar.EntityUID) bool {
	found, looked := n.found[entity]
	return found || !looked
}

// findPlaces looks up the workspaces and agent groups source names in the organization sc reads.
func (n cedarNames) findPlaces(ctx context.Context, sc store.Scope, source string) error {
	for _, entity := range cedarEntities(cedarRules(source)...) {
		var found bool
		var err error
		switch string(entity.Type) {
		case cedarTypeWorkspace:
			_, found, err = findWorkspaceBySlug(ctx, sc, string(entity.ID))
		case cedarTypeAgentGroup:
			_, found, err = findAgentGroupBySlug(ctx, sc, string(entity.ID))
		default:
			continue
		}
		if err != nil {
			return err
		}
		n.found[entity] = found
	}
	return nil
}

// findPeople looks up the people source names, for a caller who may ask about people
// (mayNamePolicyTestPeople). It reads the accounts, so it runs outside any transaction.
func (m *Module) findPeople(ctx context.Context, mc api.ModuleContext, names cedarNames, source string) error {
	people := slices.DeleteFunc(cedarEntities(cedarRules(source)...), func(entity cedar.EntityUID) bool {
		return string(entity.Type) != cedarTypeUser
	})
	if len(people) == 0 || m.approvalAuthenticator == nil || !mayNamePolicyTestPeople(ctx, mc) {
		return nil
	}
	for _, entity := range people {
		person, found, err := m.approvalAuthenticator.PrincipalForUser(ctx, string(entity.ID), auth.AAL1)
		if err != nil {
			return err
		}
		names.found[entity] = found && person.IsMember(mc.Tenant)
	}
	return nil
}

// cedarEntities are the entities rules name as what a side is in or is compared with, each one
// once.
func cedarEntities(rules ...*cedar.Policy) []cedar.EntityUID {
	var named []cedar.EntityUID
	add := func(entities ...cedar.EntityUID) {
		for _, entity := range entities {
			if !slices.Contains(named, entity) {
				named = append(named, entity)
			}
		}
	}
	for _, rule := range rules {
		add(headScopeTargets(rule.AST().Principal)...)
		add(headScopeTargets(rule.AST().Resource)...)
		for _, condition := range rule.AST().Conditions {
			cedarast.Inspect(cedarast.NewNode(condition.Body), func(node cedarast.IsNode) bool {
				add(entityTargets(node)...)
				return true
			})
		}
	}
	return named
}

// checkCedarNames is cedarNameDiagnostics against the caller's organization and the authored
// policy it has in force. It reads that policy only for a rule it would refuse: a publish
// replaces the policy, so a good one must not depend on the bytes it takes the place of. A
// caller confined to one department sees neither that policy nor the other departments, so
// they are told what is wrong with the rule itself.
func checkCedarNames(ctx context.Context, mc api.ModuleContext, sc store.Scope, names cedarNames, source string) ([]pdpDiag, error) {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return cedarNameDiagnostics(source, "", names), nil
	}
	if err := names.findPlaces(ctx, sc, source); err != nil {
		return nil, err
	}
	diags := cedarNameDiagnostics(source, "", names)
	if hasError(diags) {
		inForce, _, err := latestActiveContent(ctx, sc, surfaceCedar)
		if err != nil {
			return nil, err
		}
		diags = cedarNameDiagnostics(source, inForce, names)
	}
	return diags, nil
}

// cedarNameDiagnostics says, for each rule of source, what it is written with that no request
// carries. A rule the policy in force already holds is only warned about, so the administrator
// of an old policy can still publish the change they came to make. A source that does not
// compile has no rules to look at; the compiler answers for it.
func cedarNameDiagnostics(source, inForce string, known cedarNames) []pdpDiag {
	diags := []pdpDiag{}
	kept := map[string]bool{}
	for _, rule := range cedarRules(inForce) {
		kept[string(rule.MarshalCedar())] = true
	}
	for _, rule := range cedarRules(source) {
		names := cedarRuleNames{rule: rule, known: known, severity: "error"}
		if kept[string(rule.MarshalCedar())] {
			names.severity = "warning"
		}
		diags = append(diags, names.check()...)
	}
	return diags
}

func cedarRules(source string) cedar.PolicyList {
	rules, err := cedar.NewPolicyListFromBytes("policy.cedar", []byte(source))
	if err != nil {
		return nil
	}
	return rules
}

// cedarRuleNames checks the names of one rule.
type cedarRuleNames struct {
	rule     *cedar.Policy
	known    cedarNames
	severity string
	found    []pdpDiag
}

func (n *cedarRuleNames) say(severity, format string, args ...any) {
	at := n.rule.Position()
	diag := pdpDiag{Line: at.Line, Column: at.Column, Message: fmt.Sprintf(format, args...), Severity: severity}
	if !slices.Contains(n.found, diag) {
		n.found = append(n.found, diag)
	}
}

func (n *cedarRuleNames) refuse(format string, args ...any) { n.say(n.severity, format, args...) }

func (n *cedarRuleNames) check() []pdpDiag {
	rule := n.rule.AST()
	n.scope(cedarSides[0], rule.Principal)
	n.scope(cedarSides[1], rule.Action)
	n.scope(cedarSides[2], rule.Resource)
	if n.rule.Effect() == cedar.Permit && len(rule.Conditions) == 0 &&
		isOpen(rule.Principal) && isOpen(rule.Action) && isOpen(rule.Resource) {
		n.say("warning", "this permit gives everyone every permission in the organization, whatever their role; a forbid needs no permit beside it")
	}
	asked := n.rule.Effect() != cedar.Forbid
	for _, condition := range rule.Conditions {
		n.takes(cedarBoolean, wholeComparison, condition.Body)
		cedarast.Inspect(cedarast.NewNode(condition.Body), n.node)
		// A clause is evaluated when the ones before it hold, as what follows an «&&» is.
		if !asked {
			readUnasked(condition.Body, func(owner string, field cedarField) {
				n.sometimesMissing(owner, field, cedarScopeActions(rule.Action))
			})
			asked = asksWhat(condition.Body)
		}
	}
	n.unplaced()
	return n.found
}

// isOpen reports whether a rule's head leaves a side open, as the word principal alone does.
func isOpen(scope cedarast.IsScopeNode) bool {
	_, open := scope.(cedarast.ScopeTypeAll)
	return open
}

// scope checks what a rule's head says about one side.
func (n *cedarRuleNames) scope(side cedarSide, scope cedarast.IsScopeNode) {
	switch s := scope.(type) {
	case cedarast.ScopeTypeEq:
		n.relation(side, "==", s.Entity)
		n.entity(s.Entity)
	case cedarast.ScopeTypeIn:
		n.relation(side, "in", s.Entity)
		n.entity(s.Entity)
	case cedarast.ScopeTypeInSet:
		for _, entity := range s.Entities {
			n.relation(side, "in", entity)
			n.entity(entity)
		}
	case cedarast.ScopeTypeIs:
		n.is(side, s.Type)
	case cedarast.ScopeTypeIsIn:
		n.is(side, s.Type)
		n.relation(side, "in", s.Entity)
		n.entity(s.Entity)
	}
}

// node checks one node of a condition; the walk goes on into its children.
func (n *cedarRuleNames) node(node cedarast.IsNode) bool {
	kind, form, operands := cedarOperator(node)
	n.takes(kind, form, operands...)
	switch e := node.(type) {
	case cedarast.NodeValue:
		if entity, ok := e.Value.(cedar.EntityUID); ok {
			n.entity(entity)
		}
	case cedarast.NodeTypeAccess:
		n.field(e.Arg, string(e.Value), true)
	case cedarast.NodeTypeHas:
		n.field(e.Arg, string(e.Value), false)
	case cedarast.NodeTypeHasTag, cedarast.NodeTypeGetTag:
		n.refuse("no request carries tags; read a field, such as resource.kind")
	case cedarast.NodeTypeIs:
		if side, ok := cedarSideOf(e.Left); ok {
			n.is(side, e.EntityType)
		}
	case cedarast.NodeTypeIsIn:
		if side, ok := cedarSideOf(e.Left); ok {
			n.is(side, e.EntityType)
		}
		n.compare("in", e.Left, e.Entity)
	case cedarast.NodeTypeIn:
		n.compare("in", e.Left, e.Right)
	case cedarast.NodeTypeEquals:
		n.compare("==", e.Left, e.Right)
	case cedarast.NodeTypeNotEquals:
		n.compare("!=", e.Left, e.Right)
	case cedarast.NodeTypeContains:
		n.compare("==", e.Right, e.Left)
	}
	return true
}

// How to write what a rule asks with an operator that does not take the value it is given.
const (
	wholeComparison = `write a whole comparison, as in resource.tool == "Bash"`
	numbersOnly     = "only aal and time, which counts seconds, have an order"
	oneOfSeveral    = `one of several values is ["Bash", "Edit"].contains(resource.tool)`
	partOfOne       = oneOfSeveral + ` and a part of one is resource.tool like "*Bash*"`
)

// cedarOperator is what the operator at node takes, how else to write what it was used for, and
// its operands. Cedar evaluates it with nothing else: a permit then grants nothing.
func cedarOperator(node cedarast.IsNode) (kind, form string, operands []cedarast.IsNode) {
	switch e := node.(type) {
	case cedarast.NodeTypeAnd:
		return cedarBoolean, wholeComparison, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeOr:
		return cedarBoolean, wholeComparison, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeNot:
		return cedarBoolean, wholeComparison, []cedarast.IsNode{e.Arg}
	case cedarast.NodeTypeIfThenElse:
		return cedarBoolean, wholeComparison, []cedarast.IsNode{e.If}
	case cedarast.NodeTypeLessThan:
		return cedarNumber, numbersOnly, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeLessThanOrEqual:
		return cedarNumber, numbersOnly, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeGreaterThan:
		return cedarNumber, numbersOnly, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeGreaterThanOrEqual:
		return cedarNumber, numbersOnly, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeLike:
		return cedarText, "compare it with ==", []cedarast.IsNode{e.Arg}
	case cedarast.NodeTypeIn:
		return cedarEntity, oneOfSeveral, []cedarast.IsNode{e.Left}
	case cedarast.NodeTypeContains:
		return cedarSet, partOfOne, []cedarast.IsNode{e.Left}
	case cedarast.NodeTypeContainsAll:
		return cedarSet, partOfOne, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeContainsAny:
		return cedarSet, partOfOne, []cedarast.IsNode{e.Left, e.Right}
	case cedarast.NodeTypeIsEmpty:
		return cedarSet, `an empty value is resource.tool == ""`, []cedarast.IsNode{e.Arg}
	}
	return "", "", nil
}

// takes refuses an operand that is something else than its operator takes.
func (n *cedarRuleNames) takes(kind, form string, operands ...cedarast.IsNode) {
	for _, operand := range operands {
		if text, holds := cedarHolds(operand); holds != "" && holds != kind {
			n.refuse("%s is %s, not %s; %s", text, holds, kind, form)
		}
	}
}

// entity checks a Type::"id" a rule is written with.
func (n *cedarRuleNames) entity(entity cedar.EntityUID) {
	if !n.typeExists(string(entity.Type)) {
		return
	}
	switch id := string(entity.ID); string(entity.Type) {
	case cedarTypeAction:
		n.action(id)
	case cedarTypeRole:
		if !auth.IsRole(id) {
			n.refuse("no role is named %q; a rule can name %s", id, cedarList(auth.BuiltinRoles, "and"))
		}
	case cedarTypeUser:
		if canonical, err := model.ParseID(id); err != nil || canonical.String() != id {
			n.refuse("%s is nobody, because a rule names a person by their user id; olivares members ls shows it", entity)
		} else if !n.known.has(entity) {
			n.say("warning", "no active member of the organization has the user id %s, so this names nobody; olivares members ls shows them", id)
		}
	// A policy may be written before its workspace or agent group is made, so it is not refused.
	case cedarTypeWorkspace:
		if !n.known.has(entity) {
			n.say("warning", "no workspace has the slug %q, so nothing is in it until one does; olivares workspaces ls shows them", id)
		}
	case cedarTypeAgentGroup:
		if !n.known.has(entity) {
			n.say("warning", "no agent group has the slug %q, so nothing is in it until one does", id)
		}
	}
}

func (n *cedarRuleNames) typeExists(name string) bool {
	var types []string
	for _, side := range cedarSides {
		types = append(append(types, side.own), side.above...)
	}
	if slices.Contains(types, name) {
		return true
	}
	last := name
	if i := strings.LastIndex(name, "::"); i >= 0 {
		last = name[i+len("::"):]
	}
	if meant := nearest(last, types); meant != "" {
		n.refuse("no type is named %s; write %s", name, meant)
		return false
	}
	n.refuse("no type is named %s; who asks is a Principal, in a User, Role or Group, what they ask is an Action, "+
		"and what it is about is a Resource, in a Workspace or AgentGroup, whose kind is resource.kind", name)
	return false
}

// is checks «principal is User»: each side has one type.
func (n *cedarRuleNames) is(side cedarSide, typ cedar.EntityType) {
	if n.typeExists(string(typ)) && string(typ) != side.own {
		n.refuse("%s is %s matches no request, because every %s is a %s; write %s",
			side.name, typ, side.name, side.own, cedarForm(cedar.NewEntityUID(typ, "<id>")))
	}
}

// relation checks a side compared with an entity: «==» only holds for the side's own type, and
// «in» also for the types above it. An unknown type is the entity's own mistake (typeExists).
func (n *cedarRuleNames) relation(side cedarSide, op string, entity cedar.EntityUID) {
	form := cedarForm(entity)
	if typ := string(entity.Type); form == "" || typ == side.own || op == "in" && slices.Contains(side.above, typ) {
		return
	}
	if op == "!=" {
		n.refuse("%s != %s holds for every request; write !(%s)", side.name, entity, form)
		return
	}
	n.refuse("%s %s %s matches no request; write %s", side.name, op, entity, form)
}

// compare checks left op right where one of them is a literal or a set of them: a side with an
// entity, or a field with a value.
func (n *cedarRuleNames) compare(op string, left, right cedarast.IsNode) {
	literals := cedarLiterals(right)
	if len(literals) == 0 && op != "in" {
		left, literals = right, cedarLiterals(left)
	}
	side, isSide := cedarSideOf(left)
	owner, field, isField := cedarFieldOf(left)
	for _, literal := range literals {
		entity, isEntity := literal.value.(cedar.EntityUID)
		switch {
		case isSide && isEntity:
			n.relation(side, op, entity)
		case isSide:
			n.refuse("%s is an entity, not %s; write %s", side.name, literal.text, side.form)
		case !isField || op == "in":
		case literal.holds != field.holds, len(field.values) > 0 && !slices.Contains(field.values, literal.raw()):
			holds := field.holds
			if len(field.values) > 0 {
				holds = cedarList(quoted(field.values), "or")
			}
			n.refuse("%s.%s is %s, not %s", owner, field.name, holds, literal.text)
		case owner == cedarVariableContext && field.name == "permission":
			n.action(literal.raw())
		}
	}
}

func (n *cedarRuleNames) action(name string) {
	if _, ok := slices.BinarySearch(n.known.actions, name); ok {
		return
	}
	if meant := nearest(name, n.known.actions); meant != "" {
		n.refuse("no action is named %q; did you mean %q?", name, meant)
		return
	}
	var each []string
	for _, action := range n.known.actions {
		if strings.HasPrefix(action, name+":") {
			each = append(each, action)
		}
	}
	if len(each) > 0 {
		n.refuse("no action is named %q; name each one: %s", name, cedarList(quoted(each), "and"))
		return
	}
	n.refuse("no action is named %q; an action is a permission, such as \"sessions:run:write\", "+
		"or what a tool does, such as \"claude.tool.use:write\"", name)
}

// field checks a field a rule reads, or asks for with «has».
func (n *cedarRuleNames) field(of cedarast.IsNode, name string, reads bool) {
	if owner, field, ok := cedarFieldOf(of); ok {
		n.refuse("%s.%s is %s and has no field %q", owner, field.name, field.holds, name)
		return
	}
	variable, ok := of.(cedarast.NodeTypeVariable)
	if !ok {
		return
	}
	owner := string(variable.Name)
	if owner == cedarVariableAction {
		n.refuse("an action has no field %q; write %s", name, cedarSides[1].form)
		return
	}
	names := make([]string, 0, len(cedarFields[owner]))
	for _, field := range cedarFields[owner] {
		switch {
		case field.name == name && field.empty:
			n.say("warning", "%s.%s is empty on every request, so it tells none apart; name the action, the resource or its kind", owner, name)
			return
		case field.name == name:
			return
		case !field.empty:
			names = append(names, field.name)
		}
	}
	why := ""
	if reads && n.rule.Effect() == cedar.Forbid {
		why = ", and a forbid refuses every request on which it reads a field that is not there"
	}
	n.refuse("no request carries %s.%s%s; %s", owner, name, why, cedarFieldMeant(owner, name, names))
}

// cedarFieldMeant is what to write instead of a field that does not exist.
func cedarFieldMeant(owner, name string, names []string) string {
	if meant := nearest(name, names); meant != "" {
		return fmt.Sprintf("did you mean %s.%s?", owner, meant)
	}
	for _, other := range []string{cedarVariableResource, cedarVariablePrincipal, cedarVariableContext} {
		for _, field := range cedarFields[other] {
			if field.name == name && !field.empty {
				return fmt.Sprintf("write %s.%s", other, name)
			}
		}
	}
	has := fmt.Sprintf("the %s has %s", owner, cedarList(names, "and"))
	switch owner {
	case cedarVariablePrincipal:
		has += `, and its person, role and groups are principal in User::"<id>", Role::"<role>" and Group::"<name>"`
	case cedarVariableResource:
		has += `, its id is resource == Resource::"<id>", and its department resource in Workspace::"<slug>"`
	}
	return has
}

// sometimesMissing warns about a forbid that reads an optional field on every request it
// reaches, unless each action its head names always carries the field.
func (n *cedarRuleNames) sometimesMissing(owner string, field cedarField, actions []string) {
	carried := func(action string) bool { return owner == cedarVariableResource && alwaysCarried(action, field.name) }
	missing := func(action string) bool { return !carried(action) }
	if !field.optional || len(actions) > 0 && !slices.ContainsFunc(actions, missing) {
		return
	}
	or := ""
	if len(actions) == 0 && carried("claude.tool.use:use") {
		or = `, or name the use of a tool, such as action == Action::"claude.tool.use:use"`
	}
	n.say("warning", "only some requests carry %s.%s, and this forbid refuses the others it reaches; ask for it first with %s has %s && …%s",
		owner, field.name, owner, field.name, or)
}

// unplaced warns about a forbid that asks what the resource is in where that is not known. The
// use of a tool and the start of a session are decided without the scope tree. There the engine
// takes a forbid that asks for a place to hold (hasTargetedUnresolvableScopeForbid), and one that
// makes an exception of a place finds nothing in it, so either refuses every one it reaches. The
// question is the engine's own, about a command and a session that no rule names, asked by
// someone in what the rule's head names and by someone in all that the rule names.
func (n *cedarRuleNames) unplaced() {
	named := cedarEntities(n.rule)
	place := func(entity cedar.EntityUID) bool {
		return string(entity.Type) == cedarTypeResource || slices.Contains(cedarSides[2].above, string(entity.Type))
	}
	if n.rule.Effect() != cedar.Forbid || !slices.ContainsFunc(named, place) {
		return
	}
	set := &grantSet{policies: cedar.NewPolicySet()}
	set.policies.Add("rule", n.rule)
	var every []string
	for _, action := range n.known.actions {
		what, about := "start of a session", auth.ResourceAttrs{Kind: "session.launch", Extra: map[string]string{"network": "false"}}
		if strings.Contains(action, ".tool.use:") {
			what, about = "use of a tool", auth.ResourceAttrs{Kind: "shell", Extra: map[string]string{"tool": "Bash", "mode": "use"}}
		} else if action != "sessions:run:write" {
			continue
		}
		_, _, graph, question := evalGrantUnscoped(set, auth.Request{
			Principal: auth.Principal{Kind: auth.KindUser}, Permission: auth.Permission(action), Resource: about,
		}, time.Unix(0, 0))
		refuses := func(graph cedar.EntityMap) bool {
			_, diag := authorizeCedar(set.policies, graph, question)
			return len(diag.Reasons) > 0
		}
		for _, who := range [][]cedar.EntityUID{headScopeTargets(n.rule.AST().Principal), named} {
			asked := addScopeProbeParents(graph, question, cedarSides[0].placedIn(who))
			placed := addScopeProbeParents(asked, question, cedarSides[2].placedIn(named))
			if !slices.Contains(every, what) &&
				(hasTargetedUnresolvableScopeForbid(set.policies, asked, question) || refuses(asked) && !refuses(placed)) {
				every = append(every, what)
			}
		}
	}
	if len(every) > 0 {
		n.say("warning", "this forbid refuses every %s it reaches, because what the resource is in is not known there; "+
			`name a tool as in [Resource::"<id>"].contains(resource), or name the actions the rule is about`,
			strings.Join(every, " and every "))
	}
}

// placedIn puts the side of a request in each of entities that it can be in.
func (s cedarSide) placedIn(entities []cedar.EntityUID) []scopeParentProbe {
	var in []scopeParentProbe
	for _, entity := range entities {
		if slices.Contains(s.above, string(entity.Type)) {
			in = append(in, scopeParentProbe{variable: s.name, target: entity})
		}
	}
	return in
}

// alwaysCarried reports whether every request for action carries the optional field.
func alwaysCarried(action, field string) bool {
	driver, _, toolUse := strings.Cut(action, ".tool.use:")
	fields, hooked := toolUseFields[driver]
	if !hooked {
		fields = approvalFields
	}
	return toolUse && slices.Contains(fields, field)
}

// readUnasked calls read with each known field that node reads without asking first what the
// request is about (asksWhat): on the requests that do not carry it, it cannot be read.
func readUnasked(node cedarast.IsNode, read func(owner string, field cedarField)) {
	cedarast.Inspect(cedarast.NewNode(node), func(node cedarast.IsNode) bool {
		var first cedarast.IsNode
		var then []cedarast.IsNode
		switch e := node.(type) {
		case cedarast.NodeTypeAnd:
			first, then = e.Left, []cedarast.IsNode{e.Right}
		case cedarast.NodeTypeOr:
			first, then = e.Left, []cedarast.IsNode{e.Right}
		case cedarast.NodeTypeIfThenElse:
			first, then = e.If, []cedarast.IsNode{e.Then, e.Else}
		default:
			if owner, field, ok := cedarFieldOf(node); ok {
				read(owner, field)
			}
			return true
		}
		readUnasked(first, read)
		if !asksWhat(first) {
			for _, next := range then {
				readUnasked(next, read)
			}
		}
		return false
	})
}

// asksWhat reports whether node asks what the request is about: its action, its kind, or
// whether it has a field.
func asksWhat(node cedarast.IsNode) bool {
	asks := false
	cedarast.Inspect(cedarast.NewNode(node), func(node cedarast.IsNode) bool {
		switch e := node.(type) {
		case cedarast.NodeTypeHas:
			asks = true
		case cedarast.NodeTypeVariable:
			asks = asks || string(e.Name) == cedarVariableAction
		case cedarast.NodeTypeAccess:
			owner, field, _ := cedarFieldOf(node)
			asks = asks || owner+"."+field.name == "resource.kind" || owner+"."+field.name == "context.permission"
		}
		return !asks
	})
	return asks
}

// cedarScopeActions are the actions a rule's head names; none means every one.
func cedarScopeActions(scope cedarast.IsScopeNode) []string {
	var actions []string
	switch s := scope.(type) {
	case cedarast.ScopeTypeEq:
		actions = append(actions, string(s.Entity.ID))
	case cedarast.ScopeTypeIn:
		actions = append(actions, string(s.Entity.ID))
	case cedarast.ScopeTypeInSet:
		for _, entity := range s.Entities {
			actions = append(actions, string(entity.ID))
		}
	}
	return actions
}

// cedarForm is how a rule asks for an entity, or "" when no request has one of its type.
func cedarForm(entity cedar.EntityUID) string {
	for _, side := range cedarSides {
		if string(entity.Type) == side.own {
			return side.name + " == " + entity.String()
		}
		if slices.Contains(side.above, string(entity.Type)) {
			return side.name + " in " + entity.String()
		}
	}
	return ""
}

// cedarSideOf is the side node is the variable of.
func cedarSideOf(node cedarast.IsNode) (cedarSide, bool) {
	if variable, ok := node.(cedarast.NodeTypeVariable); ok {
		for _, side := range cedarSides {
			if string(variable.Name) == side.name {
				return side, true
			}
		}
	}
	return cedarSide{}, false
}

// cedarFieldOf is the known field node reads, such as resource.tool.
func cedarFieldOf(node cedarast.IsNode) (string, cedarField, bool) {
	if access, ok := node.(cedarast.NodeTypeAccess); ok {
		if variable, ok := access.Arg.(cedarast.NodeTypeVariable); ok {
			for _, field := range cedarFields[string(variable.Name)] {
				if field.name == string(access.Value) {
					return string(variable.Name), field, true
				}
			}
		}
	}
	return "", cedarField{}, false
}

// cedarHolds is node as a message names it and what it holds, or "" when the checker cannot
// tell: node is then the result of another operator.
func cedarHolds(node cedarast.IsNode) (text, holds string) {
	if owner, field, ok := cedarFieldOf(node); ok {
		return owner + "." + field.name, field.holds
	}
	switch e := node.(type) {
	case cedarast.NodeTypeVariable:
		if text = string(e.Name); text != cedarVariableContext {
			return text, cedarEntity
		}
	case cedarast.NodeTypeSet:
		return "[…]", cedarSet
	case cedarast.NodeTypeExtensionCall:
		if name := string(e.Name); slices.Contains([]string{"datetime", "duration", "decimal", "ip"}, name) {
			return name + "(…)", "a value of type " + name
		}
	case cedarast.NodeValue:
		text = string(e.Value.MarshalCedar())
		switch e.Value.(type) {
		case cedar.String:
			return text, cedarText
		case cedar.Long:
			return text, cedarNumber
		case cedar.Boolean:
			return text, cedarBoolean
		case cedar.EntityUID:
			return text, cedarEntity
		}
	}
	return text, ""
}

// cedarLiteral is one value a rule is written with.
type cedarLiteral struct {
	value       cedar.Value
	text, holds string
}

func (l cedarLiteral) raw() string {
	text, _ := l.value.(cedar.String)
	return string(text)
}

// cedarLiterals are the values written at node: a value, or each one of a set.
func cedarLiterals(node cedarast.IsNode) []cedarLiteral {
	switch e := node.(type) {
	case cedarast.NodeTypeSet:
		var out []cedarLiteral
		for _, element := range e.Elements {
			out = append(out, cedarLiterals(element)...)
		}
		return out
	case cedarast.NodeTypeExtensionCall:
		text, holds := cedarHolds(e)
		return []cedarLiteral{{text: text, holds: holds}}
	case cedarast.NodeValue:
		text, holds := cedarHolds(e)
		return []cedarLiteral{{value: e.Value, text: text, holds: holds}}
	}
	return nil
}

func quoted(words []string) []string {
	out := make([]string, len(words))
	for i, word := range words {
		out[i] = strconv.Quote(word)
	}
	return out
}

// cedarList writes words as a sentence does: a, b and c.
func cedarList(words []string, last string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + last + " " + words[len(words)-1]
}

// nearest is the candidate word is a slip of: the closest one, when at most a fifth of the
// word and never more than three letters differ, whatever the case.
func nearest(word string, candidates []string) string {
	within := min(3, max(1, len(word)/5))
	best := ""
	for _, candidate := range candidates {
		if len(candidate)-len(word) > within || len(word)-len(candidate) > within {
			continue
		}
		if d := editDistance(strings.ToLower(word), strings.ToLower(candidate)); d <= within {
			best, within = candidate, d-1
		}
	}
	return best
}

// editDistance is how many letters must be added, dropped or changed to turn a into b.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := diagonal
			if a[i] != b[j] {
				cost++
			}
			diagonal = row[j+1]
			row[j+1] = min(cost, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}
