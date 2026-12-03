// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// transportExemptMarker is how a network path declares, in the source, that it
// is deliberately NOT a CLI-to-control-plane call.
const transportExemptMarker = "cli-transport-exempt:"

// TestOnlyOneCLITransport enforces the rule the brief states as a grep:
// no ad-hoc http.Client in this package except the one cliTransport builds and
// the ones that carry a written reason.
//
// It is a test rather than a line in a document because a grep in a document is
// run by whoever remembers it. Four CLI paths had drifted away from
// cliTransport before this — cmd_agent.go (every session and workspace verb),
// cmd_evals.go, cmd_hookpep.go and, worst, the shell-completion helper in
// cmd_completion.go, which fires on TAB, sent the OLIVARES_TOKEN bearer to real
// routes, and disabled TLS verification from an environment variable that
// appears in no help text. Each silently lost --ca-cert, --pin-sha256, the
// active client context, and the --insecure warning.
//
// The marker requires a REASON, not just an opt-out: a bare marker with nothing
// after it fails, because "someone typed the magic word" is not a justification.
func TestOnlyOneCLITransport(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(files) < 50 {
		t.Fatalf("globbed only %d files; the scan is not seeing the package", len(files))
	}
	var offenders []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "clitransport.go" {
			continue
		}
		raw, rerr := os.ReadFile(name) //nolint:gosec // fixed package-local path
		if rerr != nil {
			t.Fatalf("read %s: %v", name, rerr)
		}
		lines := strings.Split(string(raw), "\n")
		for i, line := range lines {
			if !strings.Contains(line, "http.Client{") {
				continue
			}
			if !declaredExempt(lines, i) {
				offenders = append(offenders, name+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
	}
	if len(offenders) > 0 {
		// The rule goes in the MESSAGE and not only in the docstring of `declaredExempt`: whoever
		// trips over it reads the failure, not the helper. It used to say «SIX lines above», which was the
		// old window; today there is no window, so a long comment no longer breaks its
		// own exemption.
		//
		// ⛔ And this comment's citation used to be «(:68-69)» — a LINE NUMBER against a
		// file that keeps growing. A merge moved the docstring to another line and the citation ended up
		// pointing at someone else's code, with nothing turning red. Cite by NAME.
		t.Fatalf("%d network path(s) build their own http.Client without going through "+
			"cliTransport and without a `// %s <reason>` marker: the marker may sit on the "+
			"client's own line or anywhere in the comment block directly above it, and a "+
			"line of code ends the block:\n  %s",
			len(offenders), transportExemptMarker, strings.Join(offenders, "\n  "))
	}
}

// declaredExempt reports whether the marker, followed by an actual reason, sits on the
// client's own line or anywhere in the comment block directly above it. A line of code
// ends the block.
//
// ⛔ THE RULE NO LONGER HAS A NUMBER, AND THAT COMES FROM A MEASUREMENT. It used to be «the six lines
// above» (`i > idx-7`, that is idx..idx-6). In the three exemptions that existed, the
// distance to the client WAS the size of the block:
//
//	cmd_upgrade.go:649    distance=5  block=5
//	haleaderlabel.go:198  distance=4  block=4
//	mcpgateway.go:429     distance=3  block=3
//
// ⇒ same verdict on the measured corpus (3/3) and STRICTLY STRICTER outside it:
// a marker separated by a line of CODE no longer counts, at any distance. It is an
// improvement, not a refactor — saying so matters, because a bare «it is equivalent» would be
// cited tomorrow to avoid re-measuring the first divergent case.
//
// It also dissolves the problem the window created: `cmd_upgrade.go` was ONE line away from
// breaking by lengthening its own comment. There is no window left to exhaust.
//
// The quick gate `lint:cli-transport-exempt` applies this SAME rule; if they diverge, that is
// a fact in two places and one of the two lies.
func declaredExempt(lines []string, idx int) bool {
	for i := idx; i >= 0; i-- {
		// The client's own line counts (a marker at the end is stuck to the
		// statement); from there upward, only while it is still a comment block.
		if i != idx {
			trimmed := strings.TrimSpace(lines[i])
			if !strings.HasPrefix(trimmed, "//") && trimmed != "" {
				return false
			}
		}
		pos := strings.Index(lines[i], transportExemptMarker)
		if pos < 0 {
			continue
		}
		reason := strings.TrimSpace(lines[i][pos+len(transportExemptMarker):])
		return len(reason) >= 10
	}
	return false
}
