// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

// errorRemedy is the Community code table: an enterprise build overlays more handlers,
// and their codes, into core/ and modules/.

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/modulespec"
)

type remedyEnvelope struct {
	Error struct {
		Code    string  `json:"code"`
		Message string  `json:"message"`
		Remedy  *string `json:"remedy"`
	} `json:"error"`
}

func writeErrorEnvelope(t *testing.T, err error) (int, remedyEnvelope) {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), err)
	var env remedyEnvelope
	if jerr := json.Unmarshal(rec.Body.Bytes(), &env); jerr != nil {
		t.Fatalf("error body is not JSON (%v): %s", jerr, rec.Body.String())
	}
	return rec.Code, env
}

func errorBodyEnvelope(t *testing.T, code, message string) remedyEnvelope {
	t.Helper()
	raw, err := json.Marshal(ErrorBody(code, message))
	if err != nil {
		t.Fatal(err)
	}
	var env remedyEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env
}

// A Business route asked of a Community build, and a refused step-up, keep their
// status, code and message and add the one next step: the edition and where to get
// it, and the factor to enroll.
func TestErrorRemedyNamesTheNextStep(t *testing.T) {
	const msg = "Session recording requires Olivares AI Business."
	env := errorBodyEnvelope(t, "business_required", msg)
	if env.Error.Code != "business_required" || env.Error.Message != msg {
		t.Fatalf("code or message changed: %+v", env.Error)
	}
	if env.Error.Remedy == nil || !strings.Contains(*env.Error.Remedy, "Olivares AI Business") ||
		!strings.Contains(*env.Error.Remedy, "https://olivares.ai/pricing") {
		t.Errorf("business_required remedy = %v, want the edition and the pricing link", env.Error.Remedy)
	}

	status, env := writeErrorEnvelope(t, auth.ErrStepUpRequired)
	if status != http.StatusForbidden || env.Error.Code != "step_up_required" || env.Error.Message != auth.ErrStepUpRequired.Error() {
		t.Fatalf("step-up refusal changed: %d %+v", status, env.Error)
	}
	if env.Error.Remedy == nil || !strings.Contains(*env.Error.Remedy, "passkey") {
		t.Errorf("step_up_required remedy = %v, want the factor to enroll", env.Error.Remedy)
	}

	text := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	// One code, two causes: the remedy must hold for an account that has no
	// authenticator yet, not only for one that must enter its code.
	if _, env := writeErrorEnvelope(t, auth.ErrTOTPEnrolmentRequired); env.Error.Code != "totp_required" ||
		env.Error.Remedy == nil || !strings.Contains(*env.Error.Remedy, "set it up") {
		t.Errorf("totp_required (enrolment) remedy = %q, want the setup step too", text(env.Error.Remedy))
	}
	// The engine reads its license from --license, OLIVARES_LICENSE_PATH and OLIVARES_LICENSE.
	if env := errorBodyEnvelope(t, "license_managed_externally", "x"); env.Error.Remedy == nil ||
		!strings.Contains(*env.Error.Remedy, "OLIVARES_LICENSE_PATH") {
		t.Errorf("license_managed_externally remedy = %q, want every place the license is set", text(env.Error.Remedy))
	}
}

// The remedy is fixed text chosen by the code alone. A refusal whose own text carries
// a secret, a path, a host name or identifiers puts none of it in error.remedy; a code
// with nothing to do next, or an unknown one, carries no remedy at all.
// Olivares AI Business includes its four families and none of them is sold separately. The
// add-on refusal sent a person to «Add this add-on to your license»,
// which offers something nobody can buy; its next step is Olivares AI Business, the edition its
// body names, in the words the Business refusal already uses.
func TestTheAddOnRefusalSendsAPersonToOlivaresAIBusiness(t *testing.T) {
	remedy := errorRemedy["addon_requires_license"]
	if remedy != errorRemedy["business_required"] || !strings.Contains(remedy, "Olivares AI Business") || strings.Contains(strings.ToLower(remedy), "add-on") {
		t.Fatalf("addon_requires_license remedy = %q; want the Business refusal's next step, naming Olivares AI Business and no add-on", remedy)
	}
	if errorEdition["addon_requires_license"] != license.EditionBusiness {
		t.Fatalf("addon_requires_license edition = %q; want business", errorEdition["addon_requires_license"])
	}
}

func TestErrorRemedyIsFixedTextChosenByCodeOnly(t *testing.T) {
	sensitive := []string{
		"olst_" + strings.Repeat("x", 24), "/var/lib/olivares/tls.key", "db.internal.example",
		"tenant 0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b", "session 0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5c",
	}
	leaky := fmt.Errorf("%w: %s", auth.ErrStepUpRequired, strings.Join(sensitive, " "))

	_, clean := writeErrorEnvelope(t, auth.ErrStepUpRequired)
	_, env := writeErrorEnvelope(t, leaky)
	if clean.Error.Remedy == nil || env.Error.Remedy == nil || *env.Error.Remedy != *clean.Error.Remedy {
		t.Fatalf("remedy = %v, want the same text as the plain refusal's %v", env.Error.Remedy, clean.Error.Remedy)
	}
	plain := errorBodyEnvelope(t, "business_required", "This capability requires Olivares AI Business.")
	body := errorBodyEnvelope(t, "business_required", strings.Join(sensitive, " "))
	if plain.Error.Remedy == nil || body.Error.Remedy == nil || *body.Error.Remedy != *plain.Error.Remedy {
		t.Fatalf("remedy = %v, want the same text as the plain refusal's %v", body.Error.Remedy, plain.Error.Remedy)
	}
	for _, s := range sensitive {
		for _, r := range []*string{env.Error.Remedy, body.Error.Remedy} {
			if strings.Contains(*r, s) {
				t.Errorf("remedy %q carries %q from the failure", *r, s)
			}
		}
	}

	if _, env := writeErrorEnvelope(t, fmt.Errorf("broken: %s", sensitive[1])); env.Error.Code != "internal" || env.Error.Remedy != nil {
		t.Errorf("an internal error carries a remedy: %+v", env.Error)
	}
	if env := errorBodyEnvelope(t, "no_such_code", "x"); env.Error.Remedy != nil {
		t.Errorf("an unknown code carries a remedy: %+v", env.Error)
	}
}

// TestEveryErrorCodeIsInTheRemedyTable reads core/, modules/ and cmd/olivares/internal
// (the trees that serve the REST API) and collects every literal error code that can
// reach {"error":{"code":…}}: the answers of statusFor and statusForRequest (statusFor
// forwards to it); the code argument of ErrorBody and
// of every function that passes its own `code string` parameter on to an envelope
// (found to a fixpoint); a hand-built "error" map; an X.Error.Code assignment; and the
// typed carriers below. A package constant naming the code counts as the literal. The
// table must hold exactly those codes: a new code fails until it has a row, and a row
// no handler returns fails until it is removed. The sessions work plane answers its own
// structured result (verdict, code, evidence_ref; docs/api-errors.md) and is not read.
func TestEveryErrorCodeIsInTheRemedyTable(t *testing.T) {
	found := errorCodeCensus(t, filepath.Join("..", ".."))
	for code, at := range found {
		if _, ok := errorRemedy[code]; !ok {
			t.Errorf("%s returns error code %q, which is not in errorRemedy (core/api/errorremedy.go)", at, code)
		}
	}
	for code := range errorRemedy {
		if _, ok := found[code]; !ok {
			t.Errorf("errorRemedy lists %q, which no handler returns: remove its row", code)
		}
	}
}

// TestEveryRemedyRowShipsWithAHandler is the remedy table as the Community export carries
// it, read in the development tree: a row declared in a file the export ships must name a code
// that a handler the export ships returns. A row whose only handler is placed above Community
// (ci/edition-paths.tsv) belongs in a file placed with that handler, so the export withholds
// both; otherwise the exported tree's TestEveryErrorCodeIsInTheRemedyTable finds the row with no
// handler. The selection is the exporter's own (scripts/export-public.sh --manifest). In the
// exported tree every file is shipped, and the test is TestEveryErrorCodeIsInTheRemedyTable's.
func TestEveryRemedyRowShipsWithAHandler(t *testing.T) {
	root := filepath.Join("..", "..")
	ships, _ := exportSelection(t, root)
	found := errorCodeCensusOf(t, root, ships)
	for code, at := range remedyRowsDeclaredIn(t, root, ships) {
		if _, ok := found[code]; !ok {
			t.Errorf("%s declares the remedy row %q, which only a handler the Community export withholds returns: declare it in a file placed with that handler", at, code)
		}
	}
}

// exportSelection is the Community export's selection of files, as scripts/export-public.sh
// --manifest prints it, and whether this is the exported tree. The export withholds
// ci/edition-paths.tsv, so its absence is the export, which ships every file it holds.
func exportSelection(t *testing.T, root string) (ships func(string) bool, exported bool) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv")); err != nil {
		return func(string) bool { return true }, true
	}
	cmd := exec.Command("bash", filepath.Join("scripts", "export-public.sh"), "--manifest")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the export's selection (scripts/export-public.sh --manifest) failed: %v\n%s", err, stderr.String())
	}
	shipped := map[string]bool{}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if line != "" {
			shipped[line] = true
		}
	}
	if len(shipped) < 1000 {
		t.Fatalf("scripts/export-public.sh --manifest printed %d paths: that is not the export's selection", len(shipped))
	}
	return func(p string) bool { return shipped[p] }, false
}

// exportedWithheldRemedyRows is the number of remedy rows the Community export withholds with
// their handlers (rows declared in core/api files placed above Community): the docs pages
// list every code of every edition, so the exported tree finds exactly these many rows in them
// that its own table does not hold. The development tree computes the number from the export's
// selection and fails when it changes.
const exportedWithheldRemedyRows = 30

// remedyRowsDeclaredIn reads the core/api files keep admits for the rows of errorRemedy: the
// keys of its map literal and every errorRemedy["code"] = … assignment, each with its file.
func remedyRowsDeclaredIn(t *testing.T, root string, keep func(string) bool) map[string]string {
	t.Helper()
	rows := map[string]string{}
	paths, err := filepath.Glob(filepath.Join(root, "core", "api", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if strings.HasSuffix(p, "_test.go") || !keep(rel) {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		key := func(e ast.Expr) {
			if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
				if code, err := strconv.Unquote(b.Value); err == nil {
					rows[code] = rel
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for i, name := range n.Names {
					if name.Name != "errorRemedy" || i >= len(n.Values) {
						continue
					}
					if lit, ok := n.Values[i].(*ast.CompositeLit); ok {
						for _, el := range lit.Elts {
							if kv, ok := el.(*ast.KeyValueExpr); ok {
								key(kv.Key)
							}
						}
					}
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if ix, ok := lhs.(*ast.IndexExpr); ok {
						if id, ok := ix.X.(*ast.Ident); ok && id.Name == "errorRemedy" {
							key(ix.Index)
						}
					}
				}
			}
			return true
		})
	}
	if len(rows) == 0 {
		t.Fatal("no remedy row was read: the reader no longer matches how errorRemedy is declared")
	}
	return rows
}

// errorCarriers are the typed errors whose code a handler later writes into the
// envelope: "<dir> <constructor>" with the code's argument index, or, for the positional
// fields of a composite literal, its place counted from the end: -1 is the last field.
var errorCarriers = map[string]int{
	"cmd/olivares/internal/agenttoolsapi callbackRefusal": -2,
	"modules/gitpublish refuse":                           0,
	"modules/skills refuse":                               0,
	"modules/sessions codedRunErr":                        -1,
}

func errorCodeCensus(t *testing.T, root string) map[string]string {
	t.Helper()
	return errorCodeCensusOf(t, root, nil)
}

// errorCodeCensusOf is errorCodeCensus over the files keep admits (a path relative to
// root, slash-separated); nil admits every file.
func errorCodeCensusOf(t *testing.T, root string, keep func(string) bool) map[string]string {
	t.Helper()
	type file struct {
		dir string
		f   *ast.File
	}
	fset := token.NewFileSet()
	var files []file
	for _, tree := range []string{"core", "modules", filepath.Join("cmd", "olivares", "internal")} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if n := d.Name(); n == "testdata" || n == "node_modules" || strings.HasPrefix(n, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			if rel, err := filepath.Rel(root, p); err == nil && keep != nil && !keep(filepath.ToSlash(rel)) {
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				return err
			}
			dir, _ := filepath.Rel(root, filepath.Dir(p))
			files = append(files, file{filepath.ToSlash(dir), f})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	str := func(e ast.Expr) (string, bool) {
		b, ok := e.(*ast.BasicLit)
		if !ok || b.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(b.Value)
		return s, err == nil
	}
	consts := map[string]string{}
	for _, pf := range files {
		for _, d := range pf.f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.CONST {
				for _, s := range gd.Specs {
					vs := s.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if i < len(vs.Values) {
							if v, ok := str(vs.Values[i]); ok {
								consts[pf.dir+" "+n.Name] = v
							}
						}
					}
				}
			}
		}
	}
	callee := func(e ast.Expr) string {
		switch f := e.(type) {
		case *ast.Ident:
			return f.Name
		case *ast.SelectorExpr:
			return f.Sel.Name
		}
		return ""
	}
	// isEnvelopeCode matches the X.Error.Code of an errorBody being filled in.
	isEnvelopeCode := func(e ast.Expr) bool {
		se, ok := e.(*ast.SelectorExpr)
		if !ok || se.Sel.Name != "Code" {
			return false
		}
		in, ok := se.X.(*ast.SelectorExpr)
		return ok && in.Sel.Name == "Error"
	}
	// errorMapCode is the code of a hand-built {"error": {"code": X, …}}.
	errorMapCode := func(kv *ast.KeyValueExpr) ast.Expr {
		if k, ok := str(kv.Key); !ok || k != "error" {
			return nil
		}
		cl, ok := kv.Value.(*ast.CompositeLit)
		if !ok {
			return nil
		}
		for _, el := range cl.Elts {
			if inner, ok := el.(*ast.KeyValueExpr); ok {
				if k, ok := str(inner.Key); ok && k == "code" {
					return inner.Value
				}
			}
		}
		return nil
	}
	// envelopes maps a constructor to the index of its code argument. An unexported
	// name is keyed by its directory, so two packages' helpers never alias.
	envelopes := map[string]int{"ErrorBody": 0}
	key := func(dir, name string) string {
		if ast.IsExported(name) {
			return name
		}
		return dir + " " + name
	}
	isCode := func(e ast.Expr) bool { id, ok := e.(*ast.Ident); return ok && id.Name == "code" }
	for changed := true; changed; {
		changed = false
		for _, pf := range files {
			for _, d := range pf.f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				if _, done := envelopes[key(pf.dir, fd.Name.Name)]; done {
					continue
				}
				idx, i := -1, 0
				for _, field := range fd.Type.Params.List {
					typ, isIdent := field.Type.(*ast.Ident)
					for _, n := range field.Names {
						if n.Name == "code" && isIdent && typ.Name == "string" {
							idx = i
						}
						i++
					}
					if len(field.Names) == 0 {
						i++
					}
				}
				if idx < 0 {
					continue
				}
				forwards := false
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.CallExpr:
						if at, ok := envelopes[key(pf.dir, callee(x.Fun))]; ok && at < len(x.Args) && isCode(x.Args[at]) {
							forwards = true
						}
					case *ast.KeyValueExpr:
						if c := errorMapCode(x); c != nil && isCode(c) {
							forwards = true
						}
					case *ast.AssignStmt:
						for j, l := range x.Lhs {
							if isEnvelopeCode(l) && j < len(x.Rhs) && isCode(x.Rhs[j]) {
								forwards = true
							}
						}
					}
					return true
				})
				if forwards {
					envelopes[key(pf.dir, fd.Name.Name)] = idx
					changed = true
				}
			}
		}
	}
	found := map[string]string{}
	add := func(dir string, e ast.Expr) {
		code, ok := str(e)
		if id, isIdent := e.(*ast.Ident); !ok && isIdent {
			code, ok = consts[dir+" "+id.Name]
		}
		if ok {
			if _, seen := found[code]; !seen {
				found[code] = fset.Position(e.Pos()).String()
			}
		}
	}
	for _, pf := range files {
		ast.Inspect(pf.f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if pf.dir == "core/api" && x.Recv == nil && (x.Name.Name == "statusFor" || x.Name.Name == "statusForRequest") {
					ast.Inspect(x.Body, func(m ast.Node) bool {
						if r, ok := m.(*ast.ReturnStmt); ok && len(r.Results) == 2 {
							add(pf.dir, r.Results[1])
						}
						return true
					})
				}
			case *ast.CallExpr:
				name := callee(x.Fun)
				if at, ok := envelopes[key(pf.dir, name)]; ok && at < len(x.Args) {
					add(pf.dir, x.Args[at])
				}
				if at, ok := errorCarriers[pf.dir+" "+name]; ok && at >= 0 && at < len(x.Args) {
					add(pf.dir, x.Args[at])
				}
			case *ast.CompositeLit:
				if id, ok := x.Type.(*ast.Ident); ok {
					if at, ok := errorCarriers[pf.dir+" "+id.Name]; ok && at < 0 && len(x.Elts)+at >= 0 {
						add(pf.dir, x.Elts[len(x.Elts)+at])
					}
				}
			case *ast.KeyValueExpr:
				if c := errorMapCode(x); c != nil {
					add(pf.dir, c)
				}
			case *ast.AssignStmt:
				for j, l := range x.Lhs {
					if isEnvelopeCode(l) && j < len(x.Rhs) {
						add(pf.dir, x.Rhs[j])
					}
				}
			}
			return true
		})
	}
	if keep == nil || keep("core/modulespec/modules.json") {
		for _, spec := range modulespec.All() {
			if spec.Refusal != nil && !spec.Refusal.Flat && spec.Refusal.Code != "" {
				found[spec.Refusal.Code] = "core/modulespec/modules.json"
			}
		}
	}
	return found
}

const (
	errorDocsBegin = "<!-- BEGIN GENERATED olivares-api-error-codes: regenerate with `OLIVARES_UPDATE_GOLDEN=1 go test ./core/api -run '^TestErrorCodeDocsMatchTheTable$'`; do not edit by hand -->"
	errorDocsEnd   = "<!-- END GENERATED olivares-api-error-codes -->"
)

// TestErrorCodeDocsMatchTheTable holds the code table of docs/api-errors.md, of the docs-site
// API errors page and of each locale's copy of that page to errorRemedy, so all of them list
// every code with its remedy (a locale's page translates the prose around the table, never the
// table). OLIVARES_UPDATE_GOLDEN=1 rewrites the generated regions.
func TestErrorCodeDocsMatchTheTable(t *testing.T) {
	root := filepath.Join("..", "..")
	ships, exported := exportSelection(t, root)
	// The rows the export withholds with their handlers: in the development tree, counted from
	// the files it does not ship; in the exported tree, read from the docs, which list them.
	rows := maps.Clone(errorRemedy)
	if !exported {
		withheld := remedyRowsDeclaredIn(t, root, func(p string) bool { return !ships(p) })
		if len(withheld) != exportedWithheldRemedyRows {
			t.Errorf("the export withholds %d remedy rows with their handlers (%v), and exportedWithheldRemedyRows says %d: update it", len(withheld), slices.Sorted(maps.Keys(withheld)), exportedWithheldRemedyRows)
		}
	} else {
		raw, err := os.ReadFile(filepath.Join(root, "docs-site", "src", "content", "docs", "reference", "api-errors.md"))
		if err != nil {
			t.Fatal(err)
		}
		withheld := 0
		for _, line := range strings.Split(string(raw), "\n") {
			code, remedy, ok := docsRow(line)
			if _, held := errorRemedy[code]; ok && !held {
				rows[code] = remedy
				withheld++
			}
		}
		if withheld != exportedWithheldRemedyRows {
			t.Errorf("the docs list %d codes this tree's remedy table does not hold, and exportedWithheldRemedyRows says %d withheld rows", withheld, exportedWithheldRemedyRows)
		}
	}
	var b strings.Builder
	b.WriteString(errorDocsBegin + "\n\n| Code | Remedy |\n| --- | --- |\n")
	for _, code := range slices.Sorted(maps.Keys(rows)) {
		fmt.Fprintf(&b, "| `%s` | %s |\n", code, rows[code])
	}
	b.WriteString("\n" + errorDocsEnd)
	want := b.String()
	docsSite := filepath.Join("..", "..", "docs-site", "src", "content", "docs")
	locales, err := filepath.Glob(filepath.Join(docsSite, "*", "reference", "api-errors.md"))
	if err != nil || len(locales) == 0 {
		t.Fatalf("no locale copy of the API errors page found under %s (err %v)", docsSite, err)
	}
	for _, path := range append([]string{
		filepath.Join("..", "..", "docs", "api-errors.md"),
		filepath.Join(docsSite, "reference", "api-errors.md"),
	}, locales...) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc := string(raw)
		i, j := strings.Index(doc, errorDocsBegin), strings.Index(doc, errorDocsEnd)
		if i < 0 || j < i {
			t.Fatalf("%s has no generated error code region", path)
		}
		if doc[i:j+len(errorDocsEnd)] == want {
			continue
		}
		if os.Getenv("OLIVARES_UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(path, []byte(doc[:i]+want+doc[j+len(errorDocsEnd):]), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		t.Errorf("%s: the error code table differs from errorRemedy; regenerate with OLIVARES_UPDATE_GOLDEN=1 go test ./core/api -run '^TestErrorCodeDocsMatchTheTable$'", path)
	}
}

// docsRow reads one row of the generated code table: "| `code` | remedy |".
func docsRow(line string) (code, remedy string, ok bool) {
	rest, found := strings.CutPrefix(line, "| `")
	if !found {
		return "", "", false
	}
	code, rest, found = strings.Cut(rest, "` | ")
	if !found {
		return "", "", false
	}
	remedy, found = strings.CutSuffix(rest, " |")
	if !found {
		remedy = strings.TrimSuffix(rest, "|")
	}
	return code, remedy, true
}

// One wire code, one body: a core handler (writeError) and a module route (StoreErrorBody)
// answer a valid license this server has not activated with the route gate's sentence and the
// activation command, never the sentinel's own text.
func TestLicenseNotActivatedHasOneBody(t *testing.T) {
	err := errors.Join(license.AddonRequired("federation", "provision-scim-user"), license.ErrNotActivated)
	rec := httptest.NewRecorder()
	(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), err)
	var core map[string]map[string]string
	if jerr := json.Unmarshal(rec.Body.Bytes(), &core); jerr != nil || rec.Code != http.StatusForbidden {
		t.Fatalf("writeError = %d %s", rec.Code, rec.Body.String())
	}
	status, module, _ := StoreErrorBody(err)
	if status != http.StatusForbidden {
		t.Fatalf("StoreErrorBody status = %d", status)
	}
	for name, e := range map[string]map[string]string{"writeError": core["error"], "StoreErrorBody": module["error"].(map[string]string)} {
		if e["code"] != "license_not_activated" || e["message"] != license.NotActivatedSentence || e["action"] != license.ActivationCommand {
			t.Errorf("%s body = %v; want license_not_activated with the sentence and the activation command", name, e)
		}
	}
}

// The lease that ended unrenewed has one body too: a core handler and a module route answer
// license_not_renewed with its sentence, never the sentinel's text or the purchase sentence.
func TestLicenseNotRenewedHasOneBody(t *testing.T) {
	err := errors.Join(license.AddonRequired("federation", "provision-scim-user"), license.ErrNotRenewed)
	rec := httptest.NewRecorder()
	(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), err)
	var core map[string]map[string]string
	if jerr := json.Unmarshal(rec.Body.Bytes(), &core); jerr != nil || rec.Code != http.StatusForbidden {
		t.Fatalf("writeError = %d %s", rec.Code, rec.Body.String())
	}
	status, module, _ := StoreErrorBody(err)
	if status != http.StatusForbidden {
		t.Fatalf("StoreErrorBody status = %d", status)
	}
	for name, e := range map[string]map[string]string{"writeError": core["error"], "StoreErrorBody": module["error"].(map[string]string)} {
		if e["code"] != "license_not_renewed" || e["message"] != license.NotRenewedSentence || e["remedy"] == "" {
			t.Errorf("%s body = %v; want license_not_renewed with its sentence and remedy", name, e)
		}
	}
}

// A refusal by the license service has one body too: a core handler and a module route answer
// license_renewal_refused with its sentence, never the sentinel's text, the purchase sentence or
// "connect this server".
func TestLicenseRenewalRefusedHasOneBody(t *testing.T) {
	err := errors.Join(license.AddonRequired("federation", "provision-scim-user"), license.ErrRenewalRefused)
	rec := httptest.NewRecorder()
	(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), err)
	var core map[string]map[string]string
	if jerr := json.Unmarshal(rec.Body.Bytes(), &core); jerr != nil || rec.Code != http.StatusForbidden {
		t.Fatalf("writeError = %d %s", rec.Code, rec.Body.String())
	}
	status, module, _ := StoreErrorBody(err)
	if status != http.StatusForbidden {
		t.Fatalf("StoreErrorBody status = %d", status)
	}
	for name, e := range map[string]map[string]string{"writeError": core["error"], "StoreErrorBody": module["error"].(map[string]string)} {
		if e["code"] != "license_renewal_refused" || e["message"] != license.RenewalRefusedSentence || e["remedy"] == "" {
			t.Errorf("%s body = %v; want license_renewal_refused with its sentence and remedy", name, e)
		}
		if strings.Contains(e["message"]+e["remedy"], "connect this server") {
			t.Errorf("%s body = %v; a refusal by the service must not tell the operator to connect the server", name, e)
		}
	}
}
