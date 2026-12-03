// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package entitledrepo

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/aptrefresh"
	"github.com/olivaresai/olivares/core/license/dnfrefresh"
)

const (
	testCycle      = "0123456789abcdef0123456789abcdef"
	testContext    = "fedcba9876543210fedcba9876543210"
	testCredential = "oad1." + "eyJhIjoxfQ" + "." + "c2lnbmF0dXJl" // synthetic: base64 of {"a":1} and of "signature", joined so the secrets sweep does not read one literal
	testOrigin     = "https://licenses.example.test"
)

var (
	testNow   = time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	allSuites = []string{"entitled-security", "entitled-stable"}
)

func aptDoc(exp time.Time) aptrefresh.Document {
	inv := testCycle
	return aptrefresh.Issued(testCycle, &inv, aptrefresh.Answer{
		Class: "current", Set: "biz", Suites: allSuites, Context: testContext, Credential: testCredential, Exp: exp.Unix(),
	}, testNow)
}

func dnfDoc(exp time.Time) dnfrefresh.Document {
	inv := testCycle
	return dnfrefresh.Issued(testCycle, &inv, dnfrefresh.Answer{
		Class: "current", Set: "biz", Suites: allSuites, Context: testContext, Credential: testCredential, Exp: exp.Unix(),
	}, testNow)
}

// The paths, key and login are the ones scripts/entitled-packages/clean-host.sh (in the private distribution) and the
// purchaser docs name; a change here is a change there.
func TestThePathsAreTheOnesTheChannelAndTheDocsName(t *testing.T) {
	for got, want := range map[string]string{
		APTSources: "/etc/apt/sources.list.d/olivares-entitled.sources",
		APTAuth:    "/etc/apt/auth.conf.d/olivares-entitled.conf",
		APTKey:     "/etc/apt/keyrings/olivares-package-repository.asc",
		APTLogin:   "olivares-apt",
		DNFRepo:    "/etc/yum.repos.d/olivares-entitled.repo",
		DNFKey:     "/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository",
		DNFLogin:   "olivares-dnf",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestAPTWritesTheCredentialRootOnlyAndTheSourceThatNamesTheKey(t *testing.T) {
	files, err := APT(testOrigin, aptDoc(testNow.Add(24*time.Hour)), testNow)
	if err != nil {
		t.Fatal(err)
	}
	want := []File{
		{APTAuth, 0o600, []byte("machine licenses.example.test/apt/v1/ctx/" + testContext + "/ login olivares-apt password " + testCredential + "\n")},
		{APTSources, 0o644, []byte("Types: deb\nURIs: https://licenses.example.test/apt/v1/ctx/" + testContext + "/\n" +
			"Suites: entitled-security entitled-stable\nComponents: main\n" +
			"Signed-By: /etc/apt/keyrings/olivares-package-repository.asc\n")},
	}
	if len(files) != len(want) {
		t.Fatalf("%d files, want %d", len(files), len(want))
	}
	for i := range want {
		if files[i].Path != want[i].Path || files[i].Mode != want[i].Mode || string(files[i].Content) != string(want[i].Content) {
			t.Errorf("file %d = %s %04o %q, want %s %04o %q", i, files[i].Path, files[i].Mode, files[i].Content, want[i].Path, want[i].Mode, want[i].Content)
		}
	}
	if strings.Contains(string(files[1].Content), testCredential) {
		t.Error("the world-readable source carries the credential")
	}
}

func TestDNFWritesOneRootOnlyFileWithASectionPerSuite(t *testing.T) {
	files, err := DNF(testOrigin, dnfDoc(testNow.Add(24*time.Hour)), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != DNFRepo || files[0].Mode != 0o600 {
		t.Fatalf("files = %+v, want one %s of mode 0600", files, DNFRepo)
	}
	text := string(files[0].Content)
	for _, want := range []string{
		"[olivares-entitled-stable]\n", "[olivares-entitled-security]\n",
		"baseurl=https://licenses.example.test/dnf/v1/ctx/" + testContext + "/entitled-stable\n",
		"baseurl=https://licenses.example.test/dnf/v1/ctx/" + testContext + "/entitled-security\n",
		"username=olivares-dnf\n", "password=" + testCredential + "\n",
		"gpgcheck=1\nrepo_gpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("repository file lacks %q:\n%s", want, text)
		}
	}
}

func TestNothingIsRenderedFromWhatIsNotAUsableIssuedHandoff(t *testing.T) {
	inv := testCycle
	refused := "license_expired"
	for name, render := range map[string]func() ([]File, error){
		"apt expired": func() ([]File, error) { return APT(testOrigin, aptDoc(testNow), testNow) },
		"dnf expired": func() ([]File, error) { return DNF(testOrigin, dnfDoc(testNow.Add(-time.Second)), testNow) },
		"apt http": func() ([]File, error) {
			return APT("http://licenses.example.test", aptDoc(testNow.Add(time.Hour)), testNow)
		},
		"dnf no origin": func() ([]File, error) { return DNF("", dnfDoc(testNow.Add(time.Hour)), testNow) },
		"apt with path": func() ([]File, error) { return APT(testOrigin+"/x", aptDoc(testNow.Add(time.Hour)), testNow) },
		"apt not issued": func() ([]File, error) {
			return APT(testOrigin, aptrefresh.NotIssued(testCycle, &inv, aptrefresh.OutcomeRefused, refused, testNow), testNow)
		},
		"dnf not issued": func() ([]File, error) {
			return DNF(testOrigin, dnfrefresh.NotIssued(testCycle, &inv, dnfrefresh.OutcomeUnavailable, "", testNow), testNow)
		},
	} {
		files, err := render()
		if err == nil || files != nil {
			t.Errorf("%s: rendered %d files, want a refusal", name, len(files))
			continue
		}
		if strings.Contains(err.Error(), testCredential) {
			t.Errorf("%s: the error carries the credential", name)
		}
	}
}

// writeAll renders the apt files and writes them under root, as this uid.
func writeAll(t *testing.T, root string) []File {
	t.Helper()
	files, err := APT(testOrigin, aptDoc(testNow.Add(24*time.Hour)), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(root, files, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestWriteCreatesTheDirectoriesAndTheFilesWithTheirModesAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	// A umask narrower than the 0644 source: the mode is set on the file, not left to the umask.
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	files := writeAll(t, root)
	again := writeAll(t, root)
	for i, f := range files {
		path := filepath.Join(root, f.Path)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() || uint32(info.Mode().Perm()) != f.Mode {
			t.Errorf("%s is %s %04o, want a regular file of mode %04o", f.Path, info.Mode().Type(), info.Mode().Perm(), f.Mode)
		}
		if owner, ok := ownerUID(info); !ok || owner != os.Getuid() {
			t.Errorf("%s is owned by %d, want %d", f.Path, owner, os.Getuid())
		}
		got, _ := os.ReadFile(path)
		if string(got) != string(again[i].Content) {
			t.Errorf("%s after a second run = %q, want %q", f.Path, got, again[i].Content)
		}
		entries, _ := os.ReadDir(filepath.Dir(path))
		if len(entries) != 1 {
			t.Errorf("%s holds %d entries after two runs, want only %s", filepath.Dir(f.Path), len(entries), filepath.Base(f.Path))
		}
	}
}

func TestWriteReplacesALinkAtTheTargetAndNeverWritesThroughIt(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("untouched\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(root, APTAuth)
	if err := os.MkdirAll(filepath.Dir(auth), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, auth); err != nil {
		t.Fatal(err)
	}
	// A link planted at the temporary name too: it is removed, never opened.
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(auth), "."+filepath.Base(auth)+".tmp")); err != nil {
		t.Fatal(err)
	}
	writeAll(t, root)
	if got, _ := os.ReadFile(outside); string(got) != "untouched\n" {
		t.Fatalf("the write went through the link: %q", got)
	}
	info, err := os.Lstat(auth)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("%s = %v %v, want a regular 0600 file in place of the link", APTAuth, info, err)
	}
}

func TestReadHandoffReturnsWhatTheProductPublishedAndRefusesAnythingElse(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "handoff")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := aptrefresh.Publish(dir, aptDoc(testNow.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	doc, err := ReadAPTHandoff(dir, testCycle, testCycle, os.Getuid())
	if err != nil || doc.Outcome != aptrefresh.OutcomeIssued || *doc.Credential != testCredential {
		t.Fatalf("ReadAPTHandoff = %v, %v", doc.Outcome, err)
	}
	if _, err := ReadAPTHandoff(dir, testCycle, "ffffffffffffffffffffffffffffffff", os.Getuid()); err == nil {
		t.Error("a handoff of another invocation was read")
	}
	if _, err := ReadAPTHandoff(dir, testCycle, testCycle, os.Getuid()+1); err == nil {
		t.Error("a handoff in a directory of another uid was read")
	}
	if _, err := ReadDNFHandoff(dir, testCycle, testCycle, os.Getuid()); err == nil {
		t.Error("an APT handoff was read as a DNF one")
	}
	if err := os.Chmod(filepath.Join(dir, testCycle+".json"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAPTHandoff(dir, testCycle, testCycle, os.Getuid()); err == nil {
		t.Error("a handoff readable by the group was read")
	}
	if err := os.Remove(filepath.Join(dir, testCycle+".json")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "elsewhere.json")
	data, _ := aptDoc(testNow.Add(time.Hour)).Marshal()
	if err := os.WriteFile(other, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, testCycle+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAPTHandoff(dir, testCycle, testCycle, os.Getuid()); err == nil {
		t.Error("a link at the handoff's name was followed")
	}
}

// RV10 on dev, item 1. The service's account is its passwd entry: both ids come from the entry, root is never
// the service, and an entry without ordinary numeric ids is refused. The appliance's olivares-entitled-repo and the
// purchaser's `license connect apt-refresh|dnf-refresh` both take the ids through ServiceAccount.
func TestServiceAccountTakesBothIdsFromTheEntryAndRefusesRoot(t *testing.T) {
	uid, gid, err := ServiceAccount(&user.User{Uid: "991", Gid: "992", Username: "olivares"})
	if err != nil || uid != 991 || gid != 992 {
		t.Errorf("ServiceAccount(991:992) = %d %d %v, want the entry's ids", uid, gid, err)
	}
	for _, u := range []*user.User{
		nil,
		{Uid: "0", Gid: "0", Username: "root"},
		{Uid: "0", Gid: "992", Username: "toor"},
		{Uid: "-1", Gid: "992"},
		{Uid: "olivares", Gid: "992"},
		{Uid: "991", Gid: "olivares"},
		{Uid: "991", Gid: "-5"},
		{Uid: "", Gid: ""},
	} {
		if uid, gid, err := ServiceAccount(u); err == nil {
			t.Errorf("ServiceAccount(%+v) = %d %d, want a refusal", u, uid, gid)
		}
	}
}

// RV10 item 4. The service's user owns the handoff directory and can swap a named pipe in at the handoff's name
// between root's inspection of the name and its open; a blocking read-only open would then wait on the pipe and
// hang root. The open itself must not block, and what was opened must be refused unless it is a regular file. The
// swap is raced here many times; with a blocking open one of them lands in the window and the reads stop.
func TestReadHandoffNeverBlocksOnANamedPipeSwappedInAfterTheCheck(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "handoff")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := aptrefresh.Publish(dir, aptDoc(testNow.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, testCycle+".json")
	regular, fifo := filepath.Join(dir, "regular"), filepath.Join(dir, "fifo")
	if err := os.Rename(name, regular); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	stop, swapped := make(chan struct{}), make(chan struct{})
	go func() { // the name is the regular handoff, then nothing, then the pipe, then nothing, over and over
		defer close(swapped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Rename(regular, name)
			_ = os.Rename(name, regular)
			_ = os.Rename(fifo, name)
			_ = os.Rename(name, fifo)
		}
	}()
	type result struct{ reads, issued int }
	done := make(chan result, 1)
	go func() {
		var r result
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); r.reads++ {
			if doc, err := ReadAPTHandoff(dir, testCycle, testCycle, os.Getuid()); err == nil {
				if doc.Outcome != aptrefresh.OutcomeIssued {
					t.Errorf("ReadAPTHandoff returned %v from a swapped name", doc.Outcome)
				}
				r.issued++
			}
		}
		done <- r
	}()
	select {
	case r := <-done:
		close(stop)
		<-swapped
		t.Logf("%d reads, %d of the regular handoff, none blocked", r.reads, r.issued)
	case <-time.After(10 * time.Second):
		close(stop)
		<-swapped
		// The blocked open waits for a writer: give it one, so the reading goroutine ends with the test.
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		<-done
		t.Fatal("ReadAPTHandoff blocked on a named pipe swapped in at the handoff's name")
	}
}

// RV10 item 4, the deterministic half of the race above: openHandoff on a named pipe returns at once, every time.
// A blocking open would wait here for a writer that never comes.
func TestOpenHandoffReturnsAtOnceOnANamedPipe(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, testCycle+".json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	type opened struct {
		f   *os.File
		err error
	}
	done := make(chan opened, 1)
	go func() {
		f, err := openHandoff(root, testCycle+".json")
		done <- opened{f, err}
	}()
	select {
	case o := <-done:
		if o.err != nil {
			return // refused at the open: nothing blocked
		}
		defer func() { _ = o.f.Close() }()
		if info, err := o.f.Stat(); err != nil || info.Mode().IsRegular() {
			t.Errorf("openHandoff on a named pipe opened %v %v, want a descriptor that is no regular file", info, err)
		}
	case <-time.After(time.Second):
		// The blocked open waits for a writer: give it one, so the goroutine ends with the test.
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		<-done
		t.Fatal("openHandoff blocked on a named pipe")
	}
}
