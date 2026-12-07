// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Command openapi-op-descriptions GENERATES the published `description` of every
// operation in the two OpenAPI documents, and FAILS when the published documents and
// the code have drifted apart.
//
// WHY A GENERATOR AND NOT 757 HAND-WRITTEN LINES. Measured 2026-08-16 on this branch:
// web/openapi/openapi.json publishes 71 operations and web/openapi/openapi.beta.json
// publishes 686, and NOT ONE of the 757 carried a description — every one had a
// summary and nothing else. The beta summary is a mechanical restatement of the
// registration ("finops module route (requires finops:spend:read)"), so an integrator
// reading the contract learns the permission and nothing about what the call does.
//
// THE BETA DOCUMENT IS A REFLECTOR AND STAYS ONE. core/api/openapi_modules.go builds
// the beta document from the routes the modules actually register, so a module that
// adds a route adds it to the document for free. A hand-written description table
// would break exactly that: the day a module registers route 687, the table would be
// silently short by one. So the description is taken from the prose that ALREADY
// lives next to the route — the handler's Go doc comment — read with go/parser, not
// grep. A module that adds a route with a documented handler gets its published
// description for free, in the same way it gets the route itself.
//
// WHAT IS WRITTEN BY HAND. Exactly one thing: scripts/openapi-op-catalog.tsv, one
// sentence per operation whose handler does not document itself in a form that can be
// published (see derive.go for the four rejections, each of which NAMES the route).
// The catalog does not decide the roster: a row with no operation is red, and an
// operation with neither a publishable doc comment nor a row is red. The stable
// document's operations are built by hand in core/api/openapi.go rather than
// registered through a seam, so every one of them is a catalog row.
//
// THE THREE DIRECTIONS THIS GATE FAILS IN, all of them naming the route:
//   - an operation is published with no description, or with a description that is
//     not the one the code and the catalog compose;
//   - core/api/openapi_op_descriptions.gen.go is not what regenerating produces
//     (someone edited it, or added a route and did not regenerate), or, in the dev
//     tree, core/api/openapi_op_descriptions_enterprise.gen.go is not: the licensed
//     table, read from the files `-tags enterprise` selects (see composeLicensed);
//   - a catalog row describes an operation that no longer exists, or an operation
//     whose handler now documents itself (two sources for one description).
//
// AND IT FAILS CLOSED. If the module routes and the committed beta document disagree
// about WHICH operations exist, this gate does not check descriptions against a stale
// document and call it clean: it exits 2 (CANNOT LOOK) naming the difference. Same
// for a missing input, an unparseable document, an empty enumeration, or one
// operation registered at two sites. Runtime branch exclusivity is not proof
// that route registration cannot re-enter; every duplicate pair is refused.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Exit codes. Three answers, never two: "I could not look" is not "in sync".
const (
	exitClean     = 0
	exitDrift     = 1
	exitCannotSee = 2
)

const (
	stableSpecRel = "web/openapi/openapi.json"
	betaSpecRel   = "web/openapi/openapi.beta.json"
	catalogRel    = "scripts/openapi-op-catalog.tsv"
	// licensedCatalogRel describes what the licensed build serves from a licensed overlay. It is
	// placed above Community (ci/edition-paths.tsv), so the Community export withholds it.
	licensedCatalogRel = "scripts/openapi-op-catalog-licensed.tsv"
	generatedRel       = "core/api/openapi_op_descriptions.gen.go"
	licensedRel        = "core/api/openapi_op_descriptions_enterprise.gen.go"
	editionPathsRel    = ".github/ci/edition-paths.tsv"
	modulesDirRel      = "modules"
	betaPathPrefix     = "/v1/m/"
)

// maxNamed caps how many offenders are printed in one report. Every FAILURE prints
// its count too, so a truncated list never reads as the whole list.
const maxNamed = 40

// buildTags is the tag set the walk selects files with, the way `go build -tags` does. The
// walk always adds licensedspec: the binary the whole documents are printed from (task
// generate:openapi, -tags licensedspec) constructs the withheld modules the licensed clients
// publish (modules/registry/licensedspec_*.go), so their operations keep the descriptions the
// whole documents carry, and the Community documents leave them out by placement as before.
var buildTags []string

// licensedSpecTag is the tag the whole documents are printed with.
const licensedSpecTag = "licensedspec"

// splitTags reads a -tags value: names separated by commas or white space, as the go
// command takes them.
func splitTags(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--self-test" {
		os.Exit(selfTest())
	}
	var (
		root  = flag.String("root", ".", "repository root")
		write = flag.Bool("write", false, "regenerate "+generatedRel)
		list  = flag.Bool("list", false, "print the composed roster (key, source, description)")
		miss  = flag.Bool("missing", false, "print every operation that still needs a catalog row, and why")
		tags  = flag.String("tags", "", "build tags the walk selects files with, as `go build -tags` takes them (the walk always adds licensedspec; none more is the Community binary)")
	)
	flag.Parse()
	buildTags = append(splitTags(*tags), licensedSpecTag)
	if *miss {
		os.Exit(runMissing(*root, os.Stdout, os.Stderr))
	}
	os.Exit(run(*root, *write, *list, os.Stdout, os.Stderr))
}

// runMissing prints the operations that still have no description, one per line, so a
// human filling scripts/openapi-op-catalog.tsv works from a list instead of from the
// capped report. It answers the same question as a failing run; it is not a second
// verdict, and it never exits 0 with work outstanding.
func runMissing(root string, out, errw io.Writer) int {
	m, err := compose(root)
	if err != nil {
		fmt.Fprintf(errw, "openapi-op-descriptions: CANNOT LOOK — %v\n", err)
		return exitCannotSee
	}
	for _, p := range m.problems {
		fmt.Fprintf(out, "%s\t%s\n", p.key, p.why)
	}
	if len(m.problems) > 0 {
		return exitDrift
	}
	return exitClean
}

// cannotLook is the error type that means "the inputs did not let me answer the
// question", which is exit 2 and never exit 0.
type cannotLook struct{ msg string }

func (e cannotLook) Error() string { return e.msg }

func blind(format string, a ...any) error { return cannotLook{fmt.Sprintf(format, a...)} }

func run(root string, write, list bool, out, errw io.Writer) int {
	model, err := compose(root)
	if err != nil {
		var cl cannotLook
		if errors.As(err, &cl) {
			fmt.Fprintf(errw, "openapi-op-descriptions: CANNOT LOOK — %s\n", cl.msg)
			fmt.Fprintf(errw, "  A gate that could not enumerate is not a gate that passed.\n")
			return exitCannotSee
		}
		fmt.Fprintf(errw, "openapi-op-descriptions: CANNOT LOOK — %v\n", err)
		return exitCannotSee
	}

	if list {
		for _, k := range model.keys {
			e, ok := model.entries[k]
			if !ok {
				// An operation nothing could describe. Until 2026-08-17 this printed
				// "<key>\t\t" and the command exited 0 — a roster with a hole in it,
				// rendered as a roster, answered with the same code that means "every
				// operation has one". Read as a TSV, the hole was an empty cell.
				fmt.Fprintf(out, "%s\tNONE\t!! no description composed for this operation\n", k)
				continue
			}
			fmt.Fprintf(out, "%s\t%s\t%s\n", k, e.source, e.description)
		}
		if len(model.problems) > 0 {
			reportProblems(errw, model, generatedRel)
			return exitDrift
		}
		return exitClean
	}

	rendered := renderGenerated(model, communityFile)

	// The licensed table, when this tree carries the withheld sources it is read from.
	lic, err := licensedModel(root, model)
	if err != nil {
		fmt.Fprintf(errw, "openapi-op-descriptions: CANNOT LOOK — %v\n", err)
		return exitCannotSee
	}

	if write {
		refused := false
		if len(model.problems) > 0 {
			// -write must not paper over an unanswerable roster: writing a file that
			// omits the operations it could not describe would make the NEXT run green
			// with those operations still undescribed in the published document.
			reportProblems(errw, model, generatedRel)
			refused = true
		}
		if lic != nil && len(lic.problems) > 0 {
			reportProblems(errw, lic, licensedRel)
			refused = true
		}
		if refused {
			fmt.Fprintf(errw, "openapi-op-descriptions: refusing to write while an operation has no description.\n")
			return exitDrift
		}
		files := []generatedTable{{communityFile, model}}
		if lic != nil {
			files = append(files, generatedTable{licensedFile, lic})
		}
		for _, w := range files {
			if err := os.WriteFile(filepath.Join(root, w.f.rel), []byte(renderGenerated(w.m, w.f)), 0o644); err != nil {
				fmt.Fprintf(errw, "openapi-op-descriptions: CANNOT LOOK — writing %s: %v\n", w.f.rel, err)
				return exitCannotSee
			}
			fmt.Fprintf(out, "openapi-op-descriptions: wrote %s (%d operations: %d from a handler doc comment, %d from %s)\n",
				w.f.rel, len(w.m.keys), w.m.countBySource(sourceDoc), w.m.countBySource(sourceCatalog), catalogRel)
		}
		fmt.Fprintf(out, "  Now refresh the published documents and the typed web client:\n")
		fmt.Fprintf(out, "    task openapi:dump && pnpm --dir web run codegen\n")
		return exitClean
	}

	failed := false

	if len(model.problems) > 0 {
		reportProblems(errw, model, generatedRel)
		failed = true
	}
	if lic != nil && len(lic.problems) > 0 {
		reportProblems(errw, lic, licensedRel)
		failed = true
	}
	orphans, redundant := model.orphans, model.redundant
	if lic != nil {
		orphans = append(append([]rowRef{}, orphans...), lic.orphans...)
		for _, r := range lic.redundant {
			if r.file == licensedCatalogRel {
				redundant = append(redundant, r)
			}
		}
	}
	if len(orphans) > 0 {
		fmt.Fprintf(errw, "openapi-op-descriptions: %d catalog row(s) describe an operation that is not published:\n", len(orphans))
		for i, o := range orphans {
			if i == maxNamed {
				fmt.Fprintf(errw, "  … and %d more\n", len(orphans)-maxNamed)
				break
			}
			fmt.Fprintf(errw, "  %s (%s:%d) — delete the row or restore the operation\n", o.key, o.file, o.line)
		}
		failed = true
	}
	if len(redundant) > 0 {
		fmt.Fprintf(errw, "openapi-op-descriptions: %d catalog row(s) describe an operation whose handler now documents itself:\n", len(redundant))
		for i, o := range redundant {
			if i == maxNamed {
				fmt.Fprintf(errw, "  … and %d more\n", len(redundant)-maxNamed)
				break
			}
			fmt.Fprintf(errw, "  %s (%s:%d) — delete the row; the doc comment on %s is the single source\n",
				o.key, o.file, o.line, o.handler)
		}
		failed = true
	}

	// The generated file must be exactly what regenerating produces.
	committed, err := os.ReadFile(filepath.Join(root, generatedRel))
	switch {
	case err != nil:
		fmt.Fprintf(errw, "openapi-op-descriptions: CANNOT LOOK — %s is missing (%v), so nothing stamps the\n", generatedRel, err)
		fmt.Fprintf(errw, "  published documents and no comparison is possible.\n")
		return exitCannotSee
	case string(committed) != rendered:
		fmt.Fprintf(errw, "openapi-op-descriptions: %s is not what regenerating produces.\n", generatedRel)
		reportGeneratedDiff(errw, string(committed), rendered)
		fmt.Fprintf(errw, "  Regenerate with: bash scripts/check-openapi-op-descriptions.sh --write\n")
		failed = true
	}

	// The licensed table is checked the same way, except against nothing published:
	// this tree commits only the Community documents.
	if lic != nil {
		want := renderGenerated(lic, licensedFile)
		committed, err := os.ReadFile(filepath.Join(root, licensedRel))
		switch {
		case err != nil:
			fmt.Fprintf(errw, "openapi-op-descriptions: %s is missing (%v): the licensed build would describe its\n", licensedRel, err)
			fmt.Fprintf(errw, "  operations with no table at all.\n")
			fmt.Fprintf(errw, "  Regenerate with: bash scripts/check-openapi-op-descriptions.sh --write\n")
			failed = true
		case string(committed) != want:
			fmt.Fprintf(errw, "openapi-op-descriptions: %s is not what regenerating produces.\n", licensedRel)
			reportGeneratedDiff(errw, string(committed), want)
			fmt.Fprintf(errw, "  Regenerate with: bash scripts/check-openapi-op-descriptions.sh --write\n")
			failed = true
		}
	}

	// …and the PUBLISHED documents must carry those descriptions. This is the check
	// that makes the artifact true rather than the table: a regenerated .gen.go that
	// nobody dumped leaves 757 operations undescribed in the file integrators read.
	if n := reportPublishedDrift(errw, model); n > 0 {
		failed = true
	}

	if failed {
		return exitDrift
	}
	fmt.Fprintf(out, "OK openapi-op-descriptions: %d published operations, every one with a description "+
		"(%d from a handler doc comment, %d from %s; %d stable + %d beta)\n",
		len(model.keys), model.countBySource(sourceDoc), model.countBySource(sourceCatalog), catalogRel,
		model.countByTier(tierStable), model.countByTier(tierBeta))
	if lic != nil {
		fmt.Fprintf(out, "  licensed build (-tags %s): %d operations, every one with a description, in %s "+
			"(%d as Community describes them: their licensed handler is not in this tree)\n",
			strings.Join(licensedTags, " "), len(lic.keys), licensedRel, len(lic.inherited))
	}
	if len(buildTags) > 0 {
		// A misspelled tag selects the Community files without a word; say which set read.
		fmt.Fprintf(out, "  read with build tags: %s\n", strings.Join(buildTags, " "))
	}
	return exitClean
}

// licensedModel composes the licensed table when this tree carries the withheld sources it
// is read from. The edition manifest marks such a tree: the Community export withholds the
// manifest, the paid sources and the licensed table together, and there the licensed table
// is neither written nor checked. Anywhere else a missing table is drift, not a skip.
func licensedModel(root string, community *model) (*model, error) {
	if _, err := os.Stat(filepath.Join(root, editionPathsRel)); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %v", editionPathsRel, err)
	}
	m, err := composeLicensed(root, community)
	if err != nil {
		return nil, fmt.Errorf("licensed build (-tags %s): %v", strings.Join(licensedTags, " "), err)
	}
	return m, nil
}

func reportProblems(errw io.Writer, m *model, table string) {
	fmt.Fprintf(errw, "openapi-op-descriptions: %d published operation(s) have no description in %s:\n", len(m.problems), table)
	for i, p := range m.problems {
		if i == maxNamed {
			fmt.Fprintf(errw, "  … and %d more\n", len(m.problems)-maxNamed)
			break
		}
		fmt.Fprintf(errw, "  %s — %s\n", p.key, p.why)
		fmt.Fprintf(errw, "      fix: %s\n", p.fix)
	}
}

func reportGeneratedDiff(errw io.Writer, committed, want string) {
	old := parseGeneratedKeys(committed)
	new := parseGeneratedKeys(want)
	var added, removed, changed []string
	for k, v := range new {
		ov, ok := old[k]
		switch {
		case !ok:
			added = append(added, k)
		case ov != v:
			changed = append(changed, k)
		}
	}
	for k := range old {
		if _, ok := new[k]; !ok {
			removed = append(removed, k)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	named := func(label string, keys []string) {
		if len(keys) == 0 {
			return
		}
		fmt.Fprintf(errw, "  %d %s:\n", len(keys), label)
		for i, k := range keys {
			if i == maxNamed {
				fmt.Fprintf(errw, "    … and %d more\n", len(keys)-maxNamed)
				break
			}
			fmt.Fprintf(errw, "    %s\n", k)
		}
	}
	named("operation(s) the code has and the generated file does not", added)
	named("operation(s) the generated file has and the code does not", removed)
	named("operation(s) whose description changed", changed)
	if len(added)+len(removed)+len(changed) == 0 {
		fmt.Fprintf(errw, "  the entries agree but the bytes do not: the file was edited around them\n")
	}
}

// reportPublishedDrift compares the description each published operation CARRIES with
// the one the code and the catalog compose, and names every disagreement.
func reportPublishedDrift(errw io.Writer, m *model) int {
	type miss struct{ key, why string }
	var missing []miss
	for _, k := range m.keys {
		if m.withheld[k] {
			continue // the Community documents leave it out; the binary's own documents carry it
		}
		want := m.entries[k].description
		got := m.published[k]
		switch {
		case got == "":
			missing = append(missing, miss{k, "the published document carries no description for it"})
		case got != want:
			missing = append(missing, miss{k, "the published description is not the one the code composes"})
		}
	}
	if len(missing) == 0 {
		return 0
	}
	fmt.Fprintf(errw, "openapi-op-descriptions: %d published operation(s) do not carry the composed description:\n", len(missing))
	for i, mm := range missing {
		if i == maxNamed {
			fmt.Fprintf(errw, "  … and %d more\n", len(missing)-maxNamed)
			break
		}
		fmt.Fprintf(errw, "  %s — %s\n", mm.key, mm.why)
	}
	fmt.Fprintf(errw, "  Refresh them with: task openapi:dump && pnpm --dir web run codegen\n")
	return len(missing)
}

// --- the composed model -------------------------------------------------------

type descSource string

const (
	sourceDoc     descSource = "handler-doc"
	sourceCatalog descSource = "catalog"
	// sourceLicensedCatalog is a row of licensedCatalogRel: the licensed table only.
	sourceLicensedCatalog descSource = "licensed-catalog"
)

type tier string

const (
	tierStable tier = "stable"
	tierBeta   tier = "beta"
)

type entry struct {
	description string
	source      descSource
	tier        tier
}

type problem struct {
	key, why, fix string
	// unresolved: the licensed walk found the registration but not the handler it
	// mounts, which this tree does not declare for the `enterprise` build.
	unresolved bool
	// route and tier are an unresolved problem's registration and tier (composeLicensed reads
	// its stand-in).
	route moduleRoute
	tier  tier
}

type rowRef struct {
	key     string
	line    int
	handler string
	file    string // the catalog the row is in: catalogRel, or licensedCatalogRel
}

type model struct {
	keys      []string // sorted; the published roster
	entries   map[string]entry
	published map[string]string // description as the committed documents carry it
	withheld  map[string]bool   // in the roster, left out of the committed documents by placement
	problems  []problem
	inherited []string // licensed table only: keys described as Community describes them
	orphans   []rowRef
	redundant []rowRef
}

func (m *model) countBySource(s descSource) int {
	n := 0
	for _, e := range m.entries {
		if e.source == s {
			n++
		}
	}
	return n
}

func (m *model) countByTier(t tier) int {
	n := 0
	for _, e := range m.entries {
		if e.tier == t {
			n++
		}
	}
	return n
}

// compose is the whole question for the build the committed documents describe (the
// Community binary, or the -tags set): which operations are published, what description
// does each one get, and where does it come from.
func compose(root string) (*model, error) { return composeEdition(root, false) }

// licensedTags is the tag set of the licensed (Business/Engineer) binary. The licensed build
// compiles it from this tree plus its overlays with `-tags enterprise`; the add-on tags select
// overlay files, not files of this tree's modules.
var licensedTags = []string{"enterprise"}

// composeLicensed answers the same question for the licensed binary. That binary takes its
// descriptions from licensedRel, not from generatedRel, so an operation the export withholds
// is described by the handler the licensed build mounts (the `enterprise` twin) instead of
// by the Community refusal, or by nothing when Community does not route it at all.
//
// The committed beta document is the Community dump, so it cannot be the roster here: the
// roster is the routes the `enterprise` file set registers plus the stable operations. And
// a withheld operation's prose must come from its handler's doc comment, which is withheld
// with it: a catalog row would ship that paid text in the Community export.
//
// What this tree cannot see it leaves as Community describes it. An operation the
// licensed build serves from a licensed overlay is either registered here only
// by its Community stand-in (a `!enterprise` file), or registered by a shared file whose
// `enterprise` handler the overlay declares. This tree holds no prose for either, so the
// licensed table carries the Community description for it, as the single table did.
func composeLicensed(root string, community *model) (*model, error) {
	old := buildTags
	buildTags = licensedTags
	defer func() { buildTags = old }()
	m, err := composeEdition(root, true)
	if err != nil {
		return nil, err
	}
	inherit := func(k string) bool {
		e, ok := community.entries[k]
		if ok {
			m.entries[k] = e
			m.inherited = append(m.inherited, k)
		}
		return ok
	}
	kept := m.problems[:0]
	for _, p := range m.problems {
		if p.unresolved && inherit(p.key) {
			continue
		}
		if p.unresolved && fromWithheldStandIn(root, m, p) {
			continue
		}
		kept = append(kept, p)
	}
	m.problems = kept
	seen := map[string]bool{}
	for _, k := range m.keys {
		seen[k] = true
	}
	for _, k := range community.keys {
		if !seen[k] && inherit(k) {
			m.keys = append(m.keys, k)
		}
	}
	sort.Strings(m.keys)
	sort.Strings(m.inherited)
	return m, nil
}

// fromWithheldStandIn describes an unresolved licensed operation from the doc comment of its
// Community stand-in, when the export withholds that stand-in. A module the Community build
// withholds whole (modules/compliance, EDITIONS A6-A8) is not in the Community roster, so there is
// no Community description to inherit, and the licensed handler lives in an overlay this tree does
// not carry. Its `!enterprise` stand-in is the only prose here for the operation, and it never
// ships: the export leaves out every file a paid row of ci/edition-paths.tsv matches. A stand-in in
// a file the export carries is not read, so no shipped file lends prose to the licensed table, and
// a catalog row (which would ship) is not needed.
func fromWithheldStandIn(root string, m *model, p problem) bool {
	r := p.route
	if r.standIn == "" || r.file == "" {
		return false
	}
	recv, name, ok := strings.Cut(r.standIn, ".")
	if !ok {
		return false
	}
	old := buildTags
	buildTags = nil // the Community file set, where the stand-in is declared
	defer func() { buildTags = old }()
	cp, err := loadPackage(filepath.Join(root, filepath.Dir(r.file)), root)
	if err != nil {
		return false
	}
	fd, ok := cp.methods[recv+"."+name]
	if !ok {
		return false
	}
	file := cp.files[fd]
	paid, err := withheldByPlacement(root, file)
	if err != nil || !paid {
		return false
	}
	desc, err := deriveFromDoc(name, docText(fd))
	if err != nil {
		return false
	}
	m.entries[p.key] = entry{description: desc, source: sourceDoc, tier: p.tier}
	return true
}

// withheldByPlacement reports whether a paid row of ci/edition-paths.tsv (any edition but
// community) matches the repo-relative file: its exact path, or a folder row (a trailing slash)
// above it. Paid matches dominate Community folder entries, so one paid match withholds the file.
func withheldByPlacement(root, file string) (bool, error) {
	raw, err := os.ReadFile(filepath.Join(root, editionPathsRel))
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < 2 || cols[1] == "community" {
			continue
		}
		pat := cols[0]
		if pat == file || (strings.HasSuffix(pat, "/") && strings.HasPrefix(file, pat)) {
			return true, nil
		}
	}
	return false, nil
}

func composeEdition(root string, licensed bool) (*model, error) {
	stable, err := readPublishedOps(filepath.Join(root, stableSpecRel))
	if err != nil {
		return nil, err
	}
	beta, err := readPublishedOps(filepath.Join(root, betaSpecRel))
	if err != nil {
		return nil, err
	}
	if len(stable) == 0 {
		return nil, blind("%s publishes no operations at all; every check below would pass vacuously", stableSpecRel)
	}
	if len(beta) == 0 {
		return nil, blind("%s publishes no operations at all; every check below would pass vacuously", betaSpecRel)
	}
	for k := range beta {
		if _, dup := stable[k]; dup {
			return nil, blind("%q is published by BOTH documents, so one key cannot name one description", k)
		}
	}
	// The module operations the journeys use are STABLE: they are published in the stable
	// document, not in the beta one (core/api/stable_module_operations.go). They are still module
	// routes, registered by a module and described from its handler, so they join the module
	// roster below; the stable document keeps its tier for them.
	promoted := map[string]bool{}
	for k := range stable {
		if strings.HasPrefix(strings.SplitN(k, " ", 2)[1], betaPathPrefix) {
			promoted[k] = true
		}
	}
	for k := range promoted {
		beta[k] = stable[k]
		delete(stable, k)
	}

	routes, err := enumerateModuleRoutes(root)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return nil, blind("no module route was found under %s/, while %s publishes %d operations",
			modulesDirRel, betaSpecRel, len(beta))
	}

	// FAIL CLOSED ON A STALE DOCUMENT. The beta document is the reflection of these
	// routes; if the two sets differ, the committed document is not the one this code
	// builds, and checking descriptions against it would be checking yesterday's
	// contract.
	byKey := map[string]moduleRoute{}
	sites := map[string][]moduleRoute{}
	for _, r := range routes {
		k := r.key()
		sites[k] = append(sites[k], r)
	}
	// The keys are walked SORTED, because the refusal is evidence: with two
	// duplicated operations it must name the same offender on every run, or a
	// developer fixes the key this run printed and the next run prints the other.
	// Map iteration order is not evidence.
	siteKeys := make([]string, 0, len(sites))
	for k := range sites {
		siteKeys = append(siteKeys, k)
	}
	sort.Strings(siteKeys)
	for _, k := range siteKeys {
		rs := sites[k]
		one, a, b, ok := oneOperation(rs)
		if !ok {
			if rs[a].handler == "" && rs[b].handler == "" {
				return nil, blind("%s is registered at two sites (%s:%d and %s:%d) whose handlers this gate could not resolve, so it cannot prove they mount the same one",
					k, rs[a].file, rs[a].line, rs[b].file, rs[b].line)
			}
			return nil, blind("%s is registered twice (%s:%d and %s:%d), so one operation would carry two descriptions",
				k, rs[a].file, rs[a].line, rs[b].file, rs[b].line)
		}
		byKey[k] = one
	}
	// The committed documents are what the Community build prints: the operations placed
	// above Community are left out on purpose (placement.go). They stay in the roster, so
	// both tables keep describing them for the documents the binary builds whole.
	place, err := readPlacement(root)
	if err != nil {
		return nil, err
	}
	withheld := map[string]bool{}
	if licensed {
		// The licensed binary's beta document is built from these routes the same way;
		// the committed one is Community's, so the routes ARE the roster.
		beta = map[string]publishedOp{}
		for k := range byKey {
			if _, dup := stable[k]; dup {
				return nil, blind("%q is both a stable operation and a module route", k)
			}
			beta[k] = publishedOp{}
		}
	} else {
		// A route the Community build describes must be in the document and the document
		// may name only registered routes. A placed route the document still carries is the
		// Community-content gates' finding, not this one's: the descriptions are the same
		// either way, so writing them never depends on whether the documents were dumped first.
		expected := map[string]moduleRoute{}
		for k, r := range byKey {
			if _, published := beta[k]; published || place.community(k) {
				expected[k] = r
			}
		}
		if msg := setDifference(expected, beta); msg != "" {
			return nil, blind("the module routes the Community build describes and %s disagree about which operations exist:\n%s"+
				"  Refresh the document with: task openapi:dump", betaSpecRel, msg)
		}
		for k := range byKey {
			if _, published := beta[k]; !published {
				beta[k] = publishedOp{}
				withheld[k] = true
			}
		}
	}

	catalog, err := readCatalog(filepath.Join(root, catalogRel))
	if err != nil {
		return nil, err
	}
	// The licensed catalog describes an operation the licensed build serves from a licensed
	// overlay: its handler is not in this tree, and a row of catalogRel would ship its text in
	// the Community export. Only the licensed run reads it, where the tree carries it.
	var licCatalog map[string]catalogRow
	if licensed {
		switch _, serr := os.Stat(filepath.Join(root, licensedCatalogRel)); {
		case serr == nil:
			if licCatalog, err = readCatalog(filepath.Join(root, licensedCatalogRel)); err != nil {
				return nil, err
			}
		case !os.IsNotExist(serr):
			return nil, blind("%v — the licensed description catalog could not be read", serr)
		}
	}
	// A stable operation placed above Community is not in the committed stable document.
	// Its row is the only trace this gate has of it (every stable operation is described by
	// a row), so a row whose operation the placement leaves out keeps that operation in the
	// roster instead of reading as an orphan.
	for k := range catalog {
		_, path, _ := strings.Cut(k, " ")
		if _, published := stable[k]; published || strings.HasPrefix(path, betaPathPrefix) || place.community(k) {
			continue
		}
		stable[k] = publishedOp{}
		withheld[k] = true
	}

	m := &model{entries: map[string]entry{}, published: map[string]string{}, withheld: withheld}
	for k, op := range stable {
		m.keys = append(m.keys, k)
		m.published[k] = op.description
	}
	for k, op := range beta {
		m.keys = append(m.keys, k)
		m.published[k] = op.description
	}
	sort.Strings(m.keys)

	used, usedLic := map[string]bool{}, map[string]bool{}
	for _, k := range m.keys {
		t := tierStable
		if strings.HasPrefix(strings.SplitN(k, " ", 2)[1], betaPathPrefix) && !promoted[k] {
			t = tierBeta
		}
		route, isModuleRoute := byKey[k]

		derived, derr := "", error(nil)
		if isModuleRoute {
			derived, derr = deriveFromDoc(route.handlerName, route.doc)
		}

		if row, ok := licCatalog[k]; ok {
			usedLic[k] = true
			if derr == nil && isModuleRoute {
				// The handler documents itself: its doc comment is the description, the row redundant.
				m.redundant = append(m.redundant, rowRef{key: k, line: row.line, handler: route.where(), file: licensedCatalogRel})
				m.entries[k] = entry{description: derived, source: sourceDoc, tier: t}
				continue
			}
			if err := validateDescription(row.description); err != nil {
				m.problems = append(m.problems, problem{
					key: k,
					why: fmt.Sprintf("its row in %s is not publishable: %v", licensedCatalogRel, err),
					fix: fmt.Sprintf("rewrite %s:%d", licensedCatalogRel, row.line),
				})
				continue
			}
			m.entries[k] = entry{description: row.description, source: sourceLicensedCatalog, tier: t}
			continue
		}
		if row, ok := catalog[k]; ok && !(licensed && isModuleRoute && derr == nil) {
			used[k] = true
			if derr == nil && isModuleRoute {
				m.redundant = append(m.redundant, rowRef{key: k, line: row.line, handler: route.where(), file: catalogRel})
				continue
			}
			if err := validateDescription(row.description); err != nil {
				m.problems = append(m.problems, problem{
					key: k,
					why: fmt.Sprintf("its row in %s is not publishable: %v", catalogRel, err),
					fix: fmt.Sprintf("rewrite %s:%d", catalogRel, row.line),
				})
				continue
			}
			m.entries[k] = entry{description: row.description, source: sourceCatalog, tier: t}
			continue
		}

		switch {
		case isModuleRoute && derr == nil:
			m.entries[k] = entry{description: derived, source: sourceDoc, tier: t}
		case isModuleRoute && licensed:
			m.problems = append(m.problems, problem{
				key:        k,
				why:        fmt.Sprintf("in the licensed build, %s cannot be published as written: %v", route.where(), derr),
				fix:        fmt.Sprintf("document the handler so it can be published, or, for a handler the licensed overlay holds, add a row to %s (a row in %s would ship its text in the Community export)", licensedCatalogRel, catalogRel),
				unresolved: route.handler == "",
				route:      route,
				tier:       t,
			})
		case isModuleRoute:
			m.problems = append(m.problems, problem{
				key: k,
				why: fmt.Sprintf("%s cannot be published as written: %v", route.where(), derr),
				fix: fmt.Sprintf("document the handler so it can be published, or add a row to %s", catalogRel),
			})
		default:
			m.problems = append(m.problems, problem{
				key: k,
				why: fmt.Sprintf("it is built by hand in core/api/openapi.go and has no row in %s", catalogRel),
				fix: fmt.Sprintf("add a row to %s: %s<TAB>one sentence", catalogRel, strings.Replace(k, " ", "\t", 1)),
			})
		}
	}

	for k, row := range catalog {
		// Orphans are the Community run's finding: a row the licensed build does not
		// use (a Community-only refusal, a row its handler twin overrides) is not one.
		if !used[k] && !licensed {
			m.orphans = append(m.orphans, rowRef{key: k, line: row.line, file: catalogRel})
		}
	}
	// A licensed-catalog row the licensed build does not publish is the licensed run's orphan.
	for k, row := range licCatalog {
		if !usedLic[k] {
			m.orphans = append(m.orphans, rowRef{key: k, line: row.line, file: licensedCatalogRel})
		}
	}
	sort.Slice(m.orphans, func(i, j int) bool { return m.orphans[i].line < m.orphans[j].line })
	sort.Slice(m.redundant, func(i, j int) bool { return m.redundant[i].line < m.redundant[j].line })
	sort.Slice(m.problems, func(i, j int) bool { return m.problems[i].key < m.problems[j].key })
	return m, nil
}

// oneOperation returns one registration or refuses the first duplicate pair.
// Sorting keeps the refusal deterministic; branch structure never waives it.
func oneOperation(rs []moduleRoute) (rep moduleRoute, failA, failB int, ok bool) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].file != rs[j].file {
			return rs[i].file < rs[j].file
		}
		return rs[i].line < rs[j].line
	})
	if len(rs) > 1 {
		return moduleRoute{}, 0, 1, false
	}
	return rs[0], -1, -1, true
}

// setDifference renders the disagreement between the registered routes and the
// published beta operations, or "" when they are the same set.
func setDifference(routes map[string]moduleRoute, published map[string]publishedOp) string {
	var onlyCode, onlyDoc []string
	for k := range routes {
		if _, ok := published[k]; !ok {
			onlyCode = append(onlyCode, k)
		}
	}
	for k := range published {
		if _, ok := routes[k]; !ok {
			onlyDoc = append(onlyDoc, k)
		}
	}
	if len(onlyCode)+len(onlyDoc) == 0 {
		return ""
	}
	sort.Strings(onlyCode)
	sort.Strings(onlyDoc)
	var b strings.Builder
	block := func(label string, keys []string) {
		if len(keys) == 0 {
			return
		}
		fmt.Fprintf(&b, "  %d %s:\n", len(keys), label)
		for i, k := range keys {
			if i == maxNamed {
				fmt.Fprintf(&b, "    … and %d more\n", len(keys)-maxNamed)
				break
			}
			fmt.Fprintf(&b, "    %s\n", k)
		}
	}
	block("registered by a module and NOT in the document", onlyCode)
	block("in the document and registered by no module", onlyDoc)
	return b.String()
}

// --- the published documents --------------------------------------------------

type publishedOp struct{ description string }

var httpMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true,
	"patch": true, "head": true, "options": true, "trace": true,
}

// readPublishedOps reads one OpenAPI document and returns "<METHOD> <path>" →
// operation. Anything it cannot read is CANNOT LOOK: an unreadable contract is not an
// empty one.
func readPublishedOps(path string) (map[string]publishedOp, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, blind("%v — the published contract could not be read", err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, blind("%s is not a document this gate can read: %v", path, err)
	}
	if doc.Paths == nil {
		return nil, blind("%s has no `paths` object", path)
	}
	out := map[string]publishedOp{}
	for p, item := range doc.Paths {
		for method, rawOp := range item {
			if !httpMethods[strings.ToLower(method)] {
				continue // parameters, summary, $ref and the other path-item fields
			}
			var op struct {
				Description string `json:"description"`
			}
			if err := json.Unmarshal(rawOp, &op); err != nil {
				return nil, blind("%s: %s %s is not an operation object: %v", path, strings.ToUpper(method), p, err)
			}
			out[strings.ToUpper(method)+" "+p] = publishedOp{description: op.Description}
		}
	}
	return out, nil
}

// --- the hand-written catalog -------------------------------------------------

type catalogRow struct {
	description string
	line        int
}

// readCatalog reads the ONE hand-written input: "<METHOD>\t<path>\t<description>".
// A malformed row is a failure, not a skipped line — a row nobody reads is a
// description nobody publishes.
func readCatalog(path string) (map[string]catalogRow, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, blind("%v — the hand-written description catalog could not be read", err)
	}
	out := map[string]catalogRow{}
	for i, line := range strings.Split(string(raw), "\n") {
		n := i + 1
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			return nil, blind("%s:%d has %d tab-separated fields, want 3 (METHOD, path, description)", path, n, len(parts))
		}
		method, p, desc := parts[0], parts[1], parts[2]
		if !httpMethods[strings.ToLower(method)] || method != strings.ToUpper(method) {
			return nil, blind("%s:%d: %q is not an upper-case HTTP method", path, n, method)
		}
		if !strings.HasPrefix(p, "/") {
			return nil, blind("%s:%d: %q is not a path", path, n, p)
		}
		key := method + " " + p
		if prev, dup := out[key]; dup {
			return nil, blind("%s:%d: %s is already described at line %d", path, n, key, prev.line)
		}
		out[key] = catalogRow{description: desc, line: n}
	}
	return out, nil
}

// --- the generated file -------------------------------------------------------

// generatedFile is one of the two tables: the file it is written to, the build constraint
// that compiles it, and which binary it describes. Both declare the same variables, so
// exactly one of them is in any build.
type generatedFile struct {
	rel        string
	constraint string
	describes  string
}

var (
	communityFile = generatedFile{generatedRel, "!enterprise",
		"the Community binary, which the committed documents are dumped from"}
	licensedFile = generatedFile{licensedRel, "enterprise",
		"the licensed (Business/Engineer) binary, which the licensed overlay builds from this tree\n// with -tags enterprise; " + editionPathsRel + " withholds this file from the Community export"}
)

// generatedTable is one file to write with the model it renders.
type generatedTable struct {
	f generatedFile
	m *model
}

func generatedHeader(f generatedFile) string {
	spdx := `// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.`
	if f.constraint == "enterprise" {
		spdx = "// SPDX-FileCopyrightText: 2026 Olivares AI\n// SPDX-License-Identifier: " + "LicenseRef-Olivares-Commercial"
	}
	return "//go:build " + f.constraint + "\n\n" + spdx + `

// Code generated by scripts/openapi-op-descriptions. DO NOT EDIT.
//
// One description per operation published by the two OpenAPI documents of
// ` + f.describes + `,
// keyed by "<METHOD> <spec path>". handlerDocOperationDescriptions separately records which
// descriptions were derived directly from the registered handler's doc comment; every
// other description is a row of scripts/openapi-op-catalog.tsv. Regenerate with:
//
//	bash scripts/check-openapi-op-descriptions.sh --write
//	task openapi:dump && pnpm --dir web run codegen

package api

// operationDescriptions is consulted by applyOperationDescriptions (see
// openapi_descriptions.go), which stamps the description onto every operation of both
// published documents.
var operationDescriptions = map[string]string{
`
}

func renderGenerated(m *model, f generatedFile) string {
	var b strings.Builder
	b.WriteString(generatedHeader(f))
	for _, k := range m.keys {
		e, ok := m.entries[k]
		if !ok {
			continue // an operation with no description; the caller already failed
		}
		fmt.Fprintf(&b, "\t%q: %q,\n", k, e.description)
	}
	b.WriteString("}\n\n")
	b.WriteString("// handlerDocOperationDescriptions is the set whose prose was derived directly\n")
	b.WriteString("// from the registered handler's Go doc comment, rather than supplied by the catalog.\n")
	b.WriteString("var handlerDocOperationDescriptions = map[string]struct{}{\n")
	for _, k := range m.keys {
		e, ok := m.entries[k]
		if !ok || e.source != sourceDoc {
			continue
		}
		fmt.Fprintf(&b, "\t%q: {},\n", k)
	}
	b.WriteString("}\n")
	// gofmt the result HERE rather than trusting the emitter's spacing: gofmt aligns a
	// map literal's values in columns, so an unformatted emission is a file the repo's
	// format gate rejects and, worse, one whose bytes change the first time anybody runs
	// gofmt on it — which would read as drift this gate cannot explain.
	out, err := format.Source([]byte(b.String()))
	if err != nil {
		// Unreachable with %q-quoted keys and values; if it ever happens, the caller
		// compares the unformatted text and reports a difference rather than writing
		// something it could not parse.
		return b.String()
	}
	return string(out)
}

// parseGeneratedKeys reads back the entries of a rendered file so a difference can be
// reported as operations rather than as bytes.
func parseGeneratedKeys(s string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"`) || !strings.HasSuffix(line, `,`) {
			continue
		}
		k, rest, ok := splitQuoted(line)
		if !ok {
			continue
		}
		rest = strings.TrimPrefix(strings.TrimSpace(rest), ":")
		v, _, ok := splitQuoted(strings.TrimSpace(rest))
		if !ok {
			continue
		}
		out[k] = v
	}
	return out
}

// splitQuoted reads one Go-quoted string off the front of s and returns it unquoted
// plus the remainder. It handles the escapes %q emits (\" and \\).
func splitQuoted(s string) (string, string, bool) {
	if len(s) == 0 || s[0] != '"' {
		return "", "", false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 >= len(s) {
				return "", "", false
			}
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
		case '"':
			return b.String(), s[i+1:], true
		default:
			b.WriteByte(s[i])
		}
	}
	return "", "", false
}
