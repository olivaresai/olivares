// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// writeOperatorFile writes body to a file of its own and points setting at it.
func writeOperatorFile(t *testing.T, setting, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "operator.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(setting, path)
	return path
}

func TestConfigValidateRefusesAFileTheStartRefuses(t *testing.T) {
	for _, file := range operatorFiles {
		t.Run(file.setting, func(t *testing.T) {
			clearOlivaresEnv(t)
			path := writeOperatorFile(t, file.setting, `{"token": "body-not-for-display"`)
			out, err := executeConfigCommand("validate")
			if err == nil {
				t.Fatalf("config validate accepted a file that is not JSON; it printed %q", out)
			}
			for _, want := range []string{file.setting, path} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not name %s: %v", want, err)
				}
			}
			if strings.Contains(out+err.Error(), "body-not-for-display") {
				t.Errorf("config validate showed what the file holds: %s%v", out, err)
			}
		})
	}
}

func TestConfigValidateListsEveryRefusalAtOnce(t *testing.T) {
	clearOlivaresEnv(t)
	hitl := writeOperatorFile(t, "OLIVARES_HITL_CONFIG", "not-json")
	// Good JSON that the start refuses: two destinations of one name.
	notify := writeOperatorFile(t, "OLIVARES_NOTIFY_CONFIG", `[{"name":"soc","kind":"webhook"},{"name":"soc","kind":"webhook"}]`)
	t.Setenv("OLIVARES_NONSENSE_XYZ", "1")

	_, err := executeConfigCommand("validate")
	if err == nil {
		t.Fatal("config validate accepted two files the start refuses and an unknown name")
	}
	for _, want := range []string{"OLIVARES_NONSENSE_XYZ", "OLIVARES_HITL_CONFIG", hitl, "OLIVARES_NOTIFY_CONFIG", notify, `"soc"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %s:\n%v", want, err)
		}
	}
}

func TestConfigValidateAcceptsAFileTheStartReads(t *testing.T) {
	clearOlivaresEnv(t)
	writeOperatorFile(t, "OLIVARES_NOTIFY_CONFIG", "[]")
	writeOperatorFile(t, "OLIVARES_HITL_CONFIG", "{}")
	if out, err := executeConfigCommand("validate"); err != nil || out != configValidateOKLine+"\n" {
		t.Fatalf("config validate = %q, %v; want only the line that says valid", out, err)
	}
}

// A file this run cannot look into is no verdict on the file: the command passes, as it did before it read files,
// and says which file it did not check.
func TestConfigValidateSaysWhichFileItDidNotCheck(t *testing.T) {
	check := func(t *testing.T, setting, reason string) {
		t.Helper()
		out, errOut, err := execRoot(t, "config", "validate")
		if err != nil || out != configValidateOKLine+"\n" {
			t.Fatalf("config validate = %q, %v; want the line that says valid", out, err)
		}
		if want := "note: " + setting + " was not checked: "; !strings.Contains(errOut, want) || !strings.Contains(errOut, reason) {
			t.Fatalf("the note is %q, want %q and %q in it", errOut, want, reason)
		}
		out, _, err = execRoot(t, "config", "validate", "-o", "json")
		if err != nil {
			t.Fatal(err)
		}
		var got configValidateResult
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v in %q", err, out)
		}
		if !got.Valid || len(got.Unchecked) != 1 || got.Unchecked[0].Setting != setting || !strings.Contains(got.Unchecked[0].Reason, reason) {
			t.Fatalf("config validate -o json = %s, want %s unchecked: %s", out, setting, reason)
		}
	}
	t.Run("not on this host", func(t *testing.T) {
		clearOlivaresEnv(t)
		absent := filepath.Join(t.TempDir(), "absent.json")
		t.Setenv("OLIVARES_SOURCES_CONFIG", absent)
		check(t, "OLIVARES_SOURCES_CONFIG", absent)
	})
	t.Run("this account cannot read it", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every file")
		}
		clearOlivaresEnv(t)
		path := writeOperatorFile(t, "OLIVARES_SOURCES_CONFIG", "{}")
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		check(t, "OLIVARES_SOURCES_CONFIG", path)
	})
}

// A sealed file needs the organization's key service, which a check does not call.
func TestConfigValidateDoesNotOpenASealedFile(t *testing.T) {
	clearOlivaresEnv(t)
	path := writeOperatorFile(t, "OLIVARES_NOTIFY_CONFIG", `{"olivares_sealed": 1}`)
	unchecked, err := checkOperatorFiles()
	if err != nil || len(unchecked) != 1 || !strings.Contains(unchecked[0].Reason, path+" is sealed") {
		t.Fatalf("checkOperatorFiles() = %+v, %v; want %s unchecked because it is sealed", unchecked, err, path)
	}
}

// Every operator file that code of this tree reads at the start is one `config validate` reads. The licensed files
// say so themselves: they are in config_files_enterprise.go.
func TestConfigValidateReadsEveryFileTheStartReads(t *testing.T) {
	registered, err := os.ReadFile("config_files.go")
	if err != nil {
		t.Fatal(err)
	}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`(?m)^(.*)loadOperatorJSONConfig\(([\w"]+), `)
	found := 0
	for _, name := range sources {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "_test.go") || !strings.Contains(string(source), "SPDX-License-Identifier: AGPL-3.0-only") {
			continue
		}
		for _, m := range call.FindAllStringSubmatch(string(source), -1) {
			if m[1] == "func " {
				continue
			}
			found++
			if !strings.Contains(string(registered), "{"+m[2]+", ") {
				t.Errorf("%s reads the file that %s names, and `config validate` does not: add it to operatorFiles", name, m[2])
			}
		}
	}
	if found < 10 {
		t.Fatalf("only %d operator files found in the sources: this test no longer sees them", found)
	}
}
