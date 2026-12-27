// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// serverOneRepo is the shape of the file Server 1.0.0 wrote: no skip_if_unavailable, so dnf fails on it.
const serverOneRepo = `# Written by olivares-entitled-repo from the licensing service's answer; replaced on every refresh.

[olivares-entitled-security]
name=Olivares entitled security
baseurl=https://licenses.example.test/dnf/v1/ctx/abc/entitled-security
username=olivares-dnf
password=synthetic
enabled=1
gpgcheck=1

[olivares-entitled-stable]
name=Olivares entitled stable
baseurl=https://licenses.example.test/dnf/v1/ctx/abc/entitled-stable
username=olivares-dnf
password=synthetic
enabled = yes
gpgcheck=1
`

func channelFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "channel")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func readBack(t *testing.T, path string, mode os.FileMode) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != mode {
		t.Fatalf("mode %v, want %v kept", info.Mode().Perm(), mode)
	}
	return string(data)
}

func TestLetDNFSkipChannelHealsTheFileServerOneWroteAndChangesNothingElse(t *testing.T) {
	path := channelFile(t, serverOneRepo, 0o600)
	changed, err := LetDNFSkipChannel(path)
	if err != nil || !changed {
		t.Fatalf("changed %t, %v", changed, err)
	}
	got := readBack(t, path, 0o600)
	for _, id := range []string{"[olivares-entitled-security]", "[olivares-entitled-stable]"} {
		if !strings.Contains(got, id+"\nskip_if_unavailable=1\n") {
			t.Errorf("%s is not one dnf may skip:\n%s", id, got)
		}
	}
	if strings.ReplaceAll(got, "skip_if_unavailable=1\n", "") != serverOneRepo {
		t.Errorf("more than the option changed:\n%s", got)
	}
	if changed, err := LetDNFSkipChannel(path); err != nil || changed {
		t.Fatalf("a second run changed %t, %v: want the file left alone", changed, err)
	}
}

// The option is set whatever value was there, in every section, and only there.
func TestLetDNFSkipChannelRewritesAnOptionThatSaysOtherwise(t *testing.T) {
	path := channelFile(t, "[a]\nskip_if_unavailable = False\nenabled=1\n[b]\nenabled=1", 0o600)
	if _, err := LetDNFSkipChannel(path); err != nil {
		t.Fatal(err)
	}
	if got, want := readBack(t, path, 0o600), "[a]\nskip_if_unavailable=1\nenabled=1\n[b]\nskip_if_unavailable=1\nenabled=1"; got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTurnChannelOffDisablesEveryRepositoryAndSaysWhyFirst(t *testing.T) {
	files, err := ChannelFiles(ManagerZypper, "https://licenses.example.test", "license", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	zypper := string(files[2].Content)
	for name, tc := range map[string]struct {
		manager, content string
		mode             os.FileMode
	}{
		"dnf":    {ManagerDNF, serverOneRepo, 0o600},
		"zypper": {ManagerZypper, zypper, 0o644},
	} {
		t.Run(name, func(t *testing.T) {
			path := channelFile(t, tc.content, tc.mode)
			changed, err := TurnChannelOff(tc.manager, path, "outcome refused\n(license_revoked) for https://x.example.test/dnf/v1/ctx/abcdef/entitled-stable.")
			if err != nil || !changed {
				t.Fatalf("changed %t, %v", changed, err)
			}
			got := readBack(t, path, tc.mode)
			first, rest, _ := strings.Cut(got, "\n")
			if want := "# This channel is off: outcome refused (license_revoked) for https://x.example.test/dnf/v1/ctx/…"; !strings.HasPrefix(first, want) {
				t.Errorf("first line %q, want %q", first, want)
			}
			if strings.Count(rest, "\nenabled=0\n") != 2 || strings.Contains(rest, "enabled=1") || strings.Contains(rest, "enabled = yes") {
				t.Errorf("a repository stayed on:\n%s", got)
			}
			if !strings.Contains(rest, "baseurl=https://licenses.example.test/") {
				t.Errorf("the repository's address was lost:\n%s", got)
			}
			if changed, err := TurnChannelOff(tc.manager, path, "outcome refused (license_revoked) for https://x.example.test/dnf/v1/ctx/abcdef/entitled-stable."); err != nil || changed {
				t.Fatalf("the same reason again changed %t, %v", changed, err)
			}
			if _, err := TurnChannelOff(tc.manager, path, "another reason."); err != nil {
				t.Fatal(err)
			}
			if got := readBack(t, path, tc.mode); strings.Count(got, "This channel is off") != 1 || !strings.Contains(got, "another reason.") {
				t.Fatalf("a new reason did not replace the old one:\n%s", got)
			}
		})
	}
}

func TestTurnChannelOffDisablesTheAPTSource(t *testing.T) {
	files, err := ChannelFiles(ManagerAPT, "https://licenses.example.test", "license", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	source := string(files[2].Content)
	path := channelFile(t, source, 0o644)
	if changed, err := TurnChannelOff(ManagerAPT, path, "the license was moved to another server. Run sudo olivares activate."); err != nil || !changed {
		t.Fatalf("changed %t, %v", changed, err)
	}
	want := "# This channel is off: the license was moved to another server. Run sudo olivares activate.\n" +
		strings.Replace(source, "Types: deb\n", "Enabled: no\nTypes: deb\n", 1)
	if got := readBack(t, path, 0o644); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	path = channelFile(t, "Types: deb\nenabled: yes\nURIs: https://a.example.test\n\n\n# note\nTypes: deb-src\nURIs: https://b.example.test\n", 0o644)
	if _, err := TurnChannelOff(ManagerAPT, path, "over."); err != nil {
		t.Fatal(err)
	}
	_, got, _ := strings.Cut(readBack(t, path, 0o644), "\n")
	if want := "Enabled: no\nTypes: deb\nURIs: https://a.example.test\n\n\n# note\nEnabled: no\nTypes: deb-src\nURIs: https://b.example.test\n"; got != want {
		t.Fatalf("two stanzas:\n%s\nwant:\n%s", got, want)
	}
}

func TestChannelFileThatIsMissingOrDeclaresNoRepositoryIsLeftAlone(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	if changed, err := TurnChannelOff(ManagerDNF, missing, "over."); err != nil || changed {
		t.Fatalf("missing file: changed %t, %v", changed, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("a channel file was created: %v", err)
	}
	for _, manager := range []string{ManagerAPT, ManagerDNF} {
		path := channelFile(t, "# old\n", 0o600)
		if changed, err := TurnChannelOff(manager, path, "over."); err != nil || changed || readBack(t, path, 0o600) != "# old\n" {
			t.Fatalf("%s: a file with no repository changed %t, %v", manager, changed, err)
		}
	}
	if _, err := TurnChannelOff("apk", missing, "over."); err == nil {
		t.Fatal("a package manager with no private channel was accepted")
	}
	target := channelFile(t, serverOneRepo, 0o600)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LetDNFSkipChannel(link); err == nil {
		t.Fatal("a symbolic link was followed")
	}
}

// The first line of a channel that is off is read in a terminal: no control character reaches it, and a reason too long
// for it keeps its start (why) and its end (what turns the channel on again).
func TestTurnChannelOffKeepsAReasonReadable(t *testing.T) {
	const way = " Run sudo olivares activate."
	for name, tc := range map[string]struct{ reason, start string }{
		"control characters": {"refused \x1b[31mby\x00 the\tservice." + way, "refused [31mby the service."},
		"too long":           {"refused: " + strings.Repeat("\u00e9", 2000) + way, "refused: \u00e9\u00e9"},
		"a context split by a control character": {"refused for https://x.example.test/ctx/ab\x00cdef/entitled-stable." + way,
			"refused for https://x.example.test/ctx/…/entitled-stable."},
	} {
		t.Run(name, func(t *testing.T) {
			path := channelFile(t, serverOneRepo, 0o600)
			if _, err := TurnChannelOff(ManagerDNF, path, tc.reason); err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(readBack(t, path, 0o600), "\n")
			if !strings.HasPrefix(first, "# This channel is off: "+tc.start) || !strings.HasSuffix(first, way) {
				t.Errorf("first line %q: want it to start with %q and end with %q", first, tc.start, way)
			}
			if strings.ContainsFunc(first, unicode.IsControl) || !utf8.ValidString(first) || len(first) > 640 {
				t.Errorf("first line is %d bytes, or not plain text: %q", len(first), first)
			}
			if changed, err := TurnChannelOff(ManagerDNF, path, tc.reason); err != nil || changed {
				t.Errorf("the same reason again changed %t, %v", changed, err)
			}
		})
	}
}
