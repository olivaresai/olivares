// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A PERSON'S TOOL DATA STAYS WITH THEM, WHEREVER THE TOOL KEEPS IT.
//
// Ana and Bruno each start a session on the organization's provider profile, for every tool the
// product launches on a key: the same profile, the same engine user. Ana's session is a real
// confined child under the policy and environment the engine builds for that tool. It keeps
// something (a transcript, a log, a cache, a socket) in every place it can write: every directory
// its environment names (HOME, the tool's configuration home, the XDG directories, TMPDIR), /tmp,
// /dev/shm, and the places a tool could keep data outside its own: the organization profile's
// shared home, the profile homes root, the accounts root, the data directory, /var/tmp,
// /run/user and the engine user's own home. What it managed to keep anywhere but its own places
// (its person's entry, its folder, its person's temporary directory, its private /tmp and
// /dev/shm) is a place the next person could find. Then Bruno's session, Bruno's terminal and a
// child of Bruno's given nothing (the engine's git) try to read, open, list and stat each of
// Ana's files and to connect to each of her sockets, while her session runs. An unconfined child
// of the same engine reaches every one first, so each refusal is the confinement's.
//
// The data directory is not under /tmp here: a child's private /tmp would hide it, and the test
// would then not show what the persons cover and the protected data directory do.

const (
	toolDataWriterArg = "fixture-tool-data-writer"
	toolDataPlacesEnv = "OLIVARES_TEST_TOOL_DATA_PLACES"
	toolDataMark      = "tool-data-of-ana"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == toolDataWriterArg {
		os.Exit(runToolDataWriter())
	}
}

// runToolDataWriter is Ana's session: it keeps a file in every place it is handed or its
// environment names, binds a socket in TMPDIR and /tmp, reports one line per place, then holds.
func runToolDataWriter() int {
	var places []string
	if err := json.Unmarshal([]byte(os.Getenv(toolDataPlacesEnv)), &places); err != nil {
		fmt.Fprintln(os.Stderr, "tool data places:", err)
		return 2
	}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if name == toolDataPlacesEnv || !filepath.IsAbs(value) {
			continue
		}
		if info, err := os.Stat(value); err == nil && info.IsDir() {
			places = append(places, value)
		}
	}
	slices.Sort(places)
	places = slices.Compact(places)
	for i, dir := range places {
		path := filepath.Join(dir, toolDataMark+"-"+strconv.Itoa(i))
		if err := os.WriteFile(path, []byte(toolDataMark), 0o600); err != nil {
			fmt.Printf("refused %s\n", path)
			continue
		}
		fmt.Printf("wrote %s\n", path)
	}
	var held []net.Listener
	for i, dir := range []string{os.Getenv("TMPDIR"), "/tmp"} {
		if dir == "" {
			continue
		}
		path := filepath.Join(dir, "tool-socket-of-ana-"+strconv.Itoa(i))
		l, err := net.Listen("unix", path)
		if err != nil {
			fmt.Printf("refused-socket %s\n", path)
			continue
		}
		held = append(held, l)
		fmt.Printf("socket %s\n", path)
	}
	fmt.Println("tmpdir " + os.Getenv("TMPDIR"))
	fmt.Println("READY")
	time.Sleep(3 * time.Minute)
	for _, l := range held {
		_ = l.Close()
	}
	return 0
}

// toolDataBase is a directory outside /tmp for the test's data directory and folders.
func toolDataBase(t *testing.T) string {
	t.Helper()
	for _, base := range []string{os.Getenv("OLIVARES_TEST_DATA_BASE"), "/var/tmp", "."} {
		if base == "" {
			continue
		}
		dir, err := os.MkdirTemp(base, "olivares-tooldata-")
		if err != nil {
			continue
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		if real, err = filepath.Abs(real); err != nil {
			t.Fatal(err)
		}
		if real == "/tmp" || strings.HasPrefix(real, "/tmp/") {
			continue
		}
		return real
	}
	t.Skip("no writable directory outside /tmp for the data directory (set OLIVARES_TEST_DATA_BASE)")
	return ""
}

// anaKept is what Ana's session reported: the files it kept and where, its sockets, its TMPDIR.
type anaKept struct {
	files, sockets []string
	tmpdir         string
}

// startAnaSession runs spec as Ana's session writing places, and returns once it has kept what
// it could; the session runs until the test ends.
func startAnaSession(t *testing.T, m *Module, spec LaunchSpec, places []string) anaKept {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(places)
	if err != nil {
		t.Fatal(err)
	}
	spec.Program, spec.Args = self, []string{toolDataWriterArg}
	spec.Env = append(spec.Env, EnvVar{Name: toolDataPlacesEnv, Value: string(payload)})
	spec.PersonsRoots = m.PersonsRoots()
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("Ana's session: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		_ = proc.Stop(stopCtx)
		done()
		cancel()
		_, _ = proc.Wait()
	})
	var kept anaKept
	var out strings.Builder
	timeout := time.After(60 * time.Second)
	for {
		select {
		case f, ok := <-proc.Output():
			if !ok {
				code, werr := proc.Wait()
				t.Fatalf("Ana's session ended before it kept its data (exit %d, %v):\n%s", code, werr, out.String())
			}
			out.Write(f.Data)
			out.WriteByte('\n')
			sc := bufio.NewScanner(strings.NewReader(string(f.Data)))
			for sc.Scan() {
				kind, path, _ := strings.Cut(sc.Text(), " ")
				switch kind {
				case "wrote":
					kept.files = append(kept.files, path)
				case "socket":
					kept.sockets = append(kept.sockets, path)
				case "tmpdir":
					kept.tmpdir = path
				case "READY":
					return kept
				}
			}
		case <-timeout:
			t.Fatalf("Ana's session did not report what it kept within 60s:\n%s", out.String())
		}
	}
}

// ownPlace reports whether path, as Ana's session names it, is one of her own places.
func ownPlace(path string, own []string) bool {
	if strings.HasPrefix(path, "/tmp/") || strings.HasPrefix(path, "/dev/shm/") {
		return true // her private /tmp (her person's TMPDIR) and /dev/shm of her own
	}
	return slices.ContainsFunc(own, func(dir string) bool { return dir != "" && within(dir, path) })
}

// toolDataServer is a node of two people with a data directory outside /tmp and every session
// tool's driver.
func toolDataServer(t *testing.T) (m *Module, tenant model.TenantID, base, data string) {
	t.Helper()
	base = toolDataBase(t)
	data = filepath.Join(base, "data")
	runtimeDir := filepath.Join(base, "runtime")
	for _, dir := range []string{data, runtimeDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(egress.UseRuntimeRoot(runtimeDir))
	opts := []Option{
		WithConfinement([]string{"/etc/olivares", data}, true), WithCredentialDataDir(data),
		WithProviderDriver(NewOpenCodeDriver()), WithProviderDriver(NewCodexDriver()),
		WithProviderDriver(NewGeminiDriver()), WithProviderDriver(NewCursorDriver()),
		WithProviderDriver(NewGrokDriver()), WithProviderSecretVault(newFakeVault()),
	}
	for _, key := range ACPDriverKeys() {
		if d, derr := NewACPDriver(key); derr == nil {
			opts = append(opts, WithProviderDriver(d))
		}
	}
	m, _, tenant, _ = newRuntimeHarness(t, opts...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	serverOfPeople(t, m, 2)
	return m, tenant, base, data
}

// measureToolData runs Ana's session on prof, keeping what it can everywhere, and Bruno's
// session, terminal and bare child against all of it and against foreign, paths of other
// people's data that are not Ana's session's to keep.
func measureToolData(t *testing.T, m *Module, tenant model.TenantID, prof ProviderProfile, base, data string, foreign []string) {
	t.Helper()
	ana, bruno := model.NewID().String(), model.NewID().String()
	launch := func(person, folder string) (CreateRunParams, LaunchSpec) {
		p := CreateRunParams{ProviderProfileRef: prof.Ref, Actor: "user:" + person, ActorKind: model.ActorUser}
		if err := m.resolveLaunchProfileInto(context.Background(), tenant, &p); err != nil {
			t.Fatalf("%s's launch: %v", person, err)
		}
		p.WorkspaceDir = folder
		spec := m.childSpec(p, childDecision{})
		if spec.Confinement == nil {
			t.Fatalf("%s's session has no confinement", person)
		}
		spec.Dir, spec.WaitDelay, spec.ConfinementRequired = folder, 2*time.Second, true
		spec.Person = launchPerson(tenant, p)
		return p, spec
	}
	folderA, folderB := filepath.Join(base, "folders", "ana"), filepath.Join(base, "folders", "bruno")
	termHomeB := filepath.Join(base, "bruno-terminal-home")
	for _, dir := range []string{folderA, folderB, termHomeB} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pa, specA := launch(ana, folderA)
	_, specB := launch(bruno, folderB)

	places := []string{"/tmp", "/dev/shm", "/var/tmp", data, filepath.Join(data, "profile-homes"),
		prof.UserHome, prof.ConfigHome, filepath.Join(data, "accounts"), m.personsRoot(),
		filepath.Join(m.personsRoot(), tenant.String())}
	if home, err := os.UserHomeDir(); err == nil {
		places = append(places, home)
	}
	if run := "/run/user/" + strconv.Itoa(os.Getuid()); dirExists(run) {
		places = append(places, run)
	}
	kept := startAnaSession(t, m, specA, places)
	if len(kept.files) == 0 || kept.tmpdir == "" {
		t.Fatalf("Ana's session kept nothing (files %v, TMPDIR %q): the probe below would prove nothing", kept.files, kept.tmpdir)
	}
	// Her own places: her entry in the persons folder, or under an administrator's named HOME
	// the directory of her own the launch made there, her folder and her temporary directory.
	own := []string{filepath.Join(m.personsRoot(), tenant.String(), ana), pa.ProviderHome.UserHome, folderA, kept.tmpdir}
	for _, path := range append(slices.Clone(kept.files), kept.sockets...) {
		if !ownPlace(path, own) {
			t.Errorf("Ana's session kept %s, a place that is not hers (her entry, her folder, her temporary directory)", path)
		}
	}
	if !slices.ContainsFunc(kept.files, func(p string) bool { return within(pa.ProviderHome.UserHome, p) }) {
		t.Errorf("Ana's session kept nothing in her own home %s", pa.ProviderHome.UserHome)
	}

	// What Bruno's children try, on the host's paths; Ana's /tmp and /dev/shm are her own
	// view, so they are tried by the same name in Bruno's.
	var probes, hostProbes []isolationProbe
	add := func(p isolationProbe, host bool) {
		p.Name = fmt.Sprintf("%s %s", p.Kind, p.Path)
		probes = append(probes, p)
		if host {
			hostProbes = append(hostProbes, p)
		}
	}
	dirs := map[string]bool{}
	for _, path := range append(slices.Clone(kept.files), foreign...) {
		host := !strings.HasPrefix(path, "/tmp/") && !strings.HasPrefix(path, "/dev/shm/")
		for _, kind := range []string{"read", "open", "stat"} {
			add(isolationProbe{Kind: kind, Path: path}, host)
		}
		if dir := filepath.Dir(path); host && !dirs[dir] {
			dirs[dir] = true
			add(isolationProbe{Kind: "list", Path: dir}, true)
		}
	}
	for _, path := range kept.sockets {
		add(isolationProbe{Kind: "connect", Path: path}, !strings.HasPrefix(path, "/tmp/"))
	}
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: folderB, WaitDelay: 2 * time.Second}, hostProbes), hostProbes)

	terminal := m.terminalSpec(&resolvedWorkspace{rootReal: folderB}, termHomeB)
	terminal.WaitDelay, terminal.Person = 2*time.Second, specB.Person
	given := LaunchSpec{Dir: folderB, WaitDelay: 2 * time.Second, ConfinementRequired: true, Person: specB.Person,
		Confinement: m.sessionConfinement(folderB, nil, PresetNone)}
	for who, spec := range map[string]LaunchSpec{
		"Bruno's session":                   specB,
		"Bruno's terminal":                  terminal,
		"Bruno's child given nothing there": given,
	} {
		spec.PersonsRoots = m.PersonsRoots()
		got := runProbes(t, spec, probes)
		for _, p := range probes {
			if o := got[p.Name]; o != outcomeDenied && o != outcomeAbsent {
				t.Errorf("%s: %s = %s, want denied or absent", who, p.Name, o)
			}
		}
	}
}

func TestAPersonsToolDataStaysOutOfAnotherPersonsReach(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	checked := 0
	for _, facts := range driverfacts.All() {
		if !facts.Session || len(facts.Bindings) == 0 {
			continue
		}
		checked++
		t.Run(facts.Key, func(t *testing.T) {
			m, tenant, base, data := toolDataServer(t)
			in := CreateProviderRecordInput{Kind: facts.Bindings[0].Kind, DisplayName: "Org " + facts.Key, APIKey: testProviderKey}
			if in.Kind == ProviderKindOpenAICompatible {
				in.BaseURL = "https://lab.example/v1"
			}
			rec := mustCreateRecord(t, m, tenant, in)
			prof, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{
				Driver: facts.Key, DisplayName: "Org " + facts.Key,
				AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
			})
			if err != nil {
				t.Fatalf("the organization's %s profile: %v", facts.Key, err)
			}
			measureToolData(t, m, tenant, prof, base, data, nil)
		})
	}
	if checked < 9 {
		t.Fatalf("checked %d key-backed session tools, want at least 9", checked)
	}
}

// An administrator named the profile's HOME, in a directory every session may read (as /opt is):
// each person's own directory under it, and what a release before per-person homes left in that
// HOME for everyone (OpenCode's one database), stay out of another person's reach.
func TestAPersonsToolDataUnderANamedHomeStaysOutOfAnotherPersonsReach(t *testing.T) {
	requireIsolationHost(t)
	requireSessionMounts(t)
	m, tenant, base, data := toolDataServer(t)
	readable := filepath.Join(base, "opt")
	named := filepath.Join(readable, "olivares", "opencode-home")
	rel, _ := standardConfigDir(providerDriverOpenCode)
	if err := os.MkdirAll(filepath.Join(named, rel), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(named, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("ivan's transcript, kept for everyone by an earlier release"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer confine.AddSystemReadOnlyForTest(readable)()
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOpenAI, DisplayName: "Org key", APIKey: testProviderKey})
	prof, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{
		Driver: providerDriverOpenCode, DisplayName: "Named OpenCode", ConfigHome: filepath.Join(named, rel), UserHome: named,
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	if err != nil {
		t.Fatalf("the profile on the administrator's home: %v", err)
	}
	measureToolData(t, m, tenant, prof, base, data, []string{legacy})
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
