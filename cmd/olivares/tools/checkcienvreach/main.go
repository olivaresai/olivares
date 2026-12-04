// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// checkcienvreach — does the variable that turns a suite on reach THE JOB THAT RUNS IT?
//
// ⛔ WHY IT EXISTS, and it is not theoretical. Measured on `mainline-ci.yml`:
//
//	race-rest      RUNS `task test:cloud`  ·  sets NO CLOUD_CP_*
//	control-plane  sets CLOUD_CP_INTEGRATION and CLOUD_CP_REQUIRE_INTEGRATION  ·  does not run those tests
//
// `GITHUB_ENV` is PER JOB and does not cross. So the wiring never reached the tests it was
// written for, and the backlog claimed "the 21 TestIntegration* tests are no longer skipped" while
// that was false for days. Nobody lied: it was checked that the variable WAS set and inferred that
// the tests RAN. Those are two different facts.
//
// ⛔ AND IT ENUMERATES NOTHING: the variables come from `os.Getenv("CLOUD_CP_…")` in the module's
// sources, and the job is identified by running the task that runs that module. A list written by
// hand here would go stale just like the claim this gate exists to prevent.
//
// ⭐ WHY IT IS IN GO AND NOT IN PYTHON. The earlier version did `import yaml` (PyYAML). **No
// container of this project has PyYAML, and none has `pip` or `ensurepip`**, so the gate answered
// `2 · could not check` in all of them and **rejected EVERY push** — including one that changed a
// single markdown file. Verdict 2 was CORRECT (it is what to answer when it cannot look); the
// problem was that it could not look anywhere. Go is in all of them, and the YAML dependency was
// already paid for in `cmd/olivares` (`gopkg.in/yaml.v3`), which is just what `checkciports` uses.
// The happy path goes from being verifiable by nobody to being verifiable by anyone.
//
// Contract: 0 green · 1 finding · 2 COULD NOT LOOK.
package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	rcOK      = 0
	rcFinding = 1
	rcBlind   = 2
)

// The ones that TURN ON the suite, as opposed to those that demand INFRASTRUCTURE. Without this distinction the gate
// forces mounting pgbouncer and nine pools to be able to be green, which is asking for work for symmetry.
var suiteEnablingVars = map[string]bool{
	"CLOUD_CP_INTEGRATION":         true,
	"CLOUD_CP_REQUIRE_INTEGRATION": true,
}

var getenvRe = regexp.MustCompile(`os\.Getenv\("(CLOUD_CP_[A-Z_]+)"\)`)

func blind(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "check-ci-env-reach: COULD NOT LOOK: "+format+"\n", a...)
	os.Exit(rcBlind)
}

func main() {
	root := os.Getenv("CI_ENV_REACH_ROOT")
	if root == "" {
		root = "."
	}
	wf := filepath.Join(root, ".github", "workflows", "mainline-ci.yml")
	raw, err := os.ReadFile(wf)
	if err != nil {
		blind("missing %s", wf)
	}

	// The document is kept as a Node to walk the jobs IN FILE ORDER: the order of the
	// report is part of what a reader compares between runs.
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		blind("%s does not parse (%v)", wf, err)
	}

	vs := deriveVariables(root)
	if len(vs) < 2 {
		fmt.Fprintf(os.Stderr, "check-ci-env-reach: COULD NOT LOOK: only %d variable(s) derived from sources.\n", len(vs))
		fmt.Fprintln(os.Stderr, "                    An empty set would make any workflow look valid.")
		os.Exit(rcBlind)
	}

	names, texts := jobs(&doc)
	if len(names) < 3 {
		blind("%d job(s) in the workflow.", len(names))
	}

	var runners, setters []string
	for _, n := range names {
		t := texts[n]
		if strings.Contains(t, "test:cloud") {
			runners = append(runners, n)
		}
		for _, v := range vs {
			if strings.Contains(t, v) {
				setters = append(setters, n)
				break
			}
		}
	}

	fmt.Printf("check-ci-env-reach: %d variable(s) enable the cloud suite; run by %s; set by %s\n",
		len(vs), formatList(runners), formatList(setters))

	if len(runners) == 0 {
		blind("no job runs `test:cloud`.")
	}

	// THE PROPERTY THAT IS REQUIRED, and not one more: that the wiring REACH someone who executes.
	//
	// It is not required that EVERY job that runs the suite has the variables: the `-race` job runs it
	// for its unit tests and has no reason to drag in Postgres, roles and ten DSNs. What CANNOT
	// happen is that NO job has them and executes at the same time — there the suite is skipped entirely and
	// is taken as executed.
	var required, infra []string
	for _, v := range vs {
		if suiteEnablingVars[v] {
			required = append(required, v)
		} else {
			infra = append(infra, v)
		}
	}
	sort.Strings(required)
	sort.Strings(infra)

	var complete []string
	for _, n := range runners {
		if containsAll(texts[n], required) {
			complete = append(complete, n)
		}
	}

	if len(complete) == 0 {
		fmt.Fprintln(os.Stderr, "check-ci-env-reach: ⛔ NO job runs the suite WITH the variables that enable it:")
		for _, n := range runners {
			var missing []string
			for _, v := range required {
				if !strings.Contains(texts[n], v) {
					missing = append(missing, v)
				}
			}
			fmt.Fprintf(os.Stderr, "    runs %s, missing %s\n", n, strings.Join(missing, ", "))
		}
		for _, n := range setters {
			if !contains(runners, n) {
				fmt.Fprintf(os.Stderr, "    set by %s, which does NOT run the suite\n", n)
			}
		}
		fmt.Fprintln(os.Stderr, "    GITHUB_ENV is PER JOB: setting them in another job does NOT pass them across, and the suite skips")
		fmt.Fprintln(os.Stderr, "    silently. Setting a variable and exercising what reads it are two distinct facts.")
		os.Exit(rcFinding)
	}

	fmt.Printf("check-ci-env-reach: OK — %s run(s) the suite ENABLED\n", strings.Join(complete, ", "))

	var missingInfra []string
	for _, v := range infra {
		seen := false
		for _, n := range complete {
			if strings.Contains(texts[n], v) {
				seen = true
				break
			}
		}
		if !seen {
			missingInfra = append(missingInfra, v)
		}
	}
	if len(missingInfra) > 0 {
		fmt.Println("check-ci-env-reach: and these REMAIN unset, so their leg skips (stated, not approved):")
		for _, v := range missingInfra {
			fmt.Printf("    %s\n", v)
		}
	}
}

// deriveVariables reads the module's sources, NOT a list. The census/child ones (`_CHILD`) are
// internal plumbing of the gate itself and do not turn on a suite.
func deriveVariables(root string) []string {
	set := map[string]bool{}
	base := filepath.Join(root, "cloud", "control-plane")
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil //nolint:nilerr // an unreadable subtree is not a finding; the population floor will catch it
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, m := range getenvRe.FindAllStringSubmatch(string(b), -1) {
			if !strings.HasSuffix(m[1], "_CHILD") {
				set[m[1]] = true
			}
		}
		return nil
	})
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// jobs returns the names IN FILE ORDER and the YAML text of each subtree. The text is the
// equivalent of the python version's `safe_dump`: it is searched by substring over keys AND values,
// which is how a variable declared in `env:` counts the same as one quoted in a `run:`.
func jobs(doc *yaml.Node) ([]string, map[string]string) {
	texts := map[string]string{}
	var names []string
	if len(doc.Content) == 0 {
		return names, texts
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return names, texts
	}
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value != "jobs" {
			continue
		}
		m := top.Content[i+1]
		if m.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(m.Content); j += 2 {
			name := m.Content[j].Value
			b, err := yaml.Marshal(m.Content[j+1])
			if err != nil {
				continue
			}
			names = append(names, name)
			texts[name] = string(b)
		}
	}
	return names, texts
}

func containsAll(t string, vs []string) bool {
	for _, v := range vs {
		if !strings.Contains(t, v) {
			return false
		}
	}
	return true
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func formatList(xs []string) string {
	if len(xs) == 0 {
		return "<none>"
	}
	return "[" + strings.Join(xs, " ") + "]"
}
