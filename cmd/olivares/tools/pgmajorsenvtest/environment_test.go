// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgmajorsenvtest

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const unexpectedMarker = "pg-m1-synthetic-environment-must-not-be-printed"

// Fixture database creation forces checkpoints; disk-backed data makes each
// checkpoint pay the runner's fsync latency, even with almost no test data.
func TestPGMajorsFixtureDataUsesMemory(t *testing.T) {
	_, root := workflowYAML(t)
	jobs := mappingValue(root, "jobs")

	// Per-major jobs each declare ONE literal digest-pinned postgres service backed by tmpfs.
	for _, major := range []string{"15", "16", "17", "18"} {
		t.Run("per_major_pg"+major, func(t *testing.T) {
			jobName := "pg-majors-" + major
			perMajorJob := mappingValue(jobs, jobName)
			if perMajorJob == nil {
				t.Fatalf("%s job missing", jobName)
			}
			perMajorServices := mappingValue(perMajorJob, "services")
			if perMajorServices == nil {
				t.Fatalf("%s services missing", jobName)
			}
			if len(perMajorServices.Content) != 2 {
				t.Fatalf("%s must declare exactly one service container (got %d keys)", jobName, len(perMajorServices.Content)/2)
			}
			pgService := mappingValue(perMajorServices, "postgres")
			if pgService == nil {
				t.Fatalf("%s must name its single service container 'postgres'", jobName)
			}
			pgImage := mappingValue(pgService, "image")
			if pgImage == nil || pgImage.Kind != yaml.ScalarNode {
				t.Fatalf("%s postgres service image missing", jobName)
			}
			if strings.Contains(pgImage.Value, "${{") {
				t.Errorf("%s postgres service image %q must be a static literal (no expressions; lint:cosign-pins)", jobName, pgImage.Value)
			}
			if !strings.Contains(pgImage.Value, ":pg"+major+"@sha256:") {
				t.Errorf("%s postgres service image %q must be digest-pinned to pg%s", jobName, pgImage.Value, major)
			}
			pgOptions := mappingValue(pgService, "options")
			if pgOptions == nil {
				t.Fatalf("%s postgres service options missing", jobName)
			}
			wantData := "/var/lib/postgresql/data"
			if major == "18" {
				wantData = "/var/lib/postgresql"
			}
			for _, want := range []string{"--tmpfs " + wantData + ":rw,size=1g", "--memory=2g", "--memory-swap=2g"} {
				if !strings.Contains(pgOptions.Value, want) {
					t.Errorf("%s postgres service missing %q: fixture checkpoints must not wait on runner disk", jobName, want)
				}
			}
		})
	}

	// Dedicated pg-major-matrix job uses all four pinned containers backed by tmpfs.
	matrixServices := mappingValue(mappingValue(jobs, "pg-major-matrix"), "services")
	for _, major := range []string{"15", "16", "17", "18"} {
		t.Run("matrix_pg"+major, func(t *testing.T) {
			service := mappingValue(matrixServices, "pg"+major)
			image := mappingValue(service, "image")
			if image == nil || image.Kind != yaml.ScalarNode || strings.Contains(image.Value, "${{") || !strings.Contains(image.Value, ":pg"+major+"@sha256:") {
				t.Errorf("pg%s matrix service image must be a static literal digest pin", major)
			}
			options := mappingValue(service, "options")
			if options == nil {
				t.Fatal("service options missing")
			}
			data := "/var/lib/postgresql/data"
			if major == "18" {
				data = "/var/lib/postgresql"
			}
			for _, want := range []string{"--tmpfs " + data + ":rw,size=1g", "--memory=2g", "--memory-swap=2g"} {
				if !strings.Contains(options.Value, want) {
					t.Errorf("pg%s missing %q: fixture checkpoints must not wait on runner disk", major, want)
				}
			}
		})
	}
}

// Every test in core/internal/store/sqlstore that consumes postgresMajorMatrix,
// OLIVARES_TEST_POSTGRES_MAJOR_DSNS, OLIVARES_TEST_POSTGRES_OTHER_DSN, or
// OLIVARES_TEST_POSTGRES_OTHER_EXPECT_MAJOR must be registered in
// .github/ci/pg-majors-cross-tests.txt so per-major legs exclude it and
// pg-major-matrix runs it.
func TestPGMajorsCrossTestsMatchSourceConsumers(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..", "..")
	crossRaw, err := os.ReadFile(filepath.Join(repoRoot, ".github", "ci", "pg-majors-cross-tests.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, line := range strings.Split(string(crossRaw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		declared = append(declared, line)
	}
	sort.Strings(declared)

	sqlstoreDir := filepath.Join(repoRoot, "core", "internal", "store", "sqlstore")
	entries, err := os.ReadDir(sqlstoreDir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	foundSet := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(sqlstoreDir, entry.Name())
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Body == nil {
				continue
			}
			usesCross := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if usesCross {
					return false
				}
				switch node := n.(type) {
				case *ast.CallExpr:
					if ident, ok := node.Fun.(*ast.Ident); ok && ident.Name == "postgresMajorMatrix" {
						usesCross = true
					}
				case *ast.BasicLit:
					if strings.Contains(node.Value, "OLIVARES_TEST_POSTGRES_OTHER_DSN") ||
						strings.Contains(node.Value, "OLIVARES_TEST_POSTGRES_OTHER_EXPECT_MAJOR") {
						usesCross = true
					}
				}
				return !usesCross
			})
			if usesCross {
				foundSet[fn.Name.Name] = true
			}
		}
	}
	var found []string
	for name := range foundSet {
		found = append(found, name)
	}
	sort.Strings(found)

	if !reflect.DeepEqual(declared, found) {
		t.Fatalf(".github/ci/pg-majors-cross-tests.txt = %v, want exact source consumers %v", declared, found)
	}
}

func TestPGMajorsEnvironment(t *testing.T) {
	script := workflowScript(t)
	if err := checkPasses(executePasses(t, script, "PG_SHARD=1", "PG_SHARDS=2")); err != nil {
		t.Fatal(err)
	}
	crossScript := crossPassesScript(t)
	if err := checkCrossPasses(executeCrossPasses(t, crossScript)); err != nil {
		t.Fatal(err)
	}
}

// Each per-major leg selects its major and shard through env vars without
// putting GitHub expressions inside the Bash script.
func TestPGMajorsLegRunsOnlyItsDeclaredMajors(t *testing.T) {
	script := workflowScript(t)
	t.Run("one_major_shard1", func(t *testing.T) {
		result := executePasses(t, script, "PG_MAJORS=16", "PG_SHARD=1", "PG_SHARDS=2")
		if result.exitCode != 0 {
			t.Fatalf("passes script exit %d: stderr=%q", result.exitCode, result.stderr)
		}
		// 1 list call + 1 sharded sqlstore test call + 1 other-packages test call.
		if len(result.invocations) != 2 {
			t.Fatalf("got %d test invocations, want 2 (sharded + other pkgs)", len(result.invocations))
		}
		if err := checkSingleMajorInvocation(0, result.invocations[0], 16, true); err != nil {
			t.Fatal(err)
		}
		if err := checkSingleMajorInvocation(1, result.invocations[1], 16, false); err != nil {
			t.Fatal(err)
		}
		if result.ledger != "16-s1 7\n" {
			t.Fatalf("exit ledger = %q, want shard 1 combined status", result.ledger)
		}
		assertFile(t, result.dir, "gotest-16-s1.json", true)
		assertFile(t, result.dir, "pg-majors-selected-16-s1.txt", true)
		assertFile(t, result.dir, "gotest-15-s1.json", false)
	})
	t.Run("one_major_shard2_skips_other_pkgs", func(t *testing.T) {
		result := executePasses(t, script, "PG_MAJORS=16", "PG_SHARD=2", "PG_SHARDS=2")
		if result.exitCode != 0 {
			t.Fatalf("passes script exit %d: stderr=%q", result.exitCode, result.stderr)
		}
		// Shard 2 runs only the sharded package, not the non-sharded other packages.
		if len(result.invocations) != 1 {
			t.Fatalf("got %d test invocations, want 1", len(result.invocations))
		}
		if err := checkSingleMajorInvocation(0, result.invocations[0], 16, true); err != nil {
			t.Fatal(err)
		}
		if result.ledger != "16-s2 0\n" {
			t.Fatalf("exit ledger = %q, want shard 2 status", result.ledger)
		}
		assertFile(t, result.dir, "gotest-16-s2.json", true)
		assertFile(t, result.dir, "pg-majors-selected-16-s2.txt", true)
	})
	t.Run("shards_are_disjoint_and_exclude_cross_tests", func(t *testing.T) {
		r1 := executePasses(t, script, "PG_MAJORS=16", "PG_SHARD=1", "PG_SHARDS=2")
		r2 := executePasses(t, script, "PG_MAJORS=16", "PG_SHARD=2", "PG_SHARDS=2")
		s1Raw, err := os.ReadFile(filepath.Join(r1.dir, "pg-majors-selected-16-s1.txt"))
		if err != nil {
			t.Fatal(err)
		}
		s2Raw, err := os.ReadFile(filepath.Join(r2.dir, "pg-majors-selected-16-s2.txt"))
		if err != nil {
			t.Fatal(err)
		}
		s1 := strings.Fields(string(s1Raw))
		s2 := strings.Fields(string(s2Raw))
		seen := map[string]bool{}
		for _, name := range s1 {
			if name == "TestCrossMatrix" {
				t.Fatal("cross-major test leaked into shard 1")
			}
			seen[name] = true
		}
		for _, name := range s2 {
			if name == "TestCrossMatrix" {
				t.Fatal("cross-major test leaked into shard 2")
			}
			if seen[name] {
				t.Fatalf("duplicate test %s across shard 1 and shard 2", name)
			}
			seen[name] = true
		}
		want := map[string]bool{"TestAlpha": true, "TestBeta": true, "TestGamma": true, "TestDelta": true}
		if !reflect.DeepEqual(seen, want) {
			t.Fatalf("shard1 U shard2 = %v, want %v", seen, want)
		}
	})
	t.Run("empty_selection", func(t *testing.T) {
		result := executePasses(t, script, "PG_MAJORS=")
		if result.exitCode != 1 || len(result.invocations) != 0 || !strings.Contains(result.stderr, "::error::PG_MAJORS") {
			t.Fatalf("empty selection: status=%d, calls=%d, stderr=%q", result.exitCode, len(result.invocations), result.stderr)
		}
	})
	t.Run("unknown_major", func(t *testing.T) {
		result := executePasses(t, script, "PG_MAJORS=14")
		if result.exitCode != 1 || len(result.invocations) != 0 || !strings.Contains(result.stderr, "::error::PG_MAJORS") {
			t.Fatalf("unknown major: status=%d, calls=%d, stderr=%q", result.exitCode, len(result.invocations), result.stderr)
		}
	})
	t.Run("whitespace_selection", func(t *testing.T) {
		result := executePasses(t, script, "PG_MAJORS= ")
		if result.exitCode != 1 || len(result.invocations) != 0 || !strings.Contains(result.stderr, "::error::PG_MAJORS") {
			t.Fatalf("whitespace selection: status=%d, calls=%d, stderr=%q", result.exitCode, len(result.invocations), result.stderr)
		}
	})
	t.Run("invalid_shard", func(t *testing.T) {
		result := executePasses(t, script, "PG_MAJORS=16", "PG_SHARD=3", "PG_SHARDS=2")
		if result.exitCode != 1 || len(result.invocations) != 0 || !strings.Contains(result.stderr, "::error::PG_SHARD") {
			t.Fatalf("invalid shard: status=%d, calls=%d, stderr=%q", result.exitCode, len(result.invocations), result.stderr)
		}
	})
}

func assertFile(t *testing.T, dir, name string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, name))
	if got := err == nil; got != want {
		t.Fatalf("%s exists=%t, want %t", name, got, want)
	}
}

func TestPGMajorsReporterDoesNotHideCLIFailure(t *testing.T) {
	_, root := workflowYAML(t)
	jobs := mappingValue(root, "jobs")
	var script string
	for i := 1; i < len(jobs.Content); i += 2 {
		steps := mappingValue(jobs.Content[i], "steps")
		if steps == nil {
			continue
		}
		for _, step := range steps.Content {
			name := mappingValue(step, "name")
			if name != nil && strings.HasPrefix(name.Value, "failure telemetry") {
				script = mappingValue(step, "run").Value
			}
		}
	}
	if script == "" {
		t.Fatal("failure reporter missing")
	}
	if !strings.Contains(script, "--label github_actions") {
		t.Error("reporter must use github_actions, present in both repository label inventories")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nprintf '%s\\n' 'fixture gh rejected the request' >&2\nexit 23\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", script)
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "RUN_URL=https://example.invalid/run", "GH_REPO=example/fixture"}
	output, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 23 || !strings.Contains(string(output), "fixture gh rejected the request") {
		t.Fatalf("CLI failure or diagnostic was hidden: %v, output=%q", err, output)
	}
}

func TestPGMajorsWritePermissionBelongsOnlyToReporter(t *testing.T) {
	raw, root := workflowYAML(t)
	if err := testJobPermissionError(root); err != nil {
		t.Fatal(err)
	}
	// A per-job override must not restore the privilege removed at workflow level.
	mutated := strings.Replace(string(raw), "  pg-majors-15:\n", "  pg-majors-15:\n    permissions:\n      issues: write\n", 1)
	var mutant yaml.Node
	if err := yaml.Unmarshal([]byte(mutated), &mutant); err != nil {
		t.Fatal(err)
	}
	if err := testJobPermissionError(mutant.Content[0]); err == nil {
		t.Error("test-job issue-write override was admitted")
	}
	report := mappingValue(mappingValue(root, "jobs"), "report-failure")
	if report == nil {
		t.Fatal("isolated failure reporter missing")
	}
	if issues := mappingValue(mappingValue(report, "permissions"), "issues"); issues == nil || issues.Value != "write" {
		t.Fatal("reporter lacks issue permission")
	}
	needs := needsJobs(report)
	wantNeeds := []string{"pg-majors-15", "pg-majors-16", "pg-majors-17", "pg-majors-18", "pg-major-matrix", "evaluate"}
	for _, want := range wantNeeds {
		if !contains(needs, want) {
			t.Fatalf("reporter needs %v, want %s", needs, want)
		}
	}
	condition := mappingValue(report, "if")
	if condition == nil || !strings.Contains(condition.Value, "always()") {
		t.Fatal("report-failure must always() inspect needed results")
	}
	for _, jobName := range wantNeeds {
		if !strings.Contains(condition.Value, "needs."+jobName+".result == 'failure'") {
			t.Fatalf("failed %s can skip its reporter", jobName)
		}
	}
}

func TestPGMajorsLegsAreWiredToTheMatrix(t *testing.T) {
	_, root := workflowYAML(t)
	jobs := mappingValue(root, "jobs")
	got := []string{"15", "16", "17", "18"}
	perMajorJobs := make([]string, 0, len(got))
	for _, major := range got {
		jobName := "pg-majors-" + major
		perMajorJobs = append(perMajorJobs, jobName)
		majorJob := mappingValue(jobs, jobName)
		if majorJob == nil {
			t.Fatalf("%s job missing", jobName)
		}
		strategy := mappingValue(majorJob, "strategy")
		if strategy == nil {
			t.Fatalf("%s is not a shard matrix", jobName)
		}
		if failFast := mappingValue(strategy, "fail-fast"); failFast == nil || failFast.Value != "false" {
			t.Fatalf("%s matrix must keep every shard running (fail-fast: false)", jobName)
		}
		shards := mappingValue(mappingValue(strategy, "matrix"), "shard")
		if shards == nil || shards.Kind != yaml.SequenceNode {
			t.Fatalf("%s strategy.matrix.shard is not a sequence", jobName)
		}
		var gotShards []string
		for _, item := range shards.Content {
			gotShards = append(gotShards, item.Value)
		}
		if !reflect.DeepEqual(gotShards, []string{"1", "2"}) {
			t.Fatalf("%s matrix.shard = %v, want [1 2]", jobName, gotShards)
		}
		pgService := mappingValue(mappingValue(majorJob, "services"), "postgres")
		if pgService == nil {
			t.Fatalf("%s lacks its single postgres service", jobName)
		}
		pgImage := mappingValue(pgService, "image")
		if pgImage == nil || strings.Contains(pgImage.Value, "${{") || !strings.Contains(pgImage.Value, "@sha256:") {
			t.Fatalf("%s postgres image must be a static literal digest pin", jobName)
		}
		passes := stepByID(majorJob, "passes")
		if passes == nil {
			t.Fatalf("passes step missing from %s", jobName)
		}
		if selected := mappingValue(mappingValue(passes, "env"), "PG_MAJORS"); selected == nil || selected.Value != major {
			t.Fatalf("%s passes step does not select its major %q through PG_MAJORS", jobName, major)
		}
		if shardSel := mappingValue(mappingValue(passes, "env"), "PG_SHARD"); shardSel == nil || shardSel.Value != "${{ matrix.shard }}" {
			t.Fatalf("%s passes step does not select its leg's shard through PG_SHARD", jobName)
		}
		if limit := mappingValue(majorJob, "timeout-minutes"); limit == nil || limit.Value != "350" {
			t.Fatalf("%s job ceiling leaves no room for provisioning and upload around a worst-case pass", jobName)
		}
		if limit := mappingValue(passes, "timeout-minutes"); limit == nil || limit.Value != "322" {
			t.Fatalf("%s passes step ceiling is not the measured 322 minutes", jobName)
		}
		if run := mappingValue(passes, "run"); run == nil || strings.TrimSpace(run.Value) != "bash scripts/pg-majors-passes.sh" {
			t.Fatalf("%s passes step must invoke scripts/pg-majors-passes.sh", jobName)
		}
		wantArtifact := fmt.Sprintf("pg-majors-logs-%s-s${{ matrix.shard }}-${{ github.run_id }}-${{ github.run_attempt }}", major)
		legName := ""
		for _, step := range mappingValue(majorJob, "steps").Content {
			if name := mappingValue(mappingValue(step, "with"), "name"); name != nil && name.Value == wantArtifact {
				legName = name.Value
			}
		}
		if legName != wantArtifact {
			t.Fatalf("%s leg artifact name = %q, want %q", jobName, legName, wantArtifact)
		}
	}
	if !strings.Contains(workflowScript(t), "-timeout 300m") {
		t.Fatal("scripts/pg-majors-passes.sh still caps go test below the measured worst case")
	}

	crossJob := mappingValue(jobs, "pg-major-matrix")
	if crossJob == nil {
		t.Fatal("pg-major-matrix job missing")
	}
	for _, major := range got {
		if mappingValue(mappingValue(crossJob, "services"), "pg"+major) == nil {
			t.Fatalf("pg-major-matrix lacks the pg%s service", major)
		}
	}

	evaluate := mappingValue(jobs, "evaluate")
	if evaluate == nil {
		t.Fatal("evaluate job missing: the legs publish evidence that must be judged once")
	}
	evalNeeds := append(append([]string{}, perMajorJobs...), "pg-major-matrix")
	for _, wantNeed := range evalNeeds {
		if !contains(needsJobs(evaluate), wantNeed) {
			t.Fatalf("evaluate does not wait for %s", wantNeed)
		}
	}
	assemble := stepByID(evaluate, "assemble")
	if assemble == nil {
		t.Fatal("evaluate has no step that assembles the legs' evidence")
	}
	assembly := mappingValue(assemble, "run")
	if assembly == nil {
		t.Fatal("assembly step has no run script")
	}
	for _, command := range []string{"env -u GITHUB_STEP_SUMMARY bash scripts/test-pg-majors-evaluate.sh", "python3 scripts/pg-majors-evaluate.py"} {
		if !strings.Contains(assembly.Value, command) {
			t.Fatalf("assembly does not run %q", command)
		}
	}
	loop := regexp.MustCompile(`for m in ([0-9 ]+); do`).FindStringSubmatch(assembly.Value)
	if loop == nil || strings.Join(strings.Fields(loop[1]), " ") != strings.Join(got, " ") {
		t.Fatalf("assembly majors = %v, want the matrix's %v", loop, got)
	}
	evaluator, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "scripts", "pg-majors-evaluate.py"))
	if err != nil {
		t.Fatal(err)
	}
	declared := regexp.MustCompile(`(?m)^MAJORS = \(([^)]*)\)`).FindStringSubmatch(string(evaluator))
	if declared == nil {
		t.Fatal("evaluator declares no MAJORS constant")
	}
	var evaluated []string
	for _, field := range strings.Split(declared[1], ",") {
		evaluated = append(evaluated, strings.Trim(strings.TrimSpace(field), `"`))
	}
	if !reflect.DeepEqual(evaluated, got) {
		t.Fatalf("evaluator majors = %v, want the matrix's %v", evaluated, got)
	}
	condition := mappingValue(evaluate, "if")
	if condition == nil || !strings.Contains(condition.Value, "always()") {
		t.Fatal("evaluate must use always() so failed legs are still judged")
	}
	for _, wantNeed := range evalNeeds {
		if !strings.Contains(condition.Value, "needs."+wantNeed+".result == 'success'") ||
			!strings.Contains(condition.Value, "needs."+wantNeed+".result == 'failure'") {
			t.Fatalf("evaluate must judge the assembled evidence on both the success and failure paths of %s", wantNeed)
		}
	}
	if actions := mappingValue(mappingValue(evaluate, "permissions"), "actions"); actions == nil || actions.Value != "read" {
		t.Fatal("evaluate lists same-run artifacts and needs actions: read")
	}
	if !strings.Contains(assembly.Value, `legs/pg-majors-logs-${m}-s${s}-${GITHUB_RUN_ID}-`) {
		t.Fatal("assembly does not look for the directories the sharded leg artifacts produce")
	}
	if !strings.Contains(assembly.Value, `legs/pg-majors-logs-matrix-${GITHUB_RUN_ID}-`) {
		t.Fatal("assembly does not look for the pg-major-matrix artifact directory")
	}
}

// Run evaluate's assembly script end-to-end on synthetic sharded + matrix leg
// artifacts with the real evaluator and its mutation battery.
func TestPGMajorsEvaluationAssemblesTheLegs(t *testing.T) {
	_, root := workflowYAML(t)
	script := literalStepScript(t, root, "evaluate", "assemble")
	setup := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		write := func(path, content string) {
			t.Helper()
			full := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(".github/ci/pg-majors-packages.txt", "fixture/first\n")
		write(".github/ci/pg-majors-expectations.json", `{"floors":{"fixture/first":2}}`)
		write(".github/ci/pg-majors-cross-tests.txt", "TestCrossMatrix\n")
		for _, name := range []string{"pg-majors-evaluate.py", "test-pg-majors-evaluate.sh"} {
			raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "scripts", name))
			if err != nil {
				t.Fatal(err)
			}
			write("scripts/"+name, string(raw))
		}
		for _, major := range []string{"15", "16", "17", "18"} {
			for _, shard := range []string{"1", "2"} {
				leg := fmt.Sprintf("legs/pg-majors-logs-%s-s%s-1-1/", major, shard)
				testName := fmt.Sprintf("TestFixture%sS%s", major, shard)
				write(leg+fmt.Sprintf("gotest-%s-s%s.json", major, shard),
					`{"Action":"pass","Package":"github.com/olivaresai/olivares/fixture/first","Test":"`+testName+`"}`+"\n"+
						`{"Action":"output","Package":"github.com/olivaresai/olivares/fixture/first","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=`+major+`|connected=`+major+`|server_version_num=`+major+`0000\n"}`+"\n"+
						`{"Action":"pass","Package":"github.com/olivaresai/olivares/fixture/first"}`+"\n")
				write(leg+"pg-majors-exits.txt", fmt.Sprintf("%s-s%s 0\n", major, shard))
				write(leg+"pg-majors-receipts.txt", fmt.Sprintf("PG_MAJOR_DSN_VERIFIED|major=%s|shard=%s|port=400%s%s|server_version_num=%s0000\n", major, shard, shard, major, major))
				write(leg+"pg-majors-sqlstore-list.txt", fmt.Sprintf("TestCrossMatrix\nTestFixture%sS1\nTestFixture%sS2\n", major, major))
				write(leg+fmt.Sprintf("pg-majors-selected-%s-s%s.txt", major, shard), testName+"\n")
			}
		}
		var matrixReceipts, matrixStream strings.Builder
		matrixStream.WriteString(`{"Action":"pass","Package":"github.com/olivaresai/olivares/fixture/first","Test":"TestCrossMatrix"}` + "\n")
		for _, m := range []string{"15", "16", "17", "18"} {
			fmt.Fprintf(&matrixReceipts, "PG_MAJOR_DSN_VERIFIED|major=%s|port=4100%s|server_version_num=%s0000\n", m, m, m)
			fmt.Fprintf(&matrixStream, `{"Action":"output","Package":"github.com/olivaresai/olivares/fixture/first","Output":"    guardmajormatrix_pg_test.go:452: GUARD_SHAPE_CERTIFIED|major=%s|relations=3|predicates_compared=true\n"}`+"\n", m)
			fmt.Fprintf(&matrixStream, `{"Action":"output","Package":"github.com/olivaresai/olivares/fixture/first","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=%s|connected=%s|server_version_num=%s0000\n"}`+"\n", m, m, m)
		}
		matrixStream.WriteString(`{"Action":"pass","Package":"github.com/olivaresai/olivares/fixture/first"}` + "\n")
		matrixLeg := "legs/pg-majors-logs-matrix-1-1/"
		write(matrixLeg+"gotest-matrix.json", matrixStream.String())
		write(matrixLeg+"pg-majors-exits.txt", "matrix 0\n")
		write(matrixLeg+"pg-majors-receipts.txt", matrixReceipts.String())
		write("passes.sh", script)
		return dir
	}
	run := func(t *testing.T, dir, attempt string) (int, string) {
		t.Helper()
		cmd := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "passes.sh")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GITHUB_RUN_ID=1", "GITHUB_RUN_ATTEMPT="+attempt,
			"GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary.md"))
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Run(); err != nil {
			if cmd.ProcessState == nil {
				t.Fatalf("run assembly: %v", err)
			}
			return cmd.ProcessState.ExitCode(), output.String()
		}
		return 0, output.String()
	}
	leg := func(dir, major, shard string) string {
		return filepath.Join(dir, "legs", fmt.Sprintf("pg-majors-logs-%s-s%s-1-1", major, shard))
	}
	writeFile := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("clean_legs", func(t *testing.T) {
		dir := setup(t)
		status, output := run(t, dir, "1")
		if status != 0 {
			t.Fatalf("assembly exit %d: %s", status, output)
		}
		if _, err := os.Stat(filepath.Join(dir, "gotest-matrix.json")); err != nil {
			t.Fatalf("gotest-matrix.json missing: %v", err)
		}
		ledger, err := os.ReadFile(filepath.Join(dir, "pg-majors-exits.txt"))
		if err != nil {
			t.Fatal(err)
		}
		wantLedger := "15-s1 0\n15-s2 0\n16-s1 0\n16-s2 0\n17-s1 0\n17-s2 0\n18-s1 0\n18-s2 0\nmatrix 0\n"
		if string(ledger) != wantLedger {
			t.Fatalf("merged ledger = %q, want %q", ledger, wantLedger)
		}
	})
	t.Run("missing_shard_artifact", func(t *testing.T) {
		dir := setup(t)
		if err := os.RemoveAll(leg(dir, "17", "2")); err != nil {
			t.Fatal(err)
		}
		if status, output := run(t, dir, "1"); status != 1 ||
			!strings.Contains(output, "::error::matrix leg pg17 shard 2 published no artifact") {
			t.Fatalf("missing leg: status=%d, output=%q", status, output)
		}
	})
	t.Run("missing_matrix_artifact", func(t *testing.T) {
		dir := setup(t)
		if err := os.RemoveAll(filepath.Join(dir, "legs", "pg-majors-logs-matrix-1-1")); err != nil {
			t.Fatal(err)
		}
		if status, output := run(t, dir, "1"); status != 1 ||
			!strings.Contains(output, "::error::pg-major-matrix published no artifact") {
			t.Fatalf("missing matrix: status=%d, output=%q", status, output)
		}
	})
	t.Run("missing_stream", func(t *testing.T) {
		dir := setup(t)
		if err := os.Remove(filepath.Join(leg(dir, "16", "1"), "gotest-16-s1.json")); err != nil {
			t.Fatal(err)
		}
		if status, output := run(t, dir, "1"); status != 1 ||
			!strings.Contains(output, "::error::matrix leg pg16 shard 1 published no gotest-16-s1.json") {
			t.Fatalf("missing stream: status=%d, output=%q", status, output)
		}
	})
	t.Run("duplicate_exit_status", func(t *testing.T) {
		dir := setup(t)
		writeFile(t, filepath.Join(leg(dir, "17", "1"), "pg-majors-exits.txt"), "17-s1 1\n17-s1 0\n")
		if status, output := run(t, dir, "1"); status != 1 ||
			!strings.Contains(output, "::error::matrix leg pg17 shard 1 did not publish exactly one exit status") {
			t.Fatalf("duplicate exit: status=%d, output=%q", status, output)
		}
	})
	t.Run("failing_leg_stays_red", func(t *testing.T) {
		dir := setup(t)
		writeFile(t, filepath.Join(leg(dir, "17", "2"), "pg-majors-exits.txt"), "17-s2 1\n")
		if status, output := run(t, dir, "1"); status != 1 || !strings.Contains(output, "pass pg17 shard 2: go test exit 1") {
			t.Fatalf("failing leg laundered: status=%d, output=%q", status, output)
		}
	})
	t.Run("rerun_after_the_legs", func(t *testing.T) {
		dir := setup(t)
		status, output := run(t, dir, "2")
		if status != 0 {
			t.Fatalf("evaluate rerun refused attempt-1 evidence: exit %d: %s", status, output)
		}
	})
	t.Run("newest_attempt_wins", func(t *testing.T) {
		dir := setup(t)
		fresh := filepath.Join(dir, "legs", "pg-majors-logs-17-s1-1-2")
		if err := os.MkdirAll(fresh, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"gotest-17-s1.json", "pg-majors-receipts.txt", "pg-majors-sqlstore-list.txt", "pg-majors-selected-17-s1.txt"} {
			raw, err := os.ReadFile(filepath.Join(leg(dir, "17", "1"), name))
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(fresh, name), string(raw))
		}
		writeFile(t, filepath.Join(fresh, "pg-majors-exits.txt"), "17-s1 1\n")
		if status, output := run(t, dir, "2"); status != 1 ||
			!strings.Contains(output, "pass pg17 shard 1: go test exit 1") {
			t.Fatalf("stale attempt judged instead of rerun: status=%d, output=%q", status, output)
		}
	})
}

func testJobPermissionError(root *yaml.Node) error {
	writes := func(permissions *yaml.Node) bool {
		if permissions == nil {
			return false
		}
		if permissions.Kind == yaml.ScalarNode {
			return permissions.Value == "write-all"
		}
		for i := 1; i < len(permissions.Content); i += 2 {
			if permissions.Content[i].Value == "write" {
				return true
			}
		}
		return false
	}
	if writes(mappingValue(root, "permissions")) {
		return fmt.Errorf("workflow grants write access to test jobs")
	}
	jobs := mappingValue(root, "jobs")
	for i := 0; i < len(jobs.Content); i += 2 {
		if jobs.Content[i].Value != "report-failure" && writes(mappingValue(jobs.Content[i+1], "permissions")) {
			return fmt.Errorf("test job %s grants write access", jobs.Content[i].Value)
		}
	}
	return nil
}

func TestPGMajorsEnvironmentRejectsRegressions(t *testing.T) {
	script := workflowScript(t)
	for _, tc := range []struct {
		name, old, replacement, want string
		printsEnvironment            bool
	}{
		{
			name: "original_comment_boundary",
			old:  "\n    OLIVARES_TEST_POSTGRES_REQUIRED=1 \\\n",
			replacement: "\n# This comment ends the continued env command.\n" +
				"    OLIVARES_TEST_POSTGRES_REQUIRED=1 \\\n",
			want: "invocation 1 variable OLIVARES_TEST_POSTGRES_DSN", printsEnvironment: true,
		},
		{
			name:        "missing_superuser_dsn",
			old:         "\n    OLIVARES_TEST_POSTGRES_SUPERUSER_DSN=\"postgres://postgres:postgres@127.0.0.1:${port}/postgres?sslmode=disable\" \\\n",
			replacement: "\n",
			want:        "invocation 1 variable OLIVARES_TEST_POSTGRES_SUPERUSER_DSN",
		},
		{
			name:        "last_exit_only",
			old:         "echo \"${m}-s${shard} ${pass_rc}\" >> pg-majors-exits.txt",
			replacement: "echo \"${m}-s${shard} ${pass_rc}\" > pg-majors-exits.txt",
			want:        "exit ledger",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if n := strings.Count(script, tc.old); n != 1 || tc.old == tc.replacement {
				t.Fatalf("mutation must change exactly one command fragment; matches=%d", n)
			}
			mutated := strings.Replace(script, tc.old, tc.replacement, 1)
			result := executePasses(t, mutated, "PG_SHARD=1", "PG_SHARDS=2")
			if err := checkPasses(result); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("mutation oracle = %v, want %q", err, tc.want)
			}
			if got := strings.Contains(result.stdout, unexpectedMarker); got != tc.printsEnvironment {
				t.Fatalf("synthetic environment marker printed=%t, want %t", got, tc.printsEnvironment)
			}
		})
	}
	t.Run("cross_passes_missing_other_cluster_dsn", func(t *testing.T) {
		crossScript := crossPassesScript(t)
		old := "  OLIVARES_TEST_POSTGRES_OTHER_DSN=\"postgres://postgres:postgres@127.0.0.1:${PGPORT_16}/postgres?sslmode=disable\" \\\n"
		if strings.Count(crossScript, old) != 1 {
			t.Fatalf("cross mutation target matches %d times", strings.Count(crossScript, old))
		}
		mutated := strings.Replace(crossScript, old, "", 1)
		result := executeCrossPasses(t, mutated)
		if err := checkCrossPasses(result); err == nil || !strings.Contains(err.Error(), "OLIVARES_TEST_POSTGRES_OTHER_DSN") {
			t.Fatalf("cross mutation oracle = %v", err)
		}
	})
}

func TestPGMajorsEnvironmentRejectsEarlyExit(t *testing.T) {
	script := workflowScript(t)
	for _, change := range [][2]string{
		{"\n  if env \\\n", "\n  env \\\n"},
		{"2>&1; then\n    pass_rc=0\n  else\n    pass_rc=$?\n  fi", "2>&1\n  pass_rc=$?"},
	} {
		if count := strings.Count(script, change[0]); count != 1 {
			t.Fatalf("unguarded-command mutation matches %d fragments, want one", count)
		}
		script = strings.Replace(script, change[0], change[1], 1)
	}
	result := executePasses(t, script, "PG_SHARD=2", "PG_SHARDS=2")
	if result.exitCode != 7 || len(result.invocations) != 2 || result.ledger != "15-s2 0\n" {
		t.Fatalf("early-exit receipt: status=%d, calls=%d, ledger=%q", result.exitCode, len(result.invocations), result.ledger)
	}
}

func TestPGMajorsScriptInput(t *testing.T) {
	for _, tc := range []struct{ name, document string }{
		{"malformed_yaml", "jobs: ["},
		{"missing_step", "jobs: {matrix: {steps: []}}"},
		{"duplicate_step", "jobs: {matrix: {steps: [{id: passes, run: echo}, {id: passes, run: echo}]}}"},
		{"duplicate_job_key", "jobs: {matrix: {steps: []}, matrix: {steps: [{id: passes, run: echo}]}}"},
		{"multiple_documents", "jobs: {}\n---\njobs: {}\n"},
		{"missing_run", "jobs: {matrix: {steps: [{id: passes}]}}"},
		{"sequence_run", "jobs: {matrix: {steps: [{id: passes, run: [echo]}]}}"},
		{"numeric_run", "jobs: {matrix: {steps: [{id: passes, run: 42}]}}"},
		{"empty_run", "jobs: {matrix: {steps: [{id: passes, run: ''}]}}"},
		{"alias_run", "command: &command echo\njobs: {matrix: {steps: [{id: passes, run: *command}]}}"},
		{"nul_run", `jobs: {matrix: {steps: [{id: passes, run: "echo\0"}]}}`},
		{"github_expression", "jobs: {matrix: {steps: [{id: passes, run: 'echo ${{ env.VALUE }}'}]}}"},
		{"unsupported_shell", "jobs: {matrix: {steps: [{id: passes, shell: python, run: echo}]}}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := stepScriptByID([]byte(tc.document), "passes"); err == nil {
				t.Fatal("unrepresentable workflow input was accepted")
			}
		})
	}
	t.Run("literal_script", func(t *testing.T) {
		script, err := stepScriptByID([]byte("jobs:\n  matrix:\n    steps:\n      - id: passes\n        run: |\n          echo 'literal'\n"), "passes")
		if err != nil || script != "echo 'literal'\n" {
			t.Fatalf("literal script = %q, error = %v", script, err)
		}
	})
}

func workflowScript(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "scripts", "pg-majors-passes.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if strings.TrimSpace(script) == "" {
		t.Fatal("scripts/pg-majors-passes.sh is empty")
	}
	if strings.ContainsRune(script, 0) || strings.Contains(script, "${{") {
		t.Fatal("scripts/pg-majors-passes.sh cannot be represented as a local Bash script")
	}
	return script
}

func crossPassesScript(t *testing.T) string {
	t.Helper()
	raw, _ := workflowYAML(t)
	script, err := stepScriptByID(raw, "cross-passes")
	if err != nil {
		t.Fatal(err)
	}
	return script
}

func workflowYAML(t *testing.T) ([]byte, *yaml.Node) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", ".github", "workflows", "pg-majors.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return raw, doc.Content[0]
}

func stepScriptByID(raw []byte, targetID string) (string, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return "", fmt.Errorf("decode workflow: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return "", fmt.Errorf("workflow must contain exactly one YAML document")
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) != 1 {
		return "", fmt.Errorf("workflow document is absent")
	}
	if err := validateMappings(&document); err != nil {
		return "", err
	}
	jobs := mappingValue(document.Content[0], "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return "", fmt.Errorf("workflow jobs must be a mapping")
	}
	var runs []*yaml.Node
	for i := 1; i < len(jobs.Content); i += 2 {
		steps := mappingValue(jobs.Content[i], "steps")
		if steps == nil {
			continue
		}
		if steps.Kind != yaml.SequenceNode {
			return "", fmt.Errorf("workflow steps must be a sequence")
		}
		for _, step := range steps.Content {
			id := mappingValue(step, "id")
			if id != nil && id.Kind == yaml.ScalarNode && id.Value == targetID {
				if shell := mappingValue(step, "shell"); shell != nil &&
					(shell.Kind != yaml.ScalarNode || shell.Tag != "!!str" || shell.Value != "bash") {
					return "", fmt.Errorf("%s shell must use the default Linux shell or explicit bash", targetID)
				}
				runs = append(runs, mappingValue(step, "run"))
			}
		}
	}
	if len(runs) != 1 {
		return "", fmt.Errorf("want one step with id %s, got %d", targetID, len(runs))
	}
	run := runs[0]
	if run == nil || run.Kind != yaml.ScalarNode || run.Tag != "!!str" || strings.TrimSpace(run.Value) == "" {
		return "", fmt.Errorf("%s run must be a nonempty literal string", targetID)
	}
	if strings.ContainsRune(run.Value, 0) || strings.Contains(run.Value, "${{") {
		return "", fmt.Errorf("%s run cannot be represented as a local Bash script", targetID)
	}
	return run.Value, nil
}

func validateMappings(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || seen[key.Value] {
				return fmt.Errorf("workflow mapping has a duplicate or nonscalar key")
			}
			seen[key.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := validateMappings(child); err != nil {
			return err
		}
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node != nil && node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				return node.Content[i+1]
			}
		}
	}
	return nil
}

func stepByID(job *yaml.Node, id string) *yaml.Node {
	steps := mappingValue(job, "steps")
	if steps == nil || steps.Kind != yaml.SequenceNode {
		return nil
	}
	for _, step := range steps.Content {
		if got := mappingValue(step, "id"); got != nil && got.Value == id {
			return step
		}
	}
	return nil
}

func literalStepScript(t *testing.T, root *yaml.Node, jobName, id string) string {
	t.Helper()
	step := stepByID(mappingValue(mappingValue(root, "jobs"), jobName), id)
	if step == nil {
		t.Fatalf("no %s step with id %q", jobName, id)
	}
	run := mappingValue(step, "run")
	if run == nil || run.Kind != yaml.ScalarNode {
		t.Fatalf("step %q has no literal run script", id)
	}
	if strings.Contains(run.Value, "${{") {
		t.Fatalf("step %q run script is not a local Bash script", id)
	}
	return run.Value
}

func needsJobs(job *yaml.Node) []string {
	needs := mappingValue(job, "needs")
	if needs == nil {
		return nil
	}
	if needs.Kind == yaml.ScalarNode {
		return []string{needs.Value}
	}
	var jobs []string
	for _, item := range needs.Content {
		jobs = append(jobs, item.Value)
	}
	return jobs
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

type passResult struct {
	stdout, stderr, ledger, dir string
	invocations                 [][]string
	exitCode                    int
}

func executeScript(t *testing.T, script string, extraEnv ...string) passResult {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	for _, path := range []string{bin, filepath.Join(dir, ".github", "ci"), filepath.Join(dir, "calls"), filepath.Join(dir, "scripts")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"env", "grep", "sed", "tee", "cat", "head", "python3"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(".github/ci/pg-majors-packages.txt", "# Synthetic packages; no real Go execution.\nfixture/first\nfixture/second\n", 0o600)
	write(".github/ci/pg-majors-expectations.json", `{"floors":{"fixture/first":1,"fixture/second":1}}`, 0o600)
	write(".github/ci/pg-majors-cross-tests.txt", "TestCrossMatrix\n", 0o600)
	evaluator, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "scripts", "pg-majors-evaluate.py"))
	if err != nil {
		t.Fatal(err)
	}
	write("scripts/pg-majors-evaluate.py", string(evaluator), 0o600)
	write("passes.sh", script, 0o600)
	write("bin/go", "#!"+bash+"\n"+goSubstitute, 0o700)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, "--noprofile", "--norc", "-eo", "pipefail", "passes.sh")
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + bin, "HOME=" + dir, "LC_ALL=C",
		"PGPORT_15=41515", "PGPORT_16=41616", "PGPORT_17=41717", "PGPORT_18=41818",
		"PG_M1_CALLS=" + filepath.Join(dir, "calls"), "PG_M1_UNEXPECTED=" + unexpectedMarker,
	}, extraEnv...)
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("synthetic script exceeded its deadline: %v", ctx.Err())
	}
	if runErr != nil && cmd.ProcessState == nil {
		t.Fatalf("start synthetic script: %v", runErr)
	}
	result := passResult{stdout: stdout.String(), stderr: stderr.String(), dir: dir}
	result.exitCode = cmd.ProcessState.ExitCode()
	entries, err := os.ReadDir(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "call-") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, "calls", name))
		if err != nil {
			t.Fatal(err)
		}
		result.invocations = append(result.invocations, strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"))
	}
	if ledger, err := os.ReadFile(filepath.Join(dir, "pg-majors-exits.txt")); err == nil {
		result.ledger = string(ledger)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return result
}

func executePasses(t *testing.T, script string, extraEnv ...string) passResult {
	return executeScript(t, script, extraEnv...)
}

func executeCrossPasses(t *testing.T, script string, extraEnv ...string) passResult {
	return executeScript(t, script, extraEnv...)
}

func checkPasses(result passResult) error {
	if result.exitCode != 0 {
		return fmt.Errorf("passes script exit %d: stderr=%q", result.exitCode, result.stderr)
	}
	// 4 majors × 2 invocations (sharded pkg + other pkgs on shard 1) = 8 invocations.
	if len(result.invocations) != 8 {
		return fmt.Errorf("got %d invocations, want 8", len(result.invocations))
	}
	for mIdx := 0; mIdx < 4; mIdx++ {
		major := 15 + mIdx
		if err := checkSingleMajorInvocation(2*mIdx, result.invocations[2*mIdx], major, true); err != nil {
			return err
		}
		if err := checkSingleMajorInvocation(2*mIdx+1, result.invocations[2*mIdx+1], major, false); err != nil {
			return err
		}
	}
	// Call 1=0, 2=7 -> 15-s1 7; call 3=19, 4=0 -> 16-s1 19; call 5=0, 6=0 -> 17-s1 0; call 7=0, 8=0 -> 18-s1 0.
	if result.ledger != "15-s1 7\n16-s1 19\n17-s1 0\n18-s1 0\n" {
		return fmt.Errorf("exit ledger = %q did not retain every controlled status", result.ledger)
	}
	if strings.Contains(result.stdout, unexpectedMarker) || result.stderr != "" {
		return fmt.Errorf("unexpected environment output or script diagnostic: stderr=%q", result.stderr)
	}
	return nil
}

func checkSingleMajorInvocation(i int, fields []string, major int, sharded bool) error {
	names := []string{"OLIVARES_TEST_POSTGRES_DSN", "OLIVARES_TEST_POSTGRES_ADMIN_DSN", "OLIVARES_TEST_POSTGRES_SUPERUSER_DSN",
		"OLIVARES_TEST_VECTOR_DSN", "OLIVARES_TEST_POSTGRES_REQUIRED", "OLIVARES_TEST_PG_EXPECT_MAJOR", "OLIVARES_TEST_POSTGRES_MAJOR_DSNS",
		"OLIVARES_TEST_POSTGRES_OTHER_DSN", "OLIVARES_TEST_POSTGRES_OTHER_EXPECT_MAJOR"}
	if len(fields) < len(names) {
		return fmt.Errorf("invocation %d has an incomplete receipt", i+1)
	}
	port := fmt.Sprintf("4%d%d", major, major)
	app := "postgres://olivares_app:apppw@127.0.0.1:" + port + "/olivares?sslmode=disable"
	// Per-major legs MUST NOT export MAJOR_DSNS, OTHER_DSN, or OTHER_EXPECT_MAJOR.
	want := []string{
		app,
		"postgres://olivares_admin:adminpw@127.0.0.1:" + port + "/olivares?sslmode=disable",
		"postgres://postgres:postgres@127.0.0.1:" + port + "/postgres?sslmode=disable",
		app,
		"1",
		fmt.Sprint(major),
		"<absent>",
		"<absent>",
		"<absent>",
	}
	for j, name := range names {
		if fields[j] != want[j] {
			return fmt.Errorf("invocation %d variable %s = %q, want %q", i+1, name, fields[j], want[j])
		}
	}
	args := fields[len(names):]
	if sharded {
		if len(args) != 10 || args[0] != "test" || args[1] != "-json" || args[2] != "-run" ||
			!strings.HasPrefix(args[3], "^(") || !strings.HasSuffix(args[3], ")$") ||
			strings.Contains(args[3], "TestCrossMatrix") ||
			args[4] != "-skip" || args[5] != "^$" || args[6] != "-count=1" ||
			args[7] != "-timeout" || args[8] != "300m" || args[9] != "github.com/olivaresai/olivares/fixture/first" {
			return fmt.Errorf("invocation %d sharded args = %v", i+1, args)
		}
	} else {
		wantArgs := []string{"test", "-json", "-skip", "^$", "-count=1", "-timeout", "300m",
			"github.com/olivaresai/olivares/fixture/second"}
		if !reflect.DeepEqual(args, wantArgs) {
			return fmt.Errorf("invocation %d other-pkg args = %v, want %v", i+1, args, wantArgs)
		}
	}
	return nil
}

func checkCrossPasses(result passResult) error {
	if result.exitCode != 0 {
		return fmt.Errorf("cross-passes script exit %d: stderr=%q", result.exitCode, result.stderr)
	}
	if len(result.invocations) != 4 {
		return fmt.Errorf("got %d cross-major invocations, want 4", len(result.invocations))
	}
	majorMap := "15=postgres://postgres:postgres@127.0.0.1:41515/postgres?sslmode=disable," +
		"16=postgres://postgres:postgres@127.0.0.1:41616/postgres?sslmode=disable," +
		"17=postgres://postgres:postgres@127.0.0.1:41717/postgres?sslmode=disable," +
		"18=postgres://postgres:postgres@127.0.0.1:41818/postgres?sslmode=disable"
	names := []string{"OLIVARES_TEST_POSTGRES_DSN", "OLIVARES_TEST_POSTGRES_ADMIN_DSN", "OLIVARES_TEST_POSTGRES_SUPERUSER_DSN",
		"OLIVARES_TEST_VECTOR_DSN", "OLIVARES_TEST_POSTGRES_REQUIRED", "OLIVARES_TEST_PG_EXPECT_MAJOR", "OLIVARES_TEST_POSTGRES_MAJOR_DSNS",
		"OLIVARES_TEST_POSTGRES_OTHER_DSN", "OLIVARES_TEST_POSTGRES_OTHER_EXPECT_MAJOR"}
	for idx, major := range []int{15, 16, 17, 18} {
		fields := result.invocations[idx]
		if len(fields) < len(names) {
			return fmt.Errorf("cross invocation %d incomplete", idx+1)
		}
		port := fmt.Sprintf("4%d%d", major, major)
		other := 15 + (major-15+1)%4
		app := "postgres://olivares_app:apppw@127.0.0.1:" + port + "/olivares?sslmode=disable"
		want := []string{
			app,
			"postgres://olivares_admin:adminpw@127.0.0.1:" + port + "/olivares?sslmode=disable",
			"postgres://postgres:postgres@127.0.0.1:" + port + "/postgres?sslmode=disable",
			app,
			"1",
			fmt.Sprint(major),
			majorMap,
			fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:4%d%d/postgres?sslmode=disable", other, other),
			fmt.Sprint(other),
		}
		for j, name := range names {
			if fields[j] != want[j] {
				return fmt.Errorf("cross invocation %d variable %s = %q, want %q", idx+1, name, fields[j], want[j])
			}
		}
		wantRun := "^(TestCrossMatrix)$"
		if idx > 0 {
			wantRun = "^TestDRDestinationUnrelatedCluster$"
		}
		wantArgs := []string{"test", "-json", "-run", wantRun, "-skip", "^$", "-count=1", "-timeout", "15m",
			"github.com/olivaresai/olivares/fixture/first"}
		if !reflect.DeepEqual(fields[len(names):], wantArgs) {
			return fmt.Errorf("cross invocation %d args = %v, want %v", idx+1, fields[len(names):], wantArgs)
		}
	}
	if result.ledger != "matrix 7\n" {
		return fmt.Errorf("cross ledger = %q, want matrix 7", result.ledger)
	}
	return nil
}

const goSubstitute = `set -eu
if [[ "${1:-}" == "test" && "${2:-}" == "-list" ]]; then
  printf 'TestAlpha\nTestBeta\nTestGamma\nTestDelta\nTestCrossMatrix\nok github.com/olivaresai/olivares/fixture/first 0.01s\n'
  exit 0
fi
count=0
if [[ -f "$PG_M1_CALLS/count" ]]; then
  count=$(<"$PG_M1_CALLS/count")
fi
count=$((count + 1))
printf '%s\n' "$count" > "$PG_M1_CALLS/count"
padded=$(printf '%02d' "$count")
{
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_DSN-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_ADMIN_DSN-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_SUPERUSER_DSN-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_VECTOR_DSN-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_REQUIRED-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_PG_EXPECT_MAJOR-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_MAJOR_DSNS-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_OTHER_DSN-<absent>}"
  printf '%s\0' "${OLIVARES_TEST_POSTGRES_OTHER_EXPECT_MAJOR-<absent>}"
  printf '%s\0' "$@"
} > "$PG_M1_CALLS/call-$padded"
case "$count" in
  2) exit 7 ;;
  3) exit 19 ;;
  *) exit 0 ;;
esac
`
