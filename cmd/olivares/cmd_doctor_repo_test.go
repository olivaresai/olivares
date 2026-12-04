// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// An appliance's olivares.repo is skipped by dnf when the repository cannot be read, so the skip must stay
// visible: doctor fetches <baseurl>/repodata/repomd.xml and warns when that does not answer.

const repoMetadataPath = "/repodata/repomd.xml"

func repoFile(id, baseURL, enabled, extra string) string {
	return "[" + id + "]\nname=" + id + "\nbaseurl=" + baseURL + "\nenabled=" + enabled + "\n" + extra + "gpgcheck=1\nrepo_gpgcheck=1\n"
}

// repoDeps reads the repository files of dir with the real seams, so the test measures the real fetch.
func repoDeps(dir string) doctorDeps {
	deps := defaultDoctorDeps()
	deps.reposDir = dir
	return deps
}

func writeRepoFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDoctorUpdateRepositoryAnswers(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/stable/rpm/x86_64"+repoMetadataPath {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("<repomd/>"))
	}))
	defer srv.Close()
	base := srv.URL + "/stable/rpm/x86_64"
	dir := writeRepoFiles(t, map[string]string{"olivares.repo": repoFile("olivares", base, "1", "skip_if_unavailable=1\n")})
	c, ok := doctorUpdateRepository(context.Background(), repoDeps(dir), time.Second)
	if !ok {
		t.Fatal("an enabled olivares repository was not checked")
	}
	if c.Name != "update-repository" || c.Status != "pass" || c.Required || !strings.Contains(c.Detail, base) || c.Remediation != "" {
		t.Fatalf("reachable repository: %+v", c)
	}
	if hits.Load() != 1 {
		t.Fatalf("the check made %d requests, want one read", hits.Load())
	}
}

func TestDoctorUpdateRepositoryWarnsWhenTheMetadataIs404(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler()) // what packages.olivares.ai answers until its tree is published
	defer srv.Close()
	base := srv.URL + "/stable/rpm/x86_64"
	dir := writeRepoFiles(t, map[string]string{"olivares.repo": repoFile("olivares", base, "1", "")})
	c, ok := doctorUpdateRepository(context.Background(), repoDeps(dir), time.Second)
	if !ok {
		t.Fatal("an enabled olivares repository was not checked")
	}
	if c.Status != "warn" || c.Required || c.Detail != "Olivares update repository unreachable: "+base {
		t.Fatalf("404 repository: %+v", c)
	}
	if !strings.Contains(c.Remediation, "404") || !strings.Contains(c.Remediation, "OS updates") {
		t.Fatalf("remediation = %q, want the status and that OS updates still apply", c.Remediation)
	}
}

func TestDoctorUpdateRepositoryWarnsWhenNothingAnswers(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL + "/stable/rpm/x86_64"
	srv.Close() // nothing listens at this address now
	dir := writeRepoFiles(t, map[string]string{"olivares.repo": repoFile("olivares", base, "1", "")})
	c, ok := doctorUpdateRepository(context.Background(), repoDeps(dir), time.Second)
	if !ok || c.Status != "warn" || c.Required || c.Detail != "Olivares update repository unreachable: "+base {
		t.Fatalf("unreachable repository: ok=%v %+v", ok, c)
	}
}

func TestDoctorUpdateRepositoryTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	dir := writeRepoFiles(t, map[string]string{"olivares.repo": repoFile("olivares", srv.URL, "1", "")})
	start := time.Now()
	c, ok := doctorUpdateRepository(context.Background(), repoDeps(dir), 100*time.Millisecond)
	if !ok || c.Status != "warn" || time.Since(start) > 3*time.Second {
		t.Fatalf("a repository that never answers: ok=%v %+v after %s", ok, c, time.Since(start))
	}
}

// One Olivares repository is enabled per edition: the one that is on is the one that is read, with its credential.
func TestDoctorUpdateRepositoryReadsTheEnabledChannel(t *testing.T) {
	var publicHits atomic.Int32
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publicHits.Add(1)
		_, _ = w.Write([]byte("x"))
	}))
	defer public.Close()
	entitled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "olivares-dnf" || p != "oad1.secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("x"))
	}))
	defer entitled.Close()
	chanURL := entitled.URL + "/dnf/v1/ctx/c/current"
	files := map[string]string{
		"olivares.repo":          repoFile("olivares", public.URL, "0", ""),
		"olivares-entitled.repo": "# written\n\n" + repoFile("olivares-current", chanURL, "1", "username=olivares-dnf\npassword=oad1.secret\n"),
	}
	c, ok := doctorUpdateRepository(context.Background(), repoDeps(writeRepoFiles(t, files)), time.Second)
	if !ok || c.Status != "pass" || publicHits.Load() != 0 {
		t.Fatalf("licensed host: ok=%v %+v, public hits %d", ok, c, publicHits.Load())
	}
	if strings.Contains(c.Detail+c.Remediation, "oad1.secret") {
		t.Fatalf("the credential reached the report: %+v", c)
	}
	// A refused credential is a repository dnf cannot read either, and the report still never prints it.
	files["olivares-entitled.repo"] = strings.Replace(files["olivares-entitled.repo"], "oad1.secret", "oad1.other", 1)
	c, ok = doctorUpdateRepository(context.Background(), repoDeps(writeRepoFiles(t, files)), time.Second)
	if !ok || c.Status != "warn" || strings.Contains(c.Detail+c.Remediation, "oad1.") {
		t.Fatalf("refused credential: ok=%v %+v", ok, c)
	}
}

// A host that has no enabled Olivares repository is not an appliance this check is about: nothing is added, nothing is fetched.
func TestDoctorUpdateRepositoryDoesNothingWithoutAnEnabledOlivaresRepository(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	for name, files := range map[string]map[string]string{
		"no repository files":     {},
		"only other repositories": {"almalinux-baseos.repo": repoFile("baseos", srv.URL, "1", "")},
		"the public one is off":   {"olivares.repo": repoFile("olivares", srv.URL, "0", "")},
		"variables dnf expands":   {"olivares.repo": repoFile("olivares", srv.URL+"/rpm/$basearch", "1", "")},
		"not an http address":     {"olivares.repo": repoFile("olivares", "file:///packages", "1", "")},
	} {
		if c, ok := doctorUpdateRepository(context.Background(), repoDeps(writeRepoFiles(t, files)), time.Second); ok {
			t.Errorf("%s: a check was added: %+v", name, c)
		}
	}
	if c, ok := doctorUpdateRepository(context.Background(), repoDeps(filepath.Join(t.TempDir(), "absent")), time.Second); ok {
		t.Errorf("a directory that does not exist: a check was added: %+v", c)
	}
	deps := repoDeps("")
	if c, ok := doctorUpdateRepository(context.Background(), deps, time.Second); ok {
		t.Errorf("no directory named: a check was added: %+v", c)
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests were made", hits.Load())
	}
}

// The report keeps its shape: the new check is one more entry, a warning never turns the verdict, and a host without the
// repository file gets the same checks as before.
func TestDoctorReportsAnUnreachableUpdateRepositoryAsAWarning(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	o, deps := doctorFixture(t)
	before, _, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range before.Checks {
		if c.Name == "update-repository" {
			t.Fatalf("a host without an Olivares repository file got the check: %+v", c)
		}
	}
	deps.reposDir = writeRepoFiles(t, map[string]string{"olivares.repo": repoFile("olivares", srv.URL+"/stable/rpm/x86_64", "1", "")})
	deps.repoGet = defaultDoctorDeps().repoGet
	report, code, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatal(err)
	}
	if code != exitcode.OK || report.Overall != "healthy" {
		t.Fatalf("a warning changed the verdict: code %d overall %q", code, report.Overall)
	}
	if len(report.Checks) != len(before.Checks)+1 {
		t.Fatalf("%d checks, want the %d of before and one more", len(report.Checks), len(before.Checks))
	}
	var found bool
	for i, c := range report.Checks {
		if c.Name == "update-repository" {
			found = true
			if c.Status != "warn" || c.Required {
				t.Fatalf("check = %+v", c)
			}
			continue
		}
		j := i
		if found {
			j--
		}
		if c != before.Checks[j] {
			t.Fatalf("an existing check changed: %+v, was %+v", c, before.Checks[j])
		}
	}
	if !found {
		t.Fatal("the update-repository check was omitted")
	}
}
