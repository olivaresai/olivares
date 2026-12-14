// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// secretValuePlace is one function of the product that opens a stored secret's value for
// a person or for a session, and why it may.
type secretValuePlace struct {
	file, function, opens string
	why                   string
}

// secretValuePlaces is the one list of those functions. A secret is of one of two kinds:
// one that people read, kept in a vault, or one that agents use and nobody reads. The
// sealed store opens a value outside the engine's own references through three methods
// only: SecretStore.Reveal and SecretStore.VaultTOTP for a person to read, and
// SecretStore.UseOwnVaultItem for the engine to use a person's own vault item at their
// request. The sessions module's port to the sealed store (ProviderSecretVault) opens a stored
// value in five kinds of place: an administrator's attached session secret (resolveSecretEnv,
// which holds every name to the session secrets itself), a secret granted to the launcher (at
// launch and at each use through the session proxy, for names bindGrantedSecrets held to the
// session secrets), a provider record's own key, and a managed credential the broker opens
// (newSessionCredentialDeps, under credential/ only), and a folder remote's credential for one
// publication (OpenFolderRemoteCredential).
//
// TestAStoredValueIsOpenedOnlyInTheListedPlaces fails on a caller that is not here. A new
// one is added with the rule it asks and with a test that walks it: the doors of core/api
// are derived from its registered routes (TestNoRevealDoorOpensASecretThatAgentsUse
// there), the session paths are in modules/sessions (TestVaultItemNeverReachesASession).
var secretValuePlaces = []secretValuePlace{
	{"core/api/handlers_secrets.go", "handleRevealSecret", "Reveal",
		"the reveal route: after the step-up, in an organization's store only, for a vault item its owner or a person granted its shared vault may read (mayUseVaultItem), within the reveal budget, recorded as secret.reveal"},
	{"core/api/handlers_secrets.go", "handleVaultTOTP", "VaultTOTP",
		"the authenticator-code route: guarded as the reveal route is; it answers the code, never the seed, recorded as secret.totp"},
	{"cmd/olivares/workspaceknowledge.go", "personCredential", "UseOwnVaultItem",
		"a knowledge source read as the requesting person. The store method holds the conditions: the item is the caller's own (the name is built from their id), the caller is a signed-in person, and the use is recorded as secret.own_use by that person, not as a reading. No step-up and no reveal budget, because the value is shown to nobody: it goes only to the origin the item's own url names, to read what that person's account there may read"},
	{"modules/sessions/runtime.go", "createRunInternal", "resolveSecretEnv",
		"a new session, of every kind of start: the names were held to the session secrets (env/) by validateCreate, and are again by resolveSecretEnv"},
	{"modules/sessions/runtime.go", "resumeRunLocked", "resolveSecretEnv",
		"a resume, a person's, the engine's and a queued launch's: the names the run row holds are checked again, and again by resolveSecretEnv"},
	{"modules/sessions/provider_profile_packages.go", "applyProfileRegistries", "resolveSecretEnv",
		"a profile's registry tokens: the names are checked when declared, when the profile's row is read, and by resolveSecretEnv"},
	{"modules/sessions/session_secret_values.go", "resolveSecretEnv", "ProviderVault.Open",
		"an administrator's attached session secret, opened for one launch only after every name it was given was held to the session secrets (env/) in the same function"},
	{"modules/sessions/session_secret_door.go", "openGrantedSecret", "ProviderVault.Open",
		"a secret granted to the launcher, at launch, to refuse a session whose store cannot open it and to withhold it from the output; its names come from the grants (env/ only, modules/governance) and bindGrantedSecrets refuses any other (TestVaultItemNeverReachesASession, named by a grant). The value goes to the session proxy's entry, never into the session"},
	{"modules/sessions/session_secret_door.go", "use", "ProviderVault.Open",
		"a granted secret at each request through the session proxy, for an entry settleGrantedSecrets made after openGrantedSecret: it asks the grant first, and the value goes to the request's header, never into the session"},
	{"modules/sessions/provider_record.go", "probeProviderRecordWithReach", "ProviderVault.Open",
		"a provider record's key, to test the record: the name is the record's own sealed reference, written by the provider plane, never a launch's input"},
	{"modules/sessions/provider_service.go", "OpenProviderKey", "ProviderVault.Open",
		"a provider record's key for one model call the engine makes for a person (a routing policy run, an Ask Olivares turn): only when the edition holds the capability, the record is active, the person may use it by the decision a session launch takes (MayUseProviderRecord), the pinned version still holds and the record did not change while it opened; the value goes only to the record's own endpoint for that call, recorded as the engine's use for that person (TestOpenProviderKey*, TestProviderKeyCallers)"},
	{"cmd/olivares/sessioncredentials.go", "newSessionCredentialDeps", "ProviderVault.Open",
		"a managed credential for the session broker: the name is forced under credential/ with no path separator, so it never reaches a session secret, an MCP credential or a vault item, and the value stays in the engine's broker, never in the session (a session reaches it only through the broker's helper)"},
	{"modules/sessions/tool_files_left.go", "reopenAttached", "ProviderVault.Open",
		"a session secret a run attached, opened again at the next start after its engine died, only to mask its value out of the files that run's tool left: the names are the run row's own record (env/ only, checked against the run's account), the use is recorded as the run's, and the value goes to the masker, never to a session, a person or a log (TestADeadEnginesRunMasksTheSecretsItsRowRecorded, TestADeadEnginesRunWhoseSecretCannotBeReopenedKeepsItsAccount)"},
	{"modules/sessions/workspace_remote.go", "OpenFolderRemoteCredential", "ProviderVault.Open",
		"a folder remote's credential, for the one Git publication about to push to that remote (gitpublish custody's openFolderHost, after it read the remote again): the locator is the folder's own sealed reference, written when an administrator set the remote, never a launch's input; the use is recorded as the publication's person and session, and the value goes to the Git host, never to a session or a log"},
	{"modules/sessions/runtime_provider_auth.go", "mintFromProviderRecordWithReach", "ProviderVault.Open",
		"a provider record's key for a launch on a provider the administrators added: a tool the session proxy cannot hold the key for is refused before it is opened (provider_key_held.go)"},
}

// A stored value is opened for a person or for a session only in the places of
// secretValuePlaces. The walk reads the product's source: every call of a method named
// Reveal with the store's four arguments (the secret type's own Reveal takes none), of
// VaultTOTP, of UseOwnVaultItem, of resolveSecretEnv and of the sessions module's sealed-store
// port (Open on rt.ProviderVault, or on any name declared as a ProviderSecretVault), outside
// tests. A place the list
// names and the source no longer has fails too, so the list stays true.
func TestAStoredValueIsOpenedOnlyInTheListedPlaces(t *testing.T) {
	const root = "../.."
	// ports are the names a function declares with the type of the sessions module's port to
	// the sealed store (ProviderSecretVault): a parameter or a variable that holds it under
	// another name opens values through it too.
	ports := func(decl ast.Decl) map[string]bool {
		held := map[string]bool{}
		isPort := func(typ ast.Expr) bool {
			switch t := typ.(type) {
			case *ast.Ident:
				return t.Name == "ProviderSecretVault"
			case *ast.SelectorExpr:
				return t.Sel.Name == "ProviderSecretVault"
			}
			return false
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch d := n.(type) {
			case *ast.Field:
				if isPort(d.Type) {
					for _, name := range d.Names {
						held[name.Name] = true
					}
				}
			case *ast.ValueSpec:
				if isPort(d.Type) {
					for _, name := range d.Names {
						held[name.Name] = true
					}
				}
			}
			return true
		})
		return held
	}
	opens := func(call *ast.CallExpr, held map[string]bool) string {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		switch name := sel.Sel.Name; {
		case name == "Reveal" && len(call.Args) == 4, name == "VaultTOTP", name == "UseOwnVaultItem", name == "resolveSecretEnv":
			return name
		case name == "Open":
			// The sessions module's port to the sealed store: as the module holds it
			// (rt.ProviderVault), or under any name a function declares with its type.
			switch port := sel.X.(type) {
			case *ast.SelectorExpr:
				if port.Sel.Name == "ProviderVault" {
					return "ProviderVault.Open"
				}
			case *ast.Ident:
				if held[port.Name] {
					return "ProviderVault.Open"
				}
			}
		}
		return ""
	}
	var found []string
	for _, dir := range []string{"core", "modules", "cmd", "connectors", "sdk"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Contains(source, []byte("Reveal(")) && !bytes.Contains(source, []byte("VaultTOTP(")) &&
				!bytes.Contains(source, []byte("UseOwnVaultItem(")) && !bytes.Contains(source, []byte("resolveSecretEnv(")) &&
				!bytes.Contains(source, []byte("ProviderVault.Open(")) && !bytes.Contains(source, []byte("ProviderSecretVault")) {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				function := "(package level)"
				if fn, ok := decl.(*ast.FuncDecl); ok {
					function = fn.Name.Name
				}
				held := ports(decl)
				ast.Inspect(decl, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if name := opens(call, held); name != "" {
							found = append(found, filepath.ToSlash(rel)+" "+function+" "+name)
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatalf("read the source under %s: %v", dir, err)
		}
	}
	var listed []string
	for _, place := range secretValuePlaces {
		if place.why == "" {
			t.Errorf("%s %s is listed without the rule it asks", place.file, place.function)
		}
		listed = append(listed, place.file+" "+place.function+" "+place.opens)
	}
	slices.Sort(found)
	slices.Sort(listed)
	for _, place := range found {
		if !slices.Contains(listed, place) {
			t.Errorf("%s opens a stored value and is not in secretValuePlaces: add it with the rule it asks and a test that walks it", place)
		}
	}
	for _, place := range listed {
		// A place in a file this tree does not hold (the Community export withholds the
		// licensed files, such as workspaceknowledge.go) is not looked for here; the
		// development tree, which holds every file, still finds it.
		file, _, _ := strings.Cut(place, " ")
		if _, err := os.Stat(filepath.Join(root, file)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if !slices.Contains(found, place) {
			t.Errorf("secretValuePlaces names %s, and the source has no such call: take it off the list", place)
		}
	}
	if len(found) != len(slices.Compact(slices.Clone(found))) {
		t.Errorf("a listed function opens a value more than once: %v", found)
	}
}

// secretActionsBy counts, by action, the entries of the engine's ledger about a secret
// entry whose actor is the person. It fails the test if any entry of the ledger holds value.
func secretActionsBy(t *testing.T, eng *engine, person model.ID, value string) map[string]int { //nolint:unused // used by cmd/olivares/workspaceknowledge_test.go (//go:build enterprise)
	t.Helper()
	actions := map[string]int{}
	err := eng.store.AuthView(context.Background(), func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("the ledger has no canonical reader")
		}
		return walker.WalkCanonical(context.Background(), 1, func(ev model.AuditEvent, canonical string, _ []byte) error {
			if strings.Contains(canonical, value) {
				t.Fatalf("the ledger holds the value: %s", canonical)
			}
			if strings.Contains(ev.Actor, person.String()) && ev.TargetKind == "core.secret_entry" {
				actions[ev.Action]++
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return actions
}
