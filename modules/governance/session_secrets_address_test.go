// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"errors"
	"go/build"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// The address a secret declares is the root of where its value goes: the
// server adds the secret to a session's request there and nowhere else. So the address is
// judged where an administrator registers it, by the rule the server applies again when a
// session starts, and nothing but the registration writes it.

// anchorHost reads the address the store holds for the secret's anchor, or "".
func anchorHost(t *testing.T, f secretFixture, name string) string {
	t.Helper()
	host := ""
	if err := f.h.st.View(context.Background(), f.tenant, func(sc store.Scope) error {
		rows, _, err := sc.Resources().List(context.Background(), model.Query{Limit: 100})
		for _, r := range rows {
			if r.URI == governance.SessionSecretURIPrefix+"env/"+name {
				host, _ = r.Metadata["host"].(string)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return host
}

// An address the server would not add a secret at now is refused when it is registered,
// with the address and the rule's one sentence: the registration adds no reason of its own,
// so the answer cannot tell a name that does not exist from one that is not a place a
// secret may be used at. Nothing is stored for it, and a secret that is registered keeps
// the address it had.
func TestRegistrationRefusesAnAddressTheServerNeverSendsTo(t *testing.T) {
	f := newSecretFixture(t, license.EditionEngineer)
	var asked []string
	f.h.gov.UseSessionSecretAddressCheck(func(_ context.Context, address string) string {
		asked = append(asked, address)
		if strings.Contains(address, "onthisserver") {
			return "it does not resolve from this server to an address a secret may be used at. Check the name"
		}
		return ""
	})
	body := func(host string) map[string]any {
		return map[string]any{"secret": "env/facturas", "env": "FACTURAS_TOKEN", "host": host}
	}
	r := f.do("PUT", secretsPath, f.admin, body("https://OnThisServer.example:443/"))
	if r.code != http.StatusBadRequest || !strings.Contains(r.raw, "host cannot be https://onthisserver.example: it does not resolve from this server to an address a secret may be used at. Check the name") {
		t.Fatalf("registering an address the rule refuses = %d %s, want 400 with the address and the rule's own sentence, and nothing added to it", r.code, r.raw)
	}
	// The rule is asked about the address as it would be stored: one spelling.
	if !slices.Equal(asked, []string{"https://onthisserver.example"}) {
		t.Fatalf("the rule was asked about %q, want the stored spelling once", asked)
	}
	if got := anchorHost(t, f, "facturas"); got != "" {
		t.Fatalf("a refused registration stored the address %q", got)
	}
	if list := f.do("GET", secretsPath, f.admin, nil); strings.Contains(list.raw, "env/facturas") {
		t.Fatalf("a refused registration is listed: %s", list.raw)
	}

	id := f.register("facturas", "FACTURAS_TOKEN")
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("grant = %d %s", r.code, r.raw)
	}
	// What a launch is told carries the address, so the server knows where it adds the secret.
	if got := f.grantedTo(f.ivanToken); len(got) != 1 || got[0].Host != secretHost {
		t.Fatalf("Ivan's launch is told %+v, want the secret with its address %s", got, secretHost)
	}
	// Registering it again at an address on this server is refused, and changes nothing.
	if r := f.do("PUT", secretsPath, f.admin, body("https://onthisserver.example")); r.code != http.StatusBadRequest {
		t.Fatalf("moving a registered secret to an address on this server = %d %s, want 400", r.code, r.raw)
	}
	if got := anchorHost(t, f, "facturas"); got != secretHost {
		t.Fatalf("after the refused change the store holds the address %q, want %s", got, secretHost)
	}
	// Moved to another host, a launch is told the new address at once.
	if r := f.do("PUT", secretsPath, f.admin, body("https://facturas-new.example:8443")); r.code != http.StatusOK {
		t.Fatalf("moving a registered secret to another host = %d %s, want 200", r.code, r.raw)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 || got[0].Host != "https://facturas-new.example:8443" {
		t.Fatalf("after the change Ivan's launch is told %+v, want the new address", got)
	}
	// A person who is not an administrator of these secrets does not reach the rule at all.
	before := len(asked)
	if r := f.do("PUT", secretsPath, f.ivanToken, body("https://onthisserver.example")); r.code != http.StatusForbidden {
		t.Fatalf("a registration by a person who does not administer secrets = %d %s, want 403", r.code, r.raw)
	}
	if len(asked) != before {
		t.Fatal("a refused caller's address was resolved")
	}
}

// editionResourceWriters are the writers of Resource rows that an edition assembles into
// this package (a Business build adds its own files to modules/governance), each with what
// it writes. The edition's own test file in this package lists them, so the list lives
// beside the code it reads, and a Community tree, which has neither the files nor that
// test file, lists none. They are held to everything the writers below are held to: the
// test fails if one is unlisted, and fails if a listed one writes no Resource row now.
var editionResourceWriters = map[string]string{}

// thisBuild is the build context of this test binary: its -tags and cgo setting, read from
// its build information. A source file this build does not compile is not part of what runs
// here, whatever tree it sits in: an edition's file (`//go:build enterprise`) in an assembled
// tree that is tested without the edition's tag, and so without the edition's own list of
// writers, is judged when the edition's tag is given, and not otherwise.
func thisBuild(t *testing.T) build.Context {
	t.Helper()
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("could not look: this test binary carries no build information, so which files it compiles is unknown")
	}
	ctx := build.Default
	ctx.BuildTags = nil
	for _, s := range info.Settings {
		switch s.Key {
		case "-tags":
			ctx.BuildTags = strings.Split(s.Value, ",")
		case "CGO_ENABLED":
			ctx.CgoEnabled = s.Value == "1"
		}
	}
	return ctx
}

// Nothing but the registration of a secret writes its anchor's address. Every writer of a
// Resource row in the repository is named here, or by an edition in editionResourceWriters,
// with what it writes. A new one fails this test until it is read and listed, and the
// registration is the only one that names the address key. The row any of the others
// writes is not a registered secret: it declares no variable (sessionSecretFromResource),
// and the generic grant route refuses an anchor.
func TestOnlyTheRegistrationWritesAnAnchorsHost(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.work")); err != nil {
		t.Fatalf("the repository root is not at %s: %v", root, err)
	}
	// Each writer, and what it writes on the row.
	writers := map[string]string{
		"modules/governance/session_secrets.go":           "the registration: the anchor's variable and address",
		"modules/access-map/bridge.go":                    "a discovered resource: name, kind and URI, no metadata",
		"modules/inventory/entities.go":                   "a discovered resource: name, kind and URI, and the discovery mark alone in its metadata",
		"modules/sessions/workspace.go":                   "a workspace's folder: its URI is workspace:<ref>",
		"modules/sessions/ownership.go":                   "the owner of a person's own folders: no other field",
		"modules/sessions/personal_folder.go":             "the department of a person's own folder: the workspace alone, on the Resource of that folder, every other field as it read it",
		"core/store/scopetreetest/scopetreetest.go":       "test support only, imported by no production package: a tree of folders with a name, a kind and a workspace",
		"modules/governance/folder_guard.go":              "a folder's grant mark: the guarded flag alone, on a row of kind folder, every other field as it read it",
		"modules/inventory/owner_write.go":                "a resource's owner: the owner field alone, every other field as it read it; a personal owner is refused",
		"modules/sessions/workspace_read_only_folders.go": "a registered folder's rename: the name alone, on the Resource of that folder, every other field as it read it",
	}
	for rel, what := range editionResourceWriters {
		if _, twice := writers[rel]; twice {
			t.Errorf("%s is listed by the repository and by an edition: list it once", rel)
		}
		writers[rel] = what
	}
	ctx := thisBuild(t)
	var found []string
	for _, tree := range []string{"cmd", "core", "modules", "connectors", "sdk"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			// Judged as the build that runs here compiles it: a file its tags leave out
			// writes nothing in this build.
			if compiled, err := ctx.MatchFile(filepath.Dir(path), d.Name()); err != nil || !compiled {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
			text := string(src)
			if slices.ContainsFunc([]string{"Resources().Create(", "Resources().CreateUnder(", "Resources().Update(", "Resources().Move("}, func(write string) bool { return strings.Contains(text, write) }) {
				found = append(found, rel)
				if _, listed := writers[rel]; !listed {
					t.Errorf("%s writes Resource rows and is not listed here: read what it writes, make sure it cannot write a secret anchor's address, and list it", rel)
				}
			}
			if rel != "modules/governance/session_secrets.go" && strings.Contains(text, "sessionSecretHostKey") {
				t.Errorf("%s names the key of a secret anchor's address: only the registration writes it", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The Community export withholds whole paid packages and the placement manifest
	// ci/edition-paths.tsv with them; every development and licensed tree carries both.
	_, manifest := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv"))
	exported := errors.Is(manifest, fs.ErrNotExist)
	for rel := range writers {
		// In the export, a listed writer whose package this tree does not carry has
		// nothing to check here. A listed file gone from a package the tree still has
		// fails below, and so does a whole package gone from any other tree.
		if _, err := os.Stat(filepath.Join(root, filepath.Dir(rel))); err != nil && exported {
			continue
		}
		if !slices.Contains(found, rel) {
			t.Errorf("%s is listed as a writer of Resource rows and writes none now: remove it from the list", rel)
		}
	}
	// In the registration's own file the address key is written in the one handler.
	src, err := os.ReadFile(filepath.Join(root, "modules", "governance", "session_secrets.go"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "Metadata[sessionSecretEnvKey], res.Metadata[sessionSecretHostKey] = env, host"); n != 1 {
		t.Errorf("the registration updates an anchor's address in %d places, want the one handler", n)
	}
	if n := strings.Count(string(src), "sessionSecretHostKey: host"); n != 1 {
		t.Errorf("the registration creates an anchor with its address in %d places, want the one handler", n)
	}
}
