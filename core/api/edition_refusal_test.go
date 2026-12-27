// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
)

// remedyEdition reads the edition a remedy sends a person to: «Available in Olivares AI Business: <url>».
var remedyEdition = regexp.MustCompile(`^Available in Olivares AI (\w+):`)

// TestEveryEditionRefusalNamesItsEdition: one refusal shape. A code that sends a person to an
// edition (its remedy says «Available in Olivares AI Business») carries that edition in the body
// too, whichever of the two builders wrote it, so a client reads `edition` from every refusal and
// never parses a sentence. A code that is no edition refusal carries none.
func TestEveryEditionRefusalNamesItsEdition(t *testing.T) {
	named := 0
	for code, remedy := range errorRemedy {
		want := ""
		if m := remedyEdition.FindStringSubmatch(remedy); m != nil {
			want = strings.ToLower(m[1])
		}
		if got := errorEdition[code]; got != want {
			t.Errorf("errorEdition[%q] = %q, want %q (remedy %q)", code, got, want, remedy)
		}
		if want == "" {
			continue
		}
		named++
		built, _ := ErrorBody(code, "message")["error"].(map[string]string)
		if built["edition"] != want {
			t.Errorf("ErrorBody(%q) carries edition %q, want %q", code, built["edition"], want)
		}
		var typed errorBody
		typed.Error.Code = code
		raw, err := json.Marshal(typed)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Error struct{ Edition string } `json:"error"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil || wire.Error.Edition != want {
			t.Errorf("errorBody{%q} wrote %s, want edition %q", code, raw, want)
		}
	}
	if named < 5 {
		t.Fatalf("only %d codes name an edition; the remedy table was not read", named)
	}
	for code := range errorEdition {
		if _, ok := errorRemedy[code]; !ok {
			t.Errorf("errorEdition lists %q, which has no row in errorRemedy", code)
		}
	}
	if built, _ := ErrorBody("forbidden", "no")["error"].(map[string]string); built["edition"] != "" {
		t.Errorf("a role refusal names edition %q", built["edition"])
	}
}

// TestRefusalSentencesAgree: every placed row refuses with the one sentence of license.PartOf,
// «<Title> is part of Olivares AI <Edition>.», which says «are» for a plural title (its own test
// holds that grammar). It also reads every remedy the engine can answer and every refusal
// sentence of its source: each names its edition in full («Olivares AI Business», never
// «Olivares Business») and names the edition the placement gives.
func TestRefusalSentencesAgree(t *testing.T) {
	checked := 0
	for namespace, spec := range placedModules {
		checked++
		err := EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/"+namespace+"/x")
		var refusal *EditionRequiredError
		if !errors.As(err, &refusal) {
			t.Errorf("%s: POST in Community = %v, want an edition refusal", namespace, err)
			continue
		}
		want := license.PartOf(spec.Title, editionNames[spec.Edition]) + "."
		if refusal.Error() != want {
			t.Errorf("%s: sentence %q, want %q", namespace, refusal.Error(), want)
		}
	}
	for _, row := range placedRoutes {
		checked++
		refusal := EditionRequiredError{Edition: row.edition, title: row.title}
		if want := license.PartOf(row.title, editionNames[row.edition]) + "."; refusal.Error() != want {
			t.Errorf("%s: sentence %q, want %q", row.capability, refusal.Error(), want)
		}
	}
	if checked < 10 {
		t.Fatalf("only %d placed modules were checked", checked)
	}
	t.Run("remedies", checkRemediesNameTheirEditionInFull)
	t.Run("sources", checkRefusalSourcesNameTheirEditionInFull)
}

// bareEdition is an edition named without «AI»: the product is «Olivares AI Business» and
// «Olivares AI Engineer», in full, wherever a person reads it.
var bareEdition = regexp.MustCompile(`Olivares (Community|Engineer|Business|Enterprise)\b`)

// namedEdition reads each edition a sentence names in full.
var namedEdition = regexp.MustCompile(`Olivares AI (Community|Engineer|Business|Enterprise)\b`)

// checkRemediesNameTheirEditionInFull (run by TestRefusalSentencesAgree): every remedy the engine can answer names no edition
// without «AI», and a remedy that sends a person to an edition names the one its code carries in
// `edition` (errorEdition, which TestEveryEditionRefusalNamesItsEdition holds to the
// placement): «Available in Olivares AI <Edition>: <pricing link>». The add-on refusal
// is one of them: no add-on is sold apart from Olivares AI Business.
func checkRemediesNameTheirEditionInFull(t *testing.T) {
	named := 0
	for code, remedy := range errorRemedy {
		if bare := bareEdition.FindString(remedy); bare != "" {
			t.Errorf("remedy of %q says «%s»: write «Olivares AI %s» (%q)", code, bare, strings.TrimPrefix(bare, "Olivares "), remedy)
		}
		edition := errorEdition[code]
		if edition == "" {
			if m := namedEdition.FindString(remedy); m != "" {
				t.Errorf("remedy of %q names «%s», but the code carries no edition", code, m)
			}
			continue
		}
		named++
		want := "Available in Olivares AI " + editionNames[edition] + ": https://olivares.ai/pricing"
		if remedy != want {
			t.Errorf("remedy of %q = %q, want %q", code, remedy, want)
		}
	}
	// Every code that carries an edition has a remedy row (TestEveryEditionRefusalNamesItsEdition),
	// so as many remedies name an edition as errorEdition holds: a count this build computes,
	// which a Community export with fewer withheld codes also meets.
	want := len(errorEdition)
	if named == 0 || named != want {
		t.Fatalf("%d remedies name an edition and errorEdition holds %d such codes; the remedy table was not read", named, want)
	}
}

// refusalSources are the files whose served or printed sentences refuse a capability above the
// running edition by naming the edition, and the lowest edition that holds that capability. The
// refusal that a module answers in a build
// without the Business code is the sentence a person reads; it names its edition in full and it
// is the edition of the row.
var refusalSources = []struct{ file, edition, row string }{
	{"modules/compliance/compliance.go", "Business", "A6 retention, A7 legal hold and erasure"},
	{"modules/compliance/aimspack.go", "Business", "A8 ISO/IEC 42001"},
	{"modules/compliance/depthhandlers.go", "Business", "A8 compliance frameworks"},
	{"modules/compliance/doraincident.go", "Business", "A8 DORA"},
	{"modules/compliance/nis2incident.go", "Business", "A8 NIS 2"},
	{"modules/compliance/oscalprofile.go", "Business", "A8 OSCAL"},
	{"modules/compliance/regpackage.go", "Business", "A8 DORA register"},
	{"modules/governance/emergency_noenterprise.go", "Business", "R22 break-glass"},
	{"modules/governance/policy.go", "Business", "R22 approval policies, R23 grants with an end date"},
	{"modules/recording/edition.go", "Business", "O3 recording of privileged actions"},
	{"modules/sessions/runtime_placement.go", "Business", "FL1 a session on another node"},
	{"modules/sessions/session_credentials.go", "Business", "X9 managed session credentials"},
	{"modules/sessions/edition_steering.go", "Business", "O1 steering another person's session"},
	{"modules/sessions/edition_tool_rings_noenterprise.go", "Business", "FL4 tool version rings"},
	{"modules/sourcescope/profile_assignment.go", "Business", "P12, R25 assigned to departments and groups"},
	{"cmd/olivares/storedrecords.go", "Business", "A6 retention schedules"},
	{"cmd/olivares/cmd_ui_session.go", "Business", "O1 steering another person's session"},
}

// checkRefusalSourcesNameTheirEditionInFull (run by TestRefusalSentencesAgree) reads the source of the engine, its modules and its
// command line: no line names an edition without «AI», and each refusal source of the table
// names, in full, the edition the table gives and no other.
func checkRefusalSourcesNameTheirEditionInFull(t *testing.T) {
	root := filepath.Join("..", "..")
	var walkErr error
	scanned := 0
	for _, dir := range []string{"core", "modules", "cmd"} {
		walkErr = filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "node_modules" || name == "testdata" || name == "dist" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			scanned++
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			for line := 1; sc.Scan(); line++ {
				if m := bareEdition.FindStringSubmatch(sc.Text()); m != nil {
					t.Errorf("%s:%d says «%s»: write «Olivares AI %s»", rel, line, m[0], m[1])
				}
			}
			return sc.Err()
		})
		if walkErr != nil {
			t.Fatal(walkErr)
		}
	}
	if scanned < 200 {
		t.Fatalf("only %d Go files were read; the walk lost the tree", scanned)
	}
	// The Community export withholds whole paid packages, modules/recording among them, and the
	// placement manifest ci/edition-paths.tsv with them. There such a
	// source is absent and its refusal is the module spec row's, which the Community route
	// tests hold. Every development and licensed tree carries the manifest and every source.
	_, manifest := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv"))
	exported := errors.Is(manifest, os.ErrNotExist)
	read := 0
	for _, src := range refusalSources {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src.file)))
		if exported && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Errorf("%s (%s): %v", src.file, src.row, err)
			continue
		}
		read++
		all := namedEdition.FindAllStringSubmatch(string(raw), -1)
		if len(all) == 0 {
			t.Errorf("%s (%s): no sentence names «Olivares AI %s»", src.file, src.row, src.edition)
		}
		for _, m := range all {
			if m[1] != src.edition {
				t.Errorf("%s names «%s», but its capability (%s) is in Olivares AI %s", src.file, m[0], src.row, src.edition)
			}
		}
	}
	if read == 0 {
		t.Fatal("no refusal source was read; the table checks nothing")
	}
}

// TestStoredDataCanBeRemovedBelowItsEdition: what a person stored below the edition that
// authors it stays readable, exportable and removable: GET, HEAD and DELETE answer, POST and
// PUT are refused. A module that stores nothing (reads_below false) refuses them all.
func TestStoredDataCanBeRemovedBelowItsEdition(t *testing.T) {
	refused := func(method, pattern string) bool {
		return EditionRouteRefusal(license.EditionCommunity, method, pattern) != nil
	}
	for method, want := range map[string]bool{
		http.MethodGet: false, http.MethodHead: false, http.MethodDelete: false,
		http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true,
	} {
		if got := refused(method, "/v1/m/knowledge/kbs/{id}"); got != want {
			t.Errorf("%s of a stored knowledge base in Community refused = %v, want %v", method, got, want)
		}
	}
	if !refused(http.MethodGet, "/v1/m/accessmap/graph") {
		t.Error("the access map stores nothing: its page stops, GET included")
	}
	// A stored identity provider can be removed in Community; a new one cannot be written.
	for method, want := range map[string]bool{
		http.MethodGet: false, http.MethodDelete: false, http.MethodPut: true, http.MethodPost: true,
	} {
		if got := refused(method, "/v1/console/sso/idps/{alias}"); got != want {
			t.Errorf("%s of an identity provider in Community refused = %v, want %v", method, got, want)
		}
	}
}

// TestPublishingAPolicyToWorkstationsNamesBusiness: the policy files of this server are Olivares
// AI Engineer's; publishing one to an organization's workstations, and the check-in in which a
// workstation reports it, are Olivares AI Business. Below Business those two writes name it, with
// no license and with an Engineer one, so nobody buys the edition that does not have them. The
// answer is the same for the registered pattern and for the path a build without the module is
// asked with. The module's other writes keep naming Engineer, and its reads stay open.
func TestPublishingAPolicyToWorkstationsNamesBusiness(t *testing.T) {
	const base = "/v1/m/claude-policy/"
	refused := func(edition, path, wantEdition, wantCapability, wantSentence string) {
		t.Helper()
		err := EditionRouteRefusal(edition, http.MethodPost, base+path)
		var placed *EditionRequiredError
		if !errors.As(err, &placed) || placed.Edition != wantEdition || placed.Capability != wantCapability || placed.Error() != wantSentence {
			t.Errorf("POST %s%s at %s = %v; want the refusal of %s: %q", base, path, edition, err, wantCapability, wantSentence)
		}
	}
	served := func(edition, method, path string) {
		t.Helper()
		if err := EditionRouteRefusal(edition, method, base+path); err != nil {
			t.Errorf("%s %s%s at %s = %v; want it served", method, base, path, edition, err)
		}
	}
	for _, path := range []string{"{surface}/publish", "{surface}/checkin", "managed-settings/publish", "managed-instructions@legal/publish", "hooks/checkin"} {
		for _, edition := range []string{license.EditionCommunity, license.EditionEngineer} {
			refused(edition, path, license.EditionBusiness, "ent:fleet-settings", "Workstation policy management is part of Olivares AI Business.")
		}
		served(license.EditionBusiness, http.MethodPost, path)
	}
	for _, path := range []string{"{surface}/validate", "{surface}/dry-run", "{surface}/apply", "managed-settings/apply", "publish", "managed-settings/publish/x"} {
		refused(license.EditionCommunity, path, license.EditionEngineer, "claude-policy", "Policy file management is part of Olivares AI Engineer.")
		served(license.EditionEngineer, http.MethodPost, path)
	}
	for _, path := range []string{"{surface}/versions", "{surface}/artifact", "{surface}/distribution"} {
		served(license.EditionCommunity, http.MethodGet, path)
	}
}

// TestAComputedViewOfAModuleThatReadsBelowClosesBelowItsEdition: the skills module keeps what a
// person stored (its packs, the selection a target resolves to and the assignments) readable and
// removable below Olivares AI Engineer, while its two views computed from other data, the native
// skills a host already has and the skills this binary embeds, store nothing: below Engineer they
// close with the module's own refusal, the one `olivares skills` answers in
// Community. From Engineer up both answer.
func TestAComputedViewOfAModuleThatReadsBelowClosesBelowItsEdition(t *testing.T) {
	module := EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/skills/packs")
	if module == nil {
		t.Fatal("POST /v1/m/skills/packs is served in Community: the skills module is not placed")
	}
	for _, pattern := range []string{"/v1/m/skills/detected", "/v1/m/skills/builtins"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			err := EditionRouteRefusal(license.EditionCommunity, method, pattern)
			var placed *EditionRequiredError
			if !errors.As(err, &placed) || placed.Edition != license.EditionEngineer || placed.Capability != "skills" || err.Error() != module.Error() {
				t.Errorf("%s %s in Community = %v; want the skills module's refusal naming Engineer (%v)", method, pattern, err, module)
			}
			for _, edition := range []string{license.EditionEngineer, license.EditionBusiness, license.EditionEnterprise} {
				if err := EditionRouteRefusal(edition, method, pattern); err != nil {
					t.Errorf("%s %s at %s = %v; want it served", method, pattern, edition, err)
				}
			}
		}
	}
	for _, stored := range []struct{ method, pattern string }{
		{http.MethodGet, "/v1/m/skills/packs"}, {http.MethodGet, "/v1/m/skills/packs/{id}"},
		{http.MethodGet, "/v1/m/skills/packs/{id}/assignments"}, {http.MethodGet, "/v1/m/skills/packs/{id}/diff"},
		{http.MethodGet, "/v1/m/skills/assignments"}, {http.MethodGet, "/v1/m/skills/selection"},
		{http.MethodHead, "/v1/m/skills/packs"}, {http.MethodDelete, "/v1/m/skills/packs/{id}"},
		{http.MethodDelete, "/v1/m/skills/assignments/{id}"},
	} {
		if err := EditionRouteRefusal(license.EditionCommunity, stored.method, stored.pattern); err != nil {
			t.Errorf("%s %s in Community = %v; want it served: what a person stored stays readable and removable", stored.method, stored.pattern, err)
		}
	}
	for _, write := range []struct{ method, pattern string }{
		{http.MethodPost, "/v1/m/skills/packs"}, {http.MethodPost, "/v1/m/skills/assignments"}, {http.MethodPut, "/v1/m/skills/assignments/{id}"},
	} {
		if err := EditionRouteRefusal(license.EditionCommunity, write.method, write.pattern); err == nil {
			t.Errorf("%s %s in Community is served; want the skills module's refusal", write.method, write.pattern)
		}
	}
}

// closedBelow are the paid modules that keep no reads_below, each with its reason. The
// computed views store nothing of their own: each read computes the paid answer from data
// every edition keeps (the ledger, sessions, the inventory), and that data stays readable
// through its own routes. SIEM push mounts no route: reads_below would read nothing and its
// only effect would be that SIEM push could be turned on below Business. Below their edition
// every verb answers 403 edition_required. A module leaves this list only with a decision.
var closedBelow = map[string]string{
	"accessmap":     "the access map computes who reaches what from the inventory and the observed edges",
	"adoption":      "Claude adoption computes usage per person and department from the sessions",
	"observability": "local tracing groups the audit ledger by trace and persists nothing",
	"siemforward":   "SIEM push mounts no route, so reads_below reads nothing and only lets it be turned on",
}

// TestEveryPaidModuleKeepsStoredDataReadableBelowItsEdition: when a license lapses, or holds
// an edition below a module's, what the module stored stays readable and exportable and
// nothing new is authored (decided 2026-11-15). The
// modules are read from modules.json, never listed here, so a paid module added later is
// held too. Every paid row that stores data keeps reads_below; a row of closedBelow keeps
// none. A row with a title is placed by the route gate:
// at every edition below its own, GET and HEAD answer (a list and one stored record),
// DELETE removes what is stored, and POST, PUT and PATCH
// answer 403 edition_required naming the module's edition and its namespace. A row without a
// title keeps the refusal its module answers itself, and its reads_below
// lets an administrator turn it on to read what it holds (moduleAboveEdition).
func TestEveryPaidModuleKeepsStoredDataReadableBelowItsEdition(t *testing.T) {
	below := map[string][]string{
		license.EditionEngineer: {license.EditionCommunity},
		license.EditionBusiness: {license.EditionCommunity, license.EditionEngineer},
	}
	paid := 0
	for _, spec := range modulespec.All() {
		if spec.Edition == license.EditionCommunity {
			continue
		}
		paid++
		if reason, closed := closedBelow[spec.Namespace]; closed {
			if spec.ReadsBelow {
				t.Errorf("module %s reads below %s, but it stays closed below its edition: %s", spec.Namespace, spec.Edition, reason)
			}
			continue
		}
		if !spec.ReadsBelow {
			t.Errorf("module %s (%s) has no reads_below in core/modulespec/modules.json: below its edition its stored data stops being readable", spec.Namespace, spec.Edition)
		}
		if spec.Title == "" {
			continue
		}
		base := "/v1/m/" + spec.Namespace
		reads := []string{base + "/stored", base + "/stored/{id}"}
		for _, edition := range below[spec.Edition] {
			for _, pattern := range reads {
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					if err := EditionRouteRefusal(edition, method, pattern); err != nil {
						t.Errorf("%s %s at %s = %v; want it served: stored data stays readable below %s", method, pattern, edition, err, spec.Edition)
					}
				}
			}
			if err := EditionRouteRefusal(edition, http.MethodDelete, base+"/stored/{id}"); err != nil {
				t.Errorf("DELETE %s/stored/{id} at %s = %v; want it served: stored data stays removable", base, edition, err)
			}
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
				err := EditionRouteRefusal(edition, method, base+"/stored")
				var placed *EditionRequiredError
				if !errors.As(err, &placed) || placed.Edition != spec.Edition || placed.Capability != spec.Namespace {
					t.Errorf("%s %s/stored at %s = %v; want 403 edition_required naming %s, capability %s", method, base, edition, err, spec.Edition, spec.Namespace)
				}
			}
		}
	}
	if paid == 0 {
		t.Fatal("modules.json has no paid module: the walk read nothing")
	}
	for namespace := range closedBelow {
		if _, ok := placedModules[namespace]; !ok {
			t.Errorf("closedBelow names %q, which modules.json does not place", namespace)
		}
	}
}

// A build that registers no route of a placed path answers it from the placement
// (editionRoutes), and a trailing slash names the same route: POST
// /v1/m/sourcescope/bindings/ meets the refusal of the shape it asks, as POST
// /v1/m/sourcescope/bindings does, never the bare placement or the handler behind it.
func TestAnUnroutedPlacedPathWithATrailingSlashNamesTheRequestedShape(t *testing.T) {
	s := &Server{mux: chi.NewRouter(), editionRouteGate: func(method, pattern string) error {
		return EditionRouteRefusal(license.EditionCommunity, method, pattern)
	}}
	handler := s.editionRoutes(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("served a route this build does not register") }))
	for _, c := range []struct{ path, body, code, edition, rows string }{
		{"/v1/m/sourcescope/bindings/", `{"source_type":"instructions","scope_tree":"user_group"}`, "edition_required", "business", "R25 + I8"},
		{"/v1/m/sourcescope/bindings/", `{"source_type":"mcp","scope_tree":"workspace","scope_ref":"same"}`, "edition_required", "business", "P6 + T7/I8"},
		{"/v1/m/sourcescope/bindings/", "{}", "edition_required", "engineer", "P6"},
		{"/v1/m/sourcescope/bindings/", `{"unknown_field":true}`, "forbidden", "", "P6"},
		{"/v1/m/sourcescope/bindings", `{"source_type":"instructions","scope_tree":"user_group"}`, "edition_required", "business", "R25 + I8"},
	} {
		r := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body))
		r = r.WithContext(withPrincipal(r.Context(), auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var got struct {
			Error struct{ Code, Edition string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("placement %s, POST %s %s: %v (%d %s)", c.rows, c.path, c.body, err, w.Code, w.Body.String())
		}
		if w.Code != http.StatusForbidden || got.Error.Code != c.code || got.Error.Edition != c.edition {
			t.Errorf("placement %s, POST %s %s = %d %s, want 403 %s %q", c.rows, c.path, c.body, w.Code, w.Body.String(), c.code, c.edition)
		}
	}
}

// The placeholder of a withheld module refuses the same shape as a mounted
// module. An adjacent unknown path keeps the namespace's ordinary P6 refusal.
func TestWithheldBindingNamespaceNamesTheRequestedShape(t *testing.T) {
	s := &Server{editionRouteGate: func(string, string) error {
		return NewEditionRequired(license.EditionEngineer, "sourcescope", "Source bindings")
	}}
	handler := s.editionNamespace("sourcescope", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("called a withheld handler") }))
	for _, c := range []struct{ path, body, edition, message, rows string }{
		{"/v1/m/sourcescope/bindings", `{"source_type":"instructions","scope_tree":"user_group"}`, "business", "Assigning instructions to a directory group is part of Olivares AI Business.", "R25 + I8"},
		// This server has no store. A build without the department service
		// must give the ambiguous answer without looking up even the workspace.
		{"/v1/m/sourcescope/bindings", `{"source_type":"mcp","scope_tree":"workspace","scope_ref":"same"}`, "business", "Assigning an MCP server to a workspace whose department status is unknown is part of Olivares AI Business.", "P6 + T7/I8"},
		{"/v1/m/sourcescope/bindings", "{}", "engineer", "Source bindings are part of Olivares AI Engineer.", "P6"},
		{"/v1/m/sourcescope/bindings-extra", "{}", "engineer", "Source bindings are part of Olivares AI Engineer.", "P6"},
	} {
		r := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body))
		r = r.WithContext(withPrincipal(r.Context(), auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var got struct {
			Error struct{ Code, Edition, Message string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != 403 || got.Error.Code != "edition_required" || got.Error.Edition != c.edition || got.Error.Message != c.message {
			t.Errorf("placement %s, %s: got %d %s", c.rows, c.path, w.Code, w.Body.String())
		}
	}
}
