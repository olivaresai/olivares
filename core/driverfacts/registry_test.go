// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

// Every row installed from the registry has its entry in the snapshot, for both Linux
// platforms; its Program is the entry's command; the snapshot's version is inside the
// row's supported range; and the snapshot holds nothing that no row names.
func TestRegistrySnapshotHoldsEveryRegistryRow(t *testing.T) {
	named := map[string]bool{}
	for _, f := range All() {
		if (f.Installer == InstallRegistry) != (f.Registry != "") {
			t.Errorf("%s: Installer %q and Registry %q must come together", f.Key, f.Installer, f.Registry)
			continue
		}
		if f.Registry == "" {
			continue
		}
		named[f.Registry] = true
		e, ok := Registry(f.Registry)
		if !ok {
			t.Errorf("%s: the snapshot has no entry %q", f.Key, f.Registry)
			continue
		}
		for _, p := range registryPlatforms {
			b, ok := e.Linux[p]
			if !ok {
				t.Errorf("%s: the snapshot has no %s build", f.Key, p)
				continue
			}
			if got := RegistryProgram(b); got != f.Program {
				t.Errorf("%s %s: Program %q, the registry's command is %q", f.Key, p, f.Program, got)
			}
		}
		if state, note := f.Compatibility(e.Version); state != CompatSupported {
			t.Errorf("%s: the snapshot's %s is not supported by the row: %s", f.Key, e.Version, note)
		}
		if !semver.IsValid("v" + f.SupportedFrom) {
			t.Errorf("%s: a registry row declares its supported range", f.Key)
		}
	}
	for id := range registry {
		if !named[id] {
			t.Errorf("the snapshot holds %q, which no row names: regenerate it with scripts/acp-registry-snapshot.sh", id)
		}
	}
}

// The snapshot's facts for Antigravity are the registry's of 2026-11-19 (1.5.0).
func TestRegistryAntigravityIsTheRegistryEntry(t *testing.T) {
	e, ok := Registry("antigravity-acp")
	if !ok {
		t.Fatal("no antigravity-acp entry")
	}
	b := e.Linux["linux-x86_64"]
	if e.Version != "1.5.0" || b.Archive != "https://dl.google.com/agy-extensions/releases/linux/agy-acp-server-1.5.0-linux-x86_64.zip" ||
		b.SHA256 != "36f373e8948edf1727b39c7d62b5722d6a4474bdfd72b04ad3d6def571808c9f" || b.CmdPath() != "agy_acp_server.par" ||
		len(b.Args) != 1 || b.Args[0] != "--uid=" {
		t.Fatalf("antigravity-acp linux-x86_64 = %+v (version %s)", b, e.Version)
	}
}

func TestRegistryReturnsAnIndependentCopy(t *testing.T) {
	e, _ := Registry("antigravity-acp")
	b := e.Linux["linux-x86_64"]
	b.Args[0] = "changed"
	e.Linux["linux-x86_64"] = RegistryBuild{}
	again, _ := Registry("antigravity-acp")
	if got := again.Linux["linux-x86_64"]; got.Args[0] != "--uid=" || got.SHA256 == "" {
		t.Fatalf("a caller changed the snapshot: %+v", got)
	}
}

// A snapshot entry an install could not rely on is refused when the build starts, never
// installed without its digest or with a command outside its archive.
func TestParseRegistryRefusesWhatAnInstallCannotRelyOn(t *testing.T) {
	const good = `{"archive":"https://example.com/a.zip","sha256":"` +
		"36f373e8948edf1727b39c7d62b5722d6a4474bdfd72b04ad3d6def571808c9f" + `","size":10,"cmd":"./bin/a","args":["acp"],"env":{"A_B":"1"}}`
	doc := func(build string) string {
		return `{"source":"s","agents":{"a":{"name":"A","version":"1.2.3","license":"MIT","icon":"","read":"2026-11-24","linux":{"linux-x86_64":` + build + `}}}}`
	}
	if _, err := parseRegistry([]byte(doc(good))); err != nil {
		t.Fatalf("a complete entry is refused: %v", err)
	}
	for name, build := range map[string]string{
		"no digest":        strings.Replace(good, `"sha256":"36f373e8948edf1727b39c7d62b5722d6a4474bdfd72b04ad3d6def571808c9f"`, `"sha256":""`, 1),
		"upper-case hex":   strings.Replace(good, "36f373e8", "36F373E8", 1),
		"plain http":       strings.Replace(good, "https://example.com", "http://example.com", 1),
		"no size":          strings.Replace(good, `"size":10`, `"size":0`, 1),
		"oversized":        strings.Replace(good, `"size":10`, `"size":4294967296`, 1),
		"parent directory": strings.Replace(good, `"./bin/a"`, `"./../a"`, 1),
		"absolute command": strings.Replace(good, `"./bin/a"`, `"/usr/bin/a"`, 1),
		"argument newline": strings.Replace(good, `["acp"]`, `["a\nb"]`, 1),
		"env name":         strings.Replace(good, `"A_B"`, `"a-b"`, 1),
		"unknown field":    strings.Replace(good, `"cmd"`, `"extra":1,"cmd"`, 1),
	} {
		if _, err := parseRegistry([]byte(doc(build))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	other := strings.Replace(doc(good), "linux-x86_64", "darwin-aarch64", 1)
	if _, err := parseRegistry([]byte(other)); err == nil {
		t.Error("a platform this server does not install is accepted")
	}
	if _, err := parseRegistry([]byte(strings.Replace(doc(good), `"1.2.3"`, `"latest"`, 1))); err == nil {
		t.Error("a version that is not one is accepted")
	}
	for name, read := range map[string]string{"no read day": `"read":""`, "read not a day": `"read":"today"`} {
		if _, err := parseRegistry([]byte(strings.Replace(doc(good), `"read":"2026-11-24"`, read, 1))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, body := range map[string]string{
		"not JSON":       `{"source":`,
		"size as text":   doc(strings.Replace(good, `"size":10`, `"size":"10"`, 1)),
		"args as text":   doc(strings.Replace(good, `["acp"]`, `"acp"`, 1)),
		"trailing value": doc(good) + ` {}`,
		"unknown top":    strings.Replace(doc(good), `"source"`, `"extra":1,"source"`, 1),
	} {
		if _, err := parseRegistry([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A registry agent that runs sessions names the mode its launches select: the generic ACP
// driver refuses a row without one rather than run the agent's own default.
func TestRegistrySessionRowsNameTheirAskMode(t *testing.T) {
	for _, f := range All() {
		if f.Registry != "" && f.Session && strings.TrimSpace(f.ACP.AskMode) == "" {
			t.Errorf("%s runs sessions on the generic ACP driver and names no ask mode", f.Key)
		}
		if f.Registry == "" && !reflect.DeepEqual(f.ACP, ACPAgent{}) {
			t.Errorf("%s declares generic ACP settings but is not a registry agent", f.Key)
		}
	}
}

// The official tools the course names (Claude Code first; Codex, Antigravity, Grok, OpenCode
// and Cursor; Muse Code, Qwen Code, Mistral Vibe, Kimi Code, GLM and GitHub Copilot) are
// rows of this table, each with sessions; the ones the vendors publish in the ACP Registry
// are installed from their registry entry and run on the generic ACP driver.
func TestCourseToolsAreRows(t *testing.T) {
	native := []string{"claude", "codex", "grok", "opencode", "cursor"}
	registryIDs := map[string]string{
		"antigravity": "antigravity-acp", "mistral-vibe": "mistral-vibe", "muse-code": "muse-code",
		"qwen-code": "qwen-code", "kimi-code": "kimi-code", "glm-agent": "glm-acp-agent",
		"github-copilot": "github-copilot-cli",
	}
	for _, key := range native {
		if f, ok := Lookup(key); !ok || !f.Session {
			t.Errorf("%s: the course's tool is not a row with sessions", key)
		}
	}
	for key, id := range registryIDs {
		f, ok := Lookup(key)
		if !ok {
			t.Errorf("%s: the course's tool is not a row", key)
			continue
		}
		if !f.Session || f.Registry != id || f.Installer != InstallRegistry {
			t.Errorf("%s: Session %v, Registry %q, Installer %q; want sessions from the ACP Registry entry %q", key, f.Session, f.Registry, f.Installer, id)
		}
		if _, ok := Registry(id); !ok {
			t.Errorf("%s: the snapshot has no %q", key, id)
		}
	}
}

// An npm agent's build is its package's program under node_modules, with the registry's
// arguments, on both platforms; only the platform's own optional packages are installed.
func TestRegistryNPMAgentsHaveTheirLockedTree(t *testing.T) {
	e, ok := Registry("github-copilot-cli")
	if !ok || e.NPM == nil {
		t.Fatal("github-copilot-cli is not an npm entry of the snapshot")
	}
	for _, p := range registryPlatforms {
		b := e.Linux[p]
		if b.CmdPath() != "node_modules/@github/copilot/npm-loader.js" || RegistryProgram(b) != "copilot" || len(b.Args) != 1 || b.Args[0] != "--acp" {
			t.Errorf("%s build = %+v", p, b)
		}
	}
	pkgs, err := e.NPM.For("linux-x86_64")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range pkgs {
		paths = append(paths, p.Path)
	}
	if strings.Join(paths, " ") != "node_modules/@github/copilot node_modules/@github/copilot-linux-x64 node_modules/detect-libc" {
		t.Errorf("linux-x86_64 installs %v", paths)
	}
}

func TestNodeRangeReadsTheRegistryForms(t *testing.T) {
	for engines, want := range map[string][]NodeAlternative{
		"":                             nil,
		">=22.0.0":                     {{Min: [3]int{22, 0, 0}}},
		"^20.19.0 || ^22.13.0 || >=24": {{Min: [3]int{20, 19, 0}, BelowMajor: 21}, {Min: [3]int{22, 13, 0}, BelowMajor: 23}, {Min: [3]int{24, 0, 0}}},
	} {
		got, err := NodeRange(engines)
		if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("NodeRange(%q) = %v, %v; want %v", engines, got, err, want)
		}
	}
	for _, engines := range []string{"22.1.0", "~22.1.0", ">=20 <23", "*"} {
		if _, err := NodeRange(engines); err == nil {
			t.Errorf("NodeRange(%q) is read", engines)
		}
	}
}

func TestNPMPlatformLists(t *testing.T) {
	for _, c := range []struct {
		list  []string
		value string
		want  bool
	}{
		{nil, "linux", true}, {[]string{"linux"}, "linux", true}, {[]string{"darwin"}, "linux", false},
		{[]string{"!win32"}, "linux", true}, {[]string{"!linux"}, "linux", false}, {[]string{"glibc"}, "glibc", true},
		{[]string{"musl"}, "glibc", false},
	} {
		if got := npmMatches(c.list, c.value); got != c.want {
			t.Errorf("npmMatches(%v, %q) = %v", c.list, c.value, got)
		}
	}
}

func TestParseRegistryRefusesAnNPMTreeAnInstallCannotRelyOn(t *testing.T) {
	const sri = "sha512-urDLoOTwVaxZkzY17mlqG+M2dZRfb2Fdv0QBsUPKXmSQFrZlHcZmZporm7GRnNiJ8qZErlFFygiKiitRB+uSBg=="
	const own = `{"path":"node_modules/@a/b","tarball":"https://registry.npmjs.org/@a/b/-/b-1.2.3.tgz","integrity":"` + sri + `","size":10}`
	doc := func(npm string) string {
		return `{"source":"s","agents":{"a":{"name":"A","version":"1.2.3","license":"MIT","icon":"","read":"2026-11-24","npm":` + npm + `}}}`
	}
	good := `{"package":"@a/b","bin":"b","bin_path":"dist/cli.js","args":["--acp"],"env":{},"node":">=22.0.0","packages":[` + own + `]}`
	if _, err := parseRegistry([]byte(doc(good))); err != nil {
		t.Fatalf("a complete npm entry is refused: %v", err)
	}
	for name, npm := range map[string]string{
		"no own package":     strings.Replace(good, `"package":"@a/b"`, `"package":"@a/c"`, 1),
		"short integrity":    strings.Replace(good, sri, "sha512-AAAA", 1),
		"sha1 integrity":     strings.Replace(good, "sha512-", "sha1-", 1),
		"plain http tarball": strings.Replace(good, "https://registry", "http://registry", 1),
		"no size":            strings.Replace(good, `"size":10`, `"size":0`, 1),
		"program outside":    strings.Replace(good, `"dist/cli.js"`, `"../cli.js"`, 1),
		"path outside":       strings.Replace(good, `"path":"node_modules/@a/b"`, `"path":"../@a/b"`, 1),
		"pinned node":        strings.Replace(good, `">=22.0.0"`, `"22.1.0"`, 1),
		"required elsewhere": strings.Replace(good, `"size":10}`, `"size":10,"os":["darwin"]}`, 1),
		"placed twice":       strings.Replace(good, own, own+`,`+own, 1),
	} {
		if _, err := parseRegistry([]byte(doc(npm))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	both := strings.Replace(doc(good), `"npm":`, `"linux":{"linux-x86_64":{"archive":"https://e.com/a","sha256":"36f373e8948edf1727b39c7d62b5722d6a4474bdfd72b04ad3d6def571808c9f","size":1,"cmd":"./a","args":[],"env":{}}},"npm":`, 1)
	if _, err := parseRegistry([]byte(both)); err == nil {
		t.Error("an entry with both a Linux build and an npm package is accepted")
	}
	optional := strings.Replace(good, `"size":10}`, `"size":10},{"path":"node_modules/@a/b-darwin","tarball":"https://registry.npmjs.org/x.tgz","integrity":"`+sri+`","size":1,"os":["darwin"],"optional":true}`, 1)
	if _, err := parseRegistry([]byte(doc(optional))); err != nil {
		t.Errorf("an optional package of another platform is refused: %v", err)
	}
}
