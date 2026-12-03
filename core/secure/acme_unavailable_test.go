// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// legoModuleDir is the pinned module's source, from the module cache the build used.
func legoModuleDir(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatalf("go env GOMODCACHE: %v", err)
	}
	dir := filepath.Join(strings.TrimSpace(string(out)), LegoModule)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the pinned lego module's source is not in the module cache: %v", err)
	}
	return dir
}

func sourceLine(t *testing.T, dir, path string, line int) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	if line < 1 || line > len(lines) {
		t.Fatalf("%s has no line %d", path, line)
	}
	return lines[line-1]
}

// Every lego line the server cites for an unavailable provider is the line of the version
// core/go.mod pins, and the line says the reason.
func TestUnavailableProviderSourcesAreLinesOfThePinnedModule(t *testing.T) {
	gomod, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	module, version, _ := strings.Cut(LegoModule, "@")
	if !regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(module) + `\s+` + regexp.QuoteMeta(version) + `\s*$`).Match(gomod) {
		t.Fatalf("core/go.mod does not pin %s", LegoModule)
	}
	dir := legoModuleDir(t)
	markers := map[string]string{
		"providers/dns/acmedns/acmedns.go:250":            "storage.NewFile(config.StoragePath",
		"providers/dns/acmedns/acmedns.go:253":            "internal.NewHTTPStorage(config.StorageBaseURL)",
		"providers/dns/azure/azure.go:143":                "replaced by `azuredns` provider",
		"providers/dns/cloudxns/cloudxns.go:50":           `errors.New("cloudxns: provider has shut down")`,
		"providers/dns/exec/exec.go:122":                  "exec.CommandContext(ctx, d.config.Program, args...)",
		"providers/dns/googledomains/googledomains.go:47": `errors.New("googledomains: provider has shut down")`,
		"challenge/dns01/dns_challenge_manual.go:40":      "bufio.NewReader(os.Stdin).ReadBytes('\\n')",
	}
	cited := map[string]bool{}
	for _, p := range ACMEUnavailableProviders() {
		if len(p.Sources) == 0 || p.Detail == "" || p.Reason == "" {
			t.Errorf("%s: no reason or source", p.Name)
		}
		for _, src := range p.Sources {
			rel, ok := strings.CutPrefix(src, LegoModule+"/")
			if !ok {
				t.Errorf("%s: %s is not a line of %s", p.Name, src, LegoModule)
				continue
			}
			cited[rel] = true
		}
	}
	for ref := range cited {
		marker, ok := markers[ref]
		if !ok {
			t.Errorf("%s: cited without a marker", ref)
			continue
		}
		path, n, _ := strings.Cut(ref, ":")
		line, _ := strconv.Atoi(n)
		if got := sourceLine(t, dir, path, line); !strings.Contains(got, marker) {
			t.Errorf("%s is %q, not the cited %q", ref, strings.TrimSpace(got), marker)
		}
	}
	if len(cited) != len(markers) {
		t.Errorf("%d lines cited, %d markers", len(cited), len(markers))
	}
}

// An unavailable provider is refused with its reason, never as an unknown name.
func TestUnavailableProvidersAreRefusedWithTheirReason(t *testing.T) {
	names := map[string]string{
		"acme-dns": ACMEKeepsRegistrationsApart, "azure": ACMEReplacedUpstream, "cloudxns": ACMEShutDownUpstream,
		"exec": ACMERunsExternalProgram, "googledomains": ACMEShutDownUpstream, "manual": ACMEWaitsOnStandardInput,
	}
	got := ACMEUnavailableProviders()
	if len(got) != len(names) {
		t.Fatalf("%d unavailable providers, the ruling names six", len(got))
	}
	for _, p := range got {
		if names[p.Name] != p.Reason {
			t.Errorf("%s: reason %q", p.Name, p.Reason)
		}
		s := ACMESettings{Provider: p.Name, Email: "it@example.test"}
		if problem := s.Problem(); problem != p.Name+" is not available: "+p.Detail {
			t.Errorf("%s is refused with %q", p.Name, problem)
		}
		if slices.Contains(ACMEProviders(), p.Name) {
			t.Errorf("%s is offered", p.Name)
		}
	}
	got[0].Sources[0] = "changed"
	if ACMEUnavailableProviders()[0].Sources[0] == "changed" {
		t.Fatal("the list hands out its own sources")
	}
}
