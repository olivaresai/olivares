// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/runtime/documents"
)

// Doctor says on both kinds of system whether the document converter has a profile or a domain of its own. A missing
// one is a warning with its step, never a failure: the converter works without it.
func TestDoctorSaysWhetherTheDocumentConverterIsConfined(t *testing.T) {
	const profiles = apparmorPolicyDir + "/profiles"
	const labeled = "system_u:object_r:" + selinuxDocumentsExecType + ":s0"
	pass := doctorCheck{Status: "pass"}
	for _, tc := range []struct {
		name        string
		files       map[string]string
		paths       []string
		label       string
		engine      doctorCheck
		readErr     error
		status      string
		detail, fix string
	}{
		{name: "no converter", status: "not_applicable", detail: "not installed"},
		{name: "neither system, or a container", paths: []string{documents.Python}, status: "not_applicable", detail: "keeps its other limits"},
		{name: "AppArmor, loaded", paths: []string{documents.Python, apparmorPolicyDir, documentsProfileShipped},
			files:  map[string]string{profiles: "olivares-engine (unconfined)\nolivares-documents (enforce)\n"},
			status: "pass", detail: "AppArmor confines"},
		{name: "AppArmor, not loaded", paths: []string{documents.Python, apparmorPolicyDir, documentsProfileShipped},
			files:  map[string]string{profiles: "olivares-engine (unconfined)\nolivares-documents-of-another (enforce)\n"},
			status: "warn", detail: "not loaded; it keeps its other limits", fix: "sudo dpkg-reconfigure olivares-documents"},
		{name: "AppArmor, a package before the profile", paths: []string{documents.Python, apparmorPolicyDir},
			files:  map[string]string{profiles: "olivares-engine (unconfined)\n"},
			status: "warn", detail: "not loaded", fix: "sudo apt install olivares-documents"},
		{name: "AppArmor, only recording", paths: []string{documents.Python, apparmorPolicyDir, documentsProfileShipped},
			files:  map[string]string{profiles: "olivares-documents (complain)\n"},
			status: "warn", detail: "complain mode, which refuses nothing", fix: "sudo aa-enforce olivares-documents"},
		{name: "AppArmor, not root", paths: []string{documents.Python, apparmorPolicyDir}, readErr: fs.ErrPermission,
			status: "unknown", detail: "could not be read", fix: "as root"},
		{name: "SELinux, labeled", paths: []string{documents.Python}, files: map[string]string{selinuxEnforcePath: "1"},
			label: labeled, engine: pass, status: "pass", detail: selinuxDocumentsType},
		{name: "SELinux, wrong label", paths: []string{documents.Python}, files: map[string]string{selinuxEnforcePath: "1"},
			label: "system_u:object_r:lib_t:s0", engine: pass, status: "warn", detail: "lib_t", fix: "restorecon"},
		{name: "SELinux, no label read", paths: []string{documents.Python}, files: map[string]string{selinuxEnforcePath: "1"},
			engine: pass, status: "unknown", detail: "could not be read", fix: "restorecon"},
		{name: "SELinux, engine outside its domain", paths: []string{documents.Python}, files: map[string]string{selinuxEnforcePath: "1"},
			label: labeled, engine: doctorCheck{Status: "fail", Remediation: "the engine's step"}, status: "warn", detail: "selinux-confinement", fix: "the engine's step"},
		{name: "SELinux permissive", paths: []string{documents.Python}, files: map[string]string{selinuxEnforcePath: "0"},
			label: labeled, engine: doctorCheck{Status: "not_applicable"}, status: "not_applicable", detail: "selinux-confinement"},
	} {
		deps := doctorDeps{
			readFile: func(path string) ([]byte, error) {
				if body, ok := tc.files[path]; ok {
					return []byte(body), nil
				}
				if tc.readErr != nil && path == profiles {
					return nil, tc.readErr
				}
				return nil, fs.ErrNotExist
			},
			stat: func(path string) (fs.FileInfo, error) {
				for _, p := range tc.paths {
					if p == path {
						return nil, nil
					}
				}
				return nil, fs.ErrNotExist
			},
			selinuxLabel: func(string) (string, error) {
				if tc.label == "" {
					return "", errors.New("no label")
				}
				return tc.label, nil
			},
		}
		got := doctorDocumentsConfinement(deps, tc.engine)
		if got.Status != tc.status || got.Required || !strings.Contains(got.Detail, tc.detail) || !strings.Contains(got.Remediation, tc.fix) ||
			(tc.fix == "" && got.Remediation != "") {
			t.Errorf("%s: %+v, want %s with detail %q and remediation %q", tc.name, got, tc.status, tc.detail, tc.fix)
		}
	}
}

// The whole report carries the check, and a converter without its profile leaves the verdict and the exit code as they were.
func TestDoctorReportsAConverterWithoutItsProfileAndStaysHealthy(t *testing.T) {
	o, deps := doctorFixture(t)
	stat, readFile := deps.stat, deps.readFile
	deps.stat = func(path string) (fs.FileInfo, error) {
		if path == documents.Python || path == apparmorPolicyDir {
			return stat(o.binary)
		}
		return stat(path)
	}
	deps.readFile = func(path string) ([]byte, error) {
		switch path {
		case apparmorPolicyDir + "/profiles":
			return []byte("olivares-engine (unconfined)\n"), nil
		case selinuxEnforcePath:
			return nil, fs.ErrNotExist
		}
		return readFile(path)
	}
	report, code, err := runDoctor(t.Context(), o, deps)
	if err != nil || code != exitcode.OK || report.Overall != "healthy" {
		t.Fatalf("doctor = code %d overall %q, %v: %+v", code, report.Overall, err, report.Checks)
	}
	for _, c := range report.Checks {
		if c.Name == "document-converter-confinement" {
			if c.Status != "warn" {
				t.Errorf("%+v, want warn", c)
			}
			return
		}
	}
	t.Error("the report has no document-converter-confinement")
}

// The profile names the Python the engine starts, gives no right to write a file, start a program or use the network,
// and has the name doctor looks for: a changed path would leave the converter without its profile and say nothing.
func TestTheDocumentConverterProfileNamesWhatTheEngineStarts(t *testing.T) {
	raw, err := os.ReadFile("../../packaging/apparmor/olivares-documents.conf")
	if err != nil {
		t.Fatal(err)
	}
	body := regexp.MustCompile(`(?m)^\s*#.*$`).ReplaceAllString(string(raw), "")
	if want := "profile " + documentsProfile + " " + documents.Python + "* {"; !strings.Contains(body, want) {
		t.Errorf("the profile does not say %q", want)
	}
	if !strings.Contains(body, "include if exists <local/"+documentsProfile+">") {
		t.Error("the profile has no local include")
	}
	for _, rule := range regexp.MustCompile(`(?m)^\s*([^\s]*/[^\s]*)\s+(\w+),$`).FindAllStringSubmatch(body, -1) {
		if strings.Trim(rule[2], "mr") != "" {
			t.Errorf("%s has %q, more than reading and mapping", rule[1], rule[2])
		}
	}
	if found := regexp.MustCompile(`(?m)^\s*(network|capability|mount|userns|change_profile|file|unix|dbus|ptrace)\b.*$`).FindString(body); found != "" {
		t.Errorf("the profile allows %q", strings.TrimSpace(found))
	}
}
