// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hostcmd

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func TestWordIsOneShellWord(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	for _, plain := range []string{"/var/lib/olivares", "file:/etc/a.dsn", "a=b,c+d@e%f"} {
		if got := Word(plain); got != plain {
			t.Errorf("Word(%q) = %s, want it as it is", plain, got)
		}
	}
	for _, s := range []string{"", " ", "/srv/a&b", "/srv/a;b", "/srv/a|b", "/srv/a (b)", "/srv/<a>", "/srv/*?[a]", "/srv/#a", "#a", "=ls",
		"~a", "/srv/`id`", "/srv/$(id)", "/srv/!a", "/srv/{a,b}", "/srv/it's", `/srv/a\b`, `/srv/"a"`, "/srv/a\nb", "/srv/a\tb", "/srv/\u00e9"} {
		if got := Word(s); !strings.HasPrefix(got, "'") {
			t.Errorf("Word(%q) = %s, want it quoted", s, got)
		}
		// #nosec G204 -- the test's own words.
		out, err := exec.Command(sh, "-c", `for w in `+Word(s)+`; do printf '<%s>' "$w"; done`).Output()
		if err != nil || string(out) != "<"+s+">" {
			t.Errorf("a shell reads Word(%q) = %s as %q (%v)", s, Word(s), out, err)
		}
	}
	if got, want := Words("/a", "/b c"), "/a '/b c'"; got != want {
		t.Errorf("Words = %s, want %s", got, want)
	}
}

func TestFileContextRuleHoldsNoSpaceAndMatchesTheFolderAlone(t *testing.T) {
	for _, folder := range []string{"/srv/team", "/srv/lab space folder", "/srv/lab\ttab", "/data/a.b+c$(x)"} {
		rule := FileContextRule(folder)
		if strings.ContainsAny(rule, " \t") {
			t.Errorf("FileContextRule(%q) = %q, and no space or tab may stand in a rule", folder, rule)
		}
		re := regexp.MustCompile("^(?:" + rule + ")$")
		for path, want := range map[string]bool{folder: true, folder + "/a/b": true, folder + "x": false, "/srv/other": false} {
			if re.MatchString(path) != want {
				t.Errorf("rule %q on %q = %v, want %v", rule, path, !want, want)
			}
		}
	}
	if got, want := FileContextRule("/srv/lab space"), "/srv/lab[[:space:]]space(/.*)?"; got != want {
		t.Errorf("FileContextRule = %q, want %q", got, want)
	}
}
