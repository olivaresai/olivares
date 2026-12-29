// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
)

// THE CLASS: A HAND-WRITTEN CONSOLE CLIENT CALLING A ROUTE THE ENGINE NEVER MOUNTS.
//
// The console asks, the engine answers 404, and every test stays green. That is not a
// gap in diligence — it is a gap in METHOD, and three existing guards each miss it for a
// different reason:
//
//   - core/api/openapi_router_parity_test.go asserts document ⊆ router, and explicitly
//     DECLINES the other direction (":26-29"). It never looks at a client.
//   - cmd/olivares/openapi_beta_coverage_test.go asserts document == router, but only
//     for /v1/m/. It never looks at a client either.
//   - task test:web runs the console against MOCKS, and web:check only proves the
//     committed bundle matches its sources. A mock answers for a route that does not
//     exist, so both stay green while an operator gets a 404.
//
// The console's typed clients under web/src/features/*/api.ts are HAND-WRITTEN — they
// are not generated from the OpenAPI document (openapi.gen.ts is; these are not). So
// nothing whatsoever connected what they CALL to what the binary REGISTERS. This does.
//
// WHY THE ROUTER AND NOT THE DOCUMENT. Measured on 2026-08-07: of 34 client paths absent
// from both OpenAPI documents, nearly all answer 401/405 on a live engine — they ARE
// registered, merely unpublished (/v1/auth/webauthn/*, /v1/console/dr/*, /v1/scim/v2/*,
// /v1/agent-groups/*). A check against the document would have opened with ~34 false
// positives and been switched off within the week. The router is the truth.

// The typed client matcher alone misses raw fetch calls. On August 18, 2026, fourteen files used
// fetch for unparsed export responses or SSE streams. The posture export called its sole route,
// yet namespace coverage reported zero of one. A misspelled raw URL could therefore return 404
// without a test failure. consoleUnresolvedSites records calls the parser recognizes but cannot
// resolve. A transport it never sees contributes no entry there. The matchers below cover these
// transports separately.
// consoleAPIRe matches a typed client call. It accepts all three spellings the console
// actually uses — a template literal, a SINGLE-QUOTED literal, or a path constant — and
// the WithMeta/Raw wrapper verbs (web/src/lib/api/client.ts), because a call the parser
// cannot see is a hole in exactly the class this test claims to close. Whitespace,
// including a newline, may sit between the http receiver and the member-access dot
// so a wrapped call is discovered; comments, optional chaining and computed members
// at that boundary are not.
var consoleAPIRe = regexp.MustCompile(`\bhttp\s*\.(get|post|put|patch|delete)(?:WithMeta|Raw)?\s*(?:<[^(]*?>)?\s*\(\s*(` + "`" + `[^` + "`" + `]*` + "`" + `|'[^']*'|[A-Za-z_$][\w$]*)`)

// consoleDirectAPIRe matches direct apiFetch and apiFetchWithMeta calls with literal paths. These
// typed clients carry raw byte bodies. Read the exact method from flat options, defaulting to GET
// as apiFetch does. Nested braces make the end of the options object ambiguous.
var consoleDirectAPIRe = regexp.MustCompile(`(?s)\bapiFetch(?:WithMeta)?\s*(?:<[^(]*?>)?\s*\(\s*(` + "`" + `[^` + "`" + `]*` + "`" + `|'[^']*')\s*(?:,\s*\{([^{}]*)\})?\s*\)`)
var consoleDirectAPIMethodRe = regexp.MustCompile(`(?i)\bmethod\s*:\s*['"](get|post|put|patch|delete)['"]`)

// directAPIFetchesAsHTTP rewrites the parser input in memory. Preserve newlines so diagnostics
// point to the original source.
func directAPIFetchesAsHTTP(text string) string {
	return consoleDirectAPIRe.ReplaceAllStringFunc(text, func(call string) string {
		m := consoleDirectAPIRe.FindStringSubmatch(call)
		verb := "get"
		if method := consoleDirectAPIMethodRe.FindStringSubmatch(m[2]); method != nil {
			verb = strings.ToLower(method[1])
		}
		return "http." + verb + "(" + m[1] + ")" + strings.Repeat("\n", strings.Count(call, "\n"))
	})
}

// Raw fetch calls for exports and SSE streams can select their method in a separate options
// object. Check that the router registers the path under some method. Assuming GET would reject
// legitimate POST calls.
//
// trailingInterpRe matches a final interpolation attached directly to a literal segment. An
// export may append its query this way. A slash before the interpolation starts a path parameter,
// as in /templates/ followed by an encoded type. Removing that parameter would report the
// collection route even though the router registers GET, PUT and DELETE on the individual
// template.
var trailingInterpRe = regexp.MustCompile(`([^/])\$\{[^{}]*(?:\{[^{}]*\}[^{}]*)*\}$`)

// Transport wrappers are recognized by the path parameter they forward to fetch. The original
// compliance wrapper accounted for seven additional covered paths when measured on August 19,
// 2026. Recognizing the function shape also covers new wrappers with different names.
//
// consoleStreamRe matches subscriptions through useLiveStream and subscribeStream. The shared SSE
// helper supplies authorization and tenant headers through fetch. Eleven stream and download
// routes with 31 callers were missing from coverage. The helper takes an options object and lives
// in another file, so match the path at the call site. The helper chooses the HTTP method.
var consoleStreamRe = regexp.MustCompile(`(?s)\b(?:useLiveStream|subscribeStream)\s*(?:<[^(]*?>)?\s*\(\s*\{[^}]*?path:\s*(` + "`" + `[^` + "`" + `]*` + "`" + `|'[^']*'|[A-Za-z_$][\w$]*)\s*[,}]`)

// A stream path helper may be imported from its sibling API module. Resolve that
// named import in the caller's scope; unsupported helpers remain explicitly unresolved.
var consoleStreamOpaqueRe = regexp.MustCompile(`(?s)\b(?:useLiveStream|subscribeStream)\s*(?:<[^(]*?>)?\s*\(\s*\{[^}]*?path:\s*([A-Za-z_$][\w$]*\([^)]*\))`)

// Authenticated downloads use apiFetchRaw and return the same unread Response as fetch.
// Both go through the existing method-agnostic raw-path checks.
var consoleFetchRe = regexp.MustCompile(`\b(?:fetch|apiFetchRaw)\s*\(\s*(` + "`" + `[^` + "`" + `]*` + "`" + `|'[^']*')`)

// constRe matches a module-level absolute-path constant the calls interpolate.
var constRe = regexp.MustCompile(`(?m)^\s*(?:export\s+)?const\s+([A-Za-z_$][\w$]*)\s*=\s*'(/[^']*)'`)

// pathMapRe matches a file-level object of sibling routes, such as ADMISSION_POLICY_PATH in
// catalog/api.ts. The closing brace starts at column zero. Stopping at the first brace would
// truncate the first template interpolation and lose the entire map.
var pathMapRe = regexp.MustCompile(`(?ms)^[ \t]*const\s+([A-Za-z_$][\w$]*)\s*(?::[^=\n]*)?=\s*\{(.*?)\n\}`)

// pathMapValRe reads each single-quoted or backtick-delimited value.
var pathMapValRe = regexp.MustCompile(`:\s*(?:'([^']*)'|\x60([^\x60]*)\x60)`)

// resolveRouteMaps resolves each map as a complete set of absolute paths. An unknown interpolation or
// a relative path leaves the call explicitly unresolved. A partial map would overstate coverage.
func resolveRouteMaps(text string, consts map[string]string) map[string][]string {
	out := map[string][]string{}
	for _, m := range pathMapRe.FindAllStringSubmatch(text, -1) {
		vals := pathMapValRe.FindAllStringSubmatch(m[2], -1)
		if len(vals) == 0 {
			continue
		}
		resolvedRoutes := make([]string, 0, len(vals))
		for _, v := range vals {
			rawValue := v[1]
			if rawValue == "" {
				rawValue = v[2]
			}
			p := simpleInterpRe.ReplaceAllStringFunc(rawValue, func(sub string) string {
				name := simpleInterpRe.FindStringSubmatch(sub)[1]
				if c, ok := consts[name]; ok {
					return c
				}
				return sub
			})
			if !strings.HasPrefix(p, "/") || strings.Contains(p, "${") {
				resolvedRoutes = nil
				break
			}
			resolvedRoutes = append(resolvedRoutes, p)
		}
		if len(resolvedRoutes) > 0 {
			out[m[1]] = resolvedRoutes
		}
	}
	return out
}

// tmplConstRe matches a module-level constant BUILT FROM ANOTHER ONE:
//
//	const ARTIFACTS = `${BASE}/agent-artifacts`
//
// The single-quoted form above is the base case; this is how every feature that owns
// more than one collection actually writes the second and third. Without it the parser
// resolved BASE and lost everything derived from it, which is why /agent-artifacts,
// /work-items and /decisions read as "not a literal path constant" while being static.
var tmplConstRe = regexp.MustCompile("(?m)^\\s*(?:export\\s+)?const\\s+([A-Za-z_$][\\w$]*)\\s*=\\s*`([^`]*)`")

// pathFnRe matches a single-expression path HELPER: one template literal, returned by
// an arrow or by a one-line function body.
//
//	const workflowPath = (id: string) => `${BASE}/workflows/${encodeURIComponent(id)}`
//	function nhiPath(ref: string): string { return `${GOVERNANCE}/nhi/${...}` }
//
// Their bodies are as static as any constant — the only dynamic part is the parameter,
// which normalises to {} exactly like an inline ${id}. Seventeen call sites were
// unresolvable purely because the shared prefix had been factored into a function.
var pathFnRe = regexp.MustCompile("(?ms)^\\s*(?:export\\s+)?(?:const\\s+([A-Za-z_$][\\w$]*)\\s*=\\s*\\([^)]*\\)(?:\\s*:\\s*string)?\\s*=>|function\\s+([A-Za-z_$][\\w$]*)\\s*\\([^)]*\\)(?:\\s*:\\s*string)?\\s*\\{\\s*return)\\s*`([^`]*)`")

// Only sibling modules and named value imports are supported, with optional aliases.
// This is not a global symbol map: identical helper names in other features cannot
// supply a path for this call, and an import alone never supplies coverage.
var consoleSiblingImportRe = regexp.MustCompile(`(?m)^[ \t]*import\s*\{([^}]+)\}\s*from\s*'(\./[A-Za-z_$][\w$-]*)'`)

// consoleDoubleQuotedPathRe matches an absolute engine path written as a double-quoted
// literal. Every call regex of this census reads single-quoted and template literals, which
// is what web/.prettierrc.json (singleQuote) produces. The Business overlay is not formatted
// by it, and its `http.get("/v1/system/residency")` was never read, so a console call that
// exists counted as a route without surface.
var consoleDoubleQuotedPathRe = regexp.MustCompile(`"(/v1/[^"'\x60\\\n]*)"`)

// singleQuoteConsolePaths spells those literals with single quotes: the same length, so
// offsets and line numbers hold, and one rewrite serves every regex below.
func singleQuoteConsolePaths(src string) string {
	return consoleDoubleQuotedPathRe.ReplaceAllString(src, "'$1'")
}

func consolePathConsts(text string) map[string]string {
	consts := map[string]string{}
	for _, m := range constRe.FindAllStringSubmatchIndex(text, -1) {
		if !consoleBindingInComment(text, m[0]) {
			consts[text[m[2]:m[3]]] = text[m[4]:m[5]]
		}
	}
	for _, m := range tmplConstRe.FindAllStringSubmatchIndex(text, -1) {
		if _, taken := consts[text[m[2]:m[3]]]; !taken && !consoleBindingInComment(text, m[0]) {
			consts[text[m[2]:m[3]]] = text[m[4]:m[5]]
		}
	}
	return consts
}

func consoleImportedPath(t *testing.T, file, text, name string, function bool) (string, bool) {
	t.Helper()
	for _, imp := range consoleSiblingImportRe.FindAllStringSubmatchIndex(text, -1) {
		if consoleBindingInComment(text, imp[0]) {
			continue
		}
		for _, symbol := range strings.Split(text[imp[2]:imp[3]], ",") {
			fields := strings.Fields(symbol)
			if len(fields) != 1 && (len(fields) != 3 || fields[1] != "as") {
				continue
			}
			if fields[len(fields)-1] != name {
				continue
			}
			module := filepath.Join(filepath.Dir(file), text[imp[4]:imp[5]]+".ts")
			src, err := os.ReadFile(module)
			if os.IsNotExist(err) {
				return "", false
			}
			if err != nil {
				t.Fatalf("reading imported console path module %s: %v", module, err)
			}
			src = []byte(singleQuoteConsolePaths(string(src)))
			consts := consolePathConsts(string(src))
			resolveConsts(consts)
			if !function {
				for _, loc := range constRe.FindAllStringSubmatchIndex(string(src), -1) {
					if string(src[loc[2]:loc[3]]) != fields[0] ||
						consoleBindingInComment(string(src), loc[0]) ||
						!strings.HasPrefix(strings.TrimSpace(string(src[loc[0]:loc[1]])), "export ") {
						continue
					}
					// A compound expression is not a literal path binding.
					tail := strings.TrimLeft(string(src[loc[1]:]), " \t\r")
					if tail != "" && tail[0] != '\n' && tail[0] != ';' {
						return "", false
					}
					p := consts[fields[0]]
					return p, strings.HasPrefix(p, "/v1/")
				}
				return "", false
			}
			for _, loc := range pathFnRe.FindAllStringSubmatchIndex(string(src), -1) {
				// Support an exported function returning exactly one template. A
				// concatenation or another expression must stay unresolved.
				if consoleBindingInComment(string(src), loc[0]) ||
					loc[4] < 0 || string(src[loc[4]:loc[5]]) != fields[0] ||
					!strings.HasPrefix(strings.TrimSpace(string(src[loc[0]:loc[1]])), "export ") ||
					!strings.HasPrefix(strings.TrimSpace(string(src[loc[1]:])), "}") {
					continue
				}
				p := simpleInterpRe.ReplaceAllStringFunc(string(src[loc[6]:loc[7]]), func(s string) string {
					if v, ok := consts[simpleInterpRe.FindStringSubmatch(s)[1]]; ok {
						return v
					}
					return s
				})
				return p, strings.HasPrefix(p, "/v1/") && !hasConditionalInterpolation(p)
			}
			return "", false
		}
	}
	return "", false
}

// Skip quoted text and line comments before recognizing a block comment. A URL
// wildcard in prose or a string must not hide a later live route binding.
var consoleNonCodeRe = regexp.MustCompile("(?s)'(?:\\\\.|[^'\\\\])*'|\"(?:\\\\.|[^\"\\\\])*\"|`(?:\\\\.|[^`\\\\])*`|//[^\\n]*|/\\*.*?(?:\\*/|$)")

func consoleBindingInComment(text string, off int) bool {
	for _, span := range consoleNonCodeRe.FindAllStringIndex(text, -1) {
		if span[0] > off {
			break
		}
		if off < span[1] {
			return true
		}
	}
	return inComment(text, off)
}

// transportFnRe matches a local transport function whose first argument is a string path.
// postDocument in compliance/api.ts forwards that argument to http.post. Its five callers pass
// literal routes for DORA registration and incidents, OSCAL profiles, US law and sector depth.
// Counting the forwarding call alone would miss all five.
//
// The body must forward the same parameter using a single method. A dispatcher that chooses
// PATCH, DELETE or POST from intent.method stays unresolved: pairing every method with every path
// would invent calls. Go checks parameter identity because RE2 has no backreferences. Match async
// functions too, with the closing brace at column zero. The raw export wrapper was 1,122 bytes
// long and contained nested braces, so a fixed length limit or the first indented closing brace
// would truncate it.
var transportFnRe = regexp.MustCompile(`(?ms)^\s*(?:export\s+)?(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*(?:<[^(]*?>)?\s*\(\s*([A-Za-z_$][\w$]*)\s*:\s*string\s*,(.*?)\n\}`)

// wrapperMethod returns the method used to forward param as a path. A wrapper with no
// forwarding call or with multiple methods has no single method to report.
func wrapperMethod(body, param string) (string, bool) {
	re := regexp.MustCompile(`\bhttp\.(get|post|put|patch|delete)(?:WithMeta|Raw)?\s*(?:<[^(]*?>)?\s*\(\s*` +
		regexp.QuoteMeta(param) + `\s*[,)]`)
	seenMethods := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		seenMethods[m[1]] = true
	}
	if len(seenMethods) == 0 {
		// fetchRawExport in compliance/api.ts forwards eight exports through raw fetch. Its options may
		// specify a method elsewhere, so these callers receive the same method-independent path check as
		// direct fetch calls.
		if regexp.MustCompile(`\b(?:fetch|apiFetchRaw)\s*\(\s*` + regexp.QuoteMeta(param) + `\s*[,)]`).MatchString(body) {
			return "fetch", true
		}
		return "", false
	}
	if len(seenMethods) != 1 {
		return "", false
	}
	for v := range seenMethods {
		return v, true
	}
	return "", false
}

// pathFnMultiRe matches a helper whose constants and conditional return expression produce a set
// of paths. ssoConfigPath in console/api.ts accounted for eighteen of the twenty-five apparently
// missing console routes in the August 2026 measurement.
var pathFnMultiRe = regexp.MustCompile(`(?ms)^\s*(?:export\s+)?(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(([^)]*)\)\s*:\s*string\s*\{(.{0,700}?)\n\}`)

// splitConditional returns the two branches of a conditional expression. Ignore question marks and
// colons inside strings and interpolations when locating the split.
func splitConditional(expr string) (string, string, bool) {
	depth, inString, quoteByte, interpolationDepth := 0, false, byte(0), 0
	q, c := -1, -1
	for i := 0; i < len(expr); i++ {
		ch := expr[i]
		switch {
		case inString && ch == '$' && i+1 < len(expr) && expr[i+1] == '{':
			interpolationDepth++
			i++
		case inString && interpolationDepth > 0 && ch == '}':
			interpolationDepth--
		case inString && interpolationDepth == 0 && ch == quoteByte:
			inString = false
		case inString:
		case ch == '`' || ch == '\'' || ch == '"':
			inString, quoteByte = true, ch
		case ch == '(':
			depth++
		case ch == ')':
			depth--
		case ch == '?' && depth == 0 && q < 0:
			q = i
		case ch == ':' && depth == 0 && q >= 0 && c < 0:
			c = i
		}
	}
	if q < 0 || c < 0 || c < q {
		return "", "", false
	}
	return expr[q+1 : c], expr[c+1:], true
}

// evalPath enumerates the values of a path expression. Follow both conditional branches, string
// literals and known constants. Leave all other shapes unresolved.
func evalPath(expr string, consts map[string][]string, depth int) []string {
	expr = strings.TrimSpace(expr)
	if depth > 4 || expr == "" {
		return nil
	}
	if a, b, ok := splitConditional(expr); ok {
		va, vb := evalPath(a, consts, depth+1), evalPath(b, consts, depth+1)
		if va == nil || vb == nil {
			return nil
		}
		return append(va, vb...)
	}
	if len(expr) >= 2 && (expr[0] == '`' || expr[0] == '\'') && expr[len(expr)-1] == expr[0] {
		return []string{expr[1 : len(expr)-1]}
	}
	if v, ok := consts[expr]; ok {
		return v
	}
	return nil
}

// pathSetFor resolves each multiline constant and expands the return expression to absolute
// paths. More than eight alternatives leave the site unresolved and visible in the inventory. The
// companion test checks each emitted path against the router.
func pathSetFor(body string) []string {
	// Split at const and return statements. One constant in ssoConfigPath spans three lines.
	statementStart := regexp.MustCompile(`(?m)^\s*(const\s+[A-Za-z_$][\w$]*\s*=|return\b)`)
	idx := statementStart.FindAllStringSubmatchIndex(body, -1)
	if len(idx) == 0 {
		return nil
	}
	consts := map[string][]string{}
	var outputs []string
	for n, loc := range idx {
		end := len(body)
		if n+1 < len(idx) {
			end = idx[n+1][0]
		}
		statement := strings.TrimSpace(body[loc[2]:loc[3]])
		expressionBody := body[loc[3]:end]
		if statement == "return" {
			outputs = evalPath(expressionBody, consts, 0)
			continue
		}
		name := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(statement, "const"), "="))
		if v := evalPath(expressionBody, consts, 0); v != nil {
			consts[name] = v
		}
	}
	// Expand each interpolated constant into all of its possible values before checking for an
	// absolute path.
	for name, values := range consts {
		var expandedValues []string
		for _, outputPath := range outputs {
			if !strings.Contains(outputPath, "${"+name+"}") {
				expandedValues = append(expandedValues, outputPath)
				continue
			}
			for _, v := range values {
				expandedValues = append(expandedValues, strings.ReplaceAll(outputPath, "${"+name+"}", v))
			}
		}
		outputs = expandedValues
		if len(outputs) > 8 {
			return nil
		}
	}
	if len(outputs) == 0 || len(outputs) > 8 {
		return nil
	}
	for _, s := range outputs {
		if !strings.HasPrefix(s, "/v1/") {
			return nil
		}
	}
	return outputs
}

// buildIntent in work/api.ts selects the path and method together in each switch case. Tracking
// these pairs accounts for the 21 session work routes previously missed, including transitions,
// decisions, revocations and leases. The sender sees only intent.path and intent.method.
// Combining them independently would invent requests.
//
// interpolatedCallRe matches a function call inside an interpolation, such as id(x) or
// encodeURIComponent(y). It represents a path parameter.
var interpolatedCallRe = regexp.MustCompile(`\$\{[^{}]*\([^{}]*\)[^{}]*\}`)

var intentPathRe = regexp.MustCompile(`(?m)^[ \t]*path = (.+)$`)
var intentMethodRe = regexp.MustCompile(`(?m)^[ \t]*method = '([A-Z]+)'`)
var intentDefaultRe = regexp.MustCompile(`(?m)^[ \t]*let method[^=]*= '([A-Z]+)'`)

// inComment recognizes line comments, block comment openers and JSDoc continuation lines. In
// compliance/api.ts, two documentation examples had been reported as unresolved calls. A literal
// route in such an example would incorrectly count as covered. Interior block-comment lines
// without the leading asterisk fall outside this check.
func inComment(text string, off int) bool {
	start := strings.LastIndexByte(text[:off], '\n') + 1
	lineText := strings.TrimSpace(text[start:off])
	return strings.HasPrefix(lineText, "//") || strings.HasPrefix(lineText, "*") || strings.HasPrefix(lineText, "/*")
}

// callFnRe matches an interpolation that INVOKES such a helper: ${nhiPath(ref)}.
var callFnRe = regexp.MustCompile(`\$\{([A-Za-z_$][\w$]*)\(([^}]*)\)\}`)

// resolveConsts expands ${OTHER} inside collected constants until they stop changing,
// so a constant defined in terms of a constant lands on a literal path. Bounded by the
// number of constants: each pass must expand at least one name or we stop.
func resolveConsts(consts map[string]string) {
	for pass := 0; pass <= len(consts); pass++ {
		changed := false
		for name, val := range consts {
			expanded := simpleInterpRe.ReplaceAllStringFunc(val, func(s string) string {
				ref := simpleInterpRe.FindStringSubmatch(s)[1]
				if ref == name {
					return s // self-reference: leave it, never spin
				}
				if v, ok := consts[ref]; ok {
					return v
				}
				return s
			})
			if expanded != val {
				consts[name] = expanded
				changed = true
			}
		}
		if !changed {
			return
		}
	}
}

// interpRe matches a ${...} interpolation.
var interpRe = regexp.MustCompile(`\$\{[^}]*\}`)

// simpleInterpRe matches a ${IDENT} interpolation (resolvable against a const).
var simpleInterpRe = regexp.MustCompile(`\$\{([A-Za-z_$][\w$]*)\}`)

// conditionalInterpRe matches a ${... ? ... : ...} interpolation.
var conditionalInterpRe = regexp.MustCompile(`\$\{[^}]*\?[^}]*\}`)

// hasConditionalInterpolation distinguishes a conditional expression from a nullish default in a template
// interpolation. RE2 has no lookahead, so remove nullish operators before checking for a
// remaining question mark. Fourteen intent paths were previously misclassified as conditional.
func hasConditionalInterpolation(p string) bool {
	return conditionalInterpRe.MatchString(strings.ReplaceAll(p, "??", ""))
}

// literalTernaryRe matches a conditional interpolation whose TWO branches are string literals:
//
//	${active ? 'enable' : 'disable'}      ${ack ? '?acknowledge=true' : ''}
//
// Both branches identify concrete paths or query strings. Enumerating them accounts for calls
// such as /v1/users/{}/enable and /v1/console/license. Nonliteral branches and templates with
// more than two conditionals remain unresolved to bound the expansion.
var literalTernaryRe = regexp.MustCompile(`\$\{[^}?']*\?\s*'([^']*)'\s*:\s*'([^']*)'\s*\}`)

// expandLiteralTernaries enumerates every path, or returns nil when a conditional remains
// unresolved. Limit expansion to two conditionals.
func expandLiteralTernaries(p string) []string {
	out := []string{p}
	for range 2 {
		next := []string{}
		expanded := false
		for _, cand := range out {
			m := literalTernaryRe.FindStringSubmatchIndex(cand)
			if m == nil {
				next = append(next, cand)
				continue
			}
			expanded = true
			a := cand[:m[0]] + cand[m[2]:m[3]] + cand[m[1]:]
			b := cand[:m[0]] + cand[m[4]:m[5]] + cand[m[1]:]
			next = append(next, a, b)
		}
		out = next
		if !expanded {
			break
		}
	}
	for _, cand := range out {
		if hasConditionalInterpolation(cand) {
			return nil // a nonliteral conditional remains or expansion exceeded the bound
		}
	}
	return out
}

// gluedParamSegment reports whether any path segment mixes a {} parameter with literal
// text (e.g. "{}-admissions"), which the router spells out literally instead.
func gluedParamSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.Contains(seg, "{}") && seg != "{}" {
			return true
		}
	}
	return false
}

// consoleSeam is one DECLARED-but-unmounted route, with the reason it is not built. A
// silent allow-list would let the next 404 in unnoticed; a reason makes it a decision
// somebody made and a reviewer can argue with.
type consoleSeam struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Owner  string `json:"owner"`
}

type clientCall struct {
	method, path, file string
	line               int
}

func TestEveryConsoleClientCallHitsARegisteredRoute(t *testing.T) {
	routed := walkEveryRoute(t)
	calls, unresolved, rawFetches := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))

	// A Community build is held to the console the Community export carries. A call from a
	// source the export withholds reaches a module the Community build does not
	// carry either, so it is not checked against the Community routes; the licensed build,
	// which carries both, checks it (and consoleroutes_enterprise_noids_test.go declares what
	// its partial artifacts omit). The export's own selection decides what is withheld, and
	// a call from a shipped source with no route still fails below.
	var withheld map[string]bool
	if !carriesWithheldModules() {
		withheld = consoleExportWithheld(t, consoleSources(t, filepath.Join("..", "..", "web", "src")))
	}
	skipped := map[string]bool{}
	shipped := func(c clientCall) bool {
		if withheld[filepath.ToSlash(c.file)] {
			skipped[filepath.ToSlash(c.file)] = true
			return false
		}
		return true
	}
	defer func() { assertWithheldSkipIsNotVacuous(t, withheld, skipped) }()

	if len(calls) == 0 {
		t.Fatal("parsed ZERO client calls — the parser stopped discriminating and this test would pass vacuously")
	}
	seams := loadConsoleSeams(t)

	// NO SILENT CAPS: a call site the parser could not resolve is REPORTED, never
	// dropped. If this grows, the parser — not the coverage — is what regressed.
	for _, u := range unresolved {
		t.Logf("unresolved call site (not checked): %s:%d %s", u.file, u.line, u.path)
	}
	assertUnresolvedAreDeclared(t, unresolved)
	// The attach stream's two declared sites (consoleUnresolvedSites, agentops/attach.ts) reach this route.
	if !routed["GET /v1/m/sessions/runs/{}/attach"] {
		t.Error("the console attaches to a run's stream through GET /v1/m/sessions/runs/{}/attach, which is not registered")
	}

	declared := map[string]consoleSeam{}
	for _, s := range seams {
		declared[s.Method+" "+s.Path] = s
	}
	used := map[string]bool{}

	var missing []string
	for _, c := range calls {
		key := c.method + " " + c.path
		if routeServesCall(routed, c.method, c.path) || !shipped(c) {
			continue
		}
		if s, ok := declared[key]; ok {
			used[key] = true
			t.Logf("declared seam (not mounted, by decision): %s — %s [%s]", key, s.Reason, s.Owner)
			continue
		}
		missing = append(missing, key+"   called at "+c.file+":"+strconv.Itoa(c.line))
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("the console calls a route the engine does not register: %s\n"+
			"      an operator gets a 404 here. Mount it, or declare it in %s with a reason.", m, consoleSeamsPath)
	}

	// Raw fetch calls are checked by path regardless of method (see consoleFetchRe).
	registeredPaths := map[string]bool{}
	for k := range routed {
		if i := strings.Index(k, " "); i >= 0 {
			registeredPaths[k[i+1:]] = true
		}
	}
	declaredPaths := map[string][]string{}
	for _, sm := range seams {
		declaredPaths[sm.Path] = append(declaredPaths[sm.Path], sm.Method+" "+sm.Path)
	}
	var orphaned []string
	for _, f := range rawFetches {
		if registeredPaths[f.path] || !shipped(f) {
			continue
		}
		if keys := declaredPaths[f.path]; len(keys) > 0 {
			// Raw transports are method-agnostic. Count their exact path before
			// rejecting a seam as unused, just as the orphan check does.
			for _, key := range keys {
				used[key] = true
			}
			continue
		}
		orphaned = append(orphaned, f.path+"   fetched at "+f.file+":"+strconv.Itoa(f.line))
	}
	sort.Strings(orphaned)
	for _, h := range orphaned {
		t.Errorf("the console fetches an unregistered route: %s\nMount it or declare it in %s with a reason.", h, consoleSeamsPath)
	}
	t.Logf("%d raw fetch call(s) checked by path", len(rawFetches))

	// A seam that is now MOUNTED must be removed from the register, or the register
	// rots into a list of things that used to be broken. Both transports have now
	// contributed their callers; a raw stream is not an imaginary seam.
	for key, s := range declared {
		if routed[key] {
			t.Errorf("%s is declared as an unmounted seam in %s but IS registered now — "+
				"delete the entry (reason on file: %q)", key, consoleSeamsPath, s.Reason)
			continue
		}
		if !used[key] {
			t.Errorf("%s is declared as a seam in %s but NO console client calls it — "+
				"delete the entry; a register of imaginary seams hides the real ones", key, consoleSeamsPath)
		}
	}
	t.Logf("%d client call(s) checked against %d registered route(s); %d declared seam(s)",
		len(calls), len(routed), len(seams))

	logConsoleCoverageByNamespace(t, routed, calls)
}

// logConsoleCoverageByNamespace counts registered routes and resolved console calls by namespace.
// Report their intersection, including raw fetch callers. The posture export illustrated why
// manually maintained percentages can go stale: the console called its single route through a raw
// transport.
func logConsoleCoverageByNamespace(t *testing.T, routed map[string]bool, calls []clientCall) {
	t.Helper()
	ns := func(key string) string {
		// A key contains a method followed by /v1/m/<namespace>/... or another /v1/ path.
		i := strings.Index(key, " /")
		if i < 0 {
			return "?"
		}
		segments := strings.Split(strings.TrimPrefix(key[i+1:], "/"), "/")
		if len(segments) >= 3 && segments[0] == "v1" && segments[1] == "m" {
			return "m/" + segments[2]
		}
		if len(segments) >= 2 && segments[0] == "v1" {
			return segments[1]
		}
		return "?"
	}
	total := map[string]int{}
	for k := range routed {
		total[ns(k)]++
	}
	callsByNamespace := map[string]map[string]bool{}
	for _, c := range calls {
		k := c.method + " " + c.path
		if !routed[k] {
			continue
		}
		n := ns(k)
		if callsByNamespace[n] == nil {
			callsByNamespace[n] = map[string]bool{}
		}
		callsByNamespace[n][k] = true
	}
	namespaces := make([]string, 0, len(total))
	for n := range total {
		namespaces = append(namespaces, n)
	}
	// List the least-covered namespace first.
	sort.Slice(namespaces, func(i, j int) bool {
		ci := float64(len(callsByNamespace[namespaces[i]])) / float64(total[namespaces[i]])
		cj := float64(len(callsByNamespace[namespaces[j]])) / float64(total[namespaces[j]])
		if ci != cj {
			return ci < cj
		}
		return namespaces[i] < namespaces[j]
	})
	// The percentages are lower bounds. The sessions work-item dispatcher and console SSO path
	// helpers once appeared to leave 21 and 26 paths uncovered respectively because their callers
	// could not be resolved. Report declared unresolved sites with the totals so readers can
	// investigate a low percentage.
	declaredFiles := make([]string, 0, len(consoleUnresolvedSites))
	for f := range consoleUnresolvedSites {
		declaredFiles = append(declaredFiles, f)
	}
	sort.Strings(declaredFiles)
	t.Logf("%d file(s) have declared unresolved calls.",
		len(declaredFiles))
	t.Logf("  Their target routes may be absent from coverage, so the percentages are lower bounds.")
	for _, f := range declaredFiles {
		t.Logf("      %s", f)
	}
	t.Logf("console coverage by namespace:")
	for _, n := range namespaces {
		usedCount := len(callsByNamespace[n])
		t.Logf("  %-24s %3d/%3d  %3.0f%%", n, usedCount, total[n],
			100*float64(usedCount)/float64(total[n]))
	}

	// List the individual routes behind each namespace total. An operator can then decide whether
	// each route needs a screen or belongs to a CLI or integration.
	for _, n := range namespaces {
		if len(callsByNamespace[n]) == len(total) && total[n] == len(callsByNamespace[n]) {
			continue
		}
		missingRoutes := make([]string, 0, total[n])
		for k := range routed {
			if ns(k) != n || callsByNamespace[n][k] {
				continue
			}
			missingRoutes = append(missingRoutes, k)
		}
		if len(missingRoutes) == 0 {
			continue
		}
		sort.Strings(missingRoutes)
		t.Logf("  %s — %d route(s) without a resolved console caller (candidates for inspection):", n, len(missingRoutes))
		for _, k := range missingRoutes {
			t.Logf("      %s", k)
		}
	}
}

const consoleSeamsPath = "../../scripts/console-route-seams.json"

// consoleUnresolvedSites records each unresolved call shape and its occurrence count by file. A
// single total could hide a newly unsupported shape when another shape became resolvable. Fail on
// an undeclared shape, on a known shape whose count changes, and on a declaration that has gone
// stale. Cases include parameters inside literal segments, non-enumerable branches, helpers that
// receive paths as arguments, and runtime values.
//
// consoleMachineFacing records machine-facing routes by prefix or method and path, with an
// individual reason for each.
//
// GET /healthz is not here: it is the supervisor's liveness probe and also the console's, which
// reads it (anonymous, uncached) to follow the restart a port change asks for.
var consoleMachineFacing = map[string]string{
	"/.well-known/": "discovery documents for OAuth and AuthZEN clients",
	"/livez":        "Kubernetes probe",
	"/readyz":       "Kubernetes probe",
	"/pod-readyz":   "Kubernetes probe",
	"/metrics":      "Prometheus scrape",
	"/openapi":      "API specification served to tools",
	"/v1/ssf/":      "inbound Shared Signals sent by the IdP",

	// Live boot binds these MCP protocol leaves; their clients are tools. The
	// console manages the gateway through the separate /v1/console routes.
	"/session/mcp":       "session MCP protocol: the launched tool uses its own session credential",
	"/mcp/sessions":      "agent-facing sessions orchestration MCP protocol: authorized agent or user bearer",
	"/mcp/gateway/{}/{}": "MCP gateway protocol: the MCP client presents its audience-bound credential",

	// PutConnector seals credentials before calling PutSource. DeleteConnector calls DeleteSource and
	// then removes its credentials. The console edits and deletes roster entries through these
	// connector routes. Calling the lower-level operations directly would omit sealing or leave
	// orphaned credentials. The console does use GET on the source collection, so qualify the two
	// primitive operations by method.
	"PUT /v1/console/sources":    "roster operation wrapped by PUT /v1/console/connectors, which seals credentials first",
	"DELETE /v1/console/sources": "roster operation wrapped by DELETE /v1/console/connectors, which cleans up owned credentials",

	// The console reads SCIM users and service configuration and calls access search and review
	// endpoints. Declaring their entire namespaces as machine-facing would hide real console calls.
	// Classify each operation separately.
	// ── SCIM, route by route and WITH THE METHOD, because declaring the whole namespace was
	// already refused by the guard: the console calls `GET /Users` and `GET /ServiceProviderConfig`,
	// and removes a member with `DELETE /v1/members/{id}`. Its membership model is invite →
	// roster → remove (`/v1/invites`, `/v1/members` and its DELETE). PROVISIONING (creating,
	// replacing and deleting users and groups) belongs to the IdP under RFC 7644, and a SCIM
	// client reads the discovery documents.
	//
	// User detail and group reads remain candidates for a console surface.
	// A person's and a group's own reads are the organization's SCIM client's (its identity
	// provider: Entra, Okta…), which reconciles what it provisioned; no console screen reads them.
	// The SCIM how-to names each (TestTheSCIMHowToNamesEveryEndpointASCIMClientReads).
	"GET /v1/scim/v2/Users/{}":      "read by the organization's SCIM client (its identity provider) under RFC 7644; documented in the SCIM how-to",
	"GET /v1/scim/v2/Groups":        "read by the organization's SCIM client (its identity provider) under RFC 7644; documented in the SCIM how-to",
	"GET /v1/scim/v2/Schemas":       "SCIM discovery document read by a SCIM client (RFC 7644 section 4)",
	"GET /v1/scim/v2/ResourceTypes": "SCIM discovery document read by a SCIM client (RFC 7644 section 4)",
	"POST /v1/scim/v2/Users":        "provisioned by the IdP; the console invites via /v1/invites",
	"PUT /v1/scim/v2/Users":         "provisioned by the IdP",
	"PATCH /v1/scim/v2/Users":       "provisioning: written by the IdP; the console removes the member with DELETE /v1/members/{id}",
	"DELETE /v1/scim/v2/Users":      "deprovisioning: written by the IdP; the console removes the member with DELETE /v1/members/{id}",
	"POST /v1/scim/v2/Groups":       "group provisioning by the IdP",
	"PUT /v1/scim/v2/Groups":        "group provisioning by the IdP",
	"PATCH /v1/scim/v2/Groups":      "group provisioning by the IdP",
	"DELETE /v1/scim/v2/Groups":     "group provisioning by the IdP",
	"POST /v1/scim/v2/Events":       "inbound SCIM events from the IdP",

	// A machine consumes an approval; the operator approves it through the console
	// (${BASE}/approvals list/create/get/sweep in features/governance/api.ts:102-122).
	// The bridge consumes the token: cmd/olivares/internal/approvalcore/approvalcore.go:660
	// and :705 were its only two callers in this measurement, identified by file and line.
	// Keep the FULL consume route as the key: an approvals prefix also matched cancel,
	// decisions and sweep, which the console calls. The guard identified all four overlaps.
	"POST /v1/m/governance/approvals/{}/consume": "redeemed by the approval bridge",
	"POST /v1/m/governance/breakglass/consume":   "redeemed by the Business bridge; the console grants approvals",

	// A workstation's own pull: `olivares claude-policy pull` calls it with the workstation's
	// own credential (cmd_claudepolicy_pull.go). Community answers it 501.
	"GET /v1/m/claude-policy/{}/artifact/own": "the workstation distribution agent pulls the signed policy file of its own workstation",

	// FinOps admission: the three steps of one billable effect and the reconciliation JOB.
	// Whoever reserves settles, with the handle it was answered with: the engine's own
	// gates (budgetgate.go, inferenceproxy.go, mcpgateway.go) or a connector. A hold reserved
	// from a screen and never settled is the drift the reconciliation reports. The job runs
	// on the engine's scheduler (admissionreconcile.go); the console READS the report through
	// GET /admission/reconciliation (web/src/features/finops/api.ts), which is therefore not
	// declared here.
	"POST /v1/m/finops/admission/reserve":   "first step of a billable effect: the engine's gates or a connector reserve, and whoever reserves settles",
	"POST /v1/m/finops/admission/commit":    "settles a hold at its measured cost: called by the holder of the handle, not by an operator",
	"POST /v1/m/finops/admission/release":   "returns an unused hold: called by the holder of the handle when the effect did not run",
	"POST /v1/m/finops/admission/reconcile": "the reconciliation JOB (budget write): the engine's scheduler runs it; the operator reads GET /admission/reconciliation",

	"/v1/auth/federation/": "federation start and callback use browser navigation",
	"/session/preview/": "browser-only passthrough to the session's app: session-preview.tsx loads the " +
		"URL returned by POST /v1/m/sessions/runs/{}/preview in an iframe or link, not through a typed client",
	"POST /v1/auth/token": "JWT-bearer OAuth grant: machine client, not the console agent-launch token exchange",
}

var consoleUnresolvedSites = map[string]map[string]int{
	"web/src/features/catalog/api.ts": {
		"/v1/m/catalog/{}-admissions (parameter glued to a literal within one segment)": 1,
	},
	"web/src/features/console/api.ts": {
		// Two formerly unresolved conditionals have literal branches and can now be enumerated.
		// Nonliteral branches and templates with more than two conditionals remain unresolved. Resolving
		// five ssoConfigPath call sites accounted for eighteen SSO routes and made their old declarations
		// stale.
	},
	"web/src/features/console/edition-connections-api.ts": {
		// A connection's department and subject grants are built by department() and subject()
		// from the connection's own path (one(name)), which the parser does not follow.
		"${one(name)}/grants/${encodeURIComponent(workspaceId)} (did not resolve to an absolute path)":  2,
		"${one(name)}/subjects/${kind}/${encodeURIComponent(id)} (did not resolve to an absolute path)": 2,
	},
	"web/src/features/work/api.ts": {
		// The intent determines its path at runtime.
		"intent (identifier is not a literal path constant)": 3,
	},
	"web/src/features/agentops/attach.ts": {
		// 74f86058 moved the sessions API behind lib/api/sessions: the run's SSE attach path comes from
		// runAttachPath there (`${RUNS}/${ref(r)}/attach`), a helper in another file the parser does not fold.
		// The route both sites reach, GET /v1/m/sessions/runs/{}/attach, is asserted registered by
		// TestEveryConsoleClientCallHitsARegisteredRoute.
		"runAttachPath(runRef) (stream helper: path from a CROSS-FILE helper, not resolvable here)":      1,
		"runAttachPath(opts.runRef) (stream helper: path from a CROSS-FILE helper, not resolvable here)": 1,
	},
}

// consoleFileWithheld reports whether a console source named in a declaration is absent
// because this is the exported Community tree. That tree holds no
// web/src/features/*/edition-views.tsx; the development tree and the licensed build hold
// them, so there an absent file is a real stale declaration and stays red.
func consoleFileWithheld(rel string) bool {
	if held, _ := filepath.Glob(filepath.Join("..", "..", "web", "src", "features", "*", "edition-views.tsx")); len(held) > 0 {
		return false
	}
	_, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(rel)))
	return os.IsNotExist(err)
}

// isConsoleSource says whether the census reads a file of web/src: hand-written TypeScript.
// Tests describe calls they mock; generated clients are covered by the document-vs-router
// guards. Neither is a hand-written call site.
func isConsoleSource(name string) bool {
	if !strings.HasSuffix(name, ".ts") && !strings.HasSuffix(name, ".tsx") {
		return false
	}
	return !strings.Contains(name, ".test.") && !strings.Contains(name, ".gen.")
}

// consoleSources lists the files under root the census reads, repository-relative with
// forward slashes, as the export names them.
func consoleSources(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && isConsoleSource(info.Name()) {
			rel, err := filepath.Rel(filepath.Join("..", ".."), path)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("list the console sources: %v", err)
	}
	return out
}

// withheldCountLine is the count the exporter's selection step reports for what it drops.
var withheldCountLine = regexp.MustCompile(`(?m)^edition-export withheld-count=(\d+)$`)

// consoleExportWithheld is the subset of sources the Community export withholds, as the
// exporter selects it: scripts/check-edition-export.py --filter-paths, the step
// scripts/export-public.sh runs, reads ci/edition-paths.tsv and ci/edition-export-debt.txt
// and prints every path it keeps. The exported tree holds neither file and no withheld
// source (consoleFileWithheld reads that tree the same way): there the set is empty.
func consoleExportWithheld(t *testing.T, sources []string) map[string]bool {
	t.Helper()
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv")); os.IsNotExist(err) {
		if held, _ := filepath.Glob(filepath.Join(root, "web", "src", "features", "*", "edition-views.tsx")); len(held) > 0 {
			t.Fatal("this tree holds the edition folders but not ci/edition-paths.tsv: the census cannot tell what the export withholds")
		}
		return map[string]bool{}
	}
	sel := theExportSelection(root)
	if sel.err != "" {
		t.Fatal(sel.err)
	}
	withheld := map[string]bool{}
	for _, source := range sources {
		if !sel.universe[source] {
			t.Fatalf("%s is outside the export selection this census reads (%s): add its tree to exportSelectionRoots",
				source, strings.Join(exportSelectionRoots, ", "))
		}
		if !sel.kept[source] {
			withheld[source] = true
		}
	}
	return withheld
}

// exportSelectionRoots are the trees whose export selection the censuses read: the console sources under web/src
// and the files of modules/sessions (the own-provider-account placement).
var exportSelectionRoots = []string{"web/src", "modules/sessions"}

// consoleSelection is the exporter's answer for every path under exportSelectionRoots, asked once per test binary:
// scripts/check-edition-export.py takes 8-10 s idle and longer under load, and asked once per census it pushed this
// package past its go test limit on loaded runners. err holds a failure, so every caller still fails on it.
type exportAnswer struct {
	universe map[string]bool
	kept     map[string]bool
	err      string
}

var (
	consoleSelectionOnce sync.Once
	consoleSelection     exportAnswer
)

func theExportSelection(root string) exportAnswer {
	consoleSelectionOnce.Do(func() {
		sel := &consoleSelection
		sel.universe, sel.kept = map[string]bool{}, map[string]bool{}
		var paths []string
		for _, tree := range exportSelectionRoots {
			err := filepath.Walk(filepath.Join(root, filepath.FromSlash(tree)), func(path string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() || (tree == "web/src" && !isConsoleSource(info.Name())) {
					return err
				}
				rel, err := filepath.Rel(root, path)
				if err == nil {
					paths = append(paths, filepath.ToSlash(rel))
				}
				return err
			})
			if err != nil {
				sel.err = fmt.Sprintf("list the sources of %s: %v", tree, err)
				return
			}
		}
		python, err := exec.LookPath("python3")
		if err != nil {
			sel.err = "python3 is needed to read the export's selection of console sources (scripts/check-edition-export.py)"
			return
		}
		cmd := exec.Command(python, "-I", filepath.Join("scripts", "check-edition-export.py"), "--filter-paths")
		cmd.Dir = root
		cmd.Stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			sel.err = fmt.Sprintf("the export's selection of console sources failed: %v\n%s", err, stderr.String())
			return
		}
		for _, path := range paths {
			sel.universe[path] = true
		}
		for _, line := range strings.Split(stdout.String(), "\n") {
			if line != "" {
				sel.kept[line] = true
			}
		}
		// The exporter counts what it drops; a different count is a misread of its answer.
		m := withheldCountLine.FindStringSubmatch(stderr.String())
		if m == nil {
			sel.err = "the export's selection reported no withheld count:\n" + stderr.String()
			return
		}
		dropped := 0
		for path := range sel.universe {
			if !sel.kept[path] {
				dropped++
			}
		}
		if n, _ := strconv.Atoi(m[1]); n != dropped {
			sel.err = fmt.Sprintf("the export withholds %d source(s); this census read %d", n, dropped)
		}
	})
	return consoleSelection
}

// assertWithheldSkipIsNotVacuous holds the Community skip of the client-call census to the
// export: in a tree that holds the edition folders it skips sources, every one of them a
// source the export withholds, and among them the clients of two withheld modules, the
// sandbox and the inventory, whose calls it would otherwise report. Where nothing is
// withheld (the licensed build, the exported tree) it skips nothing.
func assertWithheldSkipIsNotVacuous(t *testing.T, withheld, skipped map[string]bool) {
	t.Helper()
	for file := range skipped {
		if !withheld[file] {
			t.Errorf("the census skipped %s, which the export does not withhold", file)
		}
	}
	held, _ := filepath.Glob(filepath.Join("..", "..", "web", "src", "features", "*", "edition-views.tsx"))
	if len(withheld) == 0 {
		if len(skipped) != 0 {
			t.Errorf("the census skipped %d source(s) where the export withholds none", len(skipped))
		}
		if !carriesWithheldModules() && len(held) > 0 {
			t.Error("a Community build of a tree that holds the edition folders read no withheld console source")
		}
		return
	}
	for _, sample := range []string{"web/src/features/sandbox/api.ts", "web/src/features/inventory/api.ts"} {
		if !withheld[sample] {
			t.Errorf("%s is not among the console sources the export withholds", sample)
		} else if !skipped[sample] {
			t.Errorf("%s is withheld, yet the census skipped none of its calls: the skip no longer reaches it", sample)
		}
	}
	t.Logf("%d console source(s) the Community export withholds; the calls of %d of them were not checked against the Community routes", len(withheld), len(skipped))
}

// assertUnresolvedAreDeclared checks observations against declarations in both directions so the
// inventory also catches obsolete entries.
func assertUnresolvedAreDeclared(t *testing.T, unresolved []clientCall) {
	t.Helper()

	observed := map[string]map[string]int{}
	for _, u := range unresolved {
		f := filepath.ToSlash(u.file)
		if i := strings.Index(f, "web/src/"); i >= 0 {
			f = f[i:]
		}
		if observed[f] == nil {
			observed[f] = map[string]int{}
		}
		observed[f][u.path]++
	}

	for f, shapes := range observed {
		for shape, n := range shapes {
			expectedCount, ok := consoleUnresolvedSites[f][shape]
			if !ok {
				t.Errorf("undeclared call shape in %s: %q (%d site(s)). Resolve it or add the shape and reason to consoleUnresolvedSites.",
					f, shape, n)
				continue
			}
			if n != expectedCount {
				t.Errorf("%s: shape %q occurs %d time(s), inventory declares %d. Update the count after checking each site.",
					f, shape, n, expectedCount)
			}
		}
	}

	for f, shapes := range consoleUnresolvedSites {
		if consoleFileWithheld(f) {
			// The Community export withholds the paid console folders: a
			// declaration about a file this tree does not hold has nothing to go stale
			// against. A tree that holds the edition folders is held to every declaration,
			// and a declared file that still exists is held to its shapes in every tree.
			continue
		}
		for shape, expectedCount := range shapes {
			if observed[f][shape] == 0 {
				t.Errorf("stale declaration in %s: %q has %d declared site(s) but no longer occurs. Remove the entry.", f, shape, expectedCount)
			}
		}
	}
}

var boundRouteSnapshot struct {
	sync.Once
	routes map[string]bool
	// standIns are the namespaces an edition stand-in holds (api.EditionStandIn): this build
	// serves only the few routes the stand-in registers, the licensed build all of them.
	standIns map[string]bool
}

// The checks share one immutable production snapshot: boot runs once per process.
// Each caller receives its own map so one check cannot change another's surface.
func walkEveryRoute(t *testing.T) map[string]bool {
	t.Helper()
	boundRouteSnapshot.Do(func() { boundRouteSnapshot.routes, boundRouteSnapshot.standIns = walkBoundRoutes(t) })
	if len(boundRouteSnapshot.routes) == 0 {
		t.Fatal("the router walk found no routes at all; this test would pass vacuously")
	}
	return maps.Clone(boundRouteSnapshot.routes)
}

// editionStandInNamespaces are the namespaces the bound production composition holds with an
// edition stand-in, from the same snapshot as walkEveryRoute.
func editionStandInNamespaces(t *testing.T) map[string]bool {
	t.Helper()
	walkEveryRoute(t)
	return maps.Clone(boundRouteSnapshot.standIns)
}

// walkBoundRoutes walks the bound production composition, including edition HTTP
// wrappers. Descriptive module factories have not received their live ports yet.
// No ingest source is started and the engine's owned resources close with the test.
func walkBoundRoutes(t *testing.T) (map[string]bool, map[string]bool) {
	t.Helper()
	// The deadline only guards this census's own boot. One minute was a healthy
	// runner's budget, not a product contract: on the 2026-10-27 scheduled
	// development suite a loaded self-hosted runner spent it all inside migration v26
	// of a FRESH bootstrap (the same boot passes in ~5 s unloaded), and the
	// census died before checking a single route. Five minutes keeps
	// the guard real while costing nothing when the host is healthy.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "routes.db"), DataDir: dir,
		Version: "route-census-test", Logger: log, NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("bind production routes: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	router, ok := thisEdition.routes(eng.api.Handler(), eng, log).(chi.Routes)
	if !ok {
		t.Fatal("the production HTTP wrapper does not expose its registered routes")
	}
	routed := map[string]bool{}
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routed[method+" "+normalisePath(route)] = true
		return nil
	}); err != nil {
		t.Fatalf("walking the router: %v", err)
	}
	if len(routed) == 0 {
		t.Fatal("the router walk found no routes at all; this test would pass vacuously")
	}
	standIns := map[string]bool{}
	for _, m := range eng.editionModules {
		if standIn, ok := m.(api.EditionStandIn); ok && standIn.IsEditionStandIn() {
			standIns[m.APINamespace()] = true
		}
	}
	return routed, standIns
}

// normalisePath reduces a path to its SHAPE: every parameter — chi's {id}, OpenAPI's
// {tenant}, or a client's ${encodeURIComponent(ref)} — becomes {}, and a trailing slash
// is dropped. What a client's URL actually depends on is the shape, not the spelling.
func normalisePath(p string) string {
	var b strings.Builder
	depth := 0
	for _, c := range p {
		switch {
		case c == '{':
			if depth == 0 {
				b.WriteString("{}")
			}
			depth++
		case c == '}':
			if depth > 0 {
				depth--
			}
		case depth == 0:
			b.WriteRune(c)
		}
	}
	out := b.String()
	if len(out) > 1 {
		out = strings.TrimSuffix(out, "/")
	}
	return out
}

// parseConsoleClientCalls reads the hand-written typed clients and returns the concrete
// (method, path-shape) pairs they call, plus the sites it could not resolve.
func parseConsoleClientCalls(t *testing.T, root string) (calls []clientCall, unresolved []clientCall, rawFetches []clientCall) {
	// Identify every unchecked call by location so a moved or newly unresolved call is visible.
	var uncheckedFetches []string
	commentCalls := 0
	defer func() {
		if len(uncheckedFetches) == 0 {
			return
		}
		if commentCalls > 0 {
			// Report discarded comment examples separately from executable calls.
			t.Logf("%d call-like match(es) ignored in comments describing the API", commentCalls)
		}
		sort.Strings(uncheckedFetches)
		t.Logf("%d unchecked fetch call(s), by location:", len(uncheckedFetches))
		for _, x := range uncheckedFetches {
			t.Logf("  %s", x)
		}
	}()
	t.Helper()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !isConsoleSource(info.Name()) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text, scopedUnresolved := scopedTransportsAsHTTP(singleQuoteConsolePaths(string(src)))
		for _, call := range scopedUnresolved {
			call.file, _ = filepath.Rel(filepath.Join("..", ".."), path)
			unresolved = append(unresolved, call)
		}
		text = directAPIFetchesAsHTTP(text)
		consts := consolePathConsts(text)
		// Resolve sibling route maps after the constants their entries can interpolate.
		pathMaps := resolveRouteMaps(text, consts)
		// Rewrite each wrapper invocation as its underlying HTTP method. The parser can then resolve
		// templates, constants, path helpers and literal branches normally. Protect the definition before
		// rewriting its callers.
		for _, m := range transportFnRe.FindAllStringSubmatch(text, -1) {
			name, param, body := m[1], m[2], m[3]
			verb, ok := wrapperMethod(body, param)
			if !ok {
				continue
			}
			// The marker must omit the function name or the call matcher can rewrite the definition inside
			// the marker. The forwarding call is represented by its callers.
			if verb != "fetch" {
				forward := regexp.MustCompile(`\bhttp\.` + verb + `(?:WithMeta|Raw)?\s*(?:<[^(]*?>)?\s*\(\s*` + regexp.QuoteMeta(param) + `\s*[,)]`)
				definition := forward.ReplaceAllStringFunc(m[0], func(call string) string {
					return strings.Replace(call, "http.", "transport.", 1)
				})
				text = strings.Replace(text, m[0], definition, 1)
			}
			marker := "\x00TRANSPORTE\x00"
			text = strings.ReplaceAll(text, "function "+name, marker)
			wrapperCall := regexp.MustCompile(`(^|[^.\w$])` + regexp.QuoteMeta(name) + `\s*(?:<[^(]*?>)?\s*\(`)
			replacement := "http." + verb + "("
			if verb == "fetch" {
				replacement = "fetch("
			}
			text = wrapperCall.ReplaceAllString(text, "${1}"+replacement)
			text = strings.ReplaceAll(text, marker, "function "+name)
		}
		// Keep helpers that return sets of paths separate from single-path helpers.
		type helperMulti struct {
			params []string
			set    []string
		}
		pathFnsMulti := map[string]helperMulti{}
		for _, m := range pathFnMultiRe.FindAllStringSubmatch(text, -1) {
			set := pathSetFor(m[3])
			if len(set) == 0 {
				continue
			}
			var params []string
			for _, p := range strings.Split(m[2], ",") {
				p = strings.TrimSpace(p)
				if i := strings.IndexAny(p, "?:"); i >= 0 {
					p = strings.TrimSpace(p[:i])
				}
				if p != "" {
					params = append(params, p)
				}
			}
			pathFnsMulti[m[1]] = helperMulti{params: params, set: set}
		}
		// The supplied arguments constrain the branches. Emitting alias-dependent paths from a call that
		// passes only scope once invented an unregistered /v1/console/sso/idps/{}/idps route.
		branchesFor := func(h helperMulti, args string) []string {
			n := 0
			if strings.TrimSpace(args) != "" {
				n = len(strings.Split(args, ","))
			}
			var out []string
			for _, r := range h.set {
				possible := true
				for i := n; i < len(h.params); i++ {
					if strings.Contains(r, h.params[i]) {
						possible = false // depends on a parameter the call omits
						break
					}
				}
				if possible {
					out = append(out, r)
				}
			}
			return out
		}
		// Rewrite each intent assignment as a call with its case's method or the default method. Work
		// backward to preserve the remaining offsets.
		if d := intentDefaultRe.FindStringSubmatchIndex(text); d != nil {
			defaultMethod := text[d[2]:d[3]]
			assignments := intentPathRe.FindAllStringSubmatchIndex(text, -1)
			methods := intentMethodRe.FindAllStringSubmatchIndex(text, -1)
			for i := len(assignments) - 1; i >= 0; i-- {
				verb := defaultMethod
				nextAssignment := len(text)
				if i+1 < len(assignments) {
					nextAssignment = assignments[i+1][0]
				}
				for _, v := range methods {
					if v[0] > assignments[i][1] && v[0] < nextAssignment {
						verb = text[v[2]:v[3]]
					}
				}
				// Normalize interpolated function calls before matching arguments. Quotes inside a nullish
				// default can truncate the match and drop the rest of the path, such as /lease/acquire. Keep
				// simple constant interpolations for the constant resolver.
				expr := interpolatedCallRe.ReplaceAllString(text[assignments[i][2]:assignments[i][3]], "{}")
				text = text[:assignments[i][0]] + "http." + strings.ToLower(verb) + "(" + expr + ")" + text[assignments[i][1]:]
			}
		}
		pathFns := map[string]string{}
		for _, m := range pathFnRe.FindAllStringSubmatch(text, -1) {
			name := m[1]
			if name == "" {
				name = m[2]
			}
			pathFns[name] = m[3]
		}
		resolveConsts(consts)
		for name, body := range pathFns {
			pathFns[name] = simpleInterpRe.ReplaceAllStringFunc(body, func(s string) string {
				if v, ok := consts[simpleInterpRe.FindStringSubmatch(s)[1]]; ok {
					return v
				}
				return s
			})
		}
		// Substitute a helper INVOCATION wherever it appears: ${nhiPath(ref)}/events
		// becomes the helper body followed by /events.
		expandFns := func(s string) string {
			return callFnRe.ReplaceAllStringFunc(s, func(m string) string {
				if body, ok := pathFns[callFnRe.FindStringSubmatch(m)[1]]; ok {
					return body
				}
				return m
			})
		}
		rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
		// Resolve raw fetch paths with the same constants and helpers as typed calls, without assigning
		// an HTTP method.
		for _, loc := range consoleStreamRe.FindAllStringSubmatchIndex(text, -1) {
			if inComment(text, loc[0]) {
				commentCalls++
				continue
			}
			raw := text[loc[2]:loc[3]]
			var p string
			if strings.HasPrefix(raw, "'") || strings.HasPrefix(raw, "`") {
				p = expandFns(raw[1 : len(raw)-1])
			} else if value, ok := consts[raw]; ok {
				p = value
			} else {
				value, ok := consoleImportedPath(t, path, string(src), raw, false)
				if !ok {
					continue
				}
				p = value
			}
			// Collapse interpolations before splitting off the query. A question mark in a ternary or a
			// nullish default belongs to the interpolation. Splitting there would leave an unmatched opening
			// brace and a literal dollar sign in the route.
			p = interpRe.ReplaceAllString(p, "{}")
			p = strings.SplitN(p, "?", 2)[0]
			if !strings.HasPrefix(p, "/v1/") {
				continue
			}
			rawFetches = append(rawFetches, clientCall{
				method: "",
				path:   normalisePath(p),
				file:   rel,
				line:   1 + strings.Count(text[:loc[0]], "\n"),
			})
		}
		for _, loc := range consoleStreamOpaqueRe.FindAllStringSubmatchIndex(text, -1) {
			if inComment(text, loc[0]) {
				commentCalls++
				continue
			}
			expr := text[loc[2]:loc[3]]
			name := strings.SplitN(expr, "(", 2)[0]
			tail := strings.TrimSpace(text[loc[3]:])
			complete := strings.HasPrefix(tail, ",") || strings.HasPrefix(tail, "}")
			if p, ok := consoleImportedPath(t, path, string(src), name, true); ok && complete {
				p = interpRe.ReplaceAllString(p, "{}")
				p = strings.SplitN(p, "?", 2)[0]
				p = normalisePath(p)
				if !gluedParamSegment(p) {
					rawFetches = append(rawFetches, clientCall{
						path: p, file: rel, line: 1 + strings.Count(text[:loc[0]], "\n"),
					})
					continue
				}
			}
			unresolved = append(unresolved, clientCall{
				method: "",
				path:   text[loc[2]:loc[3]] + " (stream helper: path from a CROSS-FILE helper, not resolvable here)",
				file:   rel,
				line:   1 + strings.Count(text[:loc[0]], "\n"),
			})
		}
		for _, loc := range consoleFetchRe.FindAllStringSubmatchIndex(text, -1) {
			if inComment(text, loc[0]) {
				commentCalls++
				continue
			}
			raw := text[loc[2]:loc[3]]
			var p string
			if strings.HasPrefix(raw, "`") {
				p = expandFns(raw[1 : len(raw)-1])
				p = simpleInterpRe.ReplaceAllStringFunc(p, func(s string) string {
					name := simpleInterpRe.FindStringSubmatch(s)[1]
					if v, ok := consts[name]; ok {
						return v
					}
					return s
				})
			} else {
				p = raw[1 : len(raw)-1]
			}
			p = strings.SplitN(p, "?", 2)[0]
			if !strings.HasPrefix(p, "/v1/") {
				// Track relative URLs, external URLs and unresolved templates separately. A raw fetch with a
				// nested template literal can end the match early, so discarded paths must remain visible in the
				// report.
				if strings.Contains(raw, "${") {
					uncheckedFetches = append(uncheckedFetches,
						"(no empieza por /v1/) "+rel+":"+strconv.Itoa(1+strings.Count(text[:loc[0]], "\n")))
				}
				continue
			}
			// Use the same normalization as typed calls. Interpolated IDs become route parameters. Strip a
			// final interpolation attached to the segment as a query suffix, preserving a parameter preceded
			// by a slash.
			p = trailingInterpRe.ReplaceAllString(p, "$1")
			shaped := normalisePath(interpRe.ReplaceAllString(p, "{}"))
			// A parameter attached to a literal within one segment can represent an enumerated route. Record
			// the unresolved call explicitly.
			if gluedParamSegment(shaped) {
				// Nested template literals also reach this branch when their inner backtick truncates an export
				// path. An injected typo in such a path would escape the resolved-route check.
				uncheckedFetches = append(uncheckedFetches,
					shaped+"   "+rel+":"+strconv.Itoa(1+strings.Count(text[:loc[0]], "\n")))
				// Record the reachable export path separately. A query suffix can prevent exact verification even
				// when the console demonstrably calls the base route. Keeping the two counts distinct avoids
				// reporting a missing screen for that download.
				if base := strings.TrimSuffix(shaped, "${}"); base != shaped && strings.HasPrefix(base, "/v1/") {
					rawFetches = append(rawFetches, clientCall{
						method: "", path: normalisePath(base), file: rel,
						line: 1 + strings.Count(text[:loc[0]], "\n"),
					})
				}
				continue
			}
			rawFetches = append(rawFetches, clientCall{
				method: "",
				path:   shaped,
				file:   rel,
				line:   1 + strings.Count(text[:loc[0]], "\n"),
			})
		}
		for _, loc := range consoleAPIRe.FindAllStringSubmatchIndex(text, -1) {
			if inComment(text, loc[0]) {
				commentCalls++
				continue
			}
			method := strings.ToUpper(text[loc[2]:loc[3]])
			raw := text[loc[4]:loc[5]]
			line := 1 + strings.Count(text[:loc[0]], "\n")
			c := clientCall{method: method, file: rel, line: line}
			// Apply the normalization tail to every branch. An early return after expanding a conditional
			// once left query strings and encoded ID expressions on the emitted paths.
			emitCall := func(p string, c clientCall) {
				// A QUERY STRING is not part of the route.
				if i := strings.IndexByte(p, '?'); i >= 0 {
					p = p[:i]
				}
				// A remaining ${...} is a path PARAMETER; normalise it to the same {}
				// shape the router walk uses so a dynamic route still gets checked.
				shaped := normalisePath(interpRe.ReplaceAllString(p, "{}"))
				// A parameter GLUED to literal text in one segment (`${kind}-admissions`)
				// is an enum the router spells out in full (mcp-admissions,
				// connector-admissions). {} would never match those, so report instead of
				// crying wolf.
				if gluedParamSegment(shaped) {
					c.path = shaped + " (parameter glued to a literal within one segment)"
					unresolved = append(unresolved, c)
					return
				}
				c.path = shaped
				calls = append(calls, c)
			}
			var p string
			switch {
			case strings.HasPrefix(raw, "`"):
				p = expandFns(raw[1 : len(raw)-1])
				p = simpleInterpRe.ReplaceAllStringFunc(p, func(s string) string {
					name := simpleInterpRe.FindStringSubmatch(s)[1]
					if v, ok := consts[name]; ok {
						return v
					}
					return s
				})
			case strings.HasPrefix(raw, "'"):
				p = raw[1 : len(raw)-1]
			default:
				// http.get(WORK_ITEMS) or http.get(nhiPath(ref)) — the call regex captures
				// the bare name either way, so both maps are consulted.
				v, ok := consts[raw]
				if !ok {
					v, ok = pathFns[raw]
				}
				if !ok {
					// Emit each possible helper result through the common normalization path. The matcher does not
					// capture these arguments, so consider all parameters available. The registered-route test
					// validates each emitted call.
					if h, exists := pathFnsMulti[raw]; exists {
						for _, r := range h.set {
							emitCall(r, c)
						}
						continue
					}
				}
				if !ok {
					// A runtime key can select any path in this map. Emit every sibling path so the router test
					// checks each one.
					base := raw
					if i := strings.IndexByte(base, '['); i > 0 {
						base = base[:i]
					}
					if set, exists := pathMaps[base]; exists {
						for _, r := range set {
							emitCall(r, c)
						}
						continue
					}
				}
				if !ok {
					c.path = raw + " (identifier is not a literal path constant)"
					unresolved = append(unresolved, c)
					continue
				}
				p = v
			}
			// Substitute each possible helper result and preserve the remainder of the template for that
			// branch.
			if m := callFnRe.FindStringSubmatch(p); m != nil {
				if h, exists := pathFnsMulti[m[1]]; exists {
					for _, r := range branchesFor(h, m[2]) {
						emitCall(strings.Replace(p, m[0], r, 1), c)
					}
					continue
				}
			}
			// Expand the helper before requiring an absolute path. At this point the unexpanded template can
			// begin with the helper expression.
			if !strings.HasPrefix(p, "/") {
				c.path = p + " (did not resolve to an absolute path)"
				unresolved = append(unresolved, c)
				continue
			}
			// A CONDITIONAL inside the template picks between literal alternatives
			// (`${active ? 'enable' : 'disable'}`, `${ack ? '?acknowledge=true' : ''}`).
			// The router registers those literally, so a {} placeholder would not match
			// and would look like a missing route. We cannot enumerate the branches, so
			// we report instead of crying wolf. This is checked BEFORE the query strip
			// below, because the `?` of a ternary is not the `?` of a query string and
			// stripping at it truncates the path mid-expression.
			if hasConditionalInterpolation(p) {
				// Enumerate both literal branches so their routes count as covered.
				if branches := expandLiteralTernaries(p); branches != nil {
					for _, r := range branches {
						emitCall(r, c)
					}
					continue
				}
				c.path = p + " (conditional interpolation: cannot enumerate the branches)"
				unresolved = append(unresolved, c)
				continue
			}
			emitCall(p, c)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	return calls, unresolved, rawFetches
}

// Build-specific declarations use the same stale-entry checks as the JSON register.
var consoleEditionSeams []consoleSeam

func loadConsoleSeams(t *testing.T) []consoleSeam {
	t.Helper()
	b, err := os.ReadFile(consoleSeamsPath)
	if err != nil {
		t.Fatalf("reading the declared-seam register %s: %v", consoleSeamsPath, err)
	}
	var doc struct {
		Seams []consoleSeam `json:"seams"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parsing %s: %v", consoleSeamsPath, err)
	}
	doc.Seams = append(doc.Seams, consoleEditionSeams...)
	for i, s := range doc.Seams {
		if strings.TrimSpace(s.Reason) == "" || strings.TrimSpace(s.Owner) == "" {
			t.Errorf("seam %d (%s %s) has no reason/owner: an undeclared reason is an allow-list, "+
				"and an allow-list is how the next 404 gets in", i, s.Method, s.Path)
		}
	}
	return doc.Seams
}

// TestEveryEngineRouteHasAConsoleSurface checks coverage from the router toward the console. The
// forward check can pass when the console calls nothing. The namespace report lists routes but
// cannot fail on a regression. Hold the number of uncalled routes to a measured ceiling and
// identify the routes behind each change.
func TestEveryEngineRouteHasAConsoleSurface(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	// Include raw fetch callers. An earlier count discarded them, reporting exports and streams as
	// uncovered even though the forward check verified them against the router.
	calls, unresolved, rawFetches := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))

	// The exported Community tree does not carry the console folders the export withholds, so
	// a route only those folders call has no caller there, although the Community build still
	// registers it. The development tree reads its sources as the export will (the exporter's
	// own selection, consoleExportWithheld) and checks every such route
	// (checkWithheldConsoleCallers). The exported tree holds the same declarations and sees its
	// own callers, so it bounds what the shipped console leaves uncovered
	// (checkExportedConsoleCallers). The licensed build carries every folder and has nothing to check.
	exported := exportedTree()
	var withheld map[string]bool
	if !exported && !carriesWithheldModules() {
		withheld = consoleExportWithheld(t, consoleSources(t, filepath.Join("..", "..", "web", "src")))
	}

	// Distinguish routes with no resolved caller from those whose callers the parser cannot
	// attribute. The SSO helper alone accounted for seventeen apparent gaps in an earlier count. A
	// route with no resolved caller may be served by one of the unresolved sites. Report each
	// population independently.
	unresolvedCount := len(unresolved)

	// Require positive evidence that the parser found clients before interpreting the uncovered
	// count.
	if len(calls) == 0 {
		t.Fatal("the parser found zero client calls: coverage cannot be measured")
	}

	called := consoleCalledRoutes(calls).servedBy(routed)
	deferredTouched := map[string]bool{}
	isDeferredOperatorSurface := func(key string) (string, bool) {
		reason, ok := deferredSurfaces[key]
		if ok {
			deferredTouched[key] = true
		}
		return reason, ok
	}

	byNamespace := map[string][]string{}
	// Machine-facing operations include identity provisioning, probes, metrics, discovery documents
	// and signals. Require a reason for every declaration. Refuse a stale prefix and any
	// machine-facing operation with a resolved console call.
	matchedMachineRoutes := map[string]bool{}
	// A key containing a space matches method and path. Other keys are path prefixes. The same SCIM
	// collection can serve a console read and an identity provider write.
	machineFacing := func(key string) (string, bool) {
		routePath := key
		if i := strings.IndexByte(key, ' '); i >= 0 {
			routePath = key[i+1:]
		}
		for pref, reason := range consoleMachineFacing {
			subject := routePath
			if strings.ContainsRune(pref, ' ') {
				subject = key
			}
			matches := strings.HasPrefix(subject, pref)
			if strings.ContainsRune(pref, ' ') {
				// Method-qualified operations end at a path segment: /token
				// must not classify the separate /token-exchange operation.
				matches = subject == pref || strings.HasPrefix(subject, pref+"/")
			}
			if matches {
				matchedMachineRoutes[pref] = true
				return reason, true
			}
		}
		return "", false
	}
	for key := range routed {
		if reason, ok := isDeferredOperatorSurface(key); ok && called.has(key) {
			t.Errorf("%s has a resolved console call but remains declared as deferred (%s): remove the stale declaration",
				key, reason)
		}
		if _, ok := machineFacing(key); ok && called.has(key) {
			t.Errorf("the console calls %s, which is declared machine-facing: check the caller and the classification", key)
		}
	}
	// A build that does not carry the withheld modules (the Community build, and its export)
	// registers no route of one (FinOps, for one), or only the few an edition stand-in serves
	// (the models key references): a declaration in a namespace with no registered route, or
	// in a stand-in's, describes the licensed build there. The licensed build checks them all.
	registeredNamespace := map[string]bool{}
	for key := range routed {
		registeredNamespace[routeNamespace(key)] = true
	}
	standIns := editionStandInNamespaces(t)
	withheldNamespace := func(key string) bool {
		ns := routeNamespace(key)
		return !carriesWithheldModules() && (!registeredNamespace[ns] || standIns[ns])
	}
	for pref := range consoleMachineFacing {
		if !matchedMachineRoutes[pref] && !withheldNamespace(pref) {
			t.Errorf("machine-facing prefix %q no longer matches any registered route", pref)
		}
	}
	for key := range deferredSurfaces {
		if !deferredTouched[key] && !withheldNamespace(key) {
			t.Errorf("deferred console operation %q is no longer registered: remove or correct the stale declaration", key)
		}
	}

	// Raw downloads and streams provide a console surface for the path. Their method may be selected
	// in a separate options object.
	rawFetchPaths := map[string]bool{}
	for _, f := range rawFetches {
		rawFetchPaths[f.path] = true
	}
	pathOf := func(key string) string {
		if i := strings.IndexByte(key, ' '); i >= 0 {
			return key[i+1:]
		}
		return key
	}

	uncovered, machineCount, deferredCount, rawCovered := 0, 0, 0, 0
	var uncoveredKeys []string
	for key := range routed {
		if called.has(key) {
			continue
		}
		if _, ok := isDeferredOperatorSurface(key); ok {
			deferredCount++
			continue
		}
		if _, ok := machineFacing(key); ok {
			machineCount++
			continue
		}
		if rawFetchPaths[pathOf(key)] {
			rawCovered++
			continue
		}
		uncovered++
		uncoveredKeys = append(uncoveredKeys, key)
		ns := routeNamespace(key)
		byNamespace[ns] = append(byNamespace[ns], key)
	}

	names := make([]string, 0, len(byNamespace))
	for ns := range byNamespace {
		names = append(names, ns)
	}
	sort.Slice(names, func(i, j int) bool {
		if len(byNamespace[names[i]]) != len(byNamespace[names[j]]) {
			return len(byNamespace[names[i]]) > len(byNamespace[names[j]])
		}
		return names[i] < names[j]
	})
	for _, ns := range names {
		sort.Strings(byNamespace[ns])
		t.Logf("without a resolved call — %s (%d): %s", ns, len(byNamespace[ns]),
			strings.Join(byNamespace[ns], ", "))
	}
	if rawCovered > 0 {
		t.Logf("%d route(s) reached by raw downloads or streams, checked independently of method", rawCovered)
	}
	if machineCount > 0 {
		t.Logf("%d machine-facing route(s) excluded from the operator surface", machineCount)
	}
	if deferredCount > 0 {
		t.Logf("%d individually declared REST/SDK operator route(s) deferred from the console", deferredCount)
	}
	t.Logf("%d of %d registered route(s) have no resolved console call. %d unresolved call site(s) may cover some of them.",
		uncovered, len(routed), unresolvedCount)

	// Check that the warning still has an observed cause. The companion test maintains the inventory
	// of unresolved call sites and their reasons.
	if unresolvedCount == 0 {
		t.Fatal("zero unresolved call sites: verify whether the parser now resolves all sites or has stopped finding them")
	}

	if withheld != nil {
		checkWithheldConsoleCallers(t, routed, called, rawFetchPaths, calls, rawFetches, withheld,
			func(key string) bool { _, ok := deferredSurfaces[key]; return ok },
			func(key string) bool { _, ok := machineFacing(key); return ok })
	}

	budget := consoleUncoveredBudget
	if carriesWithheldModules() {
		budget = licensedConsoleUncoveredBudget
	}
	if exported {
		// Not the dev tree's ratchet (it counts routes the withheld folders call), but the same
		// question asked of this tree's own callers.
		checkExportedConsoleCallers(t, routed, called, rawFetchPaths, uncoveredKeys, budget)
		return
	}
	if uncovered > budget {
		t.Errorf("%d routes have no console surface, ceiling %d. Review the missing callers listed above.", uncovered, budget)
	}
}

// checkWithheldConsoleCallers holds the development tree's Community build to the console the
// export carries. A route is lost to the export when this tree's console calls it but no source
// the export carries does (and it is neither deferred nor machine-facing). A lost route of a
// namespace the shipped console calls nothing of counts on its own: the export withholds that
// namespace's console whole. A lost route of a namespace the shipped console does call must be
// declared in consoleWithheldCallerRoutes with its reason, so the Community console never loses a
// control unnoticed. A declaration of a route that is not lost, or that sits in a namespace that
// counts on its own, is stale and fails too.
func checkWithheldConsoleCallers(
	t *testing.T,
	routed, called, rawFetchPaths map[string]bool,
	calls, rawFetches []clientCall,
	withheld map[string]bool,
	deferred, machine func(string) bool,
) {
	t.Helper()
	pathOf := func(key string) string {
		if i := strings.IndexByte(key, ' '); i >= 0 {
			return key[i+1:]
		}
		return key
	}
	calledShipped, fetchShipped := map[string]bool{}, map[string]bool{}
	for _, c := range calls {
		if !withheld[filepath.ToSlash(c.file)] {
			calledShipped[c.method+" "+c.path] = true
		}
	}
	for _, f := range rawFetches {
		if !withheld[filepath.ToSlash(f.file)] {
			fetchShipped[f.path] = true
		}
	}
	shippedNamespace := map[string]bool{}
	var lost []string
	for key := range routed {
		if calledShipped[key] || fetchShipped[pathOf(key)] {
			shippedNamespace[routeNamespace(key)] = true
			continue
		}
		if (called[key] || rawFetchPaths[pathOf(key)]) && !deferred(key) && !machine(key) {
			lost = append(lost, key)
		}
	}
	sort.Strings(lost)
	withheldFolder := func(folder string) bool {
		for path := range withheld {
			if strings.HasPrefix(path, "web/src/"+folder+"/") {
				return true
			}
		}
		return false
	}
	declarations := make(map[string]string, len(consoleWithheldCallerRoutes))
	for _, row := range consoleWithheldCallerRoutes {
		if _, twice := declarations[row[0]]; twice {
			t.Errorf("consoleWithheldCallerRoutes declares %s twice", row[0])
		}
		declarations[row[0]] = row[1]
	}
	whole, declared := map[string]int{}, map[string]int{}
	isLost := map[string]bool{}
	for _, key := range lost {
		isLost[key] = true
		ns := routeNamespace(key)
		if !shippedNamespace[ns] {
			whole[ns]++
			continue
		}
		if _, ok := declarations[key]; !ok {
			t.Errorf("%s: the Community console calls other routes of %q, but only a folder the export "+
				"withholds calls this one. Give it a caller the export carries, or declare it in "+
				"consoleWithheldCallerRoutes with the reason Community has no control for it", key, ns)
			continue
		}
		declared[ns]++
	}
	for key, reason := range declarations {
		switch {
		case strings.TrimSpace(reason) == "":
			t.Errorf("consoleWithheldCallerRoutes declares %s without a reason", key)
		case !isLost[key]:
			t.Errorf("consoleWithheldCallerRoutes declares %s, which is not a route only withheld folders call: remove the entry", key)
		case !shippedNamespace[routeNamespace(key)]:
			t.Errorf("consoleWithheldCallerRoutes declares %s, whose namespace the export withholds whole and counts on its own: remove the entry", key)
		default:
			for _, folder := range reasonFolder.FindAllString(reason, -1) {
				if !withheldFolder(folder) {
					t.Errorf("consoleWithheldCallerRoutes declares %s with a reason naming %s, but the export withholds no console source there: correct the reason", key, folder)
				}
			}
		}
	}
	t.Logf("%d route(s) lost to the export: by namespace withheld whole %v; declared, of namespaces the Community console calls, %v",
		len(lost), whole, declared)
}

// checkExportedConsoleCallers bounds what the exported tree's console leaves uncovered. This tree
// does not hold the withheld folders, but it holds both inputs the question needs: the shipped
// callers (called, rawFetchPaths) and consoleWithheldCallerRoutes, which ships with this test. Every
// uncovered route must be one of:
//   - in a namespace the shipped console calls nothing of (the export withholds that console whole);
//   - declared in consoleWithheldCallerRoutes;
//   - one of at most budget others (consoleUncoveredBudget).
//
// Every declared entry must also be uncovered here, in a namespace the shipped console calls. The
// development tree decides which routes are lost to the export from what it reads; this check
// asks the export itself, so a declaration the export contradicts fails here and not only on the
// next batch. What it does not do: a route the export loses inside a namespace that has no
// declared entry and no shipped caller is accepted as withheld whole, and the development tree
// reports it only when its own shipped files call that namespace.
func checkExportedConsoleCallers(
	t *testing.T,
	routed, called, rawFetchPaths map[string]bool,
	uncovered []string,
	budget int,
) {
	t.Helper()
	shipped := map[string]bool{}
	for key := range routed {
		path := key
		if i := strings.IndexByte(key, ' '); i >= 0 {
			path = key[i+1:]
		}
		if called[key] || rawFetchPaths[path] {
			shipped[routeNamespace(key)] = true
		}
	}
	declared := make(map[string]bool, len(consoleWithheldCallerRoutes))
	for _, row := range consoleWithheldCallerRoutes {
		declared[row[0]] = true
	}
	isUncovered := make(map[string]bool, len(uncovered))
	whole, declaredHere := 0, 0
	var others []string
	for _, key := range uncovered {
		isUncovered[key] = true
		switch {
		case declared[key]:
			declaredHere++
		case !shipped[routeNamespace(key)]:
			whole++
		default:
			others = append(others, key)
		}
	}
	sort.Strings(others)
	stale := make([]string, 0, len(declared))
	for key := range declared {
		stale = append(stale, key)
	}
	sort.Strings(stale)
	for _, key := range stale {
		switch {
		case !isUncovered[key]:
			t.Errorf("consoleWithheldCallerRoutes declares %s, but the exported tree's console has a caller for it "+
				"or does not register it: remove the entry", key)
		case !shipped[routeNamespace(key)]:
			t.Errorf("consoleWithheldCallerRoutes declares %s, but the exported tree's console calls nothing in "+
				"namespace %q: the development tree and the export disagree about what ships", key, routeNamespace(key))
		}
	}
	if len(others) > budget {
		t.Errorf("exported tree: %d route(s) without a console call are in a namespace the shipped console calls, "+
			"are not declared in consoleWithheldCallerRoutes and exceed consoleUncoveredBudget %d: %s",
			len(others), budget, strings.Join(others, ", "))
	}
	t.Logf("exported tree: %d route(s) without a resolved console call: %d in namespaces the shipped console "+
		"does not call, %d declared, %d others (budget %d)", len(uncovered), whole, declaredHere, len(others), budget)
}

// reasonFolder finds the console folders (features/<name>) a declaration's reason names.
var reasonFolder = regexp.MustCompile(`features/[a-z][a-z0-9-]*`)

// routeNamespace names the namespace of a "METHOD /path" key as the census groups it.
func routeNamespace(key string) string {
	if parts := strings.Split(key, "/"); len(parts) > 3 && strings.HasPrefix(parts[1], "v1") {
		if parts[2] == "m" {
			return parts[3]
		}
		return parts[2]
	}
	return "core"
}

// consoleUncoveredBudget caps registered routes without a console caller. Measure the merged tree
// instead of taking a budget from either parent or copying an old count from a comment. At
// f862d9494 the count was 52, dropping to 51 when the preview call was added. Lowering the
// ceiling to 50 then failed and named the routes. Later the two direct apiFetch calls for memory
// import and restore upload brought the count from 39 to 37. Removing the import call raised it
// to 38 and failed the gate.
// It then drops to 35: the three session routes with no console caller, which the CLI serves, are
// declared in consoleDeferredOperatorSurface.
//
// It drops to 30 once the census reads the console the Community export carries
// (checkWithheldConsoleCallers): the development tree's Community build then leaves 31 routes
// without a caller (302 exported less the 271 lost to the export), and the workspace file search
// gained its console caller in the batch that followed. The exported tree reads the same constant
// as the bound on its undeclared routes in namespaces the shipped console calls
// (checkExportedConsoleCallers).
const consoleUncoveredBudget = 30

// licensedConsoleUncoveredBudget keeps the licensed build at the value it last passed: this
// census has not been measured there since the edition cut.
const licensedConsoleUncoveredBudget = 35

// The reasons of consoleWithheldCallerRoutes: each names the withheld console folder that calls
// the route and the edition its placement row gives it.
const (
	withheldAlerting          = "the alerting console (features/alerting, Engineer) manages notification destinations"
	withheldSharedVaults      = "the shared vaults section (features/shared-vaults, Business) lists, makes and shares vaults; Community answers these routes 501 business_required"
	withheldSourceDiff        = "the source bindings console (features/source-diff, Engineer) compares sources"
	withheldPolicyDecision    = "the policy decision point is driven from the managed-policy and access-map consoles (features/claude-policy and features/access-map, Engineer)"
	withheldObservability     = "the local traces and metrics console (features/observability, Engineer) reads it"
	withheldProtocolBindings  = "the protocol bindings console (features/protocol-bindings, Engineer) is the caller; a Community build answers it 403 edition_required"
	withheldMCPServerWrites   = "the MCP server controls (features/console/edition-mcp-*, Engineer) add, configure, test and switch a server and the sessions' tools; the Community console lists and removes what is stored"
	withheldSharedProviders   = "Add profile and Create account (features/agent-tools/edition-* and features/agentops/edition-*, Engineer) make an account nobody owns; a person's own account (.../provider-accounts/mine) stays in every edition"
	withheldWork              = "features/work (Engineer) is the console for work items, assignments, decisions and leases"
	withheldCommunications    = "features/communications (Engineer) is the console for channels, delivery, inbox and handoffs"
	withheldCockpit           = "features/cockpit (Engineer) reads the cross-session cockpit"
	withheldSecretGrants      = "features/first-hour/edition-secret-grants-api.ts (Engineer) writes the stored session secret and its grant"
	withheldSSOWrites         = "the SSO provider form (features/console/sso-form.tsx and sso-api.ts, Business) configures and tests a provider; the Business build retains stored configuration under a lower license"
	withheldSSOStored         = "the single provider tab (features/console/sso-tab.tsx and sso-api.ts, Business) reads and removes a stored provider, also under a lower license; a Community build answers 403 edition_required naming Business"
	withheldNHILifecycle      = "the non-human identity lifecycle (features/identity/nhi-api.ts, Business) lists, reads and governs agent identities; M7 remediation stays in the licensed build with the store"
	withheldStoredNHI         = "features/identity/stored-nhi-remediation-api.ts (Engineer) remediates a stored non-human identity"
	withheldGroupManagement   = "features/agent-groups (Business) authors groups and their memberships"
	withheldFolderGrantWrites = "features/folder-grants (Engineer) creates a folder grant"
	withheldWorkAttachments   = "features/work (Engineer) lists, attaches and detaches the sessions of a work item"
)

// withheldInheritanceFilters is the reason of the inheritance-filter routes, declared on its own so
// the aligned block above keeps its columns.
const withheldInheritanceFilters = "grant inheritance filters (features/console/roles-filters-*, Business) mount under Roles through the InheritanceFilters edition slot; the Community console holds neither the section nor its client"

// withheldSessionSchedules is the reason of the five schedule routes the Schedules page calls.
const withheldSessionSchedules = "the Schedules page (features/session-schedules, Engineer) lists, pauses, resumes, starts and deletes the recurring schedules of sessions"

// consoleWithheldCallerRoutes declares each route of a namespace the Community console calls
// whose only console caller sits in a folder the export withholds, as {route, reason}.
// checkWithheldConsoleCallers fails on a lost route missing here, on an entry that is not lost
// and on a route declared twice. One line per route and no aligned columns, so two changes that
// add entries at different places merge without touching each other's lines.
var consoleWithheldCallerRoutes = [][2]string{
	{"GET /v1/m/sessions/schedules", withheldSessionSchedules},
	{"DELETE /v1/m/sessions/schedules/{}", withheldSessionSchedules},
	{"POST /v1/m/sessions/schedules/{}/pause", withheldSessionSchedules},
	{"POST /v1/m/sessions/schedules/{}/resume", withheldSessionSchedules},
	{"POST /v1/m/sessions/schedules/{}/run-now", withheldSessionSchedules},
	{"GET /v1/m/sessions/work-items/{}/session-attachments", withheldWorkAttachments},
	{"PUT /v1/m/sessions/work-items/{}/session-attachments/{}", withheldWorkAttachments},
	{"DELETE /v1/m/sessions/work-items/{}/session-attachments/{}", withheldWorkAttachments},
	{"POST /v1/m/governance/nhi/{}/offboard", withheldStoredNHI},
	{"POST /v1/m/governance/nhi/{}/offboard/finalize", withheldStoredNHI},
	{"POST /v1/m/governance/nhi/{}/rotate", withheldStoredNHI},
	{"POST /v1/agent-groups", withheldGroupManagement},
	{"POST /v1/m/governance/rbac/grants", withheldFolderGrantWrites},
	{"DELETE /v1/console/notify-destinations", withheldAlerting},
	{"GET /v1/m/governance/vaults", withheldSharedVaults},
	{"POST /v1/m/governance/vaults", withheldSharedVaults},
	{"GET /v1/m/governance/vaults/{}/shares", withheldSharedVaults},
	{"GET /v1/m/governance/vaults/{}/candidates", withheldSharedVaults},
	{"PUT /v1/m/governance/vaults/{}/shares", withheldSharedVaults},
	{"DELETE /v1/m/governance/vaults/{}/shares", withheldSharedVaults},
	{"GET /v1/console/notify-destinations", withheldAlerting},
	{"POST /v1/console/notify-destinations/test", withheldAlerting},
	{"PUT /v1/console/notify-destinations", withheldAlerting},
	{"GET /v1/console/sources/diff", withheldSourceDiff},
	{"DELETE /v1/m/governance/pdp/active", withheldPolicyDecision},
	{"GET /v1/m/governance/pdp/active", withheldPolicyDecision},
	{"GET /v1/m/governance/pdp/tests", withheldPolicyDecision},
	{"GET /v1/m/governance/pdp/versions", withheldPolicyDecision},
	{"GET /v1/m/governance/pdp/versions/{}", withheldPolicyDecision},
	{"POST /v1/m/governance/pdp/dry-run", withheldPolicyDecision},
	{"POST /v1/m/governance/pdp/explain", withheldPolicyDecision},
	{"POST /v1/m/governance/pdp/publish", withheldPolicyDecision},
	{"POST /v1/m/governance/pdp/rollback", withheldPolicyDecision},
	{"POST /v1/m/governance/pdp/validate", withheldPolicyDecision},
	{"GET /v1/m/governance/rbac/inheritance-filters", withheldInheritanceFilters},
	{"POST /v1/m/governance/rbac/inheritance-filters", withheldInheritanceFilters},
	{"DELETE /v1/m/governance/rbac/inheritance-filters/{}", withheldInheritanceFilters},
	{"GET /v1/m/observability/ingestion-health", withheldObservability},
	{"GET /v1/m/observability/traces", withheldObservability},
	{"GET /v1/m/observability/traces/{}", withheldObservability},
	{"GET /v1/m/sessions/protocol-binding-specs", withheldProtocolBindings},
	{"GET /v1/m/sessions/protocol-binding-specs/{}", withheldProtocolBindings},
	{"GET /v1/m/sessions/protocol-bindings", withheldProtocolBindings},
	{"POST /v1/m/consoleviews/access-requests", "features/tab-access-requests/api.ts (Business) asks for access to a tab; Community has no control for it"},
	{"GET /v1/m/sessions/usage/connections", "features/models/api.ts (Business) reads the connections each person used for Usage › People; Community has no Usage page"},
	{"GET /v1/m/sessions/usage/secrets", "features/models/api.ts (Engineer) reads the caller's own uses of secrets for Usage; Community has no Usage page"},
	{"GET /v1/m/sessions/protocol-bindings/{}", withheldProtocolBindings},
	{"POST /v1/m/sessions/protocol-binding-specs", withheldProtocolBindings},
	{"POST /v1/m/sessions/protocol-binding-specs/{}/activate", withheldProtocolBindings},
	{"POST /v1/m/sessions/protocol-binding-specs/{}/disable", withheldProtocolBindings},
	{"POST /v1/m/sessions/protocol-bindings/{}/reconcile", withheldProtocolBindings},
	{"POST /v1/console/mcp-gateway/servers", withheldMCPServerWrites},
	{"POST /v1/console/mcp-gateway/servers/{}/test", withheldMCPServerWrites},
	{"PUT /v1/console/mcp-gateway/servers/{}", withheldMCPServerWrites},
	{"PUT /v1/console/mcp-gateway/session-tools", withheldMCPServerWrites},
	{"POST /v1/m/sessions/provider-accounts", withheldSharedProviders},
	{"GET /v1/m/sessions/providers/{}", "the source bindings form (features/sourcescope, Engineer) reads the provider key a binding names, to say that it is shared; the providers screen reads the list"},
	{"GET /v1/agent-groups", withheldGroupManagement},
	{"GET /v1/groups", withheldGroupManagement},
	{"POST /v1/groups", withheldGroupManagement},
	{"GET /v1/console/reach", "features/reach computes a person at Engineer; features/organization-reach computes groups and departments at Business (M6)"},
	{"GET /v1/m/sessions/usage", "features/usage and features/models read totals across sessions at Engineer (U2)"},
	{"GET /v1/m/sessions/usage/limits", "features/usage/limits.ts reads each person's limits for Usage › People and Usage › Accounts at Engineer (U3)"},
	{"PUT /v1/m/sessions/usage/limits", "features/usage/limits.ts sets one's own limit at Engineer, another person's at Business (U3, U5)"},
	{"DELETE /v1/m/sessions/usage/limits/{}", "features/usage/limits.ts removes one's own limit, and for an administrator any person's, at Engineer (U3)"},
	{"POST /v1/m/governance/agents", "features/identity registers non-human identities in Business (M5)"},
	{"POST /v1/m/governance/agents/{}/identity", "features/governance binds an identity at Engineer (M4)"},
	{"GET /v1/m/sessions/connections", "features/console/edition-connections-api.ts lists the organization's connections at Business (X8)"},
	{"PUT /v1/m/sessions/connections/{}", "features/console/edition-connections-api.ts adds or changes a connection at Business (X8)"},
	{"DELETE /v1/m/sessions/connections/{}", "features/console/edition-connections-api.ts removes a connection at Business (X8)"},
	{"DELETE /v1/m/sessions/work-items/{}/dependencies/{}", withheldWork},
	{"GET /v1/m/sessions/channels", withheldCommunications},
	{"GET /v1/m/sessions/channels/administration", withheldCommunications},
	{"GET /v1/m/sessions/channels/{}", withheldCommunications},
	{"GET /v1/m/sessions/channels/{}/grants", withheldCommunications},
	{"GET /v1/m/sessions/cockpit", withheldCockpit},
	{"GET /v1/m/sessions/decisions", withheldWork},
	{"GET /v1/m/sessions/deliveries/{}", withheldCommunications},
	{"GET /v1/m/sessions/deliveries/{}/handoff", withheldCommunications},
	{"GET /v1/m/sessions/inbox", withheldCommunications},
	{"GET /v1/m/sessions/inbox/cursors/personal/{}", withheldCommunications},
	{"GET /v1/m/sessions/inbox/handoffs", withheldCommunications},
	{"GET /v1/m/sessions/leases", withheldWork},
	{"GET /v1/m/sessions/messages/{}", withheldCommunications},
	{"GET /v1/m/sessions/work-items", withheldWork},
	{"GET /v1/m/sessions/work-items/{}", withheldWork},
	{"GET /v1/m/sessions/work-items/{}/acceptance", withheldWork},
	{"GET /v1/m/sessions/work-items/{}/dependencies", withheldWork},
	{"GET /v1/m/sessions/work-items/{}/events", withheldWork},
	{"GET /v1/m/sessions/work-items/{}/lease", withheldWork},
	{"GET /v1/m/sessions/work-stream", withheldWork},
	{"PATCH /v1/m/sessions/channels", withheldCommunications},
	{"PATCH /v1/m/sessions/work-items/{}", withheldWork},
	{"PATCH /v1/m/sessions/work-items/{}/acceptance/{}", withheldWork},
	{"POST /v1/m/sessions/channels", withheldCommunications},
	{"POST /v1/m/sessions/channels/{}/grants", withheldCommunications},
	{"POST /v1/m/sessions/channels/{}/grants/{}/revoke", withheldCommunications},
	{"POST /v1/m/sessions/decisions", withheldWork},
	{"POST /v1/m/sessions/decisions/{}/revoke", withheldWork},
	{"POST /v1/m/sessions/deliveries/{}/ack", withheldCommunications},
	{"POST /v1/m/sessions/handoffs", withheldCommunications},
	{"POST /v1/m/sessions/handoffs/{}/responses", withheldCommunications},
	{"POST /v1/m/sessions/messages/send", withheldCommunications},
	{"POST /v1/m/sessions/work-items", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/acceptance", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/assignments", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/dependencies", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/lease/acquire", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/lease/clock-rebase", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/lease/release", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/lease/renew", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/lease/revoke", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/lease/takeover", withheldWork},
	{"POST /v1/m/sessions/work-items/{}/transitions", withheldWork},
	{"PUT /v1/m/governance/session-secrets", withheldSecretGrants},
	{"PUT /v1/m/governance/session-secrets/{}/grants", withheldSecretGrants},
	{"PUT /v1/m/sessions/inbox/cursors/personal/{}", withheldCommunications},
	{"POST /v1/console/sso/idps/{}/test", withheldSSOWrites},
	{"POST /v1/console/sso/tenants/{}/idps/{}/test", withheldSSOWrites},
	{"POST /v1/console/sso/tenants/{}/test", withheldSSOWrites},
	{"POST /v1/console/sso/test", withheldSSOWrites},
	{"PUT /v1/console/sso", withheldSSOWrites},
	{"PUT /v1/console/sso/idps/{}", withheldSSOWrites},
	{"PUT /v1/console/sso/tenants/{}", withheldSSOWrites},
	{"PUT /v1/console/sso/tenants/{}/idps/{}", withheldSSOWrites},
	{"GET /v1/console/sso", withheldSSOStored},
	{"DELETE /v1/console/sso", withheldSSOStored},
	{"GET /v1/console/sso/idps/{}", withheldSSOStored},
	{"DELETE /v1/console/sso/idps/{}", withheldSSOStored},
	{"GET /v1/console/sso/tenants/{}", withheldSSOStored},
	{"DELETE /v1/console/sso/tenants/{}", withheldSSOStored},
	{"GET /v1/console/sso/tenants/{}/idps/{}", withheldSSOStored},
	{"DELETE /v1/console/sso/tenants/{}/idps/{}", withheldSSOStored},
	{"GET /v1/m/governance/nhi", withheldNHILifecycle},
	{"GET /v1/m/governance/nhi/{}", withheldNHILifecycle},
	{"GET /v1/m/governance/nhi/{}/events", withheldNHILifecycle},
	{"GET /v1/m/governance/nhi/posture", withheldNHILifecycle},
	{"POST /v1/m/governance/nhi/{}/quarantine/lift", withheldNHILifecycle},
	{"POST /v1/m/governance/nhi/{}/restore", withheldNHILifecycle},
	{"POST /v1/m/governance/nhi/sweep", withheldNHILifecycle},
	{"PUT /v1/m/governance/nhi/{}/ownership", withheldNHILifecycle},
	{"PUT /v1/m/governance/nhi/{}/policy", withheldNHILifecycle},
}

// consoleDeferredOperatorSurface is an exact, falsifiable inventory rather than a budget
// increase or a namespace suppression. K3 messaging deliberately delivers the authenticated
// REST and generated SDK surfaces first; its bounded implementation brief requires the console
// gap to remain named when it is not delivered in the same lot. Every entry must still be a live
// route and must have no resolved console caller. Adding a caller or retiring a route turns this
// declaration red until the stale entry is removed.
// Edition-specific dispositions are added to a clone at test execution, after
// thisEdition has been initialized; this shared inventory stays immutable.
var consoleDeferredOperatorSurface = map[string]string{
	"DELETE /v1/console/sso/require-sso": "the teardown that lifts require-SSO under a lower or lapsed license; " +
		"an operator reaches it through REST or the SDK until the Business sign-in policy view offers it",
	"GET /v1/server/ca.crt": "the /trust page offers the certificate as a plain download link (an anchor with a fixed " +
		"file name), not a typed call or a fetch; the route is public so a person can trust the server before signing in",
	"GET /v1/branding/assets/{}": "an image of the organization's branding: the console shows it at the address server-info " +
		"gives, with no typed call; Community, which has no branding, answers 403 edition_required",
	"PUT /v1/console/exposure": "the console saves the server's address through PUT /v1/server/address (Settings > Server " +
		"address); this route stays for the REST/SDK operator who sets the same stored address without the restart check",
	"POST /v1/m/gitpublish/targets/{}/issue-comments": "fixed run-result comments ship through the authenticated " +
		"REST/SDK operation; the console shows publication intents but has no run-result submit control yet",
	// The first console increment of communications (web/src/features/communications) delivered the
	// EIGHT callers of the journey channel → notice → inbox → delivery/message → Ack; the second
	// delivered the SEVEN of
	// channel administration and the personal seen cursor — the administrable catalog, the grant
	// history, PATCH, grant, revoke, cursor token and cursor advance — so their entries left this
	// map too.
	//
	// AND THE FOUR HANDOFF ENTRIES LEFT IT WITH THE THIRD INCREMENT, which delivered their
	// callers in web/src/features/communications/api.ts: `offerHandoff` (POST /handoffs),
	// `respondToHandoff` (POST /handoffs/{}/responses), `getHandoffDetail`
	// (GET /deliveries/{}/handoff) and `listHandoffInbox` (GET /inbox/handoffs). They are
	// removed rather than left as documentation because this map is falsifiable in BOTH
	// directions: the loop above turns a declared-but-called operation red, so a stale entry
	// here would now be a failing test rather than a harmless note.
	//
	// The map was kept, EMPTY, between the third increment and the one below rather than
	// deleted: it is the named, falsifiable inventory of console surface this repository
	// defers on purpose, and the next increment that defers one needs somewhere to say so —
	// with a reason, not a budget increase. That increment is the one below.
	//
	// Three are deferred here. Each had a typed console wrapper that NO screen called: a
	// wrapper nobody calls satisfies this census and makes nothing possible from the console,
	// which is the opposite of what the census asks. The wrappers left; the operations stay
	// reachable from the API, the CLI and the generated clients. The increment that builds
	// the screen adds its caller and removes its line — the loop above turns a
	// declared-but-called operation red, so the line cannot outlive its reason.
	"POST /v1/m/governance/decisions/replay": "historical decision reconstruction ships as API and " +
		"`olivares policy replay`; its how-to says there is no console control in this increment",
	"GET /v1/m/governance/decisions/{}/reconstruct": "same increment as decisions/replay: the console " +
		"has no decision-detail screen that would show a reconstruction yet",
	// A route landed after the ratchet was last measured with a reason it has no console
	// caller; the ratchet stays at 35 and the declaration names the reason. (Its companion,
	// GET /v1/console/edition/summary, now has its caller: the Settings edition summary,
	// web/src/features/console/edition-summary.tsx.)
	"PUT /v1/m/models/ask/binding": "an administrator binds Ask to a routing policy with " +
		"`olivares models ask bind`, which is the sentence the Ask panel shows where Ask is off; " +
		"the console has no binding control",
	"POST /v1/m/sessions/engine-keys/{}/release": "a person gives back the engine key their own account adopted at first run " +
		"and returns to their own login; the first-run offer only adopts, and no screen offers the release yet",
	"POST /v1/m/sessions/provider-accounts/{}/claim": "a person makes an unused ownerless tool login " +
		"their own (legacy shared accounts, audited); the My accounts screen that offers it is not built yet",
	"PUT /v1/m/sessions/workspaces/{}/setup-command": "the folder setup command ships as API and " +
		"`olivares agent workspace setup`; this increment is engine and CLI only, and no console screen stores it yet",
	"POST /v1/m/sessions/workspaces/{}/setup-command/approve": "approval of the exact setup command text ships as " +
		"API and `olivares agent workspace approve-setup`; the console has no folder screen that would approve it yet",
	// Tool version rings are Business: Community answers 501 business_required, and the Business
	// build is driven from the CLI (`olivares tool ring ls|start|promote|rollback`). Neither build
	// has a console caller in this increment; the console panel adds its callers and removes these.
	"GET /v1/m/sessions/tool-rings": "version rings are read with `olivares tool ring ls`; " +
		"no console panel yet, and Community answers 501 business_required",
	"PUT /v1/m/sessions/tool-rings/{}": "a ring is started with `olivares tool ring start`; " +
		"no console panel yet, and Community answers 501 business_required",
	"POST /v1/m/sessions/tool-rings/{}/promote": "a ring is promoted with `olivares tool ring promote`; " +
		"no console panel yet, and Community answers 501 business_required",
	"POST /v1/m/sessions/tool-rings/{}/rollback": "a ring is rolled back with `olivares tool ring rollback`; " +
		"no console panel yet, and Community answers 501 business_required",
	// Governed connections are Business: Community answers 501 business_required. The Business
	// console's Connections panel lists, adds, changes and removes them
	// (consoleWithheldCallerRoutes); the rest is driven from the CLI
	// (`olivares connection test|grant|revoke`) until the panel calls it.
	"POST /v1/m/sessions/connections/{}/test": "a connection is tried with `olivares connection test`; " +
		"no console panel yet, and Community answers 501 business_required",
	"PUT /v1/m/sessions/connections/{}/grants/{}": "a department is granted a connection with `olivares connection grant`; " +
		"no console panel yet, and Community answers 501 business_required",
	"DELETE /v1/m/sessions/connections/{}/grants/{}": "a grant is withdrawn with `olivares connection revoke`; " +
		"no console panel yet, and Community answers 501 business_required",
	// A person or a group as the holder of a connection: the same reason the six carry until
	// the Connections screen is built. These two are new in 0.10, so below Business they
	// answer the edition refusal of a new route, 403 edition_required.
	"PUT /v1/m/sessions/connections/{}/subjects/{}/{}": "a person or a group is granted a connection with `olivares connection grant`; " +
		"no console panel yet, and below Business the route answers 403 edition_required",
	"DELETE /v1/m/sessions/connections/{}/subjects/{}/{}": "the grant of a person or a group is withdrawn with `olivares connection revoke`; " +
		"no console panel yet, and below Business the route answers 403 edition_required",
	// Secrets that agents use, granted: the session-secrets dialog lists them,
	// registers one, grants it to a person and removes a grant. These two have no console
	// caller in that minimal row; the portal's place for connections and secrets (dev
	// package CS-15) adds them and removes these.
	"GET /v1/m/governance/session-secrets/{}": "one secret is read through the REST and SDK operation; " +
		"the list returns the same record, and no detail screen reads one yet",
	"DELETE /v1/m/governance/session-secrets/{}": "a registration is removed with `olivares secrets grants unregister`; " +
		"the session-secrets dialog does not remove one yet",
	// The Roles tab reads complete records from the collection endpoints. Individual
	// lookups remain REST/CLI surfaces until a console detail view needs them.
	"GET /v1/m/governance/rbac/roles/{}": "`olivares governance rbac roles get` reads one role; " +
		"the Roles tab lists the same role DTOs and edits the selected record without a detail read",
	"GET /v1/m/governance/rbac/permission-groups/{}": "`olivares governance rbac permission-groups get` " +
		"reads one group; the Roles tab lists the same group DTOs and edits the selected record without a detail read",
	"GET /v1/m/governance/rbac/grants/{}": "`olivares governance rbac grants get` reads one grant; " +
		"the Roles tab lists the same grant DTOs and revokes the selected record without a detail read",
	"GET /v1/m/governance/rbac/inheritance-filters/{}": "the inheritance-filters section lists, sets and " +
		"removes; list and get return the same record, and there is no detail screen that would read one",
	"POST /v1/auth/os-account-bindings": "`olivares auth os-account begin` starts the audited administrator " +
		"step-up ceremony; this increment has no console control for choosing its subject and native account",
	"POST /v1/auth/os-account-bindings/complete": "`olivares auth os-account complete` sends the subject's " +
		"own fresh native password proof over HTTPS; this increment has no console subject-proof form",
	"GET /v1/auth/os-account-bindings/{}": "`olivares auth os-account get` reads administrative mapping metadata; " +
		"this increment has no console binding-detail screen",
	"DELETE /v1/auth/os-account-bindings/{}": "`olivares auth os-account revoke` confirms audited revocation " +
		"while retaining the permanent account reservation; this increment has no console revocation control",
	//'s repo-resident agent configuration approval shipped its operator
	// surface as CLI and REST/SDK: the report of what a folder's repository
	// carries and the person's approval of that exact flagged-subset hash. The
	// increment that builds the console approval screen removes these lines.
	"GET /v1/m/sessions/workspaces/{}/project-config": "`olivares agent workspace project-config` lists the " +
		"flagged repo-resident agent configuration and the SHA-256 a start waits for; this increment " +
		"has no console workspace-approval screen",
	"POST /v1/m/sessions/workspaces/{}/project-config/approve": "`olivares agent workspace " +
		"approve-project-config` records the person's approval of the exact hash; this increment " +
		"has no console approval control",

	// Skills catalog retirement, revision publishing and comparisons remain CLI and
	// REST/SDK surfaces. Remove each entry when its console flow gains a caller; the
	// existing stale-declaration checks enforce it.
	"POST /v1/m/skills/packs/{}/revisions": "publishing another immutable revision uses `olivares skills update`; " +
		"the console has no catalog revision import or retry-key flow",
	"GET /v1/m/skills/packs/{}/diff": "published revision comparisons use `olivares skills diff`; " +
		"the console checks candidate updates through POST /packs/{}/update and has no published-revision comparison",
	// The work console lists and revokes decisions but has no decision-detail, decision-request
	// answer or dead-letter replay control. The CLI serves each: `olivares work get decision`,
	// `olivares message decision respond` and `olivares work replay event`.
	"GET /v1/m/sessions/decisions/{}": "the work console lists and revokes decisions but has no " +
		"decision-detail screen; `olivares work get decision <id>` reads one",
	"POST /v1/m/sessions/decision-requests/{}/responses": "answering a decision request is the " +
		"`olivares message decision respond` CLI and REST/SDK operation; the console has no answer control yet",
	"POST /v1/m/sessions/work-events/{}/replay": "replaying a dead-lettered work event is the " +
		"`olivares work replay event` CLI and REST/SDK operation; the console has no replay control yet",
	// The access pump (cmd/olivares/accesspump.go) runs this same sweep on its schedule, so an
	// operator only needs it for an immediate run. No CLI command or console control wraps it yet;
	// the REST route and the generated SDKs publish it.
	"POST /v1/m/sourcescope/expiry/sweep": "the access pump runs this sweep on its schedule; an " +
		"immediate run is the REST/SDK operator call, with no CLI or console control yet",
	// Organization AI-assistance commit trailer (modules/sessions/runtime_api.go): the REST route and
	// the generated SDKs publish it; no CLI command or console control wraps it yet.
	"GET /v1/m/sessions/git-attribution-settings": "commit trailer setting: REST/SDK only; console screen and CLI command owed",
	"PUT /v1/m/sessions/git-attribution-settings": "commit trailer setting: REST/SDK only; console screen and CLI command owed",
	// Stored controls (modules/sessions/stored_controls.go): the console reads all controls in one
	// request through GET /v1/m/sessions/restrictions and lifts each via its POST .../lift route;
	// these per-control reads serve `olivares governance restrictions show <control>` and REST/SDK.
	"GET /v1/m/sessions/restrictions/decoys":              "the console reads all stored controls via GET /v1/m/sessions/restrictions; this single-control read serves the CLI and REST/SDK",
	"GET /v1/m/sessions/restrictions/department-policies": "the console reads all stored controls via GET /v1/m/sessions/restrictions; this single-control read serves the CLI and REST/SDK",
	"GET /v1/m/sessions/restrictions/login-posture":       "the console reads all stored controls via GET /v1/m/sessions/restrictions; this single-control read serves the CLI and REST/SDK",
	"GET /v1/m/sessions/restrictions/managed-scim":        "the console reads all stored controls via GET /v1/m/sessions/restrictions; this single-control read serves the CLI and REST/SDK",
	"GET /v1/m/sessions/restrictions/recording":           "the console reads all stored controls via GET /v1/m/sessions/restrictions; this single-control read serves the CLI and REST/SDK",
	"GET /v1/m/sessions/restrictions/tool-pins":           "the console reads all stored controls via GET /v1/m/sessions/restrictions; this single-control read serves the CLI and REST/SDK",
	// T10 network folders (modules/sessions/netfolder_api.go): managed via `olivares netfolder`
	// CLI and REST/SDK until a console network-folders panel lands.
	"GET /v1/m/sessions/network-folders":       "network folders ship as `olivares netfolder` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/sessions/network-folders":      "network folders ship as `olivares netfolder` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/sessions/network-folders/{}":    "network folders ship as `olivares netfolder` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/sessions/network-folders/{}": "network folders ship as `olivares netfolder` CLI and REST/SDK; no console panel yet",
	// K3 recurring session schedules and mission template schedule instantiation: made,
	// changed and read one by one via `olivares session schedule` / `olivares session template`
	// CLI and REST/SDK.
	"POST /v1/m/sessions/schedules":                         "the console's Schedules page lists, pauses, resumes, runs and deletes; this one ships as `olivares session schedule` CLI and REST/SDK",
	"GET /v1/m/sessions/schedules/{}":                       "the console's Schedules page lists, pauses, resumes, runs and deletes; this one ships as `olivares session schedule` CLI and REST/SDK",
	"PATCH /v1/m/sessions/schedules/{}":                     "the console's Schedules page lists, pauses, resumes, runs and deletes; this one ships as `olivares session schedule` CLI and REST/SDK",
	"GET /v1/m/sessions/schedules/{}/runs":                  "the console's Schedules page lists, pauses, resumes, runs and deletes; this one ships as `olivares session schedule` CLI and REST/SDK",
	"POST /v1/m/sessions/templates/{}/instantiate-schedule": "mission template schedule instantiation ships as `olivares session template` CLI and REST/SDK; no console panel yet",
	// K3 + R18/R19 bidirectional external thread bridges: managed via `olivares session bridge`
	// CLI and REST/SDK until a console thread-bridges panel lands.
	"GET /v1/m/sessions/bridges":            "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/sessions/bridges":           "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/sessions/bridges/{}":         "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"PATCH /v1/m/sessions/bridges/{}":       "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/sessions/bridges/{}":      "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/sessions/bridges/{}/pause":  "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/sessions/bridges/{}/resume": "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/sessions/bridges/{}/events":  "bidirectional thread bridges ship as `olivares session bridge` CLI and REST/SDK; no console panel yet",
	// EU compliance packs (DORA concentration, NIS 2 SLA status, EU AI Act literacy/Annex IV,
	// GDPR RoPA/DPIA/DSAR): managed via `olivares compliance` CLI and REST/SDK until console panels land.
	"GET /v1/m/compliance/dora/concentration":           "DORA ICT concentration-risk views ship as `olivares compliance dora` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/nis2/sla-status":              "NIS 2 SLA status ships as `olivares compliance nis2` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/eu-ai-act/literacy/export":    "EU AI Act Article 4 literacy export ships as `olivares compliance` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/compliance/eu-ai-act/annex-iv":          "EU AI Act Annex IV documentation bundles ship as `olivares compliance` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/eu-ai-act/annex-iv":           "EU AI Act Annex IV documentation bundles ship as `olivares compliance` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/eu-ai-act/annex-iv/{}":        "EU AI Act Annex IV documentation bundles ship as `olivares compliance` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/eu-ai-act/annex-iv/{}/export": "EU AI Act Annex IV documentation bundles ship as `olivares compliance` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/compliance/eu-ai-act/annex-iv/{}":     "EU AI Act Annex IV documentation bundles ship as `olivares compliance` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/compliance/gdpr/ropa":                   "GDPR Article 30 RoPA exports ship as `olivares compliance gdpr ropa` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/ropa":                    "GDPR Article 30 RoPA exports ship as `olivares compliance gdpr ropa` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/ropa/{}":                 "GDPR Article 30 RoPA exports ship as `olivares compliance gdpr ropa` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/ropa/{}/export":          "GDPR Article 30 RoPA exports ship as `olivares compliance gdpr ropa` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/compliance/gdpr/ropa/{}":              "GDPR Article 30 RoPA exports ship as `olivares compliance gdpr ropa` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/compliance/gdpr/dpia":                   "GDPR Article 35 DPIA exports ship as `olivares compliance gdpr dpia` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/dpia":                    "GDPR Article 35 DPIA exports ship as `olivares compliance gdpr dpia` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/dpia/{}":                 "GDPR Article 35 DPIA exports ship as `olivares compliance gdpr dpia` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/dpia/{}/export":          "GDPR Article 35 DPIA exports ship as `olivares compliance gdpr dpia` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/compliance/gdpr/dpia/{}":              "GDPR Article 35 DPIA exports ship as `olivares compliance gdpr dpia` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/compliance/gdpr/dsar":                   "GDPR Article 15/20 DSAR exports ship as `olivares compliance gdpr dsar` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/dsar":                    "GDPR Article 15/20 DSAR exports ship as `olivares compliance gdpr dsar` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/dsar/{}":                 "GDPR Article 15/20 DSAR exports ship as `olivares compliance gdpr dsar` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/compliance/gdpr/dsar/{}/export":          "GDPR Article 15/20 DSAR exports ship as `olivares compliance gdpr dsar` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/compliance/gdpr/dsar/{}":              "GDPR Article 15/20 DSAR exports ship as `olivares compliance gdpr dsar` CLI and REST/SDK; no console panel yet",
	// Governed memory proposals: reviewed via `olivares knowledge memory proposal` CLI and REST/SDK.
	"GET /v1/m/knowledge/memory/proposals":             "memory proposals ship as `olivares knowledge memory proposal` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/knowledge/memory/proposals":            "memory proposals ship as `olivares knowledge memory proposal` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/knowledge/memory/proposals/{}":          "memory proposals ship as `olivares knowledge memory proposal` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/knowledge/memory/proposals/{}":       "memory proposals ship as `olivares knowledge memory proposal` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/knowledge/memory/proposals/{}/approve": "memory proposals ship as `olivares knowledge memory proposal` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/knowledge/memory/proposals/{}/reject":  "memory proposals ship as `olivares knowledge memory proposal` CLI and REST/SDK; no console panel yet",
	// Governed skill proposals: reviewed via `olivares skills proposal` CLI and REST/SDK.
	"GET /v1/m/skills/proposals":             "skill proposals ship as `olivares skills` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/skills/proposals":            "skill proposals ship as `olivares skills` CLI and REST/SDK; no console panel yet",
	"GET /v1/m/skills/proposals/{}":          "skill proposals ship as `olivares skills` CLI and REST/SDK; no console panel yet",
	"DELETE /v1/m/skills/proposals/{}":       "skill proposals ship as `olivares skills` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/skills/proposals/{}/approve": "skill proposals ship as `olivares skills` CLI and REST/SDK; no console panel yet",
	"POST /v1/m/skills/proposals/{}/reject":  "skill proposals ship as `olivares skills` CLI and REST/SDK; no console panel yet",
	// Aggregate AI BOM and server supply-chain status: CLI and REST/SDK surfaces.
	"GET /v1/m/models/aibom/aggregate":     "aggregate AI BOM ships as `olivares models aibom aggregate` CLI and REST/SDK; no console view yet",
	"GET /v1/m/observability/supply-chain": "server supply-chain status ships as `olivares observability supply-chain` CLI and REST/SDK; no console view yet",
	// The live subagent transcript has a console reader (features/sessions/subagent-stream.ts). It is
	// a raw stream, which this census checks by path and does not count as a call.
	"GET /v1/m/sessions/runs/{}/activity/agents/{}/stream": "the console reads the live subagent transcript as a raw stream, which this census does not count as a call",
	// A person's own vendor keys (modules/sessions/member_vendor_keys.go): My accounts reads the list.
	"GET /v1/m/sessions/providers/mine/{}": "My accounts reads a person's own vendor keys through the list; reading one by its reference ships through REST/SDK",
}

// Keep the run-result write accounted for even when other console improvements
// leave room under the route ratchet.
func TestGitpublishIssueCommentHasConsoleDisposition(t *testing.T) {
	const key = "POST /v1/m/gitpublish/targets/{}/issue-comments"
	if !walkEveryRoute(t)[key] {
		t.Fatal("the published issue-comment operation must remain registered")
	}
	calls, _, _ := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	for _, call := range calls {
		if call.method+" "+call.path == key {
			return // The census rejects a stale deferral beside this caller.
		}
	}
	if strings.TrimSpace(consoleDeferredOperatorSurface[key]) == "" {
		t.Fatal("the issue-comment operation must have a console caller or an exact deferral reason")
	}
}

// Keep the console's pin edit and the CLI-only revision comparison accounted for
// even when unrelated coverage improvements leave room under the route ratchet.
func TestSkillsRoutesHaveConsoleDisposition(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	calls, _, _ := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	called := map[string]bool{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	for _, key := range []string{
		"PUT /v1/m/skills/assignments/{}",
		"GET /v1/m/skills/packs/{}/diff",
	} {
		t.Run(key, func(t *testing.T) {
			if !skillsHeld {
				// A build without the skills catalog (Engineer) registers none of
				// its operations: the registry placeholder answers the namespace.
				if routed[key] {
					t.Fatal("a build without the skills catalog registers its operation")
				}
				return
			}
			if !routed[key] {
				t.Fatal("the published skills operation must remain registered")
			}
			deferred := strings.TrimSpace(deferredSurfaces[key]) != ""
			if key == "PUT /v1/m/skills/assignments/{}" {
				// The Community export withholds the Skills console (Engineer), and the pin edit's
				// caller with it: there it may only have no stale deferral.
				if exportedTree() {
					if deferred {
						t.Fatal("the console pin edit must have no stale deferral in the exported tree")
					}
					return
				}
				if !called[key] || deferred {
					t.Fatal("the console pin edit must retain its caller and have no stale deferral")
				}
			} else if !called[key] && !deferred {
				t.Fatal("the revision comparison must have a console caller or an exact deferral reason")
			}
		})
	}
}

// Department controls belong to the assembled Business console. Their shared
// Community refusal must not leave a stale deferral beside those real callers.
func TestDepartmentRoutesHaveEditionConsoleDisposition(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	calls, _, _ := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	called := map[string]bool{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	for _, key := range []string{
		"PUT /v1/workspaces/{}/parent", "PUT /v1/groups/{}/workspace", "PUT /v1/groups/{}/parent",
	} {
		t.Run(key, func(t *testing.T) {
			if !routed[key] {
				t.Fatal("the published department operation must remain registered")
			}
			deferred := strings.TrimSpace(deferredSurfaces[key]) != ""
			if thisEdition.departmentService == nil {
				if !deferred || called[key] {
					t.Fatal("the Community refusal must retain its reason and have no console control")
				}
			} else if !called[key] || deferred {
				t.Fatal("the Business department control must have a caller and no stale Community deferral")
			}
		})
	}
}

// The cost-per-change read is Business-only: Community answers 501 and has no console
// control, while the assembled Business console calls it from its FinOps screen. Its
// deferral therefore belongs to the Community block, never to the inventory every
// edition reads, or the Business build fails on a stale deferral once its caller lands.
func TestFinOpsChangeCostDeferralIsCommunityOnly(t *testing.T) {
	requireCommunityOnlyDeferral(t, "GET /v1/m/finops/spend/changes")
	requireCommunityOnlyDeferral(t, "GET /v1/m/finops/spend/work-items/{}")
	requireCommunityOnlyDeferral(t, "GET /v1/m/finops/spend/work-items")
}

// businessDeployRoutes are the deployment routes the Business console's one Deploy page calls:
// definitions first, with plan, apply, verify, rollback, retire, revisions, edit and delete on a
// definition, the wirings, the operations ledger and the executor readiness. The Community build
// does not register them: its export withholds the deploy module, and the registry placeholder
// answers the namespace with the module's 501 refusal (core/modulespec/modules.json refusal).
var businessDeployRoutes = []string{
	"GET /v1/m/deploy/definitions",
	"GET /v1/m/deploy/definitions/{}",
	"GET /v1/m/deploy/definitions/{}/revisions",
	"GET /v1/m/deploy/executor",
	"GET /v1/m/deploy/operations",
	"GET /v1/m/deploy/wirings",
	"POST /v1/m/deploy/definitions",
	"POST /v1/m/deploy/definitions/{}/apply",
	"POST /v1/m/deploy/definitions/{}/plan",
	"POST /v1/m/deploy/definitions/{}/retire",
	"POST /v1/m/deploy/definitions/{}/rollback",
	"POST /v1/m/deploy/definitions/{}/verify",
	"PUT /v1/m/deploy/definitions/{}",
	"DELETE /v1/m/deploy/definitions/{}",
}

// Deployment controls belong to the Business console's Deploy page, so no build defers them:
// the Business build's console calls them, and the Community build does not register them.
func TestDeploymentRoutesAreNeverDeferred(t *testing.T) {
	for _, route := range businessDeployRoutes {
		t.Run(route, func(t *testing.T) {
			if _, shared := consoleDeferredOperatorSurface[route]; shared {
				t.Fatalf("%s is deferred in the inventory every edition reads; the Business console calls it", route)
			}
			if reason := strings.TrimSpace(withEditionConsoleSurfaces(map[string]string{})[route]); reason != "" {
				t.Fatalf("%s is deferred in the %s build (%s); the Business console calls it and Community does not register it", route, thisEdition.name, reason)
			}
		})
	}
}

// requireCommunityOnlyDeferral holds a Business-only route's deferral to the Community block:
// absent from the shared inventory, declared exactly when this build is Community.
func requireCommunityOnlyDeferral(t *testing.T, key string) {
	t.Helper()
	if _, shared := consoleDeferredOperatorSurface[key]; shared {
		t.Fatalf("%s is deferred in the inventory every edition reads; declare it in the Community block of withEditionConsoleSurfaces", key)
	}
	deferred := strings.TrimSpace(withEditionConsoleSurfaces(map[string]string{})[key]) != ""
	if thisEdition.name == "community" && !deferred {
		t.Fatalf("%s has no Community console caller and must keep its deferral reason", key)
	}
	if thisEdition.name != "community" && deferred {
		t.Fatalf("%s is deferred in the %s build, whose console calls it", key, thisEdition.name)
	}
}

// Assembly includes the Business console even when Identity & Scale is not linked.
// Its callers must not inherit the Community deferrals from the CLI reader seam.
func TestOrchestrationRoutesHaveEditionConsoleDisposition(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	calls, _, rawFetches := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	called := map[string]bool{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	for _, c := range rawFetches {
		if c.path == "/v1/m/orchestration/stream" {
			called["GET "+c.path] = true
		}
	}
	for _, operation := range []string{
		"GET graph", "GET graph/neighbors", "GET flows", "GET timeline", "GET stream",
		"GET schedules", "POST schedules", "GET schedules/{}", "PATCH schedules/{}",
		"POST schedules/{}/fire", "GET schedules/{}/decisions", "GET schedules/{}/revisions",
		"POST schedules/{}/restore", "GET decisions", "GET workflows", "POST workflows",
		"GET workflows/{}", "PATCH workflows/{}", "PUT workflows/{}/steps",
		"GET workflows/{}/revisions", "POST workflows/{}/restore", "POST workflows/{}/dry-run",
		"POST workflows/{}/run", "GET workflows/{}/runs", "GET workflows/{}/runs/{}",
		"POST workflows/{}/runs/{}/reauthorize",
	} {
		method, suffix, _ := strings.Cut(operation, " ")
		path := "/v1/m/orchestration/" + suffix
		key := method + " " + path
		t.Run(operation, func(t *testing.T) {
			deferred := strings.TrimSpace(deferredSurfaces[key]) != ""
			// A Community build does not carry the orchestration module: its placeholder
			// keeps the module's refusal under the namespace and registers no route, so the
			// console neither calls nor defers one.
			if thisEdition.name == "community" {
				if routed[key] || deferred || called[key] {
					t.Fatalf("Community: registered %v, deferred %v, called %v; want none", routed[key], deferred, called[key])
				}
				return
			}
			if !routed[key] {
				t.Fatal("the published orchestration operation must remain registered")
			}
			if suffix == "stream" {
				if !deferred || called[key] {
					t.Fatal("the REST stream must retain its reason and have no console control")
				}
			} else if !called[key] || deferred {
				t.Fatal("the assembled Business console must have a caller and no stale Community deferral")
			}
		})
	}
}

// A private client factory currently hides these calls from the file-local parser.
// Each operation needs its own disposition even when the aggregate budget has room.
func TestCockpitRoutesHaveConsoleDisposition(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	calls, _, _ := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	called := map[string]bool{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	var keys []string
	for _, collection := range []string{"terminals", "admin-shells"} {
		for _, operation := range []struct{ method, suffix string }{
			{"GET", ""}, {"POST", ""}, {"DELETE", "/{}"},
			{"POST", "/{}/input"}, {"POST", "/{}/resize"}, {"GET", "/{}/stream"},
		} {
			keys = append(keys, operation.method+" /v1/m/session-cockpit/"+collection+operation.suffix)
		}
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			deferred := strings.TrimSpace(deferredSurfaces[key]) != ""
			if !orchestrationReadersLinked() {
				if routed[key] || deferred {
					t.Fatal("a build without Identity & Scale must not inherit a private cockpit disposition")
				}
			} else if !routed[key] || (!called[key] && !deferred) {
				t.Fatal("the Business operation must remain registered with a console caller or its exact deferral")
			}
		})
	}
}

// These detail reads must remain accounted for even when unrelated coverage
// improvements leave room under the aggregate ratchet.
func TestRBACDetailRoutesHaveConsoleDisposition(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	calls, _, _ := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	called := map[string]bool{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	for _, collection := range []string{"roles", "permission-groups", "grants"} {
		t.Run(collection, func(t *testing.T) {
			list := "GET /v1/m/governance/rbac/" + collection
			detail := list + "/{}"
			if !routed[list] || !routed[detail] {
				t.Fatal("the collection and detail reads must remain registered")
			}
			if !called[list] {
				t.Fatal("the Roles tab must retain its collection read")
			}
			if !called[detail] && strings.TrimSpace(deferredSurfaces[detail]) == "" {
				t.Errorf("%s has neither a console caller nor a declared deferral reason", detail)
			}
		})
	}
}

func TestPreviewAndExecutorRoutesHaveConsoleDisposition(t *testing.T) {
	deferredSurfaces := withEditionConsoleSurfaces(maps.Clone(consoleDeferredOperatorSurface))
	routed := walkEveryRoute(t)
	calls, _, _ := parseConsoleClientCalls(t, filepath.Join("..", "..", "web", "src"))
	called := map[string]bool{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	t.Run("browser preview", func(t *testing.T) {
		for _, method := range []string{"GET", "POST"} {
			key := method + " /v1/m/sessions/runs/{}/preview"
			if !routed[key] || !called[key] {
				t.Errorf("preview must retain its registered typed console call: %s", key)
			}
		}
		if !routed["GET /session/preview/*"] {
			t.Fatal("the browser preview proxy must remain registered")
		}
		if strings.TrimSpace(consoleMachineFacing["/session/preview/"]) == "" {
			t.Error("the browser-only preview proxy has no declared transport reason")
		}
	})
	t.Run("REST executor setup", func(t *testing.T) {
		// Deployment is Business: a Community build wires none of it (wire_deploy_noenterprise.go),
		// the registry placeholder holds the namespace, and the Community export carries neither the executor's
		// engine half (cmd/olivares/deployexec*.go) nor the deployment console. There the executor setup must not be
		// registered at all; the licensed build keeps the console disposition below.
		if thisEdition.name != "enterprise" {
			for _, key := range []string{
				"GET /v1/m/deploy/executor",
				"GET /v1/m/deploy/executor/config",
				"PUT /v1/m/deploy/executor/config",
				"POST /v1/m/deploy/executor/test",
			} {
				if routed[key] {
					t.Errorf("%s is registered in a Community build, which holds no deployment (Business)", key)
				}
			}
			return
		}
		if !called["GET /v1/m/deploy/executor"] && strings.TrimSpace(deferredSurfaces["GET /v1/m/deploy/executor"]) == "" {
			t.Fatal("the deployment console must retain its executor readiness read or declare its deferral")
		}
		for _, key := range []string{
			"GET /v1/m/deploy/executor/config",
			"PUT /v1/m/deploy/executor/config",
			"POST /v1/m/deploy/executor/test",
		} {
			if !routed[key] {
				t.Errorf("executor setup must remain registered: %s", key)
			}
			if !called[key] && strings.TrimSpace(deferredSurfaces[key]) == "" {
				t.Errorf("%s has neither a console caller nor a declared deferral reason", key)
			}
		}
	})
}

func TestRawClientTransportSurfaces(t *testing.T) {
	for _, transport := range []string{"fetch", "apiFetchRaw"} {
		for _, wrapper := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/wrapper=%t", transport, wrapper), func(t *testing.T) {
				source := "const BASE = '/v1/m/compliance'\n"
				call := transport
				if wrapper {
					source += "async function download(path: string, filename: string): Promise<Response> {\n" +
						"  return " + transport + "(path, { headers: { Accept: 'text/csv' } })\n}\n"
					call = "download"
				}
				source += "export const exportEvidence = (id: string) =>\n  " + call +
					"(`${BASE}/evidence/${encodeURIComponent(id)}/export?format=csv`, { headers: { Accept: 'text/csv' } })\n"
				_, _, raw := parseTS(t, source)
				if len(raw) != 1 || raw[0].path != "/v1/m/compliance/evidence/{}/export" || raw[0].method != "" {
					t.Fatalf("raw transport must expose the download path without inventing a verb: %v", raw)
				}
				// Keeping the URL while removing its transport must remove coverage.
				_, _, raw = parseTS(t, strings.ReplaceAll(source, transport+"(", "withoutTransport("))
				if len(raw) != 0 {
					t.Fatalf("a path without a transport must not count as a console surface: %v", raw)
				}
			})
		}
	}
}

func TestConsoleStreamImportedPathFunctions(t *testing.T) {
	const guardHelper = "export function streamPath(ref: string): string {\n" +
		"  return `/v1/m/sandbox/runs/${encodeURIComponent(ref)}/stream`\n}\n"
	const guardSource = "import { streamPath } from './api'\n" +
		"subscribeStream({ path: streamPath(ref), token })\n"
	for _, tc := range []struct{ name, helper, source string }{
		{"caller suffix", guardHelper, strings.Replace(guardSource, "streamPath(ref)", "streamPath(ref) + '/typo'", 1)},
		{"commented import", guardHelper, strings.Replace(guardSource, "import { streamPath } from './api'", "/*\nimport { streamPath } from './api'\n*/", 1)},
		{"commented definition", "/*\n" + guardHelper + "*/\n", guardSource},
		{"commented constant", "/*\nconst BASE = '/v1/m/sandbox'\n*/\n" +
			strings.Replace(guardHelper, "/v1/m/sandbox", "${BASE}", 1), guardSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, content := range map[string]string{"api.ts": tc.helper, "stream.ts": tc.source} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, unresolved, raw := parseConsoleClientCalls(t, root)
			if len(raw) != 0 || len(unresolved) != 1 {
				t.Fatalf("unsupported stream must remain unresolved: raw=%v unresolved=%v", raw, unresolved)
			}
		})
	}
	root := t.TempDir()
	for _, feature := range []string{"first", "second"} {
		dir := filepath.Join(root, feature)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		helper := "const BASE = '/v1/m/" + feature + "'\n" +
			"export function streamPath(ref: string): string {\n" +
			"  return `${BASE}/runs/${encodeURIComponent(ref)}/stream`\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "api.ts"), []byte(helper), 0o600); err != nil {
			t.Fatal(err)
		}
		// The same exported name in different modules must not collide. An alias
		// belongs only to the importing file, just like a TypeScript named import.
		source := "import { streamPath as pathForRun } from './api'\n" +
			"subscribeStream({ path: pathForRun(ref), token })\n"
		path := filepath.Join(dir, "stream.ts")
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	assertStreams := func(wantRaw, wantUnresolved int) {
		t.Helper()
		_, unresolved, raw := parseConsoleClientCalls(t, root)
		var paths []string
		for _, c := range raw {
			paths = append(paths, c.path)
		}
		sort.Strings(paths)
		if len(raw) != wantRaw || len(unresolved) != wantUnresolved {
			t.Fatalf("streams=%v unresolved=%v; want %d streams and %d unresolved sites", paths, unresolved, wantRaw, wantUnresolved)
		}
		if wantRaw == 2 && !sameRoutes(paths, []string{"/v1/m/first/runs/{}/stream", "/v1/m/second/runs/{}/stream"}) {
			t.Fatalf("imports lost their module scope: %v", paths)
		}
	}
	assertStreams(2, 0)
	// Wildcard paths in prose and strings are not block-comment openings.
	for _, prefix := range []string{"// Routes under /v1/m/first/*\n", "const prose = '/v1/m/first/*'\n"} {
		t.Run(prefix, func(t *testing.T) {
			module := filepath.Join(root, "first", "api.ts")
			original, err := os.ReadFile(module)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.WriteFile(module, original, 0o600); err != nil {
					t.Fatal(err)
				}
			})
			if err := os.WriteFile(module, append([]byte(prefix), original...), 0o600); err != nil {
				t.Fatal(err)
			}
			_, unresolved, raw := parseConsoleClientCalls(t, root)
			if len(raw) != 2 || len(unresolved) != 0 {
				t.Fatalf("wildcard text hid live bindings: raw=%v unresolved=%v", raw, unresolved)
			}
		})
	}

	module := filepath.Join(root, "first", "api.ts")
	helper, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutant := range []string{
		strings.Replace(string(helper), "export function", "function", 1),
		strings.Replace(string(helper), "/stream`", "/stream` + suffix", 1),
	} {
		if err := os.WriteFile(module, []byte(mutant), 0o600); err != nil {
			t.Fatal(err)
		}
		assertStreams(1, 1)
	}
	if err := os.WriteFile(module, helper, 0o600); err != nil {
		t.Fatal(err)
	}
	// A matching function elsewhere cannot rescue an import of a missing export.
	if err := os.WriteFile(filepath.Join(root, "first", "stream.ts"), []byte(
		"import { missingPath as pathForRun } from './api'\nsubscribeStream({ path: pathForRun(ref), token })\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertStreams(1, 1)
	if err := os.WriteFile(filepath.Join(root, "second", "stream.ts"), []byte(
		"import { streamPath as pathForRun } from './api'\nwithoutTransport({ path: pathForRun(ref), token })\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertStreams(0, 1)
}

func TestDirectAPIFetchSurfaceMutation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "api.ts")
	const source = "const BASE = '/v1/m/knowledge'\n" +
		"export const importMemory = (raw: string) =>\n" +
		"  apiFetch<unknown>(`${BASE}/memory/import`, {\n" +
		"    method: 'POST',\n" +
		"    rawBody: raw,\n" +
		"  })\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	hasSurface := func() bool {
		calls, _, _ := parseConsoleClientCalls(t, root)
		for _, c := range calls {
			if c.method == "POST" && c.path == "/v1/m/knowledge/memory/import" {
				return true
			}
		}
		return false
	}
	if !hasSurface() {
		t.Fatal("the direct apiFetch call must count as a POST surface")
	}

	// Remove the transport to prove that the parser does not infer coverage from BASE alone.
	mutant := strings.Replace(source, "apiFetch<unknown>", "withoutConsoleTransport<unknown>", 1)
	if err := os.WriteFile(path, []byte(mutant), 0o600); err != nil {
		t.Fatal(err)
	}
	if hasSurface() {
		t.Fatal("removing the transport still reports coverage")
	}
}

// Exercise a wrapper that forwards its path with two methods. The production dispatcher reads
// intent.path instead of forwarding its parameter, so it cannot exercise this refusal. Accepting
// any nonempty set of methods must fail this test.
func TestTransportWrapperRefusesABranchingVerb(t *testing.T) {
	singleMethod := `
	  const opts = { headers }
	  return http.post<T>(routePath, undefined, opts)
	`
	if v, ok := wrapperMethod(singleMethod, "routePath"); !ok || v != "post" {
		t.Fatalf("wrapper with one method: got (%q, %v), want (post, true)", v, ok)
	}

	// Forward the same parameter using two distinct methods.
	twoMethods := `
	  if (mode === 'partial') {
	    return http.patch<T>(routePath, body, opts)
	  }
	  return http.post<T>(routePath, body, opts)
	`
	if v, ok := wrapperMethod(twoMethods, "routePath"); ok {
		t.Fatalf("wrapper with two methods unexpectedly resolved to %q", v)
	}

	// A wrapper that forwards a different value cannot supply the path.
	otherPath := `return http.get<T>(OTHER_CONSTANT, opts)`
	if _, ok := wrapperMethod(otherPath, "routePath"); ok {
		t.Fatal("the wrapper must forward its own path parameter")
	}
}

// Exercise the eight-branch bound and rejection of a relative branch, both otherwise unreachable
// with the current helpers.
func TestPathSetForRefusesWhatItCannotResolveHonestly(t *testing.T) {
	// A resolver that always returns nil must fail the positive case.
	valid := "\n\tconst base = scope\n\t\t? `/v1/console/sso/tenants/${id(scope)}`\n\t\t: '/v1/console/sso'\n" +
		"\treturn alias\n\t\t? `${base}/idps/${id(alias)}`\n\t\t: base\n"
	if set := pathSetFor(valid); len(set) != 4 {
		t.Fatalf("two conditionals on a constant should produce four routes, got %d: %v", len(set), set)
	}

	// Four binary constants in the return expression already produce sixteen combinations.
	var b strings.Builder
	b.WriteString("\n")
	for _, n := range []string{"a", "b", "c", "d"} {
		fmt.Fprintf(&b, "\tconst %s = x ? `/v1/%s1` : `/v1/%s2`\n", n, n, n)
	}
	b.WriteString("\treturn y ? `${a}${b}${c}${d}` : `${a}${b}${c}${d}/other`\n")
	if set := pathSetFor(b.String()); set != nil {
		t.Fatalf("expected refusal above the branch limit, got %d routes", len(set))
	}

	// One relative branch invalidates the whole set. Partial results would claim routes the router
	// never registered.
	if set := pathSetFor("\n\treturn c ? `/v1/console/sso` : `relative/no`\n"); set != nil {
		t.Fatalf("one relative branch must invalidate the set, got %v", set)
	}
}

// Nullish coalescing inside an interpolation leaves a concrete path. The intent factory normally
// normalizes it before this point. A sibling route map is usable only if every entry resolves.
func sameRoutes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestMapaDeRutasResuelveEnteroONada(t *testing.T) {
	consts := map[string]string{"BASE": "/v1/m/catalog"}

	// A closing brace inside a template interpolation belongs to the value and must not truncate the
	// object.
	t.Run("an interpolation does not terminate the object", func(t *testing.T) {
		got := resolveRouteMaps("const M: Record<K, string> = {\n"+
			"  mcp: `${BASE}/mcp-admission/policy`,\n"+
			"  connector: `${BASE}/connector-admission/policy`,\n"+
			"}\n", consts)
		want := []string{"/v1/m/catalog/mcp-admission/policy", "/v1/m/catalog/connector-admission/policy"}
		if !sameRoutes(got["M"], want) {
			t.Fatalf("M = %v, want %v", got["M"], want)
		}
	})

	t.Run("single-quoted strings", func(t *testing.T) {
		got := resolveRouteMaps("const M = {\n  a: '/v1/m/x',\n}\n", consts)
		if want := []string{"/v1/m/x"}; !sameRoutes(got["M"], want) {
			t.Fatalf("M = %v, want %v", got["M"], want)
		}
	})

	// Reject the whole map when a single entry cannot be resolved.
	t.Run("reject the entire map for an unknown interpolation", func(t *testing.T) {
		got := resolveRouteMaps("const M = {\n  a: `${BASE}/x`,\n  b: `${UNKNOWN}/y`,\n}\n", consts)
		if _, exists := got["M"]; exists {
			t.Fatalf("partially resolved a map: %v", got["M"])
		}
	})

	t.Run("reject the entire map for a relative route", func(t *testing.T) {
		got := resolveRouteMaps("const M = {\n  a: `${BASE}/x`,\n  b: `relative/y`,\n}\n", consts)
		if _, exists := got["M"]; exists {
			t.Fatalf("accepted a relative route: %v", got["M"])
		}
	})

	// Check the empty result for an object with no string values.
	t.Run("an object without string values is not a route map", func(t *testing.T) {
		if got := resolveRouteMaps("const M = {\n  a: 1,\n}\n", consts); len(got) != 0 {
			t.Fatalf("invented a route map: %v", got)
		}
	})
}

func TestNullishCoalescingIsNotATernary(t *testing.T) {
	cases := []struct {
		name      string
		routePath string
		want      bool
	}{
		{"nullish default only", "/v1/m/sessions/work-items/${id(args.itemId ?? '')}/lease/renew", false},
		{"conditional only", "/v1/m/x/${flag ? 'a' : 'b'}", true},
		{"both forms", "/v1/m/x/${id(a ?? '')}/${flag ? 'a' : 'b'}", true},
		{"no interpolation", "/v1/m/x/y", false},
	}
	for _, c := range cases {
		if got := hasConditionalInterpolation(c.routePath); got != c.want {
			t.Errorf("%s: hasConditionalInterpolation(%q) = %v, want %v", c.name, c.routePath, got, c.want)
		}
	}
}

func withEditionConsoleSurfaces(surfaces map[string]string) map[string]string {
	// Single sign-on is Business. The Community binary does not carry it: fresh or
	// with providers stored before a downgrade, it answers its ten reads and removals 403
	// edition_required naming Olivares AI Business, reading, returning and removing nothing stored
	// (TestCommunityAnswersEverySSORouteNamingBusiness). A stored provider's read and removal are
	// called from web/src by the Business client (features/console/sso-api.ts), and the inbound
	// SCIM server's two reads (I7) by its Business client (features/identity/scim-api.ts), so
	// none of them is deferred. Only the lists of a scope's providers have no caller in web/src:
	// the licensed console's providers tab reads them.
	for _, route := range []string{"GET /v1/console/sso/idps", "GET /v1/console/sso/tenants/{}/idps"} {
		surfaces[route] = "Business single sign-on (I4): the licensed console's providers tab lists a scope's providers; Community answers 403 edition_required naming Business"
	}
	if !newTenantsCmd().HasSubCommands() {
		maps.Copy(surfaces, map[string]string{
			// The collection transports remain in the shared typed client. These
			// exact operations have no Community console caller; stale registration
			// or a returned caller still fails the census above.
			"DELETE /v1/system/orgs/{}":     "Enterprise organization deletion: Community answers 501 organizations_unavailable; its console control is private",
			"PUT /v1/system/orgs/{}/region": "Enterprise organization residency: Community answers 501 organizations_unavailable; its console control is private",
			"PUT /v1/system/orgs/{}/status": "Enterprise organization status: Community answers 501 organizations_unavailable; its console control is private",
			"GET /v1/system/residency":      "the configured-registry read remains an authenticated shared REST/SDK surface; its console selector is private",
		})
	}
	if !carriesWithheldModules() {
		const guardianRefused = "guardian rules are the R27 add-on's (Olivares AI Business): this build mounts the route " +
			"with 403 edition_required only, and the guardian screen is the licensed console's"
		maps.Copy(surfaces, map[string]string{
			// Governance mounts the five routes with the refusal where the R27 add-on does not
			// (modules/governance guardian_refusal.go); TestShippedConsoleCallsNoGuardianRoute holds
			// the shipped console to calling none of them.
			"GET /v1/m/governance/guardian/rules":       guardianRefused,
			"POST /v1/m/governance/guardian/rules":      guardianRefused,
			"PUT /v1/m/governance/guardian/rules/{}":    guardianRefused,
			"DELETE /v1/m/governance/guardian/rules/{}": guardianRefused,
			"GET /v1/m/governance/guardian/actions":     guardianRefused,
		})
	}
	if thisEdition.departmentService == nil {
		maps.Copy(surfaces, map[string]string{
			// Departments and group nesting are Business (docs/editions.md): the Community build
			// answers 501 departments_unavailable on these three, and their console controls are
			// Business panels (PANEL_EXTENSIONS.scopesCards and groupParentActions), not part of
			// web/src.
			"PUT /v1/workspaces/{}/parent": "Business department move: Community answers 501 " +
				"departments_unavailable; the department tree is a Business console panel",
			"PUT /v1/groups/{}/workspace": "Business group placement: Community answers 501 " +
				"departments_unavailable; placing a group is a Business console panel",
			"PUT /v1/groups/{}/parent": "Business group nesting: Community answers 501 " +
				"departments_unavailable; nesting a group is a Business console panel",
		})
	}
	// The cockpit shares the Identity & Scale cut with these command readers.
	// The base Business artifact has no cockpit routes even though its name is enterprise.
	if orchestrationReadersLinked() {
		maps.Copy(surfaces, map[string]string{
			// These controls exist: terminalApiAt in session-cockpit/terminal.ts
			// instantiates the terminals and admin-shells clients, imported by the
			// terminal panel/pane and admin-shell view. The file-local parser cannot
			// resolve the imported scoped transport plus the factory's base parameter.
			// Defer automatic attribution, not the operator's controls. Each exact
			// declaration turns red when a route retires or the parser resolves it.
			"GET /v1/m/session-cockpit/terminals": "terminal panel/pane list through terminalApiAt.list " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"POST /v1/m/session-cockpit/terminals": "terminal panel opens through terminalApiAt.open " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"DELETE /v1/m/session-cockpit/terminals/{}": "terminal panel closes through terminalApiAt.close " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"POST /v1/m/session-cockpit/terminals/{}/input": "terminal pane sends bytes through terminalApiAt.input " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"POST /v1/m/session-cockpit/terminals/{}/resize": "terminal pane resizes through terminalApiAt.resize " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"GET /v1/m/session-cockpit/terminals/{}/stream": "terminal pane reads streamTerminal " +
				"(terminal.ts); raw fetch derives its path from the factory's base option",
			"GET /v1/m/session-cockpit/admin-shells": "admin-shell view lists through terminalApiAt.list " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"POST /v1/m/session-cockpit/admin-shells": "admin-shell view opens through terminalApiAt.open " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"DELETE /v1/m/session-cockpit/admin-shells/{}": "admin-shell view closes through terminalApiAt.close " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"POST /v1/m/session-cockpit/admin-shells/{}/input": "admin-shell terminal pane sends bytes through terminalApiAt.input " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"POST /v1/m/session-cockpit/admin-shells/{}/resize": "admin-shell terminal pane resizes through terminalApiAt.resize " +
				"(terminal.ts); imported scoped transport and factory base are not resolved by the census",
			"GET /v1/m/session-cockpit/admin-shells/{}/stream": "admin-shell terminal pane reads streamTerminal " +
				"(terminal.ts); raw fetch derives its path from the factory's base option",
		})
	}

	if thisEdition.name == "community" {
		maps.Copy(surfaces, map[string]string{
			// The default role of a new person from the organization's identity is set on the
			// Business console's single sign-on and directory pages; Community, which has
			// neither, reads it through REST and refuses the write with edition_required.
			"GET /v1/members/default-role": "the default role of single sign-on is shown on the Business console's SSO and directory pages",
			"PUT /v1/members/default-role": "choosing the default role of single sign-on is Business: Community answers edition_required",
			// The claims debug view of single sign-on is shown on the Business console's SSO
			// and identity pages; Community refuses both reads with edition_required.
			"GET /v1/console/sso/claims": "the single sign-on claims view is on the Business console's SSO page",
			"GET /v1/members/sso-claims": "the single sign-on claims view is on the Business console's identity page",
			// Registered as a Business seam (38d3e1027): Community answers 501 business_required.
			"GET /v1/m/governance/approvals/review-quality": "Business approval review quality: Community answers 501 business_required; its console control is private",
			// Break-glass is Business: Community answers 501 business_required on these
			// routes, and the emergency grants page is the Business console's (its licensed client is
			// web-overlay/src/features/governance/break-glass-api.ts), so this console calls none of them.
			"GET /v1/m/governance/breakglass":            "Business break-glass: Community answers 501 business_required; its console control is private",
			"GET /v1/m/governance/breakglass/{}":         "Business break-glass: Community answers 501 business_required; its console control is private",
			"GET /v1/m/governance/breakglass/{}/uses":    "Business break-glass: Community answers 501 business_required; its console control is private",
			"POST /v1/m/governance/breakglass":           "Business break-glass: Community answers 501 business_required; its console control is private",
			"POST /v1/m/governance/breakglass/{}/review": "Business break-glass: Community answers 501 business_required; its console control is private",
			"POST /v1/m/governance/breakglass/{}/revoke": "Business break-glass: Community answers 501 business_required; its console control is private",
			// Policy export to AWS AgentCore is Business: its screen and client live in the licensed
			// console, so this console calls neither route.
			"POST /v1/m/governance/agentcore-export/plan":  "Business AgentCore policy export: its console control is the licensed console's",
			"POST /v1/m/governance/agentcore-export/apply": "Business AgentCore policy export: its console control is the licensed console's",

			// Business FinOps: the Business console's changes tab calls it, so the shared inventory must not defer it.
			"GET /v1/m/finops/spend/changes": "Business FinOps cost per merged change: Community answers 501; its console control is private",
			// Business FinOps: the Business console's work item overview calls it.
			"GET /v1/m/finops/spend/work-items/{}": "Business cost of a work item's sessions: Community answers 501; its console control is private",
			// Business FinOps: the Business console's Work table reads a page of items' costs at once.
			"GET /v1/m/finops/spend/work-items": "Business cost of each listed work item's sessions: Community answers 501; its console control is private",

			// The managed MCP gateway is Engineer: its roster and server removal are
			// the licensed console's gateway reader, so this console calls neither route.
			"GET /v1/console/mcp-gateway":               "Engineer managed MCP gateway: the Community console reads none; its console control is the licensed console's",
			"DELETE /v1/console/mcp-gateway/servers/{}": "Engineer managed MCP gateway: the Community console removes none; its console control is the licensed console's",

			// Stored session secrets and their grants are Engineer (the session-secrets
			// placement): the Community console carries no grant control, and the licensed console's
			// grant client calls these, so this console calls none of them.
			"GET /v1/m/governance/session-secrets":              "Engineer stored session secrets: the Community console reads none; its console control is the licensed console's",
			"DELETE /v1/m/governance/session-secrets/{}/grants": "Engineer session secret grants: the Community console removes none; its console control is the licensed console's",

			// Session templates are Engineer as a whole: the Community console carries
			// none of their code, and the licensed console's template screens and launch picker call
			// these, so this console calls none of them.
			"GET /v1/m/sessions/templates":               "Engineer session templates: the Community console lists none; its console control is the licensed console's",
			"GET /v1/m/sessions/templates/{}":            "Engineer session templates: the Community console reads none; its console control is the licensed console's",
			"POST /v1/m/sessions/templates":              "Engineer session templates: the Community console creates none; its console control is the licensed console's",
			"PUT /v1/m/sessions/templates/{}":            "Engineer session templates: the Community console changes none; its console control is the licensed console's",
			"DELETE /v1/m/sessions/templates/{}":         "Engineer session templates: the Community console deletes none; its console control is the licensed console's",
			"POST /v1/m/sessions/templates/{}/apply":     "Engineer session templates: the Community console previews none; its console control is the licensed console's",
			"POST /v1/m/sessions/templates/{}/duplicate": "Engineer session templates: the Community console duplicates none; its console control is the licensed console's",
		})
		// The look of the console is Engineer (its styling) and Business (the organization's
		// branding): Community registers these routes only to answer 403 edition_required.
		for _, path := range []string{"/v1/console/styling", "/v1/console/branding", "/v1/console/branding/assets/{}"} {
			for _, method := range []string{"GET", "PUT", "DELETE"} {
				surfaces[method+" "+path] = "the console's look: Community reads and changes none; its settings are the licensed console's"
			}
		}
		// Sharing a session with named guests and a folder by link is Business:
		// Community registers these routes only to answer 403 edition_required, and their console
		// controls (Shared sessions, a folder's links) are the Business console's.
		for _, route := range []string{
			"POST /v1/m/sessions/runs/{}/shares", "GET /v1/m/sessions/runs/{}/shares",
			"POST /v1/m/sessions/runs/{}/shares/{}/revoke", "POST /v1/m/sessions/runs/{}/shares/{}/proposals/{}/decision",
			"GET /v1/m/sessions/shares/{}", "POST /v1/m/sessions/shares/{}/proposals",
			"POST /v1/m/sessions/workspaces/{}/shares", "GET /v1/m/sessions/workspaces/{}/shares",
			"DELETE /v1/m/sessions/workspaces/{}/shares/{}",
			"GET /v1/m/sessions/share-links/policy", "PUT /v1/m/sessions/share-links/policy",
		} {
			surfaces[route] = "Business sharing: Community answers 403 edition_required; its console control is the Business console's"
		}
	} else {
		//-executor.md ships saved Docker setup as REST APIs without console controls.
		// The deployment console still reads structural readiness through GET /executor. Only a
		// build that carries the deploy module registers these routes: the Community export
		// withholds it.
		maps.Copy(surfaces, map[string]string{
			"GET /v1/m/deploy/executor/config": "saved executor setup is a documented administrator REST read; " +
				"the deployment console reads GET /executor readiness and has no saved-setup form",
			"PUT /v1/m/deploy/executor/config": "saved executor configuration is a documented administrator REST write; " +
				"the deployment console has no socket and sealed-secret-reference setup form",
			"POST /v1/m/deploy/executor/test": "the documented administrator REST probe tests saved Docker setup; " +
				"the deployment console has no saved-setup connection-test control",
		})
		// Only a build that carries the orchestration module registers its routes: the
		// Community export withholds it.
		surfaces["GET /v1/m/orchestration/stream"] = "the orchestration SSE stream remains REST/SDK; " +
			"the Business console reads graph, flows and schedules through typed queries"
	}
	return surfaces
}

// calledRoutes answers whether the console calls a registered route.
type calledRoutes map[string]bool

// consoleCalledRoutes is every method and path shape the console calls.
func consoleCalledRoutes(calls []clientCall) calledRoutes {
	called := calledRoutes{}
	for _, c := range calls {
		called[c.method+" "+c.path] = true
	}
	return called
}

// has reports whether the console calls key. A route ending in /* is a wildcard the router
// serves for every path below it, so a console call to any such path with the same method
// is a call to it: the call to /servers/{}/versions/{} reaches GET /servers/*
// (the Business distribution).
func (c calledRoutes) has(key string) bool {
	if c[key] {
		return true
	}
	prefix, wildcard := strings.CutSuffix(key, "/*")
	if !wildcard {
		return false
	}
	for k := range c {
		if strings.HasPrefix(k, prefix+"/") {
			return true
		}
	}
	return false
}

// routeServesCall reports whether a registered route serves the console's call: the route of
// that method and path, or a wildcard route of that method (ending in /*) that the call's path
// lies below. It is the call-side twin of calledRoutes.has (the Business distribution).
func routeServesCall(routed map[string]bool, method, path string) bool {
	if routed[method+" "+path] {
		return true
	}
	for i := len(path) - 1; i > 0; i-- {
		if path[i] == '/' && routed[method+" "+path[:i]+"/*"] {
			return true
		}
	}
	return paramRouteServing(routed, method, path) != ""
}

// paramRouteServing is the registered route of method that serves path where path writes a
// literal and the route has a parameter ({}), segment by segment and at the same depth; among
// several, the one the router prefers: the most literal segments, compared from the left. ""
// when none does. A parameter in the call ({}) matches only a parameter: its value is unknown.
func paramRouteServing(routed map[string]bool, method, path string) string {
	want := strings.Split(path, "/")
	best, bestKey := []bool(nil), ""
	for key := range routed {
		m, route, ok := strings.Cut(key, " ")
		if !ok || m != method {
			continue
		}
		have := strings.Split(route, "/")
		if len(have) != len(want) {
			continue
		}
		literal := make([]bool, len(have))
		matches := true
		for i := range have {
			switch {
			case have[i] == want[i]:
				literal[i] = have[i] != "{}"
			case have[i] == "{}" && want[i] != "{}":
			default:
				matches = false
			}
			if !matches {
				break
			}
		}
		if !matches {
			continue
		}
		if best == nil || moreLiteral(literal, best) || (!moreLiteral(best, literal) && key < bestKey) {
			best, bestKey = literal, key
		}
	}
	return bestKey
}

// moreLiteral reports whether a holds a literal at the first segment where a and b differ.
func moreLiteral(a, b []bool) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i]
		}
	}
	return false
}

// servedBy adds to c, for each call no registered route serves by its exact shape, the
// parameter route that serves it (paramRouteServing), so a route reached through a literal
// counts as called (the Inventory sheet's owner write reaches PUT /entities/{kind}/{id}/owner).
func (c calledRoutes) servedBy(routed map[string]bool) calledRoutes {
	for key := range c {
		if routed[key] {
			continue
		}
		method, path, ok := strings.Cut(key, " ")
		if !ok {
			continue
		}
		if route := paramRouteServing(routed, method, path); route != "" {
			c[route] = true
		}
	}
	return c
}

// scimClientReads are the SCIM endpoints only the organization's SCIM client reads, with the
// path as the SCIM how-to writes it.
var scimClientReads = map[string]string{
	"GET /v1/scim/v2/Users/{}":  "/v1/scim/v2/Users/{id}",
	"GET /v1/scim/v2/Groups":    "/v1/scim/v2/Groups",
	"GET /v1/scim/v2/Groups/{}": "/v1/scim/v2/Groups/{id}",
}

// The console declares no caller for an endpoint only the organization's SCIM client reads; the
// SCIM how-to, in every language, names each of them, so the person who connects the identity
// provider finds it, and each is declared machine-facing.
func TestTheSCIMHowToNamesEveryEndpointASCIMClientReads(t *testing.T) {
	pages := filepath.Join(repoRoot(t), "docs-site", "src", "content", "docs")
	english := filepath.Join(pages, "how-to", "connectors", "sso-scim-identity.md")
	if exportedTree() {
		// The how-to is Olivares AI Business (ci/edition-paths.tsv, I4, I7 and M4), so the Community
		// export does not carry it: there is no page to read here, only its absence to hold. The
		// development and licensed trees read every copy of it.
		if _, err := os.Stat(english); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the Community export carries %s (stat: %v), a page placed in Olivares AI Business", english, err)
		}
	} else {
		docs, err := filepath.Glob(filepath.Join(pages, "*", "how-to", "connectors", "sso-scim-identity.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, doc := range append(docs, english) {
			raw, err := os.ReadFile(doc)
			if err != nil {
				t.Fatal(err)
			}
			for route, path := range scimClientReads {
				if !strings.Contains(string(raw), path+"\n") {
					t.Errorf("%s does not name %s, which only a SCIM client reads (%s)", doc, path, route)
				}
			}
		}
	}
	for route := range scimClientReads {
		declared := false
		for key := range consoleMachineFacing {
			if route == key || strings.HasPrefix(route, key+"/") {
				declared = true
			}
		}
		if !declared {
			t.Errorf("%s is read only by a SCIM client and is not declared machine-facing", route)
		}
	}
}
