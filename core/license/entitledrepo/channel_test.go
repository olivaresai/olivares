// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/dnfrefresh"
)

func TestChannelFilesKeepTheCredentialOutOfURLsAndInRootOnlyFiles(t *testing.T) {
	for _, m := range []string{ManagerAPT, ManagerDNF, ManagerZypper} {
		files, err := ChannelFiles(m, "https://licenses.olivares.ai", "license", "s3cr3t-pass")
		if err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		key := false
		for _, f := range files {
			text := string(f.Content)
			if strings.Contains(text, "BEGIN PGP PUBLIC KEY BLOCK") {
				key = true
				continue
			}
			for _, line := range strings.Split(text, "\n") {
				if strings.Contains(line, "://") && strings.Contains(line, "s3cr3t-pass") {
					t.Fatalf("%s %s: the credential is in a URL: %s", m, f.Path, line)
				}
			}
			if strings.Contains(text, "s3cr3t-pass") && f.Mode != 0o600 {
				t.Fatalf("%s %s holds the credential with mode %04o", m, f.Path, f.Mode)
			}
			if !strings.Contains(text, "s3cr3t-pass") && strings.Contains(text, "baseurl") && !strings.Contains(text, "credentials=olivares-entitled") && m == ManagerZypper {
				t.Fatalf("zypper repository names no credentials file: %s", text)
			}
		}
		if !key {
			t.Fatalf("%s: the repository key is not among the files", m)
		}
	}
	for _, f := range mustChannelFiles(t, ManagerAPT, "https://licenses.olivares.ai") {
		if f.Path == APTAuth && !strings.HasPrefix(string(f.Content), "machine licenses.olivares.ai/connect/v2/apt/ ") {
			t.Fatalf("https APT auth names its machine without a scheme, as apt matches it: %q", string(f.Content))
		}
	}
	if _, err := ChannelFiles(ManagerAPT, "https://licenses.olivares.ai", "license", "has space"); err == nil {
		t.Fatal("a credential with white space was accepted")
	}
	if _, err := ChannelFiles(ManagerAPT, "http://licenses.olivares.ai", "license", "p"); err == nil {
		t.Fatal("a plain-http origin was accepted")
	}
	if _, err := ChannelFilesForOrigin(ManagerAPT, "http://licenses.olivares.ai", "license", "p", true); err == nil {
		t.Fatal("a non-loopback plain-http origin was accepted even with allowLoopbackHTTP")
	}
	loopFiles, err := ChannelFilesForOrigin(ManagerAPT, "http://127.0.0.1:18443", "license", "tok123", true)
	if err != nil {
		t.Fatalf("loopback http with allowLoopbackHTTP failed: %v", err)
	}
	foundMachine := false
	for _, f := range loopFiles {
		if f.Path == APTAuth {
			// apt sends a credential over plain http only to a machine that names http:// itself.
			if !strings.Contains(string(f.Content), "machine http://127.0.0.1:18443/connect/v2/apt/ ") {
				t.Fatalf("unexpected loopback APT auth content: %q", string(f.Content))
			}
			foundMachine = true
		}
	}
	if !foundMachine {
		t.Fatal("loopback APT auth file missing")
	}
}

func TestReleaseOrDevKeyIsEmbedded(t *testing.T) {
	if !strings.Contains(string(PackageRepositoryKey()), "BEGIN PGP PUBLIC KEY BLOCK") {
		t.Fatal("no repository key in this build")
	}
}

// The doors serve only what the license service's apt and dnf publication readers accept: apt
// `dists/<suite>/…` and rpm-md `<suite>/repodata/…`, for
// the suites entitled-security and entitled-stable. A channel written in any other layout reads 404 at the first
// `apt-get update` or `dnf makecache`.
func TestChannelFilesAskTheDoorsForWhatTheyServe(t *testing.T) {
	const origin = "https://licenses.olivares.ai"
	aptDoor := regexp.MustCompile(`^dists/(entitled-security|entitled-stable)/InRelease$`)
	dnfDoor := regexp.MustCompile(`^(entitled-security|entitled-stable)/repodata/repomd\.xml$`)
	fileOf := func(m, path string) string {
		files, err := ChannelFiles(m, origin, "license", "p")
		if err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		for _, f := range files {
			if f.Path == path {
				return string(f.Content)
			}
		}
		t.Fatalf("%s: no %s among the files", m, path)
		return ""
	}

	sources := fileOf(ManagerAPT, APTSources)
	field := func(name string) string {
		for _, line := range strings.Split(sources, "\n") {
			if v, ok := strings.CutPrefix(line, name+": "); ok {
				return v
			}
		}
		return ""
	}
	if field("URIs") != origin+"/connect/v2/apt" || field("Components") != "main" {
		t.Fatalf("apt source:\n%s", sources)
	}
	suites := strings.Fields(field("Suites"))
	if len(suites) != 2 {
		t.Fatalf("apt reads both entitled suites:\n%s", sources)
	}
	for _, s := range suites {
		if !aptDoor.MatchString("dists/" + s + "/InRelease") {
			t.Fatalf("apt asks the door for a suite it does not serve: %q", s)
		}
	}

	for m, path := range map[string]string{ManagerDNF: DNFRepo, ManagerZypper: ZypperRepo} {
		repo := fileOf(m, path)
		var bases []string
		for _, line := range strings.Split(repo, "\n") {
			if v, ok := strings.CutPrefix(line, "baseurl="); ok {
				bases = append(bases, strings.SplitN(v, "?", 2)[0])
			}
		}
		if len(bases) != 2 || strings.Count(repo, "\n[olivares-entitled-") != 2 {
			t.Fatalf("%s: one repository per entitled suite:\n%s", m, repo)
		}
		for _, b := range bases {
			rel, ok := strings.CutPrefix(b, origin+"/connect/v2/dnf/")
			if !ok || !dnfDoor.MatchString(rel+"/repodata/repomd.xml") {
				t.Fatalf("%s asks the door for a repository it does not serve: %s", m, b)
			}
		}
	}
	if got := RepositoryIDs(); len(got) != 2 || got[0] != "olivares-entitled-security" || got[1] != "olivares-entitled-stable" {
		t.Fatalf("repository ids: %v", got)
	}
}

func mustChannelFiles(t *testing.T, manager, origin string) []File {
	t.Helper()
	files, err := ChannelFiles(manager, origin, "license", "tok123")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A package that the public repository and the entitled channel both offer under one name, version and release always
// comes from the entitled channel. Its cost decides that and nothing else: a priority would hide a newer version in the
// other repository.
func TestDNFChannelWinsOnlyBetweenEqualPackages(t *testing.T) {
	now := time.Date(2026, 10, 16, 18, 0, 0, 0, time.UTC)
	const cycle = "0123456789abcdef0123456789abcdef"
	inv := cycle
	v1, err := DNF("https://licenses.example.test", dnfrefresh.Issued(cycle, &inv, dnfrefresh.Answer{
		Class: "current", Set: "biz", Suites: Suites, Context: "fedcba9876543210fedcba9876543210",
		Credential: "oad1." + "eyJhIjoxfQ" + "." + "c2lnbmF0dXJl", Exp: now.Add(time.Hour).Unix(),
	}, now), now)
	if err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string][]File{"license file": v1, "license key": mustChannelFiles(t, ManagerDNF, "https://licenses.example.test")} {
		repo := string(files[len(files)-1].Content)
		if strings.Count(repo, "\ncost=500\n") != len(Suites) || strings.Contains(repo, "priority=") {
			t.Errorf("%s: want a cost below dnf's 1000 in each section and no priority:\n%s", name, repo)
		}
	}
}

// A lapsed credential, or a license service out of reach, must not stop the host's other dnf repositories: each
// entitled section says dnf may skip it, and keeps both signature checks.
func TestDNFChannelDoesNotStopTheHostsOtherRepositories(t *testing.T) {
	var repo string
	for _, f := range mustChannelFiles(t, ManagerDNF, "https://licenses.olivares.ai") {
		if f.Path == DNFRepo {
			repo = string(f.Content)
		}
	}
	sections := strings.Split(repo, "\n[olivares-entitled-")[1:]
	if len(sections) != len(Suites) {
		t.Fatalf("want one section per entitled suite:\n%s", repo)
	}
	for _, s := range sections {
		for _, line := range []string{"skip_if_unavailable=1", "gpgcheck=1", "repo_gpgcheck=1"} {
			if !strings.Contains(s, "\n"+line+"\n") {
				t.Errorf("section lacks %s:\n%s", line, s)
			}
		}
	}
}
