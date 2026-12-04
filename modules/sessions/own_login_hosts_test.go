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
	"strings"
	"testing"
)

// The hosts a tool reaches on its own sign-in live in ONE place of this package,
// own_login_hosts.go: Cursor's and OpenCode's (Claude Code, Codex and Gemini CLI list theirs in
// their driver facts). Each list says where it comes from, and no other file of this package
// declares such a list.
func TestOwnLoginHostsLiveInOnePlace(t *testing.T) {
	for _, list := range [][]string{cursorOwnLoginHosts[:], openCodeOwnLoginHosts[openCodeHostedProviderID]} {
		if len(list) == 0 {
			t.Error("an own-login list of Cursor or OpenCode is empty")
		}
	}
	for tool, source := range map[string]string{"Cursor": cursorOwnLoginSource, "OpenCode": openCodeOwnLoginSource} {
		if strings.TrimSpace(source) == "" {
			t.Errorf("the own-login hosts of %s say nothing of where they come from", tool)
		}
	}

	// One place: the three lists are declared in own_login_hosts.go and nowhere else.
	declared := map[string]string{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				for _, id := range spec.(*ast.ValueSpec).Names {
					if strings.Contains(strings.ToLower(id.Name), "ownloginhosts") || strings.Contains(strings.ToLower(id.Name), "ownloginsecrethosts") {
						declared[id.Name] = name
					}
				}
			}
		}
	}
	for _, name := range []string{"cursorOwnLoginHosts", "openCodeOwnLoginHosts"} {
		if declared[name] != "own_login_hosts.go" {
			t.Errorf("%s is declared in %q, want own_login_hosts.go", name, declared[name])
		}
	}
	for name, file := range declared {
		if file != "own_login_hosts.go" {
			t.Errorf("%s is an own-login host list declared in %s, outside own_login_hosts.go", name, file)
		}
	}
}
