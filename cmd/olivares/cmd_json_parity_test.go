// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/jsoncontract"
)

// TestJSONOutputIsUnchangedAgainstABaseBinary runs the SAME command through two
// built binaries and asserts `-o json` keeps its contract: nothing removed, renamed,
// retyped or answering another value; an added field, check or entry and a new order
// pass and are named in the report (internal/jsoncontract). It was a byte-for-byte
// comparison until 1.0.2, which turned main red once at every added doctor check.
//
// WHY A SECOND BINARY AND NOT A GOLDEN. The claim the whole presentation change
// rests on is "the text form is free to become readable because a script reads
// -o json, whose bytes are unchanged". A golden captured in this branch proves the
// bytes are stable within the branch; it cannot prove they are the same as the
// bytes the previous binary emitted, which is the claim. Only two binaries can.
//
// It SELF-SKIPS without OLIVARES_JSON_PARITY_BASE, and says how to run it. That is
// a skip and not a pass: a run that did not happen is reported as one. With
// OLIVARES_JSON_PARITY_REPORT naming a file, it writes there every difference it found,
// allowed or not (scripts/json-parity.sh puts it in the job's summary).
//
//	go build -o /tmp/olivares-new ./cmd/olivares
//	git archive <base-sha> | tar -x -C /tmp/base && (cd /tmp/base && go build -o /tmp/olivares-base ./cmd/olivares)
//	OLIVARES_JSON_PARITY_BASE=/tmp/olivares-base OLIVARES_JSON_PARITY_NEW=/tmp/olivares-new \
//	  go test ./cmd/olivares -run TestJSONOutputIsUnchangedAgainstABaseBinary
//
// The commands are the eight that answer with no engine, no database and no network,
// chosen so the comparison measures the binaries and not the state around them. The build's
// own documents are not among them: the API description (`olivares openapi`) grows with every
// additive field and the committed snapshot holds it (openapi:check, sdk:check), and the
// migration manifest grows with every migration and the append-only migration gates hold it.
func TestJSONOutputIsUnchangedAgainstABaseBinary(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("OLIVARES_JSON_PARITY_BASE"))
	next := strings.TrimSpace(os.Getenv("OLIVARES_JSON_PARITY_NEW"))
	if base == "" || next == "" {
		t.Skip("set OLIVARES_JSON_PARITY_BASE and OLIVARES_JSON_PARITY_NEW to two built binaries " +
			"(see the comment above this test); NOT RUN is not a pass")
	}
	for _, p := range []string{base, next} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("binary %s: %v", p, err)
		}
	}

	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	data := filepath.Join(dir, "data")
	root := filepath.Join(dir, "tools")
	for _, d := range []string{home, data, root} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// The eight that answer with no engine, no database and no network, so the
	// comparison measures the binaries and not the state around them. Commands that
	// refuse for want of a server write their refusal to STDERR and nothing to
	// stdout, which would compare two empty strings and prove nothing — they are
	// excluded here rather than counted as passes.
	cases := [][]string{
		{"version"},
		{"doctor", "--data-dir", data},
		{"keys", "status"},
		{"license", "status"},
		{"config", "effective"},
		{"dr", "ls"},
		{"agent", "tool", "detect", "--driver", "claude", "--root", root},
		{"agent", "tool", "ls", "--root", root},
	}
	if len(cases) != 8 {
		t.Fatalf("expected eight named JSON commands, got %d", len(cases))
	}

	// BOTH binaries run from the SAME absolute path, one after the other. `doctor`
	// reports the path of the binary it is inspecting, so two binaries with
	// different names differ in their JSON for a reason that has nothing to do with
	// the presentation — and a comparison that reports that as a change is one
	// nobody will trust the second time. Measured: it was the only difference
	// `doctor` had.
	slot := filepath.Join(dir, "bin", "olivares")
	if runtime.GOOS == "windows" {
		slot += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(slot), 0o755); err != nil {
		t.Fatal(err)
	}
	install := func(from string) {
		t.Helper()
		b, err := os.ReadFile(from) // #nosec G304 -- the path comes from the test's own environment
		if err != nil {
			t.Fatalf("read %s: %v", from, err)
		}
		// UNLINK first. Writing over a binary that has just run answers ETXTBSY;
		// removing the name and creating a new one does not, because the running
		// image keeps the old inode and nobody is holding this name.
		if err := os.Remove(slot); err != nil && !os.IsNotExist(err) {
			t.Fatalf("clear the slot: %v", err)
		}
		if err := os.WriteFile(slot, b, 0o755); err != nil { // #nosec G306 -- it has to be executable
			t.Fatalf("install %s: %v", from, err)
		}
	}

	// The container runtime is part of the host, and `doctor` asks it whether the session
	// image is there. A live podman answers in its own time: on a busy runner one binary got
	// «podman did not answer within 5s» and the next one «not on this host», a
	// difference of the host, not of the binaries. Both binaries get the same runtime: a
	// podman first on PATH that says at once, as podman does in its exit code, that the image
	// is absent. The check still runs whole, from finding the runtime to reading its answer.
	env := append(os.Environ(),
		"HOME="+home,
		"OLIVARES_DATA_DIR="+data,
		"NO_COLOR=1",
	)
	var podman string
	if runtime.GOOS != "windows" {
		runtimeDir := filepath.Join(dir, "runtime")
		podman = filepath.Join(runtimeDir, "podman")
		if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// `podman image exists` exits 1 for an image that is not there and prints nothing.
		if err := os.WriteFile(podman, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil { // #nosec G306 -- it has to be executable
			t.Fatal(err)
		}
		env = append(env,
			"PATH="+runtimeDir+string(os.PathListSeparator)+os.Getenv("PATH"),
			"OLIVARES_SESSION_CONTAINER_RUNTIME=podman",
			"OLIVARES_SESSION_CONTAINER_IMAGE=",
		)
	}

	run := func(bin string, args []string) ([]byte, int) {
		install(bin)
		cmd := exec.Command(slot, append(append([]string{}, args...), "-o", "json")...) // #nosec G204 -- both paths come from the test's own environment
		cmd.Env = env
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = nil
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if err != nil {
			if ok := asExitError(err, &ee); ok {
				code = ee.ExitCode()
			} else {
				code = -1
			}
		}
		return out.Bytes(), code
	}

	compared := 0
	var report []string
	// The report names every difference the comparison found, allowed or not, for the job's summary
	// (scripts/json-parity.sh): an added field or check passes, and it is said.
	defer func() {
		path := strings.TrimSpace(os.Getenv("OLIVARES_JSON_PARITY_REPORT"))
		if path == "" {
			return
		}
		said := report
		if compared != len(cases) {
			// A command not compared is not measured: never «no difference».
			said = append(said, fmt.Sprintf("not measured: compared %d of %d commands", compared, len(cases)))
		}
		body := "no difference: every command answered the same JSON\n"
		if len(said) > 0 {
			body = strings.Join(said, "\n") + "\n"
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Errorf("write the parity report %s: %v", path, err)
		}
	}()
	seen := make(map[string]bool, len(cases))
	for _, args := range cases {
		name := strings.Join(args, " ")
		if seen[name] {
			t.Fatalf("duplicate JSON parity command: %s", name)
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			gotBase, codeBase := run(base, args)
			gotNext, codeNext := run(next, args)
			if len(bytes.TrimSpace(gotBase)) == 0 && len(bytes.TrimSpace(gotNext)) == 0 {
				t.Fatalf("%s produced no JSON on either binary (exit %d/%d)",
					name, codeBase, codeNext)
			}
			if codeBase != codeNext {
				report = append(report, fmt.Sprintf("%s: exit code changed from %d to %d", name, codeBase, codeNext))
				t.Errorf("%s: exit code changed from %d to %d", name, codeBase, codeNext)
			}
			changes, err := jsoncontract.Compare(gotBase, gotNext)
			if err != nil {
				report = append(report, name+": "+err.Error())
				t.Errorf("%s: %v\nbase:\n%s\nnew:\n%s", name, err, gotBase, gotNext)
			}
			for _, c := range changes {
				report = append(report, name+": "+c.String())
				if c.Breaks() {
					t.Errorf("%s: -o json breaks its contract: %s\nbase:\n%s\nnew:\n%s", name, c, gotBase, gotNext)
				} else {
					t.Logf("%s: %s (the contract allows it)", name, c)
				}
			}
			// A doctor that checks the container runtime asked the test's podman and not the
			// host's: otherwise the comparison measures the host again.
			if args[0] == "doctor" && podman != "" && bytes.Contains(gotNext, []byte(`"container-runtime"`)) &&
				!bytes.Contains(gotNext, []byte("podman at "+podman)) {
				t.Errorf("%s did not ask the test's container runtime %s:\n%s", name, podman, gotNext)
			}
			compared++
		})
	}
	if compared != len(cases) {
		t.Fatalf("compared %d of %d commands against their JSON contract", compared, len(cases))
	}
	t.Logf("compared %d of %d commands against their JSON contract", compared, len(cases))
}

// Exercise the same named test and exit status that the battery consumes.
func TestJSONParityRejectsASilentCommand(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fixture.go")
	const fixture = `package main
import "os"

func main() {
	if os.Args[1] != "version" {
		_, _ = os.Stdout.WriteString("{}\n")
	}
}
`
	if err := os.WriteFile(source, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "fixture.exe")
	build := exec.Command("go", "build", "-o", binary, source)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build parity fixture: %v\n%s", err, out)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_JSON_PARITY_BASE", binary)
	t.Setenv("OLIVARES_JSON_PARITY_NEW", binary)
	report := filepath.Join(dir, "report.txt")
	t.Setenv("OLIVARES_JSON_PARITY_REPORT", report)
	cmd := exec.Command(self, "-test.run=^TestJSONOutputIsUnchangedAgainstABaseBinary$", "-test.v")
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("expected the parity check to fail when one command is silent: %v\n%s", err, out)
	}
	for _, want := range []string{"version produced no JSON on either binary", "compared 7 of 8 commands against their JSON contract"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Fatalf("parity failure did not report %q:\n%s", want, out)
		}
	}
	// The report a job's summary shows says the silent command was not measured, never «no difference».
	said, err := os.ReadFile(report)
	if err != nil || !bytes.Contains(said, []byte("not measured: compared 7 of 8 commands")) ||
		bytes.Contains(said, []byte("no difference")) {
		t.Fatalf("the report does not say what was not measured: %v\n%s", err, said)
	}
}

// asExitError keeps the errors import out of the file for one type assertion.
//
// It is declared HERE and only here. This file carries no build constraint, so it is
// compiled into every configuration of this package's tests, the e2e-tagged ones included;
// the e2e bootstrap test uses this declaration rather than a second one, which under
// -tags e2e was a redeclaration and stopped that whole test binary from building.
func asExitError(err error, into **exec.ExitError) bool {
	ee, ok := err.(*exec.ExitError)
	if ok {
		*into = ee
	}
	return ok
}

// The build's own documents are not -o json a script reads unchanged: the API description grows with every additive
// field (the committed snapshot holds it, openapi:check and sdk:check in pr-check, and its break detector reads the
// snapshot), and the migration manifest grows with every migration (the append-only migration gates hold it). Two
// binaries that differ only there keep the -o json comparison green, and the comparison does not run them.
func TestJSONParityLetsTheBuildsOwnDocumentsGrow(t *testing.T) {
	dir := t.TempDir()
	build := func(name, api, manifest string) string {
		t.Helper()
		source := filepath.Join(dir, name+".go")
		fixture := "package main\nimport \"os\"\n\nfunc main() {\n\tswitch {\n\tcase os.Args[1] == \"openapi\":\n\t\t_, _ = os.Stdout.WriteString(`" +
			api + "`)\n\tcase os.Args[1] == \"migrate\" && len(os.Args) > 2 && os.Args[2] == \"manifest\":\n\t\t_, _ = os.Stdout.WriteString(`" +
			manifest + "`)\n\tdefault:\n\t\t_, _ = os.Stdout.WriteString(\"{}\\n\")\n\t}\n}\n"
		if err := os.WriteFile(source, []byte(fixture), 0o600); err != nil {
			t.Fatal(err)
		}
		binary := filepath.Join(dir, name+".exe")
		if out, err := exec.Command("go", "build", "-o", binary, source).CombinedOutput(); err != nil {
			t.Fatalf("build parity fixture %s: %v\n%s", name, err, out)
		}
		return binary
	}
	base := build("base", `{"components":{"schemas":{"ServerInfo":{"properties":{"version":{"type":"string"}}}}}}`+"\n",
		`{"migrations":[{"version":1}]}`+"\n")
	next := build("next", `{"components":{"schemas":{"ServerInfo":{"properties":{"origin":{"type":"string"},"version":{"type":"string"}}}}}}`+"\n",
		`{"migrations":[{"version":1},{"version":2}]}`+"\n")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_JSON_PARITY_BASE", base)
	t.Setenv("OLIVARES_JSON_PARITY_NEW", next)
	out, err := exec.Command(self, "-test.run=^TestJSONOutputIsUnchangedAgainstABaseBinary$", "-test.v").CombinedOutput()
	if err != nil {
		t.Fatalf("an additive API field and a new migration turned the -o json comparison red: %v\n%s", err, out)
	}
	for _, name := range []string{"openapi", "migrate_manifest"} {
		if bytes.Contains(out, []byte("=== RUN   TestJSONOutputIsUnchangedAgainstABaseBinary/"+name)) {
			t.Fatalf("the comparison still runs %s:\n%s", name, out)
		}
	}
}

// The whole comparison on two binaries: a doctor that adds a check passes and the report names the check; a doctor
// that drops one fails and names it. The report is what scripts/json-parity.sh puts in the job's summary.
func TestJSONParityPassesAnAddedCheckAndRefusesARemovedOne(t *testing.T) {
	dir := t.TempDir()
	build := func(name, doctor string) string {
		t.Helper()
		source := filepath.Join(dir, name+".go")
		fixture := "package main\nimport \"os\"\n\nfunc main() {\n\tif os.Args[1] == \"doctor\" {\n\t\t_, _ = os.Stdout.WriteString(`" +
			doctor + "`)\n\t\treturn\n\t}\n\t_, _ = os.Stdout.WriteString(\"{}\\n\")\n}\n"
		if err := os.WriteFile(source, []byte(fixture), 0o600); err != nil {
			t.Fatal(err)
		}
		binary := filepath.Join(dir, name+".exe")
		if out, err := exec.Command("go", "build", "-o", binary, source).CombinedOutput(); err != nil {
			t.Fatalf("build parity fixture %s: %v\n%s", name, err, out)
		}
		return binary
	}
	two := build("two", `{"overall":"unhealthy","checks":[{"name":"binary","status":"pass"},{"name":"data-directory","status":"fail"}]}`+"\n")
	three := build("three", `{"overall":"unhealthy","checks":[{"name":"binary","status":"pass"},{"name":"selinux-confinement","status":"not_applicable"},`+
		`{"name":"data-directory","status":"fail"}]}`+"\n")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(base, next string) (string, string, error) {
		report := filepath.Join(t.TempDir(), "report.txt")
		cmd := exec.Command(self, "-test.run=^TestJSONOutputIsUnchangedAgainstABaseBinary$", "-test.v")
		cmd.Env = append(os.Environ(), "OLIVARES_JSON_PARITY_BASE="+base, "OLIVARES_JSON_PARITY_NEW="+next,
			"OLIVARES_JSON_PARITY_REPORT="+report)
		out, err := cmd.CombinedOutput()
		said, _ := os.ReadFile(report)
		return string(out), string(said), err
	}
	out, said, err := run(two, three)
	if err != nil {
		t.Fatalf("an added doctor check turned the -o json comparison red: %v\n%s", err, out)
	}
	if !strings.Contains(said, "added checks[name=selinux-confinement]") {
		t.Fatalf("the report does not name the added check:\n%s\n%s", said, out)
	}
	out, said, err = run(three, two)
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("a removed doctor check did not fail the comparison: %v\n%s", err, out)
	}
	for _, where := range []string{out, said} {
		if !strings.Contains(where, "removed checks[name=selinux-confinement]") {
			t.Fatalf("the removed check is not named:\n%s\nreport:\n%s", out, said)
		}
	}
	out, said, err = run(two, two)
	if err != nil || !strings.Contains(said, "no difference") {
		t.Fatalf("two equal binaries: %v\n%s\nreport:\n%s", err, out, said)
	}
}
