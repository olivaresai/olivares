// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package registry

import (
	"errors"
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

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

// optionalReads are derived dependencies that are deliberately not activation
// edges (docs/module-spec.md): the consumer reads the owner's retained tables, or
// is wired to it only when both run, and tolerates an absent or dormant owner.
// Each entry must still be derived.
var optionalReads = map[[2]string]string{
	{"catalog", "models"}:            "model approval reads the retained admission policy and verdicts, denying closed without them",
	{"compliance", "finops"}:         "capability probes report an absent kind as a gap; erasure covers retained data",
	{"compliance", "inferenceproxy"}: "capability probes report an absent kind as a gap",
	{"compliance", "knowledge"}:      "capability probes report an absent kind as a gap; erasure covers retained data",
	{"compliance", "models"}:         "capability probes report an absent kind as a gap",
	{"compliance", "recording"}:      "capability probes report an absent kind as a gap",
	{"liveingest", "voice"}:          "the voice probe has no production caller; voice is its own telemetry producer",
	{"security", "knowledge"}:        "the forensic timeline omits lineage when knowledge is absent",
	{"sessions", "skills"}:           "assigned skills are delivered only when the skills module runs; a run starts without them (boot.go wires the source only when both run, prepareSessionSkills returns without one)",
	{"sessions", "sourcescope"}:      "source-use refusal audits record target kind sourcescope.binding only when a source-scope verdict is wired; sessions runs without the sourcescope module",
}

// optionalReadReaders names, for an optional read that one file alone derives and the
// Community export withholds (ci/edition-paths.tsv), that file, relative to modules/. A tree
// without the file has nothing to derive the read from and must not derive it: a derivation
// there means another reader ships, and the entry is out of date.
var optionalReadReaders = map[[2]string]string{
	{"sessions", "skills"}: "sessions/wiki.go", // the folder wiki route (R8, Engineer)
}

// readerHere reports whether this tree carries the file that alone derives pair, or whether
// no single withheld file does.
func readerHere(pair [2]string) bool {
	path, ok := optionalReadReaders[pair]
	if !ok {
		return true
	}
	_, err := os.Stat(filepath.Join("..", path))
	return err == nil
}

// editionOptionalReads are the optional reads of the code a licensed build adds to this
// tree. That build lists them beside its code, in a test file of its own that sets this
// variable in init, so this tree names none. Each is held like optionalReads: it is derived,
// and it carries its reason.
var editionOptionalReads map[[2]string]string

// allOptionalReads is optionalReads with the licensed build's own. A pair this tree already
// names, or one without a reason, is a problem, and the licensed build's entry is left out.
func allOptionalReads(edition map[[2]string]string) (map[[2]string]string, []string) {
	all := maps.Clone(optionalReads)
	var problems []string
	for pair, why := range edition {
		switch {
		case optionalReads[pair] != "":
			problems = append(problems, fmt.Sprintf("the licensed build lists %s -> %s, an optional read this tree already names", pair[0], pair[1]))
		case strings.TrimSpace(why) == "":
			problems = append(problems, fmt.Sprintf("the licensed build lists %s -> %s without a reason", pair[0], pair[1]))
		default:
			all[pair] = why
		}
	}
	return all, problems
}

// TestModuleSpecRequiresDerivedDependencies derives module dependencies from
// production imports of another module package and from literals naming another
// module's registered kinds (sc.Ext reads its table). Each owner must be active
// whenever its consumer is: same package, the kernel, a transitive requires edge,
// or a documented optional read.
//
// ponytail: whole-literal kinds only (no concatenated kinds or raw SQL; none on
// main), and an import of a multi-namespace package needs any one of them.
func TestModuleSpecRequiresDerivedDependencies(t *testing.T) {
	derived := derivedDependencies(t)
	specs := modulespec.All()
	optional, problems := allOptionalReads(editionOptionalReads)
	for _, problem := range problems {
		t.Error(problem)
	}
	for _, missing := range undeclaredDependencies(specs, derived, optional) {
		t.Errorf("undeclared module dependency %s: add the requires edge to core/modulespec/modules.json", missing)
	}
	for pair := range optional {
		// The exported tree does not carry a withheld module's package, so a read from or
		// of it has nothing to be derived from there. Every other tree checks it.
		if withheldHere(specs, pair[0]) || withheldHere(specs, pair[1]) {
			continue
		}
		_, isDerived := derived[pair[0]][pair[1]]
		switch {
		case !readerHere(pair) && isDerived:
			t.Errorf("optional read %s -> %s is derived without %s, its only reader: remove it from optionalReadReaders", pair[0], pair[1], optionalReadReaders[pair])
		case readerHere(pair) && !isDerived:
			t.Errorf("optional read %s -> %s is no longer derived: remove it", pair[0], pair[1])
		}
	}

	// Planted missing edges must be reported, so neither derivation is vacuous.
	// The first import edge is cut from its requires list. Every remaining kind read
	// is either optional or already satisfied by the kernel, so the kind edge is
	// planted by withdrawing its optional status instead; it has no other path
	// through the closure. The second import edge is planted the same way: sessions
	// reaches skills only through the folder wiki route's imports (it names no skills
	// kind), so a tree without that route has no such edge to plant.
	withoutSessionsSkills := maps.Clone(optional)
	delete(withoutSessionsSkills, [2]string{"sessions", "skills"})
	proved := map[string]bool{}
	for _, planted := range []struct {
		consumer, owner string
		cutRequires     bool
		optional        map[[2]string]string
		derivation      string
	}{
		{"siemforward", "eventing", true, optional, "import"},
		{"sessions", "skills", false, withoutSessionsSkills, "import"},
		{"catalog", "models", false, nil, "kind read"},
	} {
		if withheldHere(specs, planted.consumer) || withheldHere(specs, planted.owner) || !readerHere([2]string{planted.consumer, planted.owner}) {
			continue
		}
		proved[planted.derivation] = true
		cut := modulespec.All()
		if planted.cutRequires {
			for i := range cut {
				if cut[i].Namespace == planted.consumer {
					cut[i].Requires = slices.DeleteFunc(cut[i].Requires, func(ns string) bool { return ns == planted.owner })
				}
			}
		}
		edge := planted.consumer + " -> " + planted.owner + " "
		missing := undeclaredDependencies(cut, derived, planted.optional)
		if !slices.ContainsFunc(missing, func(m string) bool { return strings.HasPrefix(m, edge) }) {
			t.Errorf("planted missing edge %s not reported: %v", edge, missing)
		}
	}
	for _, derivation := range []string{"import", "kind read"} {
		if proved[derivation] {
			continue
		}
		// The Community export has no edge of either derivation to plant. It withholds every
		// cross-package consumer and owner the derivations use (skills, eventing, siemforward,
		// catalog, compliance, models, security, voice) and the folder wiki route; every other
		// kind read is of a kernel kind, which no requires edge carries, and its one production
		// import between module packages, sessions -> governance (modules/sessions/hookpep), is of
		// a package that also holds the kernel governance namespace. The development and licensed
		// trees carry them and prove both derivations with siemforward -> eventing,
		// sessions -> skills and catalog -> models.
		if exportedTree() {
			t.Logf("the Community export carries no %s edge to plant; the development and licensed trees prove that derivation", derivation)
			continue
		}
		t.Errorf("no planted %s edge has both packages in this tree, so that derivation is unproved: plant one", derivation)
	}
}

// exportedTree reports whether this is the Community export. The export withholds
// ci/edition-paths.tsv, the placement manifest every development and licensed tree
// carries, so its absence is the export and nothing else.
func exportedTree() bool {
	_, err := os.Stat(filepath.Join("..", "..", ".github", "ci", "edition-paths.tsv"))
	return errors.Is(err, fs.ErrNotExist)
}

// withheldHere reports whether namespace is a row the Community export withholds and
// this tree, the export, does not carry its package. The dev and licensed trees carry
// every package, so there it is always false and a lost package fails where it is read.
func withheldHere(specs []modulespec.Spec, namespace string) bool {
	if !exportedTree() || !slices.Contains(withheldNamespaces, namespace) {
		return false
	}
	for _, spec := range specs {
		if spec.Namespace == namespace {
			_, err := os.Stat(filepath.Join("..", spec.Package))
			return errors.Is(err, fs.ErrNotExist)
		}
	}
	return false
}

// derivedDependencies maps a consumer namespace to the owner namespaces it
// depends on, each with the first source position that shows it. Code in a
// package serving several namespaces counts for each of them.
func derivedDependencies(t *testing.T) map[string]map[string]string {
	t.Helper()
	modules, err := Build(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	kinds := kindOwners{owner: map[string]string{}}
	for _, m := range modules {
		if sp, ok := m.(runtime.SchemaProvider); ok {
			kinds.namespace = m.APINamespace()
			if err := sp.RegisterSchema(&kinds); err != nil {
				t.Fatalf("%s: %v", kinds.namespace, err)
			}
		}
	}
	if len(kinds.owner) == 0 {
		t.Fatal("no module-owned kinds registered")
	}
	specs := modulespec.All()
	byPackage := map[string][]string{}
	for _, spec := range specs {
		byPackage[spec.Package] = append(byPackage[spec.Package], spec.Namespace)
	}

	derived := map[string]map[string]string{}
	for pkg, consumers := range byPackage {
		add := func(owner string, pos token.Position) {
			if slices.Contains(consumers, owner) {
				return
			}
			for _, consumer := range consumers {
				if derived[consumer] == nil {
					derived[consumer] = map[string]string{}
				}
				if _, seen := derived[consumer][owner]; !seen {
					derived[consumer][owner] = pos.String()
				}
			}
		}
		// The Community export does not carry a withheld module's package: there is
		// nothing of it to derive from, and the Community table answers it with its
		// placeholder. The dev tree and the licensed tree still walk it, and a package
		// missing there fails the walk.
		if exportedTree() && !slices.ContainsFunc(consumers, func(ns string) bool { return !withheldHere(specs, ns) }) {
			continue
		}
		fset := token.NewFileSet()
		err := filepath.WalkDir(filepath.Join("..", pkg), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return fs.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if rest, ok := strings.CutPrefix(p, "github.com/olivaresai/olivares/modules/"); ok {
					if owners := byPackage[strings.Split(rest, "/")[0]]; len(owners) > 0 {
						add(owners[0], fset.Position(imp.Pos()))
					}
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					if owner, ok := kinds.owner[s]; ok {
						add(owner, fset.Position(lit.Pos()))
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
	return derived
}

// undeclaredDependencies lists "consumer -> owner (position)" for each derived
// dependency whose owner package has no namespace active with the consumer: the
// requires closure of the consumer and the kernel.
func undeclaredDependencies(specs []modulespec.Spec, derived map[string]map[string]string, optional map[[2]string]string) []string {
	rows := map[string]modulespec.Spec{}
	var kernel []string
	for _, spec := range specs {
		rows[spec.Namespace] = spec
		if spec.Kind == "kernel" {
			kernel = append(kernel, spec.Namespace)
		}
	}
	var missing []string
	for consumer, owners := range derived {
		active := map[string]bool{}
		var visit func(string)
		visit = func(ns string) {
			if !active[ns] {
				active[ns] = true
				for _, required := range rows[ns].Requires {
					visit(required)
				}
			}
		}
		for _, ns := range append([]string{consumer}, kernel...) {
			visit(ns)
		}
		for owner, pos := range owners {
			satisfied := slices.ContainsFunc(specs, func(s modulespec.Spec) bool {
				return active[s.Namespace] && s.Package == rows[owner].Package
			})
			if _, isOptional := optional[[2]string{consumer, owner}]; !satisfied && !isOptional {
				missing = append(missing, consumer+" -> "+owner+" ("+pos+")")
			}
		}
	}
	slices.Sort(missing)
	return missing
}

// kindOwners records which namespace registers each module-owned kind.
type kindOwners struct {
	namespace string
	owner     map[string]string
}

func (k *kindOwners) Register(d model.EntityDescriptor) error {
	k.owner[string(d.Kind)] = k.namespace
	return nil
}

func (*kindOwners) Migrations(string, fs.FS) error { return nil }

func (*kindOwners) SchemaInvariants(string, map[store.Engine][]store.SchemaTrigger) error {
	return nil
}

func (*kindOwners) WorkspaceInitializer(store.WorkspaceInitializer) error { return nil }

func (*kindOwners) RolloutControl(store.RolloutControl) error { return nil }

// The licensed build's optional reads join the tree's: one the tree does not name is held like
// the tree's own, and one the tree already names or one without a reason is a problem, never a
// silent override.
func TestTheLicensedBuildsOptionalReadsJoinTheTreesOwn(t *testing.T) {
	own := [2]string{"sessions", "skills"}
	added := [2]string{"synthetic-consumer", "synthetic-owner"}
	all, problems := allOptionalReads(map[[2]string]string{
		added:                          "the synthetic consumer reports an absent owner as missing",
		own:                            "a second reason",
		{"synthetic-a", "synthetic-b"}: " ",
	})
	if all[added] == "" {
		t.Errorf("the licensed build's own optional read is not held: %v", all)
	}
	if all[own] != optionalReads[own] {
		t.Errorf("the licensed build overrode the tree's reason for %v: %q", own, all[own])
	}
	if _, ok := all[[2]string{"synthetic-a", "synthetic-b"}]; ok {
		t.Error("an optional read without a reason was held")
	}
	if len(problems) != 2 || !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "already names") }) ||
		!slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "without a reason") }) {
		t.Errorf("problems = %v, want the duplicate and the missing reason", problems)
	}
	if got, _ := allOptionalReads(nil); len(got) != len(optionalReads) {
		t.Errorf("with no licensed build entries the optional reads are %d, want the tree's %d", len(got), len(optionalReads))
	}
}
