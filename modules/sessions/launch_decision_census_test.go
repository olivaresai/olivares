// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// launchDecisionCallers are the only functions that ask the one launch decision
// (decideLaunch), each with what it is. A route or a launch that chooses a profile for a
// caller asks it, so what the preview shows, what the resolve answers and what a launch runs
// cannot disagree.
var launchDecisionCallers = map[string]string{
	"handlePreviewProfile":     "GET /provider-profiles/resolve: the decision without its write",
	"handleResolveProfile":     "POST /provider-profiles/resolve with no account: the decision with its write",
	"handleCreateRun":          "POST /runs that names no profile: the decision with its write, or for a caller who may not write profiles only a key of their own (launchOwnKey)",
	"workLaunchDefaultProfile": "a work item's launch for its owner agent: the decision with its write",
	"LaunchScheduledRun":       "recurring schedule trigger (schedule_worker.go): the decision with its write for the schedule's caller when no profile is pinned",
}

// launchChoosers are the steps the decision is made of. Each answers part of «what may this
// caller launch on»; a function that calls one directly to choose a caller's profile steps
// around the decision, so outside the decision itself only the functions listed in
// launchChooserCallers may call them, each for the reason written there.
var launchChoosers = []string{
	"resolveProfileFor", "ResolveProfile", "previewProfileFor", "PreviewProfile", "PreviewProfileFor",
	"chooseProfileSourceFor", "ownLoginForCaller", "ownKeyForCaller", "ownKeyPreview", "adoptedAccountOf",
	"ownKeyOf", "resolveAccountProfile",
}

// launchChooserCallers is every function outside the decision that calls a step directly.
var launchChooserCallers = map[string]string{
	"decideLaunchAs": "the decision itself",
	"decideLaunch":   "the decision itself",
	// The rule's own layers, each calling the one below it.
	"ResolveProfile":    "the tenant's rule with no caller (tests, the composition)",
	"PreviewProfile":    "the tenant's rule with no caller, without its write",
	"PreviewProfileFor": "the tenant's rule scoped to the caller's assigned keys",
	"previewProfileFor": "the tenant's rule without its write",
	"resolveProfileFor": "the tenant's rule with its write",
	"ownLoginForCaller": "a step of the decision: what the organization's rule would run on, to know whether its login is the caller's; their own account's profile",
	"ownKeyForCaller":   "a step of the decision: the caller's key, its profile made",
	"ownKeyPreview":     "a step of the decision: the caller's key, nothing made",
	// The account a request names: the caller chose it, so no rule runs.
	"ResolveAccountProfile": "an account the request names, with no caller (tests, the composition)",
	"handleResolveProfile":  "POST /provider-profiles/resolve with an account: the account the caller named, asked with their assignments, nothing made",
	// Reads that choose no profile for a caller.
	"toolReadinessFor": "the readiness of each tool, a verdict and no profile; its key is filtered for the caller after (withUsableKey)",
	"callerMayUse":     "the tool question below Business: which key a new profile of the tool would share, to ask its assignment, and whether the caller has a key of their own",
	"visibleOrOwnKey":  "the readiness of a confined caller: whether a key of their own runs each tool, a verdict and no profile",
	"withOwnKeys":      "the readiness of each tool with the caller's own key named on it, a verdict and no profile",
}

// launchChoices reads Go sources (file name to text) and answers which functions ask the
// launch decision and which call one of its steps directly without being listed.
func launchChoices(t *testing.T, sources map[string][]byte) (deciders []string, strays []string) {
	t.Helper()
	fset := token.NewFileSet()
	asks := map[string]bool{}
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		file, err := parser.ParseFile(fset, name, sources[name], 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				callee := ""
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					callee = f.Sel.Name
				case *ast.Ident:
					callee = f.Name
				}
				switch {
				case callee == "decideLaunch":
					asks[fn.Name.Name] = true
				case slices.Contains(launchChoosers, callee):
					if _, listed := launchChooserCallers[fn.Name.Name]; !listed {
						strays = append(strays, fset.Position(call.Pos()).String()+": "+fn.Name.Name+" calls "+callee)
					}
				}
				return true
			})
		}
	}
	for name := range asks {
		deciders = append(deciders, name)
	}
	sort.Strings(deciders)
	sort.Strings(strays)
	return deciders, strays
}

// TestEveryLaunchChoiceAsksTheOneDecision is the census of the launch decision: the functions
// that ask it are exactly the listed ones, and nothing else in the package calls one of its
// steps to choose a profile for a caller.
func TestEveryLaunchChoiceAsksTheOneDecision(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string][]byte{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = src
	}
	got, strays := launchChoices(t, sources)
	_, hasWorkLaunch := sources["runtime_work_launch.go"]
	var want []string
	for name := range launchDecisionCallers {
		if name == "workLaunchDefaultProfile" && !hasWorkLaunch {
			continue
		}
		want = append(want, name)
	}
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("the functions that ask the launch decision are %v, want exactly %v: a new caller is listed in launchDecisionCallers with what it is", got, want)
	}
	for _, s := range strays {
		t.Errorf("%s directly: a profile chosen for a caller is the launch decision's (decideLaunch); ask it, or list the function in launchChooserCallers with why it chooses nothing for a caller", s)
	}
}

// TestTheLaunchCensusFindsARouteThatChoosesByItself: a new route that answers with the rule's
// preview or makes a caller's profile by itself, as the preview route did before it asked the
// decision, is found; one that asks the decision is counted as its caller.
func TestTheLaunchCensusFindsARouteThatChoosesByItself(t *testing.T) {
	src := []byte(`package sessions
func (m *Module) handleNewStart(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	got, err := m.PreviewProfileFor(r.Context(), mc, "claude")
	_, _, _ = m.ownKeyForCaller(r.Context(), mc, "claude")
	_, _ = got, err
}
func (m *Module) handleAsks(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	_, _ = m.decideLaunch(r.Context(), mc, "claude", launchPreview)
}
`)
	deciders, strays := launchChoices(t, map[string][]byte{"new_route.go": src})
	if !slices.Equal(deciders, []string{"handleAsks"}) {
		t.Errorf("the census counts %v as asking the decision, want [handleAsks]", deciders)
	}
	if len(strays) != 2 || !strings.Contains(strays[0], "handleNewStart calls PreviewProfileFor") || !strings.Contains(strays[1], "handleNewStart calls ownKeyForCaller") {
		t.Errorf("the census finds %v, want handleNewStart's two direct choices", strays)
	}
}

// A new route that answers a caller with their key or an account by itself (ownKeyOf,
// resolveAccountProfile) steps around the decision as surely as one that runs the rule: the
// census finds it.
func TestTheLaunchCensusFindsARouteAnsweringWithAKeyOrAnAccountByItself(t *testing.T) {
	src := []byte(`package sessions
func (m *Module) handleMyKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	got, _, err := m.ownKeyOf(r.Context(), mc, "codex")
	_, _ = got, err
}
func (m *Module) handleMyAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	_, _ = m.resolveAccountProfile(r.Context(), mc.Tenant, "claude", "mine", nil)
}
`)
	_, strays := launchChoices(t, map[string][]byte{"new_route.go": src})
	if len(strays) != 2 || !strings.Contains(strays[0], "handleMyKey calls ownKeyOf") || !strings.Contains(strays[1], "handleMyAccount calls resolveAccountProfile") {
		t.Errorf("the census finds %v, want handleMyKey's and handleMyAccount's direct answers", strays)
	}
}
