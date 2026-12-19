// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type exitSentinel int

func resetGlobals() {
	exempted = nil
	verifiedTargets = nil
	exemptedRoots = map[string]bool{}
	helperPremiseChecked = map[string]bool{}
}

func catchExit(t *testing.T, fn func()) (code int, exited bool) {
	t.Helper()
	prev := exitFunc
	exitFunc = func(c int) { panic(exitSentinel(c)) }
	defer func() {
		exitFunc = prev
		if r := recover(); r != nil {
			if c, ok := r.(exitSentinel); ok {
				code = int(c)
				exited = true
				return
			}
			panic(r)
		}
	}()
	fn()
	return 0, false
}

func writeFixture(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestSplitShellAndExpand(t *testing.T) {
	env := map[string]string{"TARGET": "test:race-hot:modules", "BIN": "/usr/local/bin/task"}

	cmds := splitShell(`\task "$TARGET" 'literal $TARGET' # comment ignored`, env)
	if len(cmds) != 1 {
		t.Fatalf("got %d commands, want 1: %v", len(cmds), cmds)
	}
	want := []shellWord{
		{value: "task", ok: true},
		{value: "test:race-hot:modules", ok: true},
		{value: "literal $TARGET", ok: true},
	}
	if !reflect.DeepEqual(cmds[0], want) {
		t.Fatalf("cmds[0] = %+v, want %+v", cmds[0], want)
	}

	// Line continuation + redirections + array assignment + function def.
	cmds = splitShell("HOT=( \"a\" \"b\" )\nskip_match() {\n  echo hi >/dev/null 2>&1\n}\n$BIN \\\n  ${TARGET}\n", env)
	if len(cmds) < 4 {
		t.Fatalf("expected at least 4 commands, got %v", cmds)
	}
	if cmds[0][0].value != `HOT=( "a" "b" )` {
		t.Fatalf("array assignment parsed as %q", cmds[0][0].value)
	}
	if cmds[1][0].value != "skip_match()" {
		t.Fatalf("function def parsed as %q", cmds[1][0].value)
	}
	last := cmds[len(cmds)-1]
	if len(last) != 2 || last[0].value != "/usr/local/bin/task" || last[1].value != "test:race-hot:modules" {
		t.Fatalf("line-continued command = %+v", last)
	}

	// Unresolvable variables, GitHub expressions, and go-task templates mark ok=false.
	for _, snippet := range []string{"$UNKNOWN", `"${{ github.ref }}"`, "{{.GO_CMD}}", "$(echo hi)"} {
		got := splitShell(snippet, env)
		if len(got) != 1 || len(got[0]) != 1 || got[0][0].ok {
			t.Errorf("splitShell(%q) = %+v, want single unresolved word", snippet, got)
		}
	}

	// Process substitution does not invent pseudo-commands.
	proc := splitShell("mapfile -t M < <(go work edit -json)\n", nil)
	if len(proc) != 1 || proc[0][0].value != "mapfile" {
		t.Fatalf("process substitution split unexpectedly: %+v", proc)
	}
}

func TestCommandSubstitutions(t *testing.T) {
	body := `
# comment with ` + "`go test ./...`" + ` must be ignored
X="$(bash scripts/race-hot-tests.sh)"
Y=$((1 + 2))
Z=` + "`echo nested`" + `
`
	subs := commandSubstitutions(body)
	want := []string{"bash scripts/race-hot-tests.sh", "echo nested"}
	if !reflect.DeepEqual(subs, want) {
		t.Fatalf("commandSubstitutions = %v, want %v", subs, want)
	}
}

func TestPureHelpers(t *testing.T) {
	if !isAssignPrefix("FOO=") || !isAssignPrefix("FOO_1+=") || isAssignPrefix("1FOO=") || isAssignPrefix("FOO") {
		t.Fatal("isAssignPrefix failed expectations")
	}
	if !allDigits("2") || !allDigits("123") || allDigits("") || allDigits("2a") {
		t.Fatal("allDigits failed expectations")
	}
	if !underTree("cloud/control-plane", "cloud/control-plane") ||
		!underTree("cloud/control-plane/sub", "cloud/control-plane") ||
		underTree("cloud/control-plane-evil", "cloud/control-plane") ||
		underTree(filepath.Clean("cloud/control-plane/../../modules"), "cloud/control-plane") {
		t.Fatal("underTree failed component-awareness check")
	}
	if !isFunctionDefinition("skip_match()") || isFunctionDefinition("1bad()") || isFunctionDefinition("plain") {
		t.Fatal("isFunctionDefinition failed expectations")
	}
	if !isDashC("-c") || !isDashC("-lc") || !isDashC("-euc") || isDashC("--command") || isDashC("-u") || isDashC("-") {
		t.Fatal("isDashC failed expectations")
	}

	cmd := splitShell("FOO=1 if nice go test ./...", nil)[0]
	after, ok := commandAfterSyntax(cmd)
	if !ok || after[0].value != "nice" {
		t.Fatalf("commandAfterSyntax = (%+v, %v), want head nice", after, ok)
	}
	if _, ok := commandAfterSyntax(splitShell("fi", nil)[0]); ok {
		t.Fatal("expected fi to be whole-line syntax")
	}
	if _, ok := commandAfterSyntax(splitShell("helper_fn() {", nil)[0]); ok {
		t.Fatal("expected function definition to be skipped as non-command")
	}

	if !commandRunsGoTest(splitShell("FOO=1 go test ./...", nil)[0]) {
		t.Fatal("expected direct go test to be detected")
	}
	if !commandRunsGoTest(splitShell(`bash -c "cd modules && go test ./..."`, nil)[0]) {
		t.Fatal("expected nested bash -c go test to be detected")
	}
	if commandRunsGoTest(splitShell("echo go test ./...", nil)[0]) {
		t.Fatal("echo decoy should not count as running go test")
	}

	kind, inline, exe, _ := recipeExecutable(splitShell("bash -lc 'go test ./...'", nil)[0])
	if kind != execInline || inline != "go test ./..." || !exe.ok {
		t.Fatalf("recipeExecutable(bash -lc) = (%d, %q, %+v)", kind, inline, exe)
	}
	kind, opt, _, _ := recipeExecutable(splitShell("env -u OLIVARES_TEST_POSTGRES_DSN go test", nil)[0])
	if kind != execOption || opt != "-u" {
		t.Fatalf("recipeExecutable(env -u) = (%d, %q), want execOption -u", kind, opt)
	}
	kind, _, exe, _ = recipeExecutable(splitShell("env FOO=1 go test", nil)[0])
	if kind != execWord || exe.value != "go" {
		t.Fatalf("recipeExecutable(env FOO=1 go) = (%d, %+v), want execWord go", kind, exe)
	}
	kind, _, _, _ = recipeExecutable(splitShell("FOO=1 BAR=2", nil)[0])
	if kind != execNone {
		t.Fatalf("recipeExecutable(assignments only) = %d, want execNone", kind)
	}

	// shellSetsOptIn
	for _, bad := range []string{
		"OLIVARES_PG_LOCAL_DEFAULTS=1 task test:race",
		"export OLIVARES_PG_LOCAL_DEFAULTS=1",
		"export -- OLIVARES_PG_LOCAL_DEFAULTS=1",
		"readonly OLIVARES_PG_LOCAL_DEFAULTS=1",
		"declare -x OLIVARES_PG_LOCAL_DEFAULTS=1",
	} {
		if !shellSetsOptIn(bad) {
			t.Errorf("shellSetsOptIn(%q) = false, want true", bad)
		}
	}
	if shellSetsOptIn("echo OLIVARES_PG_LOCAL_DEFAULTS=1") {
		t.Error("echo mentioning opt-in as argument should not trigger shellSetsOptIn")
	}

	// mapEnv shadowing with expression deletes outer key.
	base := map[string]string{"A": "1", "B": "2"}
	merged := mapEnv(map[string]any{"env": map[string]any{"A": "${{ secrets.X }}", "C": "3"}}, base)
	if _, exists := merged["A"]; exists || merged["B"] != "2" || merged["C"] != "3" {
		t.Fatalf("mapEnv = %v, want B=2 C=3 and A deleted", merged)
	}

	if got := repoRootFor("/a/b/.github/workflows/ci.yml", ""); got != "/a/b" {
		t.Fatalf("repoRootFor inferred = %q, want /a/b", got)
	}
	if got := repoRootFor("/a/b/ci.yml", "/explicit"); got != "/explicit" {
		t.Fatalf("repoRootFor explicit = %q, want /explicit", got)
	}
	if got := describe("race-modules", "test:race-hot:modules"); got != "./modules" {
		t.Fatalf("describe known = %q, want ./modules", got)
	}
	if got := describe("custom", "test:race-custom"); !strings.Contains(got, "test:race-custom") {
		t.Fatalf("describe unknown = %q", got)
	}
}

func TestShellFromAndTargetsFrom(t *testing.T) {
	task := map[string]any{
		"deps": []any{"dep-a"},
		"cmds": []any{
			"echo hello",
			map[string]any{"cmd": "echo world", "vars": map[string]any{"V": map[string]any{"sh": "echo var"}}},
			map[string]any{"task": "sub-task"},
			map[string]any{"defer": map[string]any{"task": "cleanup-task"}},
		},
		"status": []any{"test -f ok"},
	}
	surfaces := shellSurfaces(task)
	if len(surfaces) != 4 {
		t.Fatalf("shellSurfaces returned %d entries (%+v), want 4", len(surfaces), surfaces)
	}
	dels := delegates(task)
	wantDels := []string{"cleanup-task", "dep-a", "sub-task"}
	if !reflect.DeepEqual(dels, wantDels) {
		t.Fatalf("delegates = %v, want %v", dels, wantDels)
	}
}

func TestDiscoverLegs(t *testing.T) {
	resetGlobals()
	root := t.TempDir()
	writeFixture(t, root, ".github/actions/run-race/action.yml", `name: run-race
runs:
  using: composite
  steps:
    - shell: bash
      run: task test:race-hot:root
`)
	writeFixture(t, root, "scripts/invoke.sh", "task test:race-hot:workspace\n")
	wfPath := writeFixture(t, root, ".github/workflows/ci.yml", `name: ci
env:
  MOD_TARGET: test:race-hot:modules
jobs:
  race-modules:
    steps:
      - run: |
          echo "not a leg: test:race-fake"
          \task "$MOD_TARGET"
  race-rest:
    steps:
      - uses: ./.github/actions/run-race
      - run: bash scripts/invoke.sh
`)

	wf := loadMap(wfPath)
	jobs := section(wf, "jobs", wfPath)
	got := discoverLegs(wf, jobs, wfPath, root)
	if len(got) != 3 {
		t.Fatalf("discoverLegs returned %d legs (%+v), want 3", len(got), got)
	}
	if got[0].job != "race-modules" || got[0].task != "test:race-hot:modules" {
		t.Fatalf("unexpected leg[0]: %+v", got[0])
	}
	if got[1].job != "race-rest" || got[1].task != "test:race-hot:root" {
		t.Fatalf("unexpected leg[1]: %+v", got[1])
	}
	if got[2].job != "race-rest" || got[2].task != "test:race-hot:workspace" {
		t.Fatalf("unexpected leg[2]: %+v", got[2])
	}

	// Reusable job (`uses:`) must exitUnverified.
	reusableWf := writeFixture(t, root, ".github/workflows/reuse.yml", `jobs:
  call-other:
    uses: ./.github/workflows/other.yml
`)
	rwf := loadMap(reusableWf)
	rjobs := section(rwf, "jobs", reusableWf)
	code, exited := catchExit(t, func() {
		discoverLegs(rwf, rjobs, reusableWf, root)
	})
	if !exited || code != exitUnverified {
		t.Fatalf("reusable job exit = (%d, %v), want (%d, true)", code, exited, exitUnverified)
	}
}

func TestCheckNoJobEnablesLocalRegime(t *testing.T) {
	resetGlobals()
	root := t.TempDir()
	writeFixture(t, root, "local.env", "readonly OLIVARES_PG_LOCAL_DEFAULTS=1\n")

	wfPath := writeFixture(t, root, ".github/workflows/local.yml", `env:
  OLIVARES_PG_LOCAL_DEFAULTS: "1"
jobs:
  j1:
    env:
      OLIVARES_PG_LOCAL_DEFAULTS: "1"
    steps:
      - env:
          OLIVARES_PG_LOCAL_DEFAULTS: "1"
        run: export OLIVARES_PG_LOCAL_DEFAULTS=1
      - run: source ./local.env
`)
	wf := loadMap(wfPath)
	jobs := section(wf, "jobs", wfPath)
	findings := checkNoJobEnablesLocalRegime(jobs, wf, wfPath, root)
	if len(findings) != 5 {
		t.Fatalf("expected 5 local-regime findings, got %d: %v", len(findings), findings)
	}

	// Unreadable sourced file must exitUnverified.
	badSrcWf := writeFixture(t, root, ".github/workflows/badsrc.yml", `jobs:
  j1:
    steps:
      - run: source ./does-not-exist.env
`)
	bwf := loadMap(badSrcWf)
	bjobs := section(bwf, "jobs", badSrcWf)
	code, exited := catchExit(t, func() {
		checkNoJobEnablesLocalRegime(bjobs, bwf, badSrcWf, root)
	})
	if !exited || code != exitUnverified {
		t.Fatalf("unreadable sourced file exit = (%d, %v), want (%d, true)", code, exited, exitUnverified)
	}
}

func TestCheckEveryRaceTargetIsWrapped(t *testing.T) {
	t.Run("valid wrapped target", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		writeFixture(t, root, "scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    cmds:
      - bash scripts/with-pg-env.sh go test -race ./...
`)
		tf := loadMap(tfPath)
		tasks := section(tf, "tasks", tfPath)
		findings := checkEveryRaceTargetIsWrapped(tasks, tfPath, root)
		if len(findings) != 0 {
			t.Fatalf("expected 0 findings, got %v", findings)
		}
	})

	t.Run("unwrapped go test detected", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    cmds:
      - go test -race ./...
`)
		tf := loadMap(tfPath)
		tasks := section(tf, "tasks", tfPath)
		findings := checkEveryRaceTargetIsWrapped(tasks, tfPath, root)
		if len(findings) != 1 || !strings.Contains(findings[0], "WITHOUT with-pg-env.sh") {
			t.Fatalf("expected unwrapped finding, got %v", findings)
		}
	})

	t.Run("counterfeit wrapper under relocated dir detected", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		writeFixture(t, root, "scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		writeFixture(t, root, "relocated/scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    dir: relocated
    cmds:
      - bash scripts/with-pg-env.sh go test -race ./...
`)
		tf := loadMap(tfPath)
		tasks := section(tf, "tasks", tfPath)
		findings := checkEveryRaceTargetIsWrapped(tasks, tfPath, root)
		if len(findings) != 1 || !strings.Contains(findings[0], "is not the wrapper") {
			t.Fatalf("expected counterfeit wrapper finding, got %v", findings)
		}
	})

	t.Run("wrapper argv overriding or unsetting posture detected", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		writeFixture(t, root, "scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    cmds:
      - bash scripts/with-pg-env.sh bash -c 'unset OLIVARES_TEST_POSTGRES_DSN && go test ./...'
`)
		tf := loadMap(tfPath)
		tasks := section(tf, "tasks", tfPath)
		findings := checkEveryRaceTargetIsWrapped(tasks, tfPath, root)
		if len(findings) == 0 || !strings.Contains(findings[0], "unsets OLIVARES_TEST_POSTGRES_DSN") {
			t.Fatalf("expected unset posture finding, got %v", findings)
		}
	})

	t.Run("unknown target key exits unverified", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    mystery_key: true
    cmds:
      - bash scripts/with-pg-env.sh go test ./...
`)
		tf := loadMap(tfPath)
		tasks := section(tf, "tasks", tfPath)
		code, exited := catchExit(t, func() {
			checkEveryRaceTargetIsWrapped(tasks, tfPath, root)
		})
		if !exited || code != exitUnverified {
			t.Fatalf("unknown key exit = (%d, %v), want (%d, true)", code, exited, exitUnverified)
		}
	})

	t.Run("reviewed exemption verified and drift caught", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-cloud:
    cmds:
      - task: test:cloud
  test:cloud:
    dir: cloud/control-plane
    cmds:
      - go test -race ./...
`)
		tf := loadMap(tfPath)
		tasks := section(tf, "tasks", tfPath)
		findings := checkEveryRaceTargetIsWrapped(tasks, tfPath, root)
		if len(findings) != 0 || len(exempted) != 1 || !exemptedRoots["test:race-cloud"] {
			t.Fatalf("valid exemption unexpected: findings=%v exempted=%v roots=%v", findings, exempted, exemptedRoots)
		}

		resetGlobals()
		driftPath := writeFixture(t, root, "Taskfile-drift.yml", `version: '3'
tasks:
  test:race-cloud:
    cmds:
      - task: test:cloud
  test:cloud:
    dir: modules
    cmds:
      - go test -race ./...
`)
		dtf := loadMap(driftPath)
		dtasks := section(dtf, "tasks", driftPath)
		findings = checkEveryRaceTargetIsWrapped(dtasks, driftPath, root)
		if len(findings) != 1 || !strings.Contains(findings[0], "no longer mentions cloud/control-plane") {
			t.Fatalf("expected exemption drift finding, got %v", findings)
		}
	})
}

func TestCheckWiringAndImageAgreement(t *testing.T) {
	const pinnedImg = "postgres:16@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	t.Run("checkWiring valid single pair exits 0", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		writeFixture(t, root, "scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		wfPath := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  race-unit:
    services:
      postgres:
        image: `+pinnedImg+`
    steps:
      - run: task test:race-unit
`)
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    cmds:
      - bash scripts/with-pg-env.sh go test -race ./...
`)
		code, exited := catchExit(t, func() {
			checkWiring(wfPath, tfPath, "race-unit", "test:race-unit", root)
		})
		if !exited || code != exitOK {
			t.Fatalf("checkWiring valid exit = (%d, %v), want (%d, true)", code, exited, exitOK)
		}
	})

	t.Run("checkWiring missing postgres service exits 1", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		writeFixture(t, root, "scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		wfPath := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  race-unit:
    steps:
      - run: task test:race-unit
`)
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    cmds:
      - bash scripts/with-pg-env.sh go test -race ./...
`)
		code, exited := catchExit(t, func() {
			checkWiring(wfPath, tfPath, "race-unit", "test:race-unit", root)
		})
		if !exited || code != exitFinding {
			t.Fatalf("checkWiring missing pg exit = (%d, %v), want (%d, true)", code, exited, exitFinding)
		}
	})

	t.Run("checkWiring unpinned postgres image exits 1", func(t *testing.T) {
		resetGlobals()
		root := t.TempDir()
		writeFixture(t, root, "scripts/with-pg-env.sh", "#!/usr/bin/env bash\nexec \"$@\"\n")
		wfPath := writeFixture(t, root, ".github/workflows/ci.yml", `jobs:
  race-unit:
    services:
      postgres:
        image: postgres:16
    steps:
      - run: task test:race-unit
`)
		tfPath := writeFixture(t, root, "Taskfile.yml", `version: '3'
tasks:
  test:race-unit:
    cmds:
      - bash scripts/with-pg-env.sh go test -race ./...
`)
		code, exited := catchExit(t, func() {
			checkWiring(wfPath, tfPath, "race-unit", "test:race-unit", root)
		})
		if !exited || code != exitFinding {
			t.Fatalf("checkWiring unpinned pg exit = (%d, %v), want (%d, true)", code, exited, exitFinding)
		}
	})

	t.Run("checkImageAgreement agree, disagree, and absent", func(t *testing.T) {
		root := t.TempDir()
		agreeWf := writeFixture(t, root, "agree.yml", `jobs:
  a:
    services:
      postgres:
        image: `+pinnedImg+`
  b:
    services:
      postgres:
        image: `+pinnedImg+`
`)
		code, exited := catchExit(t, func() { checkImageAgreement(agreeWf) })
		if !exited || code != exitOK {
			t.Fatalf("agree exit = (%d, %v), want (%d, true)", code, exited, exitOK)
		}

		disagreeWf := writeFixture(t, root, "disagree.yml", `jobs:
  a:
    services:
      postgres:
        image: `+pinnedImg+`
  b:
    services:
      postgres:
        image: postgres:17@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff
`)
		code, exited = catchExit(t, func() { checkImageAgreement(disagreeWf) })
		if !exited || code != exitFinding {
			t.Fatalf("disagree exit = (%d, %v), want (%d, true)", code, exited, exitFinding)
		}

		absentWf := writeFixture(t, root, "absent.yml", `jobs:
  a:
    steps:
      - run: echo no pg
`)
		code, exited = catchExit(t, func() { checkImageAgreement(absentWf) })
		if !exited || code != exitUnverified {
			t.Fatalf("absent exit = (%d, %v), want (%d, true)", code, exited, exitUnverified)
		}
	})
}
