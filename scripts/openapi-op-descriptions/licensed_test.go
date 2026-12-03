// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The licensed binary used to take the Community table, so an operation the export
// withholds read as Community's refusal there (a twin) or had no description at all (a
// module only the enterprise wiring links). Measured 2026-11-14.

// paidModule is a module the Community binary does not link: only the enterprise wiring
// imports it, the way cmd/olivares wires the withheld modules.
const paidModule = `package paid

const Namespace = "paid"

type Module struct{}

func (m *Module) APINamespace() string { return Namespace }

func (m *Module) APIRoutes(reg RouteRegistrar) {
	reg.Handle("GET", "/reports", "paid:report:read", m.handleListReports)
}

// handleListReports lists the paid reports of the tenant, newest first.
func (m *Module) handleListReports(w, r, mc int) {}
`

const (
	communityExtra = "Answers 501 in Community."
	licensedExtra  = "Returns the extra demo thing of the Business edition."
	paidReports    = "Lists the paid reports of the tenant, newest first."
)

// writeLicensedFixture is the dev tree in miniature: the demo module with an edition
// twin, a paid module linked only from the enterprise wiring, and the edition manifest
// that marks a tree carrying the withheld sources.
func writeLicensedFixture(t *testing.T, root string) {
	t.Helper()
	writeTwins(t, root)
	if err := writeFiles(root, map[string]string{
		"go.mod":                          "module fixture\n\ngo 1.26.9\n",
		"cmd/olivares/main.go":            "package main\n\nimport _ \"fixture/modules/demo\"\n",
		"cmd/olivares/wire_enterprise.go": "//go:build enterprise\n\npackage main\n\nimport _ \"fixture/modules/paid\"\n",
		"modules/paid/paid.go":            paidModule,
		editionPathsRel:                   "pattern\tedition\trows\tnote\n",
		"web/openapi/openapi.beta.json":   `{"paths":{"/v1/m/demo/things":{"get":{},"post":{}},"/v1/m/demo/things/{id}":{"get":{}},"/v1/m/demo/extra":{"get":{}}}}`,
	}); err != nil {
		t.Fatal(err)
	}
}

// regenerate runs -write and stamps the committed documents with the Community table,
// as `task openapi:dump` does after it.
func regenerate(t *testing.T, root string) {
	t.Helper()
	if rc, errw := runGate(root, true); rc != exitClean {
		t.Fatalf("-write = %d, want 0:\n%s", rc, errw)
	}
	m, err := compose(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{stableSpecRel, betaSpecRel} {
		if err := stampSpec(filepath.Join(root, rel), m); err != nil {
			t.Fatal(err)
		}
	}
}

func runGate(root string, write bool) (int, string) {
	var out, errw bytes.Buffer
	rc := run(root, write, false, &out, &errw)
	return rc, out.String() + errw.String()
}

func readTable(t *testing.T, root, rel string) (string, map[string]string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), parseGeneratedKeys(string(raw))
}

func TestEachBuildDescribesTheOperationAsItServesIt(t *testing.T) {
	root := t.TempDir()
	writeLicensedFixture(t, root)
	regenerate(t, root)

	community, c := readTable(t, root, generatedRel)
	licensed, l := readTable(t, root, licensedRel)
	if !strings.HasPrefix(community, "//go:build !enterprise\n\n") {
		t.Errorf("%s does not open with the Community build constraint:\n%.80s", generatedRel, community)
	}
	if !strings.HasPrefix(licensed, "//go:build enterprise\n\n") {
		t.Errorf("%s does not open with the enterprise build constraint:\n%.80s", licensedRel, licensed)
	}
	commercialID := "LicenseRef-" + "Olivares-Commercial"
	if !strings.Contains(licensed, commercialID) {
		t.Errorf("%s does not declare the commercial licence", licensedRel)
	}
	if strings.Contains(community, commercialID) {
		t.Errorf("%s must not declare the commercial licence", generatedRel)
	}

	// A twin: Community describes its refusal, the licensed build the handler it mounts.
	if got := c["GET /v1/m/demo/extra"]; got != communityExtra {
		t.Errorf("Community GET /v1/m/demo/extra = %q, want the refusal %q", got, communityExtra)
	}
	if got := l["GET /v1/m/demo/extra"]; got != licensedExtra {
		t.Errorf("licensed GET /v1/m/demo/extra = %q, want %q", got, licensedExtra)
	}
	// A withheld module: nothing in Community, its handler's prose in the licensed build.
	if got, ok := c["GET /v1/m/paid/reports"]; ok {
		t.Errorf("Community table describes the withheld GET /v1/m/paid/reports: %q", got)
	}
	if strings.Contains(community, paidReports) {
		t.Errorf("the withheld module's prose is in %s, which ships in the Community export", generatedRel)
	}
	if got := l["GET /v1/m/paid/reports"]; got != paidReports {
		t.Errorf("licensed GET /v1/m/paid/reports = %q, want %q", got, paidReports)
	}
	// Everything else is described the same in both.
	for k, v := range c {
		if k != "GET /v1/m/demo/extra" && l[k] != v {
			t.Errorf("licensed %s = %q, want the Community %q", k, l[k], v)
		}
	}
	if !regexp.MustCompile(`\n\t"GET /v1/m/paid/reports":\s+\{\},\n`).MatchString(licensed) {
		t.Errorf("the withheld module's description is not marked as handler prose in %s", licensedRel)
	}

	if rc, errw := runGate(root, false); rc != exitClean {
		t.Fatalf("check after -write = %d, want 0:\n%s", rc, errw)
	}
}

func TestTheLicensedTableIsChecked(t *testing.T) {
	for _, c := range []struct {
		name   string
		tamper func(root string) error
	}{
		{"edited", func(root string) error {
			return swap(root, licensedRel, paidReports, "Lists reports.")
		}},
		{"missing", func(root string) error { return os.Remove(filepath.Join(root, licensedRel)) }},
		{"stale after the paid handler changed", func(root string) error {
			return swap(root, "modules/paid/paid.go", "newest first", "oldest first")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeLicensedFixture(t, root)
			regenerate(t, root)
			if err := c.tamper(root); err != nil {
				t.Fatal(err)
			}
			rc, errw := runGate(root, false)
			if rc != exitDrift || !strings.Contains(errw, licensedRel) {
				t.Errorf("check = %d, want %d naming %s:\n%s", rc, exitDrift, licensedRel, errw)
			}
		})
	}
}

// An undocumented paid handler cannot borrow a catalog row: the catalog ships in the
// Community export. -write refuses and names the handler.
func TestAnUndocumentedPaidHandlerRefusesTheWrite(t *testing.T) {
	root := t.TempDir()
	writeLicensedFixture(t, root)
	if err := swap(root, "modules/paid/paid.go", "// handleListReports lists the paid reports of the tenant, newest first.\n", ""); err != nil {
		t.Fatal(err)
	}
	rc, errw := runGate(root, true)
	if rc != exitDrift || !strings.Contains(errw, "GET /v1/m/paid/reports") || !strings.Contains(errw, licensedRel) {
		t.Errorf("-write = %d, want %d naming GET /v1/m/paid/reports in %s:\n%s", rc, exitDrift, licensedRel, errw)
	}
	if _, err := os.Stat(filepath.Join(root, licensedRel)); err == nil {
		t.Errorf("-write wrote %s although an operation had no description", licensedRel)
	}
}

// An operation whose licensed handler a licensed overlay declares is one this
// tree holds no licensed prose for: it keeps the Community description, as before.
func TestAnOverlayServedOperationKeepsTheCommunityDescription(t *testing.T) {
	root := t.TempDir()
	writeLicensedFixture(t, root)
	if err := os.Remove(filepath.Join(root, "modules/demo/extra_enterprise.go")); err != nil {
		t.Fatal(err)
	}
	regenerate(t, root)
	_, l := readTable(t, root, licensedRel)
	if got := l["GET /v1/m/demo/extra"]; got != communityExtra {
		t.Errorf("licensed GET /v1/m/demo/extra = %q, want the Community %q", got, communityExtra)
	}
}

// The Community export withholds the manifest, the paid sources and the licensed table
// together; there only the Community table is written and checked.
func TestTheCommunityExportHasOnlyTheCommunityTable(t *testing.T) {
	root := t.TempDir()
	writeLicensedFixture(t, root)
	for _, rel := range []string{editionPathsRel, "modules/paid/paid.go", "modules/demo/extra_enterprise.go", "cmd/olivares/wire_enterprise.go"} {
		if err := os.Remove(filepath.Join(root, rel)); err != nil {
			t.Fatal(err)
		}
	}
	regenerate(t, root)
	if _, err := os.Stat(filepath.Join(root, licensedRel)); !os.IsNotExist(err) {
		t.Errorf("%s was written in an export tree (stat: %v)", licensedRel, err)
	}
	if rc, errw := runGate(root, false); rc != exitClean {
		t.Errorf("check = %d, want 0:\n%s", rc, errw)
	}
}

// The real tree: every operation the Community document does not publish is described in
// the licensed table by its handler, or, for a handler the licensed overlay holds, by the
// licensed catalog the export withholds; never by a row of the Community catalog.
func TestTheLicensedTableDescribesTheWithheldOperations(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// The Community export withholds the manifest and the paid sources this reads.
	if _, err := os.Stat(filepath.Join(root, editionPathsRel)); os.IsNotExist(err) {
		t.Skip("an export tree: the paid sources are withheld, so there is no licensed table to read")
	}
	c, err := compose(root)
	if err != nil {
		t.Fatal(err)
	}
	l, err := composeLicensed(root, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range l.problems {
		t.Errorf("licensed %s — %s", p.key, p.why)
	}
	withheld := 0
	for _, k := range l.keys {
		if _, ok := c.entries[k]; ok {
			continue
		}
		withheld++
		if e := l.entries[k]; (e.source != sourceDoc && e.source != sourceLicensedCatalog) || e.description == "" {
			t.Errorf("licensed-only %s is described by %q (%q), want its handler's doc comment or a row of %s", k, e.source, e.description, licensedCatalogRel)
		}
	}
	if withheld == 0 {
		t.Error("no operation is licensed-only; the walk did not read the enterprise wiring")
	}
	// One of the operations the export withholds (the health module).
	if got := l.entries["POST /v1/m/health/incidents/{id}/resolve"].description; got == "" {
		t.Error("the licensed table does not describe POST /v1/m/health/incidents/{id}/resolve")
	}
}

// standInModule is a module the Community export withholds whole whose licensed handler a
// licensed overlay declares: this tree registers the route in a shared file and holds only
// the `!enterprise` stand-in of the handler (modules/compliance views_noenterprise.go).
const standInModule = `package views

const Namespace = "views"

type Module struct{}

func (m *Module) APINamespace() string { return Namespace }

func (m *Module) APIRoutes(reg RouteRegistrar) {
	reg.Handle("GET", "/calendar", "views:calendar:read", m.handleCalendar)
}
`

const (
	standInFile = "modules/views/views_noenterprise.go"
	standInDoc  = "Returns the regulatory calendar and the watchlist of the tenant."
)

// writeStandInFixture adds the withheld module to the licensed fixture: linked only from
// the enterprise wiring, its handler's licensed body in no file of this tree, and its
// stand-in documented. placed decides whether the edition manifest withholds the module.
func writeStandInFixture(t *testing.T, root string, placed bool) {
	t.Helper()
	writeLicensedFixture(t, root)
	manifest := "pattern\tedition\trows\tnote\n"
	if placed {
		manifest += "modules/views/\tbusiness\tA6\tThe withheld views\n"
	}
	if err := writeFiles(root, map[string]string{
		"cmd/olivares/wire_enterprise.go": "//go:build enterprise\n\npackage main\n\nimport (\n\t_ \"fixture/modules/paid\"\n\t_ \"fixture/modules/views\"\n)\n",
		"modules/views/views.go":          standInModule,
		standInFile: "//go:build !enterprise\n\npackage views\n\n" +
			"// handleCalendar returns the regulatory calendar and the watchlist of the tenant.\n" +
			"func (m *Module) handleCalendar(w, r, mc int) {}\n",
		editionPathsRel: manifest,
	}); err != nil {
		t.Fatal(err)
	}
}

// A module the export withholds whole has no Community description to inherit, and its
// licensed handler is the overlay's: the licensed table takes the doc comment of the
// `!enterprise` stand-in, which never ships, so no catalog row (which would) is needed.
func TestAWithheldStandInDescribesTheOverlayServedOperation(t *testing.T) {
	root := t.TempDir()
	writeStandInFixture(t, root, true)
	regenerate(t, root)
	community, c := readTable(t, root, generatedRel)
	_, l := readTable(t, root, licensedRel)
	if got := l["GET /v1/m/views/calendar"]; got != standInDoc {
		t.Errorf("licensed GET /v1/m/views/calendar = %q, want the stand-in's %q", got, standInDoc)
	}
	if _, ok := c["GET /v1/m/views/calendar"]; ok || strings.Contains(community, standInDoc) {
		t.Errorf("the withheld stand-in's prose is in %s, which ships in the Community export", generatedRel)
	}
	if rc, errw := runGate(root, false); rc != exitClean {
		t.Fatalf("check after -write = %d, want 0:\n%s", rc, errw)
	}
}

// A stand-in in a file the export carries does not lend its prose to the licensed table:
// the operation stays undescribed and -write refuses, naming it.
func TestAShippedStandInDoesNotDescribeTheLicensedOperation(t *testing.T) {
	root := t.TempDir()
	writeStandInFixture(t, root, false)
	rc, errw := runGate(root, true)
	if rc != exitDrift || !strings.Contains(errw, "GET /v1/m/views/calendar") || !strings.Contains(errw, licensedRel) {
		t.Errorf("-write = %d, want %d naming GET /v1/m/views/calendar in %s:\n%s", rc, exitDrift, licensedRel, errw)
	}
}

// overlayModule is a withheld module whose licensed handler is the licensed overlay's: this
// tree registers the route and carries only the Community stand-in, which the licensed build
// does not compile.
const overlayModule = `package overlay

const Namespace = "overlay"

type Module struct{}

func (m *Module) APINamespace() string { return Namespace }

func (m *Module) APIRoutes(reg RouteRegistrar) {
	reg.Handle("GET", "/plans", "overlay:plan:read", m.handleListPlans)
}
`

const overlayPlans = "Lists the overlay plans of the tenant."

func writeOverlayFixture(t *testing.T, root, licensedCatalog string) {
	t.Helper()
	writeLicensedFixture(t, root)
	files := map[string]string{
		"cmd/olivares/wire_enterprise.go":         "//go:build enterprise\n\npackage main\n\nimport (\n\t_ \"fixture/modules/overlay\"\n\t_ \"fixture/modules/paid\"\n)\n",
		"modules/overlay/overlay.go":              overlayModule,
		"modules/overlay/overlay_noenterprise.go": "//go:build !enterprise\n\npackage overlay\n\n// handleListPlans answers 501 in Community.\nfunc (m *Module) handleListPlans(w, r, mc int) {}\n",
	}
	if licensedCatalog != "" {
		files[licensedCatalogRel] = licensedCatalog
	}
	if err := writeFiles(root, files); err != nil {
		t.Fatal(err)
	}
}

// A handler the licensed overlay holds is described by the licensed catalog, which the
// Community export withholds; neither the Community catalog nor the Community table carries it.
func TestTheLicensedCatalogDescribesAnOverlayHandler(t *testing.T) {
	root := t.TempDir()
	writeOverlayFixture(t, root, "# licensed\nGET\t/v1/m/overlay/plans\t"+overlayPlans+"\n")
	regenerate(t, root)
	if rc, out := runGate(root, false); rc != exitClean {
		t.Fatalf("check = %d, want 0:\n%s", rc, out)
	}
	community, c := readTable(t, root, generatedRel)
	_, l := readTable(t, root, licensedRel)
	if got := l["GET /v1/m/overlay/plans"]; got != overlayPlans {
		t.Errorf("licensed GET /v1/m/overlay/plans = %q, want the licensed catalog's %q", got, overlayPlans)
	}
	if _, ok := c["GET /v1/m/overlay/plans"]; ok || strings.Contains(community, overlayPlans) {
		t.Errorf("the licensed catalog's prose reached %s, which ships in the Community export", generatedRel)
	}
	catalog, err := os.ReadFile(filepath.Join(root, catalogRel))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(catalog), overlayPlans) {
		t.Errorf("%s carries the licensed catalog's prose", catalogRel)
	}
}

// A licensed-catalog row whose operation the licensed build does not publish is red.
func TestALicensedCatalogRowWithNoOperationIsRed(t *testing.T) {
	root := t.TempDir()
	writeOverlayFixture(t, root, "GET\t/v1/m/overlay/plans\t"+overlayPlans+"\nGET\t/v1/m/overlay/gone\tDescribes nothing that exists.\n")
	regenerate(t, root)
	rc, out := runGate(root, false)
	if rc != exitDrift || !strings.Contains(out, "GET /v1/m/overlay/gone ("+licensedCatalogRel+":2)") {
		t.Fatalf("check = %d, want 1 naming the orphan row of %s:\n%s", rc, licensedCatalogRel, out)
	}
}
