// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

// The governed-data lane: the three module APIs that share the `source` /
// `binding` vocabulary. knowledge owns the corpus (KBs, data products, DLP);
// sourcescope decides WHICH sources a workspace or agent may reach; catalog is
// the admission gate the connectors and MCP servers carrying that data pass
// through. They are one lane because a change in any of them moves the same
// boundary, and an operator scripting one of them needs the other two to behave
// identically.
//
// Every route below is served by a MODULE (`/v1/m/<namespace>/…`, mounted by
// modules/{knowledge,sourcescope,catalog}/api.go). An engine built without the
// module answers 404 for the whole namespace: that is the control plane's
// answer, and this client reports it as one (exit 4) rather than inventing a
// friendlier verdict it cannot support.
const (
	// maxDatalaneResponseSize bounds a response body, exactly as the MCP client
	// bounds its own (cmd_mcp.go). A module list page is capped at 1000 rows by
	// the store, so 1 MiB is a real ceiling, not a guess.
	maxDatalaneResponseSize = 1 << 20

	// datalaneCellWidth truncates a nested value rendered into a text cell. The
	// full value is always in `-o json`; a table is a projection, never the
	// record.
	datalaneCellWidth = 40
)

// datalaneClient is the shared HTTP client of the three families. It is the
// mcpPinsClient shape (cmd_mcp.go:205-254) with a configurable base path: the
// same flag resolution (resolveCLIConfig), the same transport and trust
// controls (cliTransport), the same redaction, the same 1 MiB bound.
//
// NO AUTHORIZATION DECISION LIVES HERE. The client carries the caller's
// credential and the tenant header the engine resolves; every allow/deny is the
// control plane's. The local checks in this file only ever REFUSE (a malformed
// argument, an unconfirmed destructive verb, a body that is not JSON) — none of
// them can turn a denial into a pass.
type datalaneClient struct {
	flags *authClientFlags
	base  string // "/v1/m/knowledge"
	what  string // "knowledge", for error text
}

// datalanePath joins segments under the client's base, percent-escaping EACH ONE
// so a positional argument lands as exactly one path segment.
//
// It is the control that stops `knowledge kbs rm '../../v1/system/orgs/t_x'`
// from addressing another route: url.PathEscape turns the separators into %2F,
// so the whole argument is one (nonexistent) id. url.PathEscape leaves a bare
// "." or ".." alone — those are unreserved characters — and a server that
// normalizes the path would then walk up, so datalaneSegment rejects those two
// spellings outright. A rejection, never an approval: a caller who passes a real
// id is unaffected.
func datalanePath(segments ...string) (string, error) {
	var sb strings.Builder
	for _, seg := range segments {
		escaped, err := datalaneSegment(seg)
		if err != nil {
			return "", err
		}
		sb.WriteString("/")
		sb.WriteString(escaped)
	}
	return sb.String(), nil
}

func datalaneSegment(seg string) (string, error) {
	switch strings.TrimSpace(seg) {
	case "":
		return "", exitcode.New(exitcode.Usage, fmt.Errorf("empty path argument"))
	case ".", "..":
		return "", exitcode.New(exitcode.Usage,
			fmt.Errorf("%q is not an identifier: it is a relative path element", seg))
	}
	return url.PathEscape(seg), nil
}

// datalaneHTTPError classifies a refusal. It delegates to httpErr — the ONE
// mapping this CLI has (401/403→3, 404→4, 409→5, 5xx→6) — so these families
// cannot answer the same refusal with a different number than `agent`, `mcp` or
// `compliance` do. 404 additionally names the likeliest cause on a module route,
// except a module_not_enabled refusal the formatter can name the remedy for
// (the engine named its module): no lane guess is stacked on the engine's own
// diagnosis. The wrap keeps the *apiRefusal (status and code) reachable, so
// -o json carries them like every other family.
func datalaneHTTPError(what string, status int, body []byte) error {
	// Assigning a provider profile or tool is Business, and so is a connector this build does not
	// construct (connector_unavailable, any family): the edition answer, exit code 9 with the
	// sentence the engine gave, as every Business command gives it in Community.
	if status == http.StatusNotImplemented || status == http.StatusForbidden {
		var env apiErrorEnvelope
		if json.Unmarshal(body, &env) == nil && strings.TrimSpace(env.Error.Message) != "" &&
			((status == http.StatusNotImplemented && (env.Error.Code == "connector_unavailable" || what == "sourcescope" && env.Error.Code == "business_required")) ||
				(status == http.StatusForbidden && env.Error.Code == "edition_required")) {
			return exitcode.New(exitcode.Edition, httpErr(status, body))
		}
	}
	if status == http.StatusNotFound {
		var env apiErrorEnvelope
		if json.Unmarshal(body, &env) != nil ||
			strings.TrimSpace(env.Error.Code) != "module_not_enabled" ||
			moduleOffRemedy(strings.TrimSpace(env.Error.Module)) == "" {
			return fmt.Errorf(
				"%w (either the entity does not exist, or this engine was built without the %s "+
					"module, which serves the whole /v1/m/%s namespace)",
				httpErr(status, body), what, what)
		}
	}
	return httpErr(status, body)
}

// datalaneOK reports whether status is a success this lane accepts. 202 is
// included ON PURPOSE and is NOT the same event as 200: sourcescope answers 202
// when a change RELAXES an existing confinement, which records a dual-controlled
// proposal instead of applying anything (modules/sourcescope/posture.go). A
// script that read 202 as "done" would believe access had been widened — or
// narrowed — when nothing had changed yet, so datalaneResult says so on stderr
// and the body carries the pending request.
func datalaneOK(status int) bool {
	return status >= 200 && status < 300
}

// ---------------------------------------------------------------------------
// Rendering
// ---------------------------------------------------------------------------

// datalaneList is the engine-wide list envelope (core/api/listresponse.go).
// Items stay as decoded maps: the text form is a PROJECTION of a few columns,
// while `-o json` emits the untouched response, so a field this CLI does not
// model is never lost.
type datalaneList struct {
	Items   []map[string]any `json:"items"`
	Cursor  string           `json:"cursor"`
	HasMore bool             `json:"has_more"`
}

// datalaneColumn is one text column: its header, the response key it reads and, for
// a structured value with a text form of its own, the function that writes it.
type datalaneColumn struct {
	head string
	key  string
	text func(value any) string
}

func datalaneCols(pairs ...string) []datalaneColumn {
	cols := make([]datalaneColumn, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		cols = append(cols, datalaneColumn{head: pairs[i], key: pairs[i+1]})
	}
	return cols
}

// datalaneRenderList renders a list page: an aligned table for text, the RAW
// response for JSON, and — on stderr, so a `$(…)` capture never swallows it — a
// line naming the cursor when the page is truncated.
//
// The truncation note is the difference between a script that pages and one that
// silently processes the first page forever. It goes to stderr in BOTH formats:
// in JSON the cursor is also in the payload, and telling the operator twice
// costs nothing next to not telling them at all.
func datalaneRenderList(cmd *cobra.Command, what string, raw []byte, emptyNote string, cols []datalaneColumn) error {
	var page datalaneList
	if err := json.Unmarshal(raw, &page); err != nil {
		return exitcode.New(exitcode.Server, fmt.Errorf("decode %s list response: %w", what, err))
	}
	err := renderOut(cmd, func(out io.Writer) error {
		if len(page.Items) == 0 {
			_, err := fmt.Fprintln(out, emptyNote)
			return err
		}
		tbl := termrender.Table{Header: make([]string, 0, len(cols))}
		for _, c := range cols {
			tbl.Header = append(tbl.Header, c.head)
		}
		for _, item := range page.Items {
			cells := make([]string, 0, len(cols))
			for _, c := range cols {
				if c.text != nil {
					cells = append(cells, c.text(item[c.key]))
					continue
				}
				cells = append(cells, datalaneCell(item, c.key))
			}
			tbl.Rows = append(tbl.Rows, cells)
		}
		renderTo(out).Table(tbl)
		return nil
	}, json.RawMessage(raw))
	if err != nil {
		return err
	}
	if page.HasMore {
		if page.Cursor != "" {
			fmt.Fprintf(cmd.ErrOrStderr(),
				"more rows: this is one page — re-run with --cursor %s\n", safeCLIValue(page.Cursor, ""))
		} else {
			fmt.Fprintln(cmd.ErrOrStderr(),
				"more rows: the engine reported has_more with no cursor, so this page cannot be continued")
		}
	}
	return nil
}

// datalaneResult renders a single-entity or action response.
//
// A body is rendered as sorted `key<TAB>value` lines for text and as the RAW
// response for JSON (renderStatusOut). An endpoint that answers 204 has no body
// to render, so text prints the command's own note and JSON reports the CLI's
// own envelope — {"ok":true,"http_status":204} — rather than an empty stdout a
// script cannot parse. That envelope is documented on every verb that can reach
// it; it is the ONE place this lane emits a value the control plane did not
// send.
func datalaneResult(cmd *cobra.Command, raw []byte, status int, emptyNote string) error {
	if status == http.StatusAccepted {
		fmt.Fprintln(cmd.ErrOrStderr(),
			"accepted as a PROPOSAL (HTTP 202): the change is recorded for a second approver "+
				"and is NOT in effect — see `olivares sourcescope posture-requests ls`")
	}
	var rerr error
	if len(bytes.TrimSpace(raw)) == 0 {
		rerr = renderOut(cmd, func(out io.Writer) error {
			_, err := fmt.Fprintln(out, emptyNote)
			return err
		}, map[string]any{"ok": true, "http_status": status})
	} else {
		rerr = renderStatusOut(cmd, json.RawMessage(raw))
	}
	if rerr != nil {
		return rerr
	}
	// A 202 EXITS 7, and until 2026-08-18 it exited 0.
	//
	// THE DEFECT, found by the internal adversarial panel standing in for the Codex
	// contrast. This lane's own C08-03 unified the exit-code contract, and the same
	// event was answered two different ways inside it: reportAgentExecPending
	// (cmd_agentexec.go) returns Degraded for "a governance approval is pending",
	// while this leg printed "the change is recorded for a second approver and is NOT
	// in effect" and then returned nil.
	//
	// Nil is 0, and 0 is success to every consumer. The warning goes to STDERR, which
	// is precisely what a script does not read, so a script that applies a governed
	// posture change and reads 0 believes it took effect. That is not a wrong code —
	// it is an UNDUE ZERO, the most expensive shape in this family, because the caller
	// carries on.
	//
	// Degraded is documented as "the command succeeded but reports a degraded
	// condition" (exitcode.go:26-29): the request WAS accepted and recorded, and it is
	// NOT in effect. That is the state, and it is the same verdict its sibling already
	// gives. The body still renders first, in both text and JSON, so nothing a caller
	// parses is lost — only the code changes, and a render failure still wins over it.
	if status == http.StatusAccepted {
		return exitcode.New(exitcode.Degraded,
			errors.New("recorded as a proposal for a second approver: NOT in effect"))
	}
	return nil
}

// datalaneCell formats one response value for a text table.
func datalaneCell(item map[string]any, key string) string {
	value, ok := item[key]
	if !ok || value == nil {
		return "-"
	}
	switch v := value.(type) {
	case string:
		if v == "" {
			return "-"
		}
		return safeCLIValue(v, "")
	case bool:
		return strconv.FormatBool(v)
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'g', -1, 64)
	case []any:
		if len(v) == 0 {
			return "-"
		}
		parts := make([]string, 0, len(v))
		for _, e := range v {
			parts = append(parts, fmt.Sprintf("%v", e))
		}
		return datalaneTruncate(safeCLIValue(strings.Join(parts, ","), ""))
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return "-"
		}
		return datalaneTruncate(safeCLIValue(string(encoded), ""))
	}
}

func datalaneTruncate(s string) string {
	if len(s) <= datalaneCellWidth {
		return s
	}
	return s[:datalaneCellWidth] + "…"
}
